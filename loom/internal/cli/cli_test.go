package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixture builds a minimal root: one tool, one recipe.
func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mk := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("tools/check.sh", "#!/bin/sh\necho OK\n")
	mk("tools/tools.yaml", `
tools:
  - name: checker
    description: Checks a thing.
    script: tools/check.sh
    stdin: true
`)
	mk("recipes/demo.yaml", `
recipe: demo
summary: A demo.
inputs: [task]
steps:
  - {id: code, kind: generate, instruction: Write it., context: {t: input.task}, check: {tool: checker, stdin: code}, on_fail: failed}
  - {id: done, kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: nope}
`)
	return root
}

func run(t *testing.T, root string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(Env{
		Args:   append(args, "--root", root),
		Stdout: &out,
		Stderr: &errb,
		Getenv: func(string) string { return "" },
		Cwd:    root,
	})
	return code, out.String(), errb.String()
}

func TestLintClean(t *testing.T) {
	root := fixture(t)
	code, out, errb := run(t, root, "lint")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr: %s", code, errb)
	}
	if !strings.Contains(out, "no problems") {
		t.Errorf("stdout = %q", out)
	}
}

// An error is exit 2: nothing ran.
func TestLintErrorExitsTwo(t *testing.T) {
	root := fixture(t)
	bad := "recipe: bad\nsummary: s\nsteps:\n  - {id: x, kind: tool, tool: nope}\n  - {id: y, kind: exit}\n"
	if err := os.WriteFile(filepath.Join(root, "recipes", "bad.yaml"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errb := run(t, root, "lint")
	if code != ExitUsage {
		t.Errorf("exit = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(errb, "tools-exist") {
		t.Errorf("stderr = %q", errb)
	}
}

// Warnings never change the exit code.
func TestWarningsDoNotFail(t *testing.T) {
	root := fixture(t)
	warn := "recipe: warn\nsummary: s\ninputs: [unused]\nsteps:\n  - {id: x, kind: generate, instruction: i}\n  - {id: y, kind: exit}\n"
	if err := os.WriteFile(filepath.Join(root, "recipes", "warn.yaml"), []byte(warn), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errb := run(t, root, "lint")
	if code != ExitOK {
		t.Errorf("exit = %d with only warnings, want 0. stderr: %s", code, errb)
	}
	if !strings.Contains(errb, "unused-inputs") {
		t.Errorf("the warning should still be printed: %q", errb)
	}
}

// One broken recipe does not hide the others.
func TestBrokenRecipeDoesNotHideOthers(t *testing.T) {
	root := fixture(t)
	if err := os.WriteFile(filepath.Join(root, "recipes", "broken.yaml"), []byte("recipe: broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run(t, root, "recipes")
	if code != ExitOK {
		t.Errorf("exit = %d", code)
	}
	if !strings.Contains(out, "demo") {
		t.Errorf("the good recipe should still be listed: %q", out)
	}
}

func TestRecipesAndTools(t *testing.T) {
	root := fixture(t)
	if code, out, _ := run(t, root, "recipes"); code != ExitOK || !strings.Contains(out, "demo") {
		t.Errorf("recipes: %d %q", code, out)
	}
	if code, out, _ := run(t, root, "tools"); code != ExitOK || !strings.Contains(out, "checker") {
		t.Errorf("tools: %d %q", code, out)
	}
}

func TestNoRootIsUsageError(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	code := Main(Env{
		Args: []string{"lint"}, Stdout: &out, Stderr: &errb,
		Getenv: func(string) string { return "" }, Cwd: dir,
	})
	if code != ExitUsage {
		t.Errorf("exit = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(errb.String(), "no loom root found") {
		t.Errorf("stderr = %q", errb.String())
	}
}

func TestUnknownVerb(t *testing.T) {
	root := fixture(t)
	if code, _, _ := run(t, root, "frobnicate"); code != ExitUsage {
		t.Errorf("exit = %d, want %d", code, ExitUsage)
	}
}

func TestLintOneRecipe(t *testing.T) {
	root := fixture(t)
	if code, _, errb := run(t, root, "lint", "demo"); code != ExitOK {
		t.Errorf("exit = %d, stderr %q", code, errb)
	}
	if code, _, errb := run(t, root, "lint", "nope"); code != ExitUsage {
		t.Errorf("unknown recipe: exit = %d, stderr %q", code, errb)
	}
}

func TestSplitFlags(t *testing.T) {
	flags, words := splitFlags([]string{"demo", "--root", "/x", "--verbose", "extra"})
	if flags.Get("root") != "/x" || flags.Get("verbose") != "true" {
		t.Errorf("flags = %v", flags)
	}
	if strings.Join(words, ",") != "demo,extra" {
		t.Errorf("words = %v", words)
	}
	flags, _ = splitFlags([]string{"--root=/y"})
	if flags.Get("root") != "/y" {
		t.Errorf("--name=value: %v", flags)
	}

	// --in is repeatable, so every value is kept.
	flags, _ = splitFlags([]string{"--in", "a=1", "--in", "b=2"})
	if got := flags.all("in"); len(got) != 2 || got[0] != "a=1" || got[1] != "b=2" {
		t.Errorf("repeated --in = %v", got)
	}
}

// runIn is run() with something on stdin, for `ctx add`.
func runIn(t *testing.T, root, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(Env{
		Args:   append(args, "--root", root),
		Stdin:  strings.NewReader(stdin),
		Stdout: &out, Stderr: &errb,
		Getenv: func(string) string { return "" },
		Cwd:    root,
	})
	return code, out.String(), errb.String()
}

func TestCtxAddShowDropClear(t *testing.T) {
	root := fixture(t)

	// Empty to start.
	if code, out, _ := runIn(t, root, "", "ctx"); code != ExitOK || !strings.Contains(out, "empty") {
		t.Fatalf("empty: %d %q", code, out)
	}
	// Pin something from stdin.
	code, _, errb := runIn(t, root, "error CS1002\n", "ctx", "add", "build")
	if code != ExitOK || !strings.Contains(errb, `pinned "build"`) {
		t.Fatalf("add: %d %q", code, errb)
	}
	// It shows up with its label and its cost.
	code, out, _ := runIn(t, root, "", "ctx")
	if code != ExitOK {
		t.Fatalf("show: %d", code)
	}
	for _, want := range []string{"build", "error CS1002", "1 block"} {
		if !strings.Contains(out, want) {
			t.Errorf("show missing %q: %q", want, out)
		}
	}
	// Drop it.
	if code, _, _ := runIn(t, root, "", "ctx", "drop", "1"); code != ExitOK {
		t.Errorf("drop: %d", code)
	}
	if _, out, _ := runIn(t, root, "", "ctx"); !strings.Contains(out, "empty") {
		t.Errorf("after drop = %q", out)
	}
	// Clear works on an empty buffer too.
	if code, _, _ := runIn(t, root, "", "ctx", "clear"); code != ExitOK {
		t.Errorf("clear: %d", code)
	}
}

func TestCtxRefusals(t *testing.T) {
	root := fixture(t)
	// Nothing on stdin is nothing to pin.
	if code, _, _ := runIn(t, root, "   \n", "ctx", "add", "x"); code == ExitOK {
		t.Error("pinning whitespace should fail")
	}
	// A block that is not there.
	if code, _, _ := runIn(t, root, "", "ctx", "drop", "9"); code == ExitOK {
		t.Error("dropping a missing block should fail")
	}
	if code, _, _ := runIn(t, root, "", "ctx", "drop", "notanumber"); code != ExitUsage {
		t.Error("a non-numeric drop should be a usage error")
	}
	// An unknown subcommand.
	if code, _, _ := runIn(t, root, "", "ctx", "frobnicate"); code != ExitUsage {
		t.Error("an unknown ctx action should be a usage error")
	}
	// --max takes a number.
	if code, _, _ := runIn(t, root, "text", "ctx", "add", "x", "--max", "lots"); code != ExitUsage {
		t.Error("a non-numeric --max should be a usage error")
	}
}

func TestCtxAddCuts(t *testing.T) {
	root := fixture(t)
	big := strings.Repeat("x", 9000)
	if code, _, _ := runIn(t, root, big, "ctx", "add", "log", "--max", "100"); code != ExitOK {
		t.Fatal("add should succeed")
	}
	_, out, _ := runIn(t, root, "", "ctx")
	// The block is bounded, and the listing says what it costs.
	if strings.Contains(out, "9000") {
		t.Errorf("the whole thing was pinned: %q", out)
	}
}

// ask needs a question, and says so rather than asking an empty one.
func TestAskNeedsAQuestion(t *testing.T) {
	root := fixture(t)
	if code, _, errb := runIn(t, root, "", "ask"); code != ExitUsage {
		t.Errorf("empty ask: %d %q", code, errb)
	}
}

// Short flags are the few worth typing: -f, -m, -v, -q.
func TestShortFlags(t *testing.T) {
	flags, words := splitFlags([]string{"go", "-f", "notes.md", "-m", "fast", "-q", "a", "task"})
	if flags.Get("f") != "notes.md" {
		t.Errorf("-f = %q", flags.Get("f"))
	}
	if flags.Get("model") != "fast" {
		t.Errorf("-m = %q", flags.Get("model"))
	}
	if flags.Get("quiet") != "true" {
		t.Errorf("-q = %q", flags.Get("quiet"))
	}
	if strings.Join(words, ",") != "go,a,task" {
		t.Errorf("words = %v", words)
	}
	// A bare word starting with a dash is still a word, not a flag.
	_, words = splitFlags([]string{"run", "go", "-5", "degrees"})
	if strings.Join(words, ",") != "run,go,-5,degrees" {
		t.Errorf("words = %v", words)
	}
}

// The check split is what says whether repair earns its tokens, so it has to tell "passed on the
// first try" from "passed after two repairs".
func TestStatsCheckSplit(t *testing.T) {
	dir := t.TempDir()
	// Three check groups: one passed first try, one passed after a repair, one never passed.
	lines := []string{
		`{"seq":1,"event":"run.started","scope":"","fields":{"runId":"r1","recipe":"go"}}`,
		`{"seq":2,"event":"check.result","scope":"go/code","fields":{"tool":"c","passed":true,"attempt":1}}`,
		`{"seq":3,"event":"check.result","scope":"go/code","fields":{"tool":"c","passed":false,"attempt":1}}`,
		`{"seq":4,"event":"check.result","scope":"go/code","fields":{"tool":"c","passed":true,"attempt":2}}`,
		`{"seq":5,"event":"check.result","scope":"go/code","fields":{"tool":"c","passed":false,"attempt":1}}`,
		`{"seq":6,"event":"check.result","scope":"go/code","fields":{"tool":"c","passed":false,"attempt":2}}`,
		`{"seq":7,"event":"run.finished","scope":"","fields":{"status":"success"}}`,
	}
	p := filepath.Join(dir, "t.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := fixture(t)
	code, out, _ := runCLI(root, "stats", p)
	if code != ExitOK {
		t.Fatalf("stats: %d", code)
	}
	for _, want := range []string{"first try 1", "after repair 1", "never passed 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats missing %q:\n%s", want, out)
		}
	}
}

// Retrieval says which documents a corpus actually put in front of the model.
func TestStatsRetrieval(t *testing.T) {
	dir := t.TempDir()
	lines := []string{
		`{"seq":1,"event":"run.started","scope":"","fields":{"runId":"r1","recipe":"ask"}}`,
		`{"seq":2,"event":"find.ranked","scope":"ask/answer","fields":{"dir":"kb/go","hits":1,"documents":[{"id":"errors.md","score":5.2}]}}`,
		`{"seq":3,"event":"find.ranked","scope":"ask/answer","fields":{"dir":"kb/go","hits":1,"documents":[{"id":"errors.md","score":4.1}]}}`,
		`{"seq":4,"event":"find.ranked","scope":"ask/answer","fields":{"dir":"kb/go","hits":0,"documents":[]}}`,
		`{"seq":5,"event":"run.finished","scope":"","fields":{"status":"success"}}`,
	}
	p := filepath.Join(dir, "t.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := fixture(t)
	code, out, _ := runCLI(root, "stats", p)
	if code != ExitOK {
		t.Fatalf("stats: %d", code)
	}
	for _, want := range []string{"retrieval", "kb/go: 3 search(es)", "1 found nothing", "errors.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats missing %q:\n%s", want, out)
		}
	}
}

func TestToolVerb(t *testing.T) {
	root := runRoot(t)
	// A tool with an argument, given positionally and by name.
	if code, out, errb := runIn(t, root, "", "tool", "say", "hello there"); code != ExitOK {
		t.Fatalf("positional: %d %q %q", code, out, errb)
	} else if !strings.Contains(out, "hello there") {
		t.Errorf("stdout = %q", out)
	}
	if _, out, _ := runIn(t, root, "", "tool", "say", "what=by name"); !strings.Contains(out, "by name") {
		t.Errorf("name=value = %q", out)
	}
	// An unknown tool names the ones that exist.
	code, _, errb := runIn(t, root, "", "tool", "nosuch")
	if code != ExitUsage || !strings.Contains(errb, "say") {
		t.Errorf("unknown tool: %d %q", code, errb)
	}
	// No tool name lists them.
	if code, _, errb := runIn(t, root, "", "tool"); code != ExitUsage || !strings.Contains(errb, "say") {
		t.Errorf("no name: %d %q", code, errb)
	}
	// A failing tool is exit 1, and its stderr reaches the operator.
	if code, _, _ := runIn(t, root, "", "tool", "nope"); code != ExitFailure {
		t.Errorf("failing tool: %d", code)
	}
}

// A value is checked against its pattern before the process starts, whoever supplied it.
func TestToolChecksValues(t *testing.T) {
	root := runRoot(t)
	code, _, errb := runIn(t, root, "", "tool", "say", "NOT LOWERCASE")
	if code != ExitUsage {
		t.Errorf("a bad value should be a usage error, got %d", code)
	}
	if !strings.Contains(errb, "not a valid value") || !strings.Contains(errb, "pattern:") {
		t.Errorf("the message should name the pattern: %q", errb)
	}
}

// --pin puts a tool's output in the buffer, which is why running one by hand is useful.
func TestToolPin(t *testing.T) {
	root := runRoot(t)
	if code, _, errb := runIn(t, root, "", "tool", "say", "pinned output", "--pin"); code != ExitOK {
		t.Fatalf("pin: %d %q", code, errb)
	}
	_, out, _ := runIn(t, root, "", "ctx")
	if !strings.Contains(out, "say") || !strings.Contains(out, "pinned output") {
		t.Errorf("the buffer should hold the tool's output: %q", out)
	}
	// A label is --pin=name; taking the next word would swallow a positional argument.
	if code, _, errb := runIn(t, root, "", "tool", "say", "more", "--pin=custom"); code != ExitOK {
		t.Fatalf("labelled pin should work: %q", errb)
	}
	if _, out, _ := runIn(t, root, "", "ctx"); !strings.Contains(out, "custom") {
		t.Errorf("the label should be used: %q", out)
	}
}

// A trace that stops with no run.finished was interrupted; counting it as neither success nor
// failure is what makes the outcome line add up.
func TestStatsUnfinished(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, lines ...string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	done := write("a.jsonl",
		`{"event":"run.started","scope":"","fields":{"runId":"r1"}}`,
		`{"event":"run.finished","scope":"","fields":{"status":"success","steps":2}}`)
	cut := write("b.jsonl",
		`{"event":"run.started","scope":"","fields":{"runId":"r2"}}`,
		`{"event":"step.started","scope":"go/code","fields":{"step":"code"}}`)

	root := fixture(t)
	// Two finished runs in separate files must not be reported as unfinished.
	if _, out, _ := runCLI(root, "stats", done, done); strings.Contains(out, "unfinished") {
		t.Errorf("two finished runs reported unfinished:\n%s", out)
	}
	// One that stops mid-run is.
	_, out, _ := runCLI(root, "stats", cut)
	if !strings.Contains(out, "1 unfinished") {
		t.Errorf("an interrupted run should be unfinished:\n%s", out)
	}
}

// Window pressure is where the window went: what the server cut and what the fit stage had to do.
func TestStatsWindowPressure(t *testing.T) {
	dir := t.TempDir()
	lines := []string{
		`{"event":"run.started","scope":"","fields":{"runId":"r1"}}`,
		`{"event":"context.bound","scope":"go/code","fields":{"name":"rules","truncated":true}}`,
		`{"event":"fit.planned","scope":"go/code","fields":{"fits":true,"changes":[{"name":"rules","verb":"cut"}]}}`,
		`{"event":"fit.summarized","scope":"go/code","fields":{"chunks":2}}`,
		`{"event":"model.replied","scope":"go/code","fields":{"promptTokens":100,"replyTokens":10,"window":4096,"promptCut":true,"replyCut":true}}`,
		`{"event":"tool.ran","scope":"go/code","fields":{"tool":"go_check","exit":1,"ms":50,"timedOut":false}}`,
		`{"event":"run.finished","scope":"","fields":{"status":"failure","message":"check failed: nope"}}`,
	}
	p := filepath.Join(dir, "t.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := fixture(t)
	code, out, _ := runCLI(root, "stats", p)
	if code != ExitOK {
		t.Fatalf("stats: %d", code)
	}
	for _, want := range []string{
		"window pressure", "prompt cut by the server", "reply cut at num_predict",
		"cut to max_chars", "fit changed the context", "summary call",
		"tools", "go_check", "failures", "check failed: nope",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stats missing %q:\n%s", want, out)
		}
	}
}
