// Command codeindex builds a searchable map of loom from what the source says it is FOR.
//
// The convention came to loom through StoaGraph from the Ratchet harness:
//
//	// file-kw: context binding resolve cut labelled
//	// kw: rank bm25 whole-document idf
//
// `file-kw:` describes a FILE; `kw:` sits above a declaration and describes THAT symbol. They are
// written by whoever writes the code, because they are the thing a grep cannot infer: not what the
// code says, but what it is for.
//
// A file with no marker is still indexed - its keywords are derived from its doc comments and its
// declaration names. A marker overrides the derivation when the derived words are wrong or vague.
//
//	codeindex            write CODEINDEX.md and .codeidx/code.json
//	codeindex -check     exit 1 when the index is stale
//	codeindex -find w... search it
//
// An index nobody maintains is a map that lies, and a lying map is worse than no map, which is why
// -check exists and `make check` runs it.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// skipDirs are the top-level directories that hold no Go source worth indexing. They are matched
// by path so a package sharing a name with one is not dropped.
var skipDirs = map[string]bool{
	"bin": true, "workspace": true, "refdocs": true, "kb": true,
	"context": true, "recipes": true, "tools": true, "scratch": true,
}

// Entry is one indexed file.
type Entry struct {
	Path     string   `json:"path"`
	Package  string   `json:"package"`
	Summary  string   `json:"summary"`
	Keywords []string `json:"keywords"`
	Symbols  []Symbol `json:"symbols"`
}

// Symbol is one declaration worth finding on its own.
type Symbol struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Line     int      `json:"line"`
	Doc      string   `json:"doc"`
	Keywords []string `json:"keywords"`
}

// Index is the whole map.
type Index struct {
	Packages map[string]string `json:"packages"` // package path -> its doc summary
	Entries  []Entry           `json:"entries"`
}

const (
	indexMD   = "CODEINDEX.md"
	indexJSON = ".codeidx/code.json"
)

func main() {
	check := flag.Bool("check", false, "exit 1 when the index is stale")
	find := flag.Bool("find", false, "search the index for the words that follow")
	// The Go source and the map it produces live in different directories: the source is a module
	// of its own, the map belongs beside the harness a reader opens first.
	src := flag.String("src", ".", "directory holding the Go source to index")
	out := flag.String("out", ".", "directory to write CODEINDEX.md and .codeidx into")
	flag.Parse()

	srcRoot, err := filepath.Abs(*src)
	if err != nil {
		fail(err)
	}
	outRoot, err := filepath.Abs(*out)
	if err != nil {
		fail(err)
	}
	if *find {
		if err := search(outRoot, flag.Args()); err != nil {
			fail(err)
		}
		return
	}

	idx, err := build(srcRoot)
	if err != nil {
		fail(err)
	}
	md := render(idx)
	js, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		fail(err)
	}

	if *check {
		stale := false
		if old, err := os.ReadFile(filepath.Join(outRoot, indexMD)); err != nil || !bytes.Equal(old, []byte(md)) {
			stale = true
		}
		if stale {
			fmt.Fprintln(os.Stderr, "codeindex: the index is stale; run `make index`")
			os.Exit(1)
		}
		fmt.Printf("codeindex: %d files, up to date\n", len(idx.Entries))
		return
	}

	if err := os.WriteFile(filepath.Join(outRoot, indexMD), []byte(md), 0o644); err != nil {
		fail(err)
	}
	if err := os.MkdirAll(filepath.Join(outRoot, ".codeidx"), 0o755); err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(outRoot, indexJSON), js, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("codeindex: %d files, %d symbols\n", len(idx.Entries), countSymbols(idx))
}

func countSymbols(idx *Index) int {
	n := 0
	for _, e := range idx.Entries {
		n += len(e.Symbols)
	}
	return n
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "codeindex:", err)
	os.Exit(1)
}

