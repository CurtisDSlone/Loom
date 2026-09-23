package tools

// file-kw: tools.yaml load declare tool argument pattern enum interpreter script command timeout encoding refusal

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/CurtisDSlone/loom/internal/pathx"
	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/yamlx"
)

var fileKeys = []string{"timeout", "env_allow", "interpreters", "tools"}

var toolKeys = []string{"name", "description", "script", "command", "args", "stdin", "output", "encoding", "timeout"}

var argKeys = []string{"description", "type", "enum", "pattern", "required", "default"}

// Load reads tools.yaml. Every refusal below stops the file loading: a tool declaration that is
// unsafe must not be available to a recipe at all.
func Load(root, file, text string) (*Catalog, recipes.Problems) {
	var ps recipes.Problems
	n, err := yamlx.Parse(text)
	if err != nil {
		ps.Errorf(file, 0, "%v", err)
		return nil, ps
	}
	cat := &Catalog{Timeout: DefaultToolTimeout, Interpreters: DefaultInterpreters()}
	if n == nil {
		ps.Errorf(file, 0, "the file is empty; it needs a tools: list")
		return nil, ps
	}
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "tools.yaml is a mapping with a tools: list")
		return nil, ps
	}
	rejectUnknown(n, fileKeys, file, "", &ps)

	if v, ok := n.Get("timeout"); ok {
		if secs, ok := duration(v, file, "timeout", &ps); ok {
			cat.Timeout = secs
		}
	}
	if v, ok := n.Get("env_allow"); ok {
		cat.EnvAllow = envAllow(v, file, &ps)
	}
	if v, ok := n.Get("interpreters"); ok {
		loadInterpreters(v, cat, file, &ps)
	}

	tv, ok := n.Get("tools")
	if !ok {
		ps.Errorf(file, n.Line, "tools: a list of tool declarations is required")
		return nil, ps
	}
	if tv.Kind != yamlx.Sequence {
		ps.Errorf(file, tv.Line, "tools: a list of tool declarations")
		return nil, ps
	}
	seen := map[string]int{}
	for _, item := range tv.Items {
		t, ok := loadTool(item, cat, root, file, &ps)
		if !ok {
			continue
		}
		if first, dup := seen[t.Name]; dup {
			ps.Errorf(file, t.Line, "a second tool named %q (already declared on line %d)", t.Name, first)
			continue
		}
		seen[t.Name] = t.Line
		cat.Tools = append(cat.Tools, t)
	}
	if ps.HasError() {
		return nil, ps
	}
	return cat, ps
}

func loadTool(n *yamlx.Node, cat *Catalog, root, file string, ps *recipes.Problems) (Tool, bool) {
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "a tool is a mapping with a name and a script or command")
		return Tool{}, false
	}
	rejectUnknown(n, toolKeys, file, "tool", ps)

	t := Tool{Line: n.Line, Timeout: cat.Timeout}
	name, ok := text(n, "name", file, ps)
	if !ok {
		ps.Errorf(file, n.Line, "a tool needs a name")
		return Tool{}, false
	}
	if !recipes.IsName(name) {
		ps.Errorf(file, n.KeyLine("name"), "tool name %q is lower-case letters, digits and underscores", name)
		return Tool{}, false
	}
	t.Name = name

	// A description is required because it is what the model is told the tool does when a
	// `fills` step builds its arguments.
	desc, ok := text(n, "description", file, ps)
	if !ok {
		ps.Errorf(file, n.Line, "tool %q: a description is required; it is what the model is told the tool does", name)
		return Tool{}, false
	}
	t.Description = strings.TrimSpace(desc)

	if v, ok := n.Get("stdin"); ok {
		if b, ok := boolean(v, file, fmt.Sprintf("tool %q stdin", name), ps); ok {
			t.Stdin = b
		}
	}
	if v, ok := n.Get("output"); ok {
		s, _ := scalar(v, file, "output", ps)
		switch s {
		case "text":
			t.Output = OutputText
		case "json":
			t.Output = OutputJSON
		default:
			ps.Errorf(file, v.Line, "tool %q: output is text or json", name)
		}
	}
	if v, ok := n.Get("encoding"); ok {
		s, _ := scalar(v, file, "encoding", ps)
		switch strings.ToLower(s) {
		case "utf-8", "utf8":
			t.Encoding = EncodingUTF8
		case "utf-16", "utf16":
			t.Encoding = EncodingUTF16
		default:
			ps.Errorf(file, v.Line, "tool %q: encoding is utf-8 or utf-16", name)
		}
	}
	if v, ok := n.Get("timeout"); ok {
		if secs, ok := duration(v, file, fmt.Sprintf("tool %q timeout", name), ps); ok {
			t.Timeout = secs
		}
	}

	t.Args = loadArgs(n, file, name, ps)
	declared := map[string]bool{}
	for _, a := range t.Args {
		declared[a.Name] = true
	}

	sv, hasScript := n.Get("script")
	cv, hasCommand := n.Get("command")
	switch {
	case hasScript && hasCommand:
		ps.Errorf(file, n.Line, "tool %q: takes a script or a command, not both", name)
		return Tool{}, false
	case hasScript:
		if !loadScript(sv, &t, cat, root, file, ps) {
			return Tool{}, false
		}
	case hasCommand:
		if !loadCommand(cv, &t, declared, file, ps) {
			return Tool{}, false
		}
	default:
		ps.Errorf(file, n.Line, "tool %q: needs a script or a command", name)
		return Tool{}, false
	}
	return t, true
}

