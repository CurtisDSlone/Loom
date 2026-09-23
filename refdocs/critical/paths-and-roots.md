# Paths and roots

Where everything lives, and how a path is decided. Three questions, in the order the process asks
them: which directory is the root, which config file applies, and whether a given path is allowed to
be reached at all.

Source: `engine/src/Harness.Cli/Roots.cs`, `Harness.Recipes/RootedPath.cs`,
`Harness.Core/ConfigFile.cs`, `Harness.Core/Settings.cs`, `Harness.Cli/ContextBuffer.cs`.
Design intent: `refdocs/specs/13-layout.md`.

## 1. The root

A root is a directory that holds **both** `recipes/` and `tools/tools.yaml`. That pair is the whole
definition - there is no marker file, no `.harness` directory, nothing to initialize.

```csharp
// Roots.cs
public static bool IsRoot(string directory) =>
    Directory.Exists(Path.Combine(directory, RecipeCatalog.Directory))
    && File.Exists(Path.Combine(directory, ToolLoader.FilePath.Replace('/', Path.DirectorySeparatorChar)));
```

`Roots.Find` takes the first that applies:

| Order | Source | On failure |
| --- | --- | --- |
| 1 | `--root <dir>` | `--root names <full>, which has no recipes/ and tools/tools.yaml` |
| 2 | `HARNESS_ROOT` | `HARNESS_ROOT names <full>, which has no recipes/ and tools/tools.yaml` |
| 3 | Walk up from the current directory, first `IsRoot` wins | `no harness root found (looked for recipes/ and tools/tools.yaml at and above <cwd>; use --root or set HARNESS_ROOT)` |

Two behaviours that are easy to get wrong:

- **`--root` and `HARNESS_ROOT` do not fall back to the walk.** If either is set and does not name a
  root, `Find` returns the error and stops. It never quietly searches upward instead.
- **A bad `HARNESS_ROOT` is not reported at startup.** `Program.cs` only exits with code 2 when
  `--root` was passed (`if (rootText is not null && root is null)`). A bad `HARNESS_ROOT` leaves
  `Root` null and `RootError` set, and the message appears when a command calls
  `CommandContext.RequireRoot()`. The verbs that require a root are `run`, `tool`, `ctx`, `index`,
  and the catalog verbs (`recipes`, `tools`, `lint`). `ask`, `models` and `config` do not.

The root is also the **working directory of every tool process**: `ToolGateway.cs` passes
`paths.Root` as `ToolInvocation.WorkingDirectory`. That is why `script: tools/spec/spec_read.ps1`
in `tools/tools.yaml` works as a relative path.

## 2. The config file

Resolution is two stages, and they are deliberately different.

### Stage one - locate one file, whole

`ConfigFile.SearchPath` yields candidates most specific first; `Locate` takes the first that exists.
An explicit path or `HARNESS_CONFIG` short-circuits: if either is set, no other candidate is even
considered, whether or not the named file exists.

| Order | Candidate | Wired from |
| --- | --- | --- |
| 1 | `--config <path>` | `CommandLine.cs`, short-circuits |
| 2 | `HARNESS_CONFIG` | `ConfigFile.PathVariable`, short-circuits |
| 3 | `<cwd>/harness.json` | `Directory.GetCurrentDirectory()` |
| 4 | `<root>/harness.json` | `Roots.ConfigDirectories(root)` returns `[root, root/.config]` as `rootDirectories` |
| 5 | `<root>/.config/harness.json` | same |
| 6 | `%APPDATA%\harness\harness.json` | `ConfigFile.UserDirectory` |

Candidates 4 and 5 exist only when a root was found. This repo uses candidate 5:
`.config/harness.json`, holding `ollamaUrl` and `model` and nothing else.

`Roots.ConfigDirectories` is the one place that list is built. `Program.cs` passes it to
`Settings.Resolve`, and `harness config path` (`ConfigCommand.Candidates`) passes it to the same
`SearchPath`, so the two cannot disagree about which files are candidates. `config path` marks each
one: the first that exists `wins` (the file `config show` reports), a later one that exists is
`shadowed` by it, and the rest are `missing`. From this repo's root:

