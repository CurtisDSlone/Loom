# 11 — Tools format

`tools/tools.yaml` declares every command a recipe may run. It is written by the operator and read
by [21-tools-model.md](21-tools-model.md). A tool not declared here cannot run.

The command is always authored by the operator. The model only supplies argument **values**, the
engine inserts them, and the process is started with an argv array — never through a shell.

## File

```yaml
timeout: 60s                  # optional. Default per-tool timeout. Default 60s, cap 30m

env_allow:                    # optional. Variables passed through from the operator's shell,
  - DOTNET_ROOT               #   on top of the platform base set (see below)

tools:
  - name: csc_check           # required. [a-z0-9_]+, unique
    description: >            # required. Shown by `harness tools`, and sent to the model by `fills`
      Compile a C# 5 compilation unit with the in-box csc.
      Prints OK, or the compiler diagnostics.
    script: tools/csc_check.ps1   # exactly one of script / command
    stdin: true               # optional. The tool reads stdin; a step must supply it
    output: text              # optional. text (default) | json: stdout is one JSON object,
                              #   and later steps can use its fields
    encoding: utf-8           # optional. utf-8 (default) | utf-16: how the program writes stdout
    timeout: 60s              # optional. Overrides the default

  - name: new_project
    description: Create a new C# project in workspace/.
    script: tools/new_project.ps1
    args:                     # optional. Name -> spec. Order is kept
      name:
        description: Project name.
        pattern: "^[A-Za-z][A-Za-z0-9_]{0,40}$"
      template:
        description: Project kind.
        enum: [console, winforms, library]

  - name: git_log
    description: Recent commits touching a path.
    command: [git, log, --oneline, -n, "20", "--", "{path}"]
    args:
      path: {description: A path inside the root.}
```

### Argument spec

```yaml
name:
  description: text           # required. Sent to the model when a step `fills` this tool
  type: string                # optional. string (default) | integer | boolean
  enum: [a, b, c]             # optional. The value must be one of these
  pattern: "^...$"            # optional. The value must match (string only)
  required: true              # optional. Default true
  default: something          # optional. Used when the value is absent. Implies required: false
```

`enum` and `type` go into the JSON schema for `fills`, where constrained decoding enforces them
([32-schema.md](32-schema.md)). `pattern` and `enum` are also checked by the engine before the
process starts, whoever supplied the value — this is one of the "specific things" the Oracle
validates, and it costs nothing.

## `command` form

The operator writes the full argv. `{name}` placeholders are replaced by argument values:

```yaml
command: [git, log, --oneline, -n, "20", "--", "{path}"]
command: [powershell, -NoProfile, -File, tools/x.ps1, "-Path:{path}"]
```

A placeholder may be a whole token or part of one (`"-Path:{path}"`). Each placeholder becomes part
of exactly one argv element, whatever the value contains.

## `script` form

The operator names a script; the engine builds argv from its extension, passing every argument in
the form that binds **any** value safely for that interpreter.

### Interpreters

Which program runs a script is set per extension. These are the defaults; an `interpreters:` block
in `tools.yaml` replaces or adds entries:

```yaml
interpreters:
  .ps1: {command: [powershell, -NoProfile, -NonInteractive, -ExecutionPolicy, Bypass, -File],
         args: powershell}
  .py:  {command: [python], args: gnu}
  .sh:  {command: [bash], args: gnu}
  # .ps1: {command: [pwsh, -NoProfile, -NonInteractive, -File], args: powershell}
  # .js:  {command: [node], args: gnu}
```

| `args` style | Argument form |
|---|---|
| `powershell` | `-name:value`; a `boolean` is a bare `-name` when true and nothing when false |
| `gnu` | `--name=value`; a `boolean` is `--name=true` or `--name=false` |

argv is the interpreter's `command`, then the script's full path, then the arguments.

Refused in `interpreters`: `.cmd` and `.bat`, and `cmd` itself; a launcher such as `env` or `ssh`;
a `command` that runs inline code (`-c`, `-Command`, `-e`, ...); a PowerShell command whose last
token is not `-File` (PowerShell runs a bare first argument as a command, so the values would be
parsed as code), or that has anything but `-NoProfile`, `-NonInteractive`, `-NoLogo`, `-Sta`, `-Mta`,
`-ExecutionPolicy <policy>`, and `-WindowStyle <style>` before it; `args: powershell` for anything
other than `powershell` or `pwsh`; placeholders (an interpreter has no arguments of its own).

