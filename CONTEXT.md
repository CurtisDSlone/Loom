# CONTEXT.md — orientation for anyone working in this repo

**loom**: a recipe engine for local and hosted models. You write the steps; at each step the model
produces a **value** — text, JSON for a tool's arguments, or a choice from a list you wrote — and
the engine decides what happens with it.

New here? [README.md](README.md) is how to install and use it. This file is how to work *on* it.

## The one thing to hold

> **The model produces values. The operator decides what happens with them.**

The model never runs a tool, never picks a path, never takes a route nobody declared. Most of the
code exists to keep that true:

| Where | How it holds |
|---|---|
| Tools | Declared in `tools/tools.yaml`. argv is an array, never a shell. Inline-code runners, launchers (`env`, `sudo`, `xargs`, `ssh`, …), `.cmd`/`.bat` and a placeholder as the program are refused **at load** |
| Tool arguments | The model fills values under a JSON schema; `pattern` and `enum` are enforced by constrained decoding **and** re-checked in `BuildArgv` before the process starts |
| Routes | `choose` picks a key the recipe wrote. Routes only go forward; a step cannot read its own output, except its own `check` |
| Paths | `file:`/`read:`/`find:` are literal and root-checked at load. `file_at:` takes an **input** only, and `file-at-origin` follows that input up every caller |
| Writing | Happens in tool scripts. The pattern: **the model supplies a name, the script decides the location** (`tools/new_project.sh`) |

If a change would let the model choose *what runs* or *what is read*, it is a product-defining
change, not a refactor. Say so before making it.

## Layout

The repo root IS a loom root: `recipes/` and `tools/tools.yaml` are here, so `./bin/loom lint` and
`./bin/loom run go ...` work from it with no `--root`. All the Go source is in `loom/`, and
everything beside it is the harness that source runs.

```
loom/               ALL the Go source, and nothing else
  go.mod  Makefile
  cmd/loom/         the binary
  cmd/codeindex/    the code map
  internal/
    pathx/          RootedPath: the one place root escape is checked
    yamlx/          YAML through the node tree; no implicit typing
    recipes/        recipe records, the loader, references and bindings
    tools/          tools.yaml, the load-time refusals, argv building
    lint/           the route graph and the lint rules
    config/         root discovery and the model profiles
    model/          the providers: openai and claude, behind one interface
    search/         BM25 and the postings index
    engine/         context, prompt, fit, env, tool runner, steps, the run loop, the trace
    cli/            the verbs, and the shared context buffer

recipes/            one recipe per file; the file name is the recipe name
tools/              tools.yaml, the scripts it names, and the shell profile
context/            runbooks bound into steps; prompts/ holds instruction files
kb/                 corpora a `find` binding searches
models.json         the model profiles
CODEINDEX.md        what each Go file is FOR (built by `make index`)
bin/  workspace/  .index/     build output, where tools write, and the postings
```

`scratch/` beside the root is untracked working context.

The dependency runs one way: `cli -> engine -> {recipes, tools, model, search} -> {pathx, yamlx}`.

## Working here

Every `make` target runs from `loom/`, and writes its output to the root beside the harness.

```bash
cd loom
make check                    # gofmt, vet, tests, index freshness - before every commit
make build                    # -> ../bin/loom
make index                    # after adding or renaming a file
make find W="cut window fit"  # find code by what it is FOR
./bin/loom lint --root .
```

`make check` runs gofmt first on purpose: a formatting failure that arrives after the tests is easy
to miss in the scrollback. It also fails when [CODEINDEX.md](CODEINDEX.md) is stale, because an
index nobody maintains is a map that lies, and a lying map is worse than no map.

**Before you grep**, run `make find`. It searches what the source says it is *for* — the
`// file-kw:` and `// kw:` markers, and the doc comments keywords are derived from — rather than
the identifiers a compiler sees. Add a `// file-kw:` line when the derived words for a file are
wrong or too vague.

## Conventions that are not negotiable

- **Comments say why, not what.** The code says what it does. A comment earns its place by
  recording a decision, a measurement, or a trap.
- **Measured facts are quoted with their numbers.** This repo prefers "48,210 documents took 12.1s
  and 1.12 GB" to "large corpora are slow". If you measure something, write the number down under
  "Measured" below.
- **Loading never panics at the operator.** Problems carry a file, a line and a message; one broken
  recipe does not hide the others.
- **Prove it by running it.** The acceptance items were each run, not reasoned about. The
  process-group kill has a test that starts a grandchild and checks it never wrote its marker.
- **A test that cannot fail is not a test.** When you fix a bug, check the new test against the
  unfixed code first.

## Design decisions