```
search order (first that exists wins):
  missing  C:\Users\curti\Documents\local-harness\harness.json
  wins     C:\Users\curti\Documents\local-harness\.config\harness.json
  missing  C:\Users\curti\AppData\Roaming\harness\harness.json
```

Run from the root, candidates 3 and 4 are the same file, so it is listed once. When nothing exists -
including a `--config` or `HARNESS_CONFIG` that names a missing file - it ends with
`(none exists - using defaults)`.

A file that is found but malformed **throws** `ConfigException` rather than falling back to the
defaults, and the CLI turns that into `config error: <path> is not valid JSON: ...` with exit 1.
Silently ignoring a file the operator wrote is a worse failure than stopping and saying why.

### Stage two - resolve each setting independently

Only the *file* is chosen whole. Each setting then resolves on its own, in the order
**flag > environment > file > default**. The flag layer is applied by the CLI above `Settings`;
`Settings.Resolve` handles the other three.

| Setting | Flag | Environment | File key | Default |
| --- | --- | --- | --- | --- |
| Ollama URL | - | `OLLAMA_URL` | `ollamaUrl` | `http://localhost:11434` (`OllamaEndpoint.Localhost`) |
| Model | `-m` / `--model` | `HARNESS_MODEL` | `model` | none; the first model the server has pulled |
| Context window | `--ctx` | `HARNESS_NUM_CTX` | `numCtx` | none; the Modelfile's `num_ctx`, else the server's 4096 |

**Why the split matters.** A config file that sets only `model` must not blank the URL. Every field
of `HarnessConfig` is `string?` / `int?`, and null means "not set here", not "set to empty". So the
live `.config/harness.json` here, which sets `ollamaUrl` and `model`, still leaves `numCtx` on its
default - and an `OLLAMA_URL` in the environment still beats the file's `ollamaUrl` without
disturbing the model. If the file won as a block, one line in a config would silently reset the
other two settings.

Unusable values in the environment are *ignored*, not fatal: a non-absolute `OLLAMA_URL` and a
non-numeric or non-positive `HARNESS_NUM_CTX` both fall through to the next layer.
`Settings.TryParseContext` accepts a positive integer with an optional `k` suffix (`32k` = 32768).

Every resolved value carries a `Setting<T>(Value, Source, Origin)`, which is what
`harness config show` prints:

```
config   C:\Users\curti\Documents\local-harness\.config\harness.json
server   http://localhost:11434  (ConfigFile: ...\.config\harness.json)
model    hf.co/...:Q4_K_M  (ConfigFile: ...\.config\harness.json)
numCtx   (none - the model's or server's default, often 4,096)  (Default)
```

## 3. RootedPath - the one containment check

`RootedPath.Parse(root, text)` is the single place escaping the root is checked, so no other unit
has to remember to. It returns `Result<RootedPath>`; the `Relative` it produces is normalized,
`/`-separated, never absolute, and never climbs above the root.

Normalization, from `PathAndReferenceTests.cs`:

| Input | `Relative` |
| --- | --- |
| `context/a.md` | `context/a.md` |
| `context\sub\a.md` | `context/sub/a.md` |
| `./context//a.md` | `context/a.md` |
| `context/sub/../a.md` | `context/a.md` |

Refusals, with the exact message. The checks run in this order, so the first one that matches is the
message you get - `C:\x` reports "is absolute", not "contains ':'".

| Input | Message |
| --- | --- |
| `""`, whitespace | `a path is required` |
| text containing NUL | `'<text>' contains a NUL character` |
| `/x`, `\x`, `C:\x`, `C:x`, `\\server\share\x` | `'<text>' is absolute; paths are relative to the root` |
| `..`, `../x`, `a/../../x` | `'<text>' leaves the root` |
| `a/b:stream` | `'<text>' contains ':'` |
| `a/*.md` (when wildcards are not allowed) | `'<text>' contains a wildcard` |
| `.` | `'<text>' names the root itself, not a path inside it` |

