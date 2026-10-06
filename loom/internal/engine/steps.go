package engine

// file-kw: step executor generate tool choose branch recipe foreach exit check repair fills extract route

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/CurtisDSlone/loom/internal/model"
	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/tools"
)

// StepResult is what a step hands back. An executor reports what happened; only the run loop moves
// the cursor, and only choose and branch name where to go - by a target the recipe already wrote.
type StepResult struct {
	Output  *StepOutput
	RouteTo string

	Failed  bool
	Message string

	Exited bool
	Status recipes.ExitStatus
}

// StepEnv is what a step may use. Nothing else: an executor never opens a file, starts a process
// or calls a model directly, which is what makes every one of them testable with fakes.
type StepEnv struct {
	Recipe  *recipes.Recipe
	Scope   Scope
	Env     *EnvTable
	Tools   *tools.Catalog
	Models  *Gateway
	Trace   TraceScope
	Budget  *Budget
	Root    string
	RunID   string
	TempDir string
	Call    RecipeCaller
	Totals  *Totals
}

// RecipeCaller runs a child recipe. It is an interface so a step never knows about the run loop.
type RecipeCaller func(ctx context.Context, name string, inputs map[string]string, env *StepEnv) (StepResult, error)

// RunStep dispatches to the executor for this kind.
func RunStep(ctx context.Context, s recipes.Step, env *StepEnv) (StepResult, error) {
	switch st := s.(type) {
	case *recipes.GenerateStep:
		return runGenerate(ctx, st, env)
	case *recipes.ToolStep:
		return runToolStep(ctx, st, env)
	case *recipes.ChooseStep:
		return runChoose(ctx, st, env)
	case *recipes.BranchStep:
		return runBranch(ctx, st, env)
	case *recipes.RecipeStep:
		return runRecipeStep(ctx, st, env)
	case *recipes.ForeachStep:
		return runForeach(ctx, st, env)
	case *recipes.ExitStep:
		return runExit(st, env)
	}
	return StepResult{}, fmt.Errorf("no executor for %T", s)
}

// fail turns a gateway error into a step failure, which the recipe's on_fail can route around.
func fail(format string, a ...any) StepResult {
	return StepResult{Failed: true, Message: fmt.Sprintf(format, a...)}
}

func runGenerate(ctx context.Context, s *recipes.GenerateStep, env *StepEnv) (StepResult, error) {
	instruction, err := loadInstruction(s.Instruction, s.InstructionFile, env)
	if err != nil {
		return fail("%v", err), nil
	}
	items, err := ResolveContext(s.Context, env.Scope)
	if err != nil {
		return fail("%v", err), nil
	}
	traceContext(env, items)

	var schema *model.Schema
	var tool *tools.Tool
	if s.Fills != "" {
		t, ok := env.Tools.Find(s.Fills)
		if !ok {
			return fail("no tool named %q", s.Fills), nil
		}
		tool, schema = t, FillsSchema(t)
	}

	text, err := env.Models.Generate(ctx, ModelCall{
		Instruction: instruction, Items: items, Model: s.Model, Options: s.Options,
		Schema: schema, Trace: env.Trace, Budget: env.Budget, Totals: env.Totals,
	})
	if err != nil {
		if ctx.Err() != nil {
			return StepResult{}, err
		}
		if be, ok := err.(*BudgetError); ok {
			return StepResult{}, be
		}
		return fail("%v", err), nil
	}

	out, err := buildOutput(text, s.Extract, tool)
	if s.Fills != "" {
		// Whether the reply parsed as the tool's arguments, and why not when it did not. A schema
		// failure is otherwise only visible as a step failure with no record of what came back.
		fields := map[string]any{"tool": s.Fills, "ok": err == nil}
		if err != nil {
			fields["error"] = err.Error()
		}
		env.Trace.Emit("reply.checked", fields)
	}
	if err != nil {
		return fail("%v", err), nil
	}

	if s.Check != nil {
		return runCheck(ctx, s, instruction, items, out, env)
	}
	return StepResult{Output: out}, nil
}