// build walks the Go source and indexes every non-test file.
func build(root string) (*Index, error) {
	idx := &Index{Packages: map[string]string{}}
	fset := token.NewFileSet()

	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			// Skipped by PATH, not by name: `tools/` is the repo's scripts directory, but
			// `internal/tools/` is the package that holds every load-time refusal, and matching on
			// the name alone silently dropped it from the index.
			if skipDirs[filepath.ToSlash(rel)] || strings.HasPrefix(d.Name(), ".") && d.Name() != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		e, pkgDoc, err := indexFile(fset, p, filepath.ToSlash(filepath.Join(filepath.Base(root), rel)))
		if err != nil {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(e.Path))
		if pkgDoc != "" {
			if _, seen := idx.Packages[dir]; !seen {
				idx.Packages[dir] = pkgDoc
			}
		}
		idx.Entries = append(idx.Entries, *e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(idx.Entries, func(i, j int) bool { return idx.Entries[i].Path < idx.Entries[j].Path })
	return idx, nil
}

// indexFile reads one file's markers, doc comments and declarations.
func indexFile(fset *token.FileSet, path, rel string) (*Entry, string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, "", err
	}
	e := &Entry{Path: rel, Package: f.Name.Name}

	// A package doc on this file describes the package, not the file.
	pkgDoc := ""
	if f.Doc != nil {
		pkgDoc = firstSentence(f.Doc.Text())
	}

	fileKW := markerIn(string(src), "file-kw:")
	if len(fileKW) > 0 {
		e.Keywords = fileKW
	}
	if f.Doc != nil {
		e.Summary = firstSentence(f.Doc.Text())
	}

	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if !d.Name.IsExported() && !isNotable(d.Name.Name) {
				continue
			}
			e.Symbols = append(e.Symbols, symbolOf(fset, d.Name.Name, kindOfFunc(d), d.Pos(), docText(d.Doc)))
		case *ast.GenDecl:
			if d.Tok != token.TYPE && d.Tok != token.CONST && d.Tok != token.VAR {
				continue
			}
			groupDoc := docText(d.Doc)
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if !s.Name.IsExported() && !isNotable(s.Name.Name) {
						continue
					}
					dt := docText(s.Doc)
					if dt == "" {
						dt = groupDoc
					}
					e.Symbols = append(e.Symbols, symbolOf(fset, s.Name.Name, "type", s.Pos(), dt))
				case *ast.ValueSpec:
					for _, n := range s.Names {
						if !n.IsExported() {
							continue
						}
						dt := docText(s.Doc)
						if dt == "" {
							dt = groupDoc
						}
						kind := "const"
						if d.Tok == token.VAR {
							kind = "var"
						}
						e.Symbols = append(e.Symbols, symbolOf(fset, n.Name, kind, n.Pos(), dt))
					}
				}
			}
		}
	}

	// With no marker, the file's keywords are derived from its own summary, its package doc and
	// what it declares - so a file nobody annotated is still findable.
	if len(e.Keywords) == 0 {
		text := e.Summary + " " + pkgDoc
		for _, s := range e.Symbols {
			text += " " + splitCamel(s.Name) + " " + s.Doc
		}
		e.Keywords = keywordsOf(text, 14)
	}
	return e, pkgDoc, nil
}

func symbolOf(fset *token.FileSet, name, kind string, pos token.Pos, docStr string) Symbol {
	kw := markerIn(docStr, "kw:")
	if len(kw) == 0 {
		kw = keywordsOf(splitCamel(name)+" "+docStr, 8)
	}
	return Symbol{
		Name: name, Kind: kind, Line: fset.Position(pos).Line,
		Doc: firstSentence(docStr), Keywords: kw,
	}
}

func kindOfFunc(d *ast.FuncDecl) string {
	if d.Recv != nil && len(d.Recv.List) > 0 {
		return "method"
	}
	return "func"
}

func docText(g *ast.CommentGroup) string {
	if g == nil {
		return ""
	}
	return g.Text()
}

// markerIn reads an explicit `file-kw:` or `kw:` line, which is the author saying what this is for.
func markerIn(text, prefix string) []string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "//"))
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		var out []string
		for _, w := range strings.Fields(strings.TrimPrefix(line, prefix)) {
			w = strings.ToLower(strings.Trim(w, ",;."))
			if w != "" {
				out = append(out, w)
			}
		}
		return out
	}
	return nil
}

// stop are words that say nothing about what a file is for.
var stop = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`
the a an and or but of to in on for with that this it its is are was were be been being as at by
from not no so if then than when what which who whom how why all any each every one two into onto
out up down over under only also just can cannot could would should will shall may might must do
does did done has have had get gets set sets use uses used using make makes made see because they
them their there here where you your we our us he she him her his hers same other another more most
less least much many few first last next new old own via per both either neither nor yet once
returns return true false nil string int bool error err func type const var package
`) {
		stop[w] = true
	}
}

