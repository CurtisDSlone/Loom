package recipes

// file-kw: binding parse form reference literal file file_at env read find option max_chars fit cut_from

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/CurtisDSlone/loom/internal/pathx"
	"github.com/CurtisDSlone/loom/internal/yamlx"
)

// BindingKind is which of the seven forms a binding is. `find` is the only one that chooses its
// own documents; every other form names what it reads up front.
type BindingKind int

const (
	BindRef    BindingKind = iota // task: input.task      (or {from: input.task})
	BindValue                     // mode: {value: Release}
	BindFile                      // rules: {file: context/csharp5.md}
	BindFileAt                    // notes: {file_at: input.notes}
	BindEnv                       // home: {env: DOTNET_ROOT}
	BindRead                      // docs: {read: context/*.md, k: 3}
	BindFind                      // docs: {find: context, query: input.task}
)

func (k BindingKind) String() string {
	switch k {
	case BindRef:
		return "from"
	case BindValue:
		return "value"
	case BindFile:
		return "file"
	case BindFileAt:
		return "file_at"
	case BindEnv:
		return "env"
	case BindRead:
		return "read"
	case BindFind:
		return "find"
	}
	return "?"
}

// FitPolicy is what happens to a context item when the prompt does not fit the window.
type FitPolicy int

const (
	FitKeep FitPolicy = iota
	FitDrop
	FitSqueeze
	FitCut
	FitSummarize
)

var fitNames = map[string]FitPolicy{
	"keep": FitKeep, "drop": FitDrop, "squeeze": FitSqueeze, "cut": FitCut, "summarize": FitSummarize,
}

func (f FitPolicy) String() string {
	for n, v := range fitNames {
		if v == f {
			return n
		}
	}
	return "keep"
}

// CutFrom is which end of a value is dropped when it is over max_chars.
type CutFrom int

const (
	CutEnd CutFrom = iota // keeps the beginning
	CutStart
	CutMiddle
)

var cutNames = map[string]CutFrom{"end": CutEnd, "start": CutStart, "middle": CutMiddle}

func (c CutFrom) String() string {
	for n, v := range cutNames {
		if v == c {
			return n
		}
	}
	return "end"
}

// Limits on the options every binding form takes.
const (
	DefaultMaxChars = 100_000
	MinMaxChars     = 1
	MaxMaxChars     = 1_000_000
	DefaultReadK    = 5
	DefaultFindK    = 3
	MaxK            = 50
)

// Binding is one resolved-at-run-time value: where it comes from, and what to do when it is too
// big. The Kind decides which of Ref/Text/Path/Patterns/Query is meaningful.
type Binding struct {
	Kind BindingKind
	Line int

	Ref      Reference        // BindRef, BindFileAt (the input naming the path)
	Text     string           // BindValue literal, BindEnv variable name
	Path     pathx.RootedPath // BindFile, BindFind (the directory)
	Patterns []string         // BindRead: paths or globs, in the order written
	Query    *Binding         // BindFind: the query, itself a binding

	MaxChars int
	CutFrom  CutFrom
	Fit      FitPolicy
	K        int
}

// bindingKeys is the closed set of keys a binding mapping may carry.
var bindingKeys = []string{
	"from", "value", "file", "file_at", "env", "read", "find",
	"query", "max_chars", "cut_from", "fit", "k",
}

// sourceKeys are the mutually exclusive ones: a binding must have exactly one.
var sourceKeys = []string{"from", "value", "file", "file_at", "env", "read", "find"}

// ParseBinding reads a binding. A scalar is a reference; a mapping must carry exactly one source
// key. `allowFit` is false everywhere but a step's context, since elsewhere there is no prompt to
// fit and a fit: policy would quietly do nothing.
func ParseBinding(n *yamlx.Node, root, file, label string, allowFit bool, ps *Problems) (Binding, bool) {
	if n == nil {
		ps.Errorf(file, 0, "%s: a binding is required", label)
		return Binding{}, false
	}
	switch n.Kind {
	case yamlx.Scalar:
		ref, err := ParseReference(n.Value)
		if err != nil {
			ps.Errorf(file, n.Line, "%s: %v.\n  To pass the literal text, write: %s: {value: %s}",
				label, err, lastSegment(label), n.Value)
			return Binding{}, false
		}
		return Binding{Kind: BindRef, Line: n.Line, Ref: ref, MaxChars: DefaultMaxChars}, true
	case yamlx.Mapping:
		return parseBindingMapping(n, root, file, label, allowFit, ps)
	default:
		ps.Errorf(file, n.Line, "%s: a binding is a reference or a mapping such as {value: text}", label)
		return Binding{}, false
	}
}

