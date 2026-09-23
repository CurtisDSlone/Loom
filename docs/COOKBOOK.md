# Cookbook

How to do things. [QRG.md](QRG.md) is the same surface at a glance, and
[RECIPE_LANG.md](RECIPE_LANG.md) is the recipe format in full.

Everything here assumes the profile is sourced:

```sh
source /path/to/loom/tools/loom-profile.sh
```

Without it, every alias below is `loom <verb>` — `pin` is `loom ctx add`, `q` is `loom ask`.

---

## Put what you just ran in front of the model

```sh
go build ./... 2>&1 | pin build
q "why did it fail"
```

`2>&1` matters: a compiler says the interesting part on stderr, and a bare pipe drops it.

```sh
go test ./... 2>&1 | pin tests
git diff --stat | pin diff
ltool go_check --pin < main.go            # a declared tool, on screen and in the buffer
echo "it only fails on a clean checkout" | pin note     # a typed note
pin notes < NOTES.md                                     # a file
```

## See and prune what it costs

```sh
ctx                # blocks, sizes, token estimate, and the file's path
ctx drop 2         # by number, as listed
ctx clear
ctx edit           # opens $VISUAL / $EDITOR / vi, and waits
```

`.session/context.md` is ordinary markdown. Text you type between blocks is context too — that is
the point of it being a file. Edit it before you ask, not after you have paid for it twice.

`ctx drop` removes exactly what one pin added: the file comes back byte for byte, your own text
untouched.

A pinned block is cut at 4,000 characters with a visible marker. You read the whole thing on your
terminal; the model gets a bounded slice.

```sh
pin log --max 0 < big.log      # pin all of it
pin log --max 800 < big.log    # or less
q --bare "what is a goroutine" # ask with none of it
```

## Ask against a file without pinning it

```sh
q -f err.txt "explain this"
kubectl logs pod | q -f - "what is crashing"
```

`-f` appends to the question for that call only. Nothing is stored.

---

## Sessions: a `session.md` per project

The root's buffer is shared by everything. A project gets its own:

```sh
session workspace/todo/session.md    # point pin, ctx and q at it
session                              # which one is active
session --off                        # back to the root's buffer
```

A template's `session.md` opens with a paragraph saying what the project is, so a question asked
there is answered in the project's terms before anything is pinned:

```sh
session workspace/todo/session.md
cd workspace/todo && go test ./... 2>&1 | pin tests
q "which test is failing and why"
```

The path must end in `.md`, `.markdown`, `.txt` or `.text` and its folder must exist — both checked
when you set it, so a typo cannot aim `pin` and `clear` at source code.

---

## Get the result into a file

```sh
lgen go a function that reverses a string > reverse.go
```

`lgen` is `loom run --quiet`: the result alone on stdout, progress suppressed. Plain `lrun` also
works — progress goes to stderr, so a redirect captures only the result either way.

```sh
lrun go a function that reverses a string > main.go 2> progress.log
```

## Run a tool on its own

```sh
ltool go_check < main.go                    # stdin
ltool new_project demo                      # a positional argument
ltool new_project name=demo kind=library    # or by name
ltool spec_status todo
```

Values are checked against the tool's `pattern` and `enum` **before the process starts**, so a bad
one names itself rather than confusing the script:

```
$ ltool new_project BadName
loom: "BadName" is not a valid value for "name" (pattern: ^[a-z][a-z0-9_]{0,30}$)
  usage: loom tool new_project <name> [kind=cmd]
```

`--pin` puts the output straight in the buffer, which is the point of running one by hand:

```sh
ltool go_check --pin < main.go     # look at the failure
q "what is wrong and how do I fix it"
ltool go_check --pin=check < main.go   # under a label you choose
```

A tool cannot see your shell. It gets `PATH HOME LANG TMPDIR USER`, whatever `env_allow` names in
`tools.yaml`, and the `LOOM_*` the engine sets. If a tool needs a variable, declare it.

---

## Write code from a spec

```sh
lspec new todo                                          # a project from templates/go
lspec write todo "one item on a list, with its text and whether it is done"
lspec code todo TodoItem                                # write it in Go, build, commit
lspec review todo TodoItem                              # where code and spec disagree
lspec status todo                                       # new / changed / current
```

The spec lands in `workspace/todo/specs/TodoItem.spec`. **Read it and edit it** — it is a page of
pseudocode, and it is the thing the code is held to.

Git decides a unit's state, never the model:

| State | Means |
|---|---|
| `new` | no source file yet |
| `changed` | the spec moved since the code was committed |
| `current` | it has not |

Change a spec, and `lspec status` says `changed`; run `lspec code` again and it goes back to
`current`.

`lspec review` reads and reports. It writes nothing:

```
$ lspec review todo TodoItem
`if done return "[x] " + text` — the code returns "DONE: " + t.text instead.
```

It is the same model that wrote the code, so it catches what it knows is wrong rather than what it
misunderstood. A second opinion from the same head is worth having; it is not an independent one.

## Add a project template

`templates/go/` is a real directory, so changing what a project starts with is editing a file:

```sh
cp -r templates/go templates/cli
# edit templates/cli/, using {{name}} and {{Name}} where the name goes
# add `cli` to the template argument's enum in tools/tools.yaml
ltool spec_new mytool template=cli
```

