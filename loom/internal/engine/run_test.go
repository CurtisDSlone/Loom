package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CurtisDSlone/loom/internal/model"
	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/tools"
)

// scriptedClient replies from a list, so a whole run is deterministic.
type scriptedClient struct {
	replies []string
	calls   int
	lastReq model.Request
}

func (c *scriptedClient) Name() string { return "scripted" }

// GenerateStream feeds the scripted reply through onChunk, so a test exercises the streaming path
// the real providers take.
func (c *scriptedClient) GenerateStream(ctx context.Context, r model.Request, onChunk model.Stream) (model.Reply, error) {
	reply, err := c.Generate(ctx, r)
	if err == nil && onChunk != nil {
		onChunk(model.Chunk{Text: reply.Text})
	}
	return reply, err
}

func (c *scriptedClient) Generate(ctx context.Context, r model.Request) (model.Reply, error) {
	c.lastReq = r
	if c.calls >= len(c.replies) {
		return model.Reply{}, &model.Error{Model: "scripted", Message: "no more scripted replies"}
	}
	text := c.replies[c.calls]
	c.calls++
	return model.Reply{Text: text, PromptTokens: 10, ReplyTokens: 5, FinishReason: "stop"}, nil
}

// fixedClients hands every call the same scripted client, so a run touches no network.
type fixedClients struct {
	client model.Client
	window int
}

func (f fixedClients) For(string) (model.Client, int, error) { return f.client, f.window, nil }
func (f fixedClients) Default() string                       { return "test" }

// fixture builds a root with the given recipes and tool scripts.
type fixture struct {
	root   string
	runner *Runner
	sink   *MemorySink
	client *scriptedClient
}

