// Package cli holds loom's verbs.
package cli

// file-kw: cli verb dispatch flag usage exit-code lint recipes tools load root problem print

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/CurtisDSlone/loom/internal/config"
	"github.com/CurtisDSlone/loom/internal/lint"
	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/tools"
)

// Exit codes. 2 means nothing ran: a usage error, or a recipe or tool that would not load.
const (
	ExitOK          = 0
	ExitFailure     = 1
	ExitUsage       = 2
	ExitInterrupted = 130
)

// Env is what the verbs read and write, so they can be driven by a test.
type Env struct {
	Args   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
	Cwd    string
}

// Main runs one verb and returns the exit code.
func Main(e Env) int {
	if len(e.Args) == 0 {
		usage(e.Stderr)
		return ExitUsage
	}
	verb, rest := e.Args[0], e.Args[1:]
	flags, words := splitFlags(rest)

	switch verb {
	case "run":
		return cmdRun(e, flags, words)
	case "trace":
		return cmdTrace(e, flags, words)
	case "stats":
		return cmdStats(e, flags, words)
	case "index":
		return cmdIndex(e, flags, words)
	case "ctx":
		return cmdCtx(e, flags, words)
	case "ask":
		return cmdAsk(e, flags, words)
	case "tool":
		return cmdTool(e, flags, words)
	case "lint":
		return cmdLint(e, flags, words)
	case "recipes":
		return cmdRecipes(e, flags)
	case "tools":
		return cmdTools(e, flags)
	case "help", "--help", "-h":
		usage(e.Stdout)
		return ExitOK
	default:
		fmt.Fprintf(e.Stderr, "loom: unknown verb %q\n\n", verb)
		usage(e.Stderr)
		return ExitUsage
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `loom - a recipe engine for local and hosted models

You write the steps. At each one the model produces a value - text, JSON for a
tool's arguments, or a choice from a list you wrote - and loom decides what
happens with it. The model never runs a tool or picks a path you did not offer.

  loom run <recipe> [words...]   run it; the result on stdout, progress on stderr
      -f <file> | -f -           append a file, or stdin, to the last input
      --in name=value            fill an input by name (repeatable)
      --model <name>  --ctx <n>  override the model or the window
      --ws <path>                the workspace, relative to the root
      --trace <file>             save every event as JSONL
      --quiet | --verbose        less, or every prompt and reply

  loom lint [recipe]             check everything without running anything
  loom recipes                   what is declared
  loom tools                     what is declared
  loom trace <file> [--step id]  replay a saved run
  loom stats <file|dir|glob>...  totals across saved runs
  loom index [dir...] [--force]  build the search index for a corpus

  --root <dir> applies to all of them. The root is --root, else LOOM_ROOT, else
  the nearest directory at or above this one holding recipes/ and tools/tools.yaml.

Models are configured in models.json: a list of profiles, each with a name, a
kind (openai or claude), a model, and an apiKey or apiKeyEnv.
`)
}

// flagSet is the parsed --name value / --name=value pairs. A flag given more than once keeps
// every value, since --in is repeatable.
type flagSet map[string][]string

// Get returns the last value for a flag, which is what a single-valued flag means.
func (f flagSet) Get(name string) string {
	v := f[name]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

// all returns every value given for a flag.
func (f flagSet) all(name string) []string { return f[name] }

// valueFlags take a value. Every other flag is a switch.
//
// This has to be a list rather than "the next word if it does not start with --". A switch that
// eats the following word loses it: a `--config release` silently became the flag's value and
// never reached the tool it was meant for.
// shortFlags are the abbreviations, mapped to the long name they mean.
var shortFlags = map[string]string{
	"-f": "f", "-m": "model", "-v": "verbose", "-q": "quiet",
}

var valueFlags = map[string]bool{
	"root": true, "ws": true, "trace": true, "model": true, "ctx": true, "in": true, "step": true,
	"label": true, "max": true, "f": true,
}

func splitFlags(args []string) (flagSet, []string) {
	flags := flagSet{}
	var words []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		// Short flags are the few an operator types often enough to want one: -f, -m, -v, -q.
		// Everything else is --long, so a bare word starting with a dash stays a word.
		if short, ok := shortFlags[a]; ok {
			a = "--" + short
		}
		if !strings.HasPrefix(a, "--") {
			words = append(words, a)
			continue
		}
		name := strings.TrimPrefix(a, "--")
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			flags[name[:eq]] = append(flags[name[:eq]], name[eq+1:])
			continue
		}
		if valueFlags[name] && i+1 < len(args) {
			flags[name] = append(flags[name], args[i+1])
			i++
			continue
		}
		flags[name] = append(flags[name], "true")
	}
	return flags, words
}

// loaded is everything a verb needs from the root.
type loaded struct {
	root    string
	recipes *recipes.Catalog
	tools   *tools.Catalog
	probs   recipes.Problems
}

