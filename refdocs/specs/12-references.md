# 12 — References and bindings

Every field that names a value uses this one grammar. One grammar means one parser, one resolver
([30-context.md](30-context.md)), and one set of lint rules — context, tool arguments, stdin, recipe
inputs, and exit output all behave the same way.

## References

```
reference := "input." NAME                  a recipe input
           | "run." NAME                     a run value: run.workspace, run.id
           | "item" ( "." FIELD )*           the current item, inside a foreach step's inputs only
           | STEP ( "." FIELD )*             a step's output, or a field of its JSON output

NAME, STEP := [a-z0-9_]+
FIELD      := [a-z0-9_]+ | [0-9]+            a number indexes a JSON array
```

| Reference | Resolves to |
|---|---|
| `input.task` | The value of input `task` |
| `run.workspace` | The run's workspace, relative to the root (`workspace`, or `--ws`) |
| `run.id` | The run id |
| `code` | The text output of step `code` |
| `plan.name` | Field `name` of step `plan`'s JSON output |
| `files.0.output` | Field `output` of the first element of step `files`' JSON array |
| `route.choice` | The key a `choose` step picked |
| `item` | The current `foreach` item |

`input`, `run`, and `item` are reserved and cannot be step ids.

A field that holds a string resolves to that string. A JSON `null` resolves to empty text (so
`route.choice` is empty after a `choose` step took its default). Any other JSON value resolves to its
compact JSON text. A missing field, or an index past the end of an array, is an error.

## Bindings

A binding is a value source plus options. Seven forms, and `find` is the only one that chooses for
itself which documents to bring:

```yaml
task: input.task                                  # shorthand: a reference (in reference fields only)
task: {from: input.task}                          # the same, written out
mode: {value: Release}                            # literal text
rules: {file: context/csharp5.md}                 # a file under the root
notes: {file_at: input.notes}                     # a file whose path is an input (see Paths)
home: {env: DOTNET_ROOT}                          # a variable from the run's env table
docs: {read: context/runbooks/*.md, k: 3}         # whole documents: a path, a glob, or a list
docs: {find: context/runbooks, query: input.task} # the documents that best match a query (38)
```

### `read`

```yaml
docs: {read: context/runbooks/drain.md}
docs: {read: context/runbooks/*.md, k: 3, max_chars: 8000}
docs: {read: [context/a.md, context/b/*.md]}
```

Paths and globs are relative to the root; `*` and `?` match within one path segment. Patterns are
taken in the order written, each one's matches in path order, duplicates once, at most `k` documents
(default 5, cap 50; the rest are named in the closing note). Each document is preceded by a
`--- path ---` line. With `max_chars`, documents are cut **whole**: a document that
would pass the limit is left out and named in a closing note, because half a document is worse than
one fewer. Only when the first document alone is over the limit is it cut, with the marker.

A pattern that matches nothing is an error when the step runs, and a lint warning before.

### `find`

```yaml
docs: {find: context/runbooks, query: input.request, k: 3}
```

Ranks every document under the directory against the query - BM25, as Ratchet ranks a knowledge base -
and returns the best `k` whole documents, cut whole as in `read`. The query is itself a binding, so it
can be a reference, literal text, a file, or an environment value, with its own `max_chars`. Full
semantics, including the scoring and what the trace records, are in [38-find.md](38-find.md).

### Options, allowed on every form

```yaml
rules: {file: context/csharp5.md, max_chars: 6000, cut_from: end, fit: squeeze}
```

| Option | Meaning |
|---|---|
| `max_chars` | cap the resolved text (1 to 1,000,000; without it, 100,000). Cutting leaves a visible marker and a trace event |
| `cut_from` | where a cut happens: `end` (default, keeps the beginning), `start`, or `middle` |
| `fit` | context items only (elsewhere the recipe does not load): what to do when the prompt does not fit — `keep`, `drop`, `squeeze`, `cut`, `summarize` ([37](37-fit.md)) |
| `k` | `read` and `find` only: at most this many documents (`read` 5, `find` 3 by default) |

## What a bare string means