// buildOutput applies extract, and for a fills step parses and checks the JSON.
func buildOutput(text string, extract recipes.Extract, tool *tools.Tool) (*StepOutput, error) {
	if extract == recipes.ExtractCodeBlock {
		text = ExtractCodeBlock(text)
	}
	out := &StepOutput{Text: text}
	if tool == nil {
		return out, nil
	}
	v, err := ParseStrict(text)
	if err != nil {
		return nil, fmt.Errorf("the reply should be arguments for %s: %v", tool.Name, err)
	}
	values, err := FillValues(v)
	if err != nil {
		return nil, err
	}
	// The same check the runner will make, made now so the failure names the step rather than
	// the tool.
	obj, _ := v.(map[string]any)
	for _, a := range tool.Args {
		val, given := values[a.Name]
		if !given || val == "" {
			if a.Required && !a.HasDefault {
				return nil, fmt.Errorf("the reply has no value for %q", a.Name)
			}
			// A defaulted argument the model left out is filled in here, not just when the tool
			// runs. A later step reads <id>.<arg>, and a field that exists for the tool but not
			// for the recipe would fail a step over a value that was never in doubt.
			if a.HasDefault && obj != nil {
				obj[a.Name] = a.Default
			}
			continue
		}
		if !a.Matches(val) {
			return nil, fmt.Errorf("%q is not a valid value for %q", val, a.Name)
		}
	}
	out.JSON = v
	return out, nil
}

// runCheck runs the step's check and, when it fails, repairs a bounded number of times.
func runCheck(ctx context.Context, s *recipes.GenerateStep, instruction string,
	items []ResolvedItem, out *StepOutput, env *StepEnv) (StepResult, error) {

	chk := s.Check
	tool, ok := env.Tools.Find(chk.Tool)
	if !ok {
		return fail("no tool named %q", chk.Tool), nil
	}
	repairInstruction := instruction
	if chk.Repair.Instruction != "" || chk.Repair.InstructionFile != "" {
		ri, err := loadInstruction(chk.Repair.Instruction, chk.Repair.InstructionFile, env)
		if err != nil {
			return fail("%v", err), nil
		}
		repairInstruction = ri
	}

	for attempt := 0; ; attempt++ {
		res, checkErr := runCheckOnce(ctx, chk, tool, out, env)
		if ctx.Err() != nil {
			return StepResult{}, ctx.Err()
		}
		passed := checkErr == nil
		env.Trace.Emit("check.result", map[string]any{
			"tool": chk.Tool, "passed": passed, "attempt": attempt + 1,
			"output": CleanTerminal(truncate(res.Output(), 2000)),
		})
		if passed {
			return StepResult{Output: out}, nil
		}
		if attempt >= chk.Repair.Attempts {
			// The step keeps its output: an operator debugging a failure needs the last attempt,
			// and the exit that carries it is often the point of on_fail.
			return StepResult{Failed: true, Output: out,
				Message: fmt.Sprintf("check %s failed: %s", chk.Tool, firstLineOf(res.Output()))}, nil
		}
		env.Trace.Emit("repair.started", map[string]any{"attempt": attempt + 1, "of": chk.Repair.Attempts})
		env.Totals.Repairs++

		text, err := env.Models.Generate(ctx, ModelCall{
			Instruction: repairInstruction, Items: items, Model: s.Model, Options: s.Options,
			Repair: &RepairContext{Attempt: out.Text, CheckOutput: res.Output()},
			Trace:  env.Trace, Budget: env.Budget, Totals: env.Totals,
		})
		if err != nil {
			if ctx.Err() != nil {
				return StepResult{}, err
			}
			if be, ok := err.(*BudgetError); ok {
				return StepResult{}, be
			}
			// A repair that cannot run leaves the step with what it had.
			return StepResult{Failed: true, Output: out, Message: fmt.Sprintf("repair: %v", err)}, nil
		}
		var tool2 *tools.Tool
		if s.Fills != "" {
			tool2, _ = env.Tools.Find(s.Fills)
		}
		next, err := buildOutput(text, s.Extract, tool2)
		if err != nil {
			return StepResult{Failed: true, Output: out, Message: fmt.Sprintf("repair: %v", err)}, nil
		}
		// The same attempt again would get the same verdict: the model has nothing new, so the
		// remaining repairs are not spent on it.
		if next.Text == out.Text {
			env.Trace.Emit("repair.repeated", map[string]any{"attempt": attempt + 1})
			return StepResult{Failed: true, Output: out,
				Message: fmt.Sprintf("check %s failed: the repair repeated the attempt: %s", chk.Tool, firstLineOf(res.Output()))}, nil
		}
		out = next
	}
}

