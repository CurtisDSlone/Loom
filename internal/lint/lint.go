package lint

// file-kw: lint rule check error warning route reference field tool recipe call file-at-origin cycle

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/tools"
)

// MaxCallDepth bounds a static chain of recipe calls. Deeper than this and no operator can predict
// what a run will do by reading it.
const MaxCallDepth = 4

// InstructionTokenWarn is where an instruction is big enough to be worth mentioning. The estimate
// is 4 characters per token, the same one the budget uses.
const InstructionTokenWarn = 2000

// Input is everything the rules read. They never touch the disk except through Root.
type Input struct {
	Recipes map[string]*recipes.Recipe // by name
	Tools   *tools.Catalog
	Root    string
	Targets []*recipes.Recipe // the recipes to check
}

// Rule is one check. Adding a rule is one type and one line in Default.
type Rule interface {
	ID() string
	Check(in Input) recipes.Problems
}

// Default is every rule, in the order they run.
func Default() []Rule {
	return []Rule{
		routesForward{}, refsResolve{}, fieldsKnown{}, toolsExist{}, toolArgsMatch{},
		literalValuesValid{}, stdinMatches{}, recipesExist{}, callInputsMatch{},
		fileAtOrigin{}, callGraph{},
		refsOnPath{}, unreachable{}, fallsIntoFailure{}, chooseWayOut{}, checkOwnOutput{},
		filesExist{}, instructionSize{}, unusedInputs{},
	}
}

// Run applies every rule and returns the problems sorted by file and line.
func Run(in Input) recipes.Problems {
	var all recipes.Problems
	for _, r := range Default() {
		for _, p := range r.Check(in) {
			p.Rule = r.ID()
			all = append(all, p)
		}
	}
	return all.Sorted()
}

// ReachableFrom returns the start recipe and every recipe it can call, transitively.
func ReachableFrom(all map[string]*recipes.Recipe, start *recipes.Recipe) []*recipes.Recipe {
	seen := map[string]bool{}
	var out []*recipes.Recipe
	var walk func(r *recipes.Recipe)
	walk = func(r *recipes.Recipe) {
		if r == nil || seen[r.Name] {
			return
		}
		seen[r.Name] = true
		out = append(out, r)
		for _, name := range calledRecipes(r) {
			walk(all[name])
		}
	}
	walk(start)
	return out
}

// calledRecipes lists every recipe name a recipe can call.
func calledRecipes(r *recipes.Recipe) []string {
	var out []string
	for _, s := range r.Steps {
		switch st := s.(type) {
		case *recipes.RecipeStep:
			out = append(out, st.Recipe)
		case *recipes.ForeachStep:
			out = append(out, st.Recipe)
		case *recipes.ChooseStep:
			for _, c := range st.Choices {
				if c.Recipe != "" {
					out = append(out, c.Recipe)
				}
			}
		case *recipes.BranchStep:
			for _, c := range st.Cases {
				if c.Target.Recipe != "" {
					out = append(out, c.Target.Recipe)
				}
			}
			if st.Default.Recipe != "" {
				out = append(out, st.Default.Recipe)
			}
		}
	}
	return out
}

// ---- errors ----

type routesForward struct{}

func (routesForward) ID() string { return "routes-forward" }

// Every route must name a step later in the file. This is what makes a run terminate, and what
// lets every other rule assume the graph is acyclic.
func (routesForward) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		index := map[string]int{}
		for i, s := range r.Steps {
			index[s.Common().ID] = i
		}
		check := func(from int, id, target, what string, line int) {
			if target == "" {
				return
			}
			j, ok := index[target]
			if !ok {
				ps.Errorf(r.File, line, "step %q: %s names %q, which is not a step in this recipe", id, what, target)
				return
			}
			if j <= from {
				ps.Errorf(r.File, line, "step %q: %s names %q, which is not later in the file; routes only go forward", id, what, target)
			}
		}
		for i, s := range r.Steps {
			c := s.Common()
			check(i, c.ID, c.Goto, "goto", c.Line)
			check(i, c.ID, c.OnFail, "on_fail", c.Line)
			switch st := s.(type) {
			case *recipes.ChooseStep:
				for _, ch := range st.Choices {
					check(i, c.ID, ch.Goto, fmt.Sprintf("choice %q", ch.Key), ch.Line)
				}
				check(i, c.ID, st.Default, "default", c.Line)
			case *recipes.BranchStep:
				for _, cs := range st.Cases {
					check(i, c.ID, cs.Target.Goto, fmt.Sprintf("case %q", cs.Key), cs.Line)
				}
				check(i, c.ID, st.Default.Goto, "default", st.Default.Line)
			}
		}
	}
	return ps
}

