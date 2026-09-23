# AGENTS.md — orientation for agents working in this repo

**loom**: a recipe engine for local and hosted models, in Go, on Linux. The operator writes the
steps; at each step the model produces a **value** — text, JSON for a tool's arguments, or a choice
from a list the operator wrote — and the engine decides what happens with it.

New here as a human? Start with [README.md](README.md). This is a port of a C# engine whose design
specs are in [refdocs/specs/](refdocs/specs/); they are the source of truth for *intent*, the code
is the source of truth for *behaviour*, and [refdocs/specs/PORTING.md](refdocs/specs/PORTING.md)
records where the two deliberately differ. [PLAN.md](PLAN.md) has the decisions and what was
measured on this machine.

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
make check      # gofmt, vet, tests - what must pass before a commit
make build      # -> bin/loom
./bin/loom lint --root .
```

`make check` runs gofmt first on purpose: a formatting failure that arrives after the tests is easy
to miss in the scrollback.

## Conventions that are not negotiable

- **Comments say why, not what.** The code says what it does. A comment earns its place by
  recording a decision, a measurement, or a trap.
- **Measured facts are quoted with their numbers.** This repo prefers "48,210 documents took 12.1s
  and 1.12 GB" to "large corpora are slow". If you measure something, write the number down in
  [PLAN.md](PLAN.md).
- **Loading never panics at the operator.** Problems carry a file, a line and a message; one broken
  recipe does not hide the others.
- **Prove it by running it.** Milestone 1's nine items were each run, not reasoned about. The
  process-group kill has a test that starts a grandchild and checks it never wrote its marker.
- **A test that cannot fail is not a test.** When you fix a bug, check the new test against the
  unfixed code first.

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
