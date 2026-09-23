# 10 — Recipe format

A recipe is one YAML file in `recipes/` (`.yaml`, or `.yml`). It is written by the operator and
read by [20-recipe-model.md](20-recipe-model.md). Every key below is the complete set: anything
else is rejected with its line number.

## Top level

```yaml
recipe: csharp                      # required. Must equal the file name: recipes/csharp.yaml
summary: Generate C# 5, compile it, repair once.   # required. One line, shown by `harness recipes`

inputs:                             # optional. Ordered.
  - task                            #   shorthand: a required input
  - {name: style, default: compact} #   long form: optional, with a default

model: native                       # optional. Default model for every step
options:                            # optional. Default model settings for every step
  num_ctx: 16384
  temperature: 0.2
  num_predict: 2048
  think: false                      #   models that reason separately; shown on stderr, never output

env:                                # optional. Added to the env table for every tool in this recipe
  DOTNET_NOLOGO: "1"

limits:                             # optional. Over a cap is an error, not clamped
  steps: 20                         #   default 50,    cap 200
  tokens: 40000                     #   default 200000, cap 10000000
  seconds: 600                      #   default 1800,  cap 86400

steps: [ ... ]                      # required, at least one
```

### How inputs are filled

From the command line, `harness run csharp a function that reverses a string`: every input except
the last takes one word; **the last takes the rest**. With one input, the whole text is that input.
From a calling recipe, inputs are mapped by name (see the `recipe` step).

By name, `--in name=value`, repeatable and in any order. Named inputs are filled first; the words then
fill what is left, by the rule above. The value is split at the first `=`, so it may contain one.

**An input that declares a `default` is never filled positionally.** A default means optional, and
`--in` is how an optional input is set. Without this rule a leading optional input swallows the first
word and its default can never apply - `harness run notes which package broke it` read the file
"which". Words with nowhere left to go are an error naming `--in`, not silently dropped, and so is
`--in` for an input the recipe does not declare.

`-f <file>` and `-f -` append to the recipe's **last** input, named or not, separated by a blank
line.

A required input with no value is an error before any step runs.

### Which model and settings a step uses

Most specific wins:

```
step model/options  >  CLI -m / --ctx  >  recipe model/options  >  harness.json / environment
```

A step that names its own model keeps it even when the operator passes `-m`. That is on purpose: a
recipe that routes with a small model and writes code with a large one should not collapse to one
model because of a flag. Anything not named by a step follows the operator.

## Steps: the common keys

Every step has:

```yaml
- id: code          # required. Unique in this recipe. [a-z0-9_]+
  kind: generate    # required. generate | tool | choose | recipe | exit | foreach | branch
  goto: done        # optional. Where to go on success. Default: the next step in the file
  on_fail: failed   # optional. Where to go on failure. Default: the run fails here
```

**Routes only point forward.** `goto`, `on_fail`, `choose`, and `branch` targets must name a step
that appears later in the file. Every recipe therefore ends.

**Falling through** to the next step is the default. Put `exit` steps where a path should stop.

## Step kinds

### `generate` — the model writes

```yaml
- id: code
  kind: generate
  instruction: |                        # System slot. Literal text. Exactly one of these two:
    Write a complete C# 5 compilation unit for the task.
    Output only the source.
  # instruction_file: context/prompts/csharp.md

  context:                              # Input slot. Name -> binding. Order is kept
    task: input.task
    rules: {file: context/csharp5.md, max_chars: 6000}

  model: native                         # optional override
  options: {temperature: 0.1}           # optional override, merged over the defaults

  fills: new_project                    # optional. Output must be JSON for this tool's arguments
  extract: code_block                   # optional. none (default) | code_block: the output is the
                                        #   first fenced block of the reply, or the reply if it has none

  check:                                # optional. See 42-check-repair.md
    tool: csc_check
    stdin: code                         #   the step's own id = its latest attempt
    args: {}                            #   optional, as in a tool step
    repair:
      attempts: 1                       #   0 to 3. Default 1
      instruction: |                    #   optional, or instruction_file. Default: the step's instruction
        Your previous attempt failed the check. Fix exactly what it reported.
```

Output: the model's text. With `fills`, also a parsed JSON object whose fields are addressable as
`code.<field>`.

Fails when: the context does not fit the window after its `fit` policies ([37](37-fit.md)), the model
call errors, `fills` output does not parse, or the check still fails after the last repair.

### `tool` — a declared tool runs

