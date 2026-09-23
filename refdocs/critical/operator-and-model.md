# Operator and model

The whole system rests on one sentence:

**The model produces values. The operator decides what happens with them.**

Everything else - the JSON schemas, the argv array, the load-time refusals, the forward-only routes -
is that sentence enforced in one particular place. This page is the organising principle and every
place it is made true, and then the operator-driven half: `harness tool`, `harness ctx`, and why the
harness has no terminal of its own.

## The rule

| The model may produce | It never does |
|---|---|
| Free text (a `generate` step) | Name a tool |
| A JSON object matching a schema built from a tool's declared arguments (`fills`) | Name a step, or take a route the recipe did not write |
| One key from a list the recipe wrote (`choose`) | Choose a file to read or a place to write |
| | Start a process. The engine starts processes, from declarations |

This is rule 10 of `refdocs/specs/00-principles.md`. It is what lets a small local model be pointed
at real files and real processes on this machine without a sandbox: there is no step where the
model's output decides what runs, so there is nothing to escape into.

## Where it is enforced

### `fills`: tool arguments under a schema, checked twice

`fills: <tool>` on a generate step means "write this tool's arguments, and nothing else". The engine
builds a JSON schema from the tool's declaration (`SchemaBuilder.ForTool`,
`engine/src/Harness.Engine/Schema/SchemaBuilder.cs`):

| Declared in `tools.yaml` | In the schema |
|---|---|
| `description` | `description` on the property |
| kind (text, whole number, true/false) | `"type": "string"`, `"integer"` or `"boolean"` |
| `enum: [console, library]` | `enum`, with the values carrying the argument's type |
| `pattern: "^[A-Z][A-Za-z0-9]{0,40}$"` | `pattern` |
| an argument that is required and has no `default` | listed in `required` |
| anything else | nothing: `additionalProperties` is `false` |

The schema is sent as Ollama's `format`, which constrains decoding. Measured: enum, pattern, and
property order are all honored - the model cannot emit a value outside the enum or off the pattern,
because those tokens are not available to it.

Then it is checked again. `ToolGateway.RunAsync` (`engine/src/Harness.Engine/Tools/ToolGateway.cs`)
resolves each argument binding, and before any argv exists calls `ArgValidator.Validate`
(`engine/src/Harness.Engine/Tools/Argv.cs`):

- an argument name the tool does not declare is rejected;
- `default`s are applied to what is missing;
- a required argument with no value is rejected by name, with its description;
- a value containing NUL is rejected - Windows ends a command line at NUL and silently drops every
  later argument;
- `enum` and `pattern` are checked again.

Only then does `ArgvBuilder.Build` run, and only then does the process start.

Twice is not redundant. Constrained decoding is the model's cooperation; the re-check is the
engine's guarantee, and it also covers values that never went near a schema - a literal in the
recipe, an earlier tool's exported value, or what was typed at `harness tool`.

Which tool runs is a separate step, written by hand:

```yaml
  - id: plan
    kind: generate
    instruction: Choose a project name and template for this request.
    fills: new_project              # the model writes {name, template}

  - id: create
    kind: tool
    tool: new_project               # the recipe says which tool, not the model
    args: {name: plan.name, template: plan.template}
```

(`recipes/new_project.yaml`. The step that produces values and the step that spends them are
different steps, and `harness lint` sees both before anything runs.)

### `choose`: keys the recipe wrote

A `choose` step shows the model the keys it may return, as the `- key: when` lines the recipe wrote,
and constrains the reply to a schema with `reason` first and `choice` an enum of those keys
(`SchemaBuilder.ForChoices`). `reason` is first on purpose: the model writes its assessment before
it picks. The reply is re-checked against the same schema (`ReplyChecker.Check`), and a reply that
does not match routes to the step's `default` - which exists for a failed reply, not for "none of
these".

A choice's target is a step id or another recipe. Step ids only go forward: the `routes-forward`
lint rule refuses a backward target (`points backward; routes only go forward`), and `RouteGraph`
only adds an edge when the target is later in the file, so the graph is acyclic and file order is a
topological order.

