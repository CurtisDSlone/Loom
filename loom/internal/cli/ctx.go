package cli

// file-kw: ctx ask verb buffer pin add edit drop clear show session one-shot prompt bare

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/CurtisDSlone/loom/internal/config"
	"github.com/CurtisDSlone/loom/internal/engine"
	"github.com/CurtisDSlone/loom/internal/model"
)

// cmdCtx is the buffer you and the model share: show it, add to it, edit it, drop a block, clear it.
func cmdCtx(e Env, flags flagSet, words []string) int {
	root, err := config.FindRoot(flags.Get("root"), e.Getenv, e.Cwd)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitUsage
	}
	buf, err := OpenBuffer(root, e.Getenv)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitUsage
	}

	action := "show"
	if len(words) > 0 {
		action = words[0]
	}
	switch action {
	case "show":
		return showBuffer(e, buf)

	case "add":
		// The text comes from stdin, which is the whole point: you pipe something into it.
		text, err := io.ReadAll(e.Stdin)
		if err != nil {
			fmt.Fprintf(e.Stderr, "loom: %v\n", err)
			return ExitFailure
		}
		label := flags.Get("label")
		if label == "" && len(words) > 1 {
			label = words[1]
		}
		max := DefaultPinMax
		if v := flags.Get("max"); v != "" {
			n, cerr := strconv.Atoi(v)
			if cerr != nil || n < 0 {
				fmt.Fprintf(e.Stderr, "loom: --max takes a number, or 0 for no cut\n")
				return ExitUsage
			}
			max = n
		}
		if err := buf.Add(label, string(text), max); err != nil {
			fmt.Fprintf(e.Stderr, "loom: %v\n", err)
			return ExitFailure
		}
		blocks := ParseBlocks(buf.Text)
		last := blocks[len(blocks)-1]
		fmt.Fprintf(e.Stderr, "pinned %q: %d chars, ~%d tokens (%d block(s), ~%d tokens total)\n",
			last.Label, last.Chars(), engine.EstimateTokens(last.Text), len(blocks), buf.Tokens())
		return ExitOK

	case "drop":
		if len(words) < 2 {
			fmt.Fprintln(e.Stderr, "loom: ctx drop <n> - `loom ctx` lists the blocks")
			return ExitUsage
		}
		n, cerr := strconv.Atoi(words[1])
		if cerr != nil {
			fmt.Fprintf(e.Stderr, "loom: %q is not a block number\n", words[1])
			return ExitUsage
		}
		if err := buf.Drop(n); err != nil {
			fmt.Fprintf(e.Stderr, "loom: %v\n", err)
			return ExitFailure
		}
		fmt.Fprintf(e.Stderr, "dropped block %d (%d left, ~%d tokens)\n", n, len(ParseBlocks(buf.Text)), buf.Tokens())
		return ExitOK

	case "clear":
		if err := buf.Clear(); err != nil {
			fmt.Fprintf(e.Stderr, "loom: %v\n", err)
			return ExitFailure
		}
		fmt.Fprintf(e.Stderr, "cleared %s\n", buf.Path)
		return ExitOK

	case "edit":
		// Curating it by hand before it costs window is the point of having it be a plain file.
		editor := e.Getenv("VISUAL")
		if editor == "" {
			editor = e.Getenv("EDITOR")
		}
		if editor == "" {
			editor = "vi"
		}
		if err := os.MkdirAll(dirOf(buf.Path), 0o755); err != nil {
			fmt.Fprintf(e.Stderr, "loom: %v\n", err)
			return ExitFailure
		}
		cmd := exec.Command(editor, buf.Path)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(e.Stderr, "loom: %s: %v\n", editor, err)
			return ExitFailure
		}
		return ExitOK

	case "path":
		fmt.Fprintln(e.Stdout, buf.Path)
		return ExitOK

	default:
		fmt.Fprintf(e.Stderr, "loom: ctx %s - it takes show, add, edit, drop, clear or path\n", action)
		return ExitUsage
	}
}

func dirOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i > 0 {
		return p[:i]
	}
	return "."
}

