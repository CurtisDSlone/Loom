package engine

// file-kw: model call gateway precedence window budget summarize trace prompt settings profile

import (
	"context"
	"fmt"
	"strings"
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
	Purpose     string // "step" by default, "summarize" for a fit-stage call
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

	// The reserve is what the reply may spend, and it is ALWAYS sent: a server told nothing keeps
	// generating until it runs into the window and shifts the context out from under itself, with
	// no sign in the reply that it happened.
	reserve := ReserveFor(window)
	if opts.NumPredict != nil && *opts.NumPredict > 0 {
		reserve = *opts.NumPredict
	}
	numPredict := reserve

	// The budget is checked before the call, so it stops the call rather than reporting it after
	// the tokens are already spent.
	if call.Budget != nil {
		if err := call.Budget.EnsureTokensLeft(); err != nil {
			return "", err
		}
	}

	fitted, err := Fit(call.Instruction, call.Items, window, reserve, g.summarizer(ctx, client, call.Trace))
	if err != nil {
		return "", err
	}
	if len(fitted.Actions) > 0 {
		names := make([]string, 0, len(fitted.Actions))
		for _, a := range fitted.Actions {
			names = append(names, fmt.Sprintf("%s:%s", a.Name, a.Note))
		}
		acts := make([]map[string]any, 0, len(fitted.Actions))
		for _, a := range fitted.Actions {
			acts = append(acts, map[string]any{
				"name": a.Name, "verb": a.Policy.String(), "before": a.Before, "after": a.After,
			})
		}
		call.Trace.Emit("fit.planned", map[string]any{
			"before": fitted.Tokens, "after": fitted.Prompt.Tokens(), "actions": names,
			"window": window, "reserve": reserve, "fits": fitted.Fitted, "changes": acts,
		})
	}

	prompt := fitted.Prompt
	if call.Repair != nil {
		prompt = RepairPrompt(prompt, call.Repair.Attempt, call.Repair.CheckOutput)
	}

	// A retrieved document can contain a model's own chat-template tokens, and a model reads them
	// as a new conversation turn: a runbook that happens to quote one is a prompt injection nobody
	// wrote on purpose. It warns rather than refuses - the token may be exactly what the document
	// is about - but an operator who sees this knows why a reply went strange.
	for _, tok := range RoleTokensIn(prompt.Input) {
		call.Trace.Emit("model.warning", map[string]any{
			"model": name, "token": tok,
			"message": fmt.Sprintf("the context contains %q, a chat-template token; the model may read what follows as a new turn", tok),
		})
	}

	call.Trace.Emit("prompt.assembled", map[string]any{
		"system": prompt.System, "input": prompt.Input,
	})
	call.Trace.Emit("model.called", map[string]any{
		"model": name, "promptTokens": prompt.Tokens(), "window": window,
		"schema": call.Schema != nil, "purpose": purposeOf(call),
		"options": optionsOf(opts, window, reserve),
	})

	// Stream when something is watching. The chunks go to the terminal as they arrive; the
	// assembled reply is still what the step acts on, so nothing downstream knows the difference.
	var onChunk model.Stream
	if live := call.Trace.Live(); live != nil {
		scope := call.Trace.Scope()
		onChunk = func(c model.Chunk) {
			if c.Thinking != "" {
				live.Thinking(scope, c.Thinking)
			}
			if c.Text != "" {
				live.Reply(scope, c.Text)
			}
		}
		defer live.EndBlock(scope)
	}

	start := time.Now()
	reply, err := client.GenerateStream(ctx, model.Request{
		System: prompt.System, Input: prompt.Input,
		NumCtx: window, Temperature: opts.Temperature, NumPredict: &numPredict,
		Think:  opts.Think,
		Schema: call.Schema,
	}, onChunk)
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
	// promptCut and replyCut are what the window-pressure report is made of. The server does not
	// say it truncated a prompt, so it is inferred: a reported prompt far under what we estimated,
	// or one that lands suspiciously exactly on the window, means the front of it is gone.
	call.Trace.Emit("model.replied", map[string]any{
		"replyTokens": reply.ReplyTokens, "promptTokens": reply.PromptTokens,
		"estSentTokens": prompt.Tokens(), "window": window,
		"ms": time.Since(start).Milliseconds(), "finish": reply.FinishReason,
		"promptCut": looksCut(prompt.Tokens(), reply.PromptTokens, window),
		"replyCut":  reply.Truncated(),
		"purpose":   purposeOf(call),
		// The reply itself, beside the prompt that prompt.assembled records: a run's trace is its
		// receipt, and what the model said is the part that cannot be recomputed.
		"text": reply.Text,
	})
	return reply.Text, nil
}