---

## Search the knowledge base

```sh
lrun search how do I wrap an error
```

No model call, no tokens: the exit's output *is* the search, so you can see what a corpus would
hand a recipe before paying for the run.

```sh
lindex            # after adding documents
lindex --force    # rebuild even if it looks current
```

Under about a thousand documents a search reads the directory. Past that it needs an index, and
says so rather than stalling.

## See whether the knowledge base earns its window

```sh
lrun ask "how do I wrap an error" --trace t.jsonl
lstats t.jsonl
```

```
retrieval
  ask/answer  kb/go: 4 search(es)
      errors.md          2
      concurrency.md     1
```

A document that never appears is not being found. BM25 is lexical — it matches the words a query
and a document share — so write a document in the words someone would search for. See
[../kb/README.md](../kb/README.md).

---

## Layer a base runbook with supplementals

A base runbook holds what is true of every task of its kind and is read on every call. A
supplemental is pulled only when the task calls for it:

```yaml
context:
  task: input.task
  rules: {file: context/runbooks/go.md, max_chars: 4000, fit: cut}
  supplemental:
    find: context/runbooks/supplemental
    query: input.task
    k: 1
    fit: drop
```

A task about string handling never pays for the goroutine rules. `recipes/gorun.yaml` is the worked
example, and [../context/runbooks/README.md](../context/runbooks/README.md) is the convention.

---

## Measure a run

```sh
lrun go "a function that reverses a string" --trace t.jsonl
ltrace t.jsonl                  # replay it
ltrace t.jsonl --step code      # the exact System and Input, and every reply
lstats t.jsonl                  # totals
lstats traces/                  # or a whole directory
```

`lstats` answers the questions worth asking:

```
checks
  go/code  4 checked · first try 1 (33%) · after repair 1 · never passed 1 · 1.7 attempts per run
```

That split is the argument for or against repair: passing first try and passing after two repairs
cost very different amounts.

```
window pressure
  prompt cut by the server  go/code 1
  cut to max_chars  go/code: rules 3
```

## When the prompt will not fit

The step fails with the numbers before anything is sent — the trace shows `0 model calls`, so a
runaway `read` costs nothing:

```
error: step "code": the prompt is 16271 tokens and the window leaves 15360
       (16384 less a 1024-token reply); every fit policy has been applied
```

Fix it by giving the big item a policy:

```yaml
rules: {file: context/big.md, max_chars: 4000, fit: cut}
docs:  {read: context/*.md, k: 2, fit: drop}
```

Or raise the window for one call: `lrun go ... --ctx 32k`.

---

## Model and window, per call

```sh
lrun go "..." --model best          # a profile from models.json
lrun go "..." --ctx 32k             # or 32768
```

Precedence, most specific first: a step's own `model:` → `--model` → the recipe's `model:` → the
first profile in `models.json`. A step that names its own model keeps it even under `--model`,
because a recipe that routes with a cheap model and writes with an expensive one means both.

```sh
lwhich      # which root, which models, and whether a key is set
```

## Point a profile at another provider

Any OpenAI-compatible endpoint is the same `kind`:

```json
[
  { "name": "fast",  "kind": "openai", "baseUrl": "https://openrouter.ai/api/v1",
    "model": "deepseek/deepseek-v4.1-flash", "apiKeyEnv": "OPENROUTER_API_KEY", "numCtx": 32768 },
  { "name": "local", "kind": "openai", "baseUrl": "http://localhost:11434/v1",
    "model": "qwen3-coder", "apiKey": "ollama", "numCtx": 16384 }
]
```

`numCtx` is a spending cap, not a hardware limit. One maxed frontier-model prompt is dollars of
input, and the fit stage sizes context against this number.

---

## When something is wrong

```sh
llint                  # every recipe and tool, before anything runs
llint go               # just one recipe and what it can call
```

Lint catches it at the line:

```
recipes/broken.yaml
    12  error    routes-forward   step "back": goto names "plan", which is not later in the file
    16  error    refs-resolve     step "back" context.t: no input named "missing" (inputs: task)
```

Exit codes: `0` success, `1` the run failed, `2` nothing ran, `130` interrupted.

```sh
lrun go "..." --verbose            # every prompt, and the reply as it arrives
ltrace t.jsonl --step code         # the exact text a step sent
```

A model that reasons separately streams its thinking to stderr on every run, `--verbose` or not. It
never becomes output or context, so `lrun go ... > main.go` still captures only the code.

If a value that should be text is being read as a reference:

```
args.mode: no step or input named "Release".
  To pass the literal text, write: mode: {value: Release}
```

---

## Recipes worth knowing

| Recipe | What |
|---|---|
| `go` | a Go unit, checked with gofmt and vet, one repair |
| `gorun` | the same, with a base runbook and the supplemental the task calls for |
| `ask` | a question answered with the knowledge base behind it |
| `search` | what the knowledge base would hand a recipe — no model call |
| `triage` | decide what a question needs, then answer it that way |
| `new_go` | scaffold a project from a description |
| `spec_new` / `spec_unit` / `spec_review` | the spec workflow |
