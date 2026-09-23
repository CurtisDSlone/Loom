# 20 — Recipe model and loader

**Project:** `Harness.Recipes`

## Purpose

Turn `recipes/*.yaml` into immutable records, or into a list of problems with line numbers.
No behavior beyond parsing and shape checks; cross-file checks belong to [22-lint.md](22-lint.md).

## Depends on

- `IFileReader`, `RootedPath` ([13-layout.md](13-layout.md))
- YamlDotNet's **representation model** (`YamlStream`, `YamlMappingNode`) — node trees only, no
  reflection-based deserializer. Verified under NativeAOT with `IsAotCompatible` on: no trimming
  warnings, same output ([90](90-open-questions.md)).

## Provides

```
RecipeLoader.Load(RootedPath file, IFileReader fs)       -> Loaded<Recipe>
RecipeLoader.Parse(string text, RootedPath file)         -> Loaded<Recipe>     // tests, lint
RecipeCatalog.Load(string root, IFileReader fs)          -> (RecipeCatalog, IReadOnlyList<Problem>)
    // every *.yaml / *.yml in recipes/; a file with errors is left out of the catalog and its
    // problems returned, so one broken file does not hide the rest. Two files with the same
    // stem (a.yaml, a.yml) are an error on the second.

record Loaded<T>(T? Value, IReadOnlyList<Problem> Problems)
    bool Ok => Value is not null && no Problem is an error

class RecipeCatalog
    IReadOnlyList<Recipe> All
    Recipe? Find(string name)
```

## The records

```
record Loc(string File, int Line)

record Recipe(
    string Name, string Summary, Loc Loc,
    IReadOnlyList<InputSpec> Inputs,
    string? Model, ModelOptions Options,
    IReadOnlyList<EnvEntry> Env,
    Limits Limits,
    IReadOnlyList<Step> Steps)
        Step?       FindStep(string id)
        int         IndexOf(string id)         // file order, used for "forward only"
        InputSpec?  FindInput(string name)

record InputSpec(string Name, string? Default, Loc Loc)     // Default null => required
record EnvEntry(string Name, string Value, Loc Loc)          // literal text, one line
record ModelOptions(int? NumCtx, double? Temperature, int? NumPredict, bool? Think)
        ModelOptions Over(ModelOptions baseline)             // this wins where set
record Limits(int Steps, int Tokens, int Seconds)
        // defaults 50 / 200,000 / 1,800; caps 200 / 10,000,000 / 86,400

// ---- steps: one record per kind, a shared base ----
record StepCommon(string Id, Loc Loc, string? Goto, string? OnFail)
abstract record Step(StepCommon Common)
        string Id, Loc Loc, string? Goto, string? OnFail     // from Common
        abstract string Kind                                 // "generate", ...

record GenerateStep(Common, Instruction Instruction, IReadOnlyList<NamedBinding> Context,
                    string? Model, ModelOptions Options,
                    string? Fills, Check? Check, OutputExtract Extract)       : Step
record ToolStep    (Common, string Tool, IReadOnlyList<NamedBinding> Args,
                    Binding? Stdin, IReadOnlyList<EnvEntry> Env)             : Step
record ChooseStep  (Common, Instruction Instruction, IReadOnlyList<NamedBinding> Context,
                    string? Model, ModelOptions Options,
                    IReadOnlyList<Choice> Choices, string Default)           : Step
record BranchStep  (Common, Binding Value, IReadOnlyList<BranchCase> Cases,
                    RouteTarget Default)                                     : Step
record RecipeStep  (Common, string Recipe, IReadOnlyList<NamedBinding> Inputs) : Step
record ForeachStep (Common, Binding Items, string Recipe, IReadOnlyList<NamedBinding> Inputs,
                    int MaxItems, ItemFailure OnItemFail)                    : Step
record ExitStep    (Common, ExitStatus Status, string? Message, Binding? Output) : Step

enum OutputExtract { None, CodeBlock }
enum ItemFailure   { Stop, Continue }
enum ExitStatus    { Success, Failure }

record Instruction(string? Text, RootedPath? File)          // exactly one set
record NamedBinding(string Name, Binding Binding)           // context items keep their order

record Check(string Tool, IReadOnlyList<NamedBinding> Args, Binding? Stdin,
             Repair Repair, Loc Loc)
record Repair(int Attempts, Instruction? Instruction)       // Attempts 0..3

record Choice(string Key, string When, RouteTarget Target, Loc Loc)
record BranchCase(string Value, RouteTarget Target, Loc Loc)
abstract record RouteTarget(Loc Loc)                        // shared by choose and branch
record GotoTarget(string StepId, Loc Loc)                                   : RouteTarget
record RecipeTarget(string Recipe, IReadOnlyList<NamedBinding> Inputs, Loc Loc) : RouteTarget

// ---- bindings (12-references.md) ----
record BindingOptions(int? MaxChars, CutFrom CutFrom, FitPolicy Fit)
enum   CutFrom   { End, Start, Middle }
enum   FitPolicy { Keep, Drop, Squeeze, Cut, Summarize }

abstract record Binding(BindingOptions Options, Loc Loc)
record RefBinding  (Reference Ref)                          : Binding
record ValueBinding(string Text)                            : Binding
record FileBinding (RootedPath Path)                        : Binding
record EnvBinding  (string Name)                            : Binding
record ReadBinding (IReadOnlyList<string> Patterns, int K)  : Binding   // K default 5, cap 50
record FindBinding (RootedPath Directory, Binding Query, int K) : Binding  // K default 3, cap 50

record Reference(string Root, IReadOnlyList<string> Fields)
        ReferenceKind Kind      // Input | Run | Item | Step, from Root
        string Name             // for input and run: the name after the dot
        override string ToString()   // "plan.name"
```

