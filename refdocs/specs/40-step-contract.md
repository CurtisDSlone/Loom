# 40 — Step contract

**Project:** `Harness.Engine` (executors) and `Harness.Recipes` (syntax)

## Purpose

What every step kind implements, so the engine can run any of them the same way, and a new kind is
two small classes and two registry lines.

## Each kind has two halves

| Half | Project | Job |
|---|---|---|
| **Syntax** — `IStepSyntax` | `Harness.Recipes` | Parse the kind's YAML keys into its record ([20](20-recipe-model.md)) |
| **Executor** — `IStepExecutor` | `Harness.Engine` | Run the record |

The record type is the only thing the two share. The loader never knows how a step runs; the
engine never sees YAML.

## Provides

```
interface IStepExecutor
    Type Handles                                        // e.g. typeof(GenerateStep)
    Task<StepResult> RunAsync(Step step, StepEnvironment env, CancellationToken ct)

StepExecutors.Default = [ GenerateExecutor, ToolExecutor, ChooseExecutor, BranchExecutor,
                          RecipeExecutor, ForeachExecutor, ExitExecutor ]
    IStepExecutor For(Step step)       // by record type; a missing one is a bug

// What a step can use. Nothing else.
record StepEnvironment(
    Recipe          Recipe,        // the recipe this step belongs to
    ResolveScope    Scope,         // values, env reader, files, trace (30)
    EnvTable        Env,           // the scope's env table (33)
    ContextResolver Resolver,      // (30)
    IModelGateway   Models,        // (35)
    ToolGateway     Tools,         // (36)
    IRecipeCaller   Calls,         // runs a child recipe (45, 50)
    TraceScope      Trace)         // (51)
        ToolCatalog ToolCatalog => Tools.Tools     // for fills schemas (32)

interface IRecipeCaller
    Task<RecipeCallResult> CallAsync(string recipe, IReadOnlyList<NamedBinding> inputs,
                                     StepEnvironment caller, CancellationToken ct)
record RecipeCallResult(ExitStatus Status, string? Message, StepOutput? Output)
        bool Succeeded

// What a step hands back.
abstract record StepResult
record Succeeded(StepOutput Output, string? RouteTo = null) : StepResult
        // RouteTo: overrides the step's goto - used by choose and branch, always a declared target
record Failed(string Message, StepOutput? Output = null)    : StepResult
record Exited(ExitStatus Status, string? Message, StepOutput? Output) : StepResult

// Views of run values a step hands to what it calls (30):
class OverlayValues(IRunValues inner, string stepId, StepOutput output)   // a check reads its attempt
class ItemValues(IRunValues inner, string item)                           // foreach: `item`
```

## What the engine does with a result

```
Succeeded(output, routeTo)  -> store output under step.Id
                               next = routeTo ?? step.Goto ?? the next step in the file
Failed(message, output)     -> store output if any
                               next = step.OnFail, or end the recipe as a failure with
                               "step '{id}': {message}"
Exited(status, msg, output) -> end the recipe with that status, message, and output
```

Routing lives in the engine ([50](50-engine.md)), not in executors. An executor returns *what
happened*; only `choose` and `branch` name *where to go*, and only by returning a target the recipe
already declared.

## Rules for executors

- **No I/O except through `StepEnvironment`.** An executor never opens a file, starts a process, or
  calls the model directly. That is what makes every executor testable with fakes.
- **Exceptions from the gateways become `Failed`.** `ContextException`, `ModelCallException`,
  `ToolCallException` → `Failed(message)`. `BudgetExceeded` and cancellation are **not** caught;
  they end the whole run ([50](50-engine.md)).
- **Emit `step.started` and `step.finished` through the trace scope** — the engine does this around
  every executor, so executors do not.
- **Deterministic apart from the model.** Given the same model replies and tool results, an
  executor returns the same result.

## Trace

The engine wraps every step:

```
{ "seq": 3, "scope": "csharp/code", "event": "step.started", "step": "code", "kind": "generate" }
{ "seq": 18, "scope": "csharp/code", "event": "step.finished", "step": "code", "kind": "generate",
  "result": "succeeded", "next": "done", "ms": 9410, "outputChars": 1204, "message": null }
```

`result` is `succeeded`, `failed`, or `exited`; an exit adds `status` (`success` or `failure`).
The trace file also stamps each record with `at` and `depth` ([51](51-trace.md)).

## Tests

- The registries list every kind once, and each record type has exactly one executor.
- The engine's result handling ([50](50-engine.md)) is tested with a fake executor per result type.