### argv is always an array, never a shell

No command line is ever assembled by concatenation, and no shell parses one. `ArgvBuilder` produces
a `string[]`; `ProcessToolRunner` starts the process with it. There is no place where quoting could
be got wrong, because there is no quoting.

`tools.yaml` is refused at load if a declaration could let a value become code
(`engine/src/Harness.Recipes/Refusals.cs`):

| Refused | Why |
|---|---|
| a placeholder in the first command token | the program would be chosen by a value |
| a `.cmd` or `.bat` program, or `cmd` | cmd.exe re-parses its arguments, so no value is safe |
| a launcher: `env`, `xargs`, `sudo`, `doas`, `runas`, `start`, `call`, `exec`, `ssh`, `wsl`, `psexec`, `schtasks`, `at`, `nohup`, `time`, `timeout`, `nice`, `rundll32`, `regsvr32`, `forfiles` | it runs whatever follows it as a program |
| an interpreter told to run inline code: `bash -c`, `python -c`/`-m`, `node -e`/`--require`, `perl -e`, `ruby -e`, `php -r`, `lua -e`, `Rscript -e`, `cscript //x`, `mshta`, and the rest | the value would be parsed as code |
| a value where an interpreter expects its script or its own options | it could itself be a code flag, or the script |
| a PowerShell command not ending in `-File` | PowerShell runs the script path as a command and parses the values as code |
| anything but `-NoProfile`, `-NonInteractive`, `-NoLogo`, `-Sta`, `-Mta`, `-ExecutionPolicy <policy>`, `-WindowStyle <style>` before `-File` | measured on 5.1: a bare first argument, or an unrecognized leading switch, drops PowerShell into command mode |
| `{name}` with no `args:` entry, or an `args:` entry no token uses | a placeholder that is not declared, or a declaration that does nothing |

A warning, not a refusal: a whole-token placeholder could be read as an option if its value started
with `-`, unless a literal `--` precedes it or the argument has an `enum` or a `pattern` starting
with `^` (and not `^-`).

The declarations follow through. Every tool in `tools/tools.yaml` that takes a file name patterns it
so it cannot start with a dash or a slash, and cannot contain a quote or a redirection character
even if something downstream did parse it - `disasm`'s `binary` is the shape of it:

```yaml
    pattern: "^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$"
```

Argument form, all measured against PowerShell under `-File`:

| Situation | What the engine does |
|---|---|
| a true/false argument | `true` becomes the bare `-name`; `false` passes nothing. `-name:true` is an error under `-File`, and a `[bool]` parameter cannot be set at all |
| any other value, PowerShell script | `-name:value`, one token |
| any other value, other interpreter | `--name=value` |
| an empty or absent value | not passed. A lone `-name:` binds to the NEXT argument |
| a `command:` token whose placeholder has no value | the whole token is dropped, so `-Path:{path}` never becomes `-Path:` |

### Binding paths are literal, or an input - never a step's output

| Binding | When the path is checked |
|---|---|
| `{file: context/csharp5.md}` | at load: `RootedPath.Parse`, against the root |
| `{file_at: input.notes}` | when the step runs: the same `RootedPath.Parse`, against the same root |
| `{read: [...]}`, `{find: dir, ...}` | at load: the patterns and the directory are written in the recipe |

`file_at` is the one dynamic path, and it takes an input and nothing else. Anything else is refused
at load (`engine/src/Harness.Recipes/Parsing/BindingParser.cs`):

```
context.session: 'file_at' takes an input, such as file_at: input.notes
                 (got 'plan.path', which the model could choose)
```