Note `C:x`: the drive-relative form is caught by `text[1] == ':'` before `Path.IsPathRooted` gets a
say, which is the case .NET would otherwise resolve against the current directory *of that drive*.
The `:` rejection inside a segment covers NTFS alternate data streams as well as drive letters.

`RootedPath.Segments(text, allowWildcards: true)` is the same parser with `*` and `?` permitted
inside a segment. It is used only for `read:` glob patterns, which are stored as normalized pattern
strings rather than as `RootedPath` values.

## 4. The three kinds of path

This is the part worth reading twice. The harness makes a different guarantee for each.

### (a) Literal paths in a recipe - checked at LOAD

`file:`, `find:` and the `script:` of a tool go through `MappingReader.OptionalPath`, which is
`RootedPath.Parse` with the problem reported at the YAML node's line. `read:` goes through
`Segments(..., allowWildcards: true)`. All of it happens while the recipe or `tools.yaml` is being
parsed, before a single step runs.

Two consequences:

- `harness lint` can warn before a run. The `files-exist` rule (`Lint/Rules.cs`) checks that a
  `file:` exists, that a `read:` glob matches something, and that a `find:` directory holds at least
  one document - and for a `find:` it names the extensions a corpus is made of.
- **Every path a recipe can touch is visible by reading the recipe.** That is the real property. A
  recipe is auditable as a text file.

A tool's `script:` gets one extra check at load: `.cmd` and `.bat` are refused outright
(`cmd.exe` re-parses its arguments, so no argument form is safe), and the script must already exist
or the tool does not load.

### (b) `file_at: input.x` - checked at RUN, restricted to inputs

`{file_at: input.notes}` reads a file whose path came from the command line. The containment check
is the same `RootedPath.Parse`; only its timing moves, from load to `FileAtSource.Fetch` in
`Engine/Context/Sources.cs`. An absolute path, a drive letter or a `..` above the root is
refused either way.

The loader refuses any reference that is not an input (`Parsing/BindingParser.cs`):

```
<label>: 'file_at' takes an input, such as file_at: input.notes (got 'plan.path', which the model could choose)
```

- **What is given up:** the path is no longer written in the recipe, so `files-exist` cannot check
  it before a run, and reading the recipe no longer tells you the full set of files it may touch.
  You find out about a bad path when the step runs, as a `ContextException`:
  `'input.notes' is ../secrets.txt: '../secrets.txt' leaves the root`.
- **What is preserved:** the model still cannot choose a file. The parser refuses anything but an
  `input.*` reference, and the `file-at-origin` lint rule follows that input up every caller: a call
  site must feed it an input of its own, a pass-through by name, a literal `{value:}` or the default,
  never a step, `item`, `run.*`, an environment value or a file's contents. Both run before any step
  does; together they are the safety argument for the feature.

For lint's benefit, `RecipeWalk.Bindings` re-emits a `FileAtBinding`'s path as an ordinary
`RefBinding` labelled `<label>.file_at`, so the reference-resolution and input-usage rules cover it
without knowing the binding type exists.

### (c) Tool argument values - NOT root-checked at all

The engine does not treat a tool argument as a path, whoever supplied the value. `ArgRules.Check`
(`Recipes/Tools.cs`) applies exactly three things: the declared kind (`whole number`,
`true/false`), `enum:`, and `pattern:`. There is no `RootedPath` anywhere in that path. A tool
argument that happens to contain `C:\Windows\System32\kernel32.dll` is passed through untouched.
Every pattern in `tools.yaml` that names a project, a unit, a binary or an address admits only a
name, an identifier, a hex address or a number; the three free-text arguments - `spec_needs.types`,
`spec_needs.search` and `ghidra_write.script_args` - admit any single line, so that string would
pass them unchanged, and only what the script does with it decides what it means. Either way that
is each tool's own doing, not the engine's: nothing in `ArgRules` would refuse it.

