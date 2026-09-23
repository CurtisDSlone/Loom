# 42 — Check and repair

## Purpose

The Oracle, where a recipe asks for it: after a `generate` attempt, run a tool that judges the
output. Exit code 0 passes. On failure, try again with the failed attempt and the tool's report
added to the context, up to a fixed number of times.

A check is a **tool** in the Oracle role. The same tool could run as an ordinary `tool` step; what
makes it a check is that failure means "the model's output was wrong" and the response is repair.

## Syntax (`Harness.Recipes`)

```
CheckSyntax.Parse(m) -> Check:
    tool   = m.RequiredName("tool")
    args   = m.OptionalMapping("args", ParseBindings(FieldKind.Reference)) ?? []
    stdin  = m.OptionalBinding("stdin", FieldKind.Reference)
    repair = m.OptionalMapping("repair", ParseRepair) ?? Repair(Attempts: 1, Instruction: null)

ParseRepair(r):
    attempts    = r.OptionalInt("attempts", min: 0, max: 3) ?? 1
    instruction = at most one of r.OptionalText("instruction") / r.OptionalPath("instruction_file")
```

A check has no `goto` or `on_fail`: routing belongs to its step.

## Provides

```
static class CheckRepair
    const int ReportCap = 8_000
    Task<StepResult> RunAsync(GenerateStep step, Check check, string stepInstruction,
                              Func<AttemptInput, Task<Attempt>> attempt,
                              StepEnvironment env, CancellationToken ct)

class OverlayValues(IRunValues inner, string stepId, StepOutput output) : IRunValues
    // Output(stepId) returns `output`; everything else asks `inner`.
```

## Pseudocode

```
RunAsync(step, check, stepInstruction, attempt, env, ct):
    input = AttemptInput.First
    last = null
    for n in 1 .. check.Repair.Attempts + 1:
        try: a = await attempt(input)
        catch ContextException or ModelCallException when last is not null:
            // a repair that cannot run (its context no longer fits, the server failed) keeps the
            // attempt before it, so on_fail can still use it
            return Failed("repair attempt {n} could not run: {message}", last)
        previous = last; last = a.Output
        // An attempt that returned exactly what the one before it returned makes the next
        // attempt's context identical to this one's: it is a fixed point, so stop here.
        if previous is not null and a.Output.Text == previous.Text:
            return Failed("repair attempt {n} returned exactly what attempt {n-1} did ...", a.Output)

        // The check reads THIS attempt: `stdin: code` resolves through the overlay.
        scope = env.Scope with { Values = OverlayValues(env.Scope.Values, step.Id, a.Output) }

        if a.Problem is not null:                        // e.g. a fills reply that did not parse
            passed = false; report = a.Problem
        else:
            run = await env.Tools.RunAsync(
                      ToolCall(step.Id, check.Tool, check.Args, check.Stdin,
                               StepEnv: [], env.Env, scope), env.Trace, ct)
            run.ExportError -> return Failed(run.ExportError, a.Output)
            passed = run.Ok; report = run.Result.Output
        // ToolCallException (a binding or validation error) is a recipe bug, not a bad
        // attempt: it propagates and fails the step without further attempts.

        env.Trace.Emit(CheckResult(step.Id, check.Tool, attempt: n, passed,
                                   reportChars: report.Length, report))
        if passed: return Succeeded(a.Output)
        if n == check.Repair.Attempts + 1:
            return Failed($"check '{check.Tool}' failed after {n} attempt(s)", a.Output)

        input = AttemptInput(
            Instruction: RepairInstruction(step, check),
            ExtraItems: [
                Item("previous_attempt", a.Output.Text,  source: $"attempt {n}"),
                Item("check_output",     Cut(report, 8_000), source: $"check {check.Tool}",
                     truncated: when cut, fit: cut) ])
        env.Trace.Emit(RepairStarted(step.Id, nextAttempt: n + 1))

RepairInstruction(step, check):
    base = check.Repair.Instruction (text or file) ?? stepInstruction
    return base.TrimEnd() + "\n\n" + RepairNote

RepairNote = "Your previous attempt is in the `previous_attempt` block. It failed a check; the
              check's report is in the `check_output` block. Return a corrected version that fixes
              what the report describes, in the same output format as before."

PlanFor(plan, attempt):                          // how widely this attempt samples
    if attempt <= 1: return plan                 // the step's own setting
    baseline = plan.Options.Temperature ?? DefaultRepairTemperature   // 0.4
    return plan with Temperature = min(MaxRepairTemperature,          // 0.9
                                       baseline + RepairTemperatureStep * (attempt - 1))  // 0.25
```

## Design choices

- **Only the most recent attempt is shown**, not all of them. The context stays bounded, and the
  model is not asked to reconcile several broken versions. Whether showing more helps is measurable
  from traces.
- **The original context is kept** on every attempt. A repair that loses the task is worse than no
  repair.
- **`attempts: 0`** means check once, no repair: the Oracle as a gate only.
- **The report is capped at 8,000 characters**, with the visible cut marker. Compiler output can be
  enormous; the first errors are the useful ones. If the window is still tight, the report is the
  item fitting may cut (`fit: cut`); the previous attempt is kept whole.
- **The note is engine-authored** and always appended, because it describes blocks the engine
  adds.
- **A repair samples wider than the attempt before it.** The same context at the same temperature
  returns the same text, so a repair that adds only a report can reproduce the very reply that just
  failed - and once it does, the attempt after it has an identical context and is forced. Measured:
  one unit at `temperature: 0.2` returned byte-identical output three times, 1,279 tokens each,
  failing on the same three errors (refdocs/specs/90). Temperature rises by
  `RepairTemperatureStep` per attempt from the step's own, or from `DefaultRepairTemperature` when
  it set none, capped at `MaxRepairTemperature`. Nothing else about the plan changes: same model,
  same window.
- **A repeat ends the loop.** If an attempt's text equals the one before it, the step fails there
  and says so, without running the check again - the check would return the same report, and every
  attempt left would be identical. What has to change then is the input, not the number of tries:
  the runbook, the notes, or the spec.

## Output

The passing attempt's output. On failure, the last attempt's output is kept, so an `on_fail` route
can still show it or bind it.

## Trace

```
{ "event": "check.result", "step": "code", "tool": "csc_check", "attempt": 1,
  "passed": false, "reportChars": 412, "report": "snippet.cs(4,17): error CS1525: ..." }
{ "event": "repair.started", "step": "code", "nextAttempt": 2 }
{ "event": "check.result", "step": "code", "tool": "csc_check", "attempt": 2,
  "passed": true, "reportChars": 22, "report": "OK: compiles under C# 5" }
```

From these a run can show the repair rate per recipe and per model — how often the first attempt
passes, and how often repair rescues it.

## Tests

With a fake attempt function and `FakeToolRunner`:
- Passes first time: one attempt, one check, no repair.
- Fails then passes: the second attempt receives `previous_attempt` and `check_output`.
- Fails every time: `attempts + 1` calls, then `Failed` carrying the last output.
- Each repair is called at a higher temperature than the attempt before it.
- An attempt that repeats the one before it stops the loop: no further model call, no further
  check, and the message names both attempts.
- `stdin: code` delivers the current attempt's text, not the first attempt's.
- A `fills` reply that does not parse counts as a failed attempt and is repaired.
- A binding error in the check fails immediately, with no further attempts.