func parseBindingMapping(n *yamlx.Node, root, file, label string, allowFit bool, ps *Problems) (Binding, bool) {
	for _, k := range n.Keys() {
		if !contains(bindingKeys, k) {
			msg := fmt.Sprintf("%s: unknown key %q in a binding", label, k)
			if alt := DidYouMean(k, bindingKeys); alt != "" {
				msg += fmt.Sprintf("; did you mean %q?", alt)
			}
			ps.Errorf(file, n.KeyLine(k), "%s", msg)
			return Binding{}, false
		}
	}

	var found []string
	for _, k := range sourceKeys {
		if _, ok := n.Get(k); ok {
			found = append(found, k)
		}
	}
	if len(found) == 0 {
		ps.Errorf(file, n.Line, "%s: a binding needs one of %s", label, strings.Join(sourceKeys, ", "))
		return Binding{}, false
	}
	if len(found) > 1 {
		ps.Errorf(file, n.Line, "%s: a binding takes one source, but has %s", label, strings.Join(found, " and "))
		return Binding{}, false
	}

	b := Binding{Line: n.Line, MaxChars: DefaultMaxChars}
	key := found[0]
	src, _ := n.Get(key)

	switch key {
	case "from":
		text, ok := scalarText(src, file, label+".from", ps)
		if !ok {
			return Binding{}, false
		}
		ref, err := ParseReference(text)
		if err != nil {
			ps.Errorf(file, src.Line, "%s: %v", label, err)
			return Binding{}, false
		}
		b.Kind, b.Ref = BindRef, ref
	case "value":
		text, ok := scalarText(src, file, label+".value", ps)
		if !ok {
			return Binding{}, false
		}
		b.Kind, b.Text = BindValue, text
	case "env":
		text, ok := scalarText(src, file, label+".env", ps)
		if !ok {
			return Binding{}, false
		}
		if strings.TrimSpace(text) == "" {
			ps.Errorf(file, src.Line, "%s: env needs a variable name", label)
			return Binding{}, false
		}
		b.Kind, b.Text = BindEnv, text
	case "file":
		text, ok := scalarText(src, file, label+".file", ps)
		if !ok {
			return Binding{}, false
		}
		p, err := pathx.Parse(root, text)
		if err != nil {
			ps.Errorf(file, src.Line, "%s: %v", label, err)
			return Binding{}, false
		}
		b.Kind, b.Path = BindFile, p
	case "file_at":
		text, ok := scalarText(src, file, label+".file_at", ps)
		if !ok {
			return Binding{}, false
		}
		ref, err := ParseReference(text)
		if err != nil {
			ps.Errorf(file, src.Line, "%s: %v", label, err)
			return Binding{}, false
		}
		// The security rule: a path may be named by an input, never by anything the model can
		// reach. A step's output, run value or item would let a generated value choose a file.
		if ref.Root != RefInput {
			ps.Errorf(file, src.Line,
				"%s: 'file_at' takes an input, such as file_at: input.notes (got %q, which the model could choose)",
				label, ref.Text)
			return Binding{}, false
		}
		b.Kind, b.Ref = BindFileAt, ref
	case "read":
		pats, ok := patternList(src, file, label+".read", ps)
		if !ok {
			return Binding{}, false
		}
		for _, pat := range pats {
			if _, err := pathx.Parse(root, pat); err != nil {
				ps.Errorf(file, src.Line, "%s: %v", label, err)
				return Binding{}, false
			}
		}
		b.Kind, b.Patterns, b.K = BindRead, pats, DefaultReadK
	case "find":
		text, ok := scalarText(src, file, label+".find", ps)
		if !ok {
			return Binding{}, false
		}
		p, err := pathx.Parse(root, text)
		if err != nil {
			ps.Errorf(file, src.Line, "%s: %v", label, err)
			return Binding{}, false
		}
		b.Kind, b.Path, b.K = BindFind, p, DefaultFindK
	}

	if !parseBindingOptions(n, root, file, label, allowFit, &b, ps) {
		return Binding{}, false
	}
	return b, true
}

