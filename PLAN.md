# loom — Go port of lcl (local-harness)

A recipe engine for local and hosted models, rebuilt in Go for Linux.

> **The model produces values. The operator decides what happens with them.**
>
> The model never runs a tool, never picks a path, never takes a route nobody declared.
> Everything below follows from that. Carried over from lcl unchanged.

## Why this port is tractable

`/home/local/lcl` ships ~5,300 lines of specs in `refdocs/specs/` that were written *before* the
code, and an adversarial review (2026-09-17, 32 findings, 31 confirmed, all fixed with regression
tests). The port is a re-implementation against a known-good contract, not reverse engineering.

Source measured: 16,738 lines of C# across four projects, 6,102 lines of tests, 525 tests passing.

## Decisions taken (2026-09-22)

| # | Decision | Rationale |
|---|---|---|
| 1 | **Engine only; port tools later** | The 33 PowerShell tools are Windows-domain (csc, cdb/WinDbg, MSVC/Ninja, Ghidra). Most have no Linux meaning. A Linux toolset is separate work. |
| 2 | **kb/ starts empty** | lcl's 30,668 documents are Windows content (win32, MSVC, C++/C# docs). loom ships the search engine; the corpus is curated later. |
| 3 | **Spec-faithful, Go-idiomatic** | Specs are the contract. Preserve every security refusal and every adversarial-review fix. Do not mirror C# class structure. |
| 4 | **StoaGraph's model config** | Flat array of profiles with `kind`/`model`/`baseUrl`/`apiKey`/`apiKeyEnv`. Replaces lcl's nested `{ollamaUrl, model, models:[...]}`. |
| 5 | **Ollama via `openai` kind only** | Two kinds: `openai` \| `claude`. Verified below that the `/v1` shim carries what the engine needs. |
| 6 | **`go_check` is the milestone proof** | Replaces the Windows `csc_check`. `gofmt -e` + `go vet`: deterministic, no network, toolchain present. |
| 7 | **Port the specs, rewrite for Go/Linux** | Copy `refdocs/specs` into loom and revise as the port proceeds. Windows facts replaced with measured Linux ones. |

## Measured on this machine (2026-09-22)

WSL2 (Linux 6.6.87.2-microsoft-standard-WSL2), Go 1.26.4 linux/amd64, Ollama on the Windows host.

| Claim | Result | Consequence |
|---|---|---|
| Ollama reachable from WSL | `localhost:11434` **fails**; the default gateway `172.18.160.1:11434` works. `native` (Qwen3-Coder-30B-A3B Q4_K_M) is pulled | Config default must be the gateway, not localhost. Document `ip route show default \| awk '{print $3}'` |
| `/v1` constrained decoding | **Works.** `response_format: {type: json_schema, strict: true}` with an `enum` returned valid constrained JSON | `fills` and `choose` are safe on the openai kind |
| `/v1` token accounting | **Works.** `prompt_tokens`, `completion_tokens`, `total_tokens`, `finish_reason` | Budget and `loom stats` keep working |
| `/v1` `options.num_ctx` | **Ignored.** Accepted in the body, no effect | **The one real gap.** `numCtx` becomes a per-profile config value the fit stage sizes against, not a per-call negotiation |
| `/api/show` | Reports `qwen3moe.context_length: 262144` and `capabilities: [tools, completion]` | Optional window discovery when the endpoint is Ollama. No `thinking` capability — matches lcl's finding |
| `pwsh` present, `ollama` not on PATH | `/usr/local/sbin/pwsh` exists | `.ps1` stays possible but is not a default interpreter |

## Adversarial pass (2026-09-22)

The security boundary was attacked rather than reasoned about. Every attempt below was run against
the built binary.

**Tool declarations — 12 of 12 refused at load:**
`bash -c {cmd}`, `sh -c "echo {cmd}"`, `env {cmd}`, `sudo ls {cmd}`, `python3 -c {cmd}`,
`ssh host {cmd}`, `{cmd} arg` (placeholder as the program), `xargs {cmd}`, `timeout 5 {cmd}`,
`node -e {cmd}`, `perl -e {cmd}`, and `find . -exec {cmd} ;`.

`find -exec` is not in the launcher list; it was caught by the placeholder-position rules, which is
the sign the check generalizes rather than matching a list of known names.

