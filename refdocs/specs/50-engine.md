# 50 — Engine: the run loop

**Project:** `Harness.Engine`

## Purpose

Run a recipe: prepare the run, step through it, follow routes, enforce budgets, call child recipes,
and produce a result. The engine holds no domain knowledge; everything a step does lives in its
executor.

## Depends on

- `RecipeCatalog`, `ToolCatalog`, `Linter` ([20](20-recipe-model.md)-[22](22-lint.md))
- `StepExecutors` and `StepEnvironment` ([40](40-step-contract.md))
- `ContextResolver` ([30](30-context.md)), `EnvTable` ([33](33-env.md)),
  `ModelGateway` ([35](35-model-gateway.md)), `ToolGateway` ([36](36-tool-gateway.md))
- `TraceHub` and the sinks it is given ([51](51-trace.md)), `IClock`, `IOsEnvironment`, `IFileReader`

## Provides

```
class RecipeRunner(EngineServices services, StepExecutors? executors = null,
                   ContextResolver? resolver = null)
    const string DefaultWorkspace = "workspace"
    Task<RunResult> RunAsync(RunRequest request, CancellationToken ct)
    static string NewRunId(DateTimeOffset now)          // "20260916-221503-a3f9"

record EngineServices(IFileReader Fs, IOsEnvironment Os, IClock Clock,
                      ITextGenerator Generator, IModelFacts Facts, IToolRunner Runner,
                      IReadOnlyList<ITraceSink> Sinks, ILiveText? Live = null,
                      Action<string>? Notice = null,               // a sink that failed
                      Func<string, IExportFiles>? ExportFiles = null,
                      Action<string>? EnsureDirectory = null)      // tests replace the disk parts

record RunRequest(string Root, string Recipe, IReadOnlyList<string> Words,
                  string? AppendText = null,      // -f: joined to the last input with a blank line
                  string? Workspace = null,       // --ws, relative to the root
                  string? ModelOverride = null, int? NumCtxOverride = null,   // -m, --ctx
                  string? SettingsModel = null, int? SettingsNumCtx = null,   // harness.json / env
                  string SettingsOrigin = "harness.json")

record RunResult(string? RunId, ExitStatus Status, string? Message,
                 StepOutput? Output, IReadOnlyList<Problem> Problems, RunTotals Totals,
                 bool Interrupted = false)
        bool DidNotStart => RunId is null

record RunTotals(int Steps, int ModelCalls, int PromptTokens, int ReplyTokens,
                 int ToolRuns, int Repairs, TimeSpan Elapsed)       // counted by TotalsCounter (51)

class Budget(Limits limits)                          // steps and tokens; time is a deadline token
    void CountStep()               // throws BudgetExceededException("steps")
    void EnsureTokensLeft()        // throws BudgetExceededException("tokens")
    void AddTokens(int n)

class BudgetExceededException(string which, string detail) : Exception
    // message: "budget: {which} - {detail}"

class RecipeState(IReadOnlyDictionary<string, string> inputs, string workspace, string runId)
    : IRunValues
    void Set(string stepId, StepOutput output)

static class InputSplitter
    Result<IReadOnlyDictionary<string, string>> Split(Recipe recipe, IReadOnlyList<string> words,
                                                      string? appendText)
```

## Pseudocode

### Preparing a run

```
RunAsync(req, ct):
    (recipes, loadProblems) = RecipeCatalog.Load(req.Root, fs)
    tools   = ToolLoader.Load(req.Root, fs)
    recipe  = recipes.Find(req.Recipe)
              ?? return NotStarted(its own load problems, or "no recipe '{name}' (known: ...)")
    reachable = Linter.ReachableFrom(recipes, recipe)
    problems  = tool problems + load problems of recipes that `recipe` can call
                // a broken recipe the run never reaches does not stop it
    any error, or tools did not load -> return NotStarted(problems)
    problems += Linter.Default.Run(targets: reachable)
    any error -> return NotStarted(problems)

    inputs = InputSplitter.Split(recipe, req.Words, req.AppendText)
             // every input but the last takes one word, the last takes the rest (plus -f text);
             // defaults fill gaps; a missing required input -> NotStarted("... Usage: harness run ...")
    workspace = RootedPath.Parse(root, req.Workspace ?? "workspace")  -> NotStarted on escape
    create the workspace directory

    runId  = NewRunId(clock.Now)
    hub    = TraceHub([TotalsCounter] + services.Sinks, clock, services.Live, services.Notice)
    budget = Budget(recipe.Limits)                      // the top recipe's limits cover the run
    exportFiles = TempExportFiles(runId)                // Directory.CreateTempSubdirectory
    toolGateway = ToolGateway(tools, resolver, runner, RunExports(), RunPaths(...))
    models = ModelGateway(generator, facts, os, budget, layers: [
                 ModelDefaults(req.ModelOverride, NumCtx: req.NumCtxOverride, "command line"),
                 ModelDefaults(recipe.Model, recipe.Options, "recipe " + recipe.Name),
                 ModelDefaults(req.SettingsModel, NumCtx: req.SettingsNumCtx, req.SettingsOrigin) ])
    env    = EnvTable.Base(os, tools.EnvAllow).With("recipe " + recipe.Name, recipe.Env)

    root.Emit(RunStarted(runId, recipe.Name, inputs: names and sizes, root, workspace))
    each lint warning -> root.Emit(EngineNotice(warning))
    deadline = a CancellationTokenSource for recipe.Limits.Seconds, linked with ct

    try:   r = await RunRecipeAsync(recipe, inputs, env, models, root.Enter(recipe.Name), depth 0)
    catch BudgetExceededException b:           r = Failure(b.Message)    // "budget: tokens - ..."
    catch OperationCanceledException when ct was cancelled:
                                               r = Failure("interrupted"); interrupted = true
    catch OperationCanceledException when the deadline fired:
                                               r = Failure("budget: time - the run reached its limit of {n}s")
    catch Exception e:                         root.Emit(RunCrashed(e)); r = Failure("internal error: " + e.Message)
    finally: delete the export files

    root.Emit(RunFinished(r.Status, r.Message, totals))
    return RunResult(runId, r.Status, r.Message, r.Output, problems (warnings), totals, interrupted)
```

