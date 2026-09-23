package cli

// file-kw: run verb command model trace workspace input append stdin signal interrupt exit-code

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/CurtisDSlone/loom/internal/config"
	"github.com/CurtisDSlone/loom/internal/engine"
	"github.com/CurtisDSlone/loom/internal/model"
	"github.com/CurtisDSlone/loom/internal/recipes"
)

func cmdRun(e Env, flags flagSet, words []string) int {
	if len(words) == 0 {
		fmt.Fprintln(e.Stderr, "loom: run needs a recipe name")
		return ExitUsage
	}
	l, code := load(e, flags)
	if l == nil {
		return code
	}
	if l.probs.HasError() {
		printProblems(e.Stderr, l.probs)
		return ExitUsage
	}

	models, err := config.LoadModels(l.root, e.Getenv)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitUsage
	}

	appendText, err := readAppendText(flags.Get("f"), e)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: -f: %v\n", err)
		return ExitUsage
	}
	named, err := parseIn(flags)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitUsage
	}

	verbosity := engine.Normal
	if flags.Get("quiet") == "true" {
		verbosity = engine.Quiet
	}
	if flags.Get("verbose") == "true" || flags.Get("v") == "true" {
		verbosity = engine.Verbose
	}
	console := &engine.ConsoleSink{W: e.Stderr, Verbosity: verbosity}
	sinks := []engine.Sink{console}
	var jsonl *engine.JSONLSink
	if path := flags.Get("trace"); path != "" {
		jsonl, err = engine.NewJSONLSink(path)
		if err != nil {
			fmt.Fprintf(e.Stderr, "loom: --trace: %v\n", err)
			return ExitUsage
		}
		defer jsonl.Close()
		sinks = append(sinks, jsonl)
	}

	numCtx := 0
	if v := flags.Get("ctx"); v != "" {
		numCtx, _ = parseCtx(v)
	}

	runner := &engine.Runner{
		Recipes: l.recipes,
		Tools:   l.tools,
		Models:  model.Router{Models: models, Getenv: e.Getenv},
		Hub:     engine.NewHub(sinks...).WithLive(console),
		Getenv:  func(n string) (string, bool) { v := e.Getenv(n); return v, v != "" },
		Now:     time.Now,
	}

	// Ctrl+C cancels the run: the model call stops, tool processes are killed with their
	// children, and the trace records the interruption.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	res := runner.Run(ctx, engine.Request{
		Root: l.root, Recipe: words[0], Words: words[1:], Named: named,
		AppendText: appendText, Workspace: flags.Get("ws"),
		Model: flags.Get("model"), NumCtx: numCtx,
	})

	if !res.Started {
		printProblems(e.Stderr, res.Problems)
		return ExitUsage
	}
	if path := flags.Get("trace"); path != "" {
		abs, _ := filepath.Abs(path)
		fmt.Fprintf(e.Stderr, "trace: %s\n", abs)
	}
	if res.Interrupted {
		return ExitInterrupted
	}
	if res.Status == recipes.ExitFailure {
		if res.Message != "" {
			fmt.Fprintf(e.Stderr, "error: %s\n", engine.CleanTerminal(res.Message))
		}
		return ExitFailure
	}
	// The result alone on stdout, so `loom run go ... > main.go` captures only the code.
	if res.Output != nil && res.Output.Text != "" {
		fmt.Fprintln(e.Stdout, res.Output.Text)
	}
	if res.Message != "" {
		fmt.Fprintln(e.Stderr, res.Message)
	}
	return ExitOK
}

// readAppendText reads -f <file>, or stdin with -f -.
func readAppendText(flag string, e Env) (string, error) {
	if flag == "" || flag == "true" {
		return "", nil
	}
	var b []byte
	var err error
	if flag == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(flag)
	}
	if err != nil {
		return "", err
	}
	// A byte-order mark is not content, and a trailing newline is not meaningful here.
	return strings.TrimRight(strings.TrimPrefix(string(b), "\uFEFF"), "\r\n"), nil
}

// parseIn reads the repeatable --in name=value.
func parseIn(flags flagSet) (map[string]string, error) {
	if len(flags.all("in")) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	for _, pair := range flags.all("in") {
		// Split at the FIRST equals, so a value may contain one.
		eq := strings.IndexByte(pair, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("--in %s: write it as name=value", pair)
		}
		out[pair[:eq]] = pair[eq+1:]
	}
	return out, nil
}

// parseCtx accepts a number or a k suffix: 32k is 32,768.
func parseCtx(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	mult := 1
	if strings.HasSuffix(s, "k") {
		s, mult = strings.TrimSuffix(s, "k"), 1024
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("--ctx: %q is not a window size", s)
	}
	return n * mult, nil
}