func runCheckOnce(ctx context.Context, chk *recipes.Check, tool *tools.Tool,
	out *StepOutput, env *StepEnv) (ToolResult, error) {

	// A check reads the attempt being checked, which is the one place a step sees its own output.
	scope := env.Scope
	scope.Values = &overlayValues{Values: env.Scope.Values, stepID: currentStepID(env), output: out}

	values, err := resolveArgs(chk.Args, scope)
	if err != nil {
		return ToolResult{}, err
	}
	stdin := ""
	if chk.Stdin != nil {
		v, err := ResolveValue(*chk.Stdin, "check.stdin", scope)
		if err != nil {
			return ToolResult{}, err
		}
		stdin = v.Text
	}
	return runToolProcess(ctx, tool, values, stdin, env)
}

// currentStepID is the step the trace scope is on.
func currentStepID(env *StepEnv) string {
	s := env.Trace.Scope()
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}

func runToolStep(ctx context.Context, s *recipes.ToolStep, env *StepEnv) (StepResult, error) {
	tool, ok := env.Tools.Find(s.Tool)
	if !ok {
		return fail("no tool named %q", s.Tool), nil
	}
	values, err := resolveArgs(s.Args, env.Scope)
	if err != nil {
		return fail("%v", err), nil
	}
	stdin := ""
	if s.Stdin != nil {
		v, err := ResolveValue(*s.Stdin, "stdin", env.Scope)
		if err != nil {
			return fail("%v", err), nil
		}
		stdin = v.Text
	}
	stepEnv := env
	if len(s.Env) > 0 {
		entries := map[string]string{}
		for _, e := range s.Env {
			entries[e.Name] = e.Value
		}
		cp := *env
		cp.Env = env.Env.With(LayerStep, entries)
		stepEnv = &cp
	}
	res, err := runToolProcess(ctx, tool, values, stdin, stepEnv)
	if ctx.Err() != nil {
		return StepResult{}, ctx.Err()
	}
	out := &StepOutput{Text: res.Output()}
	if tool.Output == tools.OutputJSON && err == nil {
		v, perr := ParseStrict(res.Stdout)
		if perr != nil {
			return fail("tool %s should produce JSON: %v", tool.Name, perr), nil
		}
		out.JSON = v
	}
	if err != nil {
		return StepResult{Failed: true, Output: out, Message: err.Error()}, nil
	}
	return StepResult{Output: out}, nil
}

