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
cd loom && make build     # -> ../bin/loom
cd loom && make install   # -> ~/.local/bin/loom
```

Go 1.26 or later. No other dependency. The Go source is in `loom/`; everything beside it is the
harness that source runs, and the repo root is itself a loom root.

## Configure a model

`models.json` at the root, or `~/.config/loom/models.json`. It is a list of profiles:

```json
[
  { "name": "fast",  "kind": "openai", "baseUrl": "https://openrouter.ai/api/v1",
    "model": "deepseek/deepseek-v4.1-flash", "apiKeyEnv": "OPENROUTER_API_KEY", "numCtx": 32768 },
  { "name": "best",  "kind": "openai", "baseUrl": "https://openrouter.ai/api/v1",
    "model": "anthropic/claude-opus-5.5",    "apiKeyEnv": "OPENROUTER_API_KEY", "numCtx": 200000 }
]
```

`kind` is `openai` — any OpenAI-compatible endpoint, which covers OpenRouter, a local Ollama's
`/v1`, and most hosted providers — or `claude` for the Anthropic Messages API directly.

The key is `apiKeyEnv` naming an environment variable (preferred: the key stays out of the file), or
`apiKey` outright. Keep the key in a file and export it from your shell profile:

```sh
export OPENROUTER_API_KEY="$(cat ~/.secret/openrouter)"    # chmod 600 that file
```

The first profile is the default. `--model <name>` picks another per run, and a recipe or a step
can name one so a cheap model routes and an expensive one writes.

### numCtx is a spending cap

`numCtx` is the window the fit stage sizes context against, and on a hosted provider it is a
budget rather than a hardware limit. A million-token window sounds free until one full prompt costs
four dollars, so set it to what a step actually needs.

Too much context is refused **before the request is sent** — the trace shows `0 model calls` — so a
runaway `read` or `find` costs nothing rather than the whole window.

Constrained decoding (`fills` and `choose`) needs a model that supports `response_format`. Most do;
some `:free` variants on OpenRouter do not, and they will fail those step kinds.

## Working from your own terminal

loom is a program you pipe into, not a shell it replaces. Source the profile from `~/.bashrc` and
you get the aliases, tab completion over your own recipe names, and the API key read from a file
rather than written into a dotfile:

```sh
source /path/to/loom/tools/loom-profile.sh
```

### The shared buffer

`.session/context.md` is an ordinary markdown file you and the model both read. Pipe something into
it, look at what it costs, then ask against it:

```
cd loom && go test ./... 2>&1 | pin tests    # whatever you just ran, into the buffer
ctx                                          # what the model is being given, and what it costs
q "which test is failing and why"            # ask, with all of it in front of the model
ctx drop 1                                   # or `ctx clear`
```

A pinned block is cut at 4,000 characters with a visible marker: you read the whole output on your
terminal, the model gets a bounded slice. `--max 0` pins all of it.

Anything you type into the file between blocks is context too. `ctx edit` opens it in `$EDITOR` so
you can curate it before it costs window, and `ctx drop <n>` removes exactly what one pin added —
the file comes back byte for byte, your own text untouched.

`session .` points `pin`, `ctx` and `q` at a project's own `session.md` instead; `session --off`
goes back to the root's buffer.

### The spec workflow

A unit is described in pseudocode, then written from it — so what the code is held to is a page you
can read and edit, not a prompt you half-remember.

```
lspec new todo                                  # a project in the workspace
lspec write todo "one item on a list, with its text and whether it is done"
lspec code todo TodoItem                        # write it in Go, build it, commit it
lspec review todo TodoItem                      # where the code and the spec disagree
lspec status todo                               # new / changed / current, per unit
```

Three things hold it together:

- **Git decides a unit's state, never the model.** `new` (no source yet), `changed` (the spec moved
  since the code was committed), `current` (it has not). The project keeps its own history.
- **The model names a unit; the script decides every path.** A name is checked against a pattern
  before the process starts, and `spec_write` puts the file where the unit's role says it goes.
- **A failed build puts every file back.** Half-written source left behind is worse than no change,
  because the next run reads it as the current state.

`spec_review` is the check between "it compiles" and "it behaves" — it reads and reports, and writes
nothing. It is the same model that wrote the code, so it catches what it knows is wrong rather than
what it misunderstood; a second opinion from the same head is worth having, but it is not an
independent one.

The spec format is `context/spec-format.md`: a language-neutral pseudocode with a table saying what
each construct becomes in Go.

### The rest

```
lrun go a function that reverses a string     # run a recipe
lgen go a function that reverses a string > main.go   # the result alone, for redirecting
lrecipes · ltools · llint                     # what is declared, and the checker
ltrace run.jsonl --step code                  # replay a saved run
lstats traces/                                # totals across runs
lindex                                        # build the search index
lwhich                                        # root, models, and whether a key is set
```

It sets `LOOM_ROOT`, so all of it works from any directory. The key comes from
`~/.secret/openrouter` by default; point `LOOM_KEY_FILE` somewhere else to change that. `lwhich`
says whether a key is set and how long it is, never what it is.

## Documentation

| | |
|---|---|
| [docs/COOKBOOK.md](docs/COOKBOOK.md) | how to do a thing |
| [docs/QRG.md](docs/QRG.md) | every verb, flag and key, terse |
| [docs/RECIPE_LANG.md](docs/RECIPE_LANG.md) | the recipe format in full |
| [CONTEXT.md](CONTEXT.md) | working on loom itself |

## Layout

```
loom/         the Go source
docs/         the cookbook, the quick reference, the recipe language
recipes/      one recipe per file; the file name is the recipe name
templates/    what a new project starts as; spec_new copies one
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
| `loom ctx [add\|edit\|drop\|clear]` | the buffer you and the model share |
| `loom ask <question>` | one question, answered with whatever is pinned in front of it |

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

That is a deliberate trade: a local model does not drive an agent loop reliably, and a recipe that
cannot loop is one you can read and predict.

## Running against a local model

A local Ollama serves an OpenAI-compatible endpoint at `/v1`, so it is the same `openai` kind:

```json
{ "name": "local", "kind": "openai", "baseUrl": "http://localhost:11434/v1",
  "model": "qwen3-coder", "apiKey": "ollama", "numCtx": 16384 }
```

> **On WSL talking to Ollama on the Windows host:** `localhost` does not reach it; the host is the
> default gateway. Use `http://$(ip route show default | awk '{print $3}'):11434/v1`.

Ollama's `/v1` accepts a `num_ctx` option and ignores it, which is the other reason `numCtx` is
configured rather than negotiated.
