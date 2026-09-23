package search

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokensAndStem(t *testing.T) {
	got := Tokens("Hello, World_1! P/Invoke")
	want := "hello world_1 p invoke"
	if strings.Join(got, " ") != want {
		t.Errorf("Tokens = %v, want %q", got, want)
	}
	// Plurals stem; verb endings are left alone, because a technical corpus is full of nouns
	// that end in -ing and -ed.
	cases := map[string]string{
		"files": "file", "libraries": "library", "class": "class", "is": "is",
		"string": "string", "strings": "string", "thread": "thread",
		"boxes": "box", "matches": "match", "status": "status",
	}
	for in, w := range cases {
		if got := Stem(in); got != w {
			t.Errorf("Stem(%q) = %q, want %q", in, got, w)
		}
	}
}

func corpus() []Doc {
	return []Doc{
		{ID: "a.md", Title: "strings", Text: "how to reverse a string in go with runes"},
		{ID: "b.md", Title: "files", Text: "reading a file line by line"},
		{ID: "c.md", Title: "http", Text: "making an http request and reading the response"},
	}
}

func TestRank(t *testing.T) {
	hits := Rank(corpus(), "reverse a string", 3)
	if len(hits) == 0 {
		t.Fatal("no hits")
	}
	if hits[0].Doc.ID != "a.md" {
		t.Errorf("best = %s, want a.md", hits[0].Doc.ID)
	}
	// k caps the results.
	if got := Rank(corpus(), "reading", 1); len(got) != 1 {
		t.Errorf("k=1 returned %d", len(got))
	}
	// A query matching nothing returns nothing rather than everything.
	if got := Rank(corpus(), "zzzznothing", 3); len(got) != 0 {
		t.Errorf("want no hits, got %v", got)
	}
}

// Ties break by id, so two runs of the same recipe rank the same way.
func TestRankIsReproducible(t *testing.T) {
	docs := []Doc{
		{ID: "z.md", Text: "same words here"},
		{ID: "a.md", Text: "same words here"},
	}
	for i := 0; i < 5; i++ {
		hits := Rank(docs, "same words", 2)
		if len(hits) != 2 || hits[0].Doc.ID != "a.md" {
			t.Fatalf("run %d: %v", i, hits)
		}
	}
}

func makeCorpusDir(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "kb")
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestBuildCorpusSkipsNonText(t *testing.T) {
	root := makeCorpusDir(t, map[string]string{
		"a.md":              "hello",
		"sub/b.txt":         "world",
		"c.bin":             "\x00\x01",
		".git/config":       "secret",
		"node_modules/x.md": "noise",
	})
	docs, err := BuildCorpus(filepath.Join(root, "kb"))
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(docs))
	for _, d := range docs {
		ids = append(ids, d.ID)
	}
	got := strings.Join(ids, ",")
	if got != "a.md,sub/b.txt" {
		t.Errorf("docs = %q, want a.md,sub/b.txt", got)
	}
}

func TestIndexRoundTrip(t *testing.T) {
	root := makeCorpusDir(t, map[string]string{
		"a.md": "how to reverse a string in go",
		"b.md": "reading a file line by line",
		"c.md": "http requests and responses",
	})
	ix, err := Build(root, "kb")
	if err != nil {
		t.Fatal(err)
	}
	if docs, terms := ix.Stats(); docs != 3 || terms == 0 {
		t.Fatalf("stats = %d docs, %d terms", docs, terms)
	}
	if err := ix.Save(root); err != nil {
		t.Fatal(err)
	}
	back, err := LoadIndex(root, "kb")
	if err != nil || back == nil {
		t.Fatalf("LoadIndex = %v, %v", back, err)
	}
	if !back.UpToDate(root) {
		t.Error("a freshly built index should be up to date")
	}

	// The index ranks the same way reading everything does, and fills in the text of the winners.
	hits, err := back.Search(root, "kb", "reverse a string", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].Doc.ID != "a.md" {
		t.Fatalf("hits = %v", hits)
	}
	if !strings.Contains(hits[0].Doc.Text, "reverse") {
		t.Errorf("the winning document should carry its text: %q", hits[0].Doc.Text)
	}
}

// A changed corpus must not be searched with a stale index.
func TestFingerprintCatchesChange(t *testing.T) {
	root := makeCorpusDir(t, map[string]string{"a.md": "one"})
	ix, err := Build(root, "kb")
	if err != nil {
		t.Fatal(err)
	}
	if !ix.UpToDate(root) {
		t.Fatal("should start up to date")
	}
	if err := os.WriteFile(filepath.Join(root, "kb", "b.md"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ix.UpToDate(root) {
		t.Error("a new document must make the index stale")
	}
}

func TestFindUsesIndexWhenItCovers(t *testing.T) {
	root := makeCorpusDir(t, map[string]string{
		"a.md": "reverse a string",
		"b.md": "read a file",
	})
	ix, err := Build(root, "kb")
	if err != nil {
		t.Fatal(err)
	}
	hits, err := Find(root, "kb", "reverse", 1, ix)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Doc.ID != "a.md" {
		t.Errorf("hits = %v", hits)
	}
	// Without an index the same query still works on a small corpus.
	hits, err = Find(root, "kb", "reverse", 1, nil)
	if err != nil || len(hits) != 1 || hits[0].Doc.ID != "a.md" {
		t.Errorf("unindexed: %v %v", hits, err)
	}
}

// The common-word rule: a word in more than a tenth of a big corpus should not outweigh a rare one.
func TestCommonWordsDoNotDrown(t *testing.T) {
	var docs []Doc
	for i := 0; i < 200; i++ {
		docs = append(docs, Doc{ID: string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".md",
			Text: "how do i use the thing"})
	}
	docs = append(docs, Doc{ID: "zz.md", Text: "how do i use getwindowtext"})
	hits := Rank(docs, "how do i use getwindowtext", 1)
	if len(hits) == 0 || hits[0].Doc.ID != "zz.md" {
		t.Errorf("the rare word should decide: %v", hits)
	}
}

// A query of nothing but common words still has to match something.
func TestAllCommonWordsStillMatches(t *testing.T) {
	var docs []Doc
	for i := 0; i < 60; i++ {
		docs = append(docs, Doc{ID: string(rune('a'+i%26)) + string(rune('0'+i/26)) + ".md", Text: "how do i"})
	}
	if hits := Rank(docs, "how do i", 3); len(hits) == 0 {
		t.Error("a common-word query should still return something")
	}
}
