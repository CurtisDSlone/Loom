package engine

// file-kw: context binding resolve reference file read find env literal cut label document file_at

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/CurtisDSlone/loom/internal/pathx"
	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/search"
)

// Resolved is one binding turned into text, with what it cost.
type Resolved struct {
	Text          string
	Source        string // where it came from, for the trace
	OriginalChars int
	Truncated     bool
	JSON          any

	// SelfCapped marks a value that already applied max_chars itself. `read` and `find` cut whole
	// documents and name what they left out; cutting the joined result again would land mid-document
	// with a marker that says nothing about which documents are missing.
	SelfCapped bool
}

// ResolvedItem is one named context item, with the policy for making it fit.
type ResolvedItem struct {
	Name    string
	Value   Resolved
	Fit     recipes.FitPolicy
	CutFrom recipes.CutFrom
}

// Scope is everything resolving a binding may read. A step reaches nothing else.
type Scope struct {
	Values Values
	Env    func(string) (string, bool)
	Root   string
	Index  *search.Index // nil when no corpus is indexed
	Trace  TraceScope    // where a find reports what it ranked
}

// ContextError is a binding that could not be resolved. The step fails with this message and its
// on_fail route applies.
type ContextError struct{ Message string }

func (e *ContextError) Error() string { return e.Message }

func ctxErr(format string, a ...any) error {
	return &ContextError{Message: fmt.Sprintf(format, a...)}
}

// ResolveValue turns one binding into text.
func ResolveValue(b recipes.Binding, label string, sc Scope) (Resolved, error) {
	var r Resolved
	var err error
	switch b.Kind {
	case recipes.BindRef:
		r, err = resolveRef(b.Ref, label, sc)
	case recipes.BindValue:
		r = Resolved{Text: b.Text, Source: "literal"}
	case recipes.BindEnv:
		v, ok := sc.Env(b.Text)
		if !ok {
			return r, ctxErr("%s: no environment value named %q", label, b.Text)
		}
		r = Resolved{Text: v, Source: "env " + b.Text}
	case recipes.BindFile:
		r, err = readFile(sc.Root, b.Path, label)
	case recipes.BindFileAt:
		r, err = resolveFileAt(b, label, sc)
	case recipes.BindRead:
		r, err = resolveRead(b, label, sc)
	case recipes.BindFind:
		r, err = resolveFind(b, label, sc)
	default:
		return r, ctxErr("%s: unknown binding", label)
	}
	if err != nil {
		return Resolved{}, err
	}
	if r.SelfCapped {
		return r, nil
	}
	return cut(r, b.MaxChars, b.CutFrom), nil
}

// ResolveContext resolves a step's context items in the order the operator wrote them.
func ResolveContext(items []recipes.NamedBinding, sc Scope) ([]ResolvedItem, error) {
	out := make([]ResolvedItem, 0, len(items))
	for _, nb := range items {
		v, err := ResolveValue(nb.Binding, "context."+nb.Name, sc)
		if err != nil {
			return nil, err
		}
		out = append(out, ResolvedItem{
			Name: nb.Name, Value: v, Fit: nb.Binding.Fit, CutFrom: nb.Binding.CutFrom,
		})
	}
	return out, nil
}

func resolveRef(ref recipes.Reference, label string, sc Scope) (Resolved, error) {
	switch ref.Root {
	case recipes.RefInput:
		v, ok := sc.Values.Input(ref.Name)
		if !ok {
			return Resolved{}, ctxErr("%s: no input named %q", label, ref.Name)
		}
		return Resolved{Text: v, Source: "input." + ref.Name}, nil
	case recipes.RefRun:
		v, ok := sc.Values.Run(ref.Name)
		if !ok {
			return Resolved{}, ctxErr("%s: no run value named %q", label, ref.Name)
		}
		return Resolved{Text: v, Source: "run." + ref.Name}, nil
	case recipes.RefItem:
		v, ok := sc.Values.Item()
		if !ok {
			return Resolved{}, ctxErr("%s: there is no item here", label)
		}
		if len(ref.Fields) == 0 {
			return Resolved{Text: v, Source: "item"}, nil
		}
		var parsed any
		if err := json.Unmarshal([]byte(v), &parsed); err != nil {
			return Resolved{}, ctxErr("%s: the item is not JSON, so it has no field %q", label, ref.Fields[0])
		}
		f, err := Field(parsed, ref.Fields)
		if err != nil {
			return Resolved{}, ctxErr("%s: %v", label, err)
		}
		return Resolved{Text: TextOf(f), Source: "item." + strings.Join(ref.Fields, "."), JSON: f}, nil
	default:
		out := sc.Values.Output(ref.Name)
		if out == nil {
			return Resolved{}, ctxErr("%s: step %q has not run on this path", label, ref.Name)
		}
		if len(ref.Fields) == 0 {
			return Resolved{Text: out.Text, Source: ref.Name, JSON: out.JSON}, nil
		}
		if out.JSON == nil {
			return Resolved{}, ctxErr("%s: step %q produced text, not fields", label, ref.Name)
		}
		f, err := Field(out.JSON, ref.Fields)
		if err != nil {
			return Resolved{}, ctxErr("%s: %v", label, err)
		}
		return Resolved{Text: TextOf(f), Source: ref.Text, JSON: f}, nil
	}
}

