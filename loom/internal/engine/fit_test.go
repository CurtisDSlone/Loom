package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/CurtisDSlone/loom/internal/recipes"
)

func item(name, text string, fit recipes.FitPolicy) ResolvedItem {
	return ResolvedItem{Name: name, Value: Resolved{Text: text, OriginalChars: len(text)}, Fit: fit}
}

func TestEstimateTokens(t *testing.T) {
	// Digits cost a token each; measured on Qwen3, digit-heavy text falls to 1.6 chars per token.
	if got := EstimateTokens("1234567890"); got != 10 {
		t.Errorf("digits = %d, want 10", got)
	}
	// Prose is cheaper.
	if got := EstimateTokens(strings.Repeat("a", 30)); got != 10 {
		t.Errorf("prose = %d, want 10", got)
	}
}

func TestBuildPrompt(t *testing.T) {
	p := BuildPrompt("Write the code.", []ResolvedItem{
		item("task", "reverse a string", recipes.FitKeep),
		item("rules", "use runes", recipes.FitKeep),
	})
	if p.System != "Write the code." {
		t.Errorf("system = %q", p.System)
	}
	// Each item is a labelled block, in the order written.
	if !strings.Contains(p.Input, "<task>\nreverse a string\n</task>") {
		t.Errorf("input = %q", p.Input)
	}
	if strings.Index(p.Input, "<task>") > strings.Index(p.Input, "<rules>") {
		t.Error("order not kept")
	}
	// Data never goes into the System slot.
	if strings.Contains(p.System, "reverse") {
		t.Error("context must not reach the instruction")
	}
}

func TestRepairPrompt(t *testing.T) {
	base := BuildPrompt("Write it.", []ResolvedItem{item("task", "t", recipes.FitKeep)})
	r := RepairPrompt(base, "bad code", "error: nope")
	if r.System != base.System {
		t.Error("a repair keeps the instruction")
	}
	for _, want := range []string{"<previous_attempt>", "bad code", "<check_output>", "error: nope"} {
		if !strings.Contains(r.Input, want) {
			t.Errorf("repair input missing %q: %q", want, r.Input)
		}
	}
}

func TestFitWhenItAlreadyFits(t *testing.T) {
	res, err := Fit("i", []ResolvedItem{item("a", "small", recipes.FitDrop)}, 4096, 128, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fitted || len(res.Actions) != 0 {
		t.Errorf("nothing should have been done: %+v", res)
	}
}

// The order is drop, squeeze, cut, summarize: the free deterministic stages run before the model
// call, so an expendable item is dropped rather than a costly one being summarized.
func TestFitPrefersDropOverSummarize(t *testing.T) {
	// Sized so that dropping the expendable item alone brings the prompt under the budget.
	// Window 8192 less a 256-token reply leaves 7936; each item is about 6,667 tokens.
	big := strings.Repeat("word ", 4000)
	sum := &fakeSummarizer{}
	items := []ResolvedItem{
		item("keepme", "important", recipes.FitKeep),
		item("expendable", big, recipes.FitDrop),
		item("costly", big, recipes.FitSummarize),
	}
	res, err := Fit("i", items, 8192, 256, sum)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fitted {
		t.Fatalf("should fit: %+v", res)
	}
	if sum.calls != 0 {
		t.Errorf("dropping should have been enough; the summarizer was called %d times", sum.calls)
	}
	if len(res.Actions) != 1 || res.Actions[0].Policy != recipes.FitDrop {
		t.Errorf("actions = %+v, want one drop", res.Actions)
	}
}

func TestFitSummarizeIsUsedWhenNeeded(t *testing.T) {
	big := strings.Repeat("word ", 4000)
	sum := &fakeSummarizer{}
	items := []ResolvedItem{item("costly", big, recipes.FitSummarize)}
	res, err := Fit("i", items, 2048, 256, sum)
	if err != nil {
		t.Fatal(err)
	}
	if sum.calls != 1 {
		t.Errorf("summarizer calls = %d, want 1", sum.calls)
	}
	if !res.Fitted {
		t.Errorf("should fit after summarizing: %+v", res)
	}
}

// A keep item that will not fit fails the step with the numbers, rather than being silently cut.
func TestFitFailsWithNumbers(t *testing.T) {
	big := strings.Repeat("word ", 4000)
	_, err := Fit("i", []ResolvedItem{item("keepme", big, recipes.FitKeep)}, 512, 128, nil)
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"tokens", "window"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should carry the numbers: %v", err)
		}
	}
}