## Pseudocode

```
RecipeLoader.Parse(text, file):
    problems = []
    doc = YamlSource.Parse(text)          // syntax errors -> problems with line; a BOM is trimmed;
                                          // anchors, aliases, tags, duplicate keys, and more than
                                          // one document are refused
    root = doc as Mapping                 or problem "a recipe is a mapping with recipe, summary, and steps"
    m = MappingReader(root, context, "the recipe")

    name    = m.RequiredName("recipe")
    if name != file.Stem: m.Problem("recipe", "recipe name '{name}' must match the file name '{file.Stem}'")
    summary = m.RequiredText("summary")   // one line
    inputs  = Common.Inputs(m.OptionalSequence("inputs"))   // scalar => required; mapping => name/default
    model   = m.OptionalText("model")
    options = Common.Options(m.OptionalMapping("options"))  ?? ModelOptions.None
    env     = Common.Env(m.OptionalMapping("env"))          ?? []   // HARNESS_* refused
    limits  = Common.Limits(m.OptionalMapping("limits"))    ?? Limits.Default
    steps   = each of m.OptionalSequence("steps") through ParseStep; missing or empty => problem
    m.RejectUnknownKeys(["recipe", "summary", "inputs", "model", "options", "env", "limits", "steps"])

    duplicate input names, duplicate step ids, and a step id or input named input / run / item
        => problems
    return Loaded(problems has error ? null : new Recipe(...), problems)

ParseStep(node):
    m    = MappingReader(node, context, "a step")
    id   = m.RequiredName("id")
    kind = m.RequiredText("kind")
    common = StepCommon(id, m.Loc, m.OptionalName("goto"), m.OptionalName("on_fail"))
    syntax = StepSyntaxRegistry.Find(kind)
             or problem "unknown kind '{kind}'. Kinds: generate, tool, choose, branch, recipe, foreach, exit"
    step = syntax.Parse(m, common)          // the kind's parser consumes its own keys
    m.RejectUnknownKeys(common keys + syntax.Keys)   // anything left over is a typo, for that kind
    return step
```

### Each step kind parses itself

