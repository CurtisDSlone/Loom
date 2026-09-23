# 48 — Step: `branch`

## Purpose

Route on a value, with no model: the resolved value is compared with a list of cases the recipe
wrote, and the first match decides where the run goes.

## Format

```yaml
- id: route
  kind: branch
  value: plan.template            # binding (reference field)
  cases:                          # value -> target. Order kept; first match wins
    console: build_console        #   shorthand: goto a step
    library: {goto: build_lib}
    web:     {recipe: web_project, inputs: {name: plan.name}}
  default: unsupported            # required. A step id, or {recipe: ..., inputs: ...}
```

Case keys are literal text (quote them when they look like numbers or booleans). The resolved value
is compared after trimming surrounding whitespace, and the comparison is exact and case-sensitive.

## Syntax (`Harness.Recipes`)

```
BranchSyntax : IStepSyntax
    Kind = "branch"
    value   = m.RequiredBinding("value", Reference)
    cases   = m.RequiredMapping("cases", ParseTargets)      // at least one
    default = ParseTarget(m.Required("default"))
    // a scalar target is a goto; a mapping has exactly one of goto / recipe (+ inputs)
```

## Executor (`Harness.Engine`)

```
BranchExecutor.RunAsync(step, env, ct):
    value = env.Resolver.ResolveValue(step.Value, "value", env.Scope).Text.Trim()
    // a value that cannot resolve fails the step - routing on a missing value is refused
    (key, target) = first case whose key == value, else (null, step.Default)
    output = StepOutput(key ?? value, Json: {"value": value, "case": key})
    emit branch.taken(value, key, defaulted: key is null, route: "{step}" or "recipe {name}")

    GotoTarget(t)        -> Succeeded(output, RouteTo: t)
    RecipeTarget(r, ins) -> call = await env.Calls.CallAsync(r, ins, env, ct)
                            success -> Succeeded(output with call's text)
                            failure -> Failed("recipe '{r}' failed: ...", output)
```

A recipe target continues after the step (or at its `goto`), as in `choose`.

## Output

`route.value` (the trimmed value), `route.case` (the matched key, or null for the default).

## Trace

```
{ "event": "branch.taken", "step": "route", "value": "console", "case": "console", "defaulted": false,
  "route": "build_console" }
```

## Tests

- Exact match routes to its target; whitespace around the value is ignored; case is not.
- No match takes the default.
- An unresolvable value fails the step.
- A recipe target calls the child; its failure fails the step.
