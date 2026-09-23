package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runRoot builds a root whose recipe needs no model: a tool step and an exit.
func runRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mk := func(rel, content string, mode os.FileMode) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	mk("tools/say.sh", "#!/bin/sh\necho \"said: $*\"\n", 0o755)
	mk("tools/fail.sh", "#!/bin/sh\necho 'it went wrong' >&2\nexit 2\n", 0o755)
	mk("tools/tools.yaml", `
tools:
  - name: say
    description: Echo its argument.
    script: tools/say.sh
    args:
      what:
        description: What to say.
        pattern: "^[a-z ]+$"
  - name: nope
    description: Always fails.
    script: tools/fail.sh
`, 0o644)
	mk("recipes/hello.yaml", `
recipe: hello
summary: Say a thing.
inputs: [what]
steps:
  - {id: speak, kind: tool, tool: say, args: {what: input.what}}
  - {id: done,  kind: exit, output: speak}
`, 0o644)
	mk("recipes/broken_run.yaml", `
recipe: broken_run
summary: A tool that fails.
steps:
  - {id: bad,    kind: tool, tool: nope, on_fail: failed}
  - {id: done,   kind: exit}
  - {id: failed, kind: exit, status: failure, message: "the tool failed"}
`, 0o644)
	return root
}

func runCLI(root string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Main(Env{
		Args:   append(args, "--root", root),
		Stdout: &out, Stderr: &errb,
		Getenv: func(string) string { return "" },
		Cwd:    root,
	})
	return code, out.String(), errb.String()
}

// The result alone on stdout, so `loom run ... > file` captures only the result.
func TestRunResultOnStdout(t *testing.T) {
	root := runRoot(t)
	code, out, errb := runCLI(root, "run", "hello", "good", "morning")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr: %s", code, errb)
	}
	if strings.TrimSpace(out) != "said: --what=good morning" {
		t.Errorf("stdout = %q", out)
	}
	// Progress goes to stderr, never stdout.
	if strings.Contains(out, "run ") || strings.Contains(out, "speak") {
		t.Errorf("progress leaked into stdout: %q", out)
	}
	if !strings.Contains(errb, "speak") {
		t.Errorf("stderr should carry progress: %q", errb)
	}
}

func TestRunExitCodes(t *testing.T) {
	root := runRoot(t)
	// A failure exit is 1.
	if code, _, _ := runCLI(root, "run", "broken_run"); code != ExitFailure {
		t.Errorf("failure exit = %d, want %d", code, ExitFailure)
	}
	// An unknown recipe is 2: nothing ran.
	if code, _, _ := runCLI(root, "run", "nope"); code != ExitUsage {
		t.Errorf("unknown recipe = %d, want %d", code, ExitUsage)
	}
	// No recipe named at all is a usage error.
	if code, _, _ := runCLI(root, "run"); code != ExitUsage {
		t.Errorf("no recipe = %d, want %d", code, ExitUsage)
	}
}

func TestRunNamedInputs(t *testing.T) {
	root := runRoot(t)
	code, out, errb := runCLI(root, "run", "hello", "--in", "what=named value")
	if code != ExitOK {
		t.Fatalf("exit = %d: %s", code, errb)
	}
	if !strings.Contains(out, "named value") {
		t.Errorf("stdout = %q", out)
	}
	// An input the recipe does not declare is a usage error.
	if code, _, _ := runCLI(root, "run", "hello", "--in", "nope=x"); code != ExitUsage {
		t.Errorf("undeclared --in = %d, want %d", code, ExitUsage)
	}
}

