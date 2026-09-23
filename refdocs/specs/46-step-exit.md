# 46 — Step: `exit`

## Purpose

End the current recipe, with a status, a message, and an output. In a called recipe, hand those back
to the caller; at the top, they become the run's result.

## Syntax (`Harness.Recipes`)

```
ExitSyntax : IStepSyntax
    Kind = "exit"
    Parse(m, common):
        common.Goto or common.OnFail set -> problem "an exit step has no routes"
        status  = m.OptionalEnum("status", success|failure) ?? Success
        message = m.OptionalText("message")
        output  = m.OptionalBinding("output", FieldKind.Reference)
        return ExitStep(common..., status, message, output)
```

## Executor (`Harness.Engine`)

```
ExitExecutor : IStepExecutor
    Handles = typeof(ExitStep)

    RunAsync(step, env, ct):
        output = step.Output is { } binding
            ? StepOutputOf(env.Resolver.ResolveValue(binding, "output", env.Scope), binding, env)
            : env.Scope.Values.MostRecentOutput()            // the last step that produced one
        return Exited(step.Status, step.Message, output)
```

When `output` references a whole step (`output: plan`), the step's parsed JSON comes along with its
text, so a calling recipe can still use `call.<field>`.

## Reaching the end without an exit

A recipe whose last step succeeds and has no `goto` ends with `Success` and the most recent output,
as if an exit with no keys followed.

## Run result

At the top level, the CLI turns the exit into the process result:

| Status | stdout | stderr | exit code |
|---|---|---|---|
| `success` | the output text | the message, if any | 0 |
| `failure` | nothing | the message | 1 |

## Trace

`step.finished` with `result: "exited"`, the status, and the message.

## Tests

- Default status is success; `output` defaults to the most recent step output.
- `output: plan` carries plan's JSON.
- An exit with `goto` is a load error.
