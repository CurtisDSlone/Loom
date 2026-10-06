package recipes

// file-kw: recipe load parse yaml step kind key closed-set limit option input env instruction

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/CurtisDSlone/loom/internal/yamlx"
)

// recipeKeys is the closed set of top-level keys. Any other key is a problem with its line: a
// misspelled key that loaded silently would change what a run does without saying so.
var recipeKeys = []string{"recipe", "summary", "inputs", "model", "options", "env", "limits", "steps"}

var optionKeys = []string{"num_ctx", "temperature", "num_predict", "think"}

var limitKeys = []string{"steps", "tokens", "seconds"}

// LoadRecipe reads one recipe file. It returns the recipe and any problems; a recipe with an
// error is not returned, but its problems are, so one broken file does not hide the others.
func LoadRecipe(root, file, stem, text string) (*Recipe, Problems) {
	var ps Problems
	n, err := yamlx.Parse(text)
	if err != nil {
		ps.Errorf(file, 0, "%v", err)
		return nil, ps
	}
	if n == nil {
		ps.Errorf(file, 0, "the file is empty")
		return nil, ps
	}
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "a recipe is a mapping of keys")
		return nil, ps
	}
	rejectUnknownKeys(n, recipeKeys, file, "", &ps)

	r := &Recipe{File: file, Line: n.Line, Limits: DefaultLimits()}

	name, ok := requiredText(n, "recipe", file, &ps)
	if ok {
		if !IsName(name) {
			ps.Errorf(file, n.KeyLine("recipe"), "recipe name %q is lower-case letters, digits and underscores", name)
		} else if name != stem {
			// The file name is how `loom run <name>` finds it, so the two must agree.
			ps.Errorf(file, n.KeyLine("recipe"), "recipe name %q must match the file name %q", name, stem)
		}
		r.Name = name
	}
	if s, ok := requiredText(n, "summary", file, &ps); ok {
		r.Summary = s
	}
	if v, ok := n.Get("model"); ok {
		if text, ok := scalarText(v, file, "model", &ps); ok {
			r.Model = text
		}
	}
	if v, ok := n.Get("options"); ok {
		r.Options = parseOptions(v, file, "options", &ps)
	}
	if v, ok := n.Get("env"); ok {
		r.Env = parseEnv(v, file, "env", &ps)
	}
	if v, ok := n.Get("limits"); ok {
		r.Limits = parseLimits(v, file, &ps)
	}
	r.Inputs = parseInputs(n, file, &ps)
	r.Steps = parseSteps(n, root, file, &ps)

	// A step id and an input name share the reference namespace, so a collision would make a
	// reference mean two things.
	for _, in := range r.Inputs {
		if idx := r.IndexOf(in.Name); idx >= 0 {
			ps.Errorf(file, in.Line, "input %q has the same name as step %q", in.Name, in.Name)
		}
	}

	if ps.HasError() {
		return nil, ps
	}
	return r, ps
}

func parseInputs(n *yamlx.Node, file string, ps *Problems) []Input {
	v, ok := n.Get("inputs")
	if !ok {
		return nil
	}
	if v.Kind != yamlx.Sequence {
		ps.Errorf(file, v.Line, "inputs: a list of names, or {name: x, default: y}")
		return nil
	}
	var out []Input
	seen := map[string]bool{}
	for _, item := range v.Items {
		in := Input{Line: item.Line}
		switch item.Kind {
		case yamlx.Scalar:
			in.Name = item.Value
		case yamlx.Mapping:
			rejectUnknownKeys(item, []string{"name", "default"}, file, "inputs", ps)
			name, ok := requiredText(item, "name", file, ps)
			if !ok {
				continue
			}
			in.Name = name
			if d, ok := item.Get("default"); ok {
				text, ok := scalarText(d, file, "inputs.default", ps)
				if !ok {
					continue
				}
				in.Default, in.HasDef = text, true
			}
		default:
			ps.Errorf(file, item.Line, "inputs: a name, or {name: x, default: y}")
			continue
		}
		if !IsName(in.Name) {
			ps.Errorf(file, in.Line, "input name %q is lower-case letters, digits and underscores", in.Name)
			continue
		}
		if IsReservedName(in.Name) {
			ps.Errorf(file, in.Line, "input %q is a reserved name; input, run and item start a reference", in.Name)
			continue
		}
		if seen[in.Name] {
			ps.Errorf(file, in.Line, "duplicate input %q", in.Name)
			continue
		}
		seen[in.Name] = true
		out = append(out, in)
	}
	return out
}