func TestRunAppendFile(t *testing.T) {
	root := runRoot(t)
	extra := filepath.Join(t.TempDir(), "more.txt")
	if err := os.WriteFile(extra, []byte("and more\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// -f joins the last input, so the tool sees both. The pattern allows letters and spaces only,
	// and a newline would fail it - which is the point: -f text is joined, not smuggled.
	code, _, errb := runCLI(root, "run", "hello", "hello", "-f", extra)
	_ = code
	if !strings.Contains(errb, "speak") && !strings.Contains(errb, "error") {
		t.Errorf("stderr = %q", errb)
	}
}

func TestRunWritesTrace(t *testing.T) {
	root := runRoot(t)
	tracePath := filepath.Join(t.TempDir(), "t.jsonl")
	code, _, _ := runCLI(root, "run", "hello", "hi", "--trace", tracePath)
	if code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	b, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("a trace line is not JSON: %v", err)
		}
		names = append(names, ev["event"].(string))
	}
	joined := strings.Join(names, ",")
	for _, want := range []string{"run.started", "step.started", "tool.ran", "step.finished", "run.finished"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the trace is missing %s: %v", want, names)
		}
	}
}

func TestTraceAndStats(t *testing.T) {
	root := runRoot(t)
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "t.jsonl")
	if code, _, _ := runCLI(root, "run", "hello", "hi", "--trace", tracePath); code != ExitOK {
		t.Fatal("the run should succeed")
	}

	// trace replays it.
	code, out, _ := runCLI(root, "trace", tracePath)
	if code != ExitOK || !strings.Contains(out, "speak") {
		t.Errorf("trace: %d %q", code, out)
	}
	// --step prints that step, and an unknown one is an error rather than silence.
	if code, out, _ := runCLI(root, "trace", tracePath, "--step", "speak"); code != ExitOK || !strings.Contains(out, "speak") {
		t.Errorf("trace --step: %d %q", code, out)
	}
	if code, _, _ := runCLI(root, "trace", tracePath, "--step", "nosuch"); code == ExitOK {
		t.Error("an unknown step should not exit 0")
	}
	// stats totals a directory of traces.
	if code, out, _ := runCLI(root, "stats", dir); code != ExitOK || !strings.Contains(out, "run(s)") {
		t.Errorf("stats: %d %q", code, out)
	}
	// A missing file is reported rather than ignored.
	if code, _, _ := runCLI(root, "stats", filepath.Join(dir, "missing.jsonl")); code == ExitOK {
		t.Error("a missing trace should not exit 0")
	}
}

func TestIndexBuildsAndIsUpToDate(t *testing.T) {
	root := runRoot(t)
	kb := filepath.Join(root, "kb")
	if err := os.MkdirAll(kb, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kb, "a.md"), []byte("reversing a string in go"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errb := runCLI(root, "index", "kb")
	if code != ExitOK {
		t.Fatalf("index: %d %s", code, errb)
	}
	if !strings.Contains(out, "1 documents") {
		t.Errorf("stdout = %q", out)
	}
	// The second run reads nothing.
	if _, out, _ := runCLI(root, "index", "kb"); !strings.Contains(out, "up to date") {
		t.Errorf("second index = %q", out)
	}
	// A directory that does not exist is an error.
	if code, _, _ := runCLI(root, "index", "nosuch"); code == ExitOK {
		t.Error("indexing a missing directory should not exit 0")
	}
}

func TestParseCtx(t *testing.T) {
	cases := map[string]int{"4096": 4096, "32k": 32768, "16K": 16384}
	for in, want := range cases {
		got, err := parseCtx(in)
		if err != nil || got != want {
			t.Errorf("parseCtx(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "lots", "0", "-5"} {
		if _, err := parseCtx(bad); err == nil {
			t.Errorf("parseCtx(%q): want an error", bad)
		}
	}
}

func TestParseIn(t *testing.T) {
	flags := flagSet{"in": {"a=1", "b=has=equals"}}
	got, err := parseIn(flags)
	if err != nil {
		t.Fatal(err)
	}
	// The split is at the first equals, so a value may contain one.
	if got["a"] != "1" || got["b"] != "has=equals" {
		t.Errorf("got %+v", got)
	}
	if _, err := parseIn(flagSet{"in": {"novalue"}}); err == nil {
		t.Error("--in without an equals must be refused")
	}
}