```
interface IStepSyntax
    string                Kind
    IReadOnlyList<string> Keys             // the kind's own keys, for "did you mean"
    Step?                 Parse(MappingReader m, StepCommon common)

StepSyntaxRegistry.Default = [ GenerateSyntax, ToolSyntax, ChooseSyntax, BranchSyntax,
                               RecipeSyntax, ForeachSyntax, ExitSyntax ]
```

The syntax half of each kind is specified in that kind's spec (41-48). Its executor half lives in
`Harness.Engine`. The record type is the only thing the two halves share.

### `MappingReader` — the one place key handling lives

```
class MappingReader(YamlMappingNode node, ParseContext context, string what)
    Loc Loc                                   // the node's line
    bool     Has(key); YamlNode? Take(key); YamlNode? Required(key)
    string   RequiredName(key)                // [a-z0-9_]+
    string?  OptionalName(key)
    string   RequiredText(key)
    string?  OptionalText(key)
    int?     OptionalInt(key, min, max)       // out of range => problem, never clamped
    double?  OptionalDouble(key, min, max)
    bool?    OptionalBool(key)                // exactly "true" or "false"
    TEnum?   OptionalEnum(key, values)        // the names listed, nothing else
    TimeSpan? OptionalDuration(key, max)      // "60s", "5m"; over the cap => problem
    RootedPath? OptionalPath(key)             // refused when it leaves the root
    YamlMappingNode?  OptionalMapping(key) / RequiredMapping(key)
    YamlSequenceNode? OptionalSequence(key)
    void     Problem(key or node, message)
    void     RejectUnknownKeys(known)         // every key not read => "unknown key 'x' in {what}"
```

Bindings are parsed by `BindingParser` (every binding field is a reference field; see
[12](12-references.md)); inputs, env, options, limits, instructions, and route targets by `Common`.

Scalars are read as the text written. YAML's implicit typing — `yes` becoming `true`, `1.10`
becoming `1.1`, `no` becoming `false` — never applies, because the loader reads text and converts
only where a field is declared numeric or boolean. `enum: [no, yes]` means the strings `no` and
`yes`.

### Bindings

```
BindingParser.Parse(node, label, allowFit):
    if node is Scalar: RefBinding(Reference.Parse(text))
                       or problem "... To pass the literal text, write: {field}: {value: text}"
    if node is Mapping:
        exactly one of from / value / file / env / read / find, else problem
        max_chars 1..1,000,000; cut_from end|start|middle; fit keep|drop|squeeze|cut|summarize
        fit when !allowFit (anything but a context item) => problem
        k only with read (1..50, default 5) or find (1..50, default 3)
        find: a directory path, plus `query` parsed as a binding of its own - a read or a find
              there is a problem ("a query is text, not another search") - see 38-find.md
        file, read: paths relative to the root, refused when they leave it; read also takes globs
        m.RejectUnknownKeys()
    else problem "a binding is a reference or a mapping such as {value: text}"
```

## Errors

Every problem carries file and line. Messages say what to change:

```
recipes/csharp.yaml:14: unknown key 'retries' in a generate step. Did you mean check.repair.attempts?
recipes/csharp.yaml:3:  recipe name 'c_sharp' must match the file name 'csharp'
recipes/build.yaml:9:   limits.steps: 500 is over the cap of 200
```

"Did you mean" suggestions come from a short list of known confusions (`retries`, `prompt`,
`temperature` at step level, `next`, ...), then from edit distance over the known keys; when nothing
is close, the known keys are listed. They are a courtesy and never change behavior.

## Trace

None. Loading happens before a run exists.

## Tests

- Each example in [10-format-recipe.md](10-format-recipe.md) loads with no problems.
- Every unknown key, at the top level and in each kind, is reported with its line.
- `yes`, `no`, `1.10`, and `~` are read as text in text fields.
- Anchors, aliases, duplicate keys, and multiple documents are refused.
- A `file:` path with `..`, an absolute path, or a drive letter is refused.
- A bare string in `args` is a reference; in `env` it is text.
- `limits` over a cap is an error and the value is not changed.
- An `env` entry named `HARNESS_*`, at recipe or step level, is refused ([33](33-env.md)).
