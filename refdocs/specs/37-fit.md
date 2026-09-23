# 37 — Fit: making context fit the window

**Project:** `Harness.Engine`

## Purpose

Before a model call, make sure the prompt fits the model's window, and when it does not, shrink the
context the way the recipe said to — instead of letting the server cut it silently. Planning is pure;
applying a plan uses the model only for `summarize`.

## Depends on

- `ResolvedItem` ([30](30-context.md)), `ModelPlan` ([35](35-model-gateway.md))
- `ISummarizer` — implemented by the steps (`GatewaySummarizer`) through the model gateway
- `TokenEstimate`, `Cutter` ([30](30-context.md))
- `TraceScope`, through the step that plans ([41](41-step-generate.md))

## The recipe side

Every binding takes two options that decide what happens to it:

```yaml
context:
  task: input.task                                  # fit: keep (the default)
  rules: {file: context/csharp5.md, fit: squeeze}   # simplify, then cut if still too big
  log:   {from: build, fit: cut, cut_from: start}   # keep the end of a build log
  notes: {read: context/notes/*.md, fit: summarize}
  extra: {file: context/extra.md, fit: drop}        # the first thing to go
```

| `fit` | When the prompt is too big |
|---|---|
| `keep` | never touched (default) |
| `drop` | removed; a one-line note says what was dropped |
| `squeeze` | whitespace and decoration removed; cut if still too big |
| `cut` | cut to its share of the space |
| `summarize` | the model rewrites it to its share; cut if the summary is still too big |

`cut_from` says where a cut happens — `end` (default: keep the beginning), `start` (keep the end), or
`middle` (keep both ends). It applies to `max_chars` cuts too.

`fit` is only meaningful on context items; the loader rejects it on tool arguments, stdin, inputs,
and every other binding.

## Provides

```
// A context item carries its own policy: ResolvedItem(Name, Value, Fit, CutFrom) (30-context.md)

record FitBudget(int Window, int Reserve, int SystemTokens, int ItemCount)
        int Overhead  => 32 + 16 * ItemCount
        int Available => Window - Reserve - SystemTokens - Overhead

static class FitTokens                                    // = TokenEstimate
    int Of(string text); int CharsFor(int tokens)

static class ContextFitter
    const int MinimumShare = 64
    FitPlan Plan(IReadOnlyList<ResolvedItem> items, FitBudget budget)
    string  Explain(FitPlan plan, FitBudget budget, IReadOnlyList<ResolvedItem> items)

record FitPlan(bool Fits, int NeededTokens, int PlannedTokens, int AvailableTokens,
               IReadOnlyList<FitAction> Actions)          // one per item, in order
        bool ChangesAnything                              // any verb but Keep
record FitAction(string Name, FitVerb Verb, int TokensBefore, int TargetTokens)
enum   FitVerb { Keep, Drop, Squeeze, Cut, Summarize }

interface ISummarizer
    Task<string> SummarizeAsync(string name, string text, int targetTokens, CancellationToken ct)

static class FitApplier
    Task<FitResult> ApplyAsync(FitPlan plan, IReadOnlyList<ResolvedItem> items,
                               ISummarizer summarizer, CancellationToken ct)
record FitResult(IReadOnlyList<ResolvedItem> Items)

static class Squeeze
    string Apply(string text)
```

## Estimating

There is no tokenizer endpoint, so sizes are estimates. For fitting, the estimate must err **high**:
a prompt that is estimated to fit and does not is the failure this unit exists to prevent.

```
FitTokens(text) = digits + ceil(other chars / 3.2)   // measured: prose, code, markdown >= 3.5;
                                                     // digit-heavy text as low as 1.6
Overhead        = 32 + 16 per item                   // chat template, block tags
```

The server-side check in [35](35-model-gateway.md) still runs after the call, as the backstop.

## Pseudocode

