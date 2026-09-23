// Package recipes turns operator YAML into checked records. It is the only package that knows
// YAML exists; everything downstream sees plain Go values.
package recipes

// file-kw: problem error warning severity file line message suggestion did-you-mean sort

import (
	"fmt"
	"sort"
	"strings"
)

// Severity separates what stops a run from what is only worth saying.
type Severity int

const (
	Warning Severity = iota
	Error
)

func (s Severity) String() string {
	if s == Error {
		return "error"
	}
	return "warning"
}

// Problem is one thing wrong, with somewhere to look. Loading never panics at the operator: a
// problem carries a file, a line and a message, and one broken recipe does not hide the others.
type Problem struct {
	File     string
	Line     int
	Severity Severity
	Rule     string // a lint rule id, or "" when it came from loading
	Message  string
}

func (p Problem) String() string {
	rule := p.Rule
	if rule != "" {
		rule = " " + rule
	}
	return fmt.Sprintf("%s:%d: %s%s: %s", p.File, p.Line, p.Severity, rule, p.Message)
}

// Problems collects problems from loading and lint.
type Problems []Problem

func (ps *Problems) Add(file string, line int, sev Severity, message string) {
	*ps = append(*ps, Problem{File: file, Line: line, Severity: sev, Message: message})
}

func (ps *Problems) Errorf(file string, line int, format string, a ...any) {
	ps.Add(file, line, Error, fmt.Sprintf(format, a...))
}

func (ps *Problems) Warnf(file string, line int, format string, a ...any) {
	ps.Add(file, line, Warning, fmt.Sprintf(format, a...))
}

// HasError reports whether anything would stop a run.
func (ps Problems) HasError() bool {
	for _, p := range ps {
		if p.Severity == Error {
			return true
		}
	}
	return false
}

func (ps Problems) Counts() (errors, warnings int) {
	for _, p := range ps {
		if p.Severity == Error {
			errors++
		} else {
			warnings++
		}
	}
	return
}

// Sorted returns the problems grouped by file and ordered by line, which is how they are printed.
func (ps Problems) Sorted() Problems {
	out := make(Problems, len(ps))
	copy(out, ps)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out
}

// DidYouMean suggests a known key for an unknown one: first a deliberate confusion list, then the
// closest known key by edit distance, and otherwise nothing. Purely cosmetic - it never changes
// what loads.
func DidYouMean(unknown string, known []string) string {
	if alt, ok := confusions[unknown]; ok {
		for _, k := range known {
			if k == alt {
				return alt
			}
		}
	}
	best, bestD := "", 0
	for _, k := range known {
		d := editDistance(unknown, k)
		// Only near misses are worth suggesting; beyond a third of the word it is a guess.
		if d == 0 || d > 1+len(k)/3 {
			continue
		}
		if best == "" || d < bestD {
			best, bestD = k, d
		}
	}
	return best
}

// Mistakes an operator actually makes, mapped to what they meant.
var confusions = map[string]string{
	"retries":     "repair",
	"prompt":      "instruction",
	"next":        "goto",
	"onfail":      "on_fail",
	"on_failure":  "on_fail",
	"input":       "inputs",
	"step":        "steps",
	"tools":       "tool",
	"recipes":     "recipe",
	"choice":      "choices",
	"case":        "cases",
	"description": "summary",
	"name":        "recipe",
	"args":        "fills",
	"max_char":    "max_chars",
	"maxchars":    "max_chars",
}

func editDistance(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, min(cur[j-1]+1, prev[j-1]+cost))
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