func newFixture(t *testing.T, client *scriptedClient, files map[string]string) *fixture {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(rel, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "tools", "tools.yaml")); err != nil {
		if err := os.MkdirAll(filepath.Join(root, "tools"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "tools", "tools.yaml"), []byte("tools: []\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cat, ps := recipes.LoadCatalog(root)
	if ps.HasError() {
		t.Fatalf("recipes: %v", ps)
	}
	tb, err := os.ReadFile(filepath.Join(root, "tools", "tools.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tcat, tps := tools.Load(root, "tools/tools.yaml", string(tb))
	if tps.HasError() {
		t.Fatalf("tools: %v", tps)
	}

	sink := &MemorySink{}
	f := &fixture{root: root, sink: sink, client: client}
	f.runner = &Runner{
		Recipes: cat, Tools: tcat,
		Models: fixedClients{client: client, window: 8192},
		Hub:    NewHub(sink),
		Getenv: func(string) (string, bool) { return "", false },
		Now:    func() time.Time { return time.Unix(0, 0) },
	}
	return f
}

// run executes a recipe against the scripted client.
func (f *fixture) run(t *testing.T, recipe string, words ...string) Result {
	t.Helper()
	return f.runner.Run(context.Background(), Request{Root: f.root, Recipe: recipe, Words: words})
}

func TestGenerateAndExit(t *testing.T) {
	client := &scriptedClient{replies: []string{"the answer"}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
inputs: [task]
steps:
  - {id: code, kind: generate, instruction: Write it., context: {task: input.task}}
  - {id: done, kind: exit, output: code}
`,
	})
	res := f.run(t, "a", "do", "a", "thing")
	if res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v, message %q", res.Status, res.Message)
	}
	if res.Output == nil || res.Output.Text != "the answer" {
		t.Errorf("output = %+v", res.Output)
	}
	// The last input takes the rest of the words.
	if !strings.Contains(client.lastReq.Input, "do a thing") {
		t.Errorf("input = %q", client.lastReq.Input)
	}
	if res.Totals.ModelCalls != 1 {
		t.Errorf("model calls = %d", res.Totals.ModelCalls)
	}
}

func TestGotoAndFallThrough(t *testing.T) {
	client := &scriptedClient{replies: []string{"one", "two"}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - {id: first, kind: generate, instruction: i, goto: third}
  - {id: second, kind: generate, instruction: i}
  - {id: third, kind: generate, instruction: i}
  - {id: done, kind: exit, output: third}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v: %s", res.Status, res.Message)
	}
	// goto skipped `second`, so only two calls were made.
	if client.calls != 2 {
		t.Errorf("calls = %d, want 2 (second should be skipped)", client.calls)
	}
}

func TestOnFailRoutes(t *testing.T) {
	// The scripted client runs out of replies, so the step fails.
	client := &scriptedClient{replies: []string{}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - {id: code, kind: generate, instruction: i, on_fail: failed}
  - {id: done, kind: exit}
  - {id: failed, kind: exit, status: failure, message: "it did not work"}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitFailure || res.Message != "it did not work" {
		t.Errorf("status = %v, message = %q", res.Status, res.Message)
	}
}

func TestFailureWithoutOnFailNamesTheStep(t *testing.T) {
	client := &scriptedClient{replies: []string{}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - {id: code, kind: generate, instruction: i}
  - {id: done, kind: exit}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitFailure || !strings.Contains(res.Message, `step "code"`) {
		t.Errorf("status = %v, message = %q", res.Status, res.Message)
	}
}

func TestToolStepAndCheckRepair(t *testing.T) {
	// First reply fails the check, the repair passes.
	client := &scriptedClient{replies: []string{"bad", "good"}}
	f := newFixture(t, client, map[string]string{
		"tools/check.sh": "#!/bin/sh\nread line\n[ \"$line\" = good ] && echo OK && exit 0\necho 'not good'\nexit 1\n",
		"tools/tools.yaml": `
tools:
  - name: checker
    description: Checks the text is good.
    script: tools/check.sh
    stdin: true
`,
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - {id: code, kind: generate, instruction: i, check: {tool: checker, stdin: code, repair: {attempts: 1}}, on_fail: failed}
  - {id: done, kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: nope}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v: %s", res.Status, res.Message)
	}
	if res.Output.Text != "good" {
		t.Errorf("output = %q", res.Output.Text)
	}
	if res.Totals.Repairs != 1 {
		t.Errorf("repairs = %d, want 1", res.Totals.Repairs)
	}
	// The repair is visible in the trace.
	if len(f.sink.Named("repair.started")) != 1 {
		t.Error("the repair should be traced")
	}
	checks := f.sink.Named("check.result")
	if len(checks) != 2 {
		t.Errorf("check results = %d, want 2", len(checks))
	}
}

// A check that never passes keeps the last attempt, so on_fail can carry it.
func TestCheckFailureKeepsOutput(t *testing.T) {
	client := &scriptedClient{replies: []string{"bad", "still bad"}}
	f := newFixture(t, client, map[string]string{
		"tools/check.sh":   "#!/bin/sh\ncat >/dev/null\necho 'no'\nexit 1\n",
		"tools/tools.yaml": "tools:\n  - {name: checker, description: Checks., script: tools/check.sh, stdin: true}\n",
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - {id: code, kind: generate, instruction: i, check: {tool: checker, stdin: code, repair: {attempts: 1}}, on_fail: failed}
  - {id: done, kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: "never passed", output: code}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitFailure {
		t.Fatalf("status = %v", res.Status)
	}
	// The last attempt survives into the exit.
	if res.Output == nil || res.Output.Text != "still bad" {
		t.Errorf("output = %+v, want the last attempt", res.Output)
	}
}

// A repair that returns the same attempt stops repairing: the check would say the same again.
func TestRepeatedRepairStops(t *testing.T) {
	client := &scriptedClient{replies: []string{"bad", "bad", "good"}}
	f := newFixture(t, client, map[string]string{
		"tools/check.sh":   "#!/bin/sh\nread line\n[ \"$line\" = good ] && exit 0\necho 'not good'\nexit 1\n",
		"tools/tools.yaml": "tools:\n  - {name: checker, description: Checks., script: tools/check.sh, stdin: true}\n",
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - {id: code, kind: generate, instruction: i, check: {tool: checker, stdin: code, repair: {attempts: 3}}, on_fail: failed}
  - {id: done, kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: nope}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitFailure {
		t.Fatalf("status = %v, want failure: the third reply should never be asked for", res.Status)
	}
	if res.Totals.Repairs != 1 || len(f.sink.Named("repair.repeated")) != 1 {
		t.Errorf("repairs = %d, repeated events = %d; want 1 and 1", res.Totals.Repairs, len(f.sink.Named("repair.repeated")))
	}
}

func TestChooseRoutes(t *testing.T) {
	client := &scriptedClient{replies: []string{`{"reason":"it is code","choice":"code"}`}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - id: route
    kind: choose
    instruction: pick
    default: unclear
    choices:
      code: {when: "about code", goto: answer}
      none: {when: "nothing fits", goto: unclear}
  - {id: answer,  kind: exit, output: route}
  - {id: unclear, kind: exit, status: failure, message: "unclear"}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v: %s", res.Status, res.Message)
	}
	if res.Output.Text != "code" {
		t.Errorf("output = %q", res.Output.Text)
	}
	made := f.sink.Named("choice.made")
	if len(made) != 1 || made[0].Fields["choice"] != "code" {
		t.Errorf("choice.made = %+v", made)
	}
}

// Anything not on the list is not a choice: the default is where that goes.
func TestChooseFallsBackToDefault(t *testing.T) {
	client := &scriptedClient{replies: []string{`{"reason":"r","choice":"invented"}`}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - id: route
    kind: choose
    instruction: pick
    default: unclear
    choices:
      code: {when: "about code", goto: answer}
      none: {when: "nothing fits", goto: unclear}
  - {id: answer,  kind: exit}
  - {id: unclear, kind: exit, status: failure, message: "took the default"}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitFailure || res.Message != "took the default" {
		t.Errorf("status = %v message = %q", res.Status, res.Message)
	}
}

func TestBranchIsDeterministic(t *testing.T) {
	client := &scriptedClient{replies: []string{"release"}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - {id: mode, kind: generate, instruction: i}
  - id: pick
    kind: branch
    value: mode
    cases:
      debug:   dbg
      release: rel
    default: {goto: unknown}
  - {id: dbg,     kind: exit, message: "debug"}
  - {id: rel,     kind: exit, message: "release"}
  - {id: unknown, kind: exit, status: failure, message: "unknown"}
`,
	})
	res := f.run(t, "a")
	if res.Message != "release" {
		t.Errorf("message = %q, want release", res.Message)
	}
	// No model call was needed for the branch itself.
	if client.calls != 1 {
		t.Errorf("calls = %d, want 1", client.calls)
	}
}

func TestRecipeCallAndForeach(t *testing.T) {
	client := &scriptedClient{replies: []string{"a-out", "b-out"}}
	f := newFixture(t, client, map[string]string{
		"recipes/main.yaml": `
recipe: main
summary: s
inputs: [items]
steps:
  - {id: each, kind: foreach, items: input.items, recipe: child, inputs: {thing: item}}
  - {id: done, kind: exit, output: each}
`,
		"recipes/child.yaml": `
recipe: child
summary: s
inputs: [thing]
steps:
  - {id: work, kind: generate, instruction: i, context: {t: input.thing}}
  - {id: out,  kind: exit, output: work}
`,
	})
	res := f.run(t, "main", "- one\n- two")
	if res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v: %s", res.Status, res.Message)
	}
	if client.calls != 2 {
		t.Errorf("calls = %d, want 2 (one per item)", client.calls)
	}
	if !strings.Contains(res.Output.Text, "a-out") || !strings.Contains(res.Output.Text, "b-out") {
		t.Errorf("output = %q", res.Output.Text)
	}
}

func TestBudgetStopsTheRun(t *testing.T) {
	client := &scriptedClient{replies: []string{"1", "2", "3", "4", "5"}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
limits: {steps: 2}
steps:
  - {id: one,   kind: generate, instruction: i}
  - {id: two,   kind: generate, instruction: i}
  - {id: three, kind: generate, instruction: i}
  - {id: done,  kind: exit}
`,
	})
	res := f.run(t, "a")
	if res.Status != recipes.ExitFailure || !strings.Contains(res.Message, "budget: steps") {
		t.Errorf("status = %v message = %q", res.Status, res.Message)
	}
}

// With no limits.tokens there is no run-wide total: however much a long batch of calls adds up to,
// the next call is still allowed, because each call is bounded by its own window.
func TestNoTokenLimitMeansNoRunWideTotal(t *testing.T) {
	b := NewBudget(recipes.DefaultLimits())
	b.AddTokens(1 << 40)
	if err := b.EnsureTokensLeft(); err != nil {
		t.Errorf("default limits refused a call after %d tokens: %v", b.Tokens(), err)
	}
	b = NewBudget(recipes.Limits{Steps: 1, Tokens: 100, Seconds: 1})
	b.AddTokens(100)
	if err := b.EnsureTokensLeft(); err == nil {
		t.Error("an explicit limits.tokens of 100 allowed a call after 100 tokens")
	}
}

func TestTokenBudgetStopsBeforeTheNextCall(t *testing.T) {
	client := &scriptedClient{replies: []string{"1", "2", "3"}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
limits: {tokens: 10}
steps:
  - {id: one, kind: generate, instruction: i}
  - {id: two, kind: generate, instruction: i}
  - {id: done, kind: exit}
`,
	})
	res := f.run(t, "a")
	if !strings.Contains(res.Message, "budget: tokens") {
		t.Errorf("message = %q", res.Message)
	}
	// The budget stopped the second call rather than reporting it after the tokens were spent.
	if client.calls != 1 {
		t.Errorf("calls = %d, want 1", client.calls)
	}
}

func TestInterruptionEndsTheRun(t *testing.T) {
	client := &scriptedClient{replies: []string{"one"}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": "recipe: a\nsummary: s\nsteps:\n  - {id: one, kind: generate, instruction: i}\n  - {id: done, kind: exit}\n",
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := f.runner.Run(ctx, Request{Root: f.root, Recipe: "a"})
	if !res.Interrupted || res.Message != "interrupted" {
		t.Errorf("res = %+v", res)
	}
}

func TestSplitInputs(t *testing.T) {
	two := &recipes.Recipe{Name: "r", Inputs: []recipes.Input{{Name: "kind"}, {Name: "task"}}}
	got, err := SplitInputs(two, []string{"app", "make", "a", "thing"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	// Every input but the last takes one word; the last takes the rest.
	if got["kind"] != "app" || got["task"] != "make a thing" {
		t.Errorf("got %+v", got)
	}

	// An input with a default is optional and never filled positionally.
	withDef := &recipes.Recipe{Name: "r", Inputs: []recipes.Input{
		{Name: "task"}, {Name: "mode", Default: "debug", HasDef: true},
	}}
	got, err = SplitInputs(withDef, []string{"do", "it"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if got["task"] != "do it" || got["mode"] != "debug" {
		t.Errorf("got %+v", got)
	}
	// --in fills it.
	got, _ = SplitInputs(withDef, []string{"do", "it"}, map[string]string{"mode": "release"}, "")
	if got["mode"] != "release" {
		t.Errorf("--in should win: %+v", got)
	}
	// -f joins the last input.
	got, _ = SplitInputs(withDef, []string{"do"}, nil, "extra text")
	if !strings.Contains(got["mode"], "extra") && !strings.Contains(got["task"], "extra") {
		t.Errorf("-f text should join an input: %+v", got)
	}
	// A missing required input says how to call it.
	if _, err := SplitInputs(two, nil, nil, ""); err == nil || !strings.Contains(err.Error(), "Usage:") {
		t.Errorf("err = %v", err)
	}
	// --in for an undeclared input is an error.
	if _, err := SplitInputs(two, []string{"a", "b"}, map[string]string{"nope": "x"}, ""); err == nil {
		t.Error("an undeclared --in must be refused")
	}
}

func TestSplitItems(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"one\ntwo", []string{"one", "two"}},
		{"- one\n- two", []string{"one", "two"}},
		{"* one\n+ two", []string{"one", "two"}},
		{"1. one\n2) two", []string{"one", "two"}},
		{"one\n\n\ntwo\n", []string{"one", "two"}},
		{`["one","two"]`, []string{"one", "two"}},
		{"  one  \n  two  ", []string{"one", "two"}},
	}
	for _, c := range cases {
		got := SplitItems(c.in)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("SplitItems(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestExtractCodeBlock(t *testing.T) {
	in := "Here it is:\n```go\npackage main\n```\nThat's all."
	if got := ExtractCodeBlock(in); got != "package main" {
		t.Errorf("got %q", got)
	}
	// No fence: the reply is unchanged.
	if got := ExtractCodeBlock("package main"); got != "package main" {
		t.Errorf("got %q", got)
	}
}

// A choice that calls a recipe must hand back what the child produced. Throwing it away would
// make routing into a recipe pointless, and the run would return the chosen key instead.
func TestChooseRecipeCallReturnsChildOutput(t *testing.T) {
	client := &scriptedClient{replies: []string{
		`{"reason":"it asks for code","choice":"code"}`,
		"the child's answer",
	}}
	f := newFixture(t, client, map[string]string{
		"recipes/main.yaml": `
recipe: main
summary: s
inputs: [q]
steps:
  - id: route
    kind: choose
    instruction: pick
    default: done
    goto: done
    choices:
      code: {when: "it asks for code", recipe: child, inputs: {task: input.q}}
      none: {when: "nothing fits", goto: unclear}
  - {id: done,    kind: exit}
  - {id: unclear, kind: exit, status: failure, message: "unclear"}
`,
		"recipes/child.yaml": `
recipe: child
summary: s
inputs: [task]
steps:
  - {id: work, kind: generate, instruction: i, context: {t: input.task}}
  - {id: out,  kind: exit, output: work}
`,
	})
	res := f.run(t, "main", "write something")
	if res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v: %s", res.Status, res.Message)
	}
	if res.Output == nil || res.Output.Text != "the child's answer" {
		t.Errorf("output = %+v, want the child's answer, not the chosen key", res.Output)
	}
}

// The same for a branch case that calls a recipe.
func TestBranchRecipeCallReturnsChildOutput(t *testing.T) {
	client := &scriptedClient{replies: []string{"library", "the child's answer"}}
	f := newFixture(t, client, map[string]string{
		"recipes/main.yaml": `
recipe: main
summary: s
steps:
  - {id: kind, kind: generate, instruction: i}
  - id: pick
    kind: branch
    value: kind
    cases:
      library: {recipe: child, inputs: {task: {value: make a library}}}
    default: {goto: unknown}
    goto: done
  - {id: done,    kind: exit}
  - {id: unknown, kind: exit, status: failure, message: "unknown"}
`,
		"recipes/child.yaml": `
recipe: child
summary: s
inputs: [task]
steps:
  - {id: work, kind: generate, instruction: i, context: {t: input.task}}
  - {id: out,  kind: exit, output: work}
`,
	})
	res := f.run(t, "main")
	if res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v: %s", res.Status, res.Message)
	}
	if res.Output == nil || res.Output.Text != "the child's answer" {
		t.Errorf("output = %+v, want the child's answer", res.Output)
	}
}

// A choice's own target wins over the step's goto; the goto is what a recipe-calling choice uses,
// since it continues after the step.
func TestChoiceTargetWinsOverGoto(t *testing.T) {
	client := &scriptedClient{replies: []string{`{"reason":"r","choice":"other"}`}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": `
recipe: a
summary: s
steps:
  - id: route
    kind: choose
    instruction: pick
    default: done
    goto: done
    choices:
      other: {when: "w", goto: elsewhere}
      none:  {when: "w", goto: bad}
  - {id: elsewhere, kind: exit, message: "took the choice target"}
  - {id: done,      kind: exit, message: "took the step goto"}
  - {id: bad,       kind: exit, status: failure, message: "no"}
`,
	})
	res := f.run(t, "a")
	if res.Message != "took the choice target" {
		t.Errorf("message = %q, want the choice's own target to win", res.Message)
	}
}

// A defaulted argument the model leaves out must still be readable as <id>.<arg> by a later step.
// The model is not asked for it (it is not in the schema's required list), so a recipe that reads
// the field would otherwise fail over a value that was never in doubt.
func TestFillsAppliesDefaultsToOutput(t *testing.T) {
	// The reply gives `name` only; `kind` has a default.
	client := &scriptedClient{replies: []string{`{"name":"log_parser"}`}}
	f := newFixture(t, client, map[string]string{
		"tools/mk.sh": "#!/bin/sh\necho \"made $*\"\n",
		"tools/tools.yaml": `
tools:
  - name: mk
    description: Make a project.
    script: tools/mk.sh
    args:
      name:
        description: The name.
        pattern: "^[a-z][a-z0-9_]*$"
      kind:
        description: cmd or library.
        enum: [cmd, library]
        default: cmd
`,
		"recipes/a.yaml": `
recipe: a
summary: s
inputs: [task]
steps:
  - {id: plan,   kind: generate, instruction: i, fills: mk, context: {t: input.task}}
  - {id: create, kind: tool, tool: mk, args: {name: plan.name, kind: plan.kind}}
  - {id: done,   kind: exit, output: create}
`,
	})
	res := f.run(t, "a", "parse logs")
	if res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v: %s", res.Status, res.Message)
	}
	// The default reached the tool through the recipe's own reference.
	if !strings.Contains(res.Output.Text, "--kind=cmd") {
		t.Errorf("output = %q, want the default kind to have been passed", res.Output.Text)
	}
}

// num_predict is always sent. A server told nothing keeps generating until it runs into the window
// and shifts the context out from under itself, with no sign in the reply that it happened.
func TestNumPredictIsAlwaysSent(t *testing.T) {
	client := &scriptedClient{replies: []string{"ok"}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i}\n  - {id: done, kind: exit}\n",
	})
	if res := f.run(t, "a"); res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v", res.Status)
	}
	if client.lastReq.NumPredict == nil {
		t.Fatal("num_predict must be sent even when the recipe names none")
	}
	if *client.lastReq.NumPredict < ReplyReserve {
		t.Errorf("num_predict = %d, want at least the floor", *client.lastReq.NumPredict)
	}
}

// think: reaches the provider rather than being parsed and dropped.
func TestThinkReachesTheProvider(t *testing.T) {
	client := &scriptedClient{replies: []string{"ok"}}
	f := newFixture(t, client, map[string]string{
		"recipes/a.yaml": "recipe: a\nsummary: s\noptions: {think: true}\nsteps:\n  - {id: x, kind: generate, instruction: i}\n  - {id: done, kind: exit}\n",
	})
	if res := f.run(t, "a"); res.Status != recipes.ExitSuccess {
		t.Fatalf("status = %v: %s", res.Status, res.Message)
	}
	if client.lastReq.Think == nil || !*client.lastReq.Think {
		t.Errorf("think = %v, want true - a recipe key that does nothing is worse than none", client.lastReq.Think)
	}
}