type refsResolve struct{}

func (refsResolve) ID() string { return "refs-resolve" }

// A reference must name a declared input or a step earlier in the file. A step cannot read its own
// output, except in its own check, where it means the attempt being checked.
func (refsResolve) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for i, s := range r.Steps {
			c := s.Common()
			for _, site := range bindingSites(s) {
				ref := site.binding.Ref
				if site.binding.Kind != recipes.BindRef && site.binding.Kind != recipes.BindFileAt {
					checkQuery(r, i, c.ID, site, &ps)
					continue
				}
				checkRef(r, i, c.ID, site, ref, &ps)
			}
		}
	}
	return ps
}

func checkQuery(r *recipes.Recipe, i int, stepID string, site bindingSite, ps *recipes.Problems) {
	if site.binding.Query == nil {
		return
	}
	q := *site.binding.Query
	if q.Kind == recipes.BindRef {
		checkRef(r, i, stepID, bindingSite{label: site.label + ".query", binding: q, line: site.line, inCheck: site.inCheck, inForeach: site.inForeach}, q.Ref, ps)
	}
}

func checkRef(r *recipes.Recipe, i int, stepID string, site bindingSite, ref recipes.Reference, ps *recipes.Problems) {
	switch ref.Root {
	case recipes.RefInput:
		if !r.HasInput(ref.Name) {
			ps.Errorf(r.File, site.line, "%s: no input named %q (inputs: %s)",
				site.label, ref.Name, strings.Join(r.InputNames(), ", "))
		}
	case recipes.RefRun:
		if !recipes.IsRunValue(ref.Name) {
			ps.Errorf(r.File, site.line, "%s: run has workspace and id, not %q", site.label, ref.Name)
		}
	case recipes.RefItem:
		// `item` only means something where a foreach is building a child's inputs.
		if !site.inForeach {
			ps.Errorf(r.File, site.line, "%s: item is only available in a foreach step's inputs", site.label)
		}
	case recipes.RefStep:
		j := r.IndexOf(ref.Name)
		if j < 0 {
			ps.Errorf(r.File, site.line, "%s: no step or input named %q.\n  To pass the literal text, write: %s: {value: %s}",
				site.label, ref.Name, lastSegment(site.label), ref.Text)
			return
		}
		if j == i {
			if !site.inCheck {
				ps.Errorf(r.File, site.line, "%s: a step cannot read its own output", site.label)
			}
			return
		}
		if j > i {
			ps.Errorf(r.File, site.line, "%s: step %q runs later in the file", site.label, ref.Name)
		}
	}
}

type fieldsKnown struct{}

func (fieldsKnown) ID() string { return "fields-known" }

// A field must be one the named step actually produces. A plain generate step and a text tool
// produce no fields at all, so any field on them is a mistake the operator can fix now.
func (fieldsKnown) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for i, s := range r.Steps {
			for _, site := range bindingSites(s) {
				b := site.binding
				if b.Kind != recipes.BindRef || b.Ref.Root != recipes.RefStep || len(b.Ref.Fields) == 0 {
					continue
				}
				j := r.IndexOf(b.Ref.Name)
				if j < 0 || j > i {
					continue // refs-resolve reports it
				}
				fields, known := producedFields(r.Steps[j], in.Tools)
				if !known {
					continue // an output: json tool has fields, but their names are only known at run time
				}
				first := b.Ref.Fields[0]
				if len(fields) == 0 {
					ps.Errorf(r.File, site.line, "%s: step %q produces text, not fields", site.label, b.Ref.Name)
					continue
				}
				if !containsStr(fields, first) && !isIndex(first) {
					ps.Errorf(r.File, site.line, "%s: step %q has no field %q (it has: %s)",
						site.label, b.Ref.Name, first, strings.Join(fields, ", "))
				}
			}
		}
	}
	return ps
}

