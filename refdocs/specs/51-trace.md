# 51 — Trace: observing a run

**Project:** `Harness.Engine`

## Purpose

Show every decision and every resource a run spends, so the operator can see how context was
managed and what the model did at each step — live, in a file when asked for, and totalled across
saved runs.

Every other unit **emits** events; this unit is the only one that writes them anywhere.

There is no run directory and no run history. A run is watched as it happens (stderr), and a run
worth measuring is saved with `--trace <file>`.

## What it has to answer

| Question | From |
|---|---|
| What filled each step's window, and how big was each piece? | `context.bound` |
| Did it fit, and what was changed to make it fit? | `fit.planned`, `fit.summarized` |
| Was anything cut, by me or by the server? | `context.bound.truncated`, `model.replied.promptCut` |
| Exactly what did the model see? | `prompt.assembled` |
| Which model and settings, and why that model? | `model.called.modelFrom`, `windowFrom` |
| What did it produce, how fast, and did it stop early? | `model.replied` |
| What did it decide? | `choice.made`, `branch.taken`, the `fills` reply, the `argv` in `tool.ran` |
| Which runbook did it search out, and what did that score? | `find.ranked` |
| Did the output pass, and did repair help? | `check.result`, `repair.started` |
| What ran, with which environment names, and what came back? | `tool.ran`, `env.exported` |
| Where did the run go and why did it stop? | `step.finished`, `run.finished` |
| Across runs: how often does repair help, what does the router pick, how full are the windows? | `harness stats` over trace files |

## Depends on

- `IClock`, the console, and the file named by `--trace` — this unit only.

## Provides

```
abstract record TraceEvent                     // one record type per event name
    string Name                                // "model.replied"
    void   Write(JsonObject fields)            // its fields, for the JSONL sink

record TraceRecord(int Seq, DateTimeOffset At, string Scope, int Depth, TraceEvent Event)
    JsonObject ToJson()                        // seq, at, scope, depth, event, then the fields
    static string Serialize(JsonNode node)     // compact, no \u escapes for readable text

interface ITraceSink
    void Emit(TraceRecord record)

interface ILiveText                            // streamed text: thinking, and replies with --verbose
    void Thinking(string scope, string delta)
    void Reply(string scope, string delta)
    void EndBlock(string scope)                // the stream ended; the next line starts fresh

class TraceHub(IEnumerable<ITraceSink> sinks, IClock clock, ILiveText? live, Action<string>? onSinkFailure)
    TraceScope Root                            // stamps seq and time; a failing sink is removed

class TraceScope                               // what units hold
    void       Emit(TraceEvent e)
    TraceScope Enter(string recipe)            // nested: "triage/route > csharp"
    TraceScope ForStep(string stepId)          // "csharp/code"
    string Scope; int Depth; ILiveText Live
    static TraceScope Null                     // discards everything

class JsonlFileSink(string path) : ITraceSink  // --trace <file>: one event per line, flushed
class ConsoleSink  : ITraceSink, ILiveText     // live progress on stderr
class MemorySink   : ITraceSink                // tests
class TotalsCounter : ITraceSink               // RunTotals, added to every run by the engine

class TraceRenderer(TextWriter output, Verbosity verbosity, bool color)
    void Render(JsonObject record)             // the same lines live and from a file
static class TerminalText
    string Clean(string text)                  // control and bidi characters made visible

static class TraceReader
    IReadOnlyList<JsonObject> Load(string file)   // a line that is not JSON: InvalidDataException

class TraceStats                               // totals across saved runs (harness stats)
    void Add(IEnumerable<JsonObject> records)  // one file; split into runs at run.started
static class TraceStatsReport
    void Write(TraceStats stats, TextWriter output)
```

## Console progress

`ConsoleSink` writes a line as each step starts, indented lines for context, fitting, model calls,
checks, repairs, and warnings, and a line as the step ends, all to **stderr**:

```
csharp  run 20260916-225541-226e  workspace workspace
  > code  generate
      context  task ~29 · rules ~441
      model    native  755/16,384 ctx · 95 out · 39.6 tok/s · 3.7s
      check    csc_check #1 failed (242 chars)
               snippet.cs(8,36): error CS0246: The type or namespace name 'Invoice' could not be...
               [exit code 1]
      repair   attempt #2
      model    native  1,042/16,384 ctx · 95 out · 38.5 tok/s · 3.8s
      check    csc_check #2 failed (242 chars)
               ...
    failed -> failed  8.5s  check 'csc_check' failed after 2 attempt(s)
  > failed  exit
    exit failure: did not compile after one repair
failure  2 steps · 1 repair · 2 model calls · 1,987 tokens · 2 tool runs · 8.5s
```

