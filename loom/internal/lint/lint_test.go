package lint

import (
	"strings"
	"testing"

	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/tools"
)

func mustLoad(t *testing.T, name, text string) *recipes.Recipe {
	t.Helper()
	r, ps := recipes.LoadRecipe("/root", "recipes/"+name+".yaml", name, text)
	if r == nil {
		t.Fatalf("load %s: %v", name, ps)
	}
	return r
}

// runRules lints one recipe, with any extra recipes available to be called.
func runRules(t *testing.T, cat *tools.Catalog, main *recipes.Recipe, others ...*recipes.Recipe) recipes.Problems {
	t.Helper()
	all := map[string]*recipes.Recipe{main.Name: main}
	for _, o := range others {
		all[o.Name] = o
	}
	return Run(Input{Recipes: all, Tools: cat, Targets: append([]*recipes.Recipe{main}, others...)})
}

// hasRule reports whether a rule fired.
func hasRule(ps recipes.Problems, id string) bool {
	for _, p := range ps {
		if p.Rule == id {
			return true
		}
	}
	return false
}

func TestRoutesForward(t *testing.T) {
	// A backward goto is the thing that would make a run loop.
	r := mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: one, kind: generate, instruction: i, goto: three}
  - {id: two, kind: generate, instruction: i, goto: one}
  - {id: three, kind: exit}
`)
	ps := runRules(t, nil, r)
	if !hasRule(ps, "routes-forward") {
		t.Errorf("a backward goto must be refused: %v", ps)
	}

	r = mustLoad(t, "b", `
recipe: b
summary: s
steps:
  - {id: one, kind: generate, instruction: i, goto: nowhere}
  - {id: two, kind: exit}
`)
	if ps := runRules(t, nil, r); !hasRule(ps, "routes-forward") {
		t.Errorf("a missing target must be refused: %v", ps)
	}
}

func TestRefsResolve(t *testing.T) {
	cases := []struct{ name, text string }{
		{"unknown input", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i, context: {t: input.nope}}\n  - {id: y, kind: exit}\n"},
		{"later step", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i, context: {t: later}}\n  - {id: later, kind: generate, instruction: i}\n  - {id: y, kind: exit}\n"},
		{"own output", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i, context: {t: x}}\n  - {id: y, kind: exit}\n"},
		{"bad run value", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i, context: {t: run.nope}}\n  - {id: y, kind: exit}\n"},
		{"item outside foreach", "recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i, context: {t: item}}\n  - {id: y, kind: exit}\n"},
	}
	for _, c := range cases {
		r := mustLoad(t, "a", c.text)
		if ps := runRules(t, nil, r); !hasRule(ps, "refs-resolve") {
			t.Errorf("%s: want refs-resolve, got %v", c.name, ps)
		}
	}

	// A check reading its own step is the one place a step may read itself.
	cat := catalog(t)
	r := mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: code, kind: generate, instruction: i, check: {tool: checker, stdin: code}}
  - {id: y, kind: exit}
`)
	ps := runRules(t, cat, r)
	if hasRule(ps, "refs-resolve") {
		t.Errorf("a check may read its own step: %v", ps)
	}
}

func catalog(t *testing.T) *tools.Catalog {
	t.Helper()
	return &tools.Catalog{
		Tools: []tools.Tool{
			{Name: "checker", Description: "checks", Stdin: true},
			{Name: "maker", Description: "makes", Args: []tools.Arg{
				{Name: "name", Description: "d", Kind: tools.ArgText, Required: true},
				{Name: "mode", Description: "d", Kind: tools.ArgText, Enum: []string{"debug", "release"}, Default: "debug", HasDefault: true},
			}},
		},
		Interpreters: tools.DefaultInterpreters(),
	}
}

func TestToolRules(t *testing.T) {
	cat := catalog(t)
	cases := []struct{ name, rule, text string }{
		{"unknown tool", "tools-exist",
			"recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: tool, tool: nope}\n  - {id: y, kind: exit}\n"},
		{"undeclared arg", "tool-args-match",
			"recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: tool, tool: maker, args: {nope: {value: v}}}\n  - {id: y, kind: exit}\n"},
		{"missing required arg", "tool-args-match",
			"recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: tool, tool: maker}\n  - {id: y, kind: exit}\n"},
		{"bad literal", "literal-values-valid",
			"recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: tool, tool: maker, args: {name: {value: n}, mode: {value: nope}}}\n  - {id: y, kind: exit}\n"},
		{"stdin not read", "stdin-matches",
			"recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: tool, tool: maker, args: {name: {value: n}}, stdin: {value: hi}}\n  - {id: y, kind: exit}\n"},
		{"stdin missing", "stdin-matches",
			"recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: tool, tool: checker}\n  - {id: y, kind: exit}\n"},
	}
	for _, c := range cases {
		r := mustLoad(t, "a", c.text)
		if ps := runRules(t, cat, r); !hasRule(ps, c.rule) {
			t.Errorf("%s: want %s, got %v", c.name, c.rule, ps)
		}
	}
}

