# Environment

Three different environments get called "the environment" and get conflated. They are separate, they
are built by different code, and a change to one does not touch the others.

| # | Which | Who reads it | Where |
|---|---|---|---|
| 1 | What the **harness process** reads for itself | `Harness.Cli`, `Harness.Core` | the operator's shell, via `Environment.GetEnvironmentVariable` |
| 2 | What a **tool process** starts with | `Harness.Engine/Env/EnvTable.cs` | built explicitly, layer by layer; **nothing is inherited** |
| 3 | The **export file** a tool writes | `Harness.Engine/Env/ExportFile.cs` | one temp file per tool run, named by `HARNESS_ENV` |

Setting `HARNESS_MODEL` in the shell changes which model the harness talks to (1). It does **not**
put `HARNESS_MODEL` into any tool's environment (2) - `HARNESS_*` is reserved there, and nothing from
the shell reaches a tool unless the base set or `env_allow` names it.

---

## 1. What the harness reads for itself

Read once, at startup, from the harness's own process environment. Precedence, from
`harness --help`: **flag > environment > config file > default**.

| Variable | Read by | Effect | Notes |
|---|---|---|---|
| `HARNESS_ROOT` | `Harness.Cli/Roots.cs` | The harness root | `--root` wins. Otherwise the nearest directory at or above the current one holding both `recipes/` and `tools/tools.yaml` |
| `HARNESS_CONFIG` | `Harness.Core/ConfigFile.cs` | Names `harness.json` outright | Wins over every other candidate and stops the search |
| `HARNESS_MODEL` | `Harness.Core/Settings.cs` | The default model | `-m`/`--model` wins. Blank or whitespace is ignored |
| `HARNESS_NUM_CTX` | `Harness.Core/Settings.cs` | The context window to request | `--ctx` wins. Accepts a `k` suffix (`32k` = 32,768). A non-number or non-positive value is ignored |
| `OLLAMA_URL` | `Harness.Core/Settings.cs` | The Ollama server | Must parse as an absolute URI. A malformed value is skipped without complaint: the config file's `ollamaUrl` is tried next, then `http://localhost:11434` |
| `OLLAMA_CONTEXT_LENGTH` | `Harness.Engine/Models/ModelGateway.cs` | The default window | Read from the **harness's** environment, not the server's. Used only when the step, the recipe, the flags and the model's Modelfile all leave the window unset |
| `NO_COLOR` | `Harness.Cli/ConsoleOutput.cs` | Turns color off | Any value, including empty. Color is also off when the stream is redirected |
| `HARNESS_EDITOR`, `VISUAL`, `EDITOR` | `Harness.Cli/Commands/CtxCommand.cs` | The editor `harness ctx edit` starts | First one set wins; then `notepad` on Windows, `vi` elsewhere |
| `HARNESS_SESSION` | `Harness.Cli/ContextBuffer.cs` | The context buffer, instead of `<root>/.session/context.md` | Relative to the current directory; a folder means its `session.md`; it must be `.md`, `.markdown`, `.txt` or `.text`, not an NTFS stream, in a folder that exists, or `ctx`, `ask` and `--pin` refuse. Not confined to the root - it is the operator's own path, like `-f`. Never reaches a tool: `HARNESS_*` is reserved there |

`HARNESS_EXE` is **not** the engine's. It belongs to `tools/harness-profile.ps1`, which uses it to
find `harness.exe` (newest of the published and debug builds, because silently running a stale binary
is the most confusing failure there is) and aliases `harness` to it. No C# reads it.

A model profile's `apiKeyEnv` names a variable read here too. When `harness.json` has a `models` array
and a call routes to an `openai` profile, `Harness.Core/ProfileRouter.cs` reads the variable that
profile's `apiKeyEnv` names — at call time, not startup — from the harness's own environment. Like
everything in this section it is the **harness's** to read: it is never one of the values a tool
process is handed (section 2), so an API key stays out of tools. A keyless local endpoint (Ollama
`/v1`) omits `apiKeyEnv`, and no variable is read. The profile fields are in `refdocs/QRG.md`, the
routing in `refdocs/specs/35-model-gateway.md`.

### Failure modes worth knowing

- A bad `--root` exits immediately with a usage error. A bad `HARNESS_ROOT` does not: the root is
  left unset and the message (`HARNESS_ROOT names <path>, which has no recipes/ and
  tools/tools.yaml`) is printed by the first command that needs a root. The upward search is **not**
  resumed - a set `HARNESS_ROOT` is an answer, not a hint.