func parseSteps(n *yamlx.Node, root, file string, ps *Problems) []Step {
	v, ok := n.Get("steps")
	if !ok {
		ps.Errorf(file, n.Line, "a recipe needs steps")
		return nil
	}
	if v.Kind != yamlx.Sequence || len(v.Items) == 0 {
		ps.Errorf(file, v.Line, "steps: at least one step is required")
		return nil
	}
	var out []Step
	seen := map[string]int{}
	for _, item := range v.Items {
		s := parseStep(item, root, file, ps)
		if s == nil {
			continue
		}
		c := s.Common()
		if first, dup := seen[c.ID]; dup {
			ps.Errorf(file, c.Line, "duplicate step id %q (already used on line %d)", c.ID, first)
			continue
		}
		seen[c.ID] = c.Line
		out = append(out, s)
	}
	return out
}

// commonStepKeys are allowed on every kind; each kind adds its own.
var commonStepKeys = []string{"id", "kind", "goto", "on_fail"}

func parseStep(n *yamlx.Node, root, file string, ps *Problems) Step {
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "a step is a mapping with id and kind")
		return nil
	}
	id, ok := requiredText(n, "id", file, ps)
	if !ok {
		return nil
	}
	if !IsName(id) {
		ps.Errorf(file, n.KeyLine("id"), "step id %q is lower-case letters, digits and underscores", id)
		return nil
	}
	if IsReservedName(id) {
		ps.Errorf(file, n.KeyLine("id"), "step id %q is a reserved name; input, run and item start a reference", id)
		return nil
	}
	kind, ok := requiredText(n, "kind", file, ps)
	if !ok {
		return nil
	}

	common := StepCommon{ID: id, Line: n.Line}
	if v, ok := n.Get("goto"); ok {
		if text, ok := scalarText(v, file, "goto", ps); ok {
			common.Goto = text
		}
	}
	if v, ok := n.Get("on_fail"); ok {
		if text, ok := scalarText(v, file, "on_fail", ps); ok {
			common.OnFail = text
		}
	}
	label := fmt.Sprintf("step %q", id)

	switch kind {
	case "generate":
		return parseGenerate(n, common, root, file, label, ps)
	case "tool":
		return parseTool(n, common, root, file, label, ps)
	case "choose":
		return parseChoose(n, common, root, file, label, ps)
	case "branch":
		return parseBranch(n, common, root, file, label, ps)
	case "recipe":
		return parseRecipeStep(n, common, root, file, label, ps)
	case "foreach":
		return parseForeach(n, common, root, file, label, ps)
	case "exit":
		return parseExit(n, common, root, file, label, ps)
	default:
		ps.Errorf(file, n.KeyLine("kind"), "unknown kind %q. Kinds: %s", kind, strings.Join(StepKinds, ", "))
		return nil
	}
}

