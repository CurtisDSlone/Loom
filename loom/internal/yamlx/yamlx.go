// Package yamlx reads YAML through the representation model (a node tree), never a reflection
// deserializer.
//
// Two rules the engine depends on, both different from what a struct-tag decoder would do:
//
//   - A scalar is the text the operator wrote. YAML implicit typing never applies, so `yes` stays
//     "yes", `no` stays "no", `1.10` stays "1.10" and `~` stays "~". Conversion happens only where
//     a field is declared numeric, boolean, or an enum. This is what makes `enum: [no, yes]` mean
//     the two strings an operator plainly intended.
//   - Anchors, aliases, tags, duplicate keys and multiple documents are refused. Each is a way for
//     a file to mean something other than it appears to, and an operator reads these files to
//     predict a run.
package yamlx

// file-kw: yaml parse node scalar mapping sequence anchor alias tag duplicate implicit-typing bom refuse

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Node is one node of the document: a scalar, a mapping, or a sequence, with the line it was
// written on.
type Node struct {
	Kind  Kind
	Line  int
	Value string  // Kind == Scalar
	Items []*Node // Kind == Sequence
	Pairs []Pair  // Kind == Mapping, in the order written
}

type Kind int

const (
	Scalar Kind = iota
	Mapping
	Sequence
)

// Pair is one key and its value in a mapping. Key order is kept: recipes and tools declare
// ordered things (context items, arguments, branch cases).
type Pair struct {
	Key   string
	Line  int
	Value *Node
}

// Get returns the value for key, and whether it was present.
func (n *Node) Get(key string) (*Node, bool) {
	if n == nil || n.Kind != Mapping {
		return nil, false
	}
	for _, p := range n.Pairs {
		if p.Key == key {
			return p.Value, true
		}
	}
	return nil, false
}

// Keys returns the mapping's keys in the order written.
func (n *Node) Keys() []string {
	if n == nil || n.Kind != Mapping {
		return nil
	}
	out := make([]string, 0, len(n.Pairs))
	for _, p := range n.Pairs {
		out = append(out, p.Key)
	}
	return out
}

// KeyLine returns the line a key was written on, or the node's own line.
func (n *Node) KeyLine(key string) int {
	if n != nil && n.Kind == Mapping {
		for _, p := range n.Pairs {
			if p.Key == key {
				return p.Line
			}
		}
	}
	if n != nil {
		return n.Line
	}
	return 0
}

// Parse reads one YAML document into a Node tree. An empty document returns (nil, nil): a file
// with nothing in it is not a syntax error, and the caller reports the missing keys.
func Parse(text string) (*Node, error) {
	text = strings.TrimPrefix(text, "\uFEFF") // a BOM is not content

	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	if err := dec.Decode(&doc); err != nil {
		if err.Error() == "EOF" {
			return nil, nil
		}
		return nil, fmt.Errorf("%s", cleanYamlError(err))
	}
	// A second document would mean the file says more than the first document shows.
	var second yaml.Node
	if err := dec.Decode(&second); err == nil {
		return nil, fmt.Errorf("line %d: more than one document in the file; a recipe or tools file is one document", second.Line)
	}

	if doc.Kind == 0 || (doc.Kind == yaml.DocumentNode && len(doc.Content) == 0) {
		return nil, nil
	}
	root := &doc
	if doc.Kind == yaml.DocumentNode {
		root = doc.Content[0]
	}
	return convert(root)
}

func convert(n *yaml.Node) (*Node, error) {
	if n.Anchor != "" {
		return nil, fmt.Errorf("line %d: anchors are not allowed; write the value out", n.Line)
	}
	switch n.Kind {
	case yaml.AliasNode:
		return nil, fmt.Errorf("line %d: aliases are not allowed; write the value out", n.Line)
	case yaml.ScalarNode:
		if isExplicitTag(n.Tag) {
			return nil, fmt.Errorf("line %d: tags are not allowed (found %s)", n.Line, n.Tag)
		}
		return &Node{Kind: Scalar, Line: n.Line, Value: n.Value}, nil
	case yaml.SequenceNode:
		if isExplicitTag(n.Tag) {
			return nil, fmt.Errorf("line %d: tags are not allowed (found %s)", n.Line, n.Tag)
		}
		out := &Node{Kind: Sequence, Line: n.Line}
		for _, c := range n.Content {
			v, err := convert(c)
			if err != nil {
				return nil, err
			}
			out.Items = append(out.Items, v)
		}
		return out, nil
	case yaml.MappingNode:
		if isExplicitTag(n.Tag) {
			return nil, fmt.Errorf("line %d: tags are not allowed (found %s)", n.Line, n.Tag)
		}
		out := &Node{Kind: Mapping, Line: n.Line}
		seen := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("line %d: a key must be plain text", k.Line)
			}
			if first, dup := seen[k.Value]; dup {
				return nil, fmt.Errorf("line %d: duplicate key %q (already given on line %d)", k.Line, k.Value, first)
			}
			seen[k.Value] = k.Line
			val, err := convert(v)
			if err != nil {
				return nil, err
			}
			out.Pairs = append(out.Pairs, Pair{Key: k.Value, Line: k.Line, Value: val})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("line %d: unsupported YAML node", n.Line)
	}
}

// isExplicitTag reports whether a tag was written by the operator. The parser resolves an implicit
// tag for every node (!!str, !!map, ...), and those carry no intent; anything else does.
func isExplicitTag(tag string) bool {
	switch tag {
	case "", "!!str", "!!map", "!!seq", "!!int", "!!float", "!!bool", "!!null", "!!timestamp", "!!merge":
		return false
	default:
		return true
	}
}

func cleanYamlError(err error) string {
	s := err.Error()
	s = strings.TrimPrefix(s, "yaml: ")
	return strings.ReplaceAll(s, "\n", "; ")
}
