package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "recipes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tools", "tools.yaml"), []byte("tools: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func noEnv(string) string { return "" }

func TestFindRootWalksUp(t *testing.T) {
	root := makeRoot(t)
	deep := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := FindRoot("", noEnv, deep)
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Errorf("FindRoot = %q, want %q", got, root)
	}
}

func TestFindRootPrecedence(t *testing.T) {
	root := makeRoot(t)
	other := makeRoot(t)

	// --root wins over the environment.
	got, err := FindRoot(root, func(string) string { return other }, other)
	if err != nil || got != root {
		t.Errorf("--root should win: %q %v", got, err)
	}
	// LOOM_ROOT wins over walking up.
	got, err = FindRoot("", func(n string) string {
		if n == "LOOM_ROOT" {
			return other
		}
		return ""
	}, root)
	if err != nil || got != other {
		t.Errorf("LOOM_ROOT should win over the walk: %q %v", got, err)
	}
}

func TestFindRootErrors(t *testing.T) {
	empty := t.TempDir()
	if _, err := FindRoot("", noEnv, empty); err == nil {
		t.Error("want an error when there is no root")
	} else if !strings.Contains(err.Error(), "no loom root found") {
		t.Errorf("message = %v", err)
	}
	// A --root that is not a root says so rather than being walked up from.
	if _, err := FindRoot(empty, noEnv, empty); err == nil {
		t.Error("want an error for a --root that is not a root")
	}
}

func TestLoadModels(t *testing.T) {
	root := makeRoot(t)
	cfg := `[
  {"name":"native","kind":"openai","baseUrl":"http://172.18.160.1:11434/v1","model":"native:latest","apiKey":"ollama","numCtx":16384},
  {"name":"claude","kind":"claude","model":"claude-opus-4-8","apiKeyEnv":"ANTHROPIC_API_KEY"}
]`
	if err := os.WriteFile(filepath.Join(root, "models.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := LoadModels(root, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Profiles) != 2 {
		t.Fatalf("profiles = %d", len(m.Profiles))
	}
	n, ok := m.Find("native")
	if !ok || n.NumCtx != 16384 || n.Kind != KindOpenAI {
		t.Errorf("native = %+v", n)
	}
	// A literal key wins; an env key is read from the environment.
	if got := n.Key(noEnv); got != "ollama" {
		t.Errorf("Key = %q", got)
	}
	c, _ := m.Find("claude")
	if got := c.Key(func(s string) string {
		if s == "ANTHROPIC_API_KEY" {
			return "secret"
		}
		return ""
	}); got != "secret" {
		t.Errorf("env key = %q", got)
	}
	// Defaults are applied.
	if c.NumCtx != DefaultNumCtx || c.Timeout != DefaultTimeout {
		t.Errorf("defaults not applied: %+v", c)
	}
}

func TestLoadModelsMissingIsNotAnError(t *testing.T) {
	root := makeRoot(t)
	m, err := LoadModels(root, noEnv)
	if err != nil {
		t.Fatalf("a missing models.json should not be an error: %v", err)
	}
	if len(m.Profiles) != 0 {
		t.Errorf("profiles = %d, want 0", len(m.Profiles))
	}
}

func TestLoadModelsRefusals(t *testing.T) {
	cases := []struct{ name, json string }{
		{"no name", `[{"kind":"openai","model":"m","baseUrl":"http://x"}]`},
		{"duplicate names", `[{"name":"a","model":"m","baseUrl":"http://x"},{"name":"a","model":"n","baseUrl":"http://y"}]`},
		{"bad kind", `[{"name":"a","kind":"llama","model":"m"}]`},
		{"no model id", `[{"name":"a","kind":"openai","baseUrl":"http://x"}]`},
		{"openai without baseUrl", `[{"name":"a","kind":"openai","model":"m"}]`},
		{"not json", `{`},
	}
	for _, c := range cases {
		root := makeRoot(t)
		if err := os.WriteFile(filepath.Join(root, "models.json"), []byte(c.json), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadModels(root, noEnv); err == nil {
			t.Errorf("%s: want an error", c.name)
		}
	}
}

// The config search path is XDG, not %APPDATA%: this is the Linux port.
func TestModelsPathIsXDG(t *testing.T) {
	paths := ModelsPath("/root", func(n string) string {
		if n == "HOME" {
			return "/home/u"
		}
		return ""
	})
	joined := strings.Join(paths, " ")
	if !strings.Contains(joined, "/home/u/.config/loom/models.json") {
		t.Errorf("want an XDG fallback, got %v", paths)
	}
	if strings.Contains(joined, "AppData") {
		t.Errorf("no Windows paths on Linux: %v", paths)
	}
}
