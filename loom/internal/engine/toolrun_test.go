package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CurtisDSlone/loom/internal/tools"
)

func scriptRoot(t *testing.T, name, body string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func baseEnv() *EnvTable {
	return NewEnvTable(OsGetenv, nil).WithReserved("/root", "/root/workspace", "run1", "")
}

func TestRunToolCapturesOutput(t *testing.T) {
	root := scriptRoot(t, "echo.sh", "#!/bin/sh\necho out\necho err >&2\n")
	cat := &tools.Catalog{Interpreters: tools.DefaultInterpreters()}
	tool := &tools.Tool{Name: "echo", Script: "tools/echo.sh", Timeout: 10}

	res, err := RunTool(context.Background(), tool, cat, map[string]string{}, "", baseEnv(), root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Stdout) != "out" || strings.TrimSpace(res.Stderr) != "err" {
		t.Errorf("stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}
	// stderr is appended under a marker rather than discarded.
	if !strings.Contains(res.Output(), "[stderr]") {
		t.Errorf("Output = %q", res.Output())
	}
}

func TestRunToolStdinAndExitCode(t *testing.T) {
	root := scriptRoot(t, "cat.sh", "#!/bin/sh\ncat\nexit 3\n")
	cat := &tools.Catalog{Interpreters: tools.DefaultInterpreters()}
	tool := &tools.Tool{Name: "cat", Script: "tools/cat.sh", Stdin: true, Timeout: 10}

	res, err := RunTool(context.Background(), tool, cat, map[string]string{}, "hello", baseEnv(), root)
	if err == nil {
		t.Fatal("a non-zero exit must be an error")
	}
	if res.ExitCode != 3 {
		t.Errorf("exit = %d, want 3", res.ExitCode)
	}
	if strings.TrimSpace(res.Stdout) != "hello" {
		t.Errorf("stdin did not reach the tool: %q", res.Stdout)
	}
}

// Nothing from the operator's shell reaches a tool unless the base set or env_allow names it.
func TestToolEnvironmentIsBuilt(t *testing.T) {
	root := scriptRoot(t, "env.sh", "#!/bin/sh\nenv | sort\n")
	cat := &tools.Catalog{Interpreters: tools.DefaultInterpreters()}
	tool := &tools.Tool{Name: "env", Script: "tools/env.sh", Timeout: 10}

	t.Setenv("LOOM_TEST_SECRET", "do-not-leak")
	t.Setenv("LOOM_TEST_ALLOWED", "fine")

	env := NewEnvTable(OsGetenv, []string{"LOOM_TEST_ALLOWED"}).
		WithReserved("/root", "/root/workspace", "run1", "")
	res, err := RunTool(context.Background(), tool, cat, map[string]string{}, "", env, root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Stdout, "do-not-leak") {
		t.Error("a variable the tools file did not allow reached the tool")
	}
	if !strings.Contains(res.Stdout, "LOOM_TEST_ALLOWED=fine") {
		t.Error("env_allow should have passed the variable through")
	}
	for _, want := range []string{"LOOM_ROOT=", "LOOM_WORKSPACE=", "LOOM_RUN_ID=", "PATH="} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("missing %s in the tool environment", want)
		}
	}
}

// A recipe cannot override the engine's own names.
func TestReservedNamesCannotBeOverridden(t *testing.T) {
	env := NewEnvTable(func(string) (string, bool) { return "", false }, nil).
		With(LayerRecipe, map[string]string{"LOOM_ROOT": "/lies", "OK": "yes"}).
		WithReserved("/real", "/real/workspace", "run1", "")
	if v, _ := env.Get(EnvRoot); v != "/real" {
		t.Errorf("LOOM_ROOT = %q, want /real", v)
	}
	if v, _ := env.Get("OK"); v != "yes" {
		t.Errorf("an ordinary value should layer: %q", v)
	}
}

// The whole point of a process group: a grandchild that outlives its parent is still killed.
func TestTimeoutKillsTheWholeTree(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "alive")
	// The script starts a grandchild that would write the marker in 5s, then sleeps. A kill that
	// only reached the script would leave the grandchild to write it.
	body := "#!/bin/sh\n(sleep 5; touch " + marker + ") &\nsleep 30\n"
	root := scriptRoot(t, "tree.sh", body)
	cat := &tools.Catalog{Interpreters: tools.DefaultInterpreters()}
	tool := &tools.Tool{Name: "tree", Script: "tools/tree.sh", Timeout: 1}

	res, err := RunTool(context.Background(), tool, cat, map[string]string{}, "", baseEnv(), root)
	if err == nil || !res.TimedOut {
		t.Fatalf("want a timeout, got %v %+v", err, res)
	}
	time.Sleep(6 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a grandchild outlived the kill: the process group was not killed")
	}
}