// runToolProcess runs a tool and folds its exports into the run's environment.
func runToolProcess(ctx context.Context, tool *tools.Tool, values map[string]string,
	stdin string, env *StepEnv) (ToolResult, error) {

	exp, err := NewExportFile(env.TempDir, env.RunID, tool.Name)
	if err != nil {
		return ToolResult{}, &ToolError{Message: fmt.Sprintf("cannot make an export file: %v", err)}
	}
	defer exp.Remove()

	table := env.Env.WithReserved(env.Root, env.Scope.Root+"/workspace", env.RunID, exp.Path)
	start := time.Now()
	res, runErr := RunTool(ctx, tool, env.Tools, values, stdin, table, env.Root)
	env.Totals.ToolRuns++

	env.Trace.Emit("tool.ran", map[string]any{
		"tool": tool.Name, "exit": res.ExitCode, "ms": time.Since(start).Milliseconds(),
		"argv": res.Argv, "timedOut": res.TimedOut,
	})

	if exports, err := exp.Read(); err == nil && len(exports) > 0 {
		names := make([]string, 0, len(exports))
		for k := range exports {
			names = append(names, k)
		}
		// Names only. A value could be a secret, and a trace is a file an operator shares.
		env.Trace.Emit("env.exported", map[string]any{"tool": tool.Name, "names": names})
		env.Env = env.Env.With(LayerExports, exports)
		res.Exports = exports
	}
	return res, runErr
}

