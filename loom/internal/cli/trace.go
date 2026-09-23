package cli

// file-kw: trace stats index verb render replay step totals check-rate corpus

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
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

	// Check outcomes in order per run, so "passed on the first try" can be told from "passed
	// after two repairs" - the number that says whether repair earns its tokens.
	attempts  []int
	firstTry  int
	afterFix  int
	neverPass int
	checkRuns int
	pending   int
	pendingOK bool

	// Window pressure, and what the fit stage had to do to get under it.
	PromptCuts   int
	ReplyCuts    int
	NotFit       int
	FitChanges   int
	SummaryCalls int
	FitVerbs     map[string]int
	CutValues    map[string]int
	MaxWindow    int
	WindowUseSum float64
	MaxWindowUse float64
	Measured     int

	Choices map[string]int
	Items   int
	ItemsNG int
}

// toolStats is what one tool cost across the runs read.
type toolStats struct {
	Name     string
	Runs     int
	Failed   int
	TimedOut int
	Millis   int64
}

// corpusStats is what one corpus contributed to one step.
type corpusStats struct {
	Dir       string
	Searches  int
	Empty     int
	Documents map[string]int // document id -> how often it reached the prompt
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
	corpora := map[string]*corpusStats{}
	toolsSeen := map[string]*toolStats{}
	failureMsgs := map[string]int{}
	stepRuns, toolRuns, repairs := 0, 0, 0
	runs, failures, unfinished := 0, 0, 0
	var elapsed int64
	var totalTokens, promptTokens, replyTokens int
	for _, f := range files {
		events, err := readTrace(f)
		if err != nil {
			fmt.Fprintf(e.Stderr, "loom: skipping %s: %v\n", f, err)
			missing++
			continue
		}
		open := false // a run.started with no run.finished yet
		for _, ev := range events {
			switch ev.Name {
			case "run.started":
				// A trace that stops with no run.finished was interrupted or crashed. Counting it
				// as neither success nor failure is what makes the outcome line add up.
				if open {
					unfinished++
				}
				open = true
				runs++
			case "run.finished":
				open = false
				if str(ev.Fields["status"]) == "failure" {
					failures++
					if m := str(ev.Fields["message"]); m != "" {
						failureMsgs[m]++
					}
				}
				elapsed += int64(intOf(ev.Fields["ms"]))
				stepRuns += intOf(ev.Fields["steps"])
				toolRuns += intOf(ev.Fields["toolRuns"])
				repairs += intOf(ev.Fields["repairs"])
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
				if ev.Fields["promptCut"] == true {
					s.PromptCuts++
				}
				if ev.Fields["replyCut"] == true {
					s.ReplyCuts++
				}
				if w := intOf(ev.Fields["window"]); w > 0 {
					if w > s.MaxWindow {
						s.MaxWindow = w
					}
					if in > 0 {
						use := float64(in+out) / float64(w)
						s.WindowUseSum += use
						s.Measured++
						if use > s.MaxWindowUse {
							s.MaxWindowUse = use
						}
					}
				}
			case "check.result":
				s := statsFor(steps, ev.Scope, "")
				s.Checks++
				ok := ev.Fields["passed"] == true
				if ok {
					s.ChecksOK++
				}
				// Attempt 1 starting a new group means the previous group is finished.
				if intOf(ev.Fields["attempt"]) <= 1 {
					s.closeCheck()
				}
				s.pending++
				s.pendingOK = ok
			case "repair.started":
				statsFor(steps, ev.Scope, "").Repairs++
			case "fit.planned":
				s := statsFor(steps, ev.Scope, "")
				if ev.Fields["fits"] == false {
					s.NotFit++
				}
				if changes, ok := ev.Fields["changes"].([]any); ok && len(changes) > 0 {
					s.FitChanges++
					for _, c := range changes {
						if m, ok := c.(map[string]any); ok {
							if s.FitVerbs == nil {
								s.FitVerbs = map[string]int{}
							}
							s.FitVerbs[str(m["verb"])]++
						}
					}
				}
			case "fit.summarized":
				statsFor(steps, ev.Scope, "").SummaryCalls++
			case "context.bound":
				if ev.Fields["truncated"] == true {
					s := statsFor(steps, ev.Scope, "")
					if s.CutValues == nil {
						s.CutValues = map[string]int{}
					}
					s.CutValues[str(ev.Fields["name"])]++
				}
			case "choice.made", "branch.taken":
				s := statsFor(steps, ev.Scope, "")
				if s.Choices == nil {
					s.Choices = map[string]int{}
				}
				key := str(ev.Fields["choice"])
				if key == "" {
					key = str(ev.Fields["case"])
				}
				if key == "" {
					key = "(default)"
				}
				s.Choices[key]++
			case "foreach.item":
				s := statsFor(steps, ev.Scope, "")
				if str(ev.Fields["status"]) == "failure" {
					s.ItemsNG++
				} else if _, repeat := ev.Fields["status"]; !repeat {
					s.Items++
				}
			case "tool.ran":
				name := str(ev.Fields["tool"])
				t, ok := toolsSeen[name]
				if !ok {
					t = &toolStats{Name: name}
					toolsSeen[name] = t
				}
				t.Runs++
				if intOf(ev.Fields["exit"]) != 0 {
					t.Failed++
				}
				if ev.Fields["timedOut"] == true {
					t.TimedOut++
				}
				t.Millis += int64(intOf(ev.Fields["ms"]))
			case "find.ranked":
				key := ev.Scope + "\x00" + str(ev.Fields["dir"])
				c, ok := corpora[key]
				if !ok {
					c = &corpusStats{Dir: str(ev.Fields["dir"]), Documents: map[string]int{}}
					corpora[key] = c
				}
				c.Searches++
				if intOf(ev.Fields["hits"]) == 0 {
					c.Empty++
				}
				if docs, ok := ev.Fields["documents"].([]any); ok {
					for _, d := range docs {
						if m, ok := d.(map[string]any); ok {
							c.Documents[str(m["id"])]++
						}
					}
				}
			}
		}
		if open {
			unfinished++
		}
	}
	for _, s := range steps {
		s.closeCheck()
	}

	outcome := fmt.Sprintf("%d success", runs-failures-unfinished)
	if failures > 0 {
		outcome += fmt.Sprintf(", %d failure", failures)
	}
	if unfinished > 0 {
		outcome += fmt.Sprintf(", %d unfinished", unfinished)
	}
	fmt.Fprintf(e.Stdout, "%d run(s): %s · %d steps · %d model calls · %d tokens (%d in, %d out) · %d tool runs · %d repairs · %s\n\n",
		runs, outcome, stepRuns, callTotal(steps), totalTokens, promptTokens, replyTokens,
		toolRuns, repairs, duration(elapsed))

	tw := tabwriter.NewWriter(e.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "STEP\tKIND\tRUNS\tFAILED\tCALLS\tAVG IN\tMAX IN\tAVG OUT\tAVG MS\tWINDOW\tUSE AVG\tUSE MAX")
	names := make([]string, 0, len(steps))
	for k := range steps {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, n := range names {
		s := steps[n]
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%s\t%d\t%s\t%s\t%s\t%s\t%s\n",
			s.Scope, dash(s.Kind), s.Runs, s.Failed, s.ModelCalls,
			avg(s.PromptIn, s.ModelCalls), s.MaxIn, avg(s.ReplyOut, s.ModelCalls),
			avg(int(s.Millis), s.ModelCalls), num(s.MaxWindow),
			pct(s.WindowUseSum/float64(max1(s.Measured))), pct(s.MaxWindowUse))
	}
	tw.Flush()

	// The check split is the number that says whether repair earns its tokens: passing on the
	// first try and passing after two repairs cost very different amounts.
	var checkLines []string
	for _, n := range names {
		s := steps[n]
		if s.Checks == 0 {
			continue
		}
		pct := 0
		if s.checkRuns > 0 {
			pct = s.firstTry * 100 / s.checkRuns
		}
		per := 0.0
		if s.checkRuns > 0 {
			per = float64(s.Checks) / float64(s.checkRuns)
		}
		checkLines = append(checkLines, fmt.Sprintf(
			"  %s  %d checked · first try %d (%d%%) · after repair %d · never passed %d · %.1f attempts per run",
			s.Scope, s.Checks, s.firstTry, pct, s.afterFix, s.neverPass, per))
	}
	if len(checkLines) > 0 {
		fmt.Fprintln(e.Stdout, "\nchecks")
		for _, l := range checkLines {
			fmt.Fprintln(e.Stdout, l)
		}
	}

	// Which documents a corpus actually put in front of the model, and how often. This is how an
	// operator sees whether a knowledge base is earning the window it costs.
	if len(corpora) > 0 {
		fmt.Fprintln(e.Stdout, "\nretrieval")
		keys := make([]string, 0, len(corpora))
		for k := range corpora {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			c := corpora[k]
			scope := k[:strings.IndexByte(k, 0)]
			note := ""
			if c.Empty > 0 {
				note = fmt.Sprintf(", %d found nothing", c.Empty)
			}
			fmt.Fprintf(e.Stdout, "  %s  %s: %d search(es)%s\n", scope, c.Dir, c.Searches, note)
			type docCount struct {
				id string
				n  int
			}
			docs := make([]docCount, 0, len(c.Documents))
			for id, n := range c.Documents {
				docs = append(docs, docCount{id, n})
			}
			sort.Slice(docs, func(i, j int) bool {
				if docs[i].n != docs[j].n {
					return docs[i].n > docs[j].n
				}
				return docs[i].id < docs[j].id
			})
			for _, d := range docs {
				fmt.Fprintf(e.Stdout, "      %-40s %d\n", d.id, d.n)
			}
		}
	}
	// Which way a choose or a branch actually went, across runs.
	var choiceLines []string
	for _, n := range names {
		st := steps[n]
		if len(st.Choices) == 0 {
			continue
		}
		total := 0
		for _, c := range st.Choices {
			total += c
		}
		keys := make([]string, 0, len(st.Choices))
		for k := range st.Choices {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if st.Choices[keys[i]] != st.Choices[keys[j]] {
				return st.Choices[keys[i]] > st.Choices[keys[j]]
			}
			return keys[i] < keys[j]
		})
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s %d (%d%%)", k, st.Choices[k], st.Choices[k]*100/total))
		}
		choiceLines = append(choiceLines, fmt.Sprintf("  %s  %s", st.Scope, strings.Join(parts, ", ")))
	}
	section(e.Stdout, "choices", choiceLines)

	var foreachLines []string
	for _, n := range names {
		st := steps[n]
		if st.Items == 0 && st.ItemsNG == 0 {
			continue
		}
		foreachLines = append(foreachLines, fmt.Sprintf("  %s  %d item(s), %d failed", st.Scope, st.Items, st.ItemsNG))
	}
	section(e.Stdout, "foreach", foreachLines)

	if len(toolsSeen) > 0 {
		fmt.Fprintln(e.Stdout, "\ntools")
		tnames := make([]string, 0, len(toolsSeen))
		for k := range toolsSeen {
			tnames = append(tnames, k)
		}
		sort.Strings(tnames)
		ttw := tabwriter.NewWriter(e.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(ttw, "  TOOL\tRUNS\tFAILED\tTIMED OUT\tAVG MS")
		for _, n := range tnames {
			t := toolsSeen[n]
			fmt.Fprintf(ttw, "  %s\t%d\t%d\t%d\t%s\n", t.Name, t.Runs, t.Failed, t.TimedOut, avg(int(t.Millis), t.Runs))
		}
		ttw.Flush()
	}

	// Where the window went: what the server cut, what did not fit, and what the fit stage had to
	// do about it.
	var pressure []string
	pressure = appendCounts(pressure, "prompt cut by the server", names, steps, func(s *stepStats) int { return s.PromptCuts })
	pressure = appendCounts(pressure, "reply cut at num_predict", names, steps, func(s *stepStats) int { return s.ReplyCuts })
	pressure = appendCounts(pressure, "context did not fit", names, steps, func(s *stepStats) int { return s.NotFit })
	for _, n := range names {
		st := steps[n]
		if len(st.FitVerbs) == 0 {
			continue
		}
		verbs := make([]string, 0, len(st.FitVerbs))
		for v := range st.FitVerbs {
			verbs = append(verbs, v)
		}
		sort.Strings(verbs)
		parts := make([]string, 0, len(verbs))
		for _, v := range verbs {
			parts = append(parts, fmt.Sprintf("%s %d", v, st.FitVerbs[v]))
		}
		line := fmt.Sprintf("  fit changed the context  %s: %d call(s) (%s)", st.Scope, st.FitChanges, strings.Join(parts, ", "))
		if st.SummaryCalls > 0 {
			line += fmt.Sprintf(", %d summary call(s)", st.SummaryCalls)
		}
		pressure = append(pressure, line)
	}
	for _, n := range names {
		st := steps[n]
		if len(st.CutValues) == 0 {
			continue
		}
		keys := make([]string, 0, len(st.CutValues))
		for k := range st.CutValues {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s %d", k, st.CutValues[k]))
		}
		pressure = append(pressure, fmt.Sprintf("  cut to max_chars  %s: %s", st.Scope, strings.Join(parts, ", ")))
	}
	section(e.Stdout, "window pressure", pressure)

	// What actually went wrong, most often first.
	if len(failureMsgs) > 0 {
		msgs := make([]string, 0, len(failureMsgs))
		for m := range failureMsgs {
			msgs = append(msgs, m)
		}
		sort.Slice(msgs, func(i, j int) bool {
			if failureMsgs[msgs[i]] != failureMsgs[msgs[j]] {
				return failureMsgs[msgs[i]] > failureMsgs[msgs[j]]
			}
			return msgs[i] < msgs[j]
		})
		var lines []string
		for _, m := range msgs {
			lines = append(lines, fmt.Sprintf("  %4d  %s", failureMsgs[m], truncTo(firstLine(m), 150)))
		}
		section(e.Stdout, "failures", lines)
	}

	if missing > 0 {
		return ExitFailure
	}
	return ExitOK
}