// Ctrl+C must stop a tool and its children too.
func TestCancellationKillsTheTree(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "alive")
	body := "#!/bin/sh\n(sleep 5; touch " + marker + ") &\nsleep 30\n"
	root := scriptRoot(t, "tree.sh", body)
	cat := &tools.Catalog{Interpreters: tools.DefaultInterpreters()}
	tool := &tools.Tool{Name: "tree", Script: "tools/tree.sh", Timeout: 60}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	if _, err := RunTool(ctx, tool, cat, map[string]string{}, "", baseEnv(), root); err == nil {
		t.Fatal("want an error on cancellation")
	}
	time.Sleep(6 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a grandchild outlived cancellation")
	}
}

func TestBuildArgvRechecksValues(t *testing.T) {
	re := mustPattern(t, "^[A-Z][a-z]+$")
	tool := &tools.Tool{
		Name: "t", Script: "tools/x.sh",
		Args: []tools.Arg{{Name: "name", Kind: tools.ArgText, Pattern: re, PatternText: "^[A-Z][a-z]+$", Required: true}},
	}
	cat := &tools.Catalog{Interpreters: tools.DefaultInterpreters()}

	// A value that passes.
	if _, err := BuildArgv(tool, cat, map[string]string{"name": "Calc"}, "/root"); err != nil {
		t.Errorf("Calc should pass: %v", err)
	}
	// A value the model might produce that the pattern rejects: refused before the process starts.
	if _, err := BuildArgv(tool, cat, map[string]string{"name": "bad name"}, "/root"); err == nil {
		t.Error("an invalid value must be refused before the process starts")
	}
	// A NUL would truncate a command line.
	if _, err := BuildArgv(tool, cat, map[string]string{"name": "Ca\x00lc"}, "/root"); err == nil {
		t.Error("a NUL must be refused")
	}
	// A required argument with no value.
	if _, err := BuildArgv(tool, cat, map[string]string{}, "/root"); err == nil {
		t.Error("a missing required argument must be refused")
	}
}

func TestBuildArgvCommandForm(t *testing.T) {
	tok, err := tools.ParseArgvToken("{path}")
	if err != nil {
		t.Fatal(err)
	}
	tool := &tools.Tool{
		Name:    "ls",
		Command: []tools.Token{{Text: "ls"}, {Text: "-l"}, tok},
		Args:    []tools.Arg{{Name: "path", Kind: tools.ArgText, Required: true}},
	}
	argv, err := BuildArgv(tool, &tools.Catalog{}, map[string]string{"path": "a b/c"}, "/root")
	if err != nil {
		t.Fatal(err)
	}
	// A value with a space stays one argv element.
	if len(argv) != 3 || argv[2] != "a b/c" {
		t.Errorf("argv = %q", argv)
	}
}

func TestExportFile(t *testing.T) {
	dir := t.TempDir()
	e, err := NewExportFile(dir, "run1", "step")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Remove()

	// Mode 0600: an export may carry something the operator would not want readable.
	st, err := os.Stat(e.Path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", st.Mode().Perm())
	}

	content := "NAME=value\n# a comment\nOTHER=has=equals\nnot a pair\nLOOM_ROOT=/lies\nEMPTY=\n"
	if err := os.WriteFile(e.Path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := e.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got["NAME"] != "value" {
		t.Errorf("NAME = %q", got["NAME"])
	}
	// The value may contain an equals sign; the split is at the first one.
	if got["OTHER"] != "has=equals" {
		t.Errorf("OTHER = %q", got["OTHER"])
	}
	// A line that is not NAME=value is skipped, not fatal.
	if _, bad := got["not a pair"]; bad {
		t.Error("a malformed line should be skipped")
	}
	// A tool cannot export an engine name.
	if _, leaked := got["LOOM_ROOT"]; leaked {
		t.Error("a tool must not be able to export LOOM_ROOT")
	}
	if got["EMPTY"] != "" {
		t.Errorf("EMPTY = %q", got["EMPTY"])
	}
}

func TestDecodeUTF16(t *testing.T) {
	// UTF-16 LE with a mark, as several Windows tools write.
	le := []byte{0xFF, 0xFE, 'h', 0, 'i', 0}
	if got := decode(le, tools.EncodingUTF16); got != "hi" {
		t.Errorf("LE = %q", got)
	}
	be := []byte{0xFE, 0xFF, 0, 'h', 0, 'i'}
	if got := decode(be, tools.EncodingUTF16); got != "hi" {
		t.Errorf("BE = %q", got)
	}
	// A UTF-8 mark is stripped rather than becoming part of the output.
	if got := decode([]byte("\uFEFFhi"), tools.EncodingUTF8); got != "hi" {
		t.Errorf("UTF-8 BOM = %q", got)
	}
}

func mustPattern(t *testing.T, s string) *regexpWrap {
	t.Helper()
	return compileForTest(t, s)
}
