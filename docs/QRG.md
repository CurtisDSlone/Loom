# QRG

Everything, terse. [COOKBOOK.md](COOKBOOK.md) is how to use it and
[RECIPE_LANG.md](RECIPE_LANG.md) is the recipe format in full.

## Verbs

| Verb | Does |
|---|---|
| `loom run <recipe> <words...>` | run it; result on stdout, progress on stderr |
| `loom lint [recipe]` | check everything without running anything |
| `loom recipes` / `loom tools` | what is declared |
| `loom tool <name> [values]` | run one declared tool |
| `loom ctx [show\|add\|edit\|drop\|clear\|path]` | the shared buffer |
| `loom ask <question>` | one question, with the buffer in front of it |
| `loom trace <file> [--step id]` | replay a saved run |
| `loom stats <file\|dir\|glob>...` | totals across runs |
| `loom index [dir...] [--force]` | build the search index |
| `loom help` | usage |

## Flags

| Flag | Short | Verbs | What |
|---|---|---|---|
| `--root <dir>` | | all | the root; else `LOOM_ROOT`, else walk up |
| `--model <name>` | `-m` | run, ask | a profile from `models.json` |
| `--ctx <n>` | | run | window; accepts `32k` |
| `--ws <path>` | | run, tool | workspace, relative to the root |
| `--trace <file>` | | run | write every event as JSONL |
| `--in name=value` | | run | fill an input by name; repeatable |
| `-f <file>` \| `-f -` | | run, ask, tool | append a file or stdin |
| `--verbose` | `-v` | run, trace | every prompt, and the reply streamed as it arrives |
| `--quiet` | `-q` | run | result only |
| `--bare` | | ask | ask without the buffer |
| `--label <name>` | | ctx add | the block's label |
| `--max <n>` | | ctx add, tool | cut at n characters; `0` for all |
| `--pin[=label]` | | tool | put the output in the buffer |
| `--step <id>` | | trace | one step's full prompts |
| `--force` | | index | rebuild an index that looks current |

A short flag is `-f -m -v -q` only. Everything else is `--long`, so a bare word starting with a
dash stays a word.

## Exit codes

| Code | Means |
|---|---|
| 0 | success |
| 1 | the run failed, or a tool exited non-zero |
| 2 | nothing ran: a usage error, or a recipe or tool that would not load |
| 130 | interrupted |

## `loom tool` argument forms

```sh
loom tool go_check < main.go              # stdin
loom tool new_project demo                # positional, in declaration order
loom tool new_project name=demo kind=lib  # by name
loom tool go_check --pin < main.go        # and into the buffer
loom tool go_check --pin=check < main.go  # under a label
```

Values are re-checked against `pattern` and `enum` before the process starts.

## Shell aliases

Source `tools/loom-profile.sh`.

| Alias | Is |
|---|---|
| `lrun` / `lgen` | `loom run` / `loom run --quiet` |
| `ltool` | `loom tool` |
| `pin` | `loom ctx add` |
| `ctx` | `loom ctx` |
| `q` | `loom ask` |
| `session [path\|--off]` | point `pin`/`ctx`/`q` at a file |
| `lspec new\|write\|code\|review\|status\|list\|read` | the spec workflow |
| `lrecipes` `ltools` `llint` `ltrace` `lstats` `lindex` | the rest |
| `lwhich` | root, models, and whether a key is set |

Tab completion over your own recipe and tool names.

## Recipe file

```yaml
recipe: name          # required; must match the file name
summary: one line     # required
inputs: [a, b]        # or {name: x, default: y}
model: profile
options: {num_ctx: 16384, temperature: 0.2, num_predict: 800, think: false}
env: {NAME: value}    # LOOM_* refused
limits: {steps: 50, tokens: 200000, seconds: 1800}
steps: [...]          # at least one
```

Limits: `steps` 50/cap 200 · `tokens` none by default, no cap (opt-in run-wide total) · `seconds` 1,800/cap 86,400. Over the
cap is an error, never a clamp.

### How inputs are filled

Every input but the last takes one word; the last takes the rest. An input with a `default` is
never filled positionally — only `--in`. `-f` appends to the last input.

### Step kinds

```yaml
- {id: x, kind: generate, instruction: ..., context: {...}, extract: code_block,
   fills: tool, check: {tool: t, stdin: x, repair: {attempts: 1}}}
- {id: x, kind: tool, tool: t, args: {...}, stdin: ..., env: {...}}
- {id: x, kind: choose, instruction: ..., default: step, choices: {k: {when: ..., goto: s}}}
- {id: x, kind: branch, value: ref, cases: {k: step}, default: step}
- {id: x, kind: recipe, recipe: r, inputs: {...}}
- {id: x, kind: foreach, items: ref, recipe: r, inputs: {...}, max_items: 20, on_item_fail: stop}
- {id: x, kind: exit, status: success, message: ..., output: ref}
```

Common: `id` (required), `kind` (required), `goto`, `on_fail`. **Routes only go forward.**
`input`, `run`, `item` are reserved.

`repair.attempts` 0..3, default 1. `max_items` 1..100, default 20. `extract` is `none` or
`code_block`.

### Bindings

```yaml
x: input.task                                  # reference
x: {from: input.task}
x: {value: literal text}
x: {file: context/a.md}
x: {file_at: input.notes}                      # an INPUT only
x: {env: GOPATH}
x: {read: context/*.md, k: 3}
x: {find: kb/go, query: input.task, k: 2}
```

