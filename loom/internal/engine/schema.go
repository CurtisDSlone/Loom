package engine

// file-kw: schema json constrained decoding fills choose enum strict duplicate-key parse arguments reason

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/CurtisDSlone/loom/internal/model"
	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/tools"
)

// FillsSchema builds the JSON Schema a `fills` step's reply must satisfy: one property per
// declared tool argument, carrying its description, type, enum and pattern.
//
// The schema is how the model is told what the tool takes. The engine re-checks every value
// afterwards anyway, so a model that ignores the schema cannot get a bad value through - but a
// model that follows it usually gets the value right the first time.
func FillsSchema(t *tools.Tool) *model.Schema {
	props := map[string]any{}
	var required []string
	for _, a := range t.Args {
		p := map[string]any{"description": a.Description}
		switch a.Kind {
		case tools.ArgWholeNumber:
			p["type"] = "integer"
		case tools.ArgTrueFalse:
			p["type"] = "boolean"
		default:
			p["type"] = "string"
		}
		if len(a.Enum) > 0 {
			p["enum"] = a.Enum
		}
		if a.PatternText != "" {
			p["pattern"] = a.PatternText
		}
		props[a.Name] = p
		if a.Required && !a.HasDefault {
			required = append(required, a.Name)
		}
	}
	return &model.Schema{
		Name:   "arguments",
		Strict: true,
		Body: map[string]any{
			"type":                 "object",
			"description":          t.Description,
			"properties":           props,
			"required":             required,
			"additionalProperties": false,
		},
	}
}

// ChooseSchema builds the schema for a choose step: one key from the list the recipe wrote, and a
// short reason.
//
// The reason comes first on purpose. A model that writes its reason before its choice has to
// commit to the reasoning that leads there; asked for the choice first, the reason is written to
// justify a decision already made.
func ChooseSchema(choices []recipes.Choice) *model.Schema {
	keys := make([]string, 0, len(choices))
	var lines []string
	for _, c := range choices {
		keys = append(keys, c.Key)
		if c.When != "" {
			lines = append(lines, fmt.Sprintf("%s: %s", c.Key, c.When))
		}
	}
	return &model.Schema{
		Name:   "choice",
		Strict: true,
		Body: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"reason": map[string]any{
					"type":        "string",
					"description": "One sentence: why this option and not the others.",
				},
				"choice": map[string]any{
					"type":        "string",
					"enum":        keys,
					"description": "The option that fits.\n" + strings.Join(lines, "\n"),
				},
			},
			"required":             []string{"reason", "choice"},
			"additionalProperties": false,
		},
	}
}

// ParseStrict reads JSON a model produced, refusing what a lenient parser would quietly accept.
//
// Duplicate keys fail: a reply with two values for one argument has not made a choice, and taking
// the last one silently would run a tool with a value the model did not settle on.
func ParseStrict(text string) (any, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, fmt.Errorf("the reply was empty")
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("the reply is not JSON: %v", err)
	}
	// Anything after the first value means the reply was not one object.
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("the reply carried more than one JSON value")
	}
	if err := noDuplicateKeys(trimmed); err != nil {
		return nil, err
	}
	return v, nil
}

// noDuplicateKeys re-scans the text, since encoding/json keeps only the last of a repeated key.
func noDuplicateKeys(text string) error {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	return scanObject(dec, nil)
}

func scanObject(dec *json.Decoder, path []string) error {
	tok, err := dec.Token()
	if err != nil {
		return nil
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil
			}
			key, _ := kt.(string)
			if seen[key] {
				return fmt.Errorf("the reply gives %q twice", strings.Join(append(path, key), "."))
			}
			seen[key] = true
			if err := scanObject(dec, append(path, key)); err != nil {
				return err
			}
		}
		_, _ = dec.Token() // }
	case '[':
		for dec.More() {
			if err := scanObject(dec, path); err != nil {
				return err
			}
		}
		_, _ = dec.Token() // ]
	}
	return nil
}

// FillValues turns a parsed `fills` reply into the string values a tool takes.
func FillValues(v any) (map[string]string, error) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the reply is not an object of arguments")
	}
	out := map[string]string{}
	for k, raw := range obj {
		switch t := raw.(type) {
		case string:
			out[k] = t
		case bool:
			if t {
				out[k] = "true"
			} else {
				out[k] = "false"
			}
		case nil:
			out[k] = ""
		default:
			out[k] = TextOf(raw)
		}
	}
	return out, nil
}