- A `HARNESS_CONFIG` naming a file that does not exist gives you **defaults, silently**. `ConfigFile`
  yields that one candidate and stops; `Locate` finds nothing; `Settings` uses an empty config.

### The config search path

`--config` or `HARNESS_CONFIG`, either of which ends the search. Otherwise, first that exists:

```
<cwd>/harness.json
<root>/harness.json
<root>/.config/harness.json
%APPDATA%\harness\harness.json
```

`harness config` prints what was resolved and where each value came from. `harness config path`
prints the search path with wins/shadowed/missing against each candidate - but currently leaves out
the two root candidates, so it can call missing a config that `config show` found
([paths-and-roots.md](paths-and-roots.md)). When something is not what you expect, run
`harness config show` before reading any code.

---

## 2. The environment a tool process gets

**It is not inherited.** `ProcessToolRunner` calls `start.Environment.Clear()` and then writes
exactly the dictionary the engine built (`Tools/ProcessToolRunner.cs`). A tool sees what the layers
below put there and nothing else - no `USERNAME`, no `GIT_*`, no API token you happen to have
exported - and `UseShellExecute` is false, so no shell gets a turn either.

The reason is one-directional: a child process can never change its parent's environment. If the
engine left the environment to inheritance, a value would depend on how the operator's shell was
started that day, and exports (section 3) would have nowhere to live.

### Layer order

Later layers win. Assembled in `RecipeRunner.cs` (base + recipe), `RecipeRunner.cs` (each
child recipe), and `ToolGateway.cs` (exports, step, reserved).

```
1. platform     the measured base set, copied from the operator's environment
2. env_allow    tools.yaml: names passed through from the operator's shell
3. recipe <name>  every recipe on the call stack, outermost first
4. exports      what any tool in this run wrote to $HARNESS_ENV
5. step         this tool step only
6. reserved     HARNESS_ROOT HARNESS_WORKSPACE HARNESS_RUN_ID HARNESS_ENV
```

The layer label is the string in the trace: `platform`, `env_allow`, `recipe build_app`, `exports`,
`step`, `reserved`.

Names compare **case-insensitively on Windows, case-sensitively elsewhere**
(`EnvNames.Comparer`, `Harness.Engine/Abstractions.cs`). On Windows `path` and `PATH` are one
variable, and the last layer to set either one wins.

The working directory of a tool is the **root**, not the workspace. The workspace is
`$env:HARNESS_WORKSPACE`.

### The platform base set

Windows, verbatim, in order (`EnvTable.WindowsBase`):

```
SystemRoot  windir  SystemDrive  TEMP  TMP  USERPROFILE  APPDATA  LOCALAPPDATA
ProgramData  ProgramFiles  ProgramFiles(x86)  PATH  PATHEXT  COMSPEC
```

Unix (`EnvTable.UnixBase`):

```
PATH  HOME  LANG  TMPDIR  USER
```

A name in the set that the operator's environment does not have is simply absent; nothing is set to
an empty string.

Measured on Windows 11, which is why the list is this list and not a guess:

| Program | Needs |
|---|---|
| `powershell -File` | `SystemRoot` alone |
| `csc` | `SystemRoot`, and `TEMP` or `TMP` |
| `dotnet build` | `TEMP`, `APPDATA`, `ProgramFiles`, `LOCALAPPDATA` (without the last two, NuGet audit warnings appear) |

`PATH` and `PATHEXT` are there so tools can find other programs - and they are the tool's own, not
the harness's: `ProcessToolRunner.ResolveProgram` searches `argv[0]` on the **tool's** `PATH` and
`PATHEXT`, because .NET would otherwise resolve the program against the harness's `PATH` (measured),
which is not the environment the tool then runs in. Without `PATHEXT` it falls back to `.COM;.EXE`.

**`PSModulePath` is deliberately absent.** Windows PowerShell builds a working default for itself
when the variable is not set. One inherited from `pwsh` (PowerShell 7) points at 7's module
directories and breaks Windows PowerShell 5.1 - measured. Leaving the variable out is the only way
both interpreters work from the same harness. Do not "fix" this by adding it to `env_allow`.

### `env_allow`

A list of **names** in `tools.yaml`; the values are copied from the operator's environment when the
table is built (`EnvTable.Base`). This is the one door from the shell into a tool.