// Asking to summarize with no model available says so rather than silently keeping the text.
func TestFitSummarizeWithoutModel(t *testing.T) {
	big := strings.Repeat("word ", 4000)
	_, err := Fit("i", []ResolvedItem{item("x", big, recipes.FitSummarize)}, 512, 128, nil)
	if err == nil || !strings.Contains(err.Error(), "no model") {
		t.Errorf("err = %v", err)
	}
}

func TestSqueezeIsDeterministic(t *testing.T) {
	in := "a  b\t\nc\n\n\n\nd   e\r\nf   \n"
	first := Squeeze(in)
	if first != Squeeze(in) {
		t.Error("squeeze must be deterministic")
	}
	if strings.Contains(first, "\n\n\n") || strings.Contains(first, "  ") {
		t.Errorf("squeeze left blank runs or double spaces: %q", first)
	}
	// It does not change what the text says.
	for _, w := range []string{"a", "b", "c", "d", "e", "f"} {
		if !strings.Contains(first, w) {
			t.Errorf("squeeze lost %q: %q", w, first)
		}
	}
}

type fakeSummarizer struct{ calls int }

func (f *fakeSummarizer) Summarize(text string, target int) (string, error) {
	f.calls++
	return "summary", nil
}

// A cut must land inside the budget, not near it. The first version converted tokens to characters
// at a fixed 3:1, but EstimateTokens charges a token per digit, so digit-bearing text was
// under-cut and the step failed with a prompt just over the window.
func TestCutLandsInsideTheBudget(t *testing.T) {
	// Deliberately digit-heavy, which is where a fixed ratio goes wrong.
	var sb strings.Builder
	for i := 0; i < 1200; i++ {
		fmt.Fprintf(&sb, "Section %d: reference prose with numbers 1234567890 in it.\n", i)
	}
	big := sb.String()

	for _, window := range []int{4096, 16384, 32768} {
		items := []ResolvedItem{
			item("task", "say ok", recipes.FitKeep),
			item("big", big, recipes.FitCut),
		}
		res, err := Fit("Answer in one sentence.", items, window, ReplyReserve, nil)
		if err != nil {
			t.Errorf("window %d: %v", window, err)
			continue
		}
		budget := window - ReplyReserve
		got := res.Prompt.Tokens()
		if got > budget {
			t.Errorf("window %d: cut to %d tokens, over the %d budget", window, got, budget)
		}
		// It should also use most of what it was given, or `cut` would be throwing away context
		// the operator paid for.
		if got < budget*9/10 {
			t.Errorf("window %d: cut to %d tokens, well under the %d budget", window, got, budget)
		}
	}
}

// Cutting must not lose the other items.
func TestCutKeepsTheOtherItems(t *testing.T) {
	big := strings.Repeat("filler words here. ", 5000)
	items := []ResolvedItem{
		item("task", "the important task", recipes.FitKeep),
		item("big", big, recipes.FitCut),
	}
	res, err := Fit("i", items, 4096, ReplyReserve, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Prompt.Input, "the important task") {
		t.Error("a keep item was lost while cutting another")
	}
}

// The reserve scales with the window: a quarter of 4k is a short answer, a quarter of a million is
// more than any step needs.
func TestReserveFor(t *testing.T) {
	cases := map[int]int{
		2048:    ReplyReserve,    // a small window still gets the floor
		4096:    ReplyReserve,    // 1024 is exactly the floor
		8192:    MaxReplyReserve, // a quarter, capped
		200_000: MaxReplyReserve,
	}
	for window, want := range cases {
		if got := ReserveFor(window); got != want {
			t.Errorf("ReserveFor(%d) = %d, want %d", window, got, want)
		}
	}
}
