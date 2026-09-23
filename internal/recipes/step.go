package recipes

// file-kw: step kind record generate tool choose branch recipe foreach exit route goto on_fail check

// Step is one step of a recipe. Each kind is its own record; Common holds what every kind has.
// The record type is the only thing the loader and the executor share: the loader never knows how
// a step runs, and the engine never sees YAML.
type Step interface {
	Common() *StepCommon
	Kind() string
}

// StepCommon is the id and the two routes every step kind carries.
//
// Routes only go forward. A recipe whose routes all point later in the file cannot loop, which is
// what makes a run predictable by reading it.
type StepCommon struct {
	ID     string
	Goto   string // empty: fall through to the next step in the file
	OnFail string // empty: the run fails here
	Line   int
}

func (c *StepCommon) Common() *StepCommon { return c }

// StepKinds is every kind an operator may write, for messages.
var StepKinds = []string{"generate", "tool", "choose", "branch", "recipe", "foreach", "exit"}

// Extract is what part of a reply becomes the step's output.
type Extract int

const (
	ExtractNone      Extract = iota // the reply, unchanged
	ExtractCodeBlock                // the first fenced block, or the reply when there is none
)

// GenerateStep asks the model for a value.
type GenerateStep struct {
	StepCommon
	Instruction     string // literal text: the System slot
	InstructionFile string // or a file holding it; exactly one of the two
	Context         []NamedBinding
	Model           string
	Options         Options
	Fills           string // a tool name: the reply is JSON for that tool's arguments
	Extract         Extract
	Check           *Check
}

func (GenerateStep) Kind() string { return "generate" }

// Check runs a tool over an attempt and, when it fails, asks for a bounded number of repairs.
type Check struct {
	Tool   string
	Stdin  *Binding
	Args   []NamedBinding
	Repair Repair
	Line   int
}

// Repair is the only retry in the engine, and its count is declared.
type Repair struct {
	Attempts        int
	Instruction     string
	InstructionFile string
}

const MaxRepairAttempts = 3

// ToolStep runs a declared tool.
type ToolStep struct {
	StepCommon
	Tool  string
	Args  []NamedBinding
	Stdin *Binding
	Env   []EnvEntry
}

func (ToolStep) Kind() string { return "tool" }

// ChooseStep asks the model for one key from a list the recipe wrote. Nothing else can come back.
type ChooseStep struct {
	StepCommon
	Instruction     string
	InstructionFile string
	Context         []NamedBinding
	Model           string
	Options         Options
	Choices         []Choice
	Default         string // used when the model call fails; required
}

func (ChooseStep) Kind() string { return "choose" }

// Choice is one option a choose step offers: what it is for, and where it goes.
type Choice struct {
	Key    string
	When   string // literal text shown to the model
	Goto   string // exactly one of Goto or Recipe
	Recipe string
	Inputs []NamedBinding
	Line   int
}

// BranchStep routes on a resolved value with no model call.
type BranchStep struct {
	StepCommon
	Value   Binding
	Cases   []BranchCase
	Default BranchTarget
}

func (BranchStep) Kind() string { return "branch" }

// BranchCase is one literal key and where it goes. Keys are compared exactly, after trimming.
type BranchCase struct {
	Key    string
	Target BranchTarget
	Line   int
}

// BranchTarget is a step to go to, or a recipe to call.
type BranchTarget struct {
	Goto   string
	Recipe string
	Inputs []NamedBinding
	Line   int
}

// RecipeStep runs another recipe in the same run: same env table, same budgets, one trace.
type RecipeStep struct {
	StepCommon
	Recipe string
	Inputs []NamedBinding
}

func (RecipeStep) Kind() string { return "recipe" }

// ForeachStep runs a recipe once per item.
type ForeachStep struct {
	StepCommon
	Items      Binding
	Recipe     string
	Inputs     []NamedBinding
	MaxItems   int
	OnItemFail OnItemFail
}

func (ForeachStep) Kind() string { return "foreach" }

type OnItemFail int

const (
	ItemFailStop OnItemFail = iota
	ItemFailContinue
)

const (
	DefaultMaxItems = 20
	MaxMaxItems     = 100
)

// ExitStep ends the recipe. It has no goto and no on_fail: it is where a path stops.
type ExitStep struct {
	StepCommon
	Status  ExitStatus
	Message string
	Output  *Binding // default: the most recent step output
}

func (ExitStep) Kind() string { return "exit" }

type ExitStatus int

const (
	ExitSuccess ExitStatus = iota
	ExitFailure
)

func (s ExitStatus) String() string {
	if s == ExitFailure {
		return "failure"
	}
	return "success"
}
