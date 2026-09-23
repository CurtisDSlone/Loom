# Porting status — C# (lcl) to Go (loom)

These specs were copied from `/home/local/lcl/refdocs/specs` on 2026-09-22 and are being revised
for Go and Linux as the port proceeds. Until a spec is marked revised, read it as describing the
**intent**, with the C# types and Windows facts still in place.

Decisions that supersede the copied text are in [../../AGENTS.md](../../AGENTS.md).

| Spec | Status | Supersedes |
|---|---|---|
| 11-format-tools | pending | Default interpreters become `.sh -> bash`, `.py -> python3`; `.ps1` only if declared |
| 13-layout | pending | Config search path `$XDG_CONFIG_HOME/loom` or `~/.config/loom`, not `%APPDATA%` |
| 33-env | pending | Platform base set is the Unix one: `PATH HOME LANG TMPDIR USER`. Env names compare case-sensitively |
| 34-tool-runner | pending | Job objects -> `Setpgid` + `kill(-pgid, SIGKILL)`. BOM/UTF-16 decoding is manual in Go |
| 35-model-gateway | pending | StoaGraph model config; `kind: openai \| claude`. `num_ctx` is per-profile config, not per-call |
| 39-index | pending | Postings index as specified (NOT Ratchet's text cache) |
| 70-port-csharp | pending | Replaced by the `go_check` acceptance; the nine items were run on 2026-09-22 |

Everything not listed is expected to port as written.

## Naming

`harness` becomes `loom` throughout: the binary, `HARNESS_*` -> `LOOM_*` environment names, and
the reserved names a tool cannot override (`LOOM_ROOT`, `LOOM_WORKSPACE`, `LOOM_RUN_ID`, `LOOM_ENV`).