func TestFieldsKnown(t *testing.T) {
	cat := catalog(t)
	// A plain generate step produces text, not fields.
	r := mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: plan, kind: generate, instruction: i}
  - {id: use, kind: generate, instruction: i, context: {t: plan.name}}
  - {id: y, kind: exit}
`)
	if ps := runRules(t, cat, r); !hasRule(ps, "fields-known") {
		t.Errorf("want fields-known: %v", ps)
	}

	// A fills step has its tool's argument names.
	r = mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: plan, kind: generate, instruction: i, fills: maker}
  - {id: use, kind: generate, instruction: i, context: {t: plan.name}}
  - {id: y, kind: exit}
`)
	if ps := runRules(t, cat, r); hasRule(ps, "fields-known") {
		t.Errorf("plan.name is a declared arg of maker: %v", ps)
	}

	// ...but not a name the tool does not declare.
	r = mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: plan, kind: generate, instruction: i, fills: maker}
  - {id: use, kind: generate, instruction: i, context: {t: plan.nope}}
  - {id: y, kind: exit}
`)
	if ps := runRules(t, cat, r); !hasRule(ps, "fields-known") {
		t.Errorf("want fields-known for an undeclared field: %v", ps)
	}

	// choose has choice and reason.
	r = mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - id: route
    kind: choose
    instruction: i
    default: y
    choices: {a: {when: w, goto: use}, none: {when: w, goto: bad}}
  - {id: use, kind: generate, instruction: i, context: {t: route.choice}}
  - {id: y, kind: exit}
  - {id: bad, kind: exit, status: failure}
`)
	if ps := runRules(t, cat, r); hasRule(ps, "fields-known") {
		t.Errorf("route.choice is a real field: %v", ps)
	}
}

func TestCallRules(t *testing.T) {
	child := mustLoad(t, "child", "recipe: child\nsummary: s\ninputs: [need]\nsteps:\n  - {id: x, kind: generate, instruction: i, context: {n: input.need}}\n  - {id: y, kind: exit}\n")

	// An input the child does not declare.
	main := mustLoad(t, "a", "recipe: a\nsummary: s\nsteps:\n  - {id: c, kind: recipe, recipe: child, inputs: {need: {value: v}, extra: {value: v}}}\n  - {id: y, kind: exit}\n")
	if ps := runRules(t, nil, main, child); !hasRule(ps, "call-inputs-match") {
		t.Errorf("want call-inputs-match: %v", ps)
	}

	// A required child input left unfilled.
	main = mustLoad(t, "a", "recipe: a\nsummary: s\nsteps:\n  - {id: c, kind: recipe, recipe: child}\n  - {id: y, kind: exit}\n")
	if ps := runRules(t, nil, main, child); !hasRule(ps, "call-inputs-match") {
		t.Errorf("want call-inputs-match for a missing input: %v", ps)
	}

	// A missing recipe.
	main = mustLoad(t, "a", "recipe: a\nsummary: s\nsteps:\n  - {id: c, kind: recipe, recipe: nope}\n  - {id: y, kind: exit}\n")
	if ps := runRules(t, nil, main); !hasRule(ps, "recipes-exist") {
		t.Errorf("want recipes-exist: %v", ps)
	}
}

// The call-site half of the file_at rule, followed up the call graph.
func TestFileAtOrigin(t *testing.T) {
	child := mustLoad(t, "child", `
recipe: child
summary: s
inputs: [path]
steps:
  - {id: x, kind: generate, instruction: i, context: {doc: {file_at: input.path}}}
  - {id: y, kind: exit}
`)
	// A model-produced value must not become a path.
	main := mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: plan, kind: generate, instruction: i}
  - {id: c, kind: recipe, recipe: child, inputs: {path: plan}}
  - {id: y, kind: exit}
`)
	ps := runRules(t, nil, main, child)
	if !hasRule(ps, "file-at-origin") {
		t.Fatalf("want file-at-origin: %v", ps)
	}
	found := false
	for _, p := range ps {
		if p.Rule == "file-at-origin" && strings.Contains(p.Message, "which the model could choose") {
			found = true
		}
	}
	if !found {
		t.Errorf("the message should say why: %v", ps)
	}

	// An input of the caller's own is fine: the obligation moves up to its caller.
	main = mustLoad(t, "a", `
recipe: a
summary: s
inputs: [notes]
steps:
  - {id: c, kind: recipe, recipe: child, inputs: {path: input.notes}}
  - {id: y, kind: exit}
`)
	if ps := runRules(t, nil, main, child); hasRule(ps, "file-at-origin") {
		t.Errorf("an input should be allowed: %v", ps)
	}

	// A literal the operator wrote is theirs.
	main = mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: c, kind: recipe, recipe: child, inputs: {path: {value: context/a.md}}}
  - {id: y, kind: exit}
`)
	if ps := runRules(t, nil, main, child); hasRule(ps, "file-at-origin") {
		t.Errorf("a literal should be allowed: %v", ps)
	}
}

