package pathx

import "testing"

func TestParseAccepts(t *testing.T) {
	cases := []struct{ in, wantRel string }{
		{"context/csharp5.md", "context/csharp5.md"},
		{"tools/tools.yaml", "tools/tools.yaml"},
		{"a.md", "a.md"},
		{"./a.md", "a.md"},
		{"a//b.md", "a/b.md"},
		// ".." that does not climb above the root is fine once normalized.
		{"a/../b.md", "b.md"},
		{"a/b/../../c.md", "c.md"},
		{"workspace/sub/dir", "workspace/sub/dir"},
	}
	for _, c := range cases {
		got, err := Parse("/root", c.in)
		if err != nil {
			t.Errorf("Parse(%q) unexpected error: %v", c.in, err)
			continue
		}
		if got.Rel != c.wantRel {
			t.Errorf("Parse(%q).Rel = %q, want %q", c.in, got.Rel, c.wantRel)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	cases := []struct{ name, in string }{
		{"empty", ""},
		{"blank", "   "},
		{"absolute", "/etc/passwd"},
		{"climbs", "../secret"},
		{"climbs deep", "a/../../secret"},
		{"climbs to root", ".."},
		{"dot", "."},
		{"drive letter backslash", `C:\Windows\System32`},
		{"drive letter slash", "C:/Windows"},
		{"drive relative", "C:secret"},
		{"bare drive", "C:"},
		{"lowercase drive", "c:/windows"},
		{"backslash separator", `a\b.md`},
		{"backslash climb", `..\..\secret`},
		{"nul byte", "a\x00b"},
	}
	for _, c := range cases {
		if got, err := Parse("/root", c.in); err == nil {
			t.Errorf("%s: Parse(%q) = %q, want an error", c.name, c.in, got.Rel)
		}
	}
}

func TestFullJoinsRoot(t *testing.T) {
	p, err := Parse("/root", "context/a.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := "/root/context/a.md"; p.Full() != want {
		t.Errorf("Full() = %q, want %q", p.Full(), want)
	}
}
