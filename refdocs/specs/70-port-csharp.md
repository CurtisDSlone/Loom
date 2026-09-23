# 70 — Proof: porting `csharp`

**Milestone 1** (the end of build phase 4 in [README.md](README.md)) is reached when this passes.
It exercises loading, lint, context from a runbook, a model call, a check, repair, and the trace —
every unit except `fills`, `choose`, and `recipe`.

## Files to create in the root

```
recipes/csharp.yaml             the recipe from 10-format-recipe.md, "An Oracle recipe"
tools/tools.yaml                with the csc_check entry below
tools/csc_check.ps1             adapted from RatchetBox/Windows/dotnet4-x/tools/csc_check.ps1
context/prompts/csharp.md       the instruction
context/csharp5.md              a runbook: the C# 5 subset, and what csc rejects
```

```yaml
# tools/tools.yaml
timeout: 60s
tools:
  - name: csc_check
    description: >
      Compile a C# 5 compilation unit with the in-box csc.
      Prints OK, or the compiler diagnostics.
    script: tools/csc_check.ps1
    stdin: true
```

Changes to `csc_check.ps1` from the RatchetBox version:
- Keep: reading stdin as bytes and removing a UTF-8 byte-order mark, extracting a fenced code
  block if present, writing the source without a byte-order mark, deleting its temp directory.
- The comment blaming "the host's writer" for a byte-order mark no longer applies: the engine writes
  stdin without one ([34](34-tool-runner.md)). Keep the removal as a guard anyway.
- Replace the `icm_csc_` temp prefix with `harness_csc_`.

`context/csharp5.md` should come from the operator's own knowledge of what C# 5 lacks, not from the
old knowledge base wholesale. The recipe caps it at 6,000 characters, and the trace will show whether
it is cut.

## Acceptance

Each item is checked by running it, not by reading code.

1. **Lint.** `harness lint` reports no errors.
2. **Unit tests.** Every unit's tests pass with no server running, and `harness selftest` passes.
3. **First-try success.**
   `harness run csharp a function that reverses a string` exits 0, and stdout is a compilation
   unit that `csc -langversion:5` accepts.
4. **Repair.** A task that invites C# 6 syntax —
   `harness run csharp a Person class using string interpolation and expression-bodied members` —
   shows in its trace a failed first check, a repair, and either a passing second check or a
   `failed` exit carrying the last attempt. Either outcome passes this item; what is checked is that
   the repair happened and is visible.
5. **Context is measured.** With `--trace t.jsonl`, `harness trace t.jsonl` shows, for `code`: each context item with its
   source, characters, estimated tokens, and cut status; the window; prompt and reply tokens per
   attempt.
6. **The prompt is inspectable.** `harness trace t.jsonl --step code` prints the exact System and
   Input text of each attempt, including the `previous_attempt` and `check_output` blocks on the
   repair.
7. **Nothing leaks.** No environment variable value appears in the trace file.
8. **Interruption.** Ctrl+C during the model call ends the run with exit code 130 and a trace ending
   in `run.finished` with status `failure` and message `interrupted`. Ctrl+C during the check leaves
   no `csc.exe` running.
9. **Budget.** The same recipe with `limits: {tokens: 500}` ends with `budget: tokens` before a
   second model call.

## Result (2026-09-16)

All nine items were run against `native` (Qwen3-Coder-30B-A3B, Q4_K_M) on this machine:

| # | Item | Result |
|---|---|---|
| 1 | Lint | no problems |
| 2 | Unit tests and selftest | all pass |
| 3 | First-try success | "a function that reverses a string": compiled first try; stdout alone compiles with `csc /langversion:5` |
| 4 | Repair | a task that cannot compile (an unreferenced library) showed check #1 failed, repair, check #2 failed, and the `failed` exit. Tasks inviting C# 6 syntax compiled first try: the runbook steered the model |
| 5 | Context measured | `harness trace` shows task ~29 and rules ~441 tokens, 755/16,384 ctx, reply tokens and tok/s per attempt |
| 6 | Prompt inspectable | `harness trace <file> --step code` prints System, Input, and each reply |
| 7 | Nothing leaks | no environment value in the trace file |
| 8 | Interruption | Ctrl+C during the model call and during a tool: exit 130, trace ends in `run.finished` / `interrupted`, the tool's grandchild process is gone |
| 9 | Budget | `limits: {tokens: 500}` ended with `budget: tokens - 816 tokens used of 500` before the second call |

Changes the runs caused: `extract: code_block` on the step (the model fenced its code every time);
`csc_check` passes `/utf8output` and strips its temp path case-insensitively (csc prints `c:\`).

## Comparison worth making

RatchetBox's `Windows/dotnet4-x/transcripts/` hold token counts for the same kind of task under the
Go engine. Running similar tasks here and comparing prompt tokens per step is a direct check of
whether the System/Input layout and the runbook cost more or less than Ratchet's templated prompt
and knowledge-base search.

## Not in milestone 1

`fills`, `choose`, and `recipe` calls came in build phase 5 and were proved by the `new_project`
and `triage` examples against the real model. `foreach`, `branch`, and `read` were specified and
built after the operator's answers, and are covered by unit tests; `find` is specified and not
built ([90](90-open-questions.md)).

The recipe that shipped differs from the 10-format-recipe example in one key: `extract:
code_block` (see Result above).