// Two recipes calling each other would be the loop forward-only routes rule out.
func TestCallGraphCycle(t *testing.T) {
	a := mustLoad(t, "a", "recipe: a\nsummary: s\nsteps:\n  - {id: c, kind: recipe, recipe: b}\n  - {id: y, kind: exit}\n")
	b := mustLoad(t, "b", "recipe: b\nsummary: s\nsteps:\n  - {id: c, kind: recipe, recipe: a}\n  - {id: y, kind: exit}\n")
	if ps := runRules(t, nil, a, b); !hasRule(ps, "call-graph") {
		t.Errorf("want call-graph for a cycle: %v", ps)
	}
}

func TestWarnings(t *testing.T) {
	cat := catalog(t)
	cases := []struct{ name, rule, text string }{
		{"unreachable", "unreachable",
			"recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i, goto: z}\n  - {id: orphan, kind: generate, instruction: i}\n  - {id: z, kind: exit}\n"},
		{"falls into failure", "falls-into-failure",
			"recipe: a\nsummary: s\nsteps:\n  - {id: x, kind: generate, instruction: i}\n  - {id: bad, kind: exit, status: failure, message: m}\n"},
		{"unused input", "unused-inputs",
			"recipe: a\nsummary: s\ninputs: [unused]\nsteps:\n  - {id: x, kind: generate, instruction: i}\n  - {id: y, kind: exit}\n"},
		{"check not own output", "check-own-output",
			"recipe: a\nsummary: s\ninputs: [t]\nsteps:\n  - {id: code, kind: generate, instruction: i, check: {tool: checker, stdin: input.t}}\n  - {id: y, kind: exit}\n"},
	}
	for _, c := range cases {
		r := mustLoad(t, "a", c.text)
		if ps := runRules(t, cat, r); !hasRule(ps, c.rule) {
			t.Errorf("%s: want %s, got %v", c.name, c.rule, ps)
		}
	}
}

func TestChooseWayOut(t *testing.T) {
	// Fewer than two choices is an error, not a warning: one choice is not a choice.
	r := mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: route, kind: choose, instruction: i, default: y, choices: {only: {when: w, goto: y}}}
  - {id: y, kind: exit}
`)
	ps := runRules(t, nil, r)
	if !hasRule(ps, "choose-way-out") {
		t.Fatalf("want choose-way-out: %v", ps)
	}
	if !ps.HasError() {
		t.Error("one choice should be an error, not a warning")
	}

	// Two choices but no way to fail is a warning.
	r = mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: route, kind: choose, instruction: i, default: y, choices: {a: {when: w, goto: y}, b: {when: w, goto: y}}}
  - {id: y, kind: exit}
`)
	ps = runRules(t, nil, r)
	if !hasRule(ps, "choose-way-out") {
		t.Fatalf("want choose-way-out warning: %v", ps)
	}
	if ps.HasError() {
		t.Errorf("no failure exit should be a warning, not an error: %v", ps)
	}

	// A choice leading to a failure exit settles it.
	r = mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: route, kind: choose, instruction: i, default: bad, choices: {a: {when: w, goto: y}, none: {when: w, goto: bad}}}
  - {id: y, kind: exit}
  - {id: bad, kind: exit, status: failure, message: m}
`)
	if ps := runRules(t, nil, r); hasRule(ps, "choose-way-out") {
		t.Errorf("a way out should settle it: %v", ps)
	}
}

// refs-on-path is a warning: a recipe may know two paths are never taken together.
func TestRefsOnPath(t *testing.T) {
	r := mustLoad(t, "a", `
recipe: a
summary: s
steps:
  - {id: first, kind: generate, instruction: i, goto: third}
  - {id: second, kind: generate, instruction: i}
  - {id: third, kind: generate, instruction: i, context: {t: second}}
  - {id: y, kind: exit}
`)
	ps := runRules(t, nil, r)
	if !hasRule(ps, "refs-on-path") {
		t.Errorf("want refs-on-path: %v", ps)
	}
	for _, p := range ps {
		if p.Rule == "refs-on-path" && p.Severity != recipes.Warning {
			t.Error("refs-on-path is a warning")
		}
	}
}

func TestCleanRecipeHasNoProblems(t *testing.T) {
	cat := catalog(t)
	r := mustLoad(t, "csharp", `
recipe: csharp
summary: Generate C# and check it.
inputs: [task]
steps:
  - id: code
    kind: generate
    instruction: Write the code.
    context: {task: input.task}
    check: {tool: checker, stdin: code, repair: {attempts: 1}}
    on_fail: failed
  - {id: done,   kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: "did not compile"}
`)
	if ps := runRules(t, cat, r); len(ps) != 0 {
		t.Errorf("a clean recipe should lint clean, got %v", ps)
	}
}
