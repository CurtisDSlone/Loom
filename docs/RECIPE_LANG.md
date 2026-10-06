# The recipe language

A recipe is one YAML file in `recipes/`. The file name is the recipe name: `recipes/go.yaml` is
`loom run go`.

This is the reference. [COOKBOOK.md](COOKBOOK.md) is how to do things with it, and
[QRG.md](QRG.md) is the same material at a glance.

## The one rule everything follows

> **The model produces values. You decide what happens with them.**

The model never runs a tool, never picks a path, never takes a route you did not write. Every rule
below exists to keep that true, and where one looks arbitrary, that is usually why.

---

## A whole recipe

```yaml
recipe: go                      # required; must match the file name
summary: Write a Go unit, check it, repair once.   # required; one line
inputs: [task]                  # what `loom run go <words>` fills
model: fast                     # optional; a profile from models.json
options: {temperature: 0.2}     # optional
limits: {tokens: 50000}         # optional
env: {GOFLAGS: -mod=mod}        # optional; added to every tool this recipe runs

steps:
  - id: code
    kind: generate
    instruction_file: context/prompts/go.md
    extract: code_block
    context:
      task: input.task
      rules: {file: context/runbooks/go.md, max_chars: 4000, fit: cut}
    check: {tool: go_check, stdin: code, repair: {attempts: 1}}
    on_fail: failed

  - {id: done,   kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: "did not build"}
```

## Top-level keys

The set is closed. Any other key is an error with its line — a misspelled key that loaded silently
would change what a run does without saying so.

| Key | Required | What |
|---|---|---|
| `recipe` | yes | lower-case letters, digits, underscores. Must equal the file name |
| `summary` | yes | one line, shown by `loom recipes` |
| `inputs` | no | an ordered list of names, or `{name: x, default: y}` |
| `model` | no | a profile name from `models.json` |
| `options` | no | `num_ctx`, `temperature`, `num_predict`, `think` |
| `env` | no | `NAME: value` added to every tool this recipe runs. `LOOM_*` is refused |
| `limits` | no | `steps`, `tokens`, `seconds` |
| `steps` | yes | at least one |

### Limits

| Limit | Default | Cap |
|---|---|---|
| `steps` | 50 | 200 |
| `tokens` | none | none |
| `seconds` | 1,800 | 86,400 |

Over the cap is an error, never a clamp. A recipe that asks for more than it can have should say so
rather than quietly do less.

`tokens` is a run-wide total, and by default there isn't one. Every call is already held to the
model's window by the fit stage, so a total would only let a long batch of small calls die part-way
through. Set `limits.tokens` when you want a spend guard, such as on a paid model: the total covers
every call in the run, child recipes and `foreach` items included, and the call that would start
past it is refused before it is sent.

### Inputs

Every input but the last takes one word; the last takes the rest.

```
loom run go a function that reverses a string
                └──────────── one input: the whole phrase
loom run spec_unit todo TodoItem
                    └──┘ └──────┘ two inputs: one word, then the rest
```

An input with a `default` is optional and is **never filled positionally** — only `--in name=value`
sets it. `-f <file>` or `-f -` appends to the last input, separated by a blank line.

---

## Steps

Every step has an `id` and a `kind`. Two optional keys route it:

| Key | Default |
|---|---|
| `goto` | fall through to the next step in the file |
| `on_fail` | the run fails here, naming the step |

**Routes only go forward.** A `goto` naming an earlier step is refused at load. That is what makes
every run end, and what lets you predict a recipe by reading it top to bottom.

`id`, `input`, `run` and `item` are reserved: they start a reference.

### `generate` — ask the model for a value

```yaml
- id: code
  kind: generate
  instruction: Write the code.        # or instruction_file: path — exactly one
  context: {task: input.task}          # ordered; each becomes a labelled block
  model: coder                         # optional, overrides the recipe's
  options: {temperature: 0.1}
  fills: new_project                   # the reply is JSON for that tool's arguments
  extract: code_block                  # none (default) | code_block
  check: {tool: go_check, stdin: code, repair: {attempts: 1}}
```

