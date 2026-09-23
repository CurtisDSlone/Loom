package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tempBuffer(t *testing.T, content string) *Buffer {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "context.md")
	if content != "" {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &Buffer{Path: p, Text: content}
}

func TestParseBlocks(t *testing.T) {
	raw := "my own notes\n\n" +
		Marker + "build" + MarkerEnd + "\nerror CS1002\n\n" +
		Marker + "tests" + MarkerEnd + "\n3 failed\n"
	blocks := ParseBlocks(raw)
	if len(blocks) != 3 {
		t.Fatalf("blocks = %d, want 3: %+v", len(blocks), blocks)
	}
	// Text before the first marker is never invisible.
	if blocks[0].Label != "notes" || blocks[0].Marked {
		t.Errorf("lead block = %+v", blocks[0])
	}
	if blocks[0].Text != "my own notes" {
		t.Errorf("lead text = %q", blocks[0].Text)
	}
	if blocks[1].Label != "build" || blocks[1].Text != "error CS1002" {
		t.Errorf("build block = %+v", blocks[1])
	}
	if blocks[2].Label != "tests" || blocks[2].Text != "3 failed" {
		t.Errorf("tests block = %+v", blocks[2])
	}
}

func TestParseEmptyAndUnmarked(t *testing.T) {
	if got := ParseBlocks(""); len(got) != 0 {
		t.Errorf("empty = %+v", got)
	}
	if got := ParseBlocks("   \n\n"); len(got) != 0 {
		t.Errorf("whitespace only = %+v", got)
	}
	got := ParseBlocks("just notes, no pins\n")
	if len(got) != 1 || got[0].Label != "notes" || got[0].Marked {
		t.Errorf("unmarked = %+v", got)
	}
}

func TestAddAndList(t *testing.T) {
	b := tempBuffer(t, "")
	if err := b.Add("build", "error CS1002", DefaultPinMax); err != nil {
		t.Fatal(err)
	}
	if err := b.Add("tests", "3 failed", DefaultPinMax); err != nil {
		t.Fatal(err)
	}
	blocks := ParseBlocks(b.Text)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %d: %q", len(blocks), b.Text)
	}
	if blocks[0].Label != "build" || blocks[1].Label != "tests" {
		t.Errorf("labels = %q, %q", blocks[0].Label, blocks[1].Label)
	}
	// It is on disk, not only in memory.
	raw, err := os.ReadFile(b.Path)
	if err != nil || string(raw) != b.Text {
		t.Errorf("file = %q, buffer = %q", string(raw), b.Text)
	}
}

// The property the whole format exists for: dropping a block gives the file back exactly as it
// was, byte for byte, because the block's span owns the blank line the pin wrote.
//
// The one deliberate exception is a file that did not end in a newline. Pinning ends it properly
// first, as its own change, and a drop does not undo that - which is why every case below is
// written with its trailing newline and the exception has a test of its own.
func TestDropRestoresTheFileByteForByte(t *testing.T) {
	cases := []string{
		"",
		"the operator's own notes\n",
		"notes\n\nwith a blank line\n",
		"\uFEFFa file with a byte-order mark\n",
		"crlf notes\r\nsecond line\r\n",
		"a\n\n\n\nlot of blank lines\n",
		"notes\n\n",
		"# a heading\n\nand a paragraph\n",
	}
	for _, before := range cases {
		b := tempBuffer(t, before)
		if err := b.Add("pinned", "some piped output", DefaultPinMax); err != nil {
			t.Fatalf("%q: %v", before, err)
		}
		n := len(ParseBlocks(b.Text))
		if err := b.Drop(n); err != nil {
			t.Fatalf("%q: %v", before, err)
		}
		if b.Text != before {
			t.Errorf("drop did not restore\n before: %q\n  after: %q", before, b.Text)
		}
	}
}

// Several pins and drops in any order leave the file as it started.
func TestDropRestoresAfterManyPins(t *testing.T) {
	const before = "notes the operator typed\n"
	b := tempBuffer(t, before)
	for _, l := range []string{"one", "two", "three", "four"} {
		if err := b.Add(l, "body of "+l, DefaultPinMax); err != nil {
			t.Fatal(err)
		}
	}
	// Drop from the end, then from the middle, then what is left.
	for _, n := range []int{5, 3, 2, 2} {
		if err := b.Drop(n); err != nil {
			t.Fatalf("drop %d: %v", n, err)
		}
	}
	if b.Text != before {
		t.Errorf("after pinning four and dropping four:\n before: %q\n  after: %q", before, b.Text)
	}
}

// A file with no trailing newline is ended properly by the first pin, and stays that way. Doing it
// as a separate change is what keeps every pin's span exactly what a drop removes.
func TestPinEndsAnUnterminatedFile(t *testing.T) {
	b := tempBuffer(t, "notes with no trailing newline")
	if err := b.Add("x", "body", DefaultPinMax); err != nil {
		t.Fatal(err)
	}
	if err := b.Drop(len(ParseBlocks(b.Text))); err != nil {
		t.Fatal(err)
	}
	if b.Text != "notes with no trailing newline\n" {
		t.Errorf("text = %q, want the notes with one newline added", b.Text)
	}
}

