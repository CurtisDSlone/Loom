# new-engine specs

Pseudocode and contracts for the engine, written before the code. Each file describes **one unit**:
what it does, what it depends on, what it provides, and how it fails. A unit may use another only
through the interface that unit's spec declares.

## What the engine is

One operator, one model. The operator writes **recipes**: ordered steps in YAML. The engine runs
a recipe step by step. At each step the model produces **values** (text, JSON, or a choice among
listed options), and the engine decides what happens with them: insert them into a declared
**tool**, pipe them to a **check**, or follow a route the recipe wrote. The model never calls a
tool and never picks a step the recipe did not offer.

Context is assembled per step from **bindings** (a recipe input, an earlier step's output, a
runbook file) and placed in the model's Input slot, labeled; the recipe's instruction goes in the
System slot. Every run writes a **trace** so context use and model decisions can be measured.

## Reading order

| File | Unit |
|---|---|
| [00-principles.md](00-principles.md) | The composability contract every unit follows |
| [01-glossary.md](01-glossary.md) | Terms, used the same way everywhere |
| **Formats** — what the operator writes | |
| [10-format-recipe.md](10-format-recipe.md) | Recipe YAML, with complete examples |
| [11-format-tools.md](11-format-tools.md) | `tools.yaml` |
| [12-references.md](12-references.md) | The one reference and binding grammar used by every field that names a value |
| [13-layout.md](13-layout.md) | Where files live, and how the engine finds the root |
| **Loading** — text to checked models | |
| [20-recipe-model.md](20-recipe-model.md) | Recipe types and loader |
| [21-tools-model.md](21-tools-model.md) | Tool types, loader, and load-time refusals |
| [22-lint.md](22-lint.md) | Static checks across recipes and tools |
| **Building blocks** — used by steps | |
| [30-context.md](30-context.md) | Resolving bindings into labeled documents |
| [31-prompt.md](31-prompt.md) | Assembling the System and Input slots |
| [32-schema.md](32-schema.md) | JSON schemas for `fills` and `choose` |
| [33-env.md](33-env.md) | The run's environment table and exports |
| [34-tool-runner.md](34-tool-runner.md) | Building argv and running a process |
| [35-model-gateway.md](35-model-gateway.md) | The one way a step calls the model: which model, settings, budget, fit |
| [36-tool-gateway.md](36-tool-gateway.md) | The one way a step runs a tool: values, argv, env, exports |
| [37-fit.md](37-fit.md) | Making context fit the window: keep, drop, squeeze, cut, summarize |
| [38-find.md](38-find.md) | `find`: BM25 over a directory of runbooks, as Ratchet ranks a knowledge base |
| [39-index.md](39-index.md) | `harness index`: the postings index that makes a knowledge base searchable |
| **Steps** | |
| [40-step-contract.md](40-step-contract.md) | What every step kind implements |
| [41-step-generate.md](41-step-generate.md) | `generate` |
| [42-check-repair.md](42-check-repair.md) | `check` and bounded repair, used by `generate` |
| [43-step-tool.md](43-step-tool.md) | `tool` |
| [44-step-choose.md](44-step-choose.md) | `choose` |
| [45-step-recipe.md](45-step-recipe.md) | `recipe` (calling another recipe) |
| [46-step-exit.md](46-step-exit.md) | `exit` |
| [47-step-foreach.md](47-step-foreach.md) | `foreach` (a recipe per item) |
| [48-step-branch.md](48-step-branch.md) | `branch` (route on a value, no model) |
| **Running** | |
| [50-engine.md](50-engine.md) | The run loop: state, routing, budgets, depth |
| [51-trace.md](51-trace.md) | Trace events, the live console, the `--trace` file, and totals across runs |
| [60-cli.md](60-cli.md) | `run`, `lint`, `recipes`, `tools`, `trace`, `stats` |
| **Proof** | |
| [70-port-csharp.md](70-port-csharp.md) | Milestone 1 acceptance: the `csharp` recipe end to end |
| [90-open-questions.md](90-open-questions.md) | The operator's decisions, and what is still open |

## Module map

```
Cli (60)
 └─ Engine (50) ─────────────────────────────── run loop, routing, budgets, recipe calls
     ├─ Steps (40-48) ───────────────────────── generate · check/repair · tool · choose · recipe
     │   │                                      · exit · foreach · branch
     │   ├─ Fit (37) ─────────── uses ModelGateway only through ISummarizer
     │   ├─ ModelGateway (35) ──┬─ Prompt (31)
     │   │                      ├─ Schema (32)
     │   │                      └─ Harness.Core: ITextGenerator, GenerationOptions, ContextCheck
     │   └─ ToolGateway (36) ───┬─ Context (30)
     │                          ├─ Env (33)
     │                          └─ ToolRunner (34)
     ├─ Trace (51) ◀──────────── every unit above emits through ITraceSink
     └─ Recipes (20-22) ─────── records, loaders, lint   (the only YAML)
```

Each unit uses only what is below it on its own branch, plus the records from `Recipes` and the
trace interface. Nothing points upward: steps never see the engine, building blocks never see steps,
and `Harness.Core` sees none of the new code. Steps also use `Context`, `Prompt`, and `Schema`
directly for assembling their own prompts.

## Projects

| Project | Holds | Package dependencies |
|---|---|---|
| `Harness.Core` | Exists. Model client, settings, context check | none |
| `Harness.Recipes` | Formats, models, loaders, lint (20-22) | **YamlDotNet** — and only here |
| `Harness.Engine` | Building blocks, steps, engine, trace (30-51) | none |
| `Harness.Cli` | Verbs (60) | none |

Rule: **a third-party package lives in exactly one project.** YAML parsing never leaks past
`Harness.Recipes`; everything downstream sees plain records.

## Build order

Each phase ends with its units' tests passing.

1. **Formats and loading** (10-22). `harness lint`, `recipes`, and `tools` work. No model calls.
2. **Building blocks** (30-37), each tested alone with fakes. Includes the `Harness.Core` changes
   for `format`, `think`, and `/api/show` ([32](32-schema.md), [35](35-model-gateway.md)).
3. **Steps and engine** (40-48, 50-51): every step kind, the loop, the trace.
4. **CLI** (60): `run`, `lint`, `recipes`, `tools`, `trace`, and chat `/compact`.
   → **Milestone 1: the `csharp` port** ([70](70-port-csharp.md)).
5. **The other examples** in [10](10-format-recipe.md) — `new_project` and `triage` — run end to
   end against the real model.

All five phases are built, plus `harness stats` ([60](60-cli.md)), `find` ([38](38-find.md)) and
`harness index` ([39](39-index.md)).
The "verified during the build" table in [90-open-questions.md](90-open-questions.md) lists every
platform claim measured along the way, and its "Spec audit" section lists what changed when these
specs were checked against the code on 2026-09-17.