func runChoose(ctx context.Context, s *recipes.ChooseStep, env *StepEnv) (StepResult, error) {
	instruction, err := loadInstruction(s.Instruction, s.InstructionFile, env)
	if err != nil {
		return fail("%v", err), nil
	}
	items, err := ResolveContext(s.Context, env.Scope)
	if err != nil {
		return fail("%v", err), nil
	}
	traceContext(env, items)

	choice, reason := "", ""
	text, err := env.Models.Generate(ctx, ModelCall{
		Instruction: instruction, Items: items, Model: s.Model, Options: s.Options,
		Schema: ChooseSchema(s.Choices), Trace: env.Trace, Budget: env.Budget, Totals: env.Totals,
	})
	if err != nil {
		if ctx.Err() != nil {
			return StepResult{}, err
		}
		if be, ok := err.(*BudgetError); ok {
			return StepResult{}, be
		}
		// The default exists for exactly this: a failed call still has a declared way on.
		env.Trace.Emit("engine.notice", map[string]any{
			"message": fmt.Sprintf("the model call failed (%v); taking the default %q", err, s.Default)})
	} else {
		v, perr := ParseStrict(text)
		if perr == nil {
			if obj, ok := v.(map[string]any); ok {
				choice, _ = obj["choice"].(string)
				reason, _ = obj["reason"].(string)
			}
		}
	}

	target := ""
	var chosen *recipes.Choice
	for i := range s.Choices {
		if s.Choices[i].Key == choice {
			chosen = &s.Choices[i]
			break
		}
	}
	if chosen == nil {
		// Anything not on the list is not a choice. The default is where that goes.
		choice, reason = "", "the model did not pick one of the listed options"
		target = s.Default
	}
	env.Trace.Emit("choice.made", map[string]any{"choice": choice, "reason": reason, "default": chosen == nil})

	out := &StepOutput{Text: choice, JSON: map[string]any{"choice": nullIfEmpty(choice), "reason": reason}}
	if chosen != nil && chosen.Recipe != "" {
		inputs, err := resolveArgs(chosen.Inputs, env.Scope)
		if err != nil {
			return fail("%v", err), nil
		}
		r, err := env.Call(ctx, chosen.Recipe, inputs, env)
		if err != nil {
			return StepResult{}, err
		}
		if r.Failed {
			return StepResult{Failed: true, Output: out, Message: r.Message}, nil
		}
		// The step's output is what the child produced: routing into a recipe to throw its result
		// away would make the call pointless. The choice stays readable as <id>.choice and
		// <id>.reason.
		if r.Output != nil {
			out.Text = r.Output.Text
		}
		// A choice that calls a recipe continues after this step.
		return StepResult{Output: out}, nil
	}
	if chosen != nil {
		target = chosen.Goto
	}
	return StepResult{Output: out, RouteTo: target}, nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func runBranch(ctx context.Context, s *recipes.BranchStep, env *StepEnv) (StepResult, error) {
	v, err := ResolveValue(s.Value, "value", env.Scope)
	if err != nil {
		return fail("%v", err), nil
	}
	value := strings.TrimSpace(v.Text)

	var target recipes.BranchTarget
	matched := ""
	found := false
	for _, c := range s.Cases {
		// Exact, case-sensitive: a case key is literal text the operator wrote.
		if c.Key == value {
			target, matched, found = c.Target, c.Key, true
			break
		}
	}
	if !found {
		target = s.Default
	}
	env.Trace.Emit("branch.taken", map[string]any{"value": value, "case": matched, "default": !found})

	out := &StepOutput{Text: value, JSON: map[string]any{"value": value, "case": nullIfEmpty(matched)}}
	if target.Recipe != "" {
		inputs, err := resolveArgs(target.Inputs, env.Scope)
		if err != nil {
			return fail("%v", err), nil
		}
		r, err := env.Call(ctx, target.Recipe, inputs, env)
		if err != nil {
			return StepResult{}, err
		}
		if r.Failed {
			return StepResult{Failed: true, Output: out, Message: r.Message}, nil
		}
		// As with choose: the step's output is what the child produced, and the matched case
		// stays readable as <id>.case.
		if r.Output != nil {
			out.Text = r.Output.Text
		}
		return StepResult{Output: out}, nil
	}
	return StepResult{Output: out, RouteTo: target.Goto}, nil
}

func runRecipeStep(ctx context.Context, s *recipes.RecipeStep, env *StepEnv) (StepResult, error) {
	inputs, err := resolveArgs(s.Inputs, env.Scope)
	if err != nil {
		return fail("%v", err), nil
	}
	// An input the child declares and the parent has by the same name passes through.
	passThrough(inputs, s.Recipe, env)
	r, err := env.Call(ctx, s.Recipe, inputs, env)
	if err != nil {
		return StepResult{}, err
	}
	if r.Failed {
		return StepResult{Failed: true, Output: r.Output, Message: r.Message}, nil
	}
	return StepResult{Output: r.Output}, nil
}

// passThrough fills a child's inputs from the parent's own, by name.
func passThrough(inputs map[string]string, child string, env *StepEnv) {
	for _, in := range env.Recipe.Inputs {
		if _, given := inputs[in.Name]; given {
			continue
		}
		if v, ok := env.Scope.Values.Input(in.Name); ok {
			inputs[in.Name] = v
		}
	}
}

func runForeach(ctx context.Context, s *recipes.ForeachStep, env *StepEnv) (StepResult, error) {
	v, err := ResolveValue(s.Items, "items", env.Scope)
	if err != nil {
		return fail("%v", err), nil
	}
	// A cut list is not a shorter list: acting on the part that survived would do less than the
	// recipe asked, silently.
	if v.Truncated {
		return fail("the items list was cut at %d characters, so it is not the whole list", s.Items.MaxChars), nil
	}
	items := SplitItems(v.Text)
	if len(items) > s.MaxItems {
		return fail("%d items, more than the %d this step allows", len(items), s.MaxItems), nil
	}
	env.Trace.Emit("foreach.items", map[string]any{"count": len(items)})

	type itemResult struct {
		Item    string `json:"item"`
		Status  string `json:"status"`
		Output  string `json:"output"`
		Message string `json:"message"`
	}
	var results []itemResult
	var succeeded []string
	anyFailed := false

	for idx, item := range items {
		// One event per item: on a twenty-item loop the operator otherwise watches a blank console
		// until the whole thing finishes.
		env.Trace.Emit("foreach.item", map[string]any{
			"index": idx + 1, "count": len(items), "item": truncate(item, 200),
		})
		scope := env.Scope
		if rs, ok := env.Scope.Values.(*RunState); ok {
			scope.Values = rs.WithItem(item)
		}
		itemEnv := *env
		itemEnv.Scope = scope

		inputs, err := resolveArgs(s.Inputs, scope)
		if err != nil {
			anyFailed = true
			results = append(results, itemResult{Item: item, Status: "failure", Message: err.Error()})
			if s.OnItemFail == recipes.ItemFailStop {
				break
			}
			continue
		}
		r, err := env.Call(ctx, s.Recipe, inputs, &itemEnv)
		if err != nil {
			return StepResult{}, err
		}
		if r.Failed {
			anyFailed = true
			env.Trace.Emit("foreach.item", map[string]any{
				"index": idx + 1, "count": len(items), "item": truncate(item, 200),
				"status": "failure", "message": r.Message,
			})
			results = append(results, itemResult{Item: item, Status: "failure", Message: r.Message})
			if s.OnItemFail == recipes.ItemFailStop {
				break
			}
			continue
		}
		text := ""
		if r.Output != nil {
			text = r.Output.Text
		}
		results = append(results, itemResult{Item: item, Status: "success", Output: text})
		succeeded = append(succeeded, text)
	}

	raw, _ := json.Marshal(results)
	var parsed any
	_ = json.Unmarshal(raw, &parsed)
	out := &StepOutput{Text: strings.Join(succeeded, "\n\n"), JSON: parsed}
	if anyFailed {
		return StepResult{Failed: true, Output: out, Message: "an item failed"}, nil
	}
	return StepResult{Output: out}, nil
}

func runExit(s *recipes.ExitStep, env *StepEnv) (StepResult, error) {
	out := env.Scope.Values.MostRecentOutput()
	if s.Output != nil {
		v, err := ResolveValue(*s.Output, "output", env.Scope)
		if err != nil {
			return fail("%v", err), nil
		}
		out = &StepOutput{Text: v.Text, JSON: v.JSON}
	}
	return StepResult{Exited: true, Status: s.Status, Message: s.Message, Output: out}, nil
}

// resolveArgs turns named bindings into string values.
func resolveArgs(args []recipes.NamedBinding, sc Scope) (map[string]string, error) {
	out := map[string]string{}
	for _, nb := range args {
		v, err := ResolveValue(nb.Binding, nb.Name, sc)
		if err != nil {
			return nil, err
		}
		out[nb.Name] = v.Text
	}
	return out, nil
}

func loadInstruction(text, file string, env *StepEnv) (string, error) {
	if text != "" {
		return text, nil
	}
	if file == "" {
		return "", fmt.Errorf("the step has no instruction")
	}
	b, err := readRooted(env.Root, file)
	if err != nil {
		return "", fmt.Errorf("instruction_file: %v", err)
	}
	return string(b), nil
}

func traceContext(env *StepEnv, items []ResolvedItem) {
	for _, it := range items {
		env.Trace.Emit("context.bound", map[string]any{
			"name": it.Name, "source": it.Value.Source, "chars": len(it.Value.Text),
			"tokens": EstimateTokens(it.Value.Text), "truncated": it.Value.Truncated,
			"originalChars": it.Value.OriginalChars,
		})
	}
}

// ExtractCodeBlock keeps the first fenced block, or the reply unchanged when there is none.
//
// Measured: a local model fenced its code in 3 of 3 runs even when told not to.
func ExtractCodeBlock(s string) string {
	lines := strings.Split(s, "\n")
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			start = i
			break
		}
	}
	if start < 0 {
		return s
	}
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
			return strings.Join(lines[start+1:i], "\n")
		}
	}
	return s
}

// SplitItems turns a resolved value into canonical items.
//
// A JSON array uses its elements. Otherwise one item per line, with a leading list marker removed,
// so a model's bulleted list and a tool's plain lines both work.
func SplitItems(text string) []string {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "[") {
		var arr []any
		if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
			out := make([]string, 0, len(arr))
			for _, v := range arr {
				if s, ok := v.(string); ok {
					out = append(out, s)
					continue
				}
				out = append(out, TextOf(v))
			}
			return out
		}
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimSpace(stripMarker(line))
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

func stripMarker(line string) string {
	for _, m := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(line, m) {
			return line[len(m):]
		}
	}
	// A numbered marker: "1. " or "1) ".
	i := 0
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(line) && (line[i] == '.' || line[i] == ')') && line[i+1] == ' ' {
		return line[i+2:]
	}
	return line
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
