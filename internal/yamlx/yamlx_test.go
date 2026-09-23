package yamlx

import "testing"

func parse(t *testing.T, text string) *Node {
	t.Helper()
	n, err := Parse(text)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return n
}

// The rule the engine depends on: a scalar is the text the operator wrote. A struct-tag decoder
// would turn most of these into booleans, numbers or nil.
func TestScalarsAreReadAsWritten(t *testing.T) {
	n := parse(t, `
a: yes
b: no
c: "1.10"
d: 1.10
e: ~
f: null
g: true
h: On
i: 0x1F
j: 007
`)
	want := map[string]string{
		"a": "yes", "b": "no", "c": "1.10", "d": "1.10", "e": "~",
		"f": "null", "g": "true", "h": "On", "i": "0x1F", "j": "007",
	}
	for k, w := range want {
		v, ok := n.Get(k)
		if !ok {
			t.Errorf("key %q missing", k)
			continue
		}
		if v.Kind != Scalar || v.Value != w {
			t.Errorf("key %q = %q, want %q", k, v.Value, w)
		}
	}
}

func TestMappingKeepsOrderAndLines(t *testing.T) {
	n := parse(t, "first: 1\nsecond: 2\nthird: 3\n")
	got := n.Keys()
	want := []string{"first", "second", "third"}
	if len(got) != len(want) {
		t.Fatalf("Keys() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Keys() = %v, want %v", got, want)
		}
	}
	if line := n.KeyLine("second"); line != 2 {
		t.Errorf("KeyLine(second) = %d, want 2", line)
	}
}

func TestSequence(t *testing.T) {
	n := parse(t, "steps:\n  - a\n  - b\n")
	v, _ := n.Get("steps")
	if v.Kind != Sequence || len(v.Items) != 2 {
		t.Fatalf("got kind %v with %d items", v.Kind, len(v.Items))
	}
	if v.Items[0].Value != "a" || v.Items[1].Value != "b" {
		t.Errorf("items = %q, %q", v.Items[0].Value, v.Items[1].Value)
	}
}

func TestRefusals(t *testing.T) {
	cases := []struct{ name, text string }{
		{"anchor", "base: &a\n  x: 1\nuse:\n  y: 2\n"},
		{"alias", "base: &a 1\nuse: *a\n"},
		{"tag", "value: !!binary aGk=\n"},
		{"custom tag", "value: !Custom hi\n"},
		{"duplicate key", "a: 1\na: 2\n"},
		{"duplicate nested", "outer:\n  k: 1\n  k: 2\n"},
		{"two documents", "a: 1\n---\nb: 2\n"},
		{"syntax", "a: [1, 2\n"},
	}
	for _, c := range cases {
		if _, err := Parse(c.text); err == nil {
			t.Errorf("%s: want an error, got none", c.name)
		}
	}
}

func TestEmptyIsNotAnError(t *testing.T) {
	for _, text := range []string{"", "   \n", "# just a comment\n"} {
		n, err := Parse(text)
		if err != nil {
			t.Errorf("Parse(%q) = %v, want no error", text, err)
		}
		if n != nil {
			t.Errorf("Parse(%q) = %v, want nil", text, n)
		}
	}
}

func TestBomIsTrimmed(t *testing.T) {
	n := parse(t, "\uFEFFrecipe: csharp\n")
	v, ok := n.Get("recipe")
	if !ok || v.Value != "csharp" {
		t.Errorf("recipe = %v, %v; want csharp", v, ok)
	}
}

func TestDuplicateKeyErrorNamesBothLines(t *testing.T) {
	_, err := Parse("a: 1\nb: 2\na: 3\n")
	if err == nil {
		t.Fatal("want an error")
	}
	if got := err.Error(); got != `line 3: duplicate key "a" (already given on line 1)` {
		t.Errorf("error = %q", got)
	}
}