// producedFields lists the fields a step's output carries. The second result is false when the
// step has fields whose names are not known until it runs.
func producedFields(s recipes.Step, cat *tools.Catalog) ([]string, bool) {
	switch st := s.(type) {
	case *recipes.GenerateStep:
		if st.Fills == "" {
			return nil, true
		}
		if cat == nil {
			return nil, false
		}
		t, ok := cat.Find(st.Fills)
		if !ok {
			return nil, false
		}
		return t.ArgNames(), true
	case *recipes.ChooseStep:
		return []string{"choice", "reason"}, true
	case *recipes.BranchStep:
		return []string{"value", "case"}, true
	case *recipes.ForeachStep:
		return []string{"item", "status", "output", "message"}, true
	case *recipes.ToolStep:
		if cat == nil {
			return nil, false
		}
		t, ok := cat.Find(st.Tool)
		if !ok {
			return nil, false
		}
		if t.Output == tools.OutputJSON {
			return nil, false // checked at run time
		}
		return nil, true
	}
	return nil, true
}

type toolsExist struct{}

func (toolsExist) ID() string { return "tools-exist" }

func (toolsExist) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	if in.Tools == nil {
		return ps
	}
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			c := s.Common()
			named := func(name, what string, line int) {
				if name == "" {
					return
				}
				if _, ok := in.Tools.Find(name); !ok {
					ps.Errorf(r.File, line, "step %q: %s names tool %q, which is not declared (tools: %s)",
						c.ID, what, name, strings.Join(in.Tools.Names(), ", "))
				}
			}
			switch st := s.(type) {
			case *recipes.ToolStep:
				named(st.Tool, "tool", c.Line)
			case *recipes.GenerateStep:
				named(st.Fills, "fills", c.Line)
				if st.Check != nil {
					named(st.Check.Tool, "check.tool", st.Check.Line)
				}
			}
		}
	}
	return ps
}

type toolArgsMatch struct{}

func (toolArgsMatch) ID() string { return "tool-args-match" }

// Every argument a step supplies must be declared, and every required argument without a default
// must be supplied.
func (toolArgsMatch) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	if in.Tools == nil {
		return ps
	}
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			c := s.Common()
			var toolName string
			var args []recipes.NamedBinding
			var line int
			switch st := s.(type) {
			case *recipes.ToolStep:
				toolName, args, line = st.Tool, st.Args, c.Line
			case *recipes.GenerateStep:
				if st.Check == nil {
					continue
				}
				toolName, args, line = st.Check.Tool, st.Check.Args, st.Check.Line
			default:
				continue
			}
			t, ok := in.Tools.Find(toolName)
			if !ok {
				continue
			}
			given := map[string]bool{}
			for _, a := range args {
				given[a.Name] = true
				if _, declared := t.Arg(a.Name); !declared {
					ps.Errorf(r.File, a.Line, "step %q: tool %q has no argument %q (it takes: %s)",
						c.ID, toolName, a.Name, strings.Join(t.ArgNames(), ", "))
				}
			}
			for _, a := range t.Args {
				if a.Required && !a.HasDefault && !given[a.Name] {
					ps.Errorf(r.File, line, "step %q: tool %q needs argument %q", c.ID, toolName, a.Name)
				}
			}
		}
	}
	return ps
}

type literalValuesValid struct{}

func (literalValuesValid) ID() string { return "literal-values-valid" }

