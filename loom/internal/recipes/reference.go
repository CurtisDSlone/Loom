package recipes

// file-kw: reference grammar parse input run item step field index reserved name

import (
	"fmt"
	"regexp"
	"strings"
)

// Reference names a value a step can read:
//
//	reference := "input." NAME              a recipe input
//	           | "run." NAME                 a run value: run.workspace, run.id
//	           | "item" ( "." FIELD )*       the current item, inside a foreach step's inputs only
//	           | STEP ( "." FIELD )*         a step's output, or a field of its JSON output
//
//	NAME, STEP := [a-z0-9_]+
//	FIELD      := [a-z0-9_]+ | [0-9]+        a number indexes a JSON array
type Reference struct {
	Root   RefRoot
	Name   string   // the input name, run value name, or step id; empty for Item
	Fields []string // field path after the root
	Text   string   // as written, for messages
}

type RefRoot int

const (
	RefInput RefRoot = iota
	RefRun
	RefItem
	RefStep
)

// Reserved names that can never be a step id or an input name, because they start a reference.
var reservedNames = map[string]bool{"input": true, "run": true, "item": true}

func IsReservedName(s string) bool { return reservedNames[s] }

var nameRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// IsName reports whether s matches NAME/STEP: [a-z0-9_]+.
func IsName(s string) bool { return nameRe.MatchString(s) }

func isField(s string) bool { return nameRe.MatchString(s) }

// ParseReference reads a reference, or says why the text is not one.
func ParseReference(text string) (Reference, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return Reference{}, fmt.Errorf("a reference is required")
	}
	parts := strings.Split(t, ".")
	for _, p := range parts {
		if p == "" {
			return Reference{}, fmt.Errorf("%q is not a reference: an empty part between dots", text)
		}
	}
	head := parts[0]
	rest := parts[1:]

	switch head {
	case "input":
		if len(rest) != 1 || !isField(rest[0]) {
			return Reference{}, fmt.Errorf("%q is not a reference: write input.<name>", text)
		}
		return Reference{Root: RefInput, Name: rest[0], Text: t}, nil
	case "run":
		if len(rest) != 1 || !isField(rest[0]) {
			return Reference{}, fmt.Errorf("%q is not a reference: write run.workspace or run.id", text)
		}
		return Reference{Root: RefRun, Name: rest[0], Text: t}, nil
	case "item":
		for _, f := range rest {
			if !isField(f) {
				return Reference{}, fmt.Errorf("%q is not a reference: %q is not a field name", text, f)
			}
		}
		return Reference{Root: RefItem, Fields: rest, Text: t}, nil
	default:
		if !IsName(head) {
			return Reference{}, fmt.Errorf("%q is not a reference: a step id is lower-case letters, digits and underscores", text)
		}
		for _, f := range rest {
			if !isField(f) {
				return Reference{}, fmt.Errorf("%q is not a reference: %q is not a field name", text, f)
			}
		}
		return Reference{Root: RefStep, Name: head, Fields: rest, Text: t}, nil
	}
}

// RunWorkspace and RunID are the only two run values.
const (
	RunWorkspace = "workspace"
	RunID        = "id"
)

// IsRunValue reports whether name is a run value the engine provides.
func IsRunValue(name string) bool { return name == RunWorkspace || name == RunID }
