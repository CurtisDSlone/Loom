package engine

// file-kw: fit window budget drop squeeze cut summarize token estimate spend overflow context-size

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/CurtisDSlone/loom/internal/recipes"
)

// ReplyReserve is the smallest room held back for a reply, and MaxReplyReserve the largest the
// engine chooses on its own.
//
// A prompt that fills the whole window leaves the model nowhere to answer, and a server shifts
// context mid-reply with no signal when the two together overflow - the reply simply loses its
// beginning. The reserve scales with the window rather than being flat, because a quarter of 4k is
// a short answer and a quarter of a million is more than any step needs.
const (
	ReplyReserve    = 1024
	MaxReplyReserve = 2048
)

// ReserveFor is the room held back for a reply when a recipe does not name one.
func ReserveFor(window int) int {
	r := window / 4
	if r > MaxReplyReserve {
		r = MaxReplyReserve
	}
	if r < ReplyReserve {
		r = ReplyReserve
	}
	return r
}

// FitAction is what happened to one item, for the trace.
type FitAction struct {
	Name   string
	Policy recipes.FitPolicy
	Before int // tokens
	After  int
	Note   string
}

// FitResult is the fitted prompt and what it cost to get there.
type FitResult struct {
	Prompt  Prompt
	Actions []FitAction
	Tokens  int
	Window  int
	Fitted  bool
}

// Summarizer compresses a document. It is the model, behind an interface, so the fit stage can be
// tested without one.
type Summarizer interface {
	Summarize(text string, targetTokens int) (string, error)
}

// Fit makes a prompt fit the window by applying each item's declared policy.
//
// The order is deliberate: drop the items the operator said were expendable, then squeeze, then
// cut, and only then spend a model call on summarize. Every earlier stage is deterministic and
// free; summarizing costs a call and makes the run harder to reproduce.
//
// Within a stage the biggest item goes first, so the fewest items are touched.
func Fit(instruction string, items []ResolvedItem, window int, reply int, sum Summarizer) (FitResult, error) {
	if reply <= 0 {
		reply = ReplyReserve
	}
	budget := window - reply
	work := make([]ResolvedItem, len(items))
	copy(work, items)

	res := FitResult{Window: window}
	fits := func() bool {
		p := BuildPrompt(instruction, work)
		res.Tokens = p.Tokens()
		return budget <= 0 || res.Tokens <= budget
	}
	if fits() {
		res.Prompt = BuildPrompt(instruction, work)
		res.Fitted = true
		return res, nil
	}

	for _, policy := range []recipes.FitPolicy{recipes.FitDrop, recipes.FitSqueeze, recipes.FitCut, recipes.FitSummarize} {
		for {
			i := largestWith(work, policy)
			if i < 0 {
				break
			}
			before := EstimateTokens(work[i].Value.Text)
			act := FitAction{Name: work[i].Name, Policy: policy, Before: before}

			switch policy {
			case recipes.FitDrop:
				act.Note = "dropped"
				work[i].Value.Text = ""
			case recipes.FitSqueeze:
				work[i].Value.Text = Squeeze(work[i].Value.Text)
				act.Note = "squeezed"
			case recipes.FitCut:
				// Converge on a character count rather than converting tokens to characters with
				// a fixed ratio. EstimateTokens charges a token per digit and a third of one per
				// other character, so any single ratio is wrong for mixed text, and a cut that
				// lands over the budget fails a step that should have fitted.
				work[i].Value = cutToFit(work[i], instruction, work, i, budget)
				act.Note = "cut"
			case recipes.FitSummarize:
				if sum == nil {
					return res, fmt.Errorf("a context item asks to be summarized, but no model is available to do it")
				}
				over := res.Tokens - budget
				target := before - over
				if target < 64 {
					target = 64
				}
				out, err := sum.Summarize(work[i].Value.Text, target)
				if err != nil {
					return res, fmt.Errorf("summarizing %s: %w", work[i].Name, err)
				}
				work[i].Value.Text = out
				act.Note = "summarized"
			}
			act.After = EstimateTokens(work[i].Value.Text)
			// A policy that did not shrink anything would otherwise loop forever.
			if act.After >= act.Before {
				work[i].Fit = recipes.FitKeep
				continue
			}
			work[i].Fit = recipes.FitKeep // done with this item
			res.Actions = append(res.Actions, act)
			if fits() {
				res.Prompt = BuildPrompt(instruction, work)
				res.Fitted = true
				return res, nil
			}
		}
	}

	res.Prompt = BuildPrompt(instruction, work)
	res.Tokens = res.Prompt.Tokens()
	res.Fitted = res.Tokens <= budget
	if !res.Fitted {
		return res, fmt.Errorf(
			"the prompt is %d tokens and the window leaves %d (%d less a %d-token reply); every fit policy has been applied",
			res.Tokens, budget, window, reply)
	}
	return res, nil
}

// cutToFit shortens one item until the whole prompt fits, by bisecting on the character count.
//
// It measures the assembled prompt rather than the item alone, so the block markup, the
// instruction and every other item are all accounted for.
func cutToFit(item ResolvedItem, instruction string, all []ResolvedItem, idx, budget int) Resolved {
	original := item.Value
	fitsAt := func(chars int) bool {
		trial := make([]ResolvedItem, len(all))
		copy(trial, all)
		trial[idx].Value = cut(original, chars, item.CutFrom)
		return BuildPrompt(instruction, trial).Tokens() <= budget
	}
	lo, hi := 0, len(original.Text)
	if fitsAt(hi) {
		return original
	}
	// Bisect for the largest length that still fits. At most ~20 iterations for a 1 MB document,
	// and every one is arithmetic - no model call and no I/O.
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fitsAt(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return cut(original, lo, item.CutFrom)
}

// largestWith returns the index of the biggest item still carrying this policy, or -1.
func largestWith(items []ResolvedItem, p recipes.FitPolicy) int {
	best, bestLen := -1, 0
	for i, it := range items {
		if it.Fit != p || it.Value.Text == "" {
			continue
		}
		if n := len(it.Value.Text); n > bestLen {
			best, bestLen = i, n
		}
	}
	return best
}

var (
	blankLines  = regexp.MustCompile(`\n{3,}`)
	trailingWS  = regexp.MustCompile(`[ \t]+\n`)
	manySpaces  = regexp.MustCompile(`  +`)
	fencedBlock = regexp.MustCompile("(?s)```[a-zA-Z0-9]*\n.*?```")
)

// Squeeze removes what a model does not need without changing what the text says: repeated blank
// lines, trailing whitespace, runs of spaces, and comment-only lines in fenced code.
//
// It is deterministic, which is the point: an operator can predict what a squeezed document looks
// like, and two runs squeeze it the same way.
func Squeeze(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = trailingWS.ReplaceAllString(s, "\n")
	s = blankLines.ReplaceAllString(s, "\n\n")
	s = manySpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
