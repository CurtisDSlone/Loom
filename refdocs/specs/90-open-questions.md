# 90 — Decisions and open questions

The operator answered the first round of open questions on 2026-09-16 and a second round on
2026-09-17. Each entry keeps the question, the answer, and what it became.

## Decided

**1. `foreach`** — *"one item per line as long as we canonicalize this."*
A `foreach` step runs a recipe once per item. Items come from a binding; the text is split into
canonical lines (CRLF to LF, trimmed, blank lines dropped, one leading list marker such as `- ` or
`1. ` removed). A resolved value that is a JSON array uses its elements instead. Spec:
[47-step-foreach.md](47-step-foreach.md).

**2. Search** — *"Could this be separate things like read vs find?"*
Yes: two binding sources. `read` returns whole named documents (a path, a glob, or a list), in name
order, with a `k` cap and whole-document cuts. `find` ranks every document under a directory against
a query and returns the best `k`. Both are built; `find` landed on 2026-09-17 in Ratchet's shape —
*"It should be similar to how Ratchet operates. That way we can have the runbook context and the
ratchet style context that assists in inserting content."* — BM25 with k1 1.5, b 0.75, the same
tokenizer and light stemmer, whole documents, no stopword list. An index came the same day, once
the corpus arrived (17 below). See [38-find.md](38-find.md) and [39-index.md](39-index.md).

**3. `branch`** — *"yes."*
A deterministic step: route on a resolved value matching a listed case, no model. Spec:
[48-step-branch.md](48-step-branch.md).

**4. Values inside instructions** — *"dont understand."*
What it meant: an instruction is fixed text, written once in the recipe. Data such as the task or
a file always goes in labeled context blocks, never pasted into the instruction with a placeholder
like `{{ task }}`. Decision: keep it that way. Instructions stay static, which keeps the System slot
the operator's own words and makes prompts comparable across runs.

**5. A prompt that does not fit** — *"this what the k and max chars related thing in stoagraph, no?
There could be some function that causes compression or simplification of the text to fit."*
Yes. A fit stage runs before every model call: it knows the window, adds up the context, and when it
does not fit applies each item's declared policy — `keep`, `drop`, `squeeze` (deterministic
simplification), `cut`, or `summarize` (the model compresses it). If it still does not fit, the step
fails with the numbers. Spec: [37-fit.md](37-fit.md). The server-side truncation check stays as a
backstop warning.

**6. Code fences** — *"We'll have to test to find best fit."*
Measured: `native` fenced its code in 3 of 3 runs even when told not to. A `generate` step takes
`extract: code_block`, which keeps the first fenced block (or the reply unchanged when there is
none); the `csharp` recipe uses it, and `csc_check` still strips a fence as a guard.

**7. Default temperature** — *"Okay."* No default: a temperature is sent only when a recipe or step
sets one.

**8. Thinking output** — *"Couldnt it just output it via stdout? It doesnt have to record it in
context."* Thinking text is printed live to the terminal as it arrives and never becomes step output
or context. It goes to **stderr**, alongside the progress lines, so that `harness run ... > out.cs`
still captures only the result. A trace file, when requested, records it. `options.think` turns it on
for models that support it.

**9. Role-token check** — *"You decide."*
Built as a warning. Before a call, the engine reads the model's own chat-template tokens (its `stop`
parameters and `<|...|>` markers in its template, from `/api/show`) and warns when a context item
contains one. It changes nothing; it tells the operator that a document contains text the model may
read as a new conversation turn.

**10. JSON arrays in references** — *"include it?"* Yes: a numeric field indexes an array,
`plan.files.0`.

**11. Multi-line exports** — *"okay."* Single-line values only.

**12. Workspaces** — *"snapshot because we can honestly just use git when necessary. We can set a
workspace similar to how ratchet does. But use a relative path to set the workspace."*
No snapshots: git is the rollback tool. The workspace is chosen per run with `--ws <path>`, a path
relative to the root (default `workspace`), created if missing. Tools get it as
`HARNESS_WORKSPACE`; recipes can pass it as `run.workspace`. See [13-layout.md](13-layout.md).

**13. Run retention** — *"I dont think we really need runs. That was a see the steps thing."*
No `runs/` directory, no index of runs, no `harness runs`. A run shows its steps live on stderr
(`--verbose` adds every prompt and reply). `--trace <file>` writes the event stream as JSONL for
measuring, and `harness trace <file>` renders one. Export files live in a temp directory deleted when
the run ends. See [51-trace.md](51-trace.md).