Patterns are matched with JSON Schema (ECMAScript) semantics: `ArgRules.EndAnchors` rewrites every
unescaped `$` outside a character class as `\z`, because in .NET `$` also matches before a final
newline, so `"Calc\n"` would otherwise pass `^[A-Za-z]+$`. The model is constrained by the same
pattern in its schema, so the two agree byte for byte.

**Confinement, when there is any, lives in the tool script.** `new_project` is the worked example:

```yaml
- name: new_project
  script: tools/new_project.ps1
  args:
    name:
      pattern: "^[A-Z][A-Za-z0-9]{0,40}$"
```

```powershell
# tools/new_project.ps1
$dir = Join-Path $env:HARNESS_WORKSPACE $Name
```

The model supplies a *name*, not a path - the pattern admits no separator, no dot, no colon. The
script decides the directory, under `HARNESS_WORKSPACE`, which the engine set. The model never sees
a path and never writes one. Copy that shape when adding a tool: give the model a name or an
identifier, let the script join it to a directory the engine chose.

### (d) The operator's own CLI paths - deliberately not checked

`--config <path>`, `--root <dir>`, `--trace <file>` and `harness ask -f <file>` are read or written
with plain `File` calls and no root check. They are the operator typing a path at their own shell,
which is not a confinement boundary. `--ws` is the exception: it goes through `RootedPath.Parse`
(`RecipeRunner.cs`, `ToolInvoker.cs`) and is created if missing.

## 5. Every hardcoded name and constant

| Name / value | Meaning | Defined in |
| --- | --- | --- |
| `recipes` | Recipe directory; required for a root | `RecipeCatalog.Directory`, `RecipeLoader.cs` |
| `.yaml`, `.yml` | Recipe file extensions; other files in `recipes/` are ignored | `RecipeLoader.cs` |
| `tools/tools.yaml` | Tool declarations; required for a root | `ToolLoader.FilePath`, `ToolLoader.cs` |
| `HARNESS_ROOT` | Root override; also exported to tools | `Roots.Variable`; `EnvTable.RootName` |
| `harness.json` | Config file name | `ConfigFile.FileName` |
| `.config` | Folder under the root searched for `harness.json`, after the root itself | `Roots.ConfigDirectory` |
| `HARNESS_CONFIG` | Explicit config path | `ConfigFile.PathVariable` |
| `%APPDATA%\harness` | Per-user config directory | `ConfigFile.UserDirectory` |
| `OLLAMA_URL`, `HARNESS_MODEL`, `HARNESS_NUM_CTX` | Setting overrides | `OllamaEndpoint.UrlVariable`, `Settings.ModelVariable`, `Settings.NumCtxVariable` |
| `http://localhost:11434` | Default Ollama endpoint | `OllamaEndpoint.Localhost` |
| `workspace` | Default workspace, relative to the root; `--ws` overrides | `RecipeRunner.DefaultWorkspace`, `RecipeRunner.cs` |
| `HARNESS_WORKSPACE`, `HARNESS_RUN_ID`, `HARNESS_ENV` | Reserved variables every tool gets | `EnvTable.cs` |
| `.index` | Index directory under the root; written only by `harness index` | `SearchIndex.Directory`, `SearchIndex.cs` |
| `<sanitized-corpus>.idx` | One index file per corpus; anything but letters, digits, `-` and `_` becomes `_` (so `kb/win32` -> `kb_win32.idx`, `kb/code-quality` -> `kb_code-quality.idx`) | `SearchIndex.FileFor` |
| `.session` / `context.md` | The shared context buffer | `ContextBuffer.Directory`, `ContextBuffer.FileName` |
| `4000` | Characters one pinned block may contribute; `--max 0` keeps all of it | `ContextBuffer.DefaultMax`, `ContextBuffer.cs` |
| `.md`, `.markdown`, `.txt`, `.text` | What counts as a document for `find:` and `harness index` | `DocumentFiles.Extensions` |
| `.git`, `.index`, `bin`, `obj`, `dist`, `node_modules` | Directories a corpus walk never enters | `DocumentFiles.SkipDirectories` |
| `1000` | Documents a `find:` reads when the corpus has no index | `DocumentFiles.MaxDocuments` |
| `60s` | Default tool timeout; `timeout:` at the top of `tools.yaml` or on a tool overrides it | `ToolCatalog.StandardTimeout` |
| `30m` | Ceiling on any declared timeout | `ToolCatalog.MaxTimeout` |
| `.ps1` -> `powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File` | Built-in interpreter, PowerShell arg style | `ToolCatalog.DefaultInterpreters` |
| `.py` -> `python` | Built-in interpreter, GNU arg style | same |
| `.sh` -> `bash` | Built-in interpreter, GNU arg style | same |
| `.cmd`, `.bat` | Refused as script extensions and as interpreters | `ToolLoader.cs`, `ToolLoader.cs` |