### The loop

```
RunRecipeAsync(recipe, inputs, env, models, scope, depth, ct):
    state = RecipeState(inputs, workspace, runId)
    scope.Emit(RecipeEntered(recipe.Name, input names and sizes))
    i = 0
    while i < recipe.Steps.Count:
        step = recipe.Steps[i]
        ct.ThrowIfCancellationRequested()
        budget.CountStep()

        stepTrace = scope.ForStep(step.Id)
        stepEnv = StepEnvironment(recipe,
                     Scope: ResolveScope(state, EnvView(env, exports, reserved), fs, stepTrace, root),
                     env, resolver, models, toolGateway,
                     Calls: Caller(depth),               // CallAsync is specified in 45
                     stepTrace)

        stepTrace.Emit(StepStarted(step.Id, step.Kind))
        try:
            result = await executors.For(step).RunAsync(step, stepEnv, ct)
        catch ContextException or ModelCallException or ToolCallException e:
            result = Failed(e.Message)
        // BudgetExceededException and cancellation are not caught here: they end the run

        switch result:
            Succeeded(output, routeTo):
                state.Set(step.Id, output)
                next = routeTo ?? step.Goto                       // null => fall through
                emit StepFinished("succeeded", next ?? the next step's id)
            Failed(message, output):
                if output is not null: state.Set(step.Id, output)
                if step.OnFail is null:
                    emit StepFinished("failed", message)
                    return exit(Failure, $"step '{step.Id}': {message}", output)
                next = step.OnFail
                emit StepFinished("failed", next, message)
            Exited(status, message, output):
                emit StepFinished("exited", message, status)
                return exit(status, message, output)

        if next is null: i = i + 1
        else:
            j = recipe.IndexOf(next)
            j <= i -> throw InvalidOperationException     // lint guarantees forward routes: a bug
            i = j

    return exit(Success, null, state.MostRecentOutput())         // ran off the end

    exit(status, message, output):
        scope.Emit(RecipeExited(recipe.Name, status, message))
        return RecipeCallResult(status, message, output)
```

## Guarantees

- **Every run ends.** Routes only go forward and the step count is budgeted, so there is no way to
  loop. Repair is bounded inside a step, and time is bounded by the deadline.
- **One place routes.** Executors report what happened; only this loop moves the cursor.
- **Failures are local by default.** A step failure goes to `on_fail` if the recipe gave one;
  otherwise the recipe fails with the step named. Budget and interruption end the whole run,
  whatever the nesting.
- **Nothing is retried implicitly.** The only retry is a check's repair, with a declared count.

## Errors

Load and lint problems stop the run before it starts: `RunId` is null, nothing is traced, and the
CLI prints the problems. Everything after that becomes the run's status and message, and is in the
trace.

## Trace

`run.started`, `engine.notice` (lint warnings), `recipe.entered`, `step.started`, `step.finished`,
`recipe.exited`, `run.finished`, and `run.crashed` on a bug. `run.finished` carries `RunTotals`.

## Tests

With fake executors, or scripted models and tools:
- Fall-through, `goto`, `on_fail`, and `RouteTo` each move the cursor correctly.
- A failure with no `on_fail` ends the recipe naming the step.
- `Exited` ends immediately; running off the end succeeds with the most recent output.
- The step budget stops a run at exactly the limit; the time budget cancels a slow run.
- Ctrl+C (a cancelled token) ends with "interrupted".
- A child recipe's failure surfaces as the calling step's failure.
- Input splitting: one input takes everything; two inputs split at the first word; `-f` text joins
  the last input.