**14. Which interpreter** — *"maybe we establish what to use for filetypes?"*
`tools.yaml` gains `interpreters:`, mapping a script extension to its command and argument style.
Defaults: `.ps1` → `powershell ... -File` with `-name:value`; `.py` → `python`; `.sh` → `bash`, both
with `--name=value`. Switching `.ps1` to `pwsh` is one line. See [11-format-tools.md](11-format-tools.md).

**15. `harness stats`** — *"okay."* Built on 2026-09-17: `harness stats <trace files, folders, or
patterns>` totals saved runs — outcomes, per-step time, tokens and window use, check pass rates,
choice and case distributions, tools, window pressure, and failure messages. See
[51-trace.md](51-trace.md) and [60-cli.md](60-cli.md).

**16. Chat history** — *"a lot of it should be one-shot use ... unless we use /clear or /compact."*
`harness chat` gains `/compact`: the model summarizes the conversation so far and the summary
replaces the history.

**17. The knowledge base** — *"I want to port the content from `ollama_ICM_Code` to her. All the cpp
and maybe relevant dotnet-4x content. I am also interested in getting the `refs/`, `win32/`,
`sysinternals/` etc. I just never got around to structuring it."* Asked how much: *"all of it"*, and
asked whether the gaps should be filled: *"yes — code-quality, sysinternals, extra win32 areas."*
So `kb/` holds 30,668 documents, 178 MB, in nine corpora a recipe can search on its own
(`kb/win32` 16,819, `kb/cppref` 6,640, `kb/errors` 2,539, `kb/dotnet4x` 67, and the rest).
`recipes/search.yaml` and `recipes/ask.yaml` use them.

What was left behind, and why: `refs/cpp-book` (336 MB of one book), the PDFs (172 MB, not text),
the bundled binaries, the Diablo II and mistral-action-path trees (not this work),
`cppreference-doc` (`kb/cppref` is byte-identical to the markdown already converted), and ~914 MB of
`.git`. `Documents/RatchetBox` is the authoritative copy of the overlapping content: it is a git
ancestor of the other tree with a zero-byte content diff.

**18. Seats and embeddings** — *"So should we do seats again? Bring back the embeddings?"*
Neither, for now. An embedding pass over 30,668 documents costs a model load and a vector store for
a retrieval problem BM25 answers in 230 ms, and seats were the piece of StoaGraph this engine was
built without. Index first, and measure whether the retrieval is actually wrong before adding a
second way to be wrong. The recommendation was accepted.

**19. Where the index lives** — the operator chose `.index/` under the root, built by
`harness index`, over a cache in `%LOCALAPPDATA%` or an index built on demand during a run. It makes
the index visible, deletable and portable with the corpus, and keeps a model call from waiting behind
a 60-second walk. It also amends the "a run writes nothing under the root" rule to name the one verb
that does ([13](13-layout.md), [39](39-index.md)).

**20. The Sysinternals binaries** — *"I would like to pull the `bins/` dir into tools so we can set
those up for usage."* Then, on the .NET items in it: *"I think we could probably remove the .net
items in `bin/` to be added. They seem old and not relevant to my work."* So `tools/bin/sysinternals/`
held 16 executables (7.4 MB) and seven of them were declared in `tools/tools.yaml`; the .NET-era
items were left out. Setting the rest up was deferred: *"We will focus on the tool set up and
building later."* Undone when the harness was made ready to publish: *"then remove these items from
the tools.yaml"* — the seven declarations went, `recipes/inspect.yaml` went with them because it was
nothing else, and `tools/bin/` is not tracked.

## Still open

Nothing on the Sysinternals binaries: they were removed rather than extended. Every unit in
these specs is built and tested.

## Closed without measuring

- **Thinking models** (8): wired and unit-tested, and left there. None of the installed models
  (`native`, `qwen3-coder`, `mini32k`, `phi3:mini`, the Huihui GGUF) lists the `thinking`
  capability, and the operator decided on 2026-09-17 not to chase it: *"We dont have to worry about
  thinking mode."* The code path stays — `think` is sent only to a model that lists the capability
  — so pulling a thinking model later is the only step needed to try it.

## Verified during the build

