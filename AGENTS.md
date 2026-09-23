# AGENTS.md — orientation for agents working in this repo

**loom**: a recipe engine for local and hosted models, in Go, on Linux. The operator writes the
steps; at each step the model produces a **value** — text, JSON for a tool's arguments, or a choice
from a list the operator wrote — and the engine decides what happens with it.

New here as a human? Start with [README.md](README.md). This is a port of a C# engine whose design
specs are in [refdocs/specs/](refdocs/specs/); they are the source of truth for *intent*, the code
is the source of truth for *behaviour*, and [refdocs/specs/PORTING.md](refdocs/specs/PORTING.md)
records where the two deliberately differ. The decisions this port took, and what was measured
along the way, are below.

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

```
cmd/loom/           the binary
CODEINDEX.md        the code map, by what each file is FOR (built by `make index`)
internal/
  pathx/            RootedPath: the one place root escape is checked
  yamlx/            YAML through the node tree; no implicit typing
  recipes/          recipe records, the loader, references and bindings
  tools/            tools.yaml, the load-time refusals, argv building
  lint/             the route graph and the 19 rules
  config/           root discovery and the model profiles
  model/            the providers: openai and claude, behind one interface
  search/           BM25 and the postings index
  engine/           context, prompt, fit, env, tool runner, steps, the run loop, the trace
  cli/              the verbs
refdocs/specs/      the C# engine's design specs, being revised for Go
```

The dependency runs one way: `cli -> engine -> {recipes, tools, model, search} -> {pathx, yamlx}`.

## Working here

```bash
make check                    # gofmt, vet, tests, index freshness - before every commit
make build                    # -> bin/loom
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
wrong or too vague; the convention came here through StoaGraph from the Ratchet harness.

## Conventions that are not negotiable

- **Comments say why, not what.** The code says what it does. A comment earns its place by
  recording a decision, a measurement, or a trap.
- **Measured facts are quoted with their numbers.** This repo prefers "48,210 documents took 12.1s
  and 1.12 GB" to "large corpora are slow". If you measure something, write the number down under
  "Measured" below.
- **Loading never panics at the operator.** Problems carry a file, a line and a message; one broken
  recipe does not hide the others.
- **Prove it by running it.** Milestone 1's nine items were each run, not reasoned about. The
  process-group kill has a test that starts a grandchild and checks it never wrote its marker.
- **A test that cannot fail is not a test.** When you fix a bug, check the new test against the
  unfixed code first.

## Decisions this port took

| # | Decision | Why |
|---|---|---|
| 1 | **Engine only; the Windows tools were not ported** | lcl's 33 PowerShell tools are Windows-domain (csc, cdb/WinDbg, MSVC/Ninja, Ghidra). Most have no Linux meaning |
| 2 | **`kb/` starts empty** | lcl's 30,668 documents are Windows content. loom ships the search engine; the corpus is curated separately |
| 3 | **Spec-faithful, Go-idiomatic** | The specs are the contract. Every security refusal and adversarial-review fix is preserved; the C# class structure is not |
| 4 | **StoaGraph's model config** | A flat array of profiles with `kind`/`model`/`baseUrl`/`apiKey`/`apiKeyEnv`, in place of lcl's nested Ollama-shaped config |
| 5 | **One `openai` kind for every OpenAI-compatible endpoint** | OpenRouter, a local Ollama's `/v1`, and most hosted providers are the same protocol. `claude` is separate because the Messages API is not |
| 6 | **`go_check` is the acceptance proof** | `gofmt -e` then `go vet`: deterministic, offline, and the toolchain is already required to build loom |

## Measured

On WSL2 (Linux 6.6.87.2-microsoft-standard-WSL2), Go 1.26.4 linux/amd64, 2026-09-22.

| Claim | Result | What the code does |
|---|---|---|
| `/v1` constrained decoding | **Works.** `response_format: {type: json_schema, strict: true}` with an `enum` returns valid constrained JSON | `fills` and `choose` are safe on the openai kind |
| `/v1` token accounting | **Works.** `prompt_tokens`, `completion_tokens`, `finish_reason` | The budget and `loom stats` are fed from it |
| `/v1` `options.num_ctx` | **Ignored.** Accepted in the body, no effect | `numCtx` is a per-profile config value the fit stage sizes against, never a per-call negotiation |
| `/api/show` (Ollama only) | `qwen3moe.context_length: 262144`, `capabilities: [tools, completion]` | No `thinking` capability on any installed model, matching lcl's finding |
| Ollama from WSL | `localhost:11434` **fails**; the default gateway works | The README documents `ip route show default \| awk '{print $3}'` |
| Corpus scanning at scale (lcl) | 1,000 documents 0.6s; 9,990 2.4s; 48,210 **12.1s and 1.12 GB** | Over 1,000 documents a `find` is refused until `loom index` has run |
| An index instead (lcl) | 32.6 MB for 30,668 documents, ~230 ms a query | Postings, not cached corpus text |
| Characters per token (Qwen3, lcl) | Prose, code and markdown 3.5+; digit-heavy text as low as 1.6 | `EstimateTokens` charges a token per digit and a third of one per other character |
| A full window on a hosted provider | One maxed Opus prompt is **$4.00** of input | The fit stage is a spending cap, not just a capability limit. A refusal shows `0 model calls` |

## Adversarial pass (2026-09-22)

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

## Traps this port already hit

Each cost real time; none is obvious from reading the code.

- **`filepath.IsAbs` does not recognise `C:\x` on Linux.** A tools.yaml may be authored on Windows,
  so drive letters and backslashes are refused by hand in `pathx`.
- **Go's `$` matches before a final newline.** A tool argument's pattern is anchored `\A(?:...)\z`,
  or a value whose second line is anything at all passes a pattern that looks anchored.
- **A stemmer that is too eager is worse than none.** `string` stemming to `str` does not just miss
  documents, it makes a word match documents that never used it. Only plurals stem.
- **A switch flag that eats the next word loses it.** `--verbose extra` swallowed `extra`; value
  flags are a list.
- **Ollama's `/v1` accepts `options.num_ctx` and ignores it.** The window is configured per profile.
- **A recipe-calling `choose` must return the child's output.** Returning the chosen key made the
  call pointless, and only showed up when a real run answered with the word "code".

## What loom will not have

No agent loop, no model seats, no MCP, no step that lets the model pick a command. Each was argued
through and ruled out in the C# engine's
[90-open-questions.md](refdocs/specs/90-open-questions.md), and the reasons still hold.