```yaml
env_allow:
  - DOTNET_ROOT
```

- A name the shell does not have is skipped, not blanked.
- A `HARNESS_*` name is a load error: `env_allow: {name} is set by the engine`.
- Anything that is not `[A-Za-z_][A-Za-z0-9_]*` is a load error: `env_allow lists environment
  variable names`.

Today `tools/tools.yaml` declares no `env_allow` at all. Every tool in the repo runs on the base set
plus the reserved variables.

### Recipe `env:` and step `env:`

Both are a YAML mapping of name to single-line text (`Parsing/Common.cs`):

```yaml
recipe: build_app
env:
  DOTNET_CLI_TELEMETRY_OPTOUT: "1"      # quote numbers
steps:
  - id: build
    tool: build_project
    env:
      MSBUILDDEBUGENGINE: "1"           # this step only
```

Load errors: a name that is not a variable name, a `HARNESS_*` name (`env: {name} is set by the
engine; HARNESS_* variables cannot be set here`), a non-scalar or empty value (`env.{name} should be
text (quote numbers: "1")`), and a value containing a newline (`env.{name}: values are single-line`).

A child recipe sees everything its parent sees plus its own `env`. Step `env` exists on tool steps
only, is applied immediately before the reserved variables, and beats everything except them.

### `harness tool` runs on a shorter stack

`harness tool <name> [values]` goes through the same gateway a recipe step does, via
`Harness.Cli/ToolInvoker.cs`, so validation, argv and the environment behave identically. But there
is no recipe and no step, so a direct call gets **platform + env_allow + reserved** only. Its exports
are reported and then dropped: there is no later step to hand them to.

---

## 3. The export file

A tool is a process; it cannot change the engine's environment, and it cannot change the next tool's.
The export file is the only channel from a tool to later steps.

Before each tool run the engine creates a **fresh, empty file** and sets `HARNESS_ENV` to its path.
One file per tool run - not per step, not per recipe. The files live in a directory from
`Directory.CreateTempSubdirectory("harness-<runId>-")`, are named `0001.env`, `0002.env`, and the
whole directory is deleted when the run ends (`TempExportFiles`; a file a tool still holds open is
left to the OS temp cleanup).

```powershell
Add-Content -LiteralPath $env:HARNESS_ENV -Value "PROJECT_DIR=$dir" -Encoding utf8
```
```bash
echo "PROJECT_DIR=$dir" >> "$HARNESS_ENV"
```

### How the engine parses it

Per line, CRLF or LF (`ExportFile.Parse`):

| Line | Result |
|---|---|
| blank or whitespace only | skipped |
| starts with `#` | skipped |
| contains NUL or U+FFFD | error `line {n}: unreadable characters (mixed encodings?)` |
| no `=` | error `line {n}: expected NAME=value` |
| name not `[A-Za-z_][A-Za-z0-9_]*` | error `line {n}: '{name}' is not a variable name` |
| name starts with `HARNESS_` | error `line {n}: {name} is reserved` |
| otherwise | split at the **first** `=`; the value may contain more `=` |

Values are single-line in v1.

### What a malformed file does to the step

The tool already ran. Its output is kept and the trace still records `tool.ran` with the names found
(`ExportFile.NamesIn` works even when `Parse` fails) and `applied: false`. Then **nothing is applied**
and the step fails with:

```
tool '{name}' wrote a malformed HARNESS_ENV: line 3: expected NAME=value
```

All or nothing, deliberately: a half-applied export leaves the next step running on a mix of old and
new values, which is far harder to diagnose than a failed step.

For the same reason, **a failed tool's exports are never applied** - it may have written half of them
before it died. The names are still recorded in the trace so you can see what it got to.

Applied exports go into `RunExports`, which is **run-wide**. A value a tool exports inside a child
recipe is visible to the parent's later steps. That is the fix for values getting lost across recipe
calls. When two exports share a name, the last one wins (`EnvView` takes `LastOrDefault`).

### The encoding trap (measured, Windows PowerShell 5.1)

This is the part that costs an afternoon if it is not written down. PowerShell 5.1's file writers do
not agree on an encoding, and none of them default to plain UTF-8:

