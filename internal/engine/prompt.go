package engine

// file-kw: prompt system input slot block label instruction repair token estimate assemble

import (
	"fmt"
	"strings"
)

// Prompt is what a model call is made of: the operator's instruction in the System slot, and the
// resolved context in the Input slot.
//
// The two slots stay separate on purpose. An instruction is fixed text the operator wrote once;
// data always arrives as a labelled block rather than being pasted into the instruction. That
// keeps the System slot comparable across runs, so a trace can show whether a change in behaviour
// came from the instruction or from the context.
type Prompt struct {
	System string
	Input  string
}

// EstimateTokens is the engine's one estimate, used by the budget and the fit stage alike so the
// two never disagree about whether something fits.
//
// Measured on Qwen3 (lcl, 2026-09-16): prose, code and markdown run at 3.5 characters per token or
// more, but digit-heavy text falls to 1.6. Counting digits as a token each and everything else at
// 3.2 keeps the estimate on the safe side for both.
func EstimateTokens(s string) int {
	digits, other := 0, 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits++
		} else {
			other++
		}
	}
	return digits + (other+2)/3
}

// BuildPrompt assembles the two slots from an instruction and the resolved context.
func BuildPrompt(instruction string, items []ResolvedItem) Prompt {
	var b strings.Builder
	for i, it := range items {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(blockOf(it.Name, it.Value.Text))
	}
	return Prompt{System: strings.TrimRight(instruction, "\n"), Input: b.String()}
}

// blockOf labels one context item. The label is the name the operator wrote, so an instruction
// can refer to it by that name.
func blockOf(name, text string) string {
	return fmt.Sprintf("<%s>\n%s\n</%s>", name, strings.TrimRight(text, "\n"), name)
}

// RepairPrompt adds what a check said about the last attempt.
//
// The attempt and the check output are separate blocks rather than prose, so the model sees them
// the same way it sees every other context item.
func RepairPrompt(base Prompt, attempt, checkOutput string) Prompt {
	var b strings.Builder
	b.WriteString(base.Input)
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	b.WriteString(blockOf("previous_attempt", attempt))
	b.WriteString("\n\n")
	b.WriteString(blockOf("check_output", checkOutput))
	return Prompt{System: base.System, Input: b.String()}
}

// Tokens estimates what this prompt will cost.
func (p Prompt) Tokens() int { return EstimateTokens(p.System) + EstimateTokens(p.Input) }