func TestDropTheRightBlock(t *testing.T) {
	b := tempBuffer(t, "notes\n")
	for _, l := range []string{"one", "two", "three"} {
		if err := b.Add(l, "body of "+l, DefaultPinMax); err != nil {
			t.Fatal(err)
		}
	}
	// Blocks are numbered as `loom ctx` prints them: notes, one, two, three.
	if err := b.Drop(3); err != nil {
		t.Fatal(err)
	}
	blocks := ParseBlocks(b.Text)
	labels := make([]string, len(blocks))
	for i, blk := range blocks {
		labels[i] = blk.Label
	}
	if strings.Join(labels, ",") != "notes,one,three" {
		t.Errorf("labels = %v", labels)
	}
	// The operator's own text is untouched.
	if !strings.HasPrefix(b.Text, "notes\n") {
		t.Errorf("lead text was rewritten: %q", b.Text)
	}
	if err := b.Drop(99); err == nil {
		t.Error("an out-of-range drop must be refused")
	}
	if err := b.Drop(0); err == nil {
		t.Error("block 0 must be refused")
	}
}

func TestClearEmptiesButKeepsTheFile(t *testing.T) {
	b := tempBuffer(t, "notes\n")
	if err := b.Add("x", "body", DefaultPinMax); err != nil {
		t.Fatal(err)
	}
	if err := b.Clear(); err != nil {
		t.Fatal(err)
	}
	if b.Text != "" {
		t.Errorf("text = %q", b.Text)
	}
	if _, err := os.Stat(b.Path); err != nil {
		t.Errorf("the file should still exist: %v", err)
	}
}

// A pinned block is cut with a visible marker: you read the whole output, the model gets a slice.
func TestPinIsCut(t *testing.T) {
	b := tempBuffer(t, "")
	big := strings.Repeat("x", 10000)
	if err := b.Add("log", big, 100); err != nil {
		t.Fatal(err)
	}
	blocks := ParseBlocks(b.Text)
	if len(blocks) != 1 {
		t.Fatalf("blocks = %d", len(blocks))
	}
	if len(blocks[0].Text) > 200 {
		t.Errorf("block is %d chars, should have been cut", len(blocks[0].Text))
	}
	if !strings.Contains(blocks[0].Text, "cut at 100 characters of 10000") {
		t.Errorf("the cut should say what it did: %q", blocks[0].Text)
	}
	// max 0 pins all of it.
	b2 := tempBuffer(t, "")
	if err := b2.Add("log", big, 0); err != nil {
		t.Fatal(err)
	}
	if got := ParseBlocks(b2.Text)[0]; len(got.Text) != 10000 {
		t.Errorf("max 0 should pin everything, got %d chars", len(got.Text))
	}
}

func TestAddRefusals(t *testing.T) {
	b := tempBuffer(t, "")
	if err := b.Add("x", "   ", DefaultPinMax); err == nil {
		t.Error("pinning nothing must be refused")
	}
	if err := b.Add("bad\nlabel", "body", DefaultPinMax); err == nil {
		t.Error("a multi-line label must be refused")
	}
	// A label carrying the marker terminator would let a pin forge a block boundary.
	if err := b.Add("x "+MarkerEnd, "body", DefaultPinMax); err == nil {
		t.Error("a label containing the marker end must be refused")
	}
}

// CRLF in, CRLF out: pinning into a Windows-authored file does not mix line endings.
func TestLineEndingsArePreserved(t *testing.T) {
	b := tempBuffer(t, "notes\r\n")
	if err := b.Add("x", "body", DefaultPinMax); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ReplaceAll(b.Text, "\r\n", ""), "\n") {
		t.Errorf("a bare LF crept into a CRLF file: %q", b.Text)
	}
}

func TestOpenBuffer(t *testing.T) {
	root := t.TempDir()
	// With no session, the buffer is under the root and is not created until a pin.
	b, err := OpenBuffer(root, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if b.Override || !strings.HasSuffix(b.Path, DefaultBufferPath) {
		t.Errorf("default buffer = %+v", b)
	}
	if _, err := os.Stat(b.Path); !os.IsNotExist(err) {
		t.Error("opening must not create the file")
	}

	// LOOM_SESSION points it at a project's own file.
	dir := t.TempDir()
	sess := filepath.Join(dir, "session.md")
	b, err = OpenBuffer(root, func(n string) string {
		if n == "LOOM_SESSION" {
			return sess
		}
		return ""
	})
	if err != nil || !b.Override || b.Path != sess {
		t.Errorf("session buffer = %+v, %v", b, err)
	}
}

// A mistyped session path must be refused before anything is written, so pin and clear cannot be
// aimed at source code or a binary.
func TestSessionPathIsChecked(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	bad := []string{
		filepath.Join(dir, "main.go"),
		filepath.Join(dir, "binary"),
		filepath.Join(dir, "nosuchfolder", "notes.md"),
	}
	for _, p := range bad {
		_, err := OpenBuffer(root, func(n string) string {
			if n == "LOOM_SESSION" {
				return p
			}
			return ""
		})
		if err == nil {
			t.Errorf("LOOM_SESSION=%s must be refused", p)
		}
	}
}