Why these forms: measured on Windows PowerShell 5.1, `--path -mode` bound `-mode` as a *parameter*,
so a value that looks like a flag changes what the script receives. `-path:-mode` bound it as the
value. `--path:value` bound nothing at all.

**Empty values are never passed.** In PowerShell, `-path:` with nothing after it swallows the next
argument as its value (also measured). An absent or empty optional argument is omitted from argv;
an empty required argument is an error before the process starts.

Scripts declare parameters normally — `param([string]$Name, [string]$Template)` in PowerShell,
`argparse` in Python.

### Writing a PowerShell tool (measured on Windows PowerShell 5.1)

```powershell
param([string]$Name, [switch]$Force)        # param() must be the first statement
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
[Console]::InputEncoding  = New-Object System.Text.UTF8Encoding $false   # if the tool reads stdin
$text = [Console]::In.ReadToEnd()                                        # not $input
Add-Content -LiteralPath $env:HARNESS_ENV -Value "NAME=value" -Encoding utf8
```

- Without the encoding lines, output is written in code page 437 and non-ASCII text is garbled.
  The loader warns when a script does not set them.
- A `boolean` argument is passed as a bare switch: `-force` when true, nothing when false. Declare it
  `[switch]`; a `[bool]` parameter cannot be set through `-File` at all (the loader warns).
- Save a script that contains non-ASCII text as UTF-8 **with** a BOM, or 5.1 reads it as ANSI.
- `csc.exe` needs `/utf8output`, or it writes diagnostics in the console code page.

### A program that writes UTF-16

`encoding: utf-16` tells the engine how to read a tool's output. Measured on the Sysinternals suite
(2026-09-17): `handle`, `pslist`, `streams` and `Coreinfo` write UTF-16 **with** a byte-order mark,
`sigcheck` writes it **without** one, and `strings` writes UTF-8. .NET detects a mark on its own, so
only the mark-less ones are garbled by the default - which is exactly the case that is hardest to
spot, because most of the suite looks fine. A mark, when there is one, is stripped before the text
becomes a step output.

## Refused at load

Each of these stops the file from loading, with the tool name and line:

- A placeholder in `argv[0]` — the value would choose the program.
- A value an interpreter could run: any placeholder with an interpreter told to run inline code
  (`bash -c`, `powershell -Command`, `python -c`, `node -e`, `perl -e`, and similar, in any
  attached form such as `-pe`), and any placeholder before the script, where the value could be a
  flag or the script itself ([21](21-tools-model.md)).
- Any placeholder in a command run by `cmd` or a launcher (`env`, `ssh`, `start`, `wsl`, ...), and
  a program that is itself a `.cmd` or `.bat` file.
- A placeholder that is not declared under `args`.
- A declared argument that a `command` never uses.
- A `script` whose file does not exist under the root, or whose extension has no interpreter.
- `.cmd` and `.bat` scripts — `cmd.exe` re-parses its arguments, so no argument form is safe.
- Two tools with the same name.

### Warned at load

The file still loads; `harness lint` shows these:

- A whole-token placeholder (`"{path}"`) that a program could read as an option when the value
  starts with `-`, unless a literal `--` comes before it, or the argument has an `enum`, or a
  `pattern` that starts with `^` (and not `^-`).
- A PowerShell script that does not set `[Console]::OutputEncoding`, a stdin tool whose script does
  not set `[Console]::InputEncoding` or reads `$input`, and a `[bool]` parameter.

## The environment a tool gets

```
platform base set  <  env_allow  <  recipe env  <  exports  <  step env  <  HARNESS_* (reserved)
```

Later layers win. Nothing else from the operator's shell reaches a tool. Details are in
[33-env.md](33-env.md).

The **platform base set** on Windows is `SystemRoot windir SystemDrive TEMP TMP USERPROFILE APPDATA
LOCALAPPDATA ProgramData ProgramFiles ProgramFiles(x86) PATH PATHEXT COMSPEC` (measured: see
[33-env.md](33-env.md)). `PSModulePath` is deliberately not passed.

## Where a tool runs

The working directory is the **root**. Scripts should resolve paths from there, or from variables
such as `$env:HARNESS_ROOT` and `$env:HARNESS_WORKSPACE`, which the engine always sets
([33-env.md](33-env.md)). The workspace is chosen per run with `--ws` ([13](13-layout.md)).