| Writer | Bytes it writes |
|---|---|
| `>>` and `Out-File` | UTF-16 LE, with a BOM only when they created the file |
| `Add-Content` | ANSI, code page 1252 |
| `Add-Content -Encoding utf8` | UTF-8 **with** a BOM |
| `Add-Content -Encoding BigEndianUnicode` | UTF-16 BE |
| `Set-Content` | overwrites the whole file, losing earlier exports |

Two scripts appending to the same file therefore produce a file whose **lines are in different
encodings**. No whole-file decode reads all of it. So `ExportFile.DecodeLines` decodes **line by
line**:

- `FF FE` at the start of a line: a UTF-16 LE line follows.
- `EF BB BF`: a UTF-8 BOM, skipped wherever it appears.
- `FE FF`: UTF-16 big-endian for the **rest of the file** (it cannot be detected per line).
- A non-zero byte followed by a zero byte: a UTF-16 LE line without a mark. Variable names are ASCII,
  so this test is safe.
- Anything else: strict UTF-8, falling back to Windows-1252 when that throws - `Add-Content`'s
  default. Only bytes `0x80-0x9F` differ between Windows-1252 and Latin-1, and those are mapped.
- An odd trailing byte in a UTF-16 line: `line {n}: an incomplete UTF-16 character`.

Write `Add-Content -LiteralPath $env:HARNESS_ENV -Value "NAME=value" -Encoding utf8` in a PowerShell
tool and none of this matters. The decoder exists for the tools that do not.

---

## The four reserved names

| Name | Value |
|---|---|
| `HARNESS_ROOT` | The root, full path. Also the tool's working directory |
| `HARNESS_WORKSPACE` | The run's workspace, full path (chosen with `--ws`) |
| `HARNESS_RUN_ID` | This run's id |
| `HARNESS_ENV` | The export file for **this tool run** |

They are written last, by `EnvTable.Materialize`, over everything the layers produced.

The reservation is the whole `HARNESS_*` prefix, case-insensitively (`Names.IsReservedEnv`), not just
these four. `HARNESS_ANYTHING` is refused everywhere the same way.

It is enforced twice, and both are correct:

1. **Refused at load**, with the file and line: in recipe and step `env:` (`Parsing/Common.cs`),
   in `env_allow` (`ToolLoader.cs`), and in an export file (`ExportFile.Parse`).
2. **Stripped anyway** in `EnvTable.With`, which drops any reserved entry regardless of layer
   (`EnvTable.cs`).

Belt and braces is right here because the layers do not all come from a loader. Exports come from a
file a tool wrote at runtime - text the engine did not author, produced by a process a model's values
were passed to. `With` is the single place every layer goes through, so it is the place where the
invariant "a tool cannot forge `HARNESS_ROOT`" actually holds. Load-time refusal is what gives you a
good error message; `With` is what makes the guarantee true.

---

## What the trace records

| Event | Fields about the environment |
|---|---|
| `tool.ran` | `env`: every variable the process got, as `{name, layer}` - **names only, never values** |
| `env.exported` | `step`, and the `names` that were applied |

`EnvTable.Names()` cannot return a value; it is built from the keys and layer tags alone. This is why
a token passed through `env_allow` is never written to disk by the engine, however verbose the trace
is.

A value can still reach a trace, one way: a recipe binds it into a prompt with `{env: NAME}`, and the
trace records prompts in full. That is the operator's choice, visible in the recipe.

`{env: NAME}` reads through `EnvView`, which is **not** the same stack a process gets:

1. The reserved values - except `HARNESS_ENV`, which reads as absent, because the export file belongs
   to one tool run and a binding is not in one.
2. The last matching export, from anywhere in the run.
3. The scope's table (platform, `env_allow`, recipes).

Step `env` is not visible to a binding. A name that is nowhere throws
`{NAME} is not in the run's environment` and fails the step.

---

## If you want a tool to see something new

| You want | Do this |
|---|---|
| A value for this run, fixed and known now | recipe `env:`, or step `env:` for one step |
| A value from your shell | add the name to `env_allow` in `tools.yaml` |
| A value a **later** tool needs, computed by this one | export it: `Add-Content -LiteralPath $env:HARNESS_ENV -Value "NAME=$value" -Encoding utf8` |
| A path outside the root | `env_allow` for the name, or a recipe `env:` entry with the path - but **not** a `HARNESS_*` name, which is reserved |

When a tool cannot find a program, the variable to look at is `PATH` in the **tool's** environment,
which is the platform layer's copy. Run the step and read the `env` list on `tool.ran`.
