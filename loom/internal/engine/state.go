package engine

// file-kw: run state value output budget step token limit interrupt item overlay run-id totals

import (
	"fmt"
	"math/rand"
	"time"

	"github.com/CurtisDSlone/loom/internal/recipes"
)

// RunState is one recipe's values during a run.
type RunState struct {
	inputs    map[string]string
	outputs   map[string]*StepOutput
	order     []string
	workspace string
	runID     string
	item      string
	hasItem   bool
}

func NewRunState(inputs map[string]string, workspace, runID string) *RunState {
	return &RunState{
		inputs: inputs, outputs: map[string]*StepOutput{},
		workspace: workspace, runID: runID,
	}
}

func (s *RunState) Input(n string) (string, bool) { v, ok := s.inputs[n]; return v, ok }
func (s *RunState) Output(id string) *StepOutput  { return s.outputs[id] }

func (s *RunState) MostRecentOutput() *StepOutput {
	for i := len(s.order) - 1; i >= 0; i-- {
		if o := s.outputs[s.order[i]]; o != nil {
			return o
		}
	}
	return nil
}

func (s *RunState) Run(n string) (string, bool) {
	switch n {
	case recipes.RunWorkspace:
		return s.workspace, true
	case recipes.RunID:
		return s.runID, true
	}
	return "", false
}

func (s *RunState) Item() (string, bool) { return s.item, s.hasItem }

// Set records a step's output.
func (s *RunState) Set(stepID string, out *StepOutput) {
	if _, seen := s.outputs[stepID]; !seen {
		s.order = append(s.order, stepID)
	}
	s.outputs[stepID] = out
}

// WithItem returns a view of these values carrying a foreach item.
func (s *RunState) WithItem(item string) Values { return &itemValues{RunState: s, item: item} }

type itemValues struct {
	*RunState
	item string
}

func (v *itemValues) Item() (string, bool) { return v.item, true }

// overlayValues lets a check read the attempt being checked as if it were the step's output.
type overlayValues struct {
	Values
	stepID string
	output *StepOutput
}

func (v *overlayValues) Output(id string) *StepOutput {
	if id == v.stepID {
		return v.output
	}
	return v.Values.Output(id)
}

// Budget bounds a run. Every run ends: routes only go forward, the step count is bounded, repair
// is bounded inside a step, and time is bounded by a deadline.
type Budget struct {
	limits recipes.Limits
	steps  int
	tokens int
}

func NewBudget(l recipes.Limits) *Budget { return &Budget{limits: l} }

// BudgetError ends the whole run, whatever the nesting: it is not a step failure to be routed
// around.
type BudgetError struct {
	Which  string
	Detail string
}

func (e *BudgetError) Error() string { return fmt.Sprintf("budget: %s - %s", e.Which, e.Detail) }

func (b *Budget) CountStep() error {
	b.steps++
	if b.steps > b.limits.Steps {
		return &BudgetError{"steps", fmt.Sprintf("%d steps of %d", b.steps, b.limits.Steps)}
	}
	return nil
}

// EnsureTokensLeft is checked before a call, so a budget stops the call rather than reporting it
// after the tokens are already spent. A limit of 0 is no run-wide total: each call is bounded by
// its window alone.
func (b *Budget) EnsureTokensLeft() error {
	if b.limits.Tokens > 0 && b.tokens >= b.limits.Tokens {
		return &BudgetError{"tokens", fmt.Sprintf("%d tokens used of %d", b.tokens, b.limits.Tokens)}
	}
	return nil
}

func (b *Budget) AddTokens(n int) { b.tokens += n }
func (b *Budget) Tokens() int     { return b.tokens }
func (b *Budget) Steps() int      { return b.steps }

// NewRunID is a sortable id with enough randomness that two runs in the same second differ.
func NewRunID(now time.Time) string {
	return fmt.Sprintf("%s-%04x", now.Format("20060102-150405"), rand.Intn(0x10000))
}

// Totals are what a run spent.
type Totals struct {
	Steps        int
	ModelCalls   int
	PromptTokens int
	ReplyTokens  int
	ToolRuns     int
	Repairs      int
	Elapsed      time.Duration
}