// section prints a titled block, or nothing when there is nothing to say.
func section(w io.Writer, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s\n", title)
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
}

func appendCounts(lines []string, title string, names []string, steps map[string]*stepStats, count func(*stepStats) int) []string {
	var parts []string
	for _, n := range names {
		if c := count(steps[n]); c > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", steps[n].Scope, c))
		}
	}
	if len(parts) == 0 {
		return lines
	}
	return append(lines, fmt.Sprintf("  %s  %s", title, strings.Join(parts, ", ")))
}

// duration reads as a person would say it: 1.2s, 3m 04s, 2h 15m.
func duration(ms int64) string {
	switch {
	case ms < 1000:
		return fmt.Sprintf("%dms", ms)
	case ms < 60_000:
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	case ms < 3_600_000:
		return fmt.Sprintf("%dm %02ds", ms/60_000, (ms%60_000)/1000)
	default:
		return fmt.Sprintf("%dh %02dm", ms/3_600_000, (ms%3_600_000)/60_000)
	}
}

func pct(f float64) string {
	if f <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", f*100)
}

func num(n int) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%d", n)
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

func truncTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func callTotal(steps map[string]*stepStats) int {
	n := 0
	for _, s := range steps {
		n += s.ModelCalls
	}
	return n
}

// closeCheck settles one step's finished group of check attempts.
func (s *stepStats) closeCheck() {
	if s.pending == 0 {
		return
	}
	s.checkRuns++
	switch {
	case s.pendingOK && s.pending == 1:
		s.firstTry++
	case s.pendingOK:
		s.afterFix++
	default:
		s.neverPass++
	}
	s.pending, s.pendingOK = 0, false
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
