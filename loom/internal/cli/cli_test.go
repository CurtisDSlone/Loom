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