| # | Decision | Why |
|---|---|---|
| 1 | **One `openai` kind for every OpenAI-compatible endpoint** | OpenRouter, a local Ollama's `/v1`, and most hosted providers are the same protocol. `claude` is separate because the Messages API is not |
| 2 | **`numCtx` is configured, not negotiated** | Some endpoints accept a window option and ignore it, and the fit stage needs a number to size against. On a hosted provider it is a spending cap |
| 3 | **The index stores postings, not corpus text** | Rescoring a whole corpus per query costs gigabytes and seconds; postings are ~18% of the text and a query reads only the documents its own words appear in |
| 4 | **Routes only go forward** | A recipe that cannot loop is one an operator can read and predict, and every run is guaranteed to end |
| 5 | **Only plurals stem** | A wrong stem does not just miss a document, it makes a word match documents that never used it |
| 6 | **Defaults are `.sh → bash`, `.py → python3`** | `python` is absent on modern distributions rather than old. `.ps1` is one line under `interpreters:` when a tools file wants it |

## Measured

On WSL2 (Linux 6.6.87.2-microsoft-standard-WSL2), Go 1.26.4 linux/amd64.

| Claim | Result | What the code does |
|---|---|---|
| `/v1` constrained decoding | **Works.** `response_format: {type: json_schema, strict: true}` with an `enum` returns valid constrained JSON | `fills` and `choose` are safe on the openai kind |
| `/v1` token accounting | **Works.** `prompt_tokens`, `completion_tokens`, `finish_reason` | The budget and `loom stats` are fed from it |
| `/v1` `options.num_ctx` | **Ignored.** Accepted in the body, no effect | `numCtx` is a per-profile config value, never a per-call negotiation |
| Corpus scanning at scale | 1,000 documents 0.6s; 9,990 2.4s; 48,210 **12.1s and 1.12 GB** | Over 1,000 documents a `find` is refused until `loom index` has run |
| An index instead | 32.6 MB for 30,668 documents, ~230 ms a query | Postings, not cached corpus text |
| Characters per token (Qwen3) | Prose, code and markdown 3.5+; digit-heavy text as low as 1.6 | `EstimateTokens` charges a token per digit and a third of one per other character |
| A full window on a hosted provider | One maxed frontier-model prompt is **$4.00** of input | The fit stage is a spending cap. A refusal shows `0 model calls` — the request is never sent |

## Adversarial pass

The security boundary was attacked with the built binary rather than reasoned about.

**Tool declarations — 12 of 12 refused at load:** `bash -c {cmd}`, `sh -c "echo {cmd}"`,
`env {cmd}`, `sudo ls {cmd}`, `python3 -c {cmd}`, `ssh host {cmd}`, `{cmd} arg` (placeholder as the
program), `xargs {cmd}`, `timeout 5 {cmd}`, `node -e {cmd}`, `perl -e {cmd}`, `find . -exec {cmd} ;`.

`find -exec` is not in the launcher list and was caught by the placeholder-position rules anyway,
which is the sign the check generalizes rather than matching known names.

**Values through a legitimate tool — nothing executed.** `; touch X`, `$(touch X)`,
`` `touch X` ``, `&& touch X` and `| touch X` all arrived as literal text. That is the argv-array
guarantee under attack.

**Values against a declared pattern — refused before the process started.** `../../escaped`,
`/tmp/escaped`, `../..`, `a; rm -rf /` and `UPPER`. Only the legitimate name created anything, and
it landed under the workspace.

**Recipe-level escapes — refused at load:** a `file:` climbing above the root, a `file_at:` fed from
a model-produced step output, and a backward `goto` that would have made a loop.

## Traps worth knowing

Each cost real time; none is obvious from reading the code.

- **`filepath.IsAbs` does not recognise `C:\x` on Linux.** A tools file may be authored on Windows,
  so drive letters and backslashes are refused by hand in `pathx`.
- **Go's `$` matches before a final newline.** A tool argument's pattern is anchored `\A(?:...)\z`,
  or a value whose second line is anything at all passes a pattern that looks anchored.
- **A stemmer that is too eager is worse than none.** `string` stemming to `str` does not just miss
  documents, it makes a word match documents that never used it.
- **A switch flag that eats the next word loses it.** `--verbose extra` swallowed `extra`; value
  flags are an explicit list.
- **Converting tokens to characters with a fixed ratio overshoots.** `cut` bisects on the assembled
  prompt instead, because the estimate charges digits differently from letters.
- **A recipe-calling `choose` must return the child's output.** Returning the chosen key made the
  call pointless, and only showed up when a real run answered with the word "code".
- **A defaulted `fills` argument the model omits must still be readable.** It is not in the schema's
  required list, so the model is never asked for it.
- **Skip directories by path, not by name.** Skipping `tools` dropped `internal/tools` from the
  code index — the package holding every load-time refusal.

## What loom will not have

No agent loop, no model seats, no MCP, no step that lets the model pick a command. Routes go forward
and a step cannot read its own output, so the expressible shapes are
`generate(fills) -> tool -> generate`, `choose` to route, `foreach` to fan out, and `recipe:` to buy
another round.

That is a deliberate trade: a local model does not drive an agent loop reliably, and a recipe that
cannot loop is one you can read and predict.