That restriction is half the safety argument. An input comes from the command line; a step's output
comes from the model. But a caller fills a child recipe's inputs from any binding, so the other half
is the `file-at-origin` lint rule: it follows every `file_at` input up the call graph and refuses a
call site that feeds it a step, a field of one, `item`, `run.*`, an environment value or a file's
contents. Only an input of the caller's own (which then carries the same obligation upward), a
pass-through by name, a literal `{value:}` or the child's default may reach it. Together, the set of
files a recipe can read is fixed when it loads, except for the ones the operator names when running
it. The containment check
is the same either way - an absolute path, a drive letter, or a `..` above the root is refused -
only the moment of finding out differs. What is given up: the path is no longer visible in the
recipe, so the `files-exist` lint rule cannot check it before a run.

The other half of that rule is `refs-resolve`: `a step cannot read its own output (only its check
can)`. There is no way to write a step that feeds itself.

### Writing files happens in tool scripts

The engine writes nothing on the model's behalf. Everything that appears on disk during a run is
written by a declared tool's script, and the pattern that makes that safe is:

**the model supplies a name, the script decides the location.**

`tools/new_project.ps1`:

```powershell
param([string]$Name, [string]$Template)
$dir = Join-Path $env:HARNESS_WORKSPACE $Name
if (Test-Path -LiteralPath $dir) {
    Write-Output "project '$Name' already exists at $dir"
    exit 1
}
```

The declared pattern is `^[A-Z][A-Za-z0-9]{0,40}$`, so the name has no separators and no dots: the
model can pick `Calculator` and cannot pick `..\..\Windows\System32`. The directory comes from
`$env:HARNESS_WORKSPACE`, which the engine set (`--ws`, default `workspace`). An existing folder is
not overwritten. The path that was created comes back as an export -
`Add-Content -LiteralPath $env:HARNESS_ENV -Value "PROJECT_DIR=$dir"` - so a later tool finds it
without the model ever handling a path.

## The operator's half

The rule above says what the model cannot do. The other half is what the operator can do directly,
without writing a recipe at all.

### `harness tool` - any declared tool, no recipe

```
harness tool <name> [values...] [--<arg> <value>]... [-f <file>|-f -] [--pin] [--max <n>] [--ws <path>] [--dry-run]
```

A tool used to be reachable only as a step, so asking "what instructions are at this address?" cost
a recipe file. `harness tool` makes every declaration a command that can be typed. It goes through
the same gateway, the same validation and the same argv array
(`engine/src/Harness.Cli/ToolInvoker.cs`), so a tool behaves identically however it was reached.

How values are read (`ToolArguments.Parse`):

| Form | Meaning |
|---|---|
| `harness tool spec_status Basic` | positional: fills the declared arguments in declaration order |
| `--name value` | names one explicitly, in any order |
| `--name=value` | the same, as one token |
| `--flag` on a true/false argument | `true`; that is how it reaches the script |
| `--` | makes a following `--something` positional. It does not stop the harness's own flags being taken, and PowerShell drops it before `htool` sees it |

Positional filling skips any argument already named, so
`harness tool disasm --at 0x401000 Basic Basic.exe` puts `Basic` in `project` and `Basic.exe` in
`binary`. A value starting with a single `-` is already positional. The trap is a value that *is*
one of the harness's own flags: `-n`, `-p`, `-f`, `--max`, `--ws`, `-m`, `--root`, `--config` and
`--ctx` are taken wherever they appear, so `harness tool disasm -n` is a dry run with nothing
filled in. `--binary=-n` is one token and always arrives (measured). Whether the tool then accepts
it is its pattern's business - and every name, address and number declared here refuses a leading
`-`, as does every enum. The three free-text arguments do not: `spec_needs`'s `types` and `search`
and `ghidra_write`'s `script_args` take any text with no newline in it.

Stdin:

- `-f <file>` reads a file, `-f -` reads the pipe;
- a tool declaring `stdin: true` also reads a redirected stdin with no `-f` at all;
- a tool declaring `stdin: true` with no stdin is refused: `csc_check reads stdin, so it needs one`.

The rest:

| Option | Effect |
|---|---|
| `--dry-run`, `-n` | validate the values, build the argv, print it, run nothing |
| `--pin`, `-p` | append the output to the context buffer, labelled `tool <name>` |
| `--max <n>` | the cut for that pin. Default 4,000 characters; `0` keeps all of it |
| `--ws <path>` | the workspace the tool works in. Default `workspace` |