Measured on this machine (Windows 11 26200, Windows PowerShell 5.1.26100, .NET SDK 10.0.401,
Ollama 0.34.0, YamlDotNet 18.1.0) by the platform-verification pass on 2026-09-16.

| Claim | Result | What the code does |
|---|---|---|
| YamlDotNet's node API under NativeAOT | **Confirmed.** No IL2xxx/IL3xxx warnings; output identical. A BOM left in the string is not stripped | Node API and parser only; the loader trims a BOM ([20](20-recipe-model.md)) |
| PowerShell abbreviations run as code | **Confirmed**: `-c`, `-co`, `-com`, `-e`, `-en`, `-ec`, `-enc` all run code; `-f`/`-fi` mean `-File`; a bare first token runs as a command; an unknown leading switch drops into command mode | Allowlist of switches before `-File` ([21](21-tools-model.md)) |
| Minimal Windows environment | `powershell -File` needs only `SystemRoot`; csc needs `SystemRoot` + `TEMP`/`TMP`; `dotnet build` needs `TEMP`, `APPDATA`, `ProgramFiles`, and `LOCALAPPDATA` (NuGet audit). Forwarding a pwsh `PSModulePath` breaks 5.1 | Base set of 14 names, no `PSModulePath` ([33](33-env.md)) |
| Export-file encodings | `>>` and `Out-File` write UTF-16 LE; `Add-Content` writes ANSI 1252; `Add-Content -Encoding utf8` writes UTF-8 with BOM; mixed writers produce mixed-encoding files; `Set-Content` overwrites | Per-line decoding ([33](33-env.md)) |
| `"` and trailing `\` through `ArgumentList` into `-File` | **Confirmed** byte-exact, including `$(...)`, backticks, `;`, and a leading `-`. Without `-File`, `$(...)` is evaluated | Always `-File` |
| `[switch]` / `[bool]` under `-File` | `[switch]` binds only bare (`-flag`); every `-flag:value` form errors. `[bool]` cannot be set at all. `-name:` followed by another token swallows it | Booleans become a bare switch or nothing; empty values are omitted ([34](34-tool-runner.md)) |
| Redirected stdout encoding | Code page 437 unless the script sets `[Console]::OutputEncoding`; `$OutputEncoding` has no effect; stdin via `$input` cannot be fixed; a BOM-less `.ps1` is read as ANSI | Lint warns; scripts set encodings after `param()` |
| Killing the tree stops `csc.exe` | **Confirmed** with `Kill(entireProcessTree)`; a kill-on-close job object also catches orphans | Both ([34](34-tool-runner.md)) |
| `pattern` and property order in `format` | **Confirmed** both. An unbounded quantifier the model disagrees with runs to `num_predict` | Reason-first schemas; `num_predict` always sent ([32](32-schema.md)) |
| Separate `thinking` field | **Not measured**: no thinking-capable model is pulled. `think: true` to a model without the capability is an HTTP 400 ("does not support thinking"); `think: false` is accepted (checked 2026-09-17 with `phi3:mini`) | `think: true` sent only when `/api/show` lists `thinking`; `think: false` sent as written ([35](35-model-gateway.md)) |
| Default window and truncation | Default 4096; changing `num_ctx` reloads the model (~25 s). An oversized prompt keeps 4 head tokens plus a tail, reporting `num_ctx/2+2`. Prompt + reply over the window shifts context with no signal | Window always sent; reply reserve always sent; fit before the call ([37](37-fit.md)) |
| Characters per token (Qwen3) | Prose, C#, and markdown: 3.5 or more; digit-heavy text: as low as 1.6 | Fit counts digits as a token each, the rest at 3.2 ([37](37-fit.md)) |

## Measured on 2026-09-17, sizing the knowledge base

| Claim | Result | What the code does |
|---|---|---|
| What Ratchet's "indexing system" is | Manifests for routing, plus `.index/` caches of a corpus's **text**, fingerprinted `count:mtime`. Not an inverted index: BM25 rescores the whole corpus per query | The harness stores postings instead, with the same fingerprint rule ([39](39-index.md)) |
| Scanning at scale | 1,000 documents 0.61–0.66 s; 9,990 2.3–2.5 s; 48,210 **12.1–12.8 s and 1.12 GB** | A search over the 1,000-document cap needs an index |
| An index instead | 32.6 MB for 30,668 documents (18% of the text); a whole `harness run search` in **~230 ms**, process start included; all nine corpora build in 7 s warm, 58.6 s for the first cold build of `kb` | [39-index.md](39-index.md) |
| BM25 at corpus scale | `how do I P/Invoke GetWindowText` matched **8,627 of 24,537** documents, top scores 14.3 / 14.2 / 14.1 — "how", "do" and "i" outweighing the words that meant something | A word in more than a tenth of a corpus of 50 or more does not score while a rarer one is on offer ([38](38-find.md)) |
| Sysinternals output encodings | `handle`, `pslist`, `streams`, `Coreinfo` write UTF-16 **with** a byte-order mark; `sigcheck` writes it **without** one; `strings` writes UTF-8 | A tool declares `encoding:`; .NET detects a mark, so the mark-less case is the one that needed it ([11](11-format-tools.md), [34](34-tool-runner.md)) |

## Measured in milestone 1

- **Code fences** (6): `native` fenced its code in 3 of 3 runs despite the instruction. The
  `csharp` recipe uses `extract: code_block`.
- **Model switching**: a recipe that routes with `phi3:mini` and writes with `native` pays a model
  reload (~25 s) on each switch on this 8 GB card. Per-step models are worth it when the routing
  model is much cheaper per call, or when steps of one model run in a row.

## Adversarial review (2026-09-17)

Four reviewers (loading, run, security, edge cases) and a skeptic per reviewer checked the built
code against these specs. 32 findings; 31 confirmed, 1 uncertain; all fixed, each with a regression
test (`ReviewRegressionTests` in the Recipes and Engine test projects). The rules they added:

- **A program name that resolves to `.cmd`/`.bat` is refused at run time**, and an extensionless
  name is tried only with PATHEXT extensions ([34](34-tool-runner.md)).
- **Interpreters are checked by position, not by a flag list**: a value before the script, a code
  flag in any attached form (`-pe`, `/cecho`), a launcher (`env`, `ssh`, ...), or any placeholder
  after `cmd` is refused. A whole-token value that could be read as an option is warned about
  ([21](21-tools-model.md)).
- **A token whose placeholder has no value is dropped whole**; a NUL in a value is refused ([34](34-tool-runner.md)).
- **A reply cut off mid-stream is an error**, as is a dropped connection or a malformed frame ([35](35-model-gateway.md)).
- **JSON from models and tools is parsed strictly**: duplicate keys fail the reply, not the run;
  enum values carry the argument's type ([32](32-schema.md)).
- **Patterns use JSON Schema end anchors**: `$` does not match before a final newline.
- **The summarizer sizes chunks with the same estimate as the budget**, at most 8 chunks, and names
  what it left out ([37](37-fit.md)).
- **A foreach list that was cut fails the step**; an item whose inputs cannot be built is that item's
  failure ([47](47-step-foreach.md)).
- **A step keeps its output when a repair cannot run or a tool writes a malformed export.**
- **Terminal output is cleaned** of control and bidi characters that come from models and tools.
- Export files: UTF-16 BE and whitespace-only lines; a uniquely named temp directory.
- Loading: absurd durations are problems, not crashes; cycles are reported on their members.
## Spec audit (2026-09-17)

Every spec was read against the code after the build. Behavior matched in all but one place;
most differences were interface listings and pseudocode written before the code, which were
brought up to date:

- **Code changed.** The model gateway judged "did the server cut the prompt" with the Core
  estimate (4 characters per token), not `TokenEstimate`, so a digit-heavy prompt could be
  undercounted and a cut missed. It now uses `TokenEstimate`, the estimate fitting plans with, for
  `estSentTokens` and for the cut check, with a test ([35](35-model-gateway.md)).
- **Wrong statements fixed.** Text fields do not take the `{value: ...}` long form ([12](12-references.md));
  fence stripping is the recipe's `extract: code_block`, not an open question ([41](41-step-generate.md));
  a context that cannot fit fails the step before the call, rather than "does not fail"
  ([35](35-model-gateway.md)); a malformed export file returns `ExportError` with the tool's output
  kept, not an exception ([36](36-tool-gateway.md)); there is no `schema.built` event
  ([32](32-schema.md)) and no run directory ([00](00-principles.md), [45](45-step-recipe.md),
  [50](50-engine.md)); in `choose`, a context that does not fit fails the step instead of taking
  the default ([44](44-step-choose.md)).
- **Missing from the specs, now written down.** `extract`; `.yml` recipes; the caps on `tokens`
  and `seconds`; the 100,000-character default cap; JSON `null` as empty text; the option-position
  and PowerShell warnings ([11](11-format-tools.md), [21](21-tools-model.md)); the full
  interpreter and launcher lists; `run.`/`item`/index references in the resolver; `cut_from`
  markers; how fitting shares space and how the summarizer chunks ([37](37-fit.md)); a repair that
  cannot run; `engine.notice` and the fields each event carries ([51](51-trace.md)).
- **Interfaces brought up to date** in 20, 21, 30, 32–37, 40, 50, and 51: the seven step kinds in
  both registries, `RouteTarget`, `BindingOptions`, `ReadBinding`, `Fetched`, the interpreter
  table, `ArgKind`, `IRunExports`, `ToolRun.ExportError`, `FitBudget.ItemCount`,
  `FitPlan.PlannedTokens`, `RecipeRunner`, `RunRequest`, and `TraceReader`.
- **Tests described as they are.** The CLI has no test project; its verbs were checked by hand
  ([60](60-cli.md)).

## Reference-doc review (2026-09-17)

The refdocs (QRG, COOKBOOK, critical/, AGENTS.md) were written by one pass and checked against the
built code by an adversarial second pass, which ran the aliases against a stub exe and reproduced
what it doubted. Fifteen findings; the ones that changed code:

- **`file_at` had a call-site hole.** The parser refused `{file_at: plan}`, but a parent could call a
  child with `inputs: {file: plan}` and the child's `{file_at: input.file}` then read a file the model
  named - reproduced with a clean lint and a run that printed the file. Closed by the
  `file-at-origin` lint rule, which follows every such input up the call graph (pass-through by name
  included) and refuses a call site that feeds it anything but an input, a literal or the default
  ([12](12-references.md), [22](22-lint.md)). Tests: `FileAtOriginTests`, and an engine test that
  the run does not start.
- **The common flags only worked after the verb.** `harness -m native ask ...` was
  "unknown verb '-m'". They now come off the argument list before the verb is chosen, so either
  position works.

The rest were wording: chat has no `/tool` and does not read the context buffer (three doc comments
claimed it did); `--` protects nothing from the harness's own flags and PowerShell drops it before a
function sees it - `--arg=value` is the form that always arrives; a malformed `OLLAMA_URL` falls back
to the config file before localhost; `OLLAMA_CONTEXT_LENGTH` is read from the harness's environment;
33 numbered specs, not 34. Line-number citations were dropped from refdocs: the `// file-kw:` markers
shifted them within the hour.

