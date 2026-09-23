package cli

// file-kw: trace stats index verb render replay step totals check-rate corpus

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/CurtisDSlone/loom/internal/engine"
	"github.com/CurtisDSlone/loom/internal/recipes"
	"github.com/CurtisDSlone/loom/internal/search"
)

// cmdTrace renders a saved run.
func cmdTrace(e Env, flags flagSet, words []string) int {
	if len(words) == 0 {
		fmt.Fprintln(e.Stderr, "loom: trace needs a file")
		return ExitUsage
	}
	events, err := readTrace(words[0])
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitFailure
	}
	step := flags.Get("step")
	if step != "" {
		return renderStep(e, events, step)
	}
	verbosity := engine.Normal
	if flags.Get("v") == "true" || flags.Get("verbose") == "true" {
		verbosity = engine.Verbose
	}
	sink := &engine.ConsoleSink{W: e.Stdout, Verbosity: verbosity}
	for _, ev := range events {
		sink.Emit(ev)
	}
	return ExitOK
}

// renderStep prints the full prompts and replies of one step, which is what `--step` is for.
func renderStep(e Env, events []engine.Event, step string) int {
	found := false
	for _, ev := range events {
		if !strings.HasSuffix(ev.Scope, "/"+step) && ev.Scope != step {
			continue
		}
		found = true
		switch ev.Name {
		case "step.started":
			fmt.Fprintf(e.Stdout, "=== %s (%s) ===\n", ev.Scope, str(ev.Fields["kind"]))
		case "prompt.assembled":
			fmt.Fprintf(e.Stdout, "\n--- system ---\n%s\n\n--- input ---\n%s\n",
				str(ev.Fields["system"]), str(ev.Fields["input"]))
		case "model.replied":
			fmt.Fprintf(e.Stdout, "\n--- reply (%v tokens) ---\n", ev.Fields["replyTokens"])
		case "check.result":
			fmt.Fprintf(e.Stdout, "\n--- check %s: %v ---\n%s\n",
				str(ev.Fields["tool"]), ev.Fields["passed"], str(ev.Fields["output"]))
		case "context.bound":
			fmt.Fprintf(e.Stdout, "context %s: %v chars, ~%v tokens (%s)\n",
				str(ev.Fields["name"]), ev.Fields["chars"], ev.Fields["tokens"], str(ev.Fields["source"]))
		}
	}
	if !found {
		fmt.Fprintf(e.Stderr, "loom: no step named %q in this trace\n", step)
		return ExitFailure
	}
	return ExitOK
}

func readTrace(path string) ([]engine.Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []engine.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		var ev engine.Event
		if err := json.Unmarshal([]byte(text), &ev); err != nil {
			return nil, fmt.Errorf("%s:%d is not a trace record", path, line)
		}
		out = append(out, ev)
	}
	return out, sc.Err()
}

// stepStats are the totals for one step across runs.
type stepStats struct {
	Scope      string
	Kind       string
	Runs       int
	Failed     int
	ModelCalls int
	PromptIn   int
	MaxIn      int
	ReplyOut   int
	Millis     int64
	Checks     int
	ChecksOK   int
	Repairs    int
}

// cmdStats totals saved runs, which is how an operator sees whether repair helps and where the
// window actually goes.
func cmdStats(e Env, flags flagSet, words []string) int {
	if len(words) == 0 {
		fmt.Fprintln(e.Stderr, "loom: stats needs a trace file, a folder, or a pattern")
		return ExitUsage
	}
	files, missing := expandTraceArgs(words)
	if len(files) == 0 {
		fmt.Fprintln(e.Stderr, "loom: nothing to read")
		return ExitFailure
	}

	steps := map[string]*stepStats{}
	runs, failures := 0, 0
	var totalTokens, promptTokens, replyTokens int
	for _, f := range files {
		events, err := readTrace(f)
		if err != nil {
			fmt.Fprintf(e.Stderr, "loom: skipping %s: %v\n", f, err)
			missing++
			continue
		}
		for _, ev := range events {
			switch ev.Name {
			case "run.started":
				runs++
			case "run.finished":
				if str(ev.Fields["status"]) == "failure" {
					failures++
				}
			case "step.finished":
				s := statsFor(steps, ev.Scope, str(ev.Fields["kind"]))
				s.Runs++
				if str(ev.Fields["result"]) == "failed" {
					s.Failed++
				}
			case "model.replied":
				s := statsFor(steps, ev.Scope, "")
				s.ModelCalls++
				in, out := intOf(ev.Fields["promptTokens"]), intOf(ev.Fields["replyTokens"])
				s.PromptIn += in
				s.ReplyOut += out
				if in > s.MaxIn {
					s.MaxIn = in
				}
				s.Millis += int64(intOf(ev.Fields["ms"]))
				promptTokens += in
				replyTokens += out
				totalTokens += in + out
			case "check.result":
				s := statsFor(steps, ev.Scope, "")
				s.Checks++
				if ev.Fields["passed"] == true {
					s.ChecksOK++
				}
			case "repair.started":
				statsFor(steps, ev.Scope, "").Repairs++
			}
		}
	}

	fmt.Fprintf(e.Stdout, "%d run(s): %d failure(s) · %d model call(s) · %d tokens (%d in, %d out)\n\n",
		runs, failures, callTotal(steps), totalTokens, promptTokens, replyTokens)

	tw := tabwriter.NewWriter(e.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "STEP\tKIND\tRUNS\tFAILED\tCALLS\tAVG IN\tMAX IN\tAVG OUT\tAVG MS")
	names := make([]string, 0, len(steps))
	for k := range steps {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, n := range names {
		s := steps[n]
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%s\t%d\t%s\t%s\n",
			s.Scope, dash(s.Kind), s.Runs, s.Failed, s.ModelCalls,
			avg(s.PromptIn, s.ModelCalls), s.MaxIn, avg(s.ReplyOut, s.ModelCalls),
			avg(int(s.Millis), s.ModelCalls))
	}
	tw.Flush()

	// Check pass rates are the number that says whether repair is worth its tokens.
	var checkLines []string
	for _, n := range names {
		s := steps[n]
		if s.Checks == 0 {
			continue
		}
		checkLines = append(checkLines, fmt.Sprintf("  %s: %d checked, %d passed, %d repair(s)",
			s.Scope, s.Checks, s.ChecksOK, s.Repairs))
	}
	if len(checkLines) > 0 {
		fmt.Fprintln(e.Stdout, "\nchecks")
		for _, l := range checkLines {
			fmt.Fprintln(e.Stdout, l)
		}
	}
	if missing > 0 {
		return ExitFailure
	}
	return ExitOK
}

