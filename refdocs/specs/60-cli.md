# 60 — CLI

**Project:** `Harness.Cli`

## Purpose

The operator's interface. New verbs are ordinary `ICommand`s registered in `CommandRegistry`, as
today; the existing `ask`, `chat`, `models`, `ps`, `config`, and `selftest` stay.

## Depends on

- `RecipeRunner`, `EngineServices`, `RunRequest`, `RunResult` ([50](50-engine.md))
- `RecipeCatalog`, `ToolCatalog`, `Linter` ([20](20-recipe-model.md)-[22](22-lint.md))
- `TraceReader`, `TraceRenderer`, `ConsoleSink`, `JsonlFileSink`, `TraceStats` ([51](51-trace.md))
- The existing `CommandContext`, `ConsoleOutput`, `Interrupts`

## New verbs

```
harness run <recipe> [words...] [-f <file>|-f -] [-m <model>] [--ctx <n>]
                                [--root <dir>] [--ws <path>] [--trace <file>]
                                [--quiet | --verbose]
harness lint [<recipe>] [--online] [--root <dir>]
harness recipes [--root <dir>]
harness tools   [--root <dir>]
harness trace <file> [--step <id>] [-v]
harness stats <trace file | folder | pattern>...
harness index [<directory>...] [--force]
```

The root is `--root`, else `HARNESS_ROOT`, else the nearest directory at or above the current one
with `recipes/` and `tools/tools.yaml` ([13](13-layout.md)). `trace` and `stats` need no root.

### `run`

```
RunCommand.RunAsync(context):
    root   = context.RequireRoot()                             // 13-layout; none -> exit 2
    recipe = the first word; words = the rest
    text   = -f given ? the file's text, or stdin with -f - : null   // trailing newlines trimmed;
             // stdin is read as UTF-8 unless a byte-order mark says otherwise, and the mark is
             // dropped (Windows PowerShell puts one in front of piped text)
    sinks  = [ConsoleSink(stderr, verbosity)] + (--trace ? [JsonlFileSink(file)] : [])
    result = await new RecipeRunner(services).RunAsync(
                 RunRequest(root, recipe, words, AppendText: text, Workspace: --ws,
                            context.ModelOverride, context.NumCtxOverride,
                            settings.Model, settings.NumCtx, settings origin), Ctrl+C token)

    did not start: print the problems, grouped by file, to stderr; exit 2
    --trace:       print "trace: {full path}" to stderr
    interrupted:   exit 130
    success:       print result.Output.Text to stdout (with a final newline), and a message, if
                   any, to stderr; exit 0
    failure:       print "error: {message}" to stderr; exit 1
```

| Exit code | Meaning |
|---|---|
| 0 | the run ended in a success exit |
| 1 | the run ended in a failure exit, or failed at a step |
| 2 | usage error, or the recipe or tools have errors (nothing ran) |
| 130 | interrupted |

`-m` and `--ctx` apply to every step that does not name its own model or settings
([10](10-format-recipe.md)). When `harness.json` carries a `models` array, `-m <name>` — and a
recipe's or step's `model:` — names a profile, and the gateway routes the call to that profile's
provider (Ollama or an OpenAI-compatible endpoint); `harness config show` lists the profiles, and
[35](35-model-gateway.md) has the routing. A name with no profile is a bare Ollama model.

Ctrl+C cancels the run: the current model call stops, running tool processes are killed with their
children, and the trace records the interruption.

### `lint`

Loads every recipe and the tools, runs `Linter.Default` over every recipe — or, with a name, over
that recipe and every recipe it can call — plus the online rules with `--online`, and prints
problems grouped by file. Exit 0 with no errors, 2 otherwise. Warnings never change the exit code.
With no problems it prints `N recipe(s), M tool(s): no problems`.

```
recipes/triage.yaml
     8  warning  choose-way-out  step 'route': no choice leads to a failure exit ...
tools/tools.yaml
    31  error    tool 'run_any': `bash` could run a value as code or as a program ...

1 error, 1 warning
```

### `recipes` and `tools`

```
RECIPE        INPUTS         SUMMARY
csharp        task           Generate C# 5 for a task, compile it with csc, repair once.

TOOL           ARGS                        STDIN  OUTPUT  SUMMARY
csc_check      -                           yes    text    Compile a C# 5 compilation unit...
new_project    name, template(3)           no     text    Create a new C# project in the workspace.
```

### `trace`

Renders a file written by `run --trace`: the step lines as the console showed them, plus the context
and fit details. `-v` adds every prompt and tool command line. `--step code` prints only the records
of steps named `code` (in any recipe) with their full System and Input text, every reply, and any
thinking; no such step is exit 1.

### `stats`

Totals across saved runs ([51](51-trace.md)): outcomes, a table per step (runs, failures, time,
model calls, prompt and reply sizes, window use), check pass rates, choice and case distributions,
retrieval (which runbooks `find` put in the window), `foreach` items, tools, window pressure, and
the most common failure messages.

Each argument is a trace file, a folder (its `*.jsonl` files), or a file pattern such as
`traces\csharp-*.jsonl` (expanded by `harness`, since PowerShell and cmd pass it through). A file
that cannot be read is skipped with a message. Exit 0 when everything was read; 1 when something
was missing or skipped (the totals of what was read are still printed), or when nothing was read;
2 for a usage error.

```
3 runs: 1 failure, 2 success · 6 steps · 5 model calls · 600 tokens (500 in, 100 out) · ...

STEP           KIND      RUNS  FAILED  AVG TIME  CALLS  AVG IN  MAX IN  AVG OUT  WINDOW  USE AVG  USE MAX
csharp/code    generate     3       1      9.4s      5     100     100       20   4,000       3%       3%
csharp/done    exit         2       0      0.0s      0       -       -        -       -        -        -

checks
  csharp/code  csc_check: 3 checked · first try 1 (33%) · after repair 1 · never passed 1 · 1.7 attempts per run
```

### `index`

Builds the search index for a corpus ([39](39-index.md)). With no directory named, it indexes every
directory a `find` binding names, across the recipes that load - the list the recipes already hold.
`--force` rebuilds one that is already up to date. Prints a line per corpus:

```
kb/win32: 16,819 documents, 118,977 words, 18.5 MB in 2.1s
kb/errors: 2,539 documents, 10,652 words, 1.4 MB in 0.2s
kb/cppref: up to date (6,640 documents)
```

"up to date" is the common case: the stamp says the corpus has not changed since the index was built
([39](39-index.md)), so nothing is read. Documents that cannot be read are skipped, and how many were
skipped goes to stderr.

Exit 0 when every corpus was indexed, 1 when one could not be (no documents, unwritable index, or
nothing to index and no directory named), 2 for a path that leaves the root.

## Chat

`harness chat` gains `/compact`: the model summarizes the conversation so far, and the summary
replaces the history. The estimated size before and after is printed.

## Tests

The verbs are thin wiring over units that have their own tests: input splitting and `-f` joining
([50](50-engine.md)), rendering and totals ([51](51-trace.md)), lint ([22](22-lint.md)). There is no
CLI test project; `harness selftest` checks the registry, and the verbs were checked by hand
against the real model:

- `run` exit codes 0, 1, 2, and 130, with the result alone on stdout ([70](70-port-csharp.md)).
- `run -f file` appends the file text to the last input; `-f -` reads stdin.
- `lint` exit codes: warnings only → 0; any error → 2.
- `trace` renders a recorded file; `--step` prints the prompts.
- `stats` totals the milestone traces; a missing path is exit 1.
- `index` builds every corpus the recipes name, and `find` uses what it built.