// A literal value the operator wrote is checked now, against the same rules the engine will apply
// before the process starts.
func (literalValuesValid) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	if in.Tools == nil {
		return ps
	}
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			c := s.Common()
			var toolName string
			var args []recipes.NamedBinding
			switch st := s.(type) {
			case *recipes.ToolStep:
				toolName, args = st.Tool, st.Args
			case *recipes.GenerateStep:
				if st.Check == nil {
					continue
				}
				toolName, args = st.Check.Tool, st.Check.Args
			default:
				continue
			}
			t, ok := in.Tools.Find(toolName)
			if !ok {
				continue
			}
			for _, nb := range args {
				if nb.Binding.Kind != recipes.BindValue {
					continue
				}
				a, declared := t.Arg(nb.Name)
				if !declared {
					continue
				}
				if !a.Matches(nb.Binding.Text) {
					ps.Errorf(r.File, nb.Line, "step %q: %q is not a valid %s for argument %q%s",
						c.ID, nb.Binding.Text, a.Kind, nb.Name, enumHint(a))
				}
			}
		}
	}
	return ps
}

func enumHint(a tools.Arg) string {
	if len(a.Enum) > 0 {
		return " (one of: " + strings.Join(a.Enum, ", ") + ")"
	}
	if a.PatternText != "" {
		return " (pattern: " + a.PatternText + ")"
	}
	return ""
}

type stdinMatches struct{}

func (stdinMatches) ID() string { return "stdin-matches" }

func (stdinMatches) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	if in.Tools == nil {
		return ps
	}
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			c := s.Common()
			var toolName string
			var has bool
			var line int
			switch st := s.(type) {
			case *recipes.ToolStep:
				toolName, has, line = st.Tool, st.Stdin != nil, c.Line
			case *recipes.GenerateStep:
				if st.Check == nil {
					continue
				}
				toolName, has, line = st.Check.Tool, st.Check.Stdin != nil, st.Check.Line
			default:
				continue
			}
			t, ok := in.Tools.Find(toolName)
			if !ok {
				continue
			}
			if t.Stdin && !has {
				ps.Errorf(r.File, line, "step %q: tool %q reads stdin, but none is given", c.ID, toolName)
			}
			if !t.Stdin && has {
				ps.Errorf(r.File, line, "step %q: tool %q does not read stdin", c.ID, toolName)
			}
		}
	}
	return ps
}

type recipesExist struct{}

func (recipesExist) ID() string { return "recipes-exist" }

func (recipesExist) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			c := s.Common()
			check := func(name string, line int) {
				if name == "" {
					return
				}
				if _, ok := in.Recipes[name]; !ok {
					ps.Errorf(r.File, line, "step %q: no recipe named %q", c.ID, name)
				}
			}
			switch st := s.(type) {
			case *recipes.RecipeStep:
				check(st.Recipe, c.Line)
			case *recipes.ForeachStep:
				check(st.Recipe, c.Line)
			case *recipes.ChooseStep:
				for _, ch := range st.Choices {
					check(ch.Recipe, ch.Line)
				}
			case *recipes.BranchStep:
				for _, cs := range st.Cases {
					check(cs.Target.Recipe, cs.Line)
				}
				check(st.Default.Recipe, st.Default.Line)
			}
		}
	}
	return ps
}

type callInputsMatch struct{}

func (callInputsMatch) ID() string { return "call-inputs-match" }

// A call must fill every required input of the child, and may not name one the child does not
// declare. An input the parent has by the same name passes through.
func (callInputsMatch) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for _, call := range callSites(r) {
			child, ok := in.Recipes[call.recipe]
			if !ok {
				continue
			}
			given := map[string]bool{}
			for _, nb := range call.inputs {
				given[nb.Name] = true
				if !child.HasInput(nb.Name) {
					ps.Errorf(r.File, nb.Line, "step %q: recipe %q has no input %q (it takes: %s)",
						call.stepID, call.recipe, nb.Name, strings.Join(child.InputNames(), ", "))
				}
			}
			for _, ci := range child.Inputs {
				if given[ci.Name] || ci.HasDef {
					continue
				}
				if r.HasInput(ci.Name) {
					continue // passes through by name
				}
				ps.Errorf(r.File, call.line, "step %q: recipe %q needs input %q", call.stepID, call.recipe, ci.Name)
			}
		}
	}
	return ps
}