Output discipline: the tool's own output is the only thing on stdout, so it can be redirected or
piped. Every note, warning and error goes to stderr. Exit codes are `0` ok, `1` the tool ran and
failed, `2` usage - an unknown tool (answered with `did you mean:`), a rejected value, a missing
stdin.

Two things a direct call does not do. It is not a run: there are no trace sinks, so nothing is
recorded. And exported names are printed and then dropped -
`exported: PROJECT_DIR (not kept - a recipe is what carries them forward)`.

One asymmetry worth knowing: values typed at `harness tool` are the operator's own, so they are not
confined to the root the way a binding's path is. They still go through the argument rules and the
argv array, because a declaration means the same thing wherever the call came from.

```
harness tool spec_status Basic --pin
harness tool spec_code Basic Parser
harness tool disasm --project Basic --binary Basic.exe --at 0x401000
Get-Content Snippet.cs | harness tool csc_check -f -
harness tool new_project Calculator console --dry-run
```

The last one prints exactly what would run, and nothing else happens:

```
powershell
-NoProfile
-NonInteractive
-ExecutionPolicy
Bypass
-File
C:\Users\curti\Documents\local-harness\tools\new_project.ps1
-name:Calculator
-template:console
```

One argument per line, so a value with a space in it is unambiguous on screen - which is the whole
reason for looking.

### `harness ctx` - the buffer the operator and the model share

The point of it: run something, read the output on the terminal, and put the same bytes in front of
the model. It is one markdown file, `.session/context.md`, beside `.config/` and `.index/` -
operator state, not something a run writes. Nothing in `harness ctx` talks to a model; that is why
it is a separate verb.

| Command | Does |
|---|---|
| `harness ctx`, `harness ctx show` | the blocks, numbered, with their sizes and the total in tokens |
| `<a command> \| harness ctx add --label build` | append what came down the pipe |
| `harness ctx add -f notes.md`, `-f -` | append a file, or stdin |
| `harness ctx add "the build fails only on a clean clone"` | append typed words |
| `harness ctx edit` | open the file in `HARNESS_EDITOR`, `VISUAL`, `EDITOR`, else notepad, and wait |
| `harness ctx drop <n>`, `drop all` | remove one block by its number, or all of them |
| `harness ctx clear` | delete the file |
| `harness ctx path` | print the path, on stdout, for scripting |

The label defaults to the file name, or `stdin` for a pipe, or `note` for typed words. `show` prints
the rows on stdout and the summary on stderr:

```
  1. recipes                           122 chars  ## recipes  (21:00:19)
  2. build notes                       205 chars  ## build notes  (21:00:19)
  2 block(s), 327 characters, about 149 tokens  ->  ...\.session\context.md
```

Over 6,000 characters it says so: `that is a lot for a 4k window - drop what the question does not
need, or raise --ctx`.

It is a plain file, and hand-editing it is expected. Blocks are separated by a marker line
(`<!-- harness block: build -->`) that survives an editor. Anything typed between blocks belongs to
the buffer as much as a captured block does, and text before the first marker is a block of its own
called `notes`, so nothing typed straight into the file is invisible.

**The 4,000-character cut, and why.** A pinned block is cut at 4,000 characters by default
(`ContextBuffer.DefaultMax`), by the engine's own cutter, with its own visible marker left in the
text - `[... cut: kept 4,000 of 14,966 characters ...]` - so a pinned block is marked exactly the
way a bound one is (principle 7: nothing is cut without saying so). The note printed at the time
says `(cut from 14,966; --max 0 keeps all of it)`.

The numbers are the argument. One tool's output ran to 14,966 characters here (measured on
Coreinfo64, when the Sysinternals tools were declared here, after CRLF normalization). A 4,096-token
window holds about 13,107 characters by the engine's own estimate (`TokenEstimate.CharsFor`: 3.2
characters per token, digits one token each, erring high on purpose). One unbounded pin therefore
filled the window with a CPU listing and left no room for the question. The operator read all 14,966
characters on the terminal either way; the cut is only about what the model is given. `--max 0` pins
the lot when that is what is wanted.