```yaml
- id: build
  kind: tool
  tool: build_project                   # a name from tools/tools.yaml
  args:                                 # tool argument -> binding
    name: plan.name
    configuration: {value: Release}
  stdin: code                           # optional binding piped to the process
  env:                                  # optional, this step only
    VERBOSE: "1"
```

Output: stdout, with stderr appended under a `[stderr]` line if there was any.
Fails when: the exit code is not 0, or the tool times out.

### `choose` — the model picks one route

```yaml
- id: route
  kind: choose
  instruction: Decide what this request needs.
  context:
    request: input.request
  model: phi3:mini                      # a small model is usually enough to pick from a list
  options: {num_ctx: 4096}              # optional, as in generate
  choices:                              # key -> when + exactly one of goto / recipe
    question: {when: "a question; no code changes", goto: answer}
    edit:     {when: "change existing code",        recipe: edit_file}
    new_file: {when: "add a new file or class",     recipe: add_file,
               inputs: {request: input.request}}
    none:     {when: "none of the above",           goto: unclear}
  default: unclear                      # required. Used if the model call fails
```

The model returns one key and a short reason; nothing else can come back. Always include a way out
such as `none` — a closed list forces a pick even when nothing fits.

Output: the chosen key, with `route.choice` and `route.reason` addressable.
A choice with `recipe:` runs that recipe as if it were a `recipe` step, then continues after the
`choose` step (or at its `goto`).

### `recipe` — call another recipe

```yaml
- id: add
  kind: recipe
  recipe: add_file
  inputs:                               # child input -> binding. Omitted inputs are passed
    request: input.request              #   through by name when the parent has one
```

Runs in the same run: same env table, same budgets, one trace. Output: the child's exit output.
Fails when: the child ends in a failure exit.

### `foreach` and `branch`

Run a recipe once per item of a list, and route on a value without the model. Both are specified in
[47-step-foreach.md](47-step-foreach.md) and [48-step-branch.md](48-step-branch.md).

### `exit` — stop this path

```yaml
- {id: done, kind: exit}                                         # success
- {id: done, kind: exit, output: code}                           # success, printing `code`
- {id: failed, kind: exit, status: failure, message: "did not compile after one repair"}
```

`status` is `success` (default) or `failure`. `output` is a binding; default is the most recent
step output. An exit has no `goto` or `on_fail`. In a called recipe, the exit ends the child and
hands `output` and `status` back to the parent.

## Complete examples

### An Oracle recipe: generate, check, repair

```yaml
recipe: csharp
summary: Generate C# 5 for a task, compile it with csc, repair once.
inputs: [task]
model: native
options: {num_ctx: 16384, temperature: 0.2}

steps:
  - id: code
    kind: generate
    instruction_file: context/prompts/csharp.md
    context:
      task: input.task
      rules: {file: context/csharp5.md, max_chars: 6000}
    check:
      tool: csc_check
      stdin: code
      repair: {attempts: 1}
    on_fail: failed

  - {id: done,   kind: exit, output: code}
  - {id: failed, kind: exit, status: failure, message: "did not compile after one repair"}
```

### An execution chain: the model fills values, tools do the work

```yaml
recipe: new_project
summary: Create and build a project from a plain-language request.
inputs: [request]

steps:
  - id: plan
    kind: generate
    instruction: Choose a project name and template for this request.
    context:
      request: input.request
      guide: {file: context/new-project.md}
    fills: new_project

  - id: create
    kind: tool
    tool: new_project
    args: {name: plan.name, template: plan.template}

  - id: build
    kind: tool
    tool: build_project
    args: {name: plan.name}
    on_fail: failed

  - {id: done,   kind: exit, output: build}
  - {id: failed, kind: exit, status: failure, message: "project did not build"}
```

### Routing with a small model

```yaml
recipe: triage
summary: Send a request to the recipe that handles it.
inputs: [request]

steps:
  - id: route
    kind: choose
    model: phi3:mini
    instruction: Decide what kind of work this request is.
    context:
      request: input.request
      guide: {file: context/triage.md}
    choices:
      question: {when: "a question; no code changes", goto: answer}
      new:      {when: "create a new project",        recipe: new_project}
      code:     {when: "write a standalone snippet",  recipe: csharp,
                 inputs: {task: input.request}}
      none:     {when: "none of these fit",           goto: unclear}
    default: unclear
    goto: done

  - id: answer
    kind: generate
    instruction: Answer the question briefly.
    context: {request: input.request}

  - {id: done,    kind: exit}
  - {id: unclear, kind: exit, status: failure, message: "request did not match a known path"}
```
