# 36 — Tool gateway

**Project:** `Harness.Engine`

## Purpose

The one way a step runs a tool. It resolves the step's argument bindings, validates the values,
builds argv, assembles the environment, runs the process, applies exports, and records it all.
Used by the `tool` step and by `check`.

## Depends on

- `ToolCatalog` ([21](21-tools-model.md))
- `ContextResolver` ([30](30-context.md))
- `EnvTable`, `ExportFile`, `IRunExports`, `IExportFiles` ([33](33-env.md))
- `ArgValidator`, `ArgvBuilder`, `IToolRunner` ([34](34-tool-runner.md))
- `TraceScope`

## Provides

```
class ToolGateway(ToolCatalog tools, ContextResolver resolver, IToolRunner runner,
                  IRunExports exports, RunPaths paths)
    ToolCatalog Tools
    Task<ToolRun> RunAsync(ToolCall call, TraceScope trace, CancellationToken ct)

record RunPaths(string Root, string Workspace, string WorkspaceRelative, string RunId,
                IExportFiles Exports)
        ReservedVars Reserved(string exportFile)

record ToolCall(string StepId, string ToolName,
                IReadOnlyList<NamedBinding> Args, Binding? Stdin,
                IReadOnlyList<EnvEntry> StepEnv,
                EnvTable Env,                    // the scope's table, before exports and step env
                ResolveScope Scope)

record ToolRun(ToolResult Result, IReadOnlyList<string> Exported, bool Applied,
               string? ExportError = null)       // the tool succeeded but wrote a malformed file
        bool Ok => Result.Ok && ExportError is null

class ToolCallException(string message) : Exception     // failed before a process started
```

## Pseudocode

```
RunAsync(call, trace, ct):
    tool = tools.Find(call.ToolName)
           ?? throw ToolCallException("no tool '{name}' in tools.yaml")    // lint prevents this

    given = {}
    for (name, binding) in call.Args:
        given[name] = resolver.ResolveValue(binding, "args." + name, call.Scope).Text
    stdin = call.Stdin is null ? null
          : resolver.ResolveValue(call.Stdin, "stdin", call.Scope).Text

    values = ArgValidator.Validate(tool, given)     // ArgumentRejectedException -> ToolCallException
    argv   = ArgvBuilder.Build(tool, values)

    exportFile = paths.Exports.Create()             // a fresh empty file in the run's temp directory
    env = call.Env
          .With("exports", exports.Entries)
          .With("step", call.StepEnv)
    materialized = env.Materialize(paths.Reserved(exportFile))

    result = await runner.RunAsync(
        ToolInvocation(tool.Name, argv, stdin, materialized, paths.Root, tool.Timeout), ct)
        // ToolStartException -> ToolCallException("tool '{name}': {message}")

    bytes = paths.Exports.Read(exportFile)
    if result.Ok and bytes are not empty:
        parsed = ExportFile.Parse(bytes)
        error  -> emit tool.ran (names found, applied: false)
                  return ToolRun(result, names, false,
                                 ExportError: "tool '{name}' wrote a malformed HARNESS_ENV: {error}")
        exports.Add(parsed); exported = their names; applied = true
    else if bytes are not empty:
        exported = names found in the file, recorded but not applied

    trace.Emit(ToolRan(tool, argv, stdin?.Length, env.Names(), result, exported, applied))
    if applied and exported is not empty: trace.Emit(EnvExported(call.StepId, exported))
    return ToolRun(result, exported, applied)
```

The layer order here must match [33-env.md](33-env.md): the scope's table already holds the platform
base, `env_allow`, and every recipe on the stack; exports and step env are added on top; reserved
variables are applied last and cannot be overridden.

## Errors

`ToolCallException` for anything that stops the process from starting: an unresolved binding (a
`ContextException`, which also fails the step), a value that fails validation, or a program that
cannot be found or started. A tool that runs and fails is **not** an exception: it returns
`Ok == false`, and the caller decides what that means (a failed `tool` step, or a failed check that
triggers repair). A malformed export file from a tool that succeeded is `ExportError`: the step
fails with it, keeping the tool's output, and nothing is applied.

## Trace

`tool.ran` (see [34](34-tool-runner.md)), with `exported` and `applied`; `env.exported` when names
were applied; and the `context.bound` events for each argument and stdin, emitted by the resolver.

## Tests

With `FakeToolRunner` and in-memory files:
- Arguments resolve from references, literals, and env.
- A failed validation throws before the runner is called.
- The runner receives reserved variables that a step env tried to override, unchanged.
- An export from a successful run is visible to the next call; from a failed run it is not.
- A malformed export file makes the run not `Ok`, keeps the tool's output, and applies nothing.