func callTotal(steps map[string]*stepStats) int {
	n := 0
	for _, s := range steps {
		n += s.ModelCalls
	}
	return n
}

func statsFor(m map[string]*stepStats, scope, kind string) *stepStats {
	s, ok := m[scope]
	if !ok {
		s = &stepStats{Scope: scope}
		m[scope] = s
	}
	if kind != "" {
		s.Kind = kind
	}
	return s
}

func expandTraceArgs(args []string) (files []string, missing int) {
	for _, a := range args {
		st, err := os.Stat(a)
		if err == nil && st.IsDir() {
			matches, _ := filepath.Glob(filepath.Join(a, "*.jsonl"))
			files = append(files, matches...)
			continue
		}
		if err == nil {
			files = append(files, a)
			continue
		}
		// A pattern the shell did not expand.
		matches, _ := filepath.Glob(a)
		if len(matches) == 0 {
			missing++
			continue
		}
		files = append(files, matches...)
	}
	return files, missing
}

func avg(total, n int) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%d", total/n)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func intOf(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	}
	return 0
}

func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// cmdIndex builds the search index for every corpus the recipes search.
func cmdIndex(e Env, flags flagSet, words []string) int {
	l, code := load(e, flags)
	if l == nil {
		return code
	}
	dirs := words
	if len(dirs) == 0 {
		dirs = corporaNamed(l)
		if len(dirs) == 0 {
			fmt.Fprintln(e.Stderr, "loom: no recipe searches a corpus, and no directory was named")
			return ExitFailure
		}
	}
	force := flags.Get("force") == "true"
	failed := false
	for _, dir := range dirs {
		start := time.Now()
		if !force {
			if ix, err := search.LoadIndex(l.root, dir); err == nil && ix != nil && ix.UpToDate(l.root) {
				docs, _ := ix.Stats()
				fmt.Fprintf(e.Stdout, "%s: up to date (%d documents)\n", dir, docs)
				continue
			}
		}
		ix, err := search.Build(l.root, dir)
		if err != nil {
			fmt.Fprintf(e.Stderr, "loom: %s: %v\n", dir, err)
			failed = true
			continue
		}
		if err := ix.Save(l.root); err != nil {
			fmt.Fprintf(e.Stderr, "loom: %s: %v\n", dir, err)
			failed = true
			continue
		}
		docs, terms := ix.Stats()
		fmt.Fprintf(e.Stdout, "%s: %d documents, %d terms in %.1fs\n",
			dir, docs, terms, time.Since(start).Seconds())
	}
	if failed {
		return ExitFailure
	}
	return ExitOK
}

// corporaNamed lists every directory a find binding searches, across the recipes that loaded.
func corporaNamed(l *loaded) []string {
	seen := map[string]bool{}
	var out []string
	for _, name := range l.recipes.Names() {
		for _, dir := range findDirs(l.recipes.ByName[name]) {
			if !seen[dir] {
				seen[dir] = true
				out = append(out, dir)
			}
		}
	}
	sort.Strings(out)
	return out
}

// findDirs lists the corpus directories this recipe's find bindings name.
func findDirs(r *recipes.Recipe) []string {
	var out []string
	for _, s := range r.Steps {
		var ctxItems []recipes.NamedBinding
		switch st := s.(type) {
		case *recipes.GenerateStep:
			ctxItems = st.Context
		case *recipes.ChooseStep:
			ctxItems = st.Context
		default:
			continue
		}
		for _, nb := range ctxItems {
			if nb.Binding.Kind == recipes.BindFind {
				out = append(out, nb.Binding.Path.Rel)
			}
		}
	}
	return out
}