type fileAtOrigin struct{}

func (fileAtOrigin) ID() string { return "file-at-origin" }

// The call-site half of the file_at rule. A child that reads a file named by one of its inputs
// must never be handed a value the model produced - so every call site is followed up the graph,
// and a pass-through by name carries the same obligation to the caller above.
func (fileAtOrigin) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for _, call := range callSites(r) {
			child, ok := in.Recipes[call.recipe]
			if !ok {
				continue
			}
			pathInputs := fileAtInputs(child, in.Recipes, map[string]bool{})
			if len(pathInputs) == 0 {
				continue
			}
			for _, nb := range call.inputs {
				if !pathInputs[nb.Name] {
					continue
				}
				switch nb.Binding.Kind {
				case recipes.BindValue:
					// A literal the operator wrote is theirs, not the model's.
				case recipes.BindRef:
					if nb.Binding.Ref.Root == recipes.RefInput {
						continue // the obligation moves to this recipe's own caller
					}
					ps.Errorf(r.File, nb.Line,
						"step %q: recipe %q reads a file named by its input %q (file_at), so %q must come from an input or a literal {value: ...}, not %q, which the model could choose",
						call.stepID, call.recipe, nb.Name, nb.Name, nb.Binding.Ref.Text)
				default:
					ps.Errorf(r.File, nb.Line,
						"step %q: recipe %q reads a file named by its input %q (file_at), so %q must come from an input or a literal {value: ...}",
						call.stepID, call.recipe, nb.Name, nb.Name)
				}
			}
		}
	}
	return ps
}

// fileAtInputs returns the inputs of r that end up naming a file, directly or through a call.
func fileAtInputs(r *recipes.Recipe, all map[string]*recipes.Recipe, seen map[string]bool) map[string]bool {
	out := map[string]bool{}
	if r == nil || seen[r.Name] {
		return out
	}
	seen[r.Name] = true
	for _, s := range r.Steps {
		for _, site := range bindingSites(s) {
			if site.binding.Kind == recipes.BindFileAt {
				out[site.binding.Ref.Name] = true
			}
		}
	}
	// An input this recipe passes to a child that uses it as a path is also a path input here.
	for _, call := range callSites(r) {
		child := all[call.recipe]
		if child == nil {
			continue
		}
		childPaths := fileAtInputs(child, all, seen)
		if len(childPaths) == 0 {
			continue
		}
		for _, nb := range call.inputs {
			if childPaths[nb.Name] && nb.Binding.Kind == recipes.BindRef && nb.Binding.Ref.Root == recipes.RefInput {
				out[nb.Binding.Ref.Name] = true
			}
		}
		// A child input filled by pass-through carries the obligation under the same name.
		for name := range childPaths {
			named := false
			for _, nb := range call.inputs {
				if nb.Name == name {
					named = true
					break
				}
			}
			if !named && r.HasInput(name) {
				out[name] = true
			}
		}
	}
	return out
}

type callGraph struct{}

func (callGraph) ID() string { return "call-graph" }

// A recipe that can call itself would be a loop the forward-only routes were meant to rule out,
// and a chain deeper than MaxCallDepth is one no operator can hold in their head.
func (callGraph) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		var walk func(cur *recipes.Recipe, path []string, depth int) bool
		walk = func(cur *recipes.Recipe, path []string, depth int) bool {
			if cur == nil {
				return false
			}
			for _, p := range path {
				if p == cur.Name {
					ps.Errorf(r.File, r.Line, "recipe %q can call itself: %s",
						r.Name, strings.Join(append(path, cur.Name), " -> "))
					return true
				}
			}
			if depth > MaxCallDepth {
				ps.Errorf(r.File, r.Line, "recipe %q calls more than %d deep: %s",
					r.Name, MaxCallDepth, strings.Join(append(path, cur.Name), " -> "))
				return true
			}
			for _, name := range calledRecipes(cur) {
				if walk(in.Recipes[name], append(path, cur.Name), depth+1) {
					return true
				}
			}
			return false
		}
		walk(r, nil, 1)
	}
	return ps
}

