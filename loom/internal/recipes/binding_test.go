package recipes

import (
	"strings"
	"testing"

	"github.com/CurtisDSlone/loom/internal/yamlx"
)

func TestParseReference(t *testing.T) {
	ok := []struct {
		in    string
		root  RefRoot
		name  string
		field []string
	}{
		{"input.task", RefInput, "task", nil},
		{"run.workspace", RefRun, "workspace", nil},
		{"run.id", RefRun, "id", nil},
		{"item", RefItem, "", nil},
		{"item.path", RefItem, "", []string{"path"}},
		{"code", RefStep, "code", nil},
		{"plan.name", RefStep, "plan", []string{"name"}},
		{"files.0.output", RefStep, "files", []string{"0", "output"}},
		{"route.choice", RefStep, "route", []string{"choice"}},
	}
	for _, c := range ok {
		got, err := ParseReference(c.in)
		if err != nil {
			t.Errorf("ParseReference(%q): %v", c.in, err)
			continue
		}
		if got.Root != c.root || got.Name != c.name {
			t.Errorf("ParseReference(%q) = root %v name %q, want root %v name %q", c.in, got.Root, got.Name, c.root, c.name)
		}
		if strings.Join(got.Fields, ".") != strings.Join(c.field, ".") {
			t.Errorf("ParseReference(%q) fields = %v, want %v", c.in, got.Fields, c.field)
		}
	}

	bad := []string{"", "  ", "Input.task", "input", "input.a.b", "run", "run.a.b", "a..b", "a.", ".a", "UPPER", "has-dash", "has space"}
	for _, c := range bad {
		if _, err := ParseReference(c); err == nil {
			t.Errorf("ParseReference(%q): want an error", c)
		}
	}
}

// bind parses one binding from YAML text of the form "x: <binding>".
func bind(t *testing.T, text string, allowFit bool) (Binding, Problems) {
	t.Helper()
	n, err := yamlx.Parse(text)
	if err != nil {
		t.Fatalf("yaml: %v", err)
	}
	v, _ := n.Get("x")
	var ps Problems
	b, _ := ParseBinding(v, "/root", "r.yaml", "context.x", allowFit, &ps)
	return b, ps
}

func TestBindingForms(t *testing.T) {
	cases := []struct {
		name string
		text string
		kind BindingKind
	}{
		{"shorthand ref", "x: input.task", BindRef},
		{"from", "x: {from: input.task}", BindRef},
		{"value", "x: {value: Release}", BindValue},
		{"file", "x: {file: context/a.md}", BindFile},
		{"file_at", "x: {file_at: input.notes}", BindFileAt},
		{"env", "x: {env: DOTNET_ROOT}", BindEnv},
		{"read", "x: {read: context/*.md}", BindRead},
		{"read list", "x: {read: [a.md, b.md]}", BindRead},
		{"find", "x: {find: context, query: input.task}", BindFind},
	}
	for _, c := range cases {
		b, ps := bind(t, c.text, true)
		if ps.HasError() {
			t.Errorf("%s: %v", c.name, ps)
			continue
		}
		if b.Kind != c.kind {
			t.Errorf("%s: kind = %v, want %v", c.name, b.Kind, c.kind)
		}
	}
}

func TestBindingDefaults(t *testing.T) {
	b, _ := bind(t, "x: {read: a/*.md}", true)
	if b.K != DefaultReadK {
		t.Errorf("read k = %d, want %d", b.K, DefaultReadK)
	}
	b, _ = bind(t, "x: {find: a, query: input.q}", true)
	if b.K != DefaultFindK {
		t.Errorf("find k = %d, want %d", b.K, DefaultFindK)
	}
	b, _ = bind(t, "x: input.task", true)
	if b.MaxChars != DefaultMaxChars {
		t.Errorf("max_chars = %d, want %d", b.MaxChars, DefaultMaxChars)
	}
	if b.Fit != FitKeep || b.CutFrom != CutEnd {
		t.Errorf("fit/cut defaults = %v/%v, want keep/end", b.Fit, b.CutFrom)
	}
}

// The security rule: a path may be named by an input, never by anything the model can reach.
func TestFileAtTakesAnInputOnly(t *testing.T) {
	refused := []string{
		"x: {file_at: plan}",
		"x: {file_at: plan.path}",
		"x: {file_at: run.workspace}",
		"x: {file_at: item}",
		"x: {file_at: item.path}",
	}
	for _, text := range refused {
		_, ps := bind(t, text, true)
		if !ps.HasError() {
			t.Errorf("%s: want an error", text)
			continue
		}
		if !strings.Contains(ps[0].Message, "which the model could choose") {
			t.Errorf("%s: message = %q", text, ps[0].Message)
		}
	}
	if _, ps := bind(t, "x: {file_at: input.notes}", true); ps.HasError() {
		t.Errorf("file_at: input.notes should be allowed: %v", ps)
	}
}

func TestBindingRefusals(t *testing.T) {
	cases := []struct{ name, text string }{
		{"no source", "x: {max_chars: 10}"},
		{"two sources", "x: {value: a, file: b.md}"},
		{"unknown key", "x: {value: a, nope: 1}"},
		{"find without query", "x: {find: context}"},
		{"query is a read", "x: {find: context, query: {read: a.md}}"},
		{"query is a find", "x: {find: context, query: {find: c, query: input.q}}"},
		{"query without find", "x: {value: a, query: input.q}"},
		{"k without read or find", "x: {value: a, k: 3}"},
		{"k too big", "x: {read: a.md, k: 51}"},
		{"k zero", "x: {read: a.md, k: 0}"},
		{"max_chars zero", "x: {value: a, max_chars: 0}"},
		{"max_chars too big", "x: {value: a, max_chars: 1000001}"},
		{"max_chars not a number", "x: {value: a, max_chars: lots}"},
		{"bad cut_from", "x: {value: a, cut_from: sideways}"},
		{"bad fit", "x: {value: a, fit: shrink}"},
		{"file escapes root", "x: {file: ../secret}"},
		{"file absolute", "x: {file: /etc/passwd}"},
		{"read escapes root", "x: {read: [a.md, ../b.md]}"},
		{"find escapes root", "x: {find: .., query: input.q}"},
		{"empty read list", "x: {read: []}"},
		{"sequence is not a binding", "x: [a, b]"},
	}
	for _, c := range cases {
		if _, ps := bind(t, c.text, true); !ps.HasError() {
			t.Errorf("%s: want an error for %s", c.name, c.text)
		}
	}
}

// fit only means something where there is a prompt to fit.
func TestFitOnlyInContext(t *testing.T) {
	if _, ps := bind(t, "x: {value: a, fit: drop}", true); ps.HasError() {
		t.Errorf("fit in context should be allowed: %v", ps)
	}
	if _, ps := bind(t, "x: {value: a, fit: drop}", false); !ps.HasError() {
		t.Error("fit outside context should be refused")
	}
}

// A bare string that is not a reference is the common mistake; the message must show the fix.
func TestLiteralHint(t *testing.T) {
	_, ps := bind(t, "x: Release", true)
	if !ps.HasError() {
		t.Fatal("want an error")
	}
	if !strings.Contains(ps[0].Message, "{value: Release}") {
		t.Errorf("message = %q, want the {value: ...} hint", ps[0].Message)
	}
}
