package recipes

// file-kw: recipe model limit option input env step catalog name summary

// Limits bound a run. Steps and seconds have a default and a cap; over the cap is an error, never a
// clamp, because a recipe that asks for more than it can have should say so rather than quietly do
// less.
//
// Tokens is different: 0, the default, means no run-wide total. Every call is already held to the
// model's window by the fit stage, so a total only adds a way for a long batch of small calls to die
// part-way through. A recipe that sets limits.tokens gets that total enforced, with no cap - a spend
// guard for a paid model.
type Limits struct {
	Steps   int
	Tokens  int
	Seconds int
}

const (
	DefaultLimitSteps   = 50
	MaxLimitSteps       = 200
	DefaultLimitTokens  = 0 // no run-wide total
	MaxLimitTokens      = 0 // no cap on an explicit total
	DefaultLimitSeconds = 1800
	MaxLimitSeconds     = 86_400
)

func DefaultLimits() Limits {
	return Limits{Steps: DefaultLimitSteps, Tokens: DefaultLimitTokens, Seconds: DefaultLimitSeconds}
}

// Options are the model settings a recipe or step may set. A nil field is unset, so a step's
// options can override a recipe's without erasing what it did not mention.
type Options struct {
	NumCtx      *int
	Temperature *float64
	NumPredict  *int
	Think       *bool
}

// Over returns o layered on baseline: what o sets wins, and what it leaves unset is inherited.
func (o Options) Over(baseline Options) Options {
	out := baseline
	if o.NumCtx != nil {
		out.NumCtx = o.NumCtx
	}
	if o.Temperature != nil {
		out.Temperature = o.Temperature
	}
	if o.NumPredict != nil {
		out.NumPredict = o.NumPredict
	}
	if o.Think != nil {
		out.Think = o.Think
	}
	return out
}

// Input is one value a recipe takes. A Default makes it optional, and an optional input is never
// filled positionally - only by --in.
type Input struct {
	Name    string
	Default string
	HasDef  bool
	Line    int
}

func (i Input) Required() bool { return !i.HasDef }

// NamedBinding is one entry of an ordered mapping of bindings: a step's context, a tool's args,
// a call's inputs.
type NamedBinding struct {
	Name    string
	Binding Binding
	Line    int
}

// Recipe is one file in recipes/, checked.
type Recipe struct {
	Name    string
	Summary string
	Inputs  []Input
	Model   string
	Options Options
	Env     []EnvEntry
	Limits  Limits
	Steps   []Step

	File string // the path it was loaded from, for messages
	Line int
}

// EnvEntry is one name=value a recipe or step adds to the environment of every tool it runs.
type EnvEntry struct {
	Name  string
	Value string
	Line  int
}

// Find returns the step with this id, and whether there is one.
func (r *Recipe) Find(id string) (Step, bool) {
	for _, s := range r.Steps {
		if s.Common().ID == id {
			return s, true
		}
	}
	return nil, false
}

// IndexOf returns the position of a step id, or -1.
func (r *Recipe) IndexOf(id string) int {
	for i, s := range r.Steps {
		if s.Common().ID == id {
			return i
		}
	}
	return -1
}

// InputNames returns the declared input names in order.
func (r *Recipe) InputNames() []string {
	out := make([]string, 0, len(r.Inputs))
	for _, in := range r.Inputs {
		out = append(out, in.Name)
	}
	return out
}

// HasInput reports whether name is a declared input.
func (r *Recipe) HasInput(name string) bool {
	for _, in := range r.Inputs {
		if in.Name == name {
			return true
		}
	}
	return false
}