// roleTokens are the chat-template markers the common instruct formats use. They are matched as
// literal text because that is how they would arrive in a document - the point is to notice one in
// context, not to parse a template.
var roleTokens = []string{
	"<|im_start|>", "<|im_end|>",
	"<|start_header_id|>", "<|end_header_id|>", "<|eot_id|>",
	"<|user|>", "<|assistant|>", "<|system|>",
	"<|endoftext|>", "<|begin_of_text|>",
	"[INST]", "[/INST]", "<<SYS>>", "<</SYS>>",
	"<start_of_turn>", "<end_of_turn>",
	"\n\nHuman:", "\n\nAssistant:",
}

// RoleTokensIn returns the chat-template tokens present in text, each once, in a stable order.
func RoleTokensIn(text string) []string {
	var found []string
	for _, t := range roleTokens {
		if strings.Contains(text, t) {
			found = append(found, t)
		}
	}
	return found
}

// looksCut reports whether the server truncated the prompt before reading it.
//
// Three measured signs, from the C# engine's own testing: a reported prompt less than half our
// estimate and far enough apart to be real; a reported count sitting on the window; and the
// window/2+2 the server reports when it keeps a head and a tail. None is conclusive alone, which
// is why this is a trace field and a report line rather than an error.
func looksCut(estimated, reported, window int) bool {
	if reported <= 0 || estimated <= 0 {
		return false
	}
	if estimated >= reported*2 && estimated-reported >= 512 {
		return true
	}
	if window > 0 && reported >= window-16 {
		return true
	}
	if window > 0 && reported == window/2+2 && estimated > window/2 {
		return true
	}
	return false
}

// purposeOf separates a step's own call from one the fit stage made to summarize, so an average
// prompt size is not dragged around by compression calls.
func purposeOf(call ModelCall) string {
	if call.Purpose != "" {
		return call.Purpose
	}
	return "step"
}

// optionsOf records what was actually sent, which is how an operator confirms a recipe's settings
// took effect.
func optionsOf(o recipes.Options, window, reserve int) map[string]any {
	out := map[string]any{"num_ctx": window, "num_predict": reserve}
	if o.Temperature != nil {
		out["temperature"] = *o.Temperature
	}
	if o.Think != nil {
		out["think"] = *o.Think
	}
	return out
}

// summarizer lets the fit stage compress a document with the same model the call will use.
func (g *Gateway) summarizer(ctx context.Context, client model.Client, trace TraceScope) Summarizer {
	return &modelSummarizer{ctx: ctx, client: client, trace: trace}
}

type modelSummarizer struct {
	ctx    context.Context
	client model.Client
	trace  TraceScope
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
	dropped := false
	if len(chunks) == MaxSummaryChunks {
		joined += "\n\n[the document was longer than could be summarized; the end is not included]"
		dropped = true
	}
	m.trace.Emit("fit.summarized", map[string]any{
		"beforeChars": len(text), "afterChars": len(joined),
		"beforeTokens": EstimateTokens(text), "afterTokens": EstimateTokens(joined),
		"chunks": len(chunks), "target": targetTokens, "dropped": dropped,
	})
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
