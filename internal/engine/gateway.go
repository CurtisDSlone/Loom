package engine

// file-kw: model call gateway precedence window budget summarize trace prompt settings profile

import (
	"context"
	"fmt"
	"time"

	"github.com/CurtisDSlone/loom/internal/model"
	"github.com/CurtisDSlone/loom/internal/recipes"
)

// ModelCall is one request from a step.
type ModelCall struct {
	Instruction string
	Items       []ResolvedItem
	Model       string
	Options     recipes.Options
	Schema      *model.Schema
	Repair      *RepairContext
	Trace       TraceScope
	Budget      *Budget
	Totals      *Totals
}

// RepairContext is what a repair adds: the attempt that failed and what the check said.
type RepairContext struct {
	Attempt     string
	CheckOutput string
}

// Gateway is the one way a step reaches a model: it settles which model and which settings, makes
// the context fit, spends the budget, and traces all of it.
//
// A step never talks to a provider directly, so there is one place where a call can be counted,
// bounded and recorded.
type Gateway struct {
	Router   model.Clients
	Defaults Defaults
	Live     func(scope, delta string)
}

// Defaults are the settings a step inherits, most specific first.
type Defaults struct {
	CommandModel  string // -m
	CommandNumCtx int    // --ctx
	RecipeModel   string
	RecipeOptions recipes.Options
	ConfigModel   string
}

// resolveModel settles which profile answers this call.
//
// Precedence: the step's own model, then -m, then the recipe's, then the configured default. A
// step that names its own model keeps it even under -m, because a recipe that routes with a cheap
// model and writes with an expensive one means both on purpose.
func (g *Gateway) resolveModel(stepModel string) (string, error) {
	for _, candidate := range []string{stepModel, g.Defaults.CommandModel, g.Defaults.RecipeModel, g.Defaults.ConfigModel} {
		if candidate != "" {
			return candidate, nil
		}
	}
	if d := g.Router.Default(); d != "" {
		return d, nil
	}
	return "", fmt.Errorf("no model is configured; name one in models.json, the recipe, or with -m")
}

// Generate makes the call and returns the reply text.
func (g *Gateway) Generate(ctx context.Context, call ModelCall) (string, error) {
	name, err := g.resolveModel(call.Model)
	if err != nil {
		return "", err
	}
	client, window, err := g.Router.For(name)
	if err != nil {
		return "", err
	}

	opts := call.Options.Over(g.Defaults.RecipeOptions)
	if g.Defaults.CommandNumCtx > 0 {
		window = g.Defaults.CommandNumCtx
	}
	if opts.NumCtx != nil {
		window = *opts.NumCtx
	}

	reserve := ReplyReserve
	if opts.NumPredict != nil && *opts.NumPredict > reserve {
		reserve = *opts.NumPredict
	}

	// The budget is checked before the call, so it stops the call rather than reporting it after
	// the tokens are already spent.
	if call.Budget != nil {
		if err := call.Budget.EnsureTokensLeft(); err != nil {
			return "", err
		}
	}

	fitted, err := Fit(call.Instruction, call.Items, window, reserve, g.summarizer(ctx, client, name))
	if err != nil {
		return "", err
	}
	if len(fitted.Actions) > 0 {
		names := make([]string, 0, len(fitted.Actions))
		for _, a := range fitted.Actions {
			names = append(names, fmt.Sprintf("%s:%s", a.Name, a.Note))
		}
		call.Trace.Emit("fit.planned", map[string]any{
			"before": fitted.Tokens, "after": fitted.Prompt.Tokens(), "actions": names, "window": window,
		})
	}

	prompt := fitted.Prompt
	if call.Repair != nil {
		prompt = RepairPrompt(prompt, call.Repair.Attempt, call.Repair.CheckOutput)
	}

	call.Trace.Emit("prompt.assembled", map[string]any{
		"system": prompt.System, "input": prompt.Input,
	})
	call.Trace.Emit("model.called", map[string]any{
		"model": name, "promptTokens": prompt.Tokens(), "window": window,
		"schema": call.Schema != nil,
	})

	start := time.Now()
	reply, err := client.Generate(ctx, model.Request{
		System: prompt.System, Input: prompt.Input,
		NumCtx: window, Temperature: opts.Temperature, NumPredict: opts.NumPredict,
		Schema: call.Schema,
	})
	if err != nil {
		return "", err
	}
	if call.Totals != nil {
		call.Totals.ModelCalls++
		call.Totals.PromptTokens += reply.PromptTokens
		call.Totals.ReplyTokens += reply.ReplyTokens
	}
	if call.Budget != nil {
		call.Budget.AddTokens(reply.PromptTokens + reply.ReplyTokens)
	}
	// Thinking is shown and traced but never becomes output or context.
	if reply.Thinking != "" {
		call.Trace.Emit("model.thinking", map[string]any{"text": CleanTerminal(reply.Thinking)})
	}
	call.Trace.Emit("model.replied", map[string]any{
		"replyTokens": reply.ReplyTokens, "promptTokens": reply.PromptTokens,
		"ms": time.Since(start).Milliseconds(), "finish": reply.FinishReason,
	})
	return reply.Text, nil
}

// summarizer lets the fit stage compress a document with the same model the call will use.
func (g *Gateway) summarizer(ctx context.Context, client model.Client, name string) Summarizer {
	return &modelSummarizer{ctx: ctx, client: client}
}

type modelSummarizer struct {
	ctx    context.Context
	client model.Client
}

// MaxSummaryChunks bounds how much a summarize policy can cost. Past this the document is too big
// to be worth compressing a piece at a time, and the note says what was left out.
const MaxSummaryChunks = 8

func (m *modelSummarizer) Summarize(text string, targetTokens int) (string, error) {
	const instruction = "Summarize the text for another model to use as reference. " +
		"Keep names, signatures, constants and rules exactly as written. Drop prose and examples. " +
		"Answer with the summary alone."

	chunks := chunkText(text, MaxSummaryChunks)
	var out []string
	for _, c := range chunks {
		reply, err := m.client.Generate(m.ctx, model.Request{
			System: instruction,
			Input:  c,
		})
		if err != nil {
			return "", err
		}
		out = append(out, reply.Text)
	}
	joined := ""
	for i, s := range out {
		if i > 0 {
			joined += "\n\n"
		}
		joined += s
	}
	if len(chunks) == MaxSummaryChunks {
		joined += "\n\n[the document was longer than could be summarized; the end is not included]"
	}
	return joined, nil
}

// chunkText splits on paragraph boundaries into at most max pieces.
func chunkText(s string, max int) []string {
	const perChunk = 8000
	if len(s) <= perChunk {
		return []string{s}
	}
	var out []string
	for len(s) > 0 && len(out) < max {
		n := perChunk
		if n > len(s) {
			n = len(s)
		} else {
			// Prefer a paragraph break so a chunk is a whole thought.
			if i := lastIndexOf(s[:n], "\n\n"); i > perChunk/2 {
				n = i
			}
		}
		out = append(out, s[:n])
		s = s[n:]
	}
	return out
}

func lastIndexOf(s, sub string) int {
	for i := len(s) - len(sub); i >= 0; i-- {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