**Values through a legitimate tool — nothing executed.** `; touch X`, `$(touch X)`, `` `touch X` ``,
`&& touch X` and `| touch X` all arrived as literal text. No file was created. That is the
argv-array guarantee under attack.

**Values against a declared pattern — refused before the process started.** `../../escaped`,
`/tmp/escaped`, `../..`, `a; rm -rf /` and `UPPER` were each rejected by the argument's own pattern;
only the legitimate name created anything, and it landed under the workspace.

**Recipe-level escapes — refused at load:** a `file:` binding climbing above the root, a `file_at:`
fed from a model-produced step output, and a backward `goto` that would have made a loop.

## Reuse — two existing Go codebases

**Ratchet** (`/home/local/Ratchet-All/Ratchet/go_src`, 58 Go files, `go 1.26`)

| Take | From | Note |
|---|---|---|
| BM25 core | `internal/search/search.go` | **Identical constants** (k1 1.5, b 0.75) and tokenizer `[a-z0-9_]+`. lcl's `find` was explicitly modeled on it |
| Cross-platform interpreter dispatch | `internal/tool/platform.go` | Already solves lcl decision #14: extension -> interpreter, OS-branched |
| Path containment | `internal/pathutil` | Compare against lcl's stricter `RootedPath` rules before adopting |

Do **not** take Ratchet's index: it caches corpus *text* (1.12 GB for 48k docs). lcl spec 39
stores **postings** — 32.6 MB for 30,668 documents, whole query in ~230 ms. Build to spec 39.

**StoaGraph** (`/home/local/StructuralAssuranceGraph/release/stoa-kernel`)

| Take | From | Lines |
|---|---|---|
| Model profile type + `Key()` resolution | `harness/store/store.go` | 133 |
| OpenAI-compatible client | `harness/model/openai/openai.go` | 124 |
| Provider dispatch by `kind` | `harness/dispatch/modelrouter.go` | 128 |

### The model config (loom's `models.json`)

```json
[
  { "name": "native", "kind": "openai", "baseUrl": "http://172.18.160.1:11434/v1",
    "model": "native:latest", "apiKey": "ollama", "numCtx": 16384 },
  { "name": "claude", "kind": "claude", "model": "claude-opus-4-8",
    "apiKeyEnv": "ANTHROPIC_API_KEY" }
]
```

`Key()` resolves the literal `apiKey` first, else `os.Getenv(apiKeyEnv)`, else empty.
`numCtx` is loom's addition, required because `/v1` ignores `options.num_ctx` (measured above).

A profile selects a **provider**, not an agent loop. lcl ruled out agent loops, model seats and MCP
deliberately (spec 90); adding a frontier model as a profile is consistent, because the model still
only fills declared slots.

## Windows coupling to replace

The C# already anticipated Linux in places (`EnvTable.UnixBase`, `JobObject` no-ops off Windows,
`ProcessToolRunner` branches on OS). The real work:

| # | Item | Linux equivalent |
|---|---|---|
| 1 | Job object kill-on-close | `SysProcAttr{Setpgid: true}` + `syscall.Kill(-pgid, SIGKILL)`. Strictly more reliable than the Windows version |
| 2 | Platform base env set | `PATH HOME LANG TMPDIR USER` (spec 33 already names it) |
| 3 | Env name comparison | Case-**sensitive** on Linux (Windows is insensitive) |
| 4 | Drive letters in paths | `filepath.IsAbs` will **not** catch `C:\x` on Linux. Explicit drive-letter + UNC + backslash check in `RootedPath` |
| 5 | UTF-16 / BOM sniffing | Free in .NET, manual in Go. Needed for `encoding: utf-16` tools |
| 6 | Default interpreters | `.sh -> [bash]`, `.py -> [python3]`. `.ps1` only if declared |
| 7 | Config search path | `$XDG_CONFIG_HOME/loom` or `~/.config/loom` instead of `%APPDATA%` |
| 8 | Temp export files | `os.MkdirTemp` honoring `TMPDIR`, mode 0700, deleted on run end |

Keep the `.cmd`/`.bat`/`cmd.exe` refusals even though they are inert on Linux — a `tools.yaml` may be
authored on Windows. The **launcher list matters more on Linux**:
`env xargs sudo doas runas nohup time timeout nice start call exec ssh wsl psexec schtasks at
rundll32 regsvr32 forfiles`.