```
Plan(items, budget):
    sizes  = FitTokens of each item's text          // tag overhead is in budget.Overhead
    needed = sum(sizes); targets = sizes; every verb Keep
    if needed <= budget.Available: return (Fits = true)

    over = needed - budget.Available

    // 1. drop, last declared first, until it fits
    for item in items reversed where Policy == Drop, while over > 0:
        verb = Drop; target = 12; over -= size - 12   // the note left behind costs ~12 tokens

    // 2. squeeze: estimated from the squeezed text itself, so the plan is exact
    for item where Policy == Squeeze, while over > 0:
        target = FitTokens(Squeeze.Apply(text)); over -= size - target; verb = Squeeze

    // 3. share what is left among cut / summarize / squeeze items, so no item is cut to nothing
    //    while another keeps plenty
    shrinkable = items with Policy in {Cut, Summarize, Squeeze}
    if over > 0 and shrinkable is not empty:
        pool   = max(0, sum(target of shrinkable) - over)
        floor  = min(target, 64) for each                  // a small item keeps all of itself
        rest   = max(0, pool - sum(floors))
        for s in shrinkable:
            share = floor(s) + rest * (target(s) - floor(s)) / sum(target - floor)
            new target = min(target(s), share)
            unchanged and still Keep -> leave it alone
            else verb = Summarize | Squeeze | Cut by its policy; target = new target

    PlannedTokens = sum(targets); Fits = PlannedTokens <= Available
    // A plan that does not fit is still returned: the step fails with its numbers.

ApplyAsync(plan, items, summarizer, ct):
    for each (item, action):
        Keep      -> unchanged
        Drop      -> "[dropped to fit the window: {chars:N0} characters from {source}]"
        Squeeze   -> CutTo(Squeeze.Apply(text), target, item.CutFrom)
        Cut       -> CutTo(text, target, item.CutFrom)
        Summarize -> summary = await summarizer.SummarizeAsync(name, text, target, ct)
                     summary = CutTo(summary.Trim(), max(target - 12, 64), End)
                     text = summary + "\n[summarized to fit the window from {chars:N0} characters]"
        the item's Truncated flag is set for every verb except Keep

CutTo(text, target, from):
    FitTokens(text) <= target -> unchanged
    cap = FitTokens.CharsFor(target)          // 3.2 characters per token
    Cut(text, cap, from); while its estimate is still over target (at most 8 times),
        cap = cap * 0.85 and cut again from the original   // digits make the ratio vary

Squeeze.Apply(text):
    normalize line endings to \n
    trim trailing whitespace on every line
    collapse runs of 3+ newlines to 2
    on lines with no letter or digit (rules, table separators): runs of 4+ identical
        punctuation or symbol characters (----, ====, ****) become 3
    // leading indentation, and every line with text on it, are kept as written: code stays valid
```

### Summarizing

`GatewaySummarizer` makes one model call per chunk, through the gateway, with the **step's own model
and window**: a different `num_ctx` would make the server reload the model (about 25 s here). The
calls count against the token budget, are traced as `model.replied` with `purpose: summarize`, and
end with one `fit.summarized`. The instruction is engine-authored:

```
Summarize the document in the Input block so it can serve as reference material for a later task.
Keep identifiers, file paths, commands, error messages, and numbers exactly as written.
Drop repetition and filler. Reply with the summary only.
Use at most {max(20, share * 3 / 5)} words.
```

A document bigger than one call's room is split into chunks sized with `TokenEstimate` (on line
boundaries; a line longer than a chunk is split inside it, never between the halves of a surrogate
pair). Each chunk gets an equal share of the target as its reply budget (at least 48 tokens), and
the summaries are joined with blank lines. At most 8 chunks are summarized; the rest are named in a
note at the end of the eighth, and their size is recorded as `droppedChars`.

## The window

Resolved by the model gateway before the call, in this order, and **always sent** as `num_ctx`, so the
window used for planning is the window the server uses:

```
options.num_ctx (step > CLI > recipe > settings)
  > the model's own num_ctx (its Modelfile, via /api/show)
  > OLLAMA_CONTEXT_LENGTH in the environment
  > 4096 (Ollama's default)
```

Reserve for the reply: `num_predict` when set, else `min(2048, window / 4)`.

## Errors

A plan that still does not fit fails the step:

```
step 'code': context does not fit: ~21,400 tokens needed, 13,900 available
  (window 16,384, reply 2,048, instruction 380)
  task    ~12 tokens     keep
  rules   ~21,300 tokens keep   <- set fit: cut, squeeze, or summarize, or raise num_ctx
```

## Trace

```
{ "event": "fit.planned", "window": 16384, "windowFrom": "recipe csharp", "reserve": 2048,
  "systemTokens": 380, "neededTokens": 21400, "availableTokens": 13900, "fits": true,
  "actions": [{"name": "rules", "verb": "CUT", "before": 21300, "target": 13500}, ...] }
{ "event": "fit.summarized", "name": "notes", "chars": 40211, "summaryChars": 3920, "chunks": 3,
  "droppedChars": 0 }
```

`fit.planned` is emitted only when something had to change, or when it does not fit. `fits` is
whether the plan fits after its actions; `neededTokens` is the size before them.

## Tests

- Everything fits: all `Keep`, no event.
- Drop removes the last droppable item first and stops as soon as it fits.
- Squeeze is tried before cutting; a squeezable item that is still too big is cut.
- Proportional shares: two cut items of 3:1 size get 3:1 targets.
- Keep-only overflow returns `Fits = false` with the numbers.
- `Squeeze.Apply` keeps indentation, trims trailing spaces, collapses blank runs and rules.
- `cut_from: start` keeps the end; `middle` keeps both ends with the marker between them.
- Summarize with a fake summarizer; a summary that is still too big is cut; a huge item is chunked.