func parseGenerate(n *yamlx.Node, c StepCommon, root, file, label string, ps *Problems) Step {
	keys := append(append([]string{}, commonStepKeys...),
		"instruction", "instruction_file", "context", "model", "options", "fills", "extract", "check")
	rejectUnknownKeys(n, keys, file, label, ps)

	s := &GenerateStep{StepCommon: c}
	s.Instruction, s.InstructionFile = parseInstruction(n, file, label, ps)
	s.Context = parseBindingMap(n, "context", root, file, label+" context", true, ps)
	if v, ok := n.Get("model"); ok {
		if text, ok := scalarText(v, file, label+" model", ps); ok {
			s.Model = text
		}
	}
	if v, ok := n.Get("options"); ok {
		s.Options = parseOptions(v, file, label+" options", ps)
	}
	if v, ok := n.Get("fills"); ok {
		if text, ok := scalarText(v, file, label+" fills", ps); ok {
			s.Fills = text
		}
	}
	if v, ok := n.Get("extract"); ok {
		text, ok := scalarText(v, file, label+" extract", ps)
		if ok {
			switch text {
			case "none":
				s.Extract = ExtractNone
			case "code_block":
				s.Extract = ExtractCodeBlock
			default:
				ps.Errorf(file, v.Line, "%s: extract is none or code_block", label)
			}
		}
	}
	if v, ok := n.Get("check"); ok {
		s.Check = parseCheck(v, root, file, label, ps)
	}
	return s
}

func parseCheck(n *yamlx.Node, root, file, label string, ps *Problems) *Check {
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "%s: check is a mapping with a tool", label)
		return nil
	}
	rejectUnknownKeys(n, []string{"tool", "stdin", "args", "repair"}, file, label+" check", ps)
	chk := &Check{Line: n.Line, Repair: Repair{Attempts: 1}}
	tool, ok := requiredText(n, "tool", file, ps)
	if !ok {
		return nil
	}
	chk.Tool = tool
	if v, ok := n.Get("stdin"); ok {
		if b, ok := ParseBinding(v, root, file, label+" check.stdin", false, ps); ok {
			chk.Stdin = &b
		}
	}
	chk.Args = parseBindingMap(n, "args", root, file, label+" check.args", false, ps)

	if v, ok := n.Get("repair"); ok {
		if v.Kind != yamlx.Mapping {
			ps.Errorf(file, v.Line, "%s: repair is a mapping", label)
			return chk
		}
		rejectUnknownKeys(v, []string{"attempts", "instruction", "instruction_file"}, file, label+" repair", ps)
		if a, ok := v.Get("attempts"); ok {
			if num, ok := intInRange(a, 0, MaxRepairAttempts, file, label+" repair.attempts", ps); ok {
				chk.Repair.Attempts = num
			}
		}
		instr, instrFile := parseOptionalInstruction(v, file, label+" repair", ps)
		chk.Repair.Instruction, chk.Repair.InstructionFile = instr, instrFile
	}
	return chk
}

func parseTool(n *yamlx.Node, c StepCommon, root, file, label string, ps *Problems) Step {
	keys := append(append([]string{}, commonStepKeys...), "tool", "args", "stdin", "env")
	rejectUnknownKeys(n, keys, file, label, ps)

	s := &ToolStep{StepCommon: c}
	tool, ok := requiredText(n, "tool", file, ps)
	if !ok {
		return nil
	}
	s.Tool = tool
	s.Args = parseBindingMap(n, "args", root, file, label+" args", false, ps)
	if v, ok := n.Get("stdin"); ok {
		if b, ok := ParseBinding(v, root, file, label+" stdin", false, ps); ok {
			s.Stdin = &b
		}
	}
	if v, ok := n.Get("env"); ok {
		s.Env = parseEnv(v, file, label+" env", ps)
	}
	return s
}

