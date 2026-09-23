# 43 — Step: `tool`

## Purpose

Run a declared tool with values the recipe names — usually values a `generate` step produced with
`fills`. This is the execution-chain step: the model decided the values earlier; the recipe decides
that this tool runs now.

## Syntax (`Harness.Recipes`)

```
ToolSyntax : IStepSyntax
    Kind = "tool"
    Parse(m, common):
        tool  = m.RequiredName("tool")
        args  = m.OptionalMapping("args", ParseBindings(FieldKind.Reference)) ?? []
        stdin = m.OptionalBinding("stdin", FieldKind.Reference)
        env   = m.OptionalMapping("env", ParseEnvEntries) ?? []     // text; HARNESS_* refused
        return ToolStep(common..., tool, args, stdin, env)
```

## Executor (`Harness.Engine`)

```
ToolExecutor : IStepExecutor
    Handles = typeof(ToolStep)

    RunAsync(step, env, ct):
        tool = env.ToolCatalog.Find(step.Tool)          // lint guarantees it exists
        run = await env.Tools.RunAsync(
                  ToolCall(step.Id, step.Tool, step.Args, step.Stdin, step.Env,
                           env.Env, env.Scope), env.Trace, ct)
        output = StepOutput(run.Result.Output, Json: null)
        if not run.Ok:
            return Failed($"tool '{step.Tool}' {Describe(run.Result)}", output)

        if tool.Output == ToolOutput.Json:                   // declared in tools.yaml
            json = ParseJsonObject(run.Result.Stdout)
                   or return Failed($"tool '{step.Tool}' declares JSON output but printed: ...", output)
            output = output with { Text = stdout trimmed, Json = json }
        return Succeeded(output)

    run.ExportError -> Failed(run.ExportError, output)       // checked before run.Ok
    Describe(result) = result.TimedOut ? $"timed out after {tool.Timeout}s"
                                       : $"exited with code {result.ExitCode}"
```

## Output

The tool's combined output ([34](34-tool-runner.md)). A tool declared with `output: json` must print
exactly one JSON object on stdout (parsed strictly: a repeated key fails), which is parsed so later
steps can use `build.<field>`; its text is then that stdout, trimmed. The shape
is declared rather than guessed: the engine never tries to parse a text tool's output, and the lint
knows which steps have fields.

Structured output is the preferred way for a tool to pass values to later **steps**; exports
([33](33-env.md)) are for values later **tools** need in their environment.

## Fails when

A binding cannot resolve, a value fails validation, the process cannot start, the export file is
malformed, the exit code is not 0, or the tool times out. The failure's output is kept so `on_fail`
can use it.

## Trace

`context.bound` per argument and stdin, then `tool.ran`, both from the gateway.

## Tests

With `FakeToolRunner`:
- Exit 0 succeeds; exit 1 fails with the code in the message; a timeout says so.
- An `output: json` tool's stdout becomes addressable fields; if it prints anything else, the
  step fails. A text tool's JSON-looking stdout is not parsed.
- Step `env` reaches the process; `HARNESS_*` in step env is refused at load.