func loadScript(v *yamlx.Node, t *Tool, cat *Catalog, root, file string, ps *recipes.Problems) bool {
	s, ok := scalar(v, file, "script", ps)
	if !ok {
		return false
	}
	p, err := pathx.Parse(root, s)
	if err != nil {
		ps.Errorf(file, v.Line, "tool %q: %v", t.Name, err)
		return false
	}
	ext := strings.ToLower(filepath.Ext(p.Rel))
	// cmd.exe re-parses its arguments after the engine has built them, so no argument form is safe.
	if ext == ".cmd" || ext == ".bat" {
		ps.Errorf(file, v.Line, "tool %q: cmd.exe re-parses arguments, so no argument form is safe", t.Name)
		return false
	}
	if _, known := cat.Interpreters[ext]; !known {
		ps.Errorf(file, v.Line,
			"tool %q: no interpreter for %q scripts; add one under interpreters: or use command", t.Name, ext)
		return false
	}
	// A script that is not there cannot run, and finding that out at load time beats finding it
	// out in the middle of a run.
	if _, err := os.Stat(p.Full()); err != nil {
		ps.Errorf(file, v.Line, "tool %q: script not found: %s", t.Name, p.Rel)
		return false
	}
	t.Script = p.Rel
	return true
}

func loadCommand(v *yamlx.Node, t *Tool, declared map[string]bool, file string, ps *recipes.Problems) bool {
	if v.Kind != yamlx.Sequence || len(v.Items) == 0 {
		ps.Errorf(file, v.Line, "tool %q: command is a list, the program first", t.Name)
		return false
	}
	var argv []Token
	for _, item := range v.Items {
		s, ok := scalar(item, file, "command", ps)
		if !ok {
			return false
		}
		tok, err := ParseArgvToken(s)
		if err != nil {
			ps.Errorf(file, item.Line, "tool %q: %v", t.Name, err)
			return false
		}
		argv = append(argv, tok)
	}
	if problems := CommandProblems(t.Name, argv, declared); len(problems) > 0 {
		for _, p := range problems {
			ps.Errorf(file, v.Line, "%s", p)
		}
		return false
	}
	for _, w := range OptionWarnings(t, argv) {
		ps.Warnf(file, v.Line, "%s", w)
	}
	t.Command = argv
	return true
}

