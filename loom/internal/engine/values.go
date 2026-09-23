// Package engine runs a recipe: context, prompts, tools, steps, routing, budgets and the trace.
package engine

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// StepOutput is what a step produced: text, and for JSON-producing steps a parsed value.
type StepOutput struct {
	Text string
	JSON any
}

// Values is a read-only view of run state, for resolving references.
type Values interface {
	Input(name string) (string, bool)
	// Output returns nil when the step has not run on this path.
	Output(stepID string) *StepOutput
	MostRecentOutput() *StepOutput
	Run(name string) (string, bool)
	// Item is the current foreach item, empty outside one.
	Item() (string, bool)
}

// Field walks a JSON value by field name or array index, as `plan.files.0.path` does.
//
// A missing field is an error rather than empty text: a recipe that names a field it does not get
// is wrong, and quietly substituting nothing would hide it until the output was already used.
func Field(v any, path []string) (any, error) {
	cur := v
	for i, p := range path {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[p]
			if !ok {
				return nil, fmt.Errorf("no field %q in %s", p, describePath(path[:i]))
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(p)
			if err != nil {
				return nil, fmt.Errorf("%s is a list, so %q must be a number", describePath(path[:i]), p)
			}
			if idx < 0 || idx >= len(node) {
				return nil, fmt.Errorf("%s has %d items, so there is no %d", describePath(path[:i]), len(node), idx)
			}
			cur = node[idx]
		default:
			return nil, fmt.Errorf("%s is not something %q can be read from", describePath(path[:i]), p)
		}
	}
	return cur, nil
}

func describePath(path []string) string {
	if len(path) == 0 {
		return "the output"
	}
	out := ""
	for i, p := range path {
		if i > 0 {
			out += "."
		}
		out += p
	}
	return out
}

// TextOf renders a resolved JSON value as the text a prompt or an argument gets.
//
// A JSON null becomes empty text, which is what makes `route.choice` empty after a choose took its
// default. Anything that is not a string becomes its compact JSON, so a list or an object can
// still be passed along whole.
func TextOf(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}
