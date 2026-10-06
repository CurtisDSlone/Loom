package recipes

import (
	"strings"
	"testing"
)

func load(t *testing.T, stem, text string) (*Recipe, Problems) {
	t.Helper()
	return LoadRecipe("/root", "recipes/"+stem+".yaml", stem, text)
}

const goodRecipe = `
recipe: csharp
summary: Generate C# 5 for a task, compile it, repair once.
inputs: [task]
model: native
options: {num_ctx: 16384, temperature: 0.2}

steps:
  - id: code
    kind: generate
    instruction_file: context/prompts/csharp.md
    extract: code_block
    context:
      task: input.task
      rules: {file: context/csharp5.md, max_chars: 6000, fit: cut}
    check: {tool: csc_check, stdin: code, repair: {attempts: 1}}
    on_fail: failed

  - {id: done,   kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: "did not compile"}
`

func TestLoadGoodRecipe(t *testing.T) {
	r, ps := load(t, "csharp", goodRecipe)
	if ps.HasError() {
		t.Fatalf("unexpected problems: %v", ps)
	}
	if r.Name != "csharp" || r.Model != "native" {
		t.Errorf("name/model = %q/%q", r.Name, r.Model)
	}
	if len(r.Inputs) != 1 || r.Inputs[0].Name != "task" || !r.Inputs[0].Required() {
		t.Errorf("inputs = %+v", r.Inputs)
	}
	if r.Options.NumCtx == nil || *r.Options.NumCtx != 16384 {
		t.Errorf("num_ctx = %v", r.Options.NumCtx)
	}
	if r.Options.Temperature == nil || *r.Options.Temperature != 0.2 {
		t.Errorf("temperature = %v", r.Options.Temperature)
	}
	if len(r.Steps) != 3 {
		t.Fatalf("steps = %d, want 3", len(r.Steps))
	}
	// Limits default when not written.
	if r.Limits != DefaultLimits() {
		t.Errorf("limits = %+v, want defaults", r.Limits)
	}

	g, ok := r.Steps[0].(*GenerateStep)
	if !ok {
		t.Fatalf("step 0 is %T", r.Steps[0])
	}
	if g.Extract != ExtractCodeBlock || g.OnFail != "failed" {
		t.Errorf("extract/on_fail = %v/%q", g.Extract, g.OnFail)
	}
	if len(g.Context) != 2 || g.Context[0].Name != "task" || g.Context[1].Name != "rules" {
		t.Errorf("context order = %+v", g.Context)
	}
	if g.Context[1].Binding.MaxChars != 6000 || g.Context[1].Binding.Fit != FitCut {
		t.Errorf("rules binding = %+v", g.Context[1].Binding)
	}
	if g.Check == nil || g.Check.Tool != "csc_check" || g.Check.Repair.Attempts != 1 {
		t.Errorf("check = %+v", g.Check)
	}

	e, ok := r.Steps[2].(*ExitStep)
	if !ok || e.Status != ExitFailure || e.Message != "did not compile" {
		t.Errorf("failed exit = %+v", r.Steps[2])
	}
}

func TestNameMustMatchFile(t *testing.T) {
	_, ps := load(t, "other", goodRecipe)
	if !ps.HasError() {
		t.Fatal("want an error")
	}
	if !strings.Contains(ps[0].Message, "must match the file name") {
		t.Errorf("message = %q", ps[0].Message)
	}
}

func TestLimitsErrorOverCap(t *testing.T) {
	text := "recipe: a\nsummary: s\nlimits: {steps: 500}\nsteps:\n  - {id: x, kind: exit}\n"
	_, ps := load(t, "a", text)
	if !ps.HasError() {
		t.Fatal("want an error")
	}
	if !strings.Contains(ps[0].Message, "over the cap of 200") {
		t.Errorf("message = %q", ps[0].Message)
	}
}

// limits.tokens has no default total and no cap: an explicit total of any size loads as written.
func TestTokenLimitDefaultsToNoneAndHasNoCap(t *testing.T) {
	r, ps := load(t, "a", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: exit}\n")
	if ps.HasError() || r.Limits.Tokens != 0 {
		t.Fatalf("default tokens = %d, problems = %v", r.Limits.Tokens, ps)
	}
	r, ps = load(t, "a", "recipe: a\nsummary: s\nlimits: {tokens: 50000000}\nsteps:\n  - {id: x, kind: exit}\n")
	if ps.HasError() || r.Limits.Tokens != 50_000_000 {
		t.Fatalf("explicit tokens = %d, problems = %v", r.Limits.Tokens, ps)
	}
}

func TestReservedAndDuplicateNames(t *testing.T) {
	cases := []struct{ name, text string }{
		{"step id input", "recipe: a\nsummary: s\nsteps:\n  - {id: input, kind: exit}\n"},
		{"step id run", "recipe: a\nsummary: s\nsteps:\n  - {id: run, kind: exit}\n"},
		{"step id item", "recipe: a\nsummary: s\nsteps:\n  - {id: item, kind: exit}\n"},
		{"input named run", "recipe: a\nsummary: s\ninputs: [run]\nsteps:\n  - {id: x, kind: exit}\n"},
		{"duplicate step", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: exit}\n  - {id: x, kind: exit}\n"},
		{"duplicate input", "recipe: a\nsummary: s\ninputs: [t, t]\nsteps:\n  - {id: x, kind: exit}\n"},
		{"input shadows step", "recipe: a\nsummary: s\ninputs: [x]\nsteps:\n  - {id: x, kind: exit}\n"},
		{"upper step id", "recipe: a\nsummary: s\nsteps:\n  - {id: Code, kind: exit}\n"},
	}
	for _, c := range cases {
		if _, ps := load(t, "a", c.text); !ps.HasError() {
			t.Errorf("%s: want an error", c.name)
		}
	}
}