func loadArgs(n *yamlx.Node, file, toolName string, ps *recipes.Problems) []Arg {
	v, ok := n.Get("args")
	if !ok {
		return nil
	}
	if v.Kind != yamlx.Mapping {
		ps.Errorf(file, v.Line, "tool %q: args is a mapping of name to its declaration", toolName)
		return nil
	}
	var out []Arg
	for _, p := range v.Pairs {
		label := fmt.Sprintf("tool %q arg %q", toolName, p.Key)
		if !recipes.IsName(p.Key) {
			ps.Errorf(file, p.Line, "%s: an argument name is lower-case letters, digits and underscores", label)
			continue
		}
		if p.Value.Kind != yamlx.Mapping {
			ps.Errorf(file, p.Line, "%s: a mapping with a description", label)
			continue
		}
		rejectUnknown(p.Value, argKeys, file, label, ps)
		a := Arg{Name: p.Key, Line: p.Line}

		d, ok := text(p.Value, "description", file, ps)
		if !ok {
			ps.Errorf(file, p.Line, "%s: a description is required; it is what the model is told the argument is for", label)
			continue
		}
		a.Description = strings.TrimSpace(d)

		if tv, ok := p.Value.Get("type"); ok {
			s, _ := scalar(tv, file, label+" type", ps)
			switch s {
			case "string":
				a.Kind = ArgText
			case "integer":
				a.Kind = ArgWholeNumber
			case "boolean":
				a.Kind = ArgTrueFalse
			default:
				ps.Errorf(file, tv.Line, "%s: type is string, integer or boolean", label)
				continue
			}
		}
		if ev, ok := p.Value.Get("enum"); ok {
			if ev.Kind != yamlx.Sequence || len(ev.Items) == 0 {
				ps.Errorf(file, ev.Line, "%s: enum is a non-empty list of values", label)
				continue
			}
			for _, it := range ev.Items {
				s, ok := scalar(it, file, label+" enum", ps)
				if !ok {
					continue
				}
				a.Enum = append(a.Enum, s)
			}
		}
		if pv, ok := p.Value.Get("pattern"); ok {
			s, ok := scalar(pv, file, label+" pattern", ps)
			if !ok {
				continue
			}
			// A pattern on a number or a boolean would be checked against text the engine already
			// constrains, which reads as a second, conflicting rule.
			if a.Kind != ArgText {
				ps.Errorf(file, pv.Line, "%s: a pattern applies to a string argument", label)
				continue
			}
			re, err := compilePattern(s)
			if err != nil {
				ps.Errorf(file, pv.Line, "%s: %v", label, err)
				continue
			}
			a.Pattern, a.PatternText = re, s
		}

		dv, hasDefault := p.Value.Get("default")
		if hasDefault {
			s, ok := scalar(dv, file, label+" default", ps)
			if !ok {
				continue
			}
			// An empty value is never passed, so an empty default could never take effect.
			if s == "" {
				ps.Errorf(file, dv.Line, "%s: an empty default is never passed", label)
				continue
			}
			a.Default, a.HasDefault = s, true
		}
		a.Required = !hasDefault
		if rv, ok := p.Value.Get("required"); ok {
			if b, ok := boolean(rv, file, label+" required", ps); ok {
				a.Required = b
			}
		}
		// A default the argument's own rules reject would be a value the engine refuses to pass.
		if a.HasDefault && !a.Matches(a.Default) {
			ps.Errorf(file, p.Line, "%s: the default %q does not satisfy the argument's own type, enum or pattern", label, a.Default)
			continue
		}
		for _, e := range a.Enum {
			if a.Kind != ArgText {
				if !a.matchesKind(e) {
					ps.Errorf(file, p.Line, "%s: enum value %q is not a %s", label, e, a.Kind)
				}
			}
		}
		out = append(out, a)
	}
	return out
}

func (a Arg) matchesKind(v string) bool {
	switch a.Kind {
	case ArgWholeNumber:
		_, err := strconv.Atoi(strings.TrimSpace(v))
		return err == nil
	case ArgTrueFalse:
		return v == "true" || v == "false"
	}
	return true
}

// compilePattern compiles an authored pattern with JSON Schema's end anchoring: `$` means the very
// end of the value. Go's default lets `$` match before a final newline, which would pass a value
// whose second line is anything at all.
func compilePattern(s string) (*regexp.Regexp, error) {
	if _, err := regexp.Compile(s); err != nil {
		return nil, fmt.Errorf("pattern does not compile: %v", err)
	}
	// (?m) would make `$` match before a newline, so a value whose second line is anything at all
	// would pass a pattern that looks anchored. Refuse it rather than honour a different meaning
	// than the author expects.
	if strings.Contains(s, "(?m)") {
		return nil, fmt.Errorf("pattern uses (?m), which makes $ match before a newline")
	}
	// Anchor whole-value, which is what a tool argument's pattern means.
	return regexp.Compile(`\A(?:` + s + `)\z`)
}