Options: `max_chars` (100,000 / 1..1,000,000) · `cut_from` (`end`\|`start`\|`middle`) ·
`fit` (context items only) · `k` (read 5, find 3, max 50).

`fit`: `keep` `drop` `squeeze` `cut` `summarize`, applied in that order, biggest item first.

### Reference grammar

```
input.NAME · run.workspace · run.id · item · STEP · STEP.field · STEP.list.0.field
```

Lower-case letters, digits, underscores. A step must be **earlier in the file**, and cannot read
itself except in its own `check`. A JSON null is empty text.

**Reference fields:** `context.*` `args.*` `stdin` `inputs.*` `exit.output` `branch.value`
`foreach.items`
**Literal fields:** `instruction` `env.*` `when` `message` `summary` branch case keys

Literal in a reference field: `{value: text}`.

### Fields a step produces

| Kind | Fields |
|---|---|
| `generate` with `fills` | its tool's argument names |
| `choose` | `choice`, `reason` |
| `branch` | `value`, `case` |
| `foreach` | `N.item`, `N.status`, `N.output`, `N.message` |
| everything else | text only |

## tools.yaml

```yaml
timeout: 60s                 # default per tool; cap 30m
env_allow: [GOPATH]          # passed through from your shell; LOOM_* refused
interpreters:
  .sh: {command: [bash], args: gnu}
tools:
  - name: go_check
    description: >           # required; this is what the model is told
      What it does.
    script: tools/go_check.sh    # or: command: [git, log, --, "{path}"]
    stdin: true
    output: text             # or json
    encoding: utf-8          # or utf-16
    timeout: 180s
    args:
      name:
        description: required
        type: string         # or integer, boolean
        enum: [a, b]
        pattern: "^[a-z]+$"
        default: a           # implies optional
```

Default interpreters: `.sh` → `bash`, `.py` → `python3`. `.ps1` is one line under `interpreters:`.

**Refused at load:** a placeholder as the program · `.cmd`/`.bat` · inline-code runners
(`bash -c {x}`, `python -c {x}`, `node -e {x}`) · launchers (`env` `sudo` `xargs` `ssh` `timeout`
`nohup` …) · an undeclared placeholder · a declared arg nothing uses.

argv is an array, never a shell. One placeholder = exactly one argv element, whatever the value
contains. An empty value is never passed.

## Environment

### What loom reads

| Variable | What |
|---|---|
| `LOOM_ROOT` | the root; `--root` wins |
| `LOOM_SESSION` | the buffer file; must end `.md`/`.markdown`/`.txt`/`.text` |
| `LOOM_MODELS` | a `models.json` path |
| `XDG_CONFIG_HOME` / `HOME` | `~/.config/loom/models.json` |
| `VISUAL` / `EDITOR` | `ctx edit` |

### What a tool gets

Base: `PATH HOME LANG TMPDIR USER`, plus `env_allow`, plus the recipe's and step's `env`, plus
exports from earlier tools. **Nothing else from your shell.**

Reserved, and never overridable: `LOOM_ROOT` `LOOM_WORKSPACE` `LOOM_RUN_ID` `LOOM_ENV`.

A tool exports a value for later tools by appending `NAME=value` to `$LOOM_ENV`. Single-line values;
`LOOM_*` refused.

### models.json

```json
[{ "name": "fast", "kind": "openai", "baseUrl": "https://openrouter.ai/api/v1",
   "model": "deepseek/deepseek-v4.1-flash", "apiKeyEnv": "OPENROUTER_API_KEY",
   "numCtx": 32768, "timeoutSeconds": 180 }]
```

`kind` is `openai` (any OpenAI-compatible endpoint) or `claude`. Key from `apiKey` or `apiKeyEnv`.
The first profile is the default. `numCtx` is what the fit stage sizes against.
`dropOptions` (`temperature`, `num_predict`, `think`) names options the model refuses; they are left
out of its requests, so a recipe that sets them still runs on that profile.

## Lint rules

**Errors:** `routes-forward` `refs-resolve` `fields-known` `tools-exist` `tool-args-match`
`literal-values-valid` `stdin-matches` `recipes-exist` `call-inputs-match` `file-at-origin`
`call-graph`

**Warnings:** `refs-on-path` `unreachable` `falls-into-failure` `choose-way-out`
`check-own-output` `files-exist` `instruction-size` `unused-inputs`

## Trace events

`run.started` `run.finished` `run.crashed` · `recipe.entered` `recipe.exited` ·
`step.started` `step.finished` · `context.bound` `find.ranked` · `fit.planned` `fit.summarized` ·
`prompt.assembled` `reply.checked` · `model.called` `model.replied` `model.warning`
`model.thinking` · `check.result` `repair.started` `repair.repeated` · `choice.made` `branch.taken` ·
`foreach.item` `foreach.items` · `tool.ran` `env.exported` · `engine.notice`

`loom stats` sections: step table · `checks` · `retrieval` · `choices` · `foreach` · `tools` ·
`window pressure` · `failures`.

## The buffer

`.session/context.md`, or `LOOM_SESSION`. A pin appends a labelled block; `ctx drop` removes
exactly what one pin added, byte for byte. Cut at 4,000 characters; `--max 0` pins all of it.

## Worked lines

```sh
go build ./... 2>&1 | pin build && q "why did it fail"
lgen go a function that reverses a string > main.go
ltool go_check --pin < main.go && q "what is wrong"
lspec new todo && lspec write todo "an item on a list" && lspec code todo Item
lrun ask "how do I wrap an error" --trace t.jsonl && lstats t.jsonl
lrun search how do I wrap an error          # no model call
session workspace/todo/session.md
```