Still open from the same review: `harness config path` omits the two root candidates that
`config show` searches, and `build_project.ps1` has no 32-bit csc fallback where `csc_check.ps1` does.

Not re-measured, and so still carried as recorded measurements: the Ollama 0.22/0.34 truncation
readbacks, phi3:mini's memory at 4k and 32k, the ~25 s reload, ~230 ms for a whole `kb` search run,
and the Qwen3 characters-per-token figures.

## `HARNESS_SESSION` review (2026-09-18)

`HARNESS_SESSION` names the context buffer instead of `<root>/.session/context.md`, so a project can
keep a `session.md` beside its code (`session .` in the profile). Because that file is the operator's
own, an adversarial pass tried to make it lose data - and did, three ways, all reproduced and fixed:

- **Any file was accepted.** `session Program.cs` aimed pin at a source file; `ctx clear` and
  `ctx drop 1` emptied it to 0 bytes; `x.md:hidden` pinned into an NTFS stream. Now a session must
  end in `.md`, `.markdown`, `.txt` or `.text`, not be a stream, and sit in a folder that exists -
  checked by the profile helper and again by the harness.
- **Non-UTF-8 files were damaged.** A pin into UTF-16 (5.1's `>` default) read back as garbage; a
  drop in ANSI (5.1's `Set-Content` default) turned every "é" into U+FFFD. Now writes refuse both.
- **`ctx drop` rewrote bytes it did not drop.** It stripped the BOM, turned CRLF into LF, and added a
  marker above hand-written text; `drop 1` on an unmarked file erased it with no copy. Now a drop
  removes exactly its block's span (including the blank line its pin wrote), so pin-then-drop gives
  back the file byte for byte, and a drop or clear of an override keeps `<file>.bak` and writes
  through a temporary file.

Also fixed: a path the profile helper could not resolve silently cleared the active session, after
which `ctx clear` deleted the root buffer (it now fails closed, resolves like PowerShell's cmdlets -
`~`, PSDrives, the location you see - and refuses non-filesystem providers); `pin` and `drop` did not
say which file they wrote; failed writes exited 0; a clear of a session with no file created one; and
`pin` turned every non-ASCII character into `?` in 5.1, because `$OutputEncoding` is ASCII there - not
a session bug at all, found on the way. A 27-check script re-ran every repro against the fix, and the
root buffer's hash was compared before and after.

## Win32 builds, measured (2026-09-18)

`new_win32` and `win32_build` build C++20 with MSVC 19.44 through Ninja 1.12.1, both from VS Build
Tools 2022; the tool loads the compiler environment itself with `Enter-VsDevShell`.

- A full debug build of the template is **2.0 s**; a build with nothing to do is **1.2 s**, most of it
  `Enter-VsDevShell`. Release is 1.65 s and makes a **105 KB** exe with the CRT linked in; the debug
  exe is 953 KB with a 5.9 MB PDB.
- Ninja's `deps = msvc` drops system headers (paths under Program Files or Visual Studio), so a file
  that includes only `<windows.h>` records no dependencies. A project header is recorded: touching
  one rebuilt only the file that includes it.
- On a failure Ninja repeats the whole `cl` command line, about 330 characters per failing file. A
  pinned C2065 failure was 565 characters with it and about 200 without; the tool now drops it.
- A tool argument named `config` never arrives: `--config` is a harness flag taken wherever it
  appears, so `win32_build X --config release` built debug and reported success. The argument is
  `mode`. The same goes for any argument named after a common flag (`root`, `model`, `ctx`) or
  one of `harness tool`'s own (`file`, `ws`, `max`, `pin`).
- A review running the template found the text did not follow a resize: without
  `CS_HREDRAW | CS_VREDRAW` Windows invalidates only newly exposed strips, and nothing on a shrink.
- `/analyze` on the template raises no warnings in debug or release.
- The template became a console program with one `build.ninja` (2026-09-18); the window-app lines
  are commented beside the console ones. Swapping by copying `templates\snippets\window_main.cpp`
  over `src\main.cpp` failed to link (`unresolved external symbol WinMain`): `Copy-Item` keeps the
  source file's timestamp, so Ninja saw nothing newer than `main.obj` and linked the old console
  `main` under `/SUBSYSTEM:WINDOWS`. Pasting the text in (a fresh timestamp) linked and ran.

## Editing existing code: line edits vs named blocks, measured (2026-09-18)

`native` (Qwen3-Coder 30B-A3B, Q4_K_M, about 3B active) was asked to change `workspace/Basic/src/main.cpp`
(42 lines, one function) for a spec diff, given the diff, the new spec, and the file numbered with an
outline. 19 replies, graded by `scratch/transition-probe/grade.ps1`: apply, build under /W4 /WX, run the
four examples in app.spec.

- **Line edits** (`@@ after N` + quoted line): the quoted text was a real line of the file about 95% of
  the time; the line number was right 21-45% of the time, usually one too high. 0 of 17 replies were
  usable, strictly or with tolerant matching (whitespace-blind, +-3 lines), because of what the
  tolerance cannot fix: unprefixed lines, miscounted ranges, quotes of code not yet written, inserts in
  the wrong order.
- **Named blocks** (`@@ block main` + the whole function): 5 of 5 correct, identical to one another,
  4/4 examples. The only flaw, #includes the file already had, is mechanical.
- **Position in the prompt** moved line accuracy from 25% (example first) to 45% (example last); the
  numbered listing placed last did nothing (21%). Block edits were unaffected by position.
- The model follows the **example** over the instruction: told to use block edits while the example
  showed line edits, it wrote line edits.
- At temperature 0.2 repeated runs were mostly identical, so a failing prompt fails the same way again.

Conclusion taken: the model names blocks and writes them whole; tools compute every position.
- **Named blocks across two files, no line numbers** (the Counter screen: `Machine.h` + `Machine.cpp`,
  outline given as names only, example last): 3 of 3 runs sent exactly the six blocks the spec diff
  changes (two enums, the class, Title, Options, Choose) and none of the four it does not; the four
  unsent blocks came out byte-identical; clean build; 4/4 Counter sequences. Runs identical but for
  one stray trailing fence, which the applier drops. About 550 tokens out, 15 s.
- **Through the real recipe** (`spec_unit`, 2026-09-18): Basic's App (changed: History wired in) - one
  call, first try, 4/4 examples, committed; a rerun found it `current` and made no model call.
  Machine (changed: the Counter screen, both files) - one call, first try, 3/3 sequences. History
  (new) - whole files, first try. One mechanical slip seen: asked to change `main`, the model put the
  file's #include lines - including the new one - at the top of `@@ block main`, and the includes
  appeared twice. spec_write now moves leading #include lines into the `includes` block, once each.

## Writing specs, and behaviour as a check (2026-09-19)

`spec_examples` runs the entry spec's `examples` against the built program, and `spec_write` runs
them itself once the entry unit builds - a wrong answer is put back and repaired like a compiler
error. Two holes it found in the runner itself, both PowerShell:

- `$Matches` is replaced by the **next** `-match`, so an example's checks were parsed out of the
  wrong match and came back empty: `input (nothing)` passed against a program that printed nothing
  at all. Capture both halves before the next match, and treat an example with no checks as a
  failure.
- An empty `[string[]]` piped to `ForEach-Object` yields one `$null` item, so `(nothing)` typed one
  blank line and the program answered "invalid choice". Build the input text with a loop.
- A failed attempt used to leave its own .exe behind; the rollback now rebuilds, or the next
  examples run judges code that is no longer there.

`spec_new` (spec_list + spec_save) writes one unit's spec from a sentence. Four runs against Basic
and a fresh project, `native`, 10-20 s each:

- Headers of the other units were not enough context: the model declared a second copy of the enum
  next door. With every spec in full (`spec_list full`), it stopped.
- It writes what the format has words for and hand-rolls what it does not: with no `sort`, it wrote
  a bubble sort in pseudocode; with `sort xs by f descending`, one line. Vocabulary added from what
  the runs reached for: `while`, `break`, `sort ... then by`, `%` and the other arithmetic, map
  indexing and iteration, and that a record value is `{title, 1}`, never `{"title": title}`.
- It copied the example spec's `constraints: pure logic, no input or output of any kind` onto an
  entry unit that prints. spec_save refuses that one line; the runbook says what an entry unit's
  constraints look like instead.
- Repair works on spec shape: checks it invented (`prints "even", "odd", "odd"`) came back with the
  five checks listed, and the second attempt passed.
- A fresh project's `main.cpp` is the template's stub, which read as `changed` and sent the model
  down the block-edit path for a file with nothing in it. A spec no commit has ever seen now reads
  as `new` - nothing was built from it - and the whole file is written.

## Reading code against its spec (2026-09-20)

`spec_review` (spec_read + spec_code + one generate) is the oracle between "it compiles" and "it
behaves". It was built because a unit came back with five `// TODO` bodies, built clean, and was
committed - the build is a contract oracle and a stub satisfies the contract. `spec_write` now
refuses a reply containing `TODO`/`FIXME`/"not implemented" before writing anything, which catches
the loud case; the review is for the quiet one.

What it found on its first two runs, both real, neither visible to the compiler:

- The stubbed unit: all five missing bodies, named by method, with the spec line each one dropped.
- A unit believed correct: `const auto trimmed = prompt;` - the variable is named for an operation
  that was never performed, so `trim` in the spec did nothing. **A stub with no marker in it.** The
  review catches what the marker check cannot.

What it does badly, measured over four runs at 30B:

- **It cannot say "nothing is wrong".** Told six was a ceiling and that entries concluding the code
  is correct must not be written, it still padded to six on a clean unit, every entry ending in
  "which the code correctly implements".
- **It repeats one finding.** The trim bug came back as 3 of 6 entries, reworded.
- At `temperature: 0.2` it degenerated: 37 entries, the same three restated, cut off at the token
  limit. A list is the wrong task for a low temperature; `0.45` with `num_predict: 700` stopped it.

So it is a finder, not a gate: the real finding lands at entry 1, and what follows is padding. The
shape that would fix it is a second pass that judges each finding on its own - one call per finding,
forced to a yes or no - rather than more instructions about lists.