// ---- warnings ----

type refsOnPath struct{}

func (refsOnPath) ID() string { return "refs-on-path" }

// A reference to a step that does not dominate this one reads a value that may not exist: a
// warning, because a recipe may know a path is never taken together.
func (refsOnPath) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		g := BuildGraph(r)
		for i, s := range r.Steps {
			c := s.Common()
			for _, site := range bindingSites(s) {
				b := site.binding
				if b.Kind != recipes.BindRef || b.Ref.Root != recipes.RefStep {
					continue
				}
				j := r.IndexOf(b.Ref.Name)
				if j < 0 || j >= i {
					continue
				}
				if !g.Dominates(b.Ref.Name, c.ID) {
					ps.Warnf(r.File, site.line, "%s: step %q does not run on every path to %q",
						site.label, b.Ref.Name, c.ID)
				}
			}
		}
	}
	return ps
}

type unreachable struct{}

func (unreachable) ID() string { return "unreachable" }

func (unreachable) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		g := BuildGraph(r)
		for _, s := range r.Steps {
			c := s.Common()
			if !g.IsReachable(c.ID) {
				ps.Warnf(r.File, c.Line, "step %q: no path reaches it", c.ID)
			}
		}
	}
	return ps
}

type fallsIntoFailure struct{}

func (fallsIntoFailure) ID() string { return "falls-into-failure" }

// Falling off the end of the happy path into a failure exit is almost always a missing goto.
func (fallsIntoFailure) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for i, s := range r.Steps {
			c := s.Common()
			if _, isExit := s.(*recipes.ExitStep); isExit {
				continue
			}
			if c.Goto != "" || i+1 >= len(r.Steps) {
				continue
			}
			next, ok := r.Steps[i+1].(*recipes.ExitStep)
			if ok && next.Status == recipes.ExitFailure {
				ps.Warnf(r.File, c.Line, "step %q: falls through into the failure exit %q; is a goto missing?",
					c.ID, next.ID)
			}
		}
	}
	return ps
}

type chooseWayOut struct{}

func (chooseWayOut) ID() string { return "choose-way-out" }

// A closed list forces a pick even when nothing fits, so a choose wants a way out.
func (chooseWayOut) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			st, ok := s.(*recipes.ChooseStep)
			if !ok {
				continue
			}
			c := st.Common()
			if len(st.Choices) < 2 {
				// One choice is not a choice: this one is an error.
				ps.Errorf(r.File, c.Line, "step %q: a choose needs at least two choices", c.ID)
				continue
			}
			hasFailure := false
			for _, ch := range st.Choices {
				if ch.Goto == "" {
					continue
				}
				if ex, ok := r.Find(ch.Goto); ok {
					if e, isExit := ex.(*recipes.ExitStep); isExit && e.Status == recipes.ExitFailure {
						hasFailure = true
						break
					}
				}
			}
			if !hasFailure {
				ps.Warnf(r.File, c.Line,
					"step %q: no choice leads to a failure exit. A closed list forces a pick even when nothing fits - add a choice such as `none: {when: \"none of these fit\", goto: unclear}`",
					c.ID)
			}
		}
	}
	return ps
}

type checkOwnOutput struct{}

func (checkOwnOutput) ID() string { return "check-own-output" }

// A check that does not read its own step is checking something other than the attempt it is
// about to repair.
func (checkOwnOutput) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			st, ok := s.(*recipes.GenerateStep)
			if !ok || st.Check == nil || st.Check.Stdin == nil {
				continue
			}
			b := *st.Check.Stdin
			if b.Kind == recipes.BindRef && b.Ref.Root == recipes.RefStep && b.Ref.Name == st.ID {
				continue
			}
			ps.Warnf(r.File, st.Check.Line,
				"step %q: check.stdin does not read this step's own output, so the repair would not be about what was checked", st.ID)
		}
	}
	return ps
}

type filesExist struct{}

func (filesExist) ID() string { return "files-exist" }

