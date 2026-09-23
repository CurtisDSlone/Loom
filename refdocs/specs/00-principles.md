# 00 — Principles

The rules every unit follows. A spec that breaks one says so and says why.

## Every spec has the same sections

```
Purpose        one or two sentences
Depends on     units and interfaces it uses — nothing else
Provides       the interface other units may use
Pseudocode     the behavior
Errors         how it fails, and what the operator sees
Trace          events it emits (or "none")
Tests          what proves it works, with no model and no network
```

Two units that need each other are one unit, or a missing interface.

## 1. One job per unit

If describing a unit needs "and", it is probably two. `Context` resolves bindings; it does not
format them. `Prompt` formats them; it does not fetch them.

## 2. Dependencies point inward, and only through interfaces

A unit names the interfaces it consumes. It never reaches into another unit's types beyond those.
The graph in [README.md](README.md) has no cycles and no upward edges, and the code must match it.

## 3. Pure logic, I/O at the edges

Anything that touches the disk, a process, the network, or the clock sits behind an interface:

```
interface IFileReader     { Result<string> ReadText(RootedPath path) }
interface IToolRunner     { Task<ToolResult> RunAsync(ToolInvocation inv, CancellationToken ct) }
interface ITextGenerator  { /* exists in Harness.Core */ }
interface ITraceSink      { void Emit(TraceRecord record) }
interface IClock          { DateTimeOffset Now; }
```

Everything else is a function of its inputs. That is what lets every unit be tested with no model,
no files, and no processes: pass fakes.

## 4. Closed sets, registered by hand

Step kinds and binding sources are closed sets. Each member is its own unit, and a registry lists
them explicitly:

```
StepSyntaxRegistry.Default = [ GenerateSyntax, ToolSyntax, ChooseSyntax, BranchSyntax,      // Recipes
                               RecipeSyntax, ForeachSyntax, ExitSyntax ]
StepExecutors.Default      = [ GenerateExecutor, ToolExecutor, ChooseExecutor, BranchExecutor, // Engine
                               RecipeExecutor, ForeachExecutor, ExitExecutor ]
ContextResolver.Default    = [ RefSource, ValueSource, FileSource, EnvSource, ReadSource ]
```

Adding a step kind means one record, a syntax class and an executor, and a line in each registry;
adding a binding source is one class and one line. Nothing else changes. No reflection and no
assembly scanning: the CLI ships as a NativeAOT binary, where neither survives trimming.

## 5. Errors are values with a location

Loading and linting never throw at the operator. They return a list of problems, each with a file,
a line, and a message that says what to change:

```
record Problem(string File, int Line, string Message, Severity Severity, string? Rule = null)
enum   Severity { Error, Warning }
```

Exceptions are for bugs and for genuinely exceptional I/O, and the CLI catches them at the top.

## 6. Unknown keys are rejected; limits are rejected, not clamped

A key the format does not define is an error, not ignored — a typo that silently does nothing is a
recipe that does not do what it says. (Ratchet's engine let an unknown validator predicate pass.
This rule exists because of that.)

A value over a limit is an error, not quietly reduced. An author who writes `attempts: 50`
believes they get 50.

## 7. Nothing is cut without saying so

Any truncation — a binding over `max_chars`, a document dropped for space — leaves a visible
marker in the text the model sees, and a trace event recording what was cut. Text is cut on a
character boundary, never mid-code-point.

## 8. Observability is emitted, never written

Units that make a decision or spend a resource emit a `TraceEvent` through `ITraceSink`. No unit
writes anywhere itself; the trace unit owns the console and the `--trace` file. That keeps every
unit testable by collecting its events in memory.

## 9. Deterministic except for the model

Given the same recipe, tools, runbooks, inputs, and model replies, a run takes the same path and
produces the same tool invocations. The model call is the only nondeterministic step, and the
trace records its output exactly, so a run can be explained after the fact.

## 10. The model proposes values, never actions

The model returns text, JSON matching a schema the engine built, or one key from a list the recipe
wrote. It never names a tool, a step, or a command. Which tool runs, in what order, with which
inserted values, is decided by the recipe and the engine.

## 11. A check that cannot fail is not a check

A check step is the only thing standing between a plausible answer and a wrong one committed, so it
is worth more scepticism than the code it guards.

- **Nothing to check is a failure, not a pass.** A rule that parses out to zero conditions, a
  comparison against an empty expectation, a file with no assertions in it: each returns "no problem
  found" and reads exactly like success. Measured: an example whose checks were lost to a parsing
  slip passed against a program that printed nothing at all. Make the empty case an error.
- **Prove it by breaking it.** A check is only known to work once something that should fail does.
  Feed it the thing that compiles and does nothing, the answer that is right in form and wrong in
  fact. A check tested only on good input is an assumption.
- **A rollback puts back everything it touched.** Restoring the sources is half of it; whatever was
  built from the rejected version is still there afterwards, and the next check reads it as though
  it came from the code now on disk. Undo the derived state too, or say plainly that it is stale.