**`ask` reads the buffer.** `harness ask` puts whatever is pinned in front of the question, every
time, so a piped build log is answered against rather than forgotten:

```
--- context the operator shared ---
<the buffer>
--- end of context ---

<the question>
```

It prints `(+ 149 tokens of pinned context; --bare asks without it)` on stderr. `--bare` (or
`--no-ctx`) asks without it. `harness chat` does not read the buffer; its `/ctx <n>` is the window
size, a different thing entirely.

**One buffer per project, if you want it.** `HARNESS_SESSION` names the file instead of the root's
(the profile's `session .` sets it to the current folder's `session.md`). An override is somebody's
real file, so every rule around it errs toward not destroying it:

- it must be a document (`.md`, `.markdown`, `.txt`, `.text`), not an NTFS stream, in a folder that
  already exists - `session Program.cs` would otherwise have aimed pin and clear at source code;
- a file a UTF-8 write would damage (UTF-16, ANSI) is refused, not rewritten;
- `ctx drop` removes one block's span and leaves every other byte alone, rather than re-emitting the
  file - the first version changed BOMs, line endings and blank lines it had no business touching;
- a drop or clear copies the previous version to `.bak` first and writes through a temporary file;
- `ctx clear` empties an override rather than deleting it;
- every write names the file it touched, marked `(HARNESS_SESSION)`, and a failed one exits 1.

All of these came from an adversarial review that reproduced each failure before it was fixed. The
path is not confined to the root - it is typed by the operator, like a path given to `-f` - and tools
never see it, because `HARNESS_*` is reserved in their environment.

### PowerShell, and why there is no harness terminal

There is no `harness shell`. Rebuilding PSReadLine, tab completion, the prompt, history and job
control - to end up with a worse PowerShell - is not worth doing. The terminal stays the operator's
terminal, and the harness is a program that is piped into. A shell already knows how to share
things: a file and a pipe. So `dotnet build 2>&1 | harness ctx add --label build` is the whole
integration.

`tools/harness-profile.ps1` is sugar over the exe, dot-sourced from `$PROFILE`. It defines `ctx`,
`pin`, `q` (ask), `hrun` (run) and `htool` (tool), and registers completion for `hrun` and `htool`
from `harness recipes` and `harness tools`, so completion cannot drift from what is declared. It
finds the exe by newest-wins between the published binary and the debug build, because during
development the debug build is ahead of the published one and silently running a stale binary is the
most confusing failure there is. Nothing in it is part of the engine.

The measured gotcha it is built around:

> Piping into a PowerShell **function** does not forward the pipeline to a native program called
> inside it.

So `harness` is a `Set-Alias` to the exe - an alias reaches the program's stdin untouched - and
every wrapper function declares `[Parameter(ValueFromPipeline = $true)]`, collects its input, and
re-pipes it explicitly to the exe. That re-pipe goes through `Out-String`, which keeps PowerShell's
own formatting: the model sees the table the operator saw.

```powershell
dotnet build 2>&1 | pin build          # whatever you ran, into the shared context
htool spec_status Basic --pin          # a declared tool, output on screen and in the context
ctx                                    # what the model is being given, and what it costs
ctx edit                               # curate it before it costs window
q "which unit is failing to build?"    # ask, with all of it in front of the model
```

### How a recipe reads the buffer

The buffer is an ordinary file under the root, so a recipe binds it like any other file:

| Form | When to use it |
|---|---|
| `{file: .session/context.md}` | the buffer, always, path fixed in the recipe |
| `{file_at: input.file}` with `--in file=...` | a notes file chosen per run, the buffer by default |

`recipes/notes.yaml` is the worked example:

```yaml
recipe: notes
inputs:
  - {name: file, default: .session/context.md}
  - question
steps:
  - id: answer
    kind: generate
    context:
      question: input.question
      session:  {file_at: input.file, max_chars: 5000, cut_from: end, fit: cut}
      docs:     {find: kb, query: input.question, k: 2, max_chars: 3000, fit: cut}
```