A called recipe's lines are indented under the calling step. Thinking text streams to stderr as it
arrives, dimmed and indented. Warnings — a cut prompt, a cut reply, a defaulted choice, a role
token in context, a lint warning — print as they happen. `--quiet` shows only the run line,
warnings, failures, and the final line; `--verbose` also prints each prompt and tool command line,
and streams each reply. Colors follow `NO_COLOR` and whether stderr is a terminal.

## The trace file

`--trace run.jsonl` writes every event as one JSON object per line, text in full:

```
{"seq":7,"at":"2026-09-16T22:15:04.1000000+00:00","scope":"csharp/code","depth":1,
 "event":"prompt.assembled","systemChars":412,"inputChars":6380,"estTokens":1698,...}
```

`harness trace run.jsonl` renders it the way the console would have, and `--step code` prints that
step's full prompts and replies.

## Totals across runs

`harness stats <files | folders | patterns>` reads saved traces and prints:

- runs by outcome (`success`, `failure`, or `unfinished` for a trace with no `run.finished`), steps,
  model calls, tokens in and out, tool runs, repairs, and time;
- a table per step (`recipe/step`, counted under the recipe it belongs to, however it was called):
  runs, failed runs, average time, model calls (summaries apart), average and largest prompt,
  average reply, the window, and window use (prompt + reply over the window) on average and at most;
- per checked step: first-try passes, passes after repair, never passed, attempts per run;
- per `choose` step, how often each choice (or the default) was taken; per `branch` step, each case;
- per step that searches: how many searches, how many found nothing, and which documents `find` put
  in the window, most often first ([38](38-find.md));
- per `foreach` step, items and failed items; per tool, runs, failures, timeouts, average time;
- window pressure: prompts the server cut, replies cut at `num_predict`, contexts that did not fit,
  fit actions and summary calls, values cut to `max_chars`;
- the messages that ended failed runs, most common first.

## Event reference

| Event | Emitted by | Key fields |
|---|---|---|
| `run.started` | engine | runId, recipe, inputs (names and sizes), root, workspace |
| `engine.notice` | engine | message (a lint warning) |
| `recipe.entered` / `recipe.exited` | engine | recipe, inputs / status, message |
| `step.started` / `step.finished` | engine | step, kind / result, next, ms, outputChars, message, status (exits) |
| `context.bound` | context | label, source, originalChars, keptChars, estTokens, truncated |
| `find.ranked` | find | directory, query, documents searched, how many matched, indexed, terms (the words that scored), hits (path, score, included) |
| `fit.planned` | fit | window, windowFrom, reserve, systemTokens, neededTokens, availableTokens, fits, actions |
| `fit.summarized` | fit | name, chars, summaryChars, chunks, droppedChars |
| `prompt.assembled` | prompt | systemChars, inputChars, estTokens, items, tag, system, input |
| `reply.checked` | fills and choose | ok, error |
| `model.called` | model gateway | model, modelFrom, options, window, windowFrom, format, purpose |
| `model.replied` | model gateway | model, promptTokens, estSentTokens, window, promptCut, replyTokens, doneReason, replyCut, tokensPerSecond, ms, evalMs, purpose, text, thinking |
| `model.warning` | model gateway | message (role token in context; think not sent) |
| `check.result` | check-repair | step, tool, attempt, passed, reportChars, report |
| `repair.started` | check-repair | step, nextAttempt |
| `choice.made` | choose | step, choice, reason, offered, defaulted, route |
| `branch.taken` | branch | step, value, case, defaulted, route |
| `foreach.item` | foreach | step, index, count, item (first 200 characters), status |
| `tool.ran` | tool gateway | tool, argv, stdinChars, env names and layers, exitCode, timedOut, ms, stdoutChars, stderrChars, droppedBytes, exported, applied, output |
| `env.exported` | tool gateway | step, names |
| `run.finished` | engine | status, message, totals |
| `run.crashed` | engine | type, message (the exception) |

## Rules

- **Never an environment value.** Names and layers only ([33](33-env.md)).
- **Append-only.** Events are written as they happen and flushed, so an interrupted run still has
  its trace up to the last event.
- **A sink failure never fails the run.** If a sink throws, it is disabled, the console says so once,
  and the run continues. Observability is not allowed to change the outcome.
- **Text from models and tools is cleaned before it reaches a terminal.** Escape sequences could
  move the cursor, rewrite a line, or set the clipboard; control characters are shown as `^[`,
  bidi controls as `?`. The file keeps the text as it was.

## Tests

- `MemorySink` collects events in order with increasing `Seq` and correct nested scopes.
- A throwing sink is disabled and the run continues.
- `JsonlFileSink` writes one valid JSON object per line; `TraceReader.Load` reads it back.
- The console renderer produces the step line from a recorded run; quiet and verbose differ as
  described.
- `TerminalText.Clean` neutralizes escape sequences, OSC 52, carriage returns, and bidi controls.
- `TraceStats` counts repair outcomes, choice and case distributions under the right recipe, window
  use, fit and cut pressure, timeouts, and unfinished runs; the report renders from a trace file.