A bare string is a **reference** in fields that name values, and **literal text** in fields that
are text. The field decides, and it is always one or the other:

| Bare string is a reference | Bare string is literal text |
|---|---|
| `context.*` | `instruction` |
| `args.*` | `env.*` |
| `stdin`, `check.stdin` | `when` |
| `inputs.*` (recipe, choose, branch, foreach) | `message`, `summary`, `description` |
| `exit.output` | `default` values |
| `branch.value`, `foreach.items` | `branch` case keys |

Reference fields also take the long form, so a literal is always possible there:
`args: {mode: {value: Release}}`. Text fields are plain text only; `{value: ...}` in one is an error.

The lint catches the common mistake. `args: {mode: Release}` reads as a reference to a step named
`Release`, which does not exist:

```
recipes/build.yaml:12: args.mode: no step or input named 'Release'.
  To pass the literal text, write: mode: {value: Release}
```

## Paths

`file:` and `read:` paths are relative to the root and must stay inside it. An absolute path, a drive
letter, or a `..` that climbs above the root is refused when the recipe loads. A path that is valid
but missing is an error when the step runs, and a lint warning before.

### `file_at`: a path that is an input

```yaml
inputs:
  - {name: notes, default: .session/context.md}
  - question
steps:
  - id: answer
    kind: generate
    instruction: Answer it.
    context:
      question: input.question
      session: {file_at: input.notes, max_chars: 5000, fit: cut}
```

`harness run r --in notes=scratch/build.md why did it fail` switches the file without editing the
recipe. The path gets the **same** containment check as `file:` - `RootedPath.Parse` - but when the
step runs rather than when the recipe loads, so `files-exist` cannot check it beforehand.

The reference must be an `input.*`. Anything else - a step, a step's field, `run.*`, `item` - is
refused at load:

```
context.doc: 'file_at' takes an input, such as file_at: input.notes (got 'plan', which the model could choose)
```

That restriction is half the safety argument. The other half is at the call site: a caller fills a
child's inputs from any binding, so `inputs: {file: plan}` would hand the model's output to the
child's `file_at`. The `file-at-origin` lint rule follows every such input up the call graph - a
pass-through by name counts - and refuses a call site that feeds it anything but an input of its own
(which then carries the same obligation upward), a literal `{value:}`, or the child's default:

```
step 'read': recipe 'child' reads a file named by its input 'file' (file_at), so 'file' must come
from an input or a literal {value: ...}, not 'plan', which the model could choose
```

Both checks run before any step does, so the model can no more choose a file to read than it could
with a literal `file:`. `RecipeWalk.Bindings` hands the path over as an ordinary reference, so
`refs-resolve` and `unused-inputs` cover it without knowing `file_at` exists. Built in `Bindings.cs`
(`FileAtBinding`), `Parsing/BindingParser.cs`, `Context/Sources.cs` (`FileAtSource`) and
`Lint/Rules.cs` (`FileAtOrigin`); tested in `FileAtBindingTests`, `FileAtOriginTests` and
`OperatorInputTests`. The call-site half was found by an adversarial review of these docs, which
reproduced the hole with a clean lint and a run that read the file.

## Availability

A reference must name a value that exists **when the step runs**:

- `input.x` — `x` must be a declared input of this recipe.
- `step` — `step` must appear **earlier** in the file. Routes only go forward, so a later step has
  never run. A step cannot read its own output, except in its own `check` (`check.stdin`,
  `check.args`), where it means the attempt being checked.
- `step` on a path not taken — possible when a route skips the step. The lint reports it as a
  warning ([22-lint.md](22-lint.md)); at run time it is an error naming the step.
- `step.field` — where the fields are known statically, the lint checks them: a `fills` step has its
  tool's argument names, `choose` has `choice` and `reason`, `branch` has `value` and `case`, and
  `foreach` has an index and then `item`, `status`, `output`, or `message`. A plain `generate` step
  and a text tool have no fields; an `output: json` tool's fields are checked when the step runs.
- `item` — only inside a `foreach` step's `inputs`.
