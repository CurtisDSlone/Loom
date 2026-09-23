# 34 — Tool runner: argv and processes

**Project:** `Harness.Engine`

## Purpose

Two jobs, kept apart so each is testable alone:

1. **Build** the argv for a tool from its spec and argument values — pure.
2. **Run** a process with that argv, stdin, environment, and timeout — the only unit that starts
   processes.

## Depends on

- `ToolSpec`, `ArgSpec`, `Launch` ([21-tools-model.md](21-tools-model.md))
- `System.Diagnostics.Process` — inside `ProcessToolRunner` only

## Provides

```
static class ArgValidator
    // the values to pass, defaults applied and empty ones removed;
    // throws ArgumentRejectedException naming the argument
    IReadOnlyDictionary<string, string> Validate(ToolSpec tool, IReadOnlyDictionary<string, string> values)

static class ArgvBuilder
    IReadOnlyList<string> Build(ToolSpec tool, IReadOnlyDictionary<string, string> values)

record ToolInvocation(string ToolName, IReadOnlyList<string> Argv, string? Stdin,
                      IReadOnlyDictionary<string, string> Env,
                      string WorkingDirectory, TimeSpan Timeout,
                      ToolEncoding Encoding = Utf8)

record ToolResult(int ExitCode, string Stdout, string Stderr,
                  bool TimedOut, TimeSpan Duration, long DroppedBytes)
        bool   Ok => !TimedOut && ExitCode == 0
        string Output                     // what the step's output becomes; see below

interface IToolRunner
    Task<ToolResult> RunAsync(ToolInvocation invocation, CancellationToken ct)

class ProcessToolRunner : IToolRunner     // the real one
    const int CaptureLimit = 1_000_000    // characters kept per stream
    static string? ResolveProgram(string name, IReadOnlyDictionary<string, string> env)
class ToolStartException : Exception      // the program could not be started at all
class FakeToolRunner    : IToolRunner     // tests: scripted results, records invocations
```

## Validating values

Runs before argv is built, whoever supplied the values — the model through `fills`, a literal, or an
earlier tool's output:

```
Validate(tool, values):
    any key in values not declared: fail "'{k}' is not an argument of tool '{tool}'"
    for arg in tool.Args:
        value = a non-empty given value, else arg.Default
        if value is null or "":
            if arg.MustSupply: fail "tool '{tool}': '{arg.Name}' is required ({description})"
            continue                                      // left out of the result
        contains NUL:                                     fail (Windows ends a command line there)
        ArgRules.Check(arg, value):
            WholeNumber: a canonical integer ("7", "-3"; not "07" or "+3")    else fail
            TrueFalse:   "true" or "false"                                    else fail
            Enum:        one of arg.Enum, byte-exact      else fail "'{v}' is not one of {enum}"
            Pattern:     matches, with `$` as the very end (JSON Schema)      else fail
        result[arg.Name] = value
```

Byte-exact: `"Console"` does not match `console`, and `"console\n"` does not match `console`.
Normalizing would make the accepted set bigger than the one written down.

## Building argv

```
Build(tool, values):                       // values already validated; defaults applied
    CommandLaunch:
        for token in argv:
            concatenate its parts, replacing each placeholder with its value
        // each token stays exactly one argv element, whatever the value contains

    ScriptLaunch(script, interpreter):              // the interpreters table, 11-format-tools.md
        interpreter.Command + [script.Full]
        + for arg in tool.Args (declared order) with a non-empty value:
            powershell style: "-{name}:{value}"; a boolean is "-{name}" when true, nothing when false
            gnu style:        "--{name}={value}"   (booleans too: --name=true)

    empty or absent values are omitted, never passed as "-name:"
    CommandLaunch: a token whose placeholder has no value is left out whole
```

## Running

