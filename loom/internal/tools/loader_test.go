package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CurtisDSlone/loom/internal/recipes"
)

// withScript makes a root holding tools/<name>, so script: declarations resolve.
func withScript(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(root, "tools", n), []byte("#!/bin/sh\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func loadText(t *testing.T, root, text string) (*Catalog, recipes.Problems) {
	t.Helper()
	return Load(root, "tools/tools.yaml", text)
}

func TestLoadGoodCatalog(t *testing.T) {
	root := withScript(t, "build.sh", "check.py")
	text := `
timeout: 60s
env_allow: [GOPATH, GOCACHE]
tools:
  - name: go_check
    description: Format and vet a Go file. Prints OK or the diagnostics.
    script: tools/check.py
    stdin: true

  - name: build_project
    description: Build a project in the workspace.
    script: tools/build.sh
    args:
      name:
        description: The project name.
        pattern: "^[A-Za-z][A-Za-z0-9_]{0,40}$"
      mode:
        description: debug or release.
        enum: [debug, release]
        default: debug
    timeout: 180s

  - name: list_files
    description: List files with git.
    command: [git, ls-files, --, "{path}"]
    args:
      path:
        description: A path to list.
        pattern: "^[a-z0-9_/.-]+$"
`
	cat, ps := loadText(t, root, text)
	if ps.HasError() {
		t.Fatalf("problems: %v", ps)
	}
	if len(cat.Tools) != 3 {
		t.Fatalf("tools = %d, want 3", len(cat.Tools))
	}
	if cat.Timeout != 60 {
		t.Errorf("default timeout = %d", cat.Timeout)
	}
	if len(cat.EnvAllow) != 2 {
		t.Errorf("env_allow = %v", cat.EnvAllow)
	}

	gc, _ := cat.Find("go_check")
	if !gc.Stdin || gc.Script != "tools/check.py" {
		t.Errorf("go_check = %+v", gc)
	}
	bp, _ := cat.Find("build_project")
	if bp.Timeout != 180 {
		t.Errorf("build_project timeout = %d, want 180", bp.Timeout)
	}
	mode, _ := bp.Arg("mode")
	if mode.Required || mode.Default != "debug" {
		t.Errorf("mode arg = %+v", mode)
	}
	name, _ := bp.Arg("name")
	if !name.Required {
		t.Error("name should be required")
	}
	lf, _ := cat.Find("list_files")
	if len(lf.Command) != 4 {
		t.Errorf("command = %+v", lf.Command)
	}
}

func TestArgValidation(t *testing.T) {
	a := Arg{Name: "n", Kind: ArgText}
	re, err := compilePattern("^[A-Z][a-z]+$")
	if err != nil {
		t.Fatal(err)
	}
	a.Pattern = re
	if !a.Matches("Hello") {
		t.Error("Hello should match")
	}
	if a.Matches("hello") {
		t.Error("hello should not match")
	}
	// The anchoring that matters: $ must not match before a final newline, or a second line of
	// anything at all would pass a pattern that looks anchored.
	if a.Matches("Hello\nrm -rf /") {
		t.Error("a value with a second line must not match an anchored pattern")
	}

	i := Arg{Name: "i", Kind: ArgWholeNumber}
	if !i.Matches("42") || i.Matches("4.2") || i.Matches("x") {
		t.Error("integer matching is wrong")
	}
	b := Arg{Name: "b", Kind: ArgTrueFalse}
	if !b.Matches("true") || !b.Matches("false") || b.Matches("yes") {
		t.Error("boolean matching is wrong")
	}
	e := Arg{Name: "e", Kind: ArgText, Enum: []string{"debug", "release"}}
	if !e.Matches("debug") || e.Matches("Debug") {
		t.Error("enum matching is wrong")
	}
}

func TestLoadRefusals(t *testing.T) {
	root := withScript(t, "ok.sh")
	cases := []struct{ name, text string }{
		{"no tools key", "timeout: 60s\n"},
		{"tool without description", "tools:\n  - {name: a, script: tools/ok.sh}\n"},
		{"tool without name", "tools:\n  - {description: d, script: tools/ok.sh}\n"},
		{"script and command", "tools:\n  - {name: a, description: d, script: tools/ok.sh, command: [ls]}\n"},
		{"neither script nor command", "tools:\n  - {name: a, description: d}\n"},
		{"missing script file", "tools:\n  - {name: a, description: d, script: tools/nope.sh}\n"},
		{"script escapes root", "tools:\n  - {name: a, description: d, script: ../x.sh}\n"},
		{"cmd script", "tools:\n  - {name: a, description: d, script: tools/x.cmd}\n"},
		{"unknown extension", "tools:\n  - {name: a, description: d, script: tools/x.rb}\n"},
		{"duplicate names", "tools:\n  - {name: a, description: d, script: tools/ok.sh}\n  - {name: a, description: e, script: tools/ok.sh}\n"},
		{"arg without description", "tools:\n  - name: a\n    description: d\n    script: tools/ok.sh\n    args: {x: {type: string}}\n"},
		{"empty enum", "tools:\n  - name: a\n    description: d\n    script: tools/ok.sh\n    args: {x: {description: d, enum: []}}\n"},
		{"bad pattern", "tools:\n  - name: a\n    description: d\n    script: tools/ok.sh\n    args: {x: {description: d, pattern: \"[\"}}\n"},
		{"pattern on integer", "tools:\n  - name: a\n    description: d\n    script: tools/ok.sh\n    args: {x: {description: d, type: integer, pattern: \"^1$\"}}\n"},
		{"empty default", "tools:\n  - name: a\n    description: d\n    script: tools/ok.sh\n    args: {x: {description: d, default: \"\"}}\n"},
		{"default fails enum", "tools:\n  - name: a\n    description: d\n    script: tools/ok.sh\n    args: {x: {description: d, enum: [a, b], default: c}}\n"},
		{"default fails pattern", "tools:\n  - name: a\n    description: d\n    script: tools/ok.sh\n    args: {x: {description: d, pattern: \"^[0-9]+$\", default: abc}}\n"},
		{"env_allow reserved", "env_allow: [LOOM_ROOT]\ntools: []\n"},
		{"timeout over cap", "timeout: 31m\ntools: []\n"},
		{"command runs code", "tools:\n  - name: a\n    description: d\n    command: [bash, -c, \"{x}\"]\n    args: {x: {description: d}}\n"},
		{"placeholder is program", "tools:\n  - name: a\n    description: d\n    command: [\"{x}\", y]\n    args: {x: {description: d}}\n"},
		{"undeclared placeholder", "tools:\n  - {name: a, description: d, command: [ls, \"{x}\"]}\n"},
		{"unused arg", "tools:\n  - name: a\n    description: d\n    command: [ls]\n    args: {x: {description: d}}\n"},
		{"unknown tool key", "tools:\n  - {name: a, description: d, script: tools/ok.sh, retries: 2}\n"},
		{"bad output", "tools:\n  - {name: a, description: d, script: tools/ok.sh, output: xml}\n"},
		{"bad encoding", "tools:\n  - {name: a, description: d, script: tools/ok.sh, encoding: latin1}\n"},
	}
	for _, c := range cases {
		if _, ps := loadText(t, root, c.text); !ps.HasError() {
			t.Errorf("%s: want an error", c.name)
		}
	}
}

func TestInterpreterRules(t *testing.T) {
	root := withScript(t, "ok.sh")
	refused := []struct{ name, text string }{
		{"cmd interpreter", "interpreters:\n  .x: {command: [cmd, /c]}\ntools: []\n"},
		{"launcher interpreter", "interpreters:\n  .x: {command: [env]}\ntools: []\n"},
		{"placeholder in interpreter", "interpreters:\n  .x: {command: [bash, \"{v}\"]}\ntools: []\n"},
		{"ps without -File", "interpreters:\n  .ps1: {command: [pwsh, -NoProfile], args: powershell}\ntools: []\n"},
		{"ps with -Command", "interpreters:\n  .ps1: {command: [pwsh, -Command, -File], args: powershell}\ntools: []\n"},
		{"powershell style on bash", "interpreters:\n  .x: {command: [bash], args: powershell}\ntools: []\n"},
		{"bad extension", "interpreters:\n  sh: {command: [bash]}\ntools: []\n"},
		{"cmd extension", "interpreters:\n  .cmd: {command: [bash]}\ntools: []\n"},
		{"bad args style", "interpreters:\n  .x: {command: [bash], args: posix}\ntools: []\n"},
	}
	for _, c := range refused {
		if _, ps := loadText(t, root, c.text); !ps.HasError() {
			t.Errorf("%s: want an error", c.name)
		}
	}

	// A pwsh interpreter ending in -File is the supported way to keep PowerShell tools.
	ok := "interpreters:\n  .ps1: {command: [pwsh, -NoProfile, -NonInteractive, -File], args: powershell}\ntools: []\n"
	cat, ps := loadText(t, root, ok)
	if ps.HasError() {
		t.Fatalf("a -File interpreter should load: %v", ps)
	}
	if got := cat.Interpreters[".ps1"]; got.Style != StylePowerShell || len(got.Command) != 4 {
		t.Errorf("interpreter = %+v", got)
	}
}

func TestDefaultInterpreters(t *testing.T) {
	d := DefaultInterpreters()
	if got := d[".sh"].Command[0]; got != "bash" {
		t.Errorf(".sh -> %q, want bash", got)
	}
	// python3, not python: `python` is absent on modern distributions rather than old.
	if got := d[".py"].Command[0]; got != "python3" {
		t.Errorf(".py -> %q, want python3", got)
	}
	if _, has := d[".ps1"]; has {
		t.Error(".ps1 should not be a default; a tools.yaml declares it when it wants it")
	}
}

func TestOptionWarning(t *testing.T) {
	root := withScript(t, "ok.sh")
	// A bare value that could look like an option warns...
	text := "tools:\n  - name: a\n    description: d\n    command: [git, log, \"{x}\"]\n    args: {x: {description: d}}\n"
	_, ps := loadText(t, root, text)
	if ps.HasError() {
		t.Fatalf("should load with a warning: %v", ps)
	}
	if _, warns := ps.Counts(); warns == 0 {
		t.Error("want a warning about a value read as an option")
	}
	// ...and a literal -- before it settles the matter.
	text = "tools:\n  - name: a\n    description: d\n    command: [git, log, \"--\", \"{x}\"]\n    args: {x: {description: d}}\n"
	_, ps = loadText(t, root, text)
	if _, warns := ps.Counts(); warns != 0 {
		t.Errorf("a -- should settle it, got %v", ps)
	}
	// An anchored pattern settles it too.
	text = "tools:\n  - name: a\n    description: d\n    command: [git, log, \"{x}\"]\n    args: {x: {description: d, pattern: \"^[a-z]+$\"}}\n"
	_, ps = loadText(t, root, text)
	if _, warns := ps.Counts(); warns != 0 {
		t.Errorf("an anchored pattern should settle it, got %v", ps)
	}
}

func TestParseArgvToken(t *testing.T) {
	tk, err := ParseArgvToken("-Path:{path}")
	if err != nil {
		t.Fatal(err)
	}
	if len(tk.Placeholders) != 1 || tk.Placeholders[0] != "path" {
		t.Errorf("placeholders = %v", tk.Placeholders)
	}
	tk, err = ParseArgvToken("{{literal}}")
	if err != nil {
		t.Fatal(err)
	}
	if tk.HasPlaceholder() || tk.Text != "{literal}" {
		t.Errorf("escaped braces = %q, placeholders %v", tk.Text, tk.Placeholders)
	}
	for _, bad := range []string{"{unclosed", "closing}", "{}", "{Bad-Name}"} {
		if _, err := ParseArgvToken(bad); err == nil {
			t.Errorf("ParseArgvToken(%q): want an error", bad)
		}
	}
}

func TestSubstitute(t *testing.T) {
	tk, _ := ParseArgvToken("-Path:{path}")
	// A value with a space, a quote and a newline stays one argv element.
	got, ok := Substitute(tk, map[string]string{"path": `a b"c` + "\n" + `d`})
	if !ok || got != "-Path:a b\"c\nd" {
		t.Errorf("Substitute = %q, %v", got, ok)
	}
	// A token whose placeholder has no value is dropped whole, never left half-built.
	if _, ok := Substitute(tk, map[string]string{}); ok {
		t.Error("a missing value must drop the token")
	}
	if _, ok := Substitute(tk, map[string]string{"path": ""}); ok {
		t.Error("an empty value must drop the token")
	}
}

func TestBuildScriptArgs(t *testing.T) {
	args := []Arg{
		{Name: "name", Kind: ArgText},
		{Name: "force", Kind: ArgTrueFalse},
	}
	vals := map[string]string{"name": "Calc", "force": "true"}
	gnu := BuildScriptArgs(args, vals, StyleGnu)
	if strings.Join(gnu, " ") != "--name=Calc --force=true" {
		t.Errorf("gnu = %v", gnu)
	}
	ps := BuildScriptArgs(args, vals, StylePowerShell)
	// [switch] binds only bare: every -flag:value form errors under -File.
	if strings.Join(ps, " ") != "-name:Calc -force" {
		t.Errorf("powershell = %v", ps)
	}
	off := BuildScriptArgs(args, map[string]string{"name": "Calc", "force": "false"}, StylePowerShell)
	if strings.Join(off, " ") != "-name:Calc" {
		t.Errorf("a false switch should be omitted, got %v", off)
	}
}