// resolveFileAt reads a file whose path came from an input. The containment check happens here,
// when the step runs, because the path is not known until then.
func resolveFileAt(b recipes.Binding, label string, sc Scope) (Resolved, error) {
	v, ok := sc.Values.Input(b.Ref.Name)
	if !ok {
		return Resolved{}, ctxErr("%s: no input named %q", label, b.Ref.Name)
	}
	p, err := pathx.Parse(sc.Root, strings.TrimSpace(v))
	if err != nil {
		return Resolved{}, ctxErr("%s: %v", label, err)
	}
	return readFile(sc.Root, p, label)
}

func readFile(root string, p pathx.RootedPath, label string) (Resolved, error) {
	full := filepath.Join(root, p.Rel)
	b, err := os.ReadFile(full)
	if err != nil {
		return Resolved{}, ctxErr("%s: cannot read %s: %v", label, p.Rel, err)
	}
	return Resolved{Text: string(b), Source: p.Rel}, nil
}

// resolveRead returns whole named documents: a path, a glob, or a list of them.
//
// Documents are cut whole. A document that would pass max_chars is left out and named in the
// closing note, rather than being half-included: half a document reads as a whole one to a model,
// and the operator cannot see where it stopped.
func resolveRead(b recipes.Binding, label string, sc Scope) (Resolved, error) {
	var paths []string
	seen := map[string]bool{}
	for _, pat := range b.Patterns {
		matches, err := filepath.Glob(filepath.Join(sc.Root, pat))
		if err != nil {
			return Resolved{}, ctxErr("%s: %v", label, err)
		}
		sort.Strings(matches)
		if len(matches) == 0 {
			return Resolved{}, ctxErr("%s: %s matches nothing", label, pat)
		}
		for _, m := range matches {
			rel, err := filepath.Rel(sc.Root, m)
			if err != nil || seen[rel] {
				continue
			}
			if st, err := os.Stat(m); err != nil || st.IsDir() {
				continue
			}
			seen[rel] = true
			paths = append(paths, rel)
		}
	}
	k := b.K
	if k <= 0 {
		k = recipes.DefaultReadK
	}
	var left []string
	if len(paths) > k {
		left, paths = paths[k:], paths[:k]
	}
	docs := make([]search.Doc, 0, len(paths))
	for _, rel := range paths {
		text, err := os.ReadFile(filepath.Join(sc.Root, rel))
		if err != nil {
			return Resolved{}, ctxErr("%s: cannot read %s: %v", label, rel, err)
		}
		docs = append(docs, search.Doc{ID: rel, Text: string(text)})
	}
	return joinDocs(docs, left, b.MaxChars, "read "+strings.Join(b.Patterns, ", ")), nil
}

// resolveFind ranks every document under a directory against a query and returns the best k.
func resolveFind(b recipes.Binding, label string, sc Scope) (Resolved, error) {
	if b.Query == nil {
		return Resolved{}, ctxErr("%s: a find needs a query", label)
	}
	q, err := ResolveValue(*b.Query, label+".query", sc)
	if err != nil {
		return Resolved{}, err
	}
	k := b.K
	if k <= 0 {
		k = recipes.DefaultFindK
	}
	// An empty query means the recipe decided not to search here - a planning step that leaves a
	// corpus out. Saying so beats ranking every document against nothing.
	if strings.TrimSpace(q.Text) == "" {
		sc.Trace.Emit("find.ranked", map[string]any{
			"dir": b.Path.Rel, "query": "", "hits": 0, "skipped": true,
		})
		return Resolved{
			Text:   fmt.Sprintf("[%s was not searched: the query was empty]", b.Path.Rel),
			Source: "find " + b.Path.Rel,
		}, nil
	}

	hits, err := search.Find(sc.Root, b.Path.Rel, q.Text, k, sc.Index)
	if err != nil {
		return Resolved{}, ctxErr("%s: %v", label, err)
	}

	// What was ranked and what it scored, so `loom stats` can say which documents a corpus
	// actually contributes and an operator can see whether the knowledge base is earning its
	// window.
	ranked := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		ranked = append(ranked, map[string]any{"id": h.Doc.ID, "score": round2(h.Score)})
	}
	sc.Trace.Emit("find.ranked", map[string]any{
		"dir": b.Path.Rel, "query": previewOf(q.Text, 120), "k": k,
		"hits": len(hits), "documents": ranked, "indexed": sc.Index != nil,
	})

	if len(hits) == 0 {
		return Resolved{
			Text:   fmt.Sprintf("[nothing under %s matched: %s]", b.Path.Rel, previewOf(q.Text, 80)),
			Source: "find " + b.Path.Rel,
		}, nil
	}
	docs := make([]search.Doc, 0, len(hits))
	for _, h := range hits {
		docs = append(docs, h.Doc)
	}
	return joinDocs(docs, nil, b.MaxChars, "find "+b.Path.Rel), nil
}

