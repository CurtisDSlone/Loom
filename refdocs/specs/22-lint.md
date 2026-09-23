# 22 — Lint

**Project:** `Harness.Recipes`

## Purpose

Checks that need more than one file: that routes, references, tools, and recipe calls all line up.
`harness lint` runs it, and `harness run` runs it for the recipes a run can reach, before the first
step.

## Depends on

- `RecipeCatalog` ([20-recipe-model.md](20-recipe-model.md)), `ToolCatalog` ([21-tools-model.md](21-tools-model.md))
- `IFileReader` for the file-existence rule
- `ContextCheck.EstimateTokens` from `Harness.Core` (4 characters per token), for the size rule

## Provides

```
interface ILintRule
    string Id                                  // "routes-forward"
    IEnumerable<Problem> Check(LintInput input)

record LintInput(RecipeCatalog Recipes, ToolCatalog Tools, string Root, IFileReader Fs,
                 IReadOnlyList<Recipe> Targets)   // the recipes to check: all, or one and its callees

Linter(IReadOnlyList<ILintRule> rules)
    IReadOnlyList<Problem> Run(LintInput input)  // each problem tagged with its rule id, sorted by file and line
    static Linter Default                      // every rule below, in this order
    const  int MaxCallDepth = 4
    static IReadOnlyList<Recipe> ReachableFrom(RecipeCatalog catalog, Recipe start)

RouteGraph.Build(Recipe r) -> RouteGraph       // shared by several rules
    IReadOnlyList<string> Successors(string stepId)
    bool Dominates(string a, string b)         // a runs on every path to b
    bool IsReachable(string stepId)            // from the first step
    static IEnumerable<string> Targets(Recipe r, int index)
    static string? FallThrough(Recipe r, int index)
```

Each rule is a separate unit with its own tests. Adding a rule is one class and one line in
`Linter.Default`.

`RecipeWalk.Bindings` yields a `find` binding's own `query` as a binding in its own right, labelled
`<site>.query`, so every rule that checks references checks queries too without knowing about
nesting ([38](38-find.md)).

## The graph

```
RouteGraph.Build(recipe):
    for each step s at index i:
        exit                   => no successors
        choose                 => each GotoTarget choice, and s.Default
        branch                 => each GotoTarget among the cases and the default
        choose / branch        => also the fall-through (below), but only when one of their
                                  targets is a recipe call: a call continues after the step
        otherwise              => success target: s.Goto ?? steps[i+1] (none if s is last)
        s.OnFail set           => also s.OnFail
    // an unset on_fail ends the run, so it is not an edge; a backward or missing target adds no
    // edge (routes-forward reports it)
    dominators: computed in file order, since every edge points forward
        dom(first)  = {first}
        dom(t)      = {t} ∪ ⋂ dom(p) over predecessors p of t
```

## Rules

| Id | Severity | Finds |
|---|---|---|
| `routes-forward` | error | a `goto`, `on_fail`, choice, or `default` naming a step that does not exist or is not later in the file |
| `refs-resolve` | error | a reference whose root is not a declared input or an **earlier** step; a step reading its own output outside its `check`; `item` outside a `foreach` step's `inputs` |
| `refs-on-path` | warning | a reference to a step that does not dominate the referencing step (skipped on some path) |
| `fields-known` | error | `step.field` where `step` produces text only, or where the field is not one it produces (`fills` → the tool's arg names; `choose` → `choice`, `reason`; `branch` → `value`, `case`; `foreach` → an index, then `item`, `status`, `output`, `message`). A `tool` step whose tool is `output: json` has fields, but their names are not declared, so any field name passes lint and is checked at run time |
| `tools-exist` | error | a `tool` step, `check.tool`, or `fills` naming an undeclared tool |
| `tool-args-match` | error | in a `tool` step or a `check`: an arg the tool does not declare, or a required arg with no default left unsupplied |
| `literal-values-valid` | error | in a `tool` step or a `check`: a `{value: …}` arg that fails its arg's `enum`, `pattern`, or `type` |
| `stdin-matches` | error | stdin given to a tool that does not read it, or a stdin tool given none |
| `recipes-exist` | error | a `recipe` or `foreach` step, choice, or branch target naming a missing recipe (or one that failed to load) |
| `call-inputs-match` | error | a call mapping an input the child does not declare, or leaving a required child input with no mapping and no same-named parent input |
| `file-at-origin` | error | a call feeding a child input that ends up as a `file_at` path - directly or through further calls - from anything but an input of the caller's own, a pass-through by name, a literal `{value:}` or the child's default. Without it, `inputs: {file: plan}` lets the model choose the file a child reads ([12](12-references.md)) |
| `call-graph` | error | a recipe that can call itself, directly or through others (reported on each recipe in the cycle, or on a checked recipe that calls into a cycle outside the checked set); a static call chain more than 4 calls deep |
| `unreachable` | warning | a step no path reaches |
| `falls-into-failure` | warning | a non-exit step that falls through into a `status: failure` exit (usually a missing `goto`) |
| `choose-way-out` | warning | a `choose` with fewer than 2 choices (error), or none leading to a failure exit — "a closed list forces a pick even when nothing fits" |
| `check-own-output` | warning | a `check.stdin` that does not reference its own step |
| `files-exist` | warning | a `file:` binding, `read:` pattern, `find:` directory, or `instruction_file` that matches nothing (an error at run time) |
| `instruction-size` | warning | an instruction estimated over 2,000 tokens |
| `unused-inputs` | warning | a declared input nothing references (passing it through by name to a called recipe counts as a use) |

`fills` and `check` may be used together: the output is checked as JSON text.

## Online checks

Some things can only be checked against the server. They run with `harness lint --online` and are
not part of `Linter.Default`:

| Id | Severity | Finds |
|---|---|---|
| `models-pulled` | error | a recipe or step `model` the server has not pulled |

They take an `IModelCatalog` (a thin wrapper over `OllamaClient.ListModelsAsync`); `name` and
`name:latest` both count as pulled.

## Errors

The lint's output **is** its problems. The message says what to change:

```
recipes/triage.yaml
    8  warning  choose-way-out  step 'route': no choice leads to a failure exit. A closed list
                                forces a pick even when nothing fits - add a choice such as
                                `none: {when: "none of these fit", goto: unclear}`
```

## Trace

None.

## Tests

One per rule, each with a recipe that triggers it and a recipe that does not. Plus:
- The examples in [10-format-recipe.md](10-format-recipe.md) produce no errors.
- `RouteGraph.Dominates` on a diamond (two routes rejoining) and on a route that skips a step.
- A two-recipe cycle is found on both of its recipes and not on a recipe that only calls into it;
  a chain of five calls is found and a chain of four is not.
