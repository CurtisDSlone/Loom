package tools

// file-kw: tool model argument kind enum pattern interpreter gnu powershell catalog encoding

import (
	"regexp"
	"strconv"
	"strings"
)

// ArgKind is the type a declared argument takes. It decides the JSON schema the model fills under
// and how the value becomes an argv token.
type ArgKind int

const (
	ArgText ArgKind = iota
	ArgWholeNumber
	ArgTrueFalse
)

func (k ArgKind) String() string {
	switch k {
	case ArgWholeNumber:
		return "integer"
	case ArgTrueFalse:
		return "boolean"
	}
	return "string"
}

// Arg is one declared argument. The model supplies its value; pattern and enum are enforced by
// constrained decoding AND re-checked by the engine before the process starts, whoever supplied it.
type Arg struct {
	Name        string
	Description string // required: this is what the model is told the argument is for
	Kind        ArgKind
	Enum        []string
	Pattern     *regexp.Regexp
	PatternText string
	Required    bool
	Default     string
	HasDefault  bool
	Line        int
}

// Matches reports whether a value satisfies this argument's type, enum and pattern.
//
// Anchoring is JSON Schema's: a pattern is a search unless the author anchored it, and `$` means
// the very end - never before a final newline, which is Go's default and would let a trailing
// "\nrm -rf /" past a pattern that looks anchored.
func (a Arg) Matches(value string) bool {
	switch a.Kind {
	case ArgWholeNumber:
		if _, err := strconv.Atoi(strings.TrimSpace(value)); err != nil {
			return false
		}
	case ArgTrueFalse:
		if value != "true" && value != "false" {
			return false
		}
	}
	if len(a.Enum) > 0 {
		found := false
		for _, e := range a.Enum {
			if e == value {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if a.Pattern != nil && !a.Pattern.MatchString(value) {
		return false
	}
	return true
}

// ArgStyle is how a script's arguments are spelled on the command line.
type ArgStyle int

const (
	StyleGnu        ArgStyle = iota // --name=value; a boolean is --name=true or --name=false
	StylePowerShell                 // -name:value; a boolean is a bare -name when true, nothing when false
)

// Interpreter runs a script of one extension.
type Interpreter struct {
	Ext     string
	Command []string
	Style   ArgStyle
	Line    int
}

// DefaultInterpreters is what a tools.yaml gets without saying so.
//
// python3, not python: `python` is absent on modern distributions rather than being an old version,
// so naming it would fail at run time on a machine that has Python.
//
// No .ps1 default: pwsh is a heavy dependency to bake into every install, and a tools.yaml that
// wants it can declare one line under interpreters:.
func DefaultInterpreters() map[string]Interpreter {
	return map[string]Interpreter{
		".sh": {Ext: ".sh", Command: []string{"bash"}, Style: StyleGnu},
		".py": {Ext: ".py", Command: []string{"python3"}, Style: StyleGnu},
	}
}

// Output is how a tool's stdout is read.
type Output int

const (
	OutputText Output = iota
	OutputJSON
)

// Encoding is how the program writes stdout. A byte-order mark, when present, is stripped before
// the text becomes a step output.
type Encoding int

const (
	EncodingUTF8 Encoding = iota
	EncodingUTF16
)

// Tool is one declared command, checked.
type Tool struct {
	Name        string
	Description string // required: sent to the model by `fills`
	Script      string // exactly one of Script or Command
	Command     []Token
	Args        []Arg
	Stdin       bool
	Output      Output
	Encoding    Encoding
	Timeout     int // seconds
	Line        int
}

// Arg returns the declared argument by name.
func (t *Tool) Arg(name string) (Arg, bool) {
	for _, a := range t.Args {
		if a.Name == name {
			return a, true
		}
	}
	return Arg{}, false
}

// ArgNames returns the declared argument names in the order written.
func (t *Tool) ArgNames() []string {
	out := make([]string, 0, len(t.Args))
	for _, a := range t.Args {
		out = append(out, a.Name)
	}
	return out
}

// Catalog is every tool a recipe may run, plus the file-level settings.
type Catalog struct {
	Tools        []Tool
	EnvAllow     []string
	Interpreters map[string]Interpreter
	Timeout      int // the default per-tool timeout, seconds
}

// Find returns the tool by name.
func (c *Catalog) Find(name string) (*Tool, bool) {
	for i := range c.Tools {
		if c.Tools[i].Name == name {
			return &c.Tools[i], true
		}
	}
	return nil, false
}

// Names returns every declared tool name, in the order written.
func (c *Catalog) Names() []string {
	out := make([]string, 0, len(c.Tools))
	for _, t := range c.Tools {
		out = append(out, t.Name)
	}
	return out
}

const (
	DefaultToolTimeout = 60
	MaxToolTimeout     = 1800 // 30m
)