func parseBindingOptions(n *yamlx.Node, root, file, label string, allowFit bool, b *Binding, ps *Problems) bool {
	if q, ok := n.Get("query"); ok {
		if b.Kind != BindFind {
			ps.Errorf(file, n.KeyLine("query"), "%s: query belongs to a find binding", label)
			return false
		}
		// A query is text. Letting it be a read or a find would mean a search whose terms are
		// themselves searched for, which no recipe can predict.
		qb, ok := ParseBinding(q, root, file, label+".query", false, ps)
		if !ok {
			return false
		}
		if qb.Kind == BindRead || qb.Kind == BindFind {
			ps.Errorf(file, q.Line, "%s.query: a query is text, not another search", label)
			return false
		}
		b.Query = &qb
	} else if b.Kind == BindFind {
		ps.Errorf(file, n.Line, "%s: a find binding needs a query", label)
		return false
	}

	if v, ok := n.Get("max_chars"); ok {
		num, ok := intInRange(v, MinMaxChars, MaxMaxChars, file, label+".max_chars", ps)
		if !ok {
			return false
		}
		b.MaxChars = num
	}
	if v, ok := n.Get("cut_from"); ok {
		text, ok := scalarText(v, file, label+".cut_from", ps)
		if !ok {
			return false
		}
		c, known := cutNames[text]
		if !known {
			ps.Errorf(file, v.Line, "%s.cut_from: %q is not one of end, start, middle", label, text)
			return false
		}
		b.CutFrom = c
	}
	if v, ok := n.Get("fit"); ok {
		if !allowFit {
			ps.Errorf(file, v.Line, "%s: fit applies to a step's context, where there is a prompt to fit", label)
			return false
		}
		text, ok := scalarText(v, file, label+".fit", ps)
		if !ok {
			return false
		}
		f, known := fitNames[text]
		if !known {
			ps.Errorf(file, v.Line, "%s.fit: %q is not one of keep, drop, squeeze, cut, summarize", label, text)
			return false
		}
		b.Fit = f
	}
	if v, ok := n.Get("k"); ok {
		if b.Kind != BindRead && b.Kind != BindFind {
			ps.Errorf(file, v.Line, "%s: k belongs to a read or find binding", label)
			return false
		}
		num, ok := intInRange(v, 1, MaxK, file, label+".k", ps)
		if !ok {
			return false
		}
		b.K = num
	}
	return true
}

func scalarText(n *yamlx.Node, file, label string, ps *Problems) (string, bool) {
	if n == nil || n.Kind != yamlx.Scalar {
		line := 0
		if n != nil {
			line = n.Line
		}
		ps.Errorf(file, line, "%s: expected plain text", label)
		return "", false
	}
	return n.Value, true
}

// patternList accepts a single path or a list of them, so `read: a.md` and `read: [a.md, b.md]`
// both work.
func patternList(n *yamlx.Node, file, label string, ps *Problems) ([]string, bool) {
	switch n.Kind {
	case yamlx.Scalar:
		if strings.TrimSpace(n.Value) == "" {
			ps.Errorf(file, n.Line, "%s: a path or glob is required", label)
			return nil, false
		}
		return []string{n.Value}, true
	case yamlx.Sequence:
		if len(n.Items) == 0 {
			ps.Errorf(file, n.Line, "%s: at least one path or glob is required", label)
			return nil, false
		}
		out := make([]string, 0, len(n.Items))
		for _, it := range n.Items {
			text, ok := scalarText(it, file, label, ps)
			if !ok {
				return nil, false
			}
			out = append(out, text)
		}
		return out, true
	default:
		ps.Errorf(file, n.Line, "%s: expected a path, a glob, or a list of them", label)
		return nil, false
	}
}

// intInRange converts a declared-numeric field. Out of range is a problem, never a clamp: a
// recipe that asks for something it cannot have should say so rather than quietly do less.
func intInRange(n *yamlx.Node, lo, hi int, file, label string, ps *Problems) (int, bool) {
	text, ok := scalarText(n, file, label, ps)
	if !ok {
		return 0, false
	}
	num, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		ps.Errorf(file, n.Line, "%s: %q is not a whole number", label, text)
		return 0, false
	}
	if num < lo || num > hi {
		ps.Errorf(file, n.Line, "%s: %d is outside %d..%d", label, num, lo, hi)
		return 0, false
	}
	return num, true
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func lastSegment(label string) string {
	if i := strings.LastIndex(label, "."); i >= 0 {
		return label[i+1:]
	}
	return label
}
