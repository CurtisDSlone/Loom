package engine

// file-kw: run loop route cursor recipe budget deadline interrupt workspace input split child depth

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/CurtisDSlone/loom/internal/lint"
	"github.com/CurtisDSlone/loom/internal/model"
	"github.com/CurtisDSlone/loom/internal/pathx"
	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/search"
	"github.com/CurtisDSlone/loom/internal/tools"
)

// DefaultWorkspace is where tools create things when --ws does not say otherwise.
const DefaultWorkspace = "workspace"

// MaxDepth bounds nested recipe calls at run time. Lint bounds the static chain; this catches a
// shape lint could not see.
const MaxDepth = 4

// Request is one run.
type Request struct {
	Root       string
	Recipe     string
	Words      []string
	Named      map[string]string // --in name=value
	AppendText string            // -f
	Workspace  string
	Model      string
	NumCtx     int
}

// Result is how a run ended.
type Result struct {
	RunID       string
	Status      recipes.ExitStatus
	Message     string
	Output      *StepOutput
	Problems    recipes.Problems
	Totals      Totals
	Interrupted bool
	Started     bool
}

// Runner holds what every run of this root needs.
type Runner struct {
	Recipes *recipes.Catalog
	Tools   *tools.Catalog
	Models  model.Clients
	Hub     *Hub
	Getenv  func(string) (string, bool)
	Now     func() time.Time
}