`interpreters:` in `tools.yaml` adds to or replaces entries in that default list. The pin cap of
4,000 characters is sized against a case measured on Coreinfo64, back when the Sysinternals tools
were declared here: its report ran to about fifteen thousand characters, and a 4,096-token window
is about thirteen thousand.

### What is written outside the root

Almost nothing. A run writes only the workspace it was told to create, and `harness index` writes
`.index/`. Two things land in the system temp directory instead:

- `Directory.CreateTempSubdirectory("harness-<runId>-")`, holding one export file per tool run,
  deleted when the run ends (`Env/ExportFile.cs`).
- `tools/csc_check.ps1` compiles into `$env:TEMP\harness_csc_<guid>`, and deletes it afterwards.

`--trace <file>` writes wherever the operator points it, with no root check.

## 6. The hardcodes that are not in the engine

The engine never hardcodes a path outside the root. A few tool scripts do, and the two that look
for the compiler **agree**: `tools/csc_check.ps1` and `tools/build_project.ps1` are the same three
lines.

| Order | Path |
| --- | --- |
| 1 | `$env:SystemRoot\Microsoft.NET\Framework64\v4.0.30319\csc.exe` |
| 2 | `$env:SystemRoot\Microsoft.NET\Framework\v4.0.30319\csc.exe` (32-bit) |

When neither exists, both print `csc.exe not found (.NET Framework 4 missing?)` and exit 1.

Until 2026-09-17 `build_project.ps1` had no 32-bit fallback, so on a machine with only the 32-bit
compiler `csc_check` succeeded and `build_project` failed: the recipes that generate and check code
kept working while building the project stopped. Measured with `SystemRoot` pointed at a directory
holding only `Microsoft.NET\Framework\v4.0.30319`: the old script exited 1, the new one built.

The lookup is copied, not shared, because each tool is a self-contained script run with
`powershell -File` and a cleared environment. A change to one must be made to the other.

Two other tool scripts hardcode an absolute path, for the same reason:
`tools/ghidra/ghidra_xrefs.ps1` and `tools/ghidra/ghidra_write.ps1` both start from
`C:\tools\ghidra_12.1.3_PUBLIC` and then scan `C:\tools\ghidra_*` for a directory holding
`support\analyzeHeadless.bat`, because a tool that starts with a cleared environment never sees
`GHIDRA_INSTALL_DIR`. Those lines are copied between the two scripts as well, and
`tools/ghidra/build-kb.ps1` - not a declared tool, but the script that builds the Ghidra KB corpus -
defaults its `-Install` parameter to the same path, so there are three copies to keep in step.
Everything else under `tools/` looks its path up rather than writing it down: `cdb_break.ps1` and
`cdb_dump.ps1` find cdb on `PATH` with `Get-Command`, and `tools/lib/win32.ps1` runs `vswhere.exe` -
itself at a fixed place under `${env:ProgramFiles(x86)}` - to ask where Visual Studio is.