// joinDocs renders whole documents with a header line each, dropping any that would not fit.
func joinDocs(docs []search.Doc, alreadyLeft []string, maxChars int, source string) Resolved {
	var sb strings.Builder
	left := append([]string{}, alreadyLeft...)
	total := 0
	for i, d := range docs {
		block := "--- " + d.ID + " ---\n" + d.Text
		if i > 0 {
			block = "\n\n" + block
		}
		// The first document is cut rather than dropped: returning nothing at all when one
		// document is over the cap would be a silent empty context.
		if maxChars > 0 && total+len(block) > maxChars && i > 0 {
			left = append(left, d.ID)
			continue
		}
		sb.WriteString(block)
		total += len(block)
	}
	out := Resolved{Text: sb.String(), Source: source, OriginalChars: total, SelfCapped: true}
	if len(left) > 0 {
		out.Truncated = true
		out.Text += fmt.Sprintf("\n\n[%d more document(s) not included: %s]", len(left), strings.Join(left, ", "))
	}
	return out
}

// cut trims a value to max_chars from the declared end, leaving a marker that says what was lost.
//
// Two things it will not do. It never splits a UTF-8 rune, because half a character is not text and
// a document in any language but English is full of multi-byte ones. And it prefers a line boundary
// when one is close, because a cut mid-line reads as a typo to a model rather than as an ending.
func cut(r Resolved, maxChars int, from recipes.CutFrom) Resolved {
	if maxChars <= 0 || len(r.Text) <= maxChars {
		if r.OriginalChars == 0 {
			r.OriginalChars = len(r.Text)
		}
		return r
	}
	original := len(r.Text)
	r.OriginalChars = original
	r.Truncated = true

	// The marker names the numbers, so a model reading the context knows it is holding part of a
	// document rather than a short one, and an operator can see how much went.
	marker := func(kept int) string {
		return fmt.Sprintf("\n[... cut: kept %s of %s characters ...]\n", comma(kept), comma(original))
	}
	room := maxChars - len(marker(maxChars))
	if room < 16 {
		// No room for both text and an honest marker: keep what fits, on a rune boundary.
		r.Text = r.Text[:headEnd(r.Text, maxChars)]
		return r
	}

	switch from {
	case recipes.CutStart:
		start := tailStart(r.Text, room)
		kept := original - start
		r.Text = marker(kept) + r.Text[start:]
	case recipes.CutMiddle:
		half := room / 2
		h := headEnd(r.Text, half)
		t := tailStart(r.Text, room-half)
		if t < h {
			t = h
		}
		r.Text = r.Text[:h] + fmt.Sprintf("\n[... cut: kept %s of %s characters, from both ends ...]\n",
			comma(h+(original-t)), comma(original)) + r.Text[t:]
	default:
		end := headEnd(r.Text, room)
		r.Text = r.Text[:end] + marker(end)
	}
	return r
}

// headEnd is where to stop keeping the beginning: at or before limit, never inside a rune, and
// backed up to a line break when one is within a fifth of the budget.
func headEnd(s string, limit int) int {
	if limit >= len(s) {
		return len(s)
	}
	if limit < 0 {
		return 0
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	if nl := strings.LastIndexByte(s[:end], '\n'); nl > 0 && end-nl <= limit/5 {
		return nl
	}
	return end
}

// tailStart is where to start keeping the end, under the same two rules.
func tailStart(s string, limit int) int {
	if limit >= len(s) {
		return 0
	}
	if limit < 0 {
		return len(s)
	}
	start := len(s) - limit
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	if nl := strings.IndexByte(s[start:], '\n'); nl >= 0 && nl <= limit/5 {
		return start + nl + 1
	}
	return start
}

// previewOf shortens text for a trace field, so a long query does not fill the file.
func previewOf(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		return s[:max] + "..."
	}
	return s
}

// round2 keeps a score readable in a trace without pretending to more precision than BM25 has.
func round2(f float64) float64 { return math.Round(f*100) / 100 }

// comma groups a number the way a reader scans one.
func comma(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// readRooted reads a file named relative to the root, checking containment.
func readRooted(root, rel string) ([]byte, error) {
	p, err := pathx.Parse(root, rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(root, p.Rel))
}