func parseChoose(n *yamlx.Node, c StepCommon, root, file, label string, ps *Problems) Step {
	keys := append(append([]string{}, commonStepKeys...),
		"instruction", "instruction_file", "context", "model", "options", "choices", "default")
	rejectUnknownKeys(n, keys, file, label, ps)

	s := &ChooseStep{StepCommon: c}
	s.Instruction, s.InstructionFile = parseInstruction(n, file, label, ps)
	s.Context = parseBindingMap(n, "context", root, file, label+" context", true, ps)
	if v, ok := n.Get("model"); ok {
		if text, ok := scalarText(v, file, label+" model", ps); ok {
			s.Model = text
		}
	}
	if v, ok := n.Get("options"); ok {
		s.Options = parseOptions(v, file, label+" options", ps)
	}
	// A default is required: when the model call fails there must still be a declared way on.
	def, ok := requiredText(n, "default", file, ps)
	if ok {
		s.Default = def
	}

	v, ok := n.Get("choices")
	if !ok {
		ps.Errorf(file, n.Line, "%s: choices are required", label)
		return s
	}
	if v.Kind != yamlx.Mapping {
		ps.Errorf(file, v.Line, "%s: choices is a mapping of key to {when: ..., goto: ...}", label)
		return s
	}
	for _, p := range v.Pairs {
		ch := Choice{Key: p.Key, Line: p.Line}
		if p.Value.Kind != yamlx.Mapping {
			ps.Errorf(file, p.Line, "%s: choice %q is a mapping with when and goto or recipe", label, p.Key)
			continue
		}
		rejectUnknownKeys(p.Value, []string{"when", "goto", "recipe", "inputs"}, file, label+" choice "+p.Key, ps)
		if w, ok := p.Value.Get("when"); ok {
			if text, ok := scalarText(w, file, label+" choice "+p.Key+".when", ps); ok {
				ch.When = text
			}
		}
		g, hasGoto := p.Value.Get("goto")
		rc, hasRecipe := p.Value.Get("recipe")
		switch {
		case hasGoto && hasRecipe:
			ps.Errorf(file, p.Line, "%s: choice %q takes goto or recipe, not both", label, p.Key)
			continue
		case hasGoto:
			if text, ok := scalarText(g, file, label+" choice "+p.Key+".goto", ps); ok {
				ch.Goto = text
			}
		case hasRecipe:
			if text, ok := scalarText(rc, file, label+" choice "+p.Key+".recipe", ps); ok {
				ch.Recipe = text
			}
			ch.Inputs = parseBindingMap(p.Value, "inputs", root, file, label+" choice "+p.Key+".inputs", false, ps)
		default:
			ps.Errorf(file, p.Line, "%s: choice %q needs a goto or a recipe", label, p.Key)
			continue
		}
		s.Choices = append(s.Choices, ch)
	}
	return s
}

func parseBranch(n *yamlx.Node, c StepCommon, root, file, label string, ps *Problems) Step {
	keys := append(append([]string{}, commonStepKeys...), "value", "cases", "default")
	rejectUnknownKeys(n, keys, file, label, ps)

	s := &BranchStep{StepCommon: c}
	v, ok := n.Get("value")
	if !ok {
		ps.Errorf(file, n.Line, "%s: a branch needs a value", label)
		return s
	}
	if b, ok := ParseBinding(v, root, file, label+" value", false, ps); ok {
		s.Value = b
	}

	cs, ok := n.Get("cases")
	if !ok || cs.Kind != yamlx.Mapping || len(cs.Pairs) == 0 {
		ps.Errorf(file, n.Line, "%s: a branch needs at least one case", label)
		return s
	}
	for _, p := range cs.Pairs {
		t, ok := parseBranchTarget(p.Value, root, file, fmt.Sprintf("%s case %q", label, p.Key), ps)
		if !ok {
			continue
		}
		s.Cases = append(s.Cases, BranchCase{Key: p.Key, Target: t, Line: p.Line})
	}

	d, ok := n.Get("default")
	if !ok {
		ps.Errorf(file, n.Line, "%s: a branch needs a default", label)
		return s
	}
	if t, ok := parseBranchTarget(d, root, file, label+" default", ps); ok {
		s.Default = t
	}
	return s
}