## Security invariants — carried over unchanged

- Tools declared in `tools.yaml`. argv is an array, **never a shell**.
- One placeholder = exactly one argv element, whatever the value contains.
- Empty values are never passed; an empty **required** argument is an error before the process starts.
- `pattern`/`enum` enforced by constrained decoding **and** re-checked by the engine before the
  process starts, whoever supplied the value.
- `file:`/`read:`/`find:` are literal and root-checked at load. `file_at:` takes an **input** only,
  and `file-at-origin` follows that input up every caller.
- Routes only go forward; a step cannot read its own output (except its own `check`).
- Load-time refusals: placeholder in `argv[0]`, `.cmd`/`.bat`, inline-code runners, launchers,
  undeclared placeholders, interpreter placeholders.

If a change would let the model choose *what runs* or *what is read*, it is a product-defining
change, not a refactor. Say so before making it.

## Build order

Each phase ends with its tests passing.

### Phase 0 — skeleton
`go.mod` (`module github.com/CurtisDSlone/loom`), layout, `cmd/loom`, Makefile, CI.
Port `refdocs/specs/` and `AGENTS.md`, marked as being revised.

### Phase 1 — formats and loading (specs 10-22)
- YAML **node-tree** parsing. Implicit typing never applies: `yes` stays `"yes"`, `1.10` stays
  `"1.10"`. Refuse anchors, aliases, tags, duplicate keys, multiple documents. Trim a BOM.
- Recipe loader: closed key set, 7 step kinds, reserved ids (`input`, `run`, `item`), limits with
  caps that **error rather than clamp**.
- Tool loader and **every load-time refusal** (`IsInlineCodeRunner`, `PowerShellRunsValues`,
  interpreter rules, arg specs).
- Reference/binding grammar: 7 binding forms, bare-string dispatch table, `RootedPath`.
- All 20 lint rules + route graph with dominators.
- **Exit:** `loom lint`, `loom recipes`, `loom tools` work. No model calls.

### Phase 2 — building blocks (specs 30-37)
Context resolution (6 sources), prompt assembly (System/Input slots), JSON schema builder,
env table layering + export files, tool runner (argv, pgid kill, timeouts, BOM/UTF-16),
**model layer on StoaGraph's config**, fit (keep/drop/squeeze/cut/summarize).

### Phase 3 — search (specs 38-39)
BM25 core lifted from Ratchet; postings index per spec 39 with the `count:mtime` fingerprint.
The rare-word rule: a word in more than a tenth of a corpus of 50+ does not score while a rarer
one is on offer.

### Phase 4 — steps and engine (specs 40-51)
7 step kinds, check/repair, run loop, routing, budgets, child recipes, trace events + JSONL sink.

### Phase 5 — CLI and proof (spec 60)
`run lint recipes tools trace stats index ctx chat`, then the adapted acceptance run.

## Milestone 1 acceptance (adapted from spec 70)

`go_check` (`gofmt -e` + `go vet`) replaces `csc_check`; a `go` recipe replaces `csharp`;
`index`/`find` are proved against loom's own `refdocs/` as a small real corpus.

1. `loom lint` reports no errors.
2. Unit tests pass with no server running; `loom selftest` passes.
3. First-try success: `loom run go a function that reverses a string` exits 0 and stdout compiles.
4. Repair is visible in the trace: a failed first check, a repair, then pass or a `failed` exit.
5. Context is measured: per-item source, chars, tokens, cut status, window, per-attempt tokens.
6. The prompt is inspectable: `loom trace t.jsonl --step code` prints exact System and Input.
7. Nothing leaks: no environment value appears in the trace file.
8. Interruption: Ctrl+C gives exit 130, trace ends `run.finished`/`interrupted`, **no orphan
   process survives** (the pgid kill).
9. Budget: `limits: {tokens: 500}` ends with `budget: tokens` before a second model call.

## What loom will not have

No agent loop, no model seats, no MCP, no step that lets the model pick a command. Each was argued
through and ruled out in lcl spec 90. Routes go forward and a step cannot read its own output, so
the expressible shapes are `generate(fills) -> tool -> generate`, `choose` to route, `foreach` to
fan out, and `recipe:` to buy another round.

That is a deliberate trade: a local model does not drive an agent loop reliably, and a recipe that
cannot loop is one an operator can read and predict.