// keywordsOf picks the words that carry meaning, most frequent first, then alphabetical so the
// index is stable between runs.
func keywordsOf(text string, max int) []string {
	counts := map[string]int{}
	var order []string
	for _, raw := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) {
		w := strings.Trim(raw, "_-")
		if len(w) < 3 || stop[w] {
			continue
		}
		if counts[w] == 0 {
			order = append(order, w)
		}
		counts[w]++
	}
	sort.SliceStable(order, func(i, j int) bool {
		if counts[order[i]] != counts[order[j]] {
			return counts[order[i]] > counts[order[j]]
		}
		return order[i] < order[j]
	})
	if len(order) > max {
		order = order[:max]
	}
	sort.Strings(order)
	return order
}

// splitCamel turns ResolveContext into "resolve context", so a name is searchable by its parts.
func splitCamel(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func firstSentence(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	if i := strings.Index(s, ". "); i > 0 {
		return s[:i+1]
	}
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}

// isNotable keeps an unexported declaration that is worth finding anyway.
func isNotable(name string) bool {
	lower := strings.ToLower(name)
	for _, w := range []string{"refuse", "check", "valid", "parse", "resolve", "build", "run", "cut", "fit"} {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// render writes the map a human reads.
func render(idx *Index) string {
	var b strings.Builder
	b.WriteString("# Code index\n\n")
	b.WriteString("Generated by `make index`. **Do not hand-edit** - add a `// file-kw:` or `// kw:`\n")
	b.WriteString("marker to the source and run it again, or improve the doc comment it derives from.\n\n")
	b.WriteString("Looking for something? `make find W=\"cut window fit\"` searches what the code says it is\n")
	b.WriteString("FOR, not the identifiers a compiler sees.\n\n")

	byDir := map[string][]Entry{}
	var dirs []string
	for _, e := range idx.Entries {
		d := filepath.ToSlash(filepath.Dir(e.Path))
		if _, seen := byDir[d]; !seen {
			dirs = append(dirs, d)
		}
		byDir[d] = append(byDir[d], e)
	}
	sort.Strings(dirs)

	for _, d := range dirs {
		fmt.Fprintf(&b, "## %s\n\n", d)
		if doc := idx.Packages[d]; doc != "" {
			fmt.Fprintf(&b, "> %s\n\n", doc)
		}
		for _, e := range byDir[d] {
			fmt.Fprintf(&b, "### `%s`\n\n", e.Path)
			if e.Summary != "" {
				fmt.Fprintf(&b, "%s\n\n", e.Summary)
			}
			if len(e.Keywords) > 0 {
				fmt.Fprintf(&b, "**kw:** %s\n\n", strings.Join(e.Keywords, " · "))
			}
			for _, s := range e.Symbols {
				line := fmt.Sprintf("- `%s` (%s :%d)", s.Name, s.Kind, s.Line)
				if s.Doc != "" {
					line += " — " + s.Doc
				}
				fmt.Fprintf(&b, "%s\n", line)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// search ranks entries against the words given, so "where is the bit that decides a cut?" returns
// a path instead of a fifty-file grep.
func search(root string, words []string) error {
	if len(words) == 0 {
		return fmt.Errorf("give some words to search for")
	}
	raw, err := os.ReadFile(filepath.Join(root, indexJSON))
	if err != nil {
		return fmt.Errorf("no index; run `make index` first")
	}
	var idx Index
	if err := json.Unmarshal(raw, &idx); err != nil {
		return err
	}
	query := map[string]bool{}
	for _, w := range words {
		query[strings.ToLower(w)] = true
	}

	type hit struct {
		path    string
		score   int
		symbols []string
	}
	var hits []hit
	for _, e := range idx.Entries {
		score := 0
		for _, k := range e.Keywords {
			if query[k] {
				score += 3 // a file's own keywords say what the file is for
			}
		}
		var syms []string
		for _, s := range e.Symbols {
			hitCount := 0
			for _, k := range s.Keywords {
				if query[k] {
					hitCount++
				}
			}
			if hitCount > 0 {
				score += hitCount * 2
				syms = append(syms, fmt.Sprintf("%s (:%d)", s.Name, s.Line))
			}
		}
		if score > 0 {
			hits = append(hits, hit{e.Path, score, syms})
		}
	}
	if len(hits) == 0 {
		fmt.Println("nothing matched; try other words, or add a // file-kw: marker where it should have")
		return nil
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].path < hits[j].path
	})
	if len(hits) > 12 {
		hits = hits[:12]
	}
	for _, h := range hits {
		fmt.Printf("%3d  %s\n", h.score, h.path)
		if len(h.symbols) > 0 {
			limit := h.symbols
			if len(limit) > 5 {
				limit = limit[:5]
			}
			fmt.Printf("     %s\n", strings.Join(limit, ", "))
		}
	}
	return nil
}