// parseBranchTarget reads a scalar step id, or {goto: ...} / {recipe: ..., inputs: ...}.
func parseBranchTarget(n *yamlx.Node, root, file, label string, ps *Problems) (BranchTarget, bool) {
	switch n.Kind {
	case yamlx.Scalar:
		return BranchTarget{Goto: n.Value, Line: n.Line}, true
	case yamlx.Mapping:
		rejectUnknownKeys(n, []string{"goto", "recipe", "inputs"}, file, label, ps)
		g, hasGoto := n.Get("goto")
		rc, hasRecipe := n.Get("recipe")
		t := BranchTarget{Line: n.Line}
		switch {
		case hasGoto && hasRecipe:
			ps.Errorf(file, n.Line, "%s: takes goto or recipe, not both", label)
			return t, false
		case hasGoto:
			text, ok := scalarText(g, file, label+".goto", ps)
			if !ok {
				return t, false
			}
			t.Goto = text
		case hasRecipe:
			text, ok := scalarText(rc, file, label+".recipe", ps)
			if !ok {
				return t, false
			}
			t.Recipe = text
			t.Inputs = parseBindingMap(n, "inputs", root, file, label+".inputs", false, ps)
		default:
			ps.Errorf(file, n.Line, "%s: needs a goto or a recipe", label)
			return t, false
		}
		return t, true
	default:
		ps.Errorf(file, n.Line, "%s: a step id, or {goto: ...} or {recipe: ...}", label)
		return BranchTarget{}, false
	}
}

func parseRecipeStep(n *yamlx.Node, c StepCommon, root, file, label string, ps *Problems) Step {
	keys := append(append([]string{}, commonStepKeys...), "recipe", "inputs")
	rejectUnknownKeys(n, keys, file, label, ps)

	s := &RecipeStep{StepCommon: c}
	name, ok := requiredText(n, "recipe", file, ps)
	if !ok {
		return nil
	}
	s.Recipe = name
	s.Inputs = parseBindingMap(n, "inputs", root, file, label+" inputs", false, ps)
	return s
}

func parseForeach(n *yamlx.Node, c StepCommon, root, file, label string, ps *Problems) Step {
	keys := append(append([]string{}, commonStepKeys...),
		"items", "recipe", "inputs", "max_items", "on_item_fail")
	rejectUnknownKeys(n, keys, file, label, ps)

	s := &ForeachStep{StepCommon: c, MaxItems: DefaultMaxItems}
	v, ok := n.Get("items")
	if !ok {
		ps.Errorf(file, n.Line, "%s: a foreach needs items", label)
		return s
	}
	if b, ok := ParseBinding(v, root, file, label+" items", false, ps); ok {
		s.Items = b
	}
	name, ok := requiredText(n, "recipe", file, ps)
	if !ok {
		return s
	}
	s.Recipe = name
	s.Inputs = parseBindingMap(n, "inputs", root, file, label+" inputs", false, ps)
	if v, ok := n.Get("max_items"); ok {
		if num, ok := intInRange(v, 1, MaxMaxItems, file, label+" max_items", ps); ok {
			s.MaxItems = num
		}
	}
	if v, ok := n.Get("on_item_fail"); ok {
		text, ok := scalarText(v, file, label+" on_item_fail", ps)
		if ok {
			switch text {
			case "stop":
				s.OnItemFail = ItemFailStop
			case "continue":
				s.OnItemFail = ItemFailContinue
			default:
				ps.Errorf(file, v.Line, "%s: on_item_fail is stop or continue", label)
			}
		}
	}
	return s
}

