# loom

A recipe engine for local and hosted models, on Linux.

You write the steps. At each one the model produces a **value** — text, JSON for a tool's
arguments, or a choice from a list you wrote — and loom decides what happens with it. The model
never runs a tool and never takes a path you did not offer.

```
loom run go a function that reverses a string
loom run ask how do I wrap an error
loom run new_go a command line tool that converts temperatures
loom lint
```

## Install

```
make build            # -> bin/loom
make install          # -> ~/.local/bin/loom
```

Go 1.26 or later. No other dependency.

## Configure a model

`models.json` at the root, or `~/.config/loom/models.json`:

```json
[
  { "name": "native", "kind": "openai", "baseUrl": "http://localhost:11434/v1",
    "model": "qwen3-coder", "apiKey": "ollama", "numCtx": 16384 },
  { "name": "claude", "kind": "claude", "model": "claude-opus-4-8",
    "apiKeyEnv": "ANTHROPIC_API_KEY" }
]
```

`kind` is `openai` (any OpenAI-compatible endpoint, which is how loom reaches Ollama) or `claude`.
The key is `apiKey` outright, or `apiKeyEnv` naming an environment variable.

`numCtx` is configured rather than negotiated: Ollama's `/v1` endpoint accepts a `num_ctx` option
and ignores it, and the fit stage needs a number to size context against.

> **On WSL talking to Ollama on the Windows host:** `localhost` does not reach it; the host is the
> default gateway. `baseUrl` should be `http://$(ip route show default | awk '{print $3}'):11434/v1`.

## Layout

```
recipes/      one recipe per file; the file name is the recipe name
tools/        tools.yaml and the scripts it names
context/      runbooks bound into steps; prompts/ holds instruction files
kb/           corpora a `find` binding searches
.index/       postings, built by `loom index`; delete it and rebuild whenever you like
models.json   the model profiles
workspace/    where tools create things (--ws chooses another)
```

Only `recipes/` and `tools/tools.yaml` are required. A run writes nothing under the root but the
workspace; `loom index` is the one verb that writes more.

## Commands

| Command | Does |
|---|---|
| `loom run <recipe> <words...>` | runs it; the result on stdout, progress on stderr |
| `loom run ... --trace run.jsonl` | saves every event for later |
| `loom run ... --verbose` | also prints every prompt |
| `loom lint [recipe]` | checks everything without running anything |
| `loom recipes` / `loom tools` | what is declared |
| `loom trace <file> [--step id]` | replays a saved run; `--step` shows its full prompts |
| `loom stats <file\|dir\|glob>...` | totals across saved runs |
| `loom index [dir...]` | builds the search index for every corpus the recipes search |

Exit codes: `0` success, `1` the run failed, `2` nothing ran (a usage error, or a recipe or tool
that would not load), `130` interrupted.

## A recipe

```yaml
recipe: go
summary: Write a Go compilation unit for a task, check it, repair once.
inputs: [task]
options: {temperature: 0.2}

steps:
  - id: code
    kind: generate
    instruction_file: context/prompts/go.md
    extract: code_block
    context:
      task: input.task
      rules: {file: context/go-style.md, max_chars: 4000, fit: cut}
    check: {tool: go_check, stdin: code, repair: {attempts: 1}}
    on_fail: failed

  - {id: done,   kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: "did not pass gofmt and go vet"}
```

Step kinds: `generate`, `tool`, `choose`, `branch`, `recipe`, `foreach`, `exit`. **Routes only go
forward**, which is what makes a run terminate and lets you predict it by reading it.

Context bindings take `fit: keep | drop | squeeze | cut | summarize` for when the prompt would not
fit the window. loom applies them in that order — the free deterministic ones before it spends a
model call on `summarize`.

A context item can be the documents that match the task rather than a file named up front:

```yaml
    context:
      task: input.task
      reference: {find: kb/go, query: input.task, k: 2, max_chars: 3000}
```

`find` ranks every document under the directory with BM25 and puts the best `k` in the prompt,
whole. Over a corpus of more than 1,000 documents it needs `loom index` first — unindexed, a
corpus that size is refused rather than stalling the run.

## A tool

```yaml
- name: new_project
  description: Create a new Go project in the workspace.
  script: tools/new_project.sh
  args:
    name:
      description: The project name, such as calc or todo_list.
      pattern: "^[a-z][a-z0-9_]{0,30}$"
    kind:
      description: cmd builds a program with main; library builds an importable package.
      enum: [cmd, library]
      default: cmd
```

A tool's command is yours; the model only fills the values. argv is an array, never a shell, and
`pattern` and `enum` are enforced by constrained decoding **and** re-checked before the process
starts.

Writing safely is a pattern rather than a rule the engine can enforce: **the model supplies a name,
the script decides the location** (see `tools/new_project.sh`, which puts everything under
`$LOOM_WORKSPACE`).

Scripts get `.sh → bash` and `.py → python3` without saying so. Anything else, including `.ps1`,
is one line under `interpreters:`.

## What this shape cannot do

There is no agent loop. Routes go forward and a step cannot read its own output, so the expressible
shapes are `generate(fills) -> tool -> generate`, `choose` to route, `foreach` to fan out, and
`recipe:` to buy another round.

That is a deliberate trade, inherited from the C# engine this is a port of: a local model does not
drive an agent loop reliably, and a recipe that cannot loop is one you can read and predict.