func loadInterpreters(n *yamlx.Node, cat *Catalog, file string, ps *recipes.Problems) {
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "interpreters: a mapping of extension to {command: [...], args: gnu}")
		return
	}
	for _, p := range n.Pairs {
		ext := strings.ToLower(p.Key)
		label := fmt.Sprintf("interpreter %q", p.Key)
		if !strings.HasPrefix(ext, ".") || len(ext) < 2 {
			ps.Errorf(file, p.Line, "%s: an extension looks like .sh", label)
			continue
		}
		if ext == ".cmd" || ext == ".bat" {
			ps.Errorf(file, p.Line, "%s: cmd.exe re-parses its arguments, so no argument form is safe", label)
			continue
		}
		if p.Value.Kind != yamlx.Mapping {
			ps.Errorf(file, p.Line, "%s: a mapping with command and args", label)
			continue
		}
		rejectUnknown(p.Value, []string{"command", "args"}, file, label, ps)

		cv, ok := p.Value.Get("command")
		if !ok || cv.Kind != yamlx.Sequence || len(cv.Items) == 0 {
			ps.Errorf(file, p.Line, "%s: command is a non-empty list", label)
			continue
		}
		var cmd []string
		bad := false
		for _, it := range cv.Items {
			s, ok := scalar(it, file, label, ps)
			if !ok {
				bad = true
				break
			}
			// An interpreter has no arguments of its own: arguments are passed by name, so a
			// placeholder here could only be a way to inject one.
			if strings.ContainsAny(s, "{}") {
				ps.Errorf(file, it.Line, "%s: an interpreter takes no placeholders; arguments are passed by name", label)
				bad = true
				break
			}
			cmd = append(cmd, s)
		}
		if bad {
			continue
		}

		style := StyleGnu
		if av, ok := p.Value.Get("args"); ok {
			s, _ := scalar(av, file, label+" args", ps)
			switch s {
			case "gnu":
				style = StyleGnu
			case "powershell":
				style = StylePowerShell
			default:
				ps.Errorf(file, av.Line, "%s: args is gnu or powershell", label)
				continue
			}
		}
		if !checkInterpreterCommand(cmd, style, label, file, p.Line, ps) {
			continue
		}
		cat.Interpreters[ext] = Interpreter{Ext: ext, Command: cmd, Style: style, Line: p.Line}
	}
}

// checkInterpreterCommand holds the same guarantee as a tool's command: the interpreter runs the
// script, and can never be talked into running a value.
func checkInterpreterCommand(cmd []string, style ArgStyle, label, file string, line int, ps *recipes.Problems) bool {
	prog := ProgramName(cmd[0])
	if prog == "cmd" || IsCmdScript(cmd[0]) {
		ps.Errorf(file, line, "%s: cmd.exe re-parses its arguments", label)
		return false
	}
	if launchers[prog] {
		ps.Errorf(file, line, "%s: %s runs whatever follows it as a program", label, cmd[0])
		return false
	}
	if prog == "powershell" || prog == "pwsh" {
		// -File must be last, so the very next token is the script and nothing can precede it as
		// code.
		if strings.ToLower(cmd[len(cmd)-1]) != "-file" {
			ps.Errorf(file, line, "%s: a PowerShell interpreter must end with -File", label)
			return false
		}
		for _, tokText := range cmd[1 : len(cmd)-1] {
			l := strings.ToLower(tokText)
			if psSafeBeforeFile[l] || psSafeWithValue[l] {
				continue
			}
			// A policy or window-style value follows its switch; allow a bare value that is not a switch.
			if !strings.HasPrefix(l, "-") {
				continue
			}
			ps.Errorf(file, line, "%s: %s is not allowed before -File", label, tokText)
			return false
		}
		return true
	}
	if style == StylePowerShell {
		ps.Errorf(file, line, "%s: args: powershell is for powershell or pwsh", label)
		return false
	}
	// Anything else: would it run code if a script and a value were appended?
	probe := make([]Token, 0, len(cmd)+2)
	for _, c := range cmd {
		probe = append(probe, Token{Text: c})
	}
	probe = append(probe, Token{Text: "script"}, Token{Text: "{value}", Placeholders: []string{"value"}})
	if IsInlineCodeRunner(probe) {
		ps.Errorf(file, line, "%s: the command runs inline code", label)
		return false
	}
	return true
}