func parseExit(n *yamlx.Node, c StepCommon, root, file, label string, ps *Problems) Step {
	keys := []string{"id", "kind", "status", "message", "output"}
	rejectUnknownKeys(n, keys, file, label, ps)
	// An exit is where a path stops, so a route out of it would contradict the kind.
	if c.Goto != "" || c.OnFail != "" {
		ps.Errorf(file, c.Line, "%s: an exit has no goto or on_fail", label)
	}

	s := &ExitStep{StepCommon: c}
	if v, ok := n.Get("status"); ok {
		text, ok := scalarText(v, file, label+" status", ps)
		if ok {
			switch text {
			case "success":
				s.Status = ExitSuccess
			case "failure":
				s.Status = ExitFailure
			default:
				ps.Errorf(file, v.Line, "%s: status is success or failure", label)
			}
		}
	}
	if v, ok := n.Get("message"); ok {
		if text, ok := scalarText(v, file, label+" message", ps); ok {
			s.Message = text
		}
	}
	if v, ok := n.Get("output"); ok {
		if b, ok := ParseBinding(v, root, file, label+" output", false, ps); ok {
			s.Output = &b
		}
	}
	return s
}

// parseInstruction reads the required instruction / instruction_file pair: exactly one.
func parseInstruction(n *yamlx.Node, file, label string, ps *Problems) (string, string) {
	instr, instrFile := parseOptionalInstruction(n, file, label, ps)
	if instr == "" && instrFile == "" {
		ps.Errorf(file, n.Line, "%s: needs an instruction or an instruction_file", label)
	}
	return instr, instrFile
}

func parseOptionalInstruction(n *yamlx.Node, file, label string, ps *Problems) (string, string) {
	iv, hasI := n.Get("instruction")
	fv, hasF := n.Get("instruction_file")
	if hasI && hasF {
		ps.Errorf(file, n.Line, "%s: takes instruction or instruction_file, not both", label)
		return "", ""
	}
	if hasI {
		// An instruction is fixed text, written once. Data goes in labeled context blocks, never
		// pasted into the instruction, which keeps prompts comparable across runs.
		if text, ok := scalarText(iv, file, label+" instruction", ps); ok {
			return text, ""
		}
	}
	if hasF {
		if text, ok := scalarText(fv, file, label+" instruction_file", ps); ok {
			return "", text
		}
	}
	return "", ""
}

// parseBindingMap reads an ordered mapping of name to binding.
func parseBindingMap(n *yamlx.Node, key, root, file, label string, allowFit bool, ps *Problems) []NamedBinding {
	v, ok := n.Get(key)
	if !ok {
		return nil
	}
	if v.Kind != yamlx.Mapping {
		ps.Errorf(file, v.Line, "%s: a mapping of name to binding", label)
		return nil
	}
	var out []NamedBinding
	for _, p := range v.Pairs {
		b, ok := ParseBinding(p.Value, root, file, label+"."+p.Key, allowFit, ps)
		if !ok {
			continue
		}
		out = append(out, NamedBinding{Name: p.Key, Binding: b, Line: p.Line})
	}
	return out
}

func parseOptions(n *yamlx.Node, file, label string, ps *Problems) Options {
	var o Options
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "%s: a mapping of settings", label)
		return o
	}
	rejectUnknownKeys(n, optionKeys, file, label, ps)
	if v, ok := n.Get("num_ctx"); ok {
		if num, ok := intInRange(v, 1, 10_000_000, file, label+".num_ctx", ps); ok {
			o.NumCtx = &num
		}
	}
	if v, ok := n.Get("num_predict"); ok {
		if num, ok := intInRange(v, 1, 10_000_000, file, label+".num_predict", ps); ok {
			o.NumPredict = &num
		}
	}
	if v, ok := n.Get("temperature"); ok {
		text, ok := scalarText(v, file, label+".temperature", ps)
		if ok {
			f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
			if err != nil || f < 0 || f > 2 {
				ps.Errorf(file, v.Line, "%s.temperature: %q is not a number between 0 and 2", label, text)
			} else {
				o.Temperature = &f
			}
		}
	}
	if v, ok := n.Get("think"); ok {
		if b, ok := parseBool(v, file, label+".think", ps); ok {
			o.Think = &b
		}
	}
	return o
}