```
harness run notes why did the build fail
harness run notes --in file=scratch/session.md why did the build fail
```

The first form works because an input that declares a `default` is never filled positionally
(`InputSplitter`, `engine/src/Harness.Engine/Running/RecipeRunner.cs`). A default means optional,
and `--in name=value` is how an optional input is set. Without that rule a leading optional input
would swallow the first word and its default could never apply, so
`harness run notes what is in my notes` would try to read a file called `what`. The words fill
whatever is left, in declaration order: every remaining input but the last takes one word, the last
takes the rest. A `--in` name the recipe does not declare is an error, not a value that quietly
vanishes.

### The `-f` footgun

```
harness run compact -f notes.md > notes.md      # notes.md is now empty
```

The shell sets up the redirection before the process starts, which truncates `notes.md` before the
harness ever opens it. This is shell behaviour, not something the engine can defend against.
Redirect somewhere else, or pipe:

```
harness run compact -f notes.md > notes.compact.md
Get-Content notes.md | hrun compact -f -
```

## What this shape cannot do

There is no agent loop, and there is no way to write one. Routes only go forward, and a step cannot
read its own output. So the expressible shapes are exactly these:

| Shape | How |
|---|---|
| decide values, then act on them | `generate` with `fills` -> `tool` -> `generate` |
| act, then judge, then repair | `generate` with `check:` and `repair: {attempts: n}` |
| branch on what came back | `choose` (the model picks a declared key) or `branch` (the recipe's own condition) |
| fan out over a list | `foreach`: a child recipe once per item, `max_items` default 20, cap 100 |
| buy another round | `recipe:` - a child recipe with its own steps |

What that costs: the model cannot notice halfway through that it needs a different tool, cannot
retry with an approach of its own, and cannot explore. Anything resembling "keep going until it
works" has to be written out as steps, or bought one round at a time with `recipe:` and `foreach`.

What it buys, and why it was chosen: every run is inspectable before it happens. `harness lint`
reads the recipes and `tools.yaml` and knows every tool that can run, every file that can be read
and every route that can be taken, with no model and no network. A trace explains any run after the
fact, because the only nondeterminism was the model's text. And a small local model - which will
produce a malformed plan, cite a tool that does not exist, and hallucinate a flag - cannot do damage
with any of it, because none of those is a thing it is allowed to say.

## The code

| Thing | File |
|---|---|
| the schema for `fills` and `choose` | `engine/src/Harness.Engine/Schema/SchemaBuilder.cs` |
| argument validation and argv | `engine/src/Harness.Engine/Tools/Argv.cs` |
| the one way a tool runs | `engine/src/Harness.Engine/Tools/ToolGateway.cs` |
| load-time refusals | `engine/src/Harness.Recipes/Refusals.cs` |
| `file_at` parsing and reading | `engine/src/Harness.Recipes/Parsing/BindingParser.cs`, `engine/src/Harness.Engine/Context/Sources.cs` |
| lint rules (`routes-forward`, `refs-resolve`) | `engine/src/Harness.Recipes/Lint/Rules.cs`, `Lint/RouteGraph.cs` |
| `harness tool` | `engine/src/Harness.Cli/Commands/ToolCommand.cs`, `ToolInvoker.cs` |
| `harness ctx` | `engine/src/Harness.Cli/Commands/CtxCommand.cs`, `ContextBuffer.cs` |
| named inputs | `InputSplitter` in `engine/src/Harness.Engine/Running/RecipeRunner.cs` |
| the PowerShell aliases | `tools/harness-profile.ps1` |

Specs: `refdocs/specs/00-principles.md` (rule 10), `32-schema.md`, `34-tool-runner.md`,
`36-tool-gateway.md`, `43-step-tool.md`, `44-step-choose.md`, `21-tools-model.md` (load-time
refusals), `12-references.md` (bindings).