// OptionWarnings reports a value that could be read as an option if it began with '-'. It is a
// warning, not a refusal: a `--` before it, or a pattern anchored with ^, settles it.
func OptionWarnings(t *Tool, argv []Token) []string {
	var out []string
	sawDashDash := false
	for i, tk := range argv {
		if i == 0 {
			continue
		}
		if tk.Text == "--" {
			sawDashDash = true
			continue
		}
		if sawDashDash || !tk.HasPlaceholder() {
			continue
		}
		name := tk.Placeholders[0]
		if !strings.HasPrefix(tk.Text, "{"+name+"}") {
			continue // the placeholder is not at the front, so it cannot start with '-'
		}
		a, ok := t.Arg(name)
		if !ok {
			continue
		}
		if len(a.Enum) > 0 {
			continue
		}
		if a.PatternText != "" && strings.HasPrefix(a.PatternText, "^") && !strings.HasPrefix(a.PatternText, "^-") {
			continue
		}
		out = append(out, fmt.Sprintf(
			"tool %q: {%s} could be read as an option if its value starts with '-'; put a literal \"--\" before it, or give the argument a pattern that starts with ^",
			t.Name, name))
	}
	return out
}

func envAllow(n *yamlx.Node, file string, ps *recipes.Problems) []string {
	if n.Kind != yamlx.Sequence {
		ps.Errorf(file, n.Line, "env_allow: a list of variable names")
		return nil
	}
	var out []string
	for _, it := range n.Items {
		s, ok := scalar(it, file, "env_allow", ps)
		if !ok {
			continue
		}
		if strings.HasPrefix(strings.ToUpper(s), "LOOM_") {
			ps.Errorf(file, it.Line, "env_allow: %q is reserved; LOOM_* names are set by the engine", s)
			continue
		}
		out = append(out, s)
	}
	return out
}

// duration reads "60s" or "5m" and returns seconds.
func duration(n *yamlx.Node, file, label string, ps *recipes.Problems) (int, bool) {
	s, ok := scalar(n, file, label, ps)
	if !ok {
		return 0, false
	}
	s = strings.TrimSpace(s)
	mult := 1
	switch {
	case strings.HasSuffix(s, "ms"):
		ps.Errorf(file, n.Line, "%s: %q is too small; use seconds or minutes", label, s)
		return 0, false
	case strings.HasSuffix(s, "s"):
		s = strings.TrimSuffix(s, "s")
	case strings.HasSuffix(s, "m"):
		s, mult = strings.TrimSuffix(s, "m"), 60
	case strings.HasSuffix(s, "h"):
		s, mult = strings.TrimSuffix(s, "h"), 3600
	}
	num, err := strconv.Atoi(s)
	if err != nil {
		ps.Errorf(file, n.Line, "%s: %q is not a duration such as 60s or 5m", label, s)
		return 0, false
	}
	secs := num * mult
	if secs < 1 {
		ps.Errorf(file, n.Line, "%s: a timeout must be positive", label)
		return 0, false
	}
	if secs > MaxToolTimeout {
		ps.Errorf(file, n.Line, "%s: %ds is over the cap of %ds", label, secs, MaxToolTimeout)
		return 0, false
	}
	return secs, true
}

func scalar(n *yamlx.Node, file, label string, ps *recipes.Problems) (string, bool) {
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

func text(n *yamlx.Node, key, file string, ps *recipes.Problems) (string, bool) {
	v, ok := n.Get(key)
	if !ok {
		return "", false
	}
	return scalar(v, file, key, ps)
}

func boolean(n *yamlx.Node, file, label string, ps *recipes.Problems) (bool, bool) {
	s, ok := scalar(n, file, label, ps)
	if !ok {
		return false, false
	}
	switch s {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		ps.Errorf(file, n.Line, "%s: %q is not true or false", label, s)
		return false, false
	}
}

func rejectUnknown(n *yamlx.Node, known []string, file, label string, ps *recipes.Problems) {
	for _, k := range n.Keys() {
		found := false
		for _, v := range known {
			if v == k {
				found = true
				break
			}
		}
		if found {
			continue
		}
		msg := fmt.Sprintf("unknown key %q", k)
		if label != "" {
			msg = label + ": " + msg
		}
		if alt := recipes.DidYouMean(k, known); alt != "" {
			msg += fmt.Sprintf("; did you mean %q?", alt)
		}
		ps.Errorf(file, n.KeyLine(k), "%s", msg)
	}
}