// Run loads, lints, and then steps through a recipe.
func (r *Runner) Run(ctx context.Context, req Request) Result {
	res := Result{}
	recipe, ok := r.Recipes.Find(req.Recipe)
	if !ok {
		res.Problems.Errorf("", 0, "no recipe %q (known: %s)", req.Recipe, strings.Join(r.Recipes.Names(), ", "))
		return res
	}
	// Only the recipes this run can reach are linted: a broken recipe the run never enters does
	// not stop it.
	targets := lint.ReachableFrom(r.Recipes.ByName, recipe)
	problems := lint.Run(lint.Input{
		Recipes: r.Recipes.ByName, Tools: r.Tools, Root: req.Root, Targets: targets,
	})
	if problems.HasError() {
		res.Problems = problems
		return res
	}

	inputs, err := SplitInputs(recipe, req.Words, req.Named, req.AppendText)
	if err != nil {
		res.Problems.Errorf(recipe.File, 0, "%v", err)
		return res
	}

	wsRel := req.Workspace
	if wsRel == "" {
		wsRel = DefaultWorkspace
	}
	ws, err := pathx.Parse(req.Root, wsRel)
	if err != nil {
		res.Problems.Errorf("", 0, "--ws: %v", err)
		return res
	}
	if err := os.MkdirAll(filepath.Join(req.Root, ws.Rel), 0o755); err != nil {
		res.Problems.Errorf("", 0, "cannot make the workspace: %v", err)
		return res
	}

	now := r.Now
	if now == nil {
		now = time.Now
	}
	runID := NewRunID(now())
	res.RunID, res.Started = runID, true

	tempDir, err := os.MkdirTemp("", "loom-"+runID+"-")
	if err != nil {
		res.Problems.Errorf("", 0, "cannot make a temp directory: %v", err)
		return res
	}
	// Exports never outlive the run that made them.
	defer os.RemoveAll(tempDir)

	root := r.Hub.Root()
	root.Emit("run.started", map[string]any{
		"runId": runID, "recipe": recipe.Name, "root": req.Root, "workspace": ws.Rel,
		"inputs": inputNames(inputs),
	})
	for _, p := range problems {
		root.Emit("engine.notice", map[string]any{"message": p.String()})
	}

	budget := NewBudget(recipe.Limits)
	deadline, cancel := context.WithTimeout(ctx, time.Duration(recipe.Limits.Seconds)*time.Second)
	defer cancel()

	gw := &Gateway{
		Router: r.Models,
		Defaults: Defaults{
			CommandModel: req.Model, CommandNumCtx: req.NumCtx,
			RecipeModel: recipe.Model, RecipeOptions: recipe.Options,
		},
	}
	envTable := NewEnvTable(r.Getenv, r.Tools.EnvAllow)
	if len(recipe.Env) > 0 {
		entries := map[string]string{}
		for _, e := range recipe.Env {
			entries[e.Name] = e.Value
		}
		envTable = envTable.With(LayerRecipe, entries)
	}

	start := now()
	totals := &Totals{}

	// A panic is a bug in the engine, not a recipe failure - but it should still end as a traced
	// run with an id the operator can quote, rather than a Go stack trace on their terminal.
	defer func() {
		if p := recover(); p != nil {
			root.Emit("run.crashed", map[string]any{
				"panic": fmt.Sprint(p), "stack": string(debug.Stack()),
			})
			root.Emit("run.finished", map[string]any{
				"status": "failure", "message": fmt.Sprintf("internal error: %v", p),
				"steps": totals.Steps, "modelCalls": totals.ModelCalls,
			})
			fmt.Fprintf(os.Stderr, "loom: internal error in run %s: %v\n", runID, p)
		}
	}()

	out, status, message, err := r.runRecipe(deadline, recipe, inputs, &runContext{
		req: req, runID: runID, workspace: ws.Rel, tempDir: tempDir,
		budget: budget, gateway: gw, env: envTable, totals: totals,
		scope: root.Enter(recipe.Name), depth: 0,
	})

	totals.Steps = budget.Steps()
	totals.Elapsed = now().Sub(start)
	res.Totals = *totals
	res.Output = out
	res.Status, res.Message = status, message

	switch {
	case err == nil:
		// settled below
	case ctx.Err() != nil:
		res.Status, res.Message, res.Interrupted = recipes.ExitFailure, "interrupted", true
	case deadline.Err() == context.DeadlineExceeded:
		res.Status = recipes.ExitFailure
		res.Message = fmt.Sprintf("budget: time - the run reached its limit of %ds", recipe.Limits.Seconds)
	default:
		res.Status, res.Message = recipes.ExitFailure, err.Error()
	}

	root.Emit("run.finished", map[string]any{
		"status": res.Status.String(), "message": res.Message,
		"steps": totals.Steps, "modelCalls": totals.ModelCalls,
		"tokens": totals.PromptTokens + totals.ReplyTokens, "toolRuns": totals.ToolRuns,
		"repairs": totals.Repairs, "ms": totals.Elapsed.Milliseconds(),
	})
	return res
}

// runContext is what one recipe's run carries.
type runContext struct {
	req       Request
	runID     string
	workspace string
	tempDir   string
	budget    *Budget
	gateway   *Gateway
	env       *EnvTable
	totals    *Totals
	scope     TraceScope
	depth     int
}

