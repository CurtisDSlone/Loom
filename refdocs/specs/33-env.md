# 33 — Env: the run's environment table

**Project:** `Harness.Engine`

## Purpose

Own the environment variables every tool process starts with, and let tools hand values forward to
later steps. Tools are separate processes, and a child process can never change its parent's
environment, so nothing is left to inheritance: the engine builds each tool's environment
explicitly, every time.

## Depends on

- `ToolCatalog.EnvAllow` ([21](21-tools-model.md)), `EnvEntry` ([20](20-recipe-model.md))
- `IOsEnvironment` (reads the operator's process environment)
- `ITraceSink`, through the tool gateway ([36](36-tool-gateway.md))

## Provides

```
interface IEnvReader
    string? Get(string name)

sealed class EnvTable : IEnvReader                       // immutable; each With returns a new one
    static EnvTable Base(IOsEnvironment os, IReadOnlyList<string> allow)
    EnvTable With(string layerName, IEnumerable<EnvEntry> entries)
    IReadOnlyDictionary<string, string> Materialize(ReservedVars reserved)
    IReadOnlyList<EnvName> Names(bool withReserved = true)   // name + which layer set it; no values

record ReservedVars(string Root, string Workspace, string RunId, string ExportFile)
record EnvName(string Name, string Layer)

interface IExportFiles                                   // one fresh empty file per tool run
    string Create(); byte[] Read(string path)
class TempExportFiles(string runId) : IExportFiles, IDisposable
    // a new directory from Directory.CreateTempSubdirectory("harness-<runId>-"), deleted when the
    // run ends

static class ExportFile
    static Result<IReadOnlyList<EnvEntry>> Parse(byte[] bytes)
    static IReadOnlyList<string> NamesIn(byte[] bytes)   // for the trace, even when Parse fails
    static Result<IReadOnlyList<string>> DecodeLines(byte[] bytes)

interface IRunExports                                    // run-wide; owned by the engine
    IReadOnlyList<EnvEntry> Entries; void Add(IReadOnlyList<EnvEntry> entries)

class EnvView(EnvTable table, IRunExports exports, ReservedVars reserved) : IEnvReader
    // what an {env: NAME} binding reads: reserved values, then exports, then the table.
    // HARNESS_ENV reads as absent (the file belongs to one tool run); step env is not included.
```

## Layers

Later layers win. Names compare case-insensitively on Windows.

```
1. platform base   variables programs need to start (below)
2. env_allow       tools.yaml: passed through from the operator's shell
3. recipe env      every recipe on the call stack, outermost first
4. exports         what earlier tools wrote to $HARNESS_ENV, anywhere in this run
5. step env        this step only
6. reserved        set by the engine, cannot be overridden:
                     HARNESS_ROOT, HARNESS_WORKSPACE, HARNESS_RUN_ID, HARNESS_ENV
```

A child recipe sees everything its parent sees, plus its own `env`. Exports are **run-wide**: a
value a child's tool exports is visible to the parent's later steps. That is the fix for values
getting lost across recipe calls.

A recipe or step `env` that names a `HARNESS_*` variable is a load error.

### Platform base set

Windows:
```
SystemRoot  windir  SystemDrive  TEMP  TMP  USERPROFILE  APPDATA  LOCALAPPDATA
ProgramData  ProgramFiles  ProgramFiles(x86)  PATH  PATHEXT  COMSPEC
```
Unix: `PATH HOME LANG TMPDIR USER`.

Measured: `powershell -File` runs with `SystemRoot` alone; csc also needs `TEMP` or `TMP`;
`dotnet build` needs `TEMP`, `APPDATA`, `ProgramFiles`, and `LOCALAPPDATA` (or NuGet audit warnings
appear). `PATH` and `PATHEXT` let tools find other programs. `PSModulePath` is left out on purpose:
Windows PowerShell builds a working default, and one inherited from pwsh breaks it.

## Exports

Before each tool run the engine creates an empty file and sets `HARNESS_ENV` to its path. A script
appends lines:

```powershell
Add-Content -Encoding utf8 $env:HARNESS_ENV "PROJECT_DIR=$dir"
```
```bash
echo "PROJECT_DIR=$dir" >> "$HARNESS_ENV"
```

```
ExportFile.Parse(bytes):
    lines = decode line by line (below)
    for each line (CRLF or LF), numbered:
        blank (whitespace only) or starting with '#' -> skip
        a NUL or an undecodable character   -> error "line {n}: unreadable characters (mixed encodings?)"
        no '='                          -> error "line {n}: expected NAME=value"
        split at the FIRST '='          -> NAME, value     (a value may contain '=')
        NAME not [A-Za-z_][A-Za-z0-9_]* -> error "line {n}: '{name}' is not a variable name"
        NAME starts with HARNESS_       -> error "line {n}: {name} is reserved"
    return entries

after the tool exits:
    if the tool succeeded and the file is non-empty:
        entries = ExportFile.Parse(bytes)
            error -> nothing is applied; the tool's output is kept and the step fails with
                     "tool '{name}' wrote a malformed HARNESS_ENV: {error}"
        exports.Add(entries)
        emit env.exported(step, names)
    if the tool failed: record the names in the trace, apply nothing
```

The decoding matters on Windows. Measured on PowerShell 5.1: `>>` and `Out-File` write UTF-16 LE
(with a BOM only when they created the file), `Add-Content` writes ANSI 1252, `Add-Content -Encoding
utf8` writes UTF-8 with a BOM, and `Set-Content` overwrites everything. Several scripts appending to
one file therefore produce **mixed encodings**, so the file is decoded **line by line**: a byte-order
mark may start any line, a zero second byte marks a UTF-16 line (names are ASCII), and a line that is
not valid UTF-8 is read as Windows-1252. A UTF-16 big-endian mark (`-Encoding BigEndianUnicode`)
applies to the rest of the file.

Exports from a failed tool are not applied: a step that failed may have exported half its values,
and the next step should not run on a mix.

v1 accepts single-line values only.

## Errors

A malformed export file fails the step that wrote it, naming the file line. Nothing is partially
applied.

## Trace

- `tool.ran` includes `env`: every variable name the process got and the layer that set it — **names
  only, never values**, so a token passed through `env_allow` is never written to disk by the engine.
- `env.exported`: the step, and the names it added.

A value can still reach a trace if a recipe binds it into a prompt with `{env: …}`; the trace
records prompts in full. That is the operator's choice, made in the recipe.

## Tests

- Layer order: a name set in every layer takes the highest layer's value.
- Reserved names cannot be overridden; setting one in a recipe is a load error.
- Windows: `path` and `PATH` are the same variable.
- `ExportFile.Parse`: UTF-8, UTF-8 with BOM, UTF-16 LE and BE, mixed lines, a value containing `=`,
  a blank or whitespace-only line, a comment, and each malformed-line error.
- An export from a failed tool is not applied.
- An export made inside a child recipe is visible to the parent's next step.
