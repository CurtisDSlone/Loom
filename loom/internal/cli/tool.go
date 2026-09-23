package cli

// file-kw: tool verb run one declared tool without a recipe pin stdin argument value check

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/CurtisDSlone/loom/internal/engine"
	"github.com/CurtisDSlone/loom/internal/tools"
)

// cmdTool runs one declared tool, no recipe needed.
//
// The same declaration, the same argv array, and the same re-check of every value against its
// pattern and enum that a recipe step gets - so what you try by hand is what a recipe will do.
func cmdTool(e Env, flags flagSet, words []string) int {
	l, code := load(e, flags)
	if l == nil {
		return code
	}
	if l.probs.HasError() {
		printProblems(e.Stderr, l.probs)
		return ExitUsage
	}
	if len(words) == 0 {
		listTools(e, l)
		return ExitUsage
	}
	name := words[0]
	tool, ok := l.tools.Find(name)
	if !ok {
		fmt.Fprintf(e.Stderr, "loom: no tool %q (declared: %s)\n", name, strings.Join(l.tools.Names(), ", "))
		return ExitUsage
	}

	values, err := toolValues(tool, words[1:], flags)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		fmt.Fprintf(e.Stderr, "  usage: loom tool %s %s\n", name, usageOfTool(tool))
		return ExitUsage
	}

	stdin := ""
	if tool.Stdin {
		// A tool that reads stdin gets it from -f, or from the pipe.
		if f := flags.Get("f"); f != "" && f != "true" {
			text, rerr := readAppendText(f, e)
			if rerr != nil {
				fmt.Fprintf(e.Stderr, "loom: -f: %v\n", rerr)
				return ExitUsage
			}
			stdin = text
		} else {
			b, rerr := io.ReadAll(e.Stdin)
			if rerr != nil {
				fmt.Fprintf(e.Stderr, "loom: %v\n", rerr)
				return ExitFailure
			}
			stdin = string(b)
		}
	}

	workspace := flags.Get("ws")
	if workspace == "" {
		workspace = engine.DefaultWorkspace
	}
	runID := engine.NewRunID(time.Now())
	tempDir, err := os.MkdirTemp("", "loom-tool-")
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitFailure
	}
	defer os.RemoveAll(tempDir)

	exp, err := engine.NewExportFile(tempDir, runID, tool.Name)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitFailure
	}
	defer exp.Remove()

	env := engine.NewEnvTable(func(n string) (string, bool) {
		v := e.Getenv(n)
		return v, v != ""
	}, l.tools.EnvAllow).WithReserved(l.root, l.root+"/"+workspace, runID, exp.Path)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	res, runErr := engine.RunTool(ctx, tool, l.tools, values, stdin, env, l.root)
	if ctx.Err() != nil {
		return ExitInterrupted
	}
	if res.Stdout != "" {
		fmt.Fprint(e.Stdout, engine.CleanTerminal(res.Stdout))
		if !strings.HasSuffix(res.Stdout, "\n") {
			fmt.Fprintln(e.Stdout)
		}
	}
	if res.Stderr != "" {
		fmt.Fprint(e.Stderr, engine.CleanTerminal(res.Stderr))
	}

	// --pin puts the output straight in the buffer, which is the point of running a tool by hand:
	// look at it, then ask about it.
	//
	// It is a switch, and a label is --pin=name. Taking the next word would swallow a positional
	// argument, which is the bug `--verbose extra` already taught this CLI once.
	if pin := flags.Get("pin"); pin != "" {
		label := pin
		if label == "true" {
			label = tool.Name
		}
		buf, berr := OpenBuffer(l.root, e.Getenv)
		if berr != nil {
			fmt.Fprintf(e.Stderr, "loom: %v\n", berr)
			return ExitFailure
		}
		max := DefaultPinMax
		if v := flags.Get("max"); v != "" {
			n, cerr := strconv.Atoi(v)
			if cerr != nil || n < 0 {
				fmt.Fprintln(e.Stderr, "loom: --max takes a number, or 0 for no cut")
				return ExitUsage
			}
			max = n
		}
		if aerr := buf.Add(label, res.Output(), max); aerr != nil {
			fmt.Fprintf(e.Stderr, "loom: %v\n", aerr)
			return ExitFailure
		}
		fmt.Fprintf(e.Stderr, "pinned %q (~%d tokens in the buffer)\n", label, buf.Tokens())
	}

	if runErr != nil {
		fmt.Fprintf(e.Stderr, "error: %v\n", runErr)
		return ExitFailure
	}
	return ExitOK
}

// toolValues reads argument values from `name=value` words and --name flags.
func toolValues(t *tools.Tool, words []string, flags flagSet) (map[string]string, error) {
	values := map[string]string{}
	var positional []string
	for _, w := range words {
		// name=value is unambiguous; a bare word fills the next argument in declaration order.
		if eq := strings.IndexByte(w, '='); eq > 0 && isArgName(t, w[:eq]) {
			values[w[:eq]] = w[eq+1:]
			continue
		}
		positional = append(positional, w)
	}
	for _, a := range t.Args {
		if v := flags.Get(a.Name); v != "" && v != "true" {
			values[a.Name] = v
		}
	}
	// Bare words fill what is still empty, in the order the tool declares them.
	for _, a := range t.Args {
		if len(positional) == 0 {
			break
		}
		if _, given := values[a.Name]; given {
			continue
		}
		values[a.Name], positional = positional[0], positional[1:]
	}
	if len(positional) > 0 {
		return nil, fmt.Errorf("tool %q does not take %d more value(s)", t.Name, len(positional))
	}
	for _, a := range t.Args {
		v, given := values[a.Name]
		if !given || v == "" {
			if a.HasDefault {
				values[a.Name] = a.Default
				continue
			}
			if a.Required {
				return nil, fmt.Errorf("tool %q needs %q", t.Name, a.Name)
			}
			continue
		}
		// The same check the engine makes before the process starts, made here so the message
		// names the argument rather than coming out of the runner.
		if !a.Matches(v) {
			return nil, fmt.Errorf("%q is not a valid value for %q%s", v, a.Name, enumOrPattern(a))
		}
	}
	return values, nil
}

func isArgName(t *tools.Tool, name string) bool {
	_, ok := t.Arg(name)
	return ok
}

func enumOrPattern(a tools.Arg) string {
	if len(a.Enum) > 0 {
		return " (one of: " + strings.Join(a.Enum, ", ") + ")"
	}
	if a.PatternText != "" {
		return " (pattern: " + a.PatternText + ")"
	}
	return ""
}

func usageOfTool(t *tools.Tool) string {
	parts := make([]string, 0, len(t.Args))
	for _, a := range t.Args {
		if a.HasDefault {
			parts = append(parts, "["+a.Name+"="+a.Default+"]")
			continue
		}
		parts = append(parts, "<"+a.Name+">")
	}
	if t.Stdin {
		parts = append(parts, "< input")
	}
	return strings.Join(parts, " ")
}

func listTools(e Env, l *loaded) {
	fmt.Fprintln(e.Stderr, "loom: tool needs a tool name. Declared:")
	names := l.tools.Names()
	sort.Strings(names)
	for _, n := range names {
		t, _ := l.tools.Find(n)
		fmt.Fprintf(e.Stderr, "  %-16s %s\n", n, usageOfTool(t))
	}
}