// runRecipe is the loop. Only this moves the cursor; an executor reports what happened.
func (r *Runner) runRecipe(ctx context.Context, recipe *recipes.Recipe, inputs map[string]string,
	rc *runContext) (*StepOutput, recipes.ExitStatus, string, error) {

	state := NewRunState(inputs, rc.workspace, rc.runID)
	rc.scope.Emit("recipe.entered", map[string]any{"recipe": recipe.Name, "inputs": inputNames(inputs)})

	i := 0
	for i < len(recipe.Steps) {
		step := recipe.Steps[i]
		c := step.Common()
		if ctx.Err() != nil {
			return nil, recipes.ExitFailure, "interrupted", ctx.Err()
		}
		if err := rc.budget.CountStep(); err != nil {
			return nil, recipes.ExitFailure, err.Error(), err
		}

		stepTrace := rc.scope.ForStep(c.ID)
		stepTrace.Emit("step.started", map[string]any{"step": c.ID, "kind": step.Kind()})

		env := &StepEnv{
			Recipe: recipe,
			Scope: Scope{
				Values: state, Root: rc.req.Root,
				Env:   func(n string) (string, bool) { return rc.env.Get(n) },
				Index: indexFor(rc.req.Root, step),
				Trace: stepTrace,
			},
			Env: rc.env, Tools: r.Tools, Models: rc.gateway, Trace: stepTrace,
			Budget: rc.budget, Root: rc.req.Root, RunID: rc.runID, TempDir: rc.tempDir,
			Totals: rc.totals,
			Call:   r.caller(rc),
		}

		result, err := RunStep(ctx, step, env)
		if err != nil {
			// Budget and cancellation end the whole run, whatever the nesting.
			return nil, recipes.ExitFailure, errMessage(err), err
		}
		// A tool step may have added exports, which the next step should see.
		rc.env = env.Env

		next := ""
		switch {
		case result.Exited:
			if result.Output != nil {
				state.Set(c.ID, result.Output)
			}
			stepTrace.Emit("step.finished", map[string]any{
				"step": c.ID, "kind": step.Kind(), "result": "exited",
				"status": result.Status.String(), "message": result.Message,
			})
			rc.scope.Emit("recipe.exited", map[string]any{
				"recipe": recipe.Name, "status": result.Status.String(), "message": result.Message})
			return result.Output, result.Status, result.Message, nil

		case result.Failed:
			if result.Output != nil {
				state.Set(c.ID, result.Output)
			}
			if c.OnFail == "" {
				stepTrace.Emit("step.finished", map[string]any{
					"step": c.ID, "kind": step.Kind(), "result": "failed", "message": result.Message})
				msg := fmt.Sprintf("step %q: %s", c.ID, result.Message)
				rc.scope.Emit("recipe.exited", map[string]any{
					"recipe": recipe.Name, "status": "failure", "message": msg})
				return result.Output, recipes.ExitFailure, msg, nil
			}
			next = c.OnFail
			stepTrace.Emit("step.finished", map[string]any{
				"step": c.ID, "kind": step.Kind(), "result": "failed",
				"next": next, "message": result.Message})

		default:
			if result.Output != nil {
				state.Set(c.ID, result.Output)
			}
			next = result.RouteTo
			if next == "" {
				next = c.Goto
			}
			shown := next
			if shown == "" && i+1 < len(recipe.Steps) {
				shown = recipe.Steps[i+1].Common().ID
			}
			stepTrace.Emit("step.finished", map[string]any{
				"step": c.ID, "kind": step.Kind(), "result": "succeeded", "next": shown})
		}

		if next == "" {
			i++
			continue
		}
		j := recipe.IndexOf(next)
		if j <= i {
			// Lint guarantees forward routes, so this is a bug rather than a recipe problem.
			return nil, recipes.ExitFailure,
				fmt.Sprintf("internal error: step %q routed backward to %q", c.ID, next), nil
		}
		i = j
	}

	// Ran off the end.
	out := state.MostRecentOutput()
	rc.scope.Emit("recipe.exited", map[string]any{"recipe": recipe.Name, "status": "success"})
	return out, recipes.ExitSuccess, "", nil
}