- `instruction` is fixed text you wrote once. Data always arrives as a labelled context block,
  never pasted into the instruction — which keeps the System slot comparable between runs.
- `extract: code_block` keeps the first fenced block. Models fence their code even when told not
  to, so this is usually what you want.
- `fills: <tool>` constrains the reply to JSON matching that tool's arguments, and makes each one
  readable as `<step>.<arg>`.

#### `check` and repair

```yaml
check:
  tool: go_check
  stdin: code          # the step's own output — the one place a step reads itself
  args: {mode: {value: strict}}
  repair: {attempts: 1, instruction: "Fix it."}   # 0..3, default 1
```

The check runs the tool over the attempt. On failure the model is given the attempt and the check's
output and asked again, up to `attempts` times. A step that never passes **keeps its last attempt**,
so `on_fail` can carry it to an exit.
A repair that returns the attempt unchanged ends the repairs there: the check would only say the
same thing again.

### `tool` — run a declared tool

```yaml
- id: create
  kind: tool
  tool: new_project
  args: {name: plan.name, kind: plan.kind}
  stdin: code
  env: {VERBOSE: "1"}
```

Output is stdout, with stderr appended under a `[stderr]` marker. A non-zero exit fails the step.

### `choose` — let the model pick a route you wrote

```yaml
- id: route
  kind: choose
  instruction: Decide what this needs.
  default: answer                  # required: where a failed call goes
  goto: done                       # where a recipe-calling choice continues
  choices:
    code:  {when: "it asks for a program", recipe: go, inputs: {task: input.q}}
    explain: {when: "it asks how something works", goto: answer}
    none:  {when: "nothing fits", goto: unclear}
```

The model returns one key and a reason; nothing else can come back. `<id>.choice` and `<id>.reason`
are readable after it.

A choice with `goto` routes there. A choice with `recipe` runs it and **continues after this step**,
so the step needs its own `goto`. The step's output is what the child produced.

`default` is required because a failed model call must still have a declared way on.

### `branch` — route on a value, no model

```yaml
- id: pick
  kind: branch
  value: plan.kind
  cases:
    cmd:     build_cmd
    library: {goto: build_lib}
    web:     {recipe: web_project, inputs: {name: plan.name}}
  default: {goto: unsupported}
```

Case keys are literal text, compared exactly after trimming — quote anything that looks like a
number or a boolean. `<id>.value` and `<id>.case` are readable after it.

### `recipe` — call another recipe

```yaml
- id: child
  kind: recipe
  recipe: go
  inputs: {task: input.request}
```

Same run, same budgets, one trace. An input the child declares and the parent has by the same name
passes through without being named. Calls may nest 4 deep.

### `foreach` — run a recipe per item

```yaml
- id: each
  kind: foreach
  items: plan.files
  recipe: write_file
  inputs: {path: item, request: input.request}
  max_items: 20            # 1..100, default 20
  on_item_fail: stop       # stop (default) | continue
```

Items come from a binding: a JSON array uses its elements, otherwise one per line with a leading
list marker (`- `, `* `, `1. `) removed. `item` is available only in this step's `inputs`.

A list that was **cut** by `max_chars` fails the step — acting on the part that survived would do
less than the recipe asked, silently.

Fields after it: `<id>.N.item`, `.status`, `.output`, `.message`.

### `exit` — stop

```yaml
- {id: done,   kind: exit, output: code}
- {id: failed, kind: exit, status: failure, message: "did not build"}
```

`status` is `success` (default) or `failure`. `output` defaults to the most recent step's output.
An exit takes no `goto` or `on_fail`: it is where a path stops.

---

## Bindings

A binding says where a value comes from. Seven forms:

```yaml
task:  input.task                                  # a reference, shorthand
task:  {from: input.task}                          # the same, written out
mode:  {value: Release}                            # literal text
rules: {file: context/go.md}                       # a file under the root
notes: {file_at: input.notes}                      # a file an INPUT names
home:  {env: GOPATH}                               # the run's environment
docs:  {read: context/*.md, k: 3}                  # whole documents
docs:  {find: kb/go, query: input.task, k: 2}      # documents that match
```

