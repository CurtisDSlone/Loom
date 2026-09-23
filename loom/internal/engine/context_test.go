package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/yamlx"
)

// fakeValues is a run state a test can write.
type fakeValues struct {
	inputs  map[string]string
	outputs map[string]*StepOutput
	run     map[string]string
	item    string
	hasItem bool
	recent  *StepOutput
}

func (f fakeValues) Input(n string) (string, bool) { v, ok := f.inputs[n]; return v, ok }
func (f fakeValues) Output(id string) *StepOutput  { return f.outputs[id] }
func (f fakeValues) MostRecentOutput() *StepOutput { return f.recent }
func (f fakeValues) Run(n string) (string, bool)   { v, ok := f.run[n]; return v, ok }
func (f fakeValues) Item() (string, bool)          { return f.item, f.hasItem }

// parseBinding builds one binding from YAML, as the loader would.
func parseBinding(t *testing.T, root, text string) recipes.Binding {
	t.Helper()
	n, err := yamlx.Parse("x: " + text)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := n.Get("x")
	var ps recipes.Problems
	b, ok := recipes.ParseBinding(v, root, "r.yaml", "context.x", true, &ps)
	if !ok {
		t.Fatalf("binding %q: %v", text, ps)
	}
	return b
}

func jsonOf(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestResolveReferences(t *testing.T) {
	root := t.TempDir()
	vals := fakeValues{
		inputs: map[string]string{"task": "reverse a string"},
		run:    map[string]string{"workspace": "workspace", "id": "20260922-1"},
		outputs: map[string]*StepOutput{
			"code": {Text: "package main"},
			"plan": {Text: `{"name":"Calc","files":[{"path":"a.go"},{"path":"b.go"}]}`,
				JSON: jsonOf(t, `{"name":"Calc","files":[{"path":"a.go"},{"path":"b.go"}]}`)},
			"route": {Text: "", JSON: jsonOf(t, `{"choice":null,"reason":"nothing fit"}`)},
		},
	}
	sc := Scope{Values: vals, Root: root, Env: func(string) (string, bool) { return "", false }}

	cases := []struct{ binding, want string }{
		{"input.task", "reverse a string"},
		{"run.workspace", "workspace"},
		{"run.id", "20260922-1"},
		{"code", "package main"},
		{"plan.name", "Calc"},
		{"plan.files.0.path", "a.go"},
		{"plan.files.1.path", "b.go"},
		// A JSON null resolves to empty text: that is what makes route.choice empty after a
		// choose took its default.
		{"route.choice", ""},
		{"route.reason", "nothing fit"},
	}
	for _, c := range cases {
		b := parseBinding(t, root, c.binding)
		got, err := ResolveValue(b, "context.x", sc)
		if err != nil {
			t.Errorf("%s: %v", c.binding, err)
			continue
		}
		if got.Text != c.want {
			t.Errorf("%s = %q, want %q", c.binding, got.Text, c.want)
		}
	}

	// A whole JSON value comes back as compact JSON, so it can be passed along.
	b := parseBinding(t, root, "plan.files")
	got, err := ResolveValue(b, "context.x", sc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.Text, `[{"path":"a.go"}`) {
		t.Errorf("a list should render as compact JSON, got %q", got.Text)
	}
}

func TestResolveErrors(t *testing.T) {
	root := t.TempDir()
	vals := fakeValues{
		inputs:  map[string]string{},
		outputs: map[string]*StepOutput{"text": {Text: "plain"}},
	}
	sc := Scope{Values: vals, Root: root, Env: func(string) (string, bool) { return "", false }}

	cases := []struct{ name, binding string }{
		{"missing input", "input.nope"},
		{"step not run", "other"},
		{"field on text", "text.field"},
		{"item outside foreach", "item"},
		{"missing env", "{env: NOPE}"},
		{"missing file", "{file: nope.md}"},
	}
	for _, c := range cases {
		b := parseBinding(t, root, c.binding)
		if _, err := ResolveValue(b, "context.x", sc); err == nil {
			t.Errorf("%s: want an error", c.name)
		}
	}

	// A field that does not exist is an error, not empty text: quietly substituting nothing
	// would hide the mistake until the output was used.
	vals.outputs["plan"] = &StepOutput{JSON: jsonOf(t, `{"a":1}`)}
	b := parseBinding(t, root, "plan.nope")
	if _, err := ResolveValue(b, "context.x", sc); err == nil {
		t.Error("a missing field must be an error")
	}
	// An index past the end of a list too.
	vals.outputs["l"] = &StepOutput{JSON: jsonOf(t, `{"items":[1,2]}`)}
	b = parseBinding(t, root, "l.items.5")
	if _, err := ResolveValue(b, "context.x", sc); err == nil {
		t.Error("an index past the end must be an error")
	}
}

func TestResolveFileAndCut(t *testing.T) {
	root := t.TempDir()
	body := strings.Repeat("abcdefghij", 20) // 200 chars
	if err := os.WriteFile(filepath.Join(root, "doc.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := Scope{Values: fakeValues{}, Root: root, Env: func(string) (string, bool) { return "", false }}

	b := parseBinding(t, root, "{file: doc.md}")
	got, err := ResolveValue(b, "context.x", sc)
	if err != nil || got.Text != body {
		t.Fatalf("file: %v %d chars", err, len(got.Text))
	}

	// A cut leaves a visible marker and records what it was.
	b = parseBinding(t, root, "{file: doc.md, max_chars: 100}")
	got, err = ResolveValue(b, "context.x", sc)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || got.OriginalChars != 200 || len(got.Text) > 100 {
		t.Errorf("cut = %+v len %d", got, len(got.Text))
	}
	if !strings.Contains(got.Text, "cut") {
		t.Errorf("a cut should be visible: %q", got.Text)
	}
	// cut_from start keeps the end.
	b = parseBinding(t, root, "{file: doc.md, max_chars: 100, cut_from: start}")
	got, _ = ResolveValue(b, "context.x", sc)
	if !strings.HasSuffix(got.Text, body[len(body)-10:]) {
		t.Errorf("cut_from start should keep the end: %q", got.Text)
	}
}

// file_at reads a file whose path came from an input, and the containment check happens here.
func TestFileAtIsRootChecked(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := parseBinding(t, root, "{file_at: input.notes}")

	ok := Scope{Values: fakeValues{inputs: map[string]string{"notes": "notes.md"}}, Root: root,
		Env: func(string) (string, bool) { return "", false }}
	got, err := ResolveValue(b, "context.x", ok)
	if err != nil || got.Text != "hello" {
		t.Fatalf("file_at: %v %q", err, got.Text)
	}

	// An input that tries to leave the root is refused when the step runs.
	for _, bad := range []string{"../../etc/passwd", "/etc/passwd", `C:\x`} {
		sc := Scope{Values: fakeValues{inputs: map[string]string{"notes": bad}}, Root: root,
			Env: func(string) (string, bool) { return "", false }}
		if _, err := ResolveValue(b, "context.x", sc); err == nil {
			t.Errorf("file_at %q must be refused", bad)
		}
	}
}

func TestResolveRead(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "docs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.md", "b.md", "c.md"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("body of "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sc := Scope{Values: fakeValues{}, Root: root, Env: func(string) (string, bool) { return "", false }}

	b := parseBinding(t, root, "{read: docs/*.md}")
	got, err := ResolveValue(b, "context.x", sc)
	if err != nil {
		t.Fatal(err)
	}
	// Each document gets a header line, in path order.
	for _, n := range []string{"a.md", "b.md", "c.md"} {
		if !strings.Contains(got.Text, "--- docs/"+n+" ---") {
			t.Errorf("missing header for %s in %q", n, got.Text)
		}
	}
	if strings.Index(got.Text, "a.md") > strings.Index(got.Text, "b.md") {
		t.Error("documents should be in path order")
	}

	// k caps how many come back, and the rest are named.
	b = parseBinding(t, root, "{read: docs/*.md, k: 2}")
	got, _ = ResolveValue(b, "context.x", sc)
	if strings.Contains(got.Text, "body of c.md") {
		t.Error("k=2 should leave the third out")
	}

	// A pattern matching nothing is an error at run time.
	b = parseBinding(t, root, "{read: docs/*.txt}")
	if _, err := ResolveValue(b, "context.x", sc); err == nil {
		t.Error("a pattern matching nothing must be an error")
	}
}

func TestResolveFind(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "kb")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "strings.md"), []byte("how to reverse a string"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "files.md"), []byte("reading a file"), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := Scope{Values: fakeValues{inputs: map[string]string{"task": "reverse a string"}},
		Root: root, Env: func(string) (string, bool) { return "", false }}

	b := parseBinding(t, root, "{find: kb, query: input.task, k: 1}")
	got, err := ResolveValue(b, "context.x", sc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Text, "strings.md") {
		t.Errorf("find should have ranked strings.md first: %q", got.Text)
	}
	if strings.Contains(got.Text, "files.md") {
		t.Errorf("k=1 should return one document: %q", got.Text)
	}
}

func TestResolveContextKeepsOrder(t *testing.T) {
	root := t.TempDir()
	sc := Scope{Values: fakeValues{inputs: map[string]string{"a": "1", "b": "2"}},
		Root: root, Env: func(string) (string, bool) { return "", false }}
	items := []recipes.NamedBinding{
		{Name: "second", Binding: parseBinding(t, root, "input.b")},
		{Name: "first", Binding: parseBinding(t, root, "input.a")},
	}
	got, err := ResolveContext(items, sc)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "second" || got[1].Name != "first" {
		t.Errorf("order not kept: %+v", got)
	}
}