// parseBool accepts exactly "true" or "false". YAML's `yes`/`on` are not booleans here, because a
// scalar is the text the operator wrote.
func parseBool(n *yamlx.Node, file, label string, ps *Problems) (bool, bool) {
	text, ok := scalarText(n, file, label, ps)
	if !ok {
		return false, false
	}
	switch text {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		ps.Errorf(file, n.Line, "%s: %q is not true or false", label, text)
		return false, false
	}
}

func parseLimits(n *yamlx.Node, file string, ps *Problems) Limits {
	l := DefaultLimits()
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "limits: a mapping of steps, tokens, seconds")
		return l
	}
	rejectUnknownKeys(n, limitKeys, file, "limits", ps)
	if v, ok := n.Get("steps"); ok {
		if num, ok := limitValue(v, MaxLimitSteps, file, "limits.steps", ps); ok {
			l.Steps = num
		}
	}
	if v, ok := n.Get("tokens"); ok {
		if num, ok := limitValue(v, MaxLimitTokens, file, "limits.tokens", ps); ok {
			l.Tokens = num
		}
	}
	if v, ok := n.Get("seconds"); ok {
		if num, ok := limitValue(v, MaxLimitSeconds, file, "limits.seconds", ps); ok {
			l.Seconds = num
		}
	}
	return l
}

// limitValue reports over-cap as a problem rather than clamping, so a recipe never quietly runs
// with a smaller budget than it asked for. A cap of 0 means the limit has none.
func limitValue(n *yamlx.Node, cap int, file, label string, ps *Problems) (int, bool) {
	text, ok := scalarText(n, file, label, ps)
	if !ok {
		return 0, false
	}
	num, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		ps.Errorf(file, n.Line, "%s: %q is not a whole number", label, text)
		return 0, false
	}
	if num < 1 {
		ps.Errorf(file, n.Line, "%s: %d is not a positive number", label, num)
		return 0, false
	}
	if cap > 0 && num > cap {
		ps.Errorf(file, n.Line, "%s: %d is over the cap of %d", label, num, cap)
		return 0, false
	}
	return num, true
}

func parseEnv(n *yamlx.Node, file, label string, ps *Problems) []EnvEntry {
	if n.Kind != yamlx.Mapping {
		ps.Errorf(file, n.Line, "%s: a mapping of NAME to value", label)
		return nil
	}
	var out []EnvEntry
	for _, p := range n.Pairs {
		// LOOM_* is the engine's own namespace in a tool's environment; letting a recipe set one
		// would let it lie about the root, the workspace or the run id.
		if strings.HasPrefix(strings.ToUpper(p.Key), "LOOM_") {
			ps.Errorf(file, p.Line, "%s: %q is reserved; LOOM_* names are set by the engine", label, p.Key)
			continue
		}
		text, ok := scalarText(p.Value, file, label+"."+p.Key, ps)
		if !ok {
			continue
		}
		if strings.ContainsAny(text, "\r\n") {
			ps.Errorf(file, p.Line, "%s.%s: an environment value is one line", label, p.Key)
			continue
		}
		out = append(out, EnvEntry{Name: p.Key, Value: text, Line: p.Line})
	}
	return out
}

func rejectUnknownKeys(n *yamlx.Node, known []string, file, label string, ps *Problems) {
	for _, k := range n.Keys() {
		if contains(known, k) {
			continue
		}
		where := "unknown key %q"
		if label != "" {
			where = label + ": unknown key %q"
		}
		msg := fmt.Sprintf(where, k)
		if alt := DidYouMean(k, known); alt != "" {
			msg += fmt.Sprintf("; did you mean %q?", alt)
		}
		ps.Errorf(file, n.KeyLine(k), "%s", msg)
	}
}

func requiredText(n *yamlx.Node, key, file string, ps *Problems) (string, bool) {
	v, ok := n.Get(key)
	if !ok {
		ps.Errorf(file, n.Line, "%s is required", key)
		return "", false
	}
	return scalarText(v, file, key, ps)
}