`find` is the only form that chooses its own documents. Every other form names what it reads up
front, which is what makes a recipe readable.

### Options on any form

| Option | Default | What |
|---|---|---|
| `max_chars` | 100,000 | cap the text; cutting leaves a visible marker (1..1,000,000) |
| `cut_from` | `end` | which end to drop: `end` keeps the beginning, also `start`, `middle` |
| `fit` | `keep` | what to do when the prompt will not fit — **context items only** |
| `k` | read 5, find 3 | how many documents (`read` and `find` only, max 50) |

### `fit` policies

Applied in this order when a prompt exceeds the window, biggest item first within each stage:

| Policy | What |
|---|---|
| `keep` | never touched; a prompt that still will not fit fails with the numbers |
| `drop` | removed entirely |
| `squeeze` | deterministic tidying: repeated blank lines, trailing spaces |
| `cut` | trimmed to fit, with a marker |
| `summarize` | the model compresses it — the only one that costs a call |

The free deterministic stages run before anything spends a model call.

### `file_at` — the security rule

```yaml
notes: {file_at: input.notes}     # allowed: an input
notes: {file_at: plan}            # REFUSED: the model chose it
```

A path may be named by an **input** only. A step's output, a run value or an item would let a
generated value choose a file. The rule follows the input up every caller: a recipe that passes a
model's output into a child whose input ends up as a `file_at` is refused too.

---

## References

```
input.NAME          a recipe input
run.workspace       the workspace, relative to the root
run.id              this run's id
item                the current foreach item (in that step's inputs only)
STEP                a step's text output
STEP.field          a field of its JSON output
STEP.files.0.path   a number indexes an array
```

Names are lower-case letters, digits and underscores. A step must appear **earlier in the file**,
and a step cannot read its own output — except in its own `check`, where it means the attempt being
checked.

A JSON `null` resolves to empty text, which is what makes `route.choice` empty after a choose took
its default. Anything that is not a string becomes its compact JSON.

### Where a bare string is a reference, and where it is text

| Reference | Literal text |
|---|---|
| `context.*` | `instruction` |
| `args.*`, `stdin` | `env.*` |
| `inputs.*` | `when`, `message`, `summary` |
| `exit.output` | branch case keys |
| `branch.value`, `foreach.items` | `default` values |

Where a field takes a reference, a literal needs the long form:

```yaml
args: {mode: {value: Release}}    # not  mode: Release
```

Getting this wrong is the most common mistake, and the error says exactly what to write.

---

## Paths

`file:`, `read:` and `find:` paths are relative to the root and must stay inside it. An absolute
path, a drive letter, a backslash, or a `..` that climbs above the root is refused **when the recipe
loads** — not when it runs.

---

## What lint checks before anything runs

`loom lint` runs all of this, and `loom run` runs it over the recipes a run can reach.

**Errors** (nothing runs): `routes-forward`, `refs-resolve`, `fields-known`, `tools-exist`,
`tool-args-match`, `literal-values-valid`, `stdin-matches`, `recipes-exist`, `call-inputs-match`,
`file-at-origin`, `call-graph`.

**Warnings** (the run proceeds): `refs-on-path`, `unreachable`, `falls-into-failure`,
`choose-way-out`, `check-own-output`, `files-exist`, `instruction-size`, `unused-inputs`.

`choose-way-out` is an error when a choose has fewer than two choices — one choice is not a choice
— and a warning when none of them leads to a failure exit.

---

## What a recipe cannot do

There is no loop and no agent loop. Routes go forward and a step cannot read its own output, so the
expressible shapes are:

```
generate(fills) -> tool -> generate     a value, used, then built on
choose                                  route among paths you wrote
branch                                  route on a value, no model
foreach                                 fan out over a list
recipe:                                 buy another round of steps
```

That is a deliberate trade. A model does not drive an agent loop reliably, and a recipe that cannot
loop is one you can read and predict.