// A path that matches nothing is an error at run time, so it is worth saying now.
func (filesExist) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	if in.Root == "" {
		return ps
	}
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			if g, ok := s.(*recipes.GenerateStep); ok && g.InstructionFile != "" {
				checkPath(in.Root, r.File, g.Common().Line, "instruction_file", g.InstructionFile, &ps)
			}
			if ch, ok := s.(*recipes.ChooseStep); ok && ch.InstructionFile != "" {
				checkPath(in.Root, r.File, ch.Common().Line, "instruction_file", ch.InstructionFile, &ps)
			}
			for _, site := range bindingSites(s) {
				b := site.binding
				switch b.Kind {
				case recipes.BindFile:
					if _, err := os.Stat(filepath.Join(in.Root, b.Path.Rel)); err != nil {
						ps.Warnf(r.File, site.line, "%s: %s does not exist", site.label, b.Path.Rel)
					}
				case recipes.BindFind:
					st, err := os.Stat(filepath.Join(in.Root, b.Path.Rel))
					if err != nil || !st.IsDir() {
						ps.Warnf(r.File, site.line, "%s: %s is not a directory to search", site.label, b.Path.Rel)
					}
				case recipes.BindRead:
					for _, pat := range b.Patterns {
						matches, _ := filepath.Glob(filepath.Join(in.Root, pat))
						if len(matches) == 0 {
							ps.Warnf(r.File, site.line, "%s: %s matches nothing", site.label, pat)
						}
					}
				}
			}
		}
	}
	return ps
}

func checkPath(root, file string, line int, what, rel string, ps *recipes.Problems) {
	if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
		ps.Warnf(file, line, "%s: %s does not exist", what, rel)
	}
}

type instructionSize struct{}

func (instructionSize) ID() string { return "instruction-size" }

func (instructionSize) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		for _, s := range r.Steps {
			var instr string
			switch st := s.(type) {
			case *recipes.GenerateStep:
				instr = st.Instruction
			case *recipes.ChooseStep:
				instr = st.Instruction
			default:
				continue
			}
			if tokens := len(instr) / 4; tokens > InstructionTokenWarn {
				ps.Warnf(r.File, s.Common().Line,
					"step %q: the instruction is about %d tokens; an instruction is the operator's words, and data belongs in context",
					s.Common().ID, tokens)
			}
		}
	}
	return ps
}

type unusedInputs struct{}

func (unusedInputs) ID() string { return "unused-inputs" }

func (unusedInputs) Check(in Input) recipes.Problems {
	var ps recipes.Problems
	for _, r := range in.Targets {
		used := map[string]bool{}
		for _, s := range r.Steps {
			for _, site := range bindingSites(s) {
				b := site.binding
				if b.Kind == recipes.BindRef || b.Kind == recipes.BindFileAt {
					if b.Ref.Root == recipes.RefInput {
						used[b.Ref.Name] = true
					}
				}
				if b.Query != nil && b.Query.Kind == recipes.BindRef && b.Query.Ref.Root == recipes.RefInput {
					used[b.Query.Ref.Name] = true
				}
			}
		}
		// Passing an input through to a child by name is a use.
		for _, call := range callSites(r) {
			child := in.Recipes[call.recipe]
			if child == nil {
				continue
			}
			named := map[string]bool{}
			for _, nb := range call.inputs {
				named[nb.Name] = true
			}
			for _, ci := range child.Inputs {
				if !named[ci.Name] && r.HasInput(ci.Name) {
					used[ci.Name] = true
				}
			}
		}
		for _, i := range r.Inputs {
			if !used[i.Name] {
				ps.Warnf(r.File, i.Line, "input %q is declared but nothing reads it", i.Name)
			}
		}
	}
	return ps
}

// ---- walking a recipe ----

// bindingSite is one binding with where it was written and what it is for.
type bindingSite struct {
	label     string
	binding   recipes.Binding
	line      int
	inCheck   bool
	inForeach bool
}