// caller returns the function a step uses to run a child recipe.
func (r *Runner) caller(rc *runContext) RecipeCaller {
	return func(ctx context.Context, name string, inputs map[string]string, env *StepEnv) (StepResult, error) {
		if rc.depth+1 > MaxDepth {
			return StepResult{Failed: true, Message: fmt.Sprintf("recipe calls go more than %d deep", MaxDepth)}, nil
		}
		child, ok := r.Recipes.Find(name)
		if !ok {
			return StepResult{Failed: true, Message: fmt.Sprintf("no recipe named %q", name)}, nil
		}
		// Defaults fill what the call did not name.
		for _, in := range child.Inputs {
			if _, given := inputs[in.Name]; !given && in.HasDef {
				inputs[in.Name] = in.Default
			}
		}
		for _, in := range child.Inputs {
			if _, given := inputs[in.Name]; !given {
				return StepResult{Failed: true,
					Message: fmt.Sprintf("recipe %q needs input %q", name, in.Name)}, nil
			}
		}
		sub := *rc
		sub.scope = rc.scope.Enter(name)
		sub.depth = rc.depth + 1
		// A child keeps the caller's model and options unless it names its own.
		gw := *rc.gateway
		if child.Model != "" {
			gw.Defaults.RecipeModel = child.Model
		}
		gw.Defaults.RecipeOptions = child.Options.Over(rc.gateway.Defaults.RecipeOptions)
		sub.gateway = &gw

		out, status, message, err := r.runRecipe(ctx, child, inputs, &sub)
		if err != nil {
			return StepResult{}, err
		}
		rc.env = sub.env
		if status == recipes.ExitFailure {
			return StepResult{Failed: true, Output: out, Message: message}, nil
		}
		return StepResult{Output: out}, nil
	}
}

// indexFor loads the index for whatever corpus this step searches, when there is one.
func indexFor(root string, step recipes.Step) *search.Index {
	g, ok := step.(*recipes.GenerateStep)
	if !ok {
		return nil
	}
	for _, nb := range g.Context {
		if nb.Binding.Kind != recipes.BindFind {
			continue
		}
		if ix, err := search.LoadIndex(root, nb.Binding.Path.Rel); err == nil && ix != nil {
			return ix
		}
	}
	return nil
}

func errMessage(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func inputNames(inputs map[string]string) map[string]int {
	out := map[string]int{}
	for k, v := range inputs {
		out[k] = len(v)
	}
	return out
}

// SplitInputs fills a recipe's inputs from the command line.
//
// Every input but the last takes one word; the last takes the rest. An input with a default is
// never filled positionally - it is optional, so only --in names it.
func SplitInputs(recipe *recipes.Recipe, words []string, named map[string]string, appendText string) (map[string]string, error) {
	out := map[string]string{}
	for name, v := range named {
		if !recipe.HasInput(name) {
			return nil, fmt.Errorf("--in %s: recipe %q has no input %q (it takes: %s)",
				name, recipe.Name, name, strings.Join(recipe.InputNames(), ", "))
		}
		out[name] = v
	}

	var positional []recipes.Input
	for _, in := range recipe.Inputs {
		if _, given := out[in.Name]; given || in.HasDef {
			continue
		}
		positional = append(positional, in)
	}

	for i, in := range positional {
		if len(words) == 0 {
			break
		}
		if i == len(positional)-1 {
			out[in.Name] = strings.Join(words, " ")
			words = nil
			break
		}
		out[in.Name], words = words[0], words[1:]
	}
	if len(words) > 0 {
		return nil, fmt.Errorf("too many words for %q; name the rest with --in", recipe.Name)
	}

	for _, in := range recipe.Inputs {
		if _, given := out[in.Name]; given {
			continue
		}
		if in.HasDef {
			out[in.Name] = in.Default
			continue
		}
		return nil, fmt.Errorf("recipe %q needs input %q. Usage: loom run %s %s",
			recipe.Name, in.Name, recipe.Name, usageOf(recipe))
	}

	// -f text joins the last input, separated by a blank line.
	if appendText != "" && len(recipe.Inputs) > 0 {
		last := recipe.Inputs[len(recipe.Inputs)-1].Name
		if out[last] == "" {
			out[last] = appendText
		} else {
			out[last] = out[last] + "\n\n" + appendText
		}
	}
	return out, nil
}

func usageOf(recipe *recipes.Recipe) string {
	parts := make([]string, 0, len(recipe.Inputs))
	for _, in := range recipe.Inputs {
		if in.HasDef {
			parts = append(parts, "[--in "+in.Name+"=...]")
			continue
		}
		parts = append(parts, "<"+in.Name+">")
	}
	return strings.Join(parts, " ")
}
