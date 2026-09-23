# 45 — Step: `recipe`

## Purpose

Run another recipe as one step, in the same run. Composition without copy-paste: a shared recipe is
written once and called from many.

## Syntax (`Harness.Recipes`)

```
RecipeSyntax : IStepSyntax
    Kind = "recipe"
    Parse(m, common):
        recipe = m.RequiredName("recipe")
        inputs = m.OptionalMapping("inputs", ParseBindings(FieldKind.Reference)) ?? []
        return RecipeStep(common..., recipe, inputs)
```

## Executor (`Harness.Engine`)

```
RecipeExecutor : IStepExecutor
    Handles = typeof(RecipeStep)

    RunAsync(step, env, ct):
        call = await env.Calls.CallAsync(step.Recipe, step.Inputs, env, ct)
        output = call.Output ?? StepOutput("", Json: null)
        return call.Status == Success
            ? Succeeded(output)
            : Failed($"recipe '{step.Recipe}' failed: {call.Message}", output)
```

The executor is thin on purpose: calling is the engine's job ([50](50-engine.md)), because a call
needs the engine's own loop. `choose` uses the same `IRecipeCaller`.

## What a call does

Implemented by the engine as `IRecipeCaller`:

```
CallAsync(name, inputBindings, caller, ct):
    child = catalog.Find(name)                              // lint guarantees it exists
    depth = the caller's call depth + 1                     // the top recipe is depth 0
    depth > 4 -> BudgetExceededException("call depth")      // lint also checks the static depth

    // Inputs: explicit mappings first, then same-named parent inputs, then child defaults.
    values = {}
    for (name, binding) in inputBindings:
        values[name] = caller.Resolver.ResolveValue(binding, "inputs." + name, caller.Scope).Text
    for spec in child.Inputs where name not in values:
        values[spec.Name] = caller.Scope.Values.Input(spec.Name) ?? spec.Default
                            ?? fail "recipe '{name}' needs input '{spec.Name}'"

    env   = caller.Env.With("recipe " + child.Name, child.Env)       // inherit, then add
    trace = caller.Trace.Enter(child.Name)       // "triage/route" -> "triage/route > csharp"
    models = caller.Models.WithRecipeLayer(child.Model, child.Options, "recipe " + child.Name)

    return await engine.RunRecipeAsync(child, values, env, models, trace, depth, ct)
           // same run: same budget, same exports, same trace
```

### What a child shares and what it does not

| Shared with the parent | Separate |
|---|---|
| The run id and workspace | Its own step outputs — it cannot see the parent's steps |
| The budget (steps, tokens, time) | Its own inputs, from the call's mapping |
| Exports — in both directions | Its own `recipe env` layer, on top of the parent's |
| The env table as the parent had it | Its own model defaults, on top of the parent's |
| The trace, under a nested scope | |

A child sees only its inputs, not the parent's step outputs. The parent passes what the child needs,
explicitly, which keeps each recipe readable on its own.

## Output

The child's exit output, including parsed JSON if that output had it.

## Fails when

The child ends in a failure exit, fails at a step with no `on_fail`, or a required input has no
value.

## Trace

The child's events carry a nested scope:

```
{ "event": "step.started", "step": "code", "kind": "generate",
  "scope": "triage/route > csharp/code", "depth": 2 }
```

plus `recipe.entered` and `recipe.exited` around the child, with the input names and sizes and the
exit status.

## Tests

With a fake engine behind `IRecipeCaller`:
- Explicit input mappings win; same-named parent inputs fill the rest; child defaults after that.
- A missing required input fails with the child's name and the input's name.
- An export made in the child is visible to the parent's next tool step.
- Depth 5 is refused.