func load(e Env, flags flagSet) (*loaded, int) {
	root, err := config.FindRoot(flags.Get("root"), e.Getenv, e.Cwd)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return nil, ExitUsage
	}
	l := &loaded{root: root}

	cat, ps := recipes.LoadCatalog(root)
	l.recipes = cat
	l.probs = append(l.probs, ps...)

	text, err := os.ReadFile(root + "/tools/tools.yaml")
	if err != nil {
		l.probs.Errorf("tools/tools.yaml", 0, "cannot read the file: %v", err)
		return l, ExitOK
	}
	tcat, tps := tools.Load(root, "tools/tools.yaml", string(text))
	l.tools = tcat
	l.probs = append(l.probs, tps...)
	return l, ExitOK
}

func cmdLint(e Env, flags flagSet, words []string) int {
	l, code := load(e, flags)
	if l == nil {
		return code
	}
	all := l.probs

	// Lint only runs over recipes that loaded; a broken one already has its own problems.
	targets := make([]*recipes.Recipe, 0, len(l.recipes.ByName))
	if len(words) > 0 {
		start, ok := l.recipes.Find(words[0])
		if !ok {
			fmt.Fprintf(e.Stderr, "loom: no recipe %q (known: %s)\n", words[0], strings.Join(l.recipes.Names(), ", "))
			return ExitUsage
		}
		targets = lint.ReachableFrom(l.recipes.ByName, start)
	} else {
		for _, n := range l.recipes.Names() {
			targets = append(targets, l.recipes.ByName[n])
		}
	}
	all = append(all, lint.Run(lint.Input{
		Recipes: l.recipes.ByName, Tools: l.tools, Root: l.root, Targets: targets,
	})...)

	printProblems(e.Stderr, all)
	errs, warns := all.Counts()
	if errs == 0 && warns == 0 {
		nt := 0
		if l.tools != nil {
			nt = len(l.tools.Tools)
		}
		fmt.Fprintf(e.Stdout, "%d recipe(s), %d tool(s): no problems\n", len(l.recipes.ByName), nt)
		return ExitOK
	}
	if errs > 0 {
		return ExitUsage
	}
	return ExitOK
}

// printProblems groups by file and prints the rule and message, as the spec's example shows.
func printProblems(w io.Writer, ps recipes.Problems) {
	if len(ps) == 0 {
		return
	}
	sorted := ps.Sorted()
	lastFile := ""
	for _, p := range sorted {
		if p.File != lastFile {
			fmt.Fprintf(w, "%s\n", p.File)
			lastFile = p.File
		}
		rule := p.Rule
		if rule == "" {
			rule = "-"
		}
		lines := strings.Split(p.Message, "\n")
		fmt.Fprintf(w, "%6d  %-7s  %-20s  %s\n", p.Line, p.Severity, rule, lines[0])
		for _, extra := range lines[1:] {
			fmt.Fprintf(w, "%s%s\n", strings.Repeat(" ", 40), strings.TrimSpace(extra))
		}
	}
	errs, warns := ps.Counts()
	fmt.Fprintf(w, "\n%s, %s\n", plural(errs, "error"), plural(warns, "warning"))
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func cmdRecipes(e Env, flags flagSet) int {
	l, code := load(e, flags)
	if l == nil {
		return code
	}
	if l.probs.HasError() {
		printProblems(e.Stderr, l.probs)
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "RECIPE\tINPUTS\tSUMMARY")
	for _, name := range l.recipes.Names() {
		r := l.recipes.ByName[name]
		inputs := strings.Join(r.InputNames(), ", ")
		if inputs == "" {
			inputs = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.Name, inputs, r.Summary)
	}
	tw.Flush()
	return ExitOK
}

func cmdTools(e Env, flags flagSet) int {
	l, code := load(e, flags)
	if l == nil {
		return code
	}
	if l.probs.HasError() {
		printProblems(e.Stderr, l.probs)
	}
	if l.tools == nil {
		return ExitUsage
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TOOL\tARGS\tSTDIN\tOUTPUT\tSUMMARY")
	names := l.tools.Names()
	sort.Strings(names)
	for _, name := range names {
		t, _ := l.tools.Find(name)
		args := describeArgs(t)
		stdin := "no"
		if t.Stdin {
			stdin = "yes"
		}
		out := "text"
		if t.Output == tools.OutputJSON {
			out = "json"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", t.Name, args, stdin, out, firstLine(t.Description))
	}
	tw.Flush()
	return ExitOK
}

func describeArgs(t *tools.Tool) string {
	if len(t.Args) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(t.Args))
	for _, a := range t.Args {
		s := a.Name
		if len(a.Enum) > 0 {
			s += fmt.Sprintf("(%d)", len(a.Enum))
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}
