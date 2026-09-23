# 01 — Glossary

Each term means exactly this, in every spec and in the code.

| Term | Meaning |
|---|---|
| **operator** | The person running `harness`. The only source of trusted instruction. |
| **model** | The one language model a step talks to. A step may name a different model than the default. |
| **root** | The local-harness directory. All paths in recipes and tools are relative to it. See [13-layout.md](13-layout.md). |
| **recipe** | A YAML file in `recipes/` describing ordered steps. Identified by its `recipe:` name. |
| **step** | One unit of work in a recipe. Has an `id` unique within the recipe and a `kind`. |
| **step kind** | One of the closed set: `generate`, `tool`, `choose`, `recipe`, `exit`, `foreach`, `branch`. |
| **tool** | A command declared in `tools/tools.yaml`. Only declared tools can run. |
| **runbook** | A markdown file in `context/`, written by the operator, bound into a step as context. |
| **input** | A named value given to a recipe when it runs: from the command line, or from a calling recipe. |
| **output** | What a step produced: text, and for JSON-producing steps a parsed value. Stored under the step's id. |
| **reference** | A name for a value: `input.task`, `plan`, `plan.name`. Grammar in [12-references.md](12-references.md). |
| **binding** | A reference, literal, file, environment variable, set of documents (`read`), or search of a directory (`find`), plus options such as `max_chars`, resolved to text when a step runs. |
| **context** | The named bindings a step places in the model's Input slot. |
| **instruction** | The operator's text for a step. Goes in the System slot, verbatim. |
| **fills** | A `generate` option: the model's output must be JSON matching a named tool's arguments. |
| **check** | A tool that judges a `generate` step's output. Exit code 0 means pass. |
| **repair** | Re-running a `generate` step after a failed check, with the failure added to its context. Bounded by `attempts`. |
| **route** | Where a run goes next: `goto`, `on_fail`, a `choose` option, or falling through to the next step. |
| **run** | One execution of one recipe, including any recipes it calls. Has a run id and a trace. |
| **workspace** | The directory tools work in for a run, relative to the root; `--ws` chooses it. |
| **fit** | Making a step's context fit the model's window, by each item's declared policy. See [37-fit.md](37-fit.md). |
| **scope** | The position of a step inside nested recipe calls, e.g. `triage/route > edit_file/code`. |
| **run state** | Everything a run holds: inputs, step outputs, the environment table, budget counters. |
| **env table** | The environment variables every tool process in a run is started with. See [33-env.md](33-env.md). |
| **export** | A `NAME=value` line a tool writes to `$HARNESS_ENV`, adding to the env table for later steps. |
| **budget** | A run-wide limit: steps, model tokens, wall-clock seconds, call depth. |
| **trace** | The events of a run: one per decision or resource spent, shown live and written with `--trace`. See [51-trace.md](51-trace.md). |
| **problem** | A load or lint finding with file, line, message, and severity. |