// bindingSites lists every binding a step carries, labelled the way an operator wrote it.
func bindingSites(s recipes.Step) []bindingSite {
	c := s.Common()
	var out []bindingSite
	add := func(label string, b recipes.Binding, line int, inCheck, inForeach bool) {
		out = append(out, bindingSite{label: label, binding: b, line: line, inCheck: inCheck, inForeach: inForeach})
		if b.Query != nil {
			out = append(out, bindingSite{label: label + ".query", binding: *b.Query, line: line, inCheck: inCheck, inForeach: inForeach})
		}
	}
	base := fmt.Sprintf("step %q", c.ID)
	switch st := s.(type) {
	case *recipes.GenerateStep:
		for _, nb := range st.Context {
			add(base+" context."+nb.Name, nb.Binding, nb.Line, false, false)
		}
		if st.Check != nil {
			if st.Check.Stdin != nil {
				add(base+" check.stdin", *st.Check.Stdin, st.Check.Line, true, false)
			}
			for _, nb := range st.Check.Args {
				add(base+" check.args."+nb.Name, nb.Binding, nb.Line, true, false)
			}
		}
	case *recipes.ChooseStep:
		for _, nb := range st.Context {
			add(base+" context."+nb.Name, nb.Binding, nb.Line, false, false)
		}
		for _, ch := range st.Choices {
			for _, nb := range ch.Inputs {
				add(fmt.Sprintf("%s choice %q inputs.%s", base, ch.Key, nb.Name), nb.Binding, nb.Line, false, false)
			}
		}
	case *recipes.ToolStep:
		for _, nb := range st.Args {
			add(base+" args."+nb.Name, nb.Binding, nb.Line, false, false)
		}
		if st.Stdin != nil {
			add(base+" stdin", *st.Stdin, c.Line, false, false)
		}
	case *recipes.BranchStep:
		add(base+" value", st.Value, c.Line, false, false)
		for _, cs := range st.Cases {
			for _, nb := range cs.Target.Inputs {
				add(fmt.Sprintf("%s case %q inputs.%s", base, cs.Key, nb.Name), nb.Binding, nb.Line, false, false)
			}
		}
		for _, nb := range st.Default.Inputs {
			add(base+" default inputs."+nb.Name, nb.Binding, nb.Line, false, false)
		}
	case *recipes.RecipeStep:
		for _, nb := range st.Inputs {
			add(base+" inputs."+nb.Name, nb.Binding, nb.Line, false, false)
		}
	case *recipes.ForeachStep:
		add(base+" items", st.Items, c.Line, false, false)
		for _, nb := range st.Inputs {
			add(base+" inputs."+nb.Name, nb.Binding, nb.Line, false, true)
		}
	case *recipes.ExitStep:
		if st.Output != nil {
			add(base+" output", *st.Output, c.Line, false, false)
		}
	}
	return out
}

// callSite is one place a recipe calls another.
type callSite struct {
	stepID string
	recipe string
	inputs []recipes.NamedBinding
	line   int
}

func callSites(r *recipes.Recipe) []callSite {
	var out []callSite
	for _, s := range r.Steps {
		c := s.Common()
		switch st := s.(type) {
		case *recipes.RecipeStep:
			out = append(out, callSite{c.ID, st.Recipe, st.Inputs, c.Line})
		case *recipes.ForeachStep:
			out = append(out, callSite{c.ID, st.Recipe, st.Inputs, c.Line})
		case *recipes.ChooseStep:
			for _, ch := range st.Choices {
				if ch.Recipe != "" {
					out = append(out, callSite{c.ID, ch.Recipe, ch.Inputs, ch.Line})
				}
			}
		case *recipes.BranchStep:
			for _, cs := range st.Cases {
				if cs.Target.Recipe != "" {
					out = append(out, callSite{c.ID, cs.Target.Recipe, cs.Target.Inputs, cs.Line})
				}
			}
			if st.Default.Recipe != "" {
				out = append(out, callSite{c.ID, st.Default.Recipe, st.Default.Inputs, st.Default.Line})
			}
		}
	}
	return out
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func isIndex(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

func lastSegment(label string) string {
	if i := strings.LastIndex(label, "."); i >= 0 {
		return label[i+1:]
	}
	return label
}