```
ProcessToolRunner.RunAsync(inv, ct):
    program = ResolveProgram(inv.Argv[0], inv.Env)   // below
              ?? throw ToolStartException("'{name}' was not found on PATH")
    psi = ProcessStartInfo(program)
    psi.ArgumentList.AddRange(inv.Argv[1..])      // never the single Arguments string:
                                                  // .NET quotes each element for the OS
    psi.UseShellExecute = false; psi.CreateNoWindow = true
    psi.WorkingDirectory = inv.WorkingDirectory
    psi.Environment.Clear(); psi.Environment.AddRange(inv.Env)
    psi.RedirectStandardInput/Output/Error = true
    psi.StandardInputEncoding  = UTF-8 WITHOUT a byte-order mark
    psi.StandardOutputEncoding = psi.StandardErrorEncoding =
        inv.Encoding == Utf16 ? UTF-16 little-endian : UTF-8      // the tool declares it (11)

    start the process                             // Win32Exception -> ToolStartException
    put it in a kill-on-close job object (Windows)
    read stdout and stderr concurrently           // a full pipe must never deadlock
        keep the first 1,000,000 characters of each; count the rest, in UTF-8 bytes, in DroppedBytes
    if inv.Stdin is not null: write it
    close stdin                                   // always; a tool waiting on stdin must see EOF

    wait for exit, the timeout, or ct
    on timeout or cancellation:
        kill the ENTIRE process tree              // powershell starts csc; killing only
                                                  // powershell would leave csc running
    close the job (killing anything left); wait up to 5 s more for the pipes to drain
    cancellation (Ctrl+C) -> throw OperationCanceledException
    return ToolResult(exit code, or -1 on timeout, ...)
```

### What the step's output is

```
Output = stdout, trailing whitespace trimmed
       + "\n[stderr]\n" + stderr                      if stderr is not blank
       + "\n[timed out after 60s]"                    if timed out (the time it ran)
         or "\n[exit code 1]"                         if exit code is not 0
       + "\n[... dropped 2,345,678 bytes of output ...]"   if anything was dropped
       (leading newlines trimmed; a leading byte-order mark is dropped, so it cannot sit in front
        of the first line of a check report or a prompt)
```

The bracketed lines are what a repair sees as `check_output`, so they are worded for the model to
read.

## Measured

- Values containing `"`, a trailing `\`, `$(...)`, backticks, `;`, and a leading `-` arrive
  byte-exact through `ArgumentList` and `-name:value` under `-File`, and none is evaluated.
- A `[switch]` binds only in its bare form; `-flag:true` is an error, and a `[bool]` cannot be set
  through `-File`. So a `boolean` argument becomes `-name` when true and nothing when false.
- Windows PowerShell 5.1 writes redirected stdout in code page 437 unless the script sets
  `[Console]::OutputEncoding`; scripts do (see [11](11-format-tools.md)).
- `Kill(entireProcessTree: true)` stops grandchildren, `csc.exe` included. Each tool also runs in a
  Windows job object with kill-on-close, which catches descendants that outlived their parent.
- `ProcessStartInfo` resolves `argv[0]` with the harness's own PATH, so the runner resolves it first,
  on the tool's PATH and PATHEXT: an extensionless name is tried only with PATHEXT extensions
  (Windows cannot run an extensionless file), and a match that is a `.cmd` or `.bat` is refused,
  because cmd.exe would re-parse the arguments.
- Draining stdout and stderr with character-block reads, started before stdin is written, never
  deadlocks (5 MB tested) and keeps line endings exactly; line events do not.

## Errors

A value that fails validation fails the step before any process starts, naming the argument. A
program that cannot start (not found, not executable) fails the step with the OS message. A nonzero
exit or a timeout is not an exception; it is `Ok == false`.

## Trace

`tool.ran`:

```
{ "event": "tool.ran", "tool": "new_project",
  "argv": ["powershell", "...", "-name:Calc", "-template:console"],
  "stdinChars": null, "env": [{"name": "PATH", "layer": "platform"}, ...],
  "exitCode": 0, "timedOut": false, "ms": 812,
  "stdoutChars": 64, "stderrChars": 0, "droppedBytes": 0,
  "exported": ["PROJECT_DIR"], "applied": true, "output": "<text>" }
```

`argv` is recorded in full: in an execution chain, the values in it are the model's decisions.
Environment **values** never are.

## Tests

- `Validate`: each rule, defaults, byte-exact enum, an undeclared value.
- `Build`: command placeholders inside a token; each interpreter's form; an empty optional value is
  omitted.
- `ProcessToolRunner`, against small real scripts: stdin reaches the process and EOF arrives; exit
  codes; stderr capture; a timeout kills a child process; 5 MB of output is capped without hanging.