func TestUnknownKeysRefusedWithSuggestion(t *testing.T) {
	text := "recipe: a\nsummary: s\ninput: [t]\nsteps:\n  - {id: x, kind: exit}\n"
	_, ps := load(t, "a", text)
	if !ps.HasError() {
		t.Fatal("want an error")
	}
	if !strings.Contains(ps[0].Message, `did you mean "inputs"?`) {
		t.Errorf("message = %q", ps[0].Message)
	}
}

func TestStepRequirements(t *testing.T) {
	cases := []struct{ name, text string }{
		{"no steps", "recipe: a\nsummary: s\n"},
		{"empty steps", "recipe: a\nsummary: s\nsteps: []\n"},
		{"no summary", "recipe: a\nsteps:\n  - {id: x, kind: exit}\n"},
		{"unknown kind", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: think}\n"},
		{"generate without instruction", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate}\n"},
		{"both instructions", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: a, instruction_file: b.md}\n"},
		{"tool without tool", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: tool}\n"},
		{"choose without default", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: choose, instruction: i, choices: {a: {when: w, goto: y}}}\n  - {id: y, kind: exit}\n"},
		{"choose without choices", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: choose, instruction: i, default: y}\n  - {id: y, kind: exit}\n"},
		{"branch without cases", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: branch, value: input.t, default: y}\n  - {id: y, kind: exit}\n"},
		{"foreach without recipe", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: foreach, items: input.t}\n"},
		{"exit with goto", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: exit, goto: y}\n  - {id: y, kind: exit}\n"},
		{"repair over max", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i, check: {tool: t, repair: {attempts: 4}}}\n"},
		{"env reserved", "recipe: a\nsummary: s\nenv: {LOOM_ROOT: /x}\nsteps:\n  - {id: x, kind: exit}\n"},
		{"env multiline", "recipe: a\nsummary: s\nenv: {A: \"a\\nb\"}\nsteps:\n  - {id: x, kind: exit}\n"},
		{"think not bool", "recipe: a\nsummary: s\noptions: {think: yes}\nsteps:\n  - {id: x, kind: exit}\n"},
	}
	for _, c := range cases {
		if _, ps := load(t, "a", c.text); !ps.HasError() {
			t.Errorf("%s: want an error", c.name)
		}
	}
}

func TestChooseAndBranchParse(t *testing.T) {
	text := `
recipe: triage
summary: s
inputs: [q]
steps:
  - id: route
    kind: choose
    instruction: pick
    default: unclear
    choices:
      code:  {when: "it is about code", goto: answer}
      build: {when: "it is a build error", recipe: build_help, inputs: {q: input.q}}
      none:  {when: "nothing fits", goto: unclear}
  - id: pick
    kind: branch
    value: route.choice
    cases:
      code: answer
      build: {goto: answer}
    default: {recipe: fallback, inputs: {q: input.q}}
  - {id: answer,  kind: exit}
  - {id: unclear, kind: exit, status: failure, message: "unclear"}
`
	r, ps := load(t, "triage", text)
	if ps.HasError() {
		t.Fatalf("problems: %v", ps)
	}
	ch := r.Steps[0].(*ChooseStep)
	if len(ch.Choices) != 3 || ch.Default != "unclear" {
		t.Fatalf("choices = %+v default %q", ch.Choices, ch.Default)
	}
	if ch.Choices[0].Goto != "answer" || ch.Choices[1].Recipe != "build_help" {
		t.Errorf("choice targets = %+v", ch.Choices)
	}
	if len(ch.Choices[1].Inputs) != 1 {
		t.Errorf("choice inputs = %+v", ch.Choices[1].Inputs)
	}
	br := r.Steps[1].(*BranchStep)
	if len(br.Cases) != 2 || br.Cases[0].Target.Goto != "answer" {
		t.Errorf("branch cases = %+v", br.Cases)
	}
	if br.Default.Recipe != "fallback" {
		t.Errorf("branch default = %+v", br.Default)
	}
}

func TestForeachDefaults(t *testing.T) {
	text := "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: foreach, items: input.t, recipe: w}\n"
	r, ps := LoadRecipe("/root", "recipes/a.yaml", "a", "inputs: [t]\n"+text)
	if ps.HasError() {
		t.Fatalf("problems: %v", ps)
	}
	f := r.Steps[0].(*ForeachStep)
	if f.MaxItems != DefaultMaxItems || f.OnItemFail != ItemFailStop {
		t.Errorf("foreach defaults = %d/%v", f.MaxItems, f.OnItemFail)
	}
}

func TestOptionsOver(t *testing.T) {
	n1, n2 := 100, 200
	temp := 0.5
	base := Options{NumCtx: &n1, Temperature: &temp}
	over := Options{NumCtx: &n2}
	got := over.Over(base)
	if got.NumCtx == nil || *got.NumCtx != 200 {
		t.Errorf("num_ctx = %v, want 200", got.NumCtx)
	}
	// What the override does not mention is inherited, not erased.
	if got.Temperature == nil || *got.Temperature != 0.5 {
		t.Errorf("temperature = %v, want 0.5 inherited", got.Temperature)
	}
}