// showBuffer prints what the model would be given, and what it costs.
func showBuffer(e Env, buf *Buffer) int {
	blocks := ParseBlocks(buf.Text)
	where := buf.Path
	if buf.Override {
		where += " (session)"
	}
	if len(blocks) == 0 {
		fmt.Fprintf(e.Stdout, "%s is empty\n", where)
		return ExitOK
	}
	fmt.Fprintf(e.Stdout, "%s\n\n", where)
	tw := tabwriter.NewWriter(e.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "#\tLABEL\tCHARS\tTOKENS\tFIRST LINE")
	for i, b := range blocks {
		fmt.Fprintf(tw, "%d\t%s\t%d\t%d\t%s\n",
			i+1, b.Label, b.Chars(), engine.EstimateTokens(b.Text), firstLineOf(b.Text, 48))
	}
	tw.Flush()
	fmt.Fprintf(e.Stdout, "\n%d block(s), %d chars, ~%d tokens\n", len(blocks), len(buf.Text), buf.Tokens())
	return ExitOK
}

func firstLineOf(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = engine.CleanTerminal(s)
	if len(s) > max {
		return s[:max] + "..."
	}
	return s
}

// cmdAsk is one prompt and one reply, with whatever is pinned in front of it.
//
// No conversation history: a question is answered against what you pinned, which is the thing you
// were looking at, rather than against a transcript neither of you can see.
func cmdAsk(e Env, flags flagSet, words []string) int {
	root, err := config.FindRoot(flags.Get("root"), e.Getenv, e.Cwd)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitUsage
	}
	models, err := config.LoadModels(root, e.Getenv)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitUsage
	}

	question := strings.Join(words, " ")
	if appended, err := readAppendText(flags.Get("f"), e); err != nil {
		fmt.Fprintf(e.Stderr, "loom: -f: %v\n", err)
		return ExitUsage
	} else if appended != "" {
		if question == "" {
			question = appended
		} else {
			question = question + "\n\n" + appended
		}
	}
	if strings.TrimSpace(question) == "" {
		fmt.Fprintln(e.Stderr, "loom: ask needs a question")
		return ExitUsage
	}

	system := "Answer the question. Be brief and concrete."
	input := question

	// Whatever is pinned goes in front of the question every time, so a piped build log is
	// answered against rather than forgotten. --bare asks without it.
	if flags.Get("bare") != "true" {
		buf, berr := OpenBuffer(root, e.Getenv)
		if berr != nil {
			// Answering without the session the operator pointed at would look like success.
			fmt.Fprintf(e.Stderr, "loom: %v\n  fix or unset it, or --bare to ask without any context\n", berr)
			return ExitUsage
		}
		if shared := strings.TrimSpace(buf.Text); shared != "" {
			from := "of pinned context"
			if buf.Override {
				from = "from the session " + buf.Path
			}
			fmt.Fprintf(e.Stderr, "  (+ %d tokens %s; --bare asks without it)\n", buf.Tokens(), from)
			input = "<shared_context>\n" + shared + "\n</shared_context>\n\n" + question
		}
	}

	router := model.Router{Models: models, Getenv: e.Getenv}
	name := flags.Get("model")
	if name == "" {
		name = router.Default()
	}
	client, window, err := router.For(name)
	if err != nil {
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitUsage
	}
	// A question that will not fit is worth saying so about, rather than sending and having the
	// far end quietly drop the front of it.
	if tokens := engine.EstimateTokens(system) + engine.EstimateTokens(input); tokens > window-engine.ReplyReserve {
		fmt.Fprintf(e.Stderr,
			"loom: the question and its context are ~%d tokens, and %s leaves %d; drop a block with `loom ctx drop`, or ask with --bare\n",
			tokens, name, window-engine.ReplyReserve)
		return ExitFailure
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	reply, err := client.Generate(ctx, model.Request{System: system, Input: input})
	if err != nil {
		if ctx.Err() != nil {
			return ExitInterrupted
		}
		fmt.Fprintf(e.Stderr, "loom: %v\n", err)
		return ExitFailure
	}
	fmt.Fprintln(e.Stdout, engine.CleanTerminal(strings.TrimRight(reply.Text, "\n")))
	fmt.Fprintf(e.Stderr, "  (%s: %d prompt, %d reply tokens)\n", name, reply.PromptTokens, reply.ReplyTokens)
	return ExitOK
}
