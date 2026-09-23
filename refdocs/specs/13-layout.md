# 13 — Layout and the root

## Directories

```
local-harness/                  the root
  harness.json                  optional. ollamaUrl, model, numCtx (also found at .config/harness.json)
  recipes/                      *.yaml (or *.yml) — one recipe per file, file name = recipe name
  tools/
    tools.yaml                  the tool declarations
    *.ps1  *.sh  *.py           scripts named by tools.yaml
  context/                      runbooks: *.md, written by the operator
    prompts/                    instruction files (a convention, not a rule)
  kb/                           optional. Corpora a `find` binding searches (38-find.md)
  .index/                       written by `harness index` only; regenerable, safe to delete (39)
  workspace/                    the default workspace: where tools create and change things
  templates/                    win32/ is what new_win32 copies into the workspace; snippets/ is code to paste
  engine/                       the code
  scratch/                      working notes, specs
```

Only `recipes/` and `tools/tools.yaml` are required. Everything else is created on first use or is
optional. A run writes nothing under the root except the workspace directory it is told to create;
trace files are written only where `--trace` says. One verb writes more: `harness index` builds
`.index/`, which is a build artifact of a corpus and belongs beside it ([39](39-index.md)).

## Finding the root

The first that applies wins:

1. `--root <dir>` on the command line.
2. `HARNESS_ROOT` in the environment.
3. Walking up from the current directory, the first directory that contains **both** `recipes/`
   and `tools/tools.yaml`.

Otherwise: `no harness root found (looked for recipes/ and tools/tools.yaml above <cwd>; use --root)`.

`harness.json` is also looked for at `<root>/harness.json` and `<root>/.config/harness.json`, after
the locations it is searched for today (`--config`, `HARNESS_CONFIG`, the current directory) and
before `%APPDATA%\harness`.

## Paths inside the root

```
record RootedPath(string Root, string Relative)
    // Relative is normalized, uses '/', has no '..' segment that climbs above Root,
    // and is not absolute. Constructing one that would escape fails.

    static Result<RootedPath> Parse(string root, string text)
    string Full   // Root joined with Relative, OS separators
```

Every path a recipe or tool names goes through `RootedPath.Parse`. That is the one place escaping
the root is checked, so no other unit has to remember to.

## The workspace

Chosen per run, as Ratchet did, but by a path relative to the root:

```
harness run new_project --ws workspace/calc "a calculator console app"
```

- Default: `workspace`.
- The path goes through `RootedPath.Parse`, so it stays inside the root. It is created if missing.
- Tools get the full path as `HARNESS_WORKSPACE` ([33](33-env.md)); recipes can pass the relative
  path as `run.workspace` ([12](12-references.md)).
- No snapshots. Rolling a workspace back is a job for git.
