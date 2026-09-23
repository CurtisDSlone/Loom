# Context and the window

Everything a step sends the model competes for one number: the context window. The server will not
say when the prompt was too big - it drops what does not fit and answers anyway. This page is what
the engine knows about that number, where it comes from, how the size of a prompt is estimated, and
what the engine does when the estimate says the prompt will not fit.

Specs: [37-fit.md](../specs/37-fit.md), [30-context.md](../specs/30-context.md),
[35-model-gateway.md](../specs/35-model-gateway.md), [12-references.md](../specs/12-references.md),
[38-find.md](../specs/38-find.md).

## Ollama allocates 4,096 tokens and truncates without an error

Ollama allocates **4,096 tokens** unless the request asks for more, whatever the model advertises in
its Modelfile, and content past that is dropped **with no error and no warning field**. A reply comes
back looking normal.

How it truncates changed between server versions, which is why "the prompt hit the ceiling" is not a
usable signal:

| Ollama | A 13.5k-token prompt in a 4,096 window reads back as |
|---|---|
| 0.22 | 4,096 prompt tokens - cut to the full window |
| 0.34 | **2,050** prompt tokens - cut to half the window, leaving room for the reply |

0.34 keeps 4 head tokens plus a tail and reports exactly `num_ctx / 2 + 2`. Neither number is
"the window", so the check compares what was **sent** against what was **read** instead. There is no
tokenizer endpoint, so the sent side is an estimate, and the rule is deliberately loose: an ordinary
prompt must never trip it.

There are two implementations, on purpose:

| Where | Function | Estimate it compares against |
|---|---|---|
| `harness ask`, `harness chat` | `Harness.Core/ContextCheck.LooksTruncated` | characters / 4 |
| Every recipe model call | `Harness.Engine/Models/ModelGateway.LooksCut` | `TokenEstimate` (below) |

Both demand a **2x ratio and a 512-token gap** before calling it a truncation
(`estimate >= promptTokens * 2 && estimate - promptTokens >= 512`), and both also treat
`promptTokens >= window - 16` as a cut, for the older servers. `LooksCut` adds the 0.34 signature:
`promptTokens == window / 2 + 2 && estimated > window / 2`.

The gateway originally judged this with the Core estimate (4 characters per token). A digit-heavy
prompt was undercounted and a real cut could be missed, so it now uses `TokenEstimate` - the same
estimate the fit stage planned with ([90-open-questions.md](../specs/90-open-questions.md), spec
audit).

The result is `ModelReply.PromptCut`, written to the trace as `model.replied.promptCut` beside
`promptTokens` and `estSentTokens`. It is a warning, not a failure: the step's own logic decides
whether a short answer matters. A `fills` reply cut short fails to parse, and says why.

## The window costs memory, often more than the model

The KV cache grows with the window. Measured here on an 8 GB card:

| phi3:mini (2 GB of weights) | Total | On the GPU |
|---|---|---|
| `num_ctx` 4,096 | 3.5 GB | 100% |
| `num_ctx` 32,768 | **14.7 GB** | **37%** |

At 32k the model is pushed onto the CPU and every token gets slower. Raising the default window is
not free, and it is not linear with the weights. Measure with `ollama ps` before raising it.

Related: changing `num_ctx` between calls makes the server **reload the model, about 25 s here**. The
gateway therefore resolves the window once and sends the same value on every call of a step,
including the summarizer's own calls.

## `TokenEstimate`: the one size estimate

`engine/src/Harness.Engine/Context/TokenEstimate.cs`. Shared by the resolver, the fit stage, the
summarizer's chunking, the gateway's cut check, and `harness ctx show`. One estimate, so a plan and
the check on that plan cannot disagree.

```csharp
digits = count of ASCII digits in text
Of(text)       = digits + (((text.Length - digits) * 5) + 15) / 16   // 3.2 chars per token, rounded up
CharsFor(tokens) = max(tokens, 0) * 16 / 5
```

Integer arithmetic throughout: `5/16` is exactly 3.2 characters per token, and `+ 15` before the
divide rounds up. No floating point, so an estimate is exact and stable across machines and runs.

It must err **high**. A prompt estimated to fit that does not is the failure this whole stage exists
to prevent. Measured on the Qwen3 tokenizer:

| Text | Characters per token |
|---|---|
| Prose, C#, markdown | 3.5 or more |
| Digit-heavy text | as low as **1.6** |

So digits count as one token each and everything else at 3.2. Ordinary text is over-counted by
roughly 10%, which is the price of never under-counting a table of numbers.

## Which model, and which window, a step uses

Most specific wins ([10-format-recipe.md](../specs/10-format-recipe.md)):

```
step model / options
  > CLI  -m / --ctx
  > this recipe's model / options
  > each calling recipe, inner to outer
  > harness.json  (model, numCtx; also $HARNESS_NUM_CTX, which takes a k suffix: 32k = 32768)
```

**A step that names its own model keeps it even under `-m`.** That is deliberate: a recipe that
routes with `phi3:mini` and writes with `native` must not collapse to one model because of a flag.
Anything a step does not name follows the operator. `ModelPlan.ModelFrom` records which layer won,
and the trace prints it as `model.called.modelFrom` - that field answers "why did this step use that
model".

The window is resolved separately, and is **always sent** as `num_ctx`, so the window the fit stage
planned for is the window the server allocates:

```
options.num_ctx  (from the precedence chain above)
  > the model's own num_ctx, from its Modelfile via /api/show
  > OLLAMA_CONTEXT_LENGTH in the harness's own environment (not the server's)
  > 4096
```

The reply reserve is `options.num_predict`, else `min(2048, window / 4)`, and it is **always sent**
too: a prompt that fits with a reply that does not shifts context mid-reply with no signal
(measured).

All of this is the Ollama path. An `openai` model profile ([QRG](../QRG.md)) has no `num_ctx` to
send - the OpenAI `/chat/completions` API has no per-request window, so the endpoint's model owns it.
The window resolved above is still what the fit stage plans against; it is simply not sent, and
`/api/show` cannot be asked to check it, so the harness trusts the number
(`refdocs/specs/35-model-gateway.md`). `num_predict` maps to `max_tokens`.

`harness ask` and `harness chat` do not go through the gateway or the fit stage. They send `num_ctx`
only when `--ctx` or `harness.json` sets one; otherwise nothing is sent and the server allocates
4,096. What they get instead is the after-the-fact warning from `ContextCheck`, naming the two
numbers and telling you to raise `--ctx`.

## The fit stage

`engine/src/Harness.Engine/Fit/ContextFitter.cs`, driven by `Steps/ModelStep.PrepareAsync`. Planning
is pure; only `summarize` touches the model. It runs before every `generate` and `choose` call.

### The budget

```
Overhead  = 32 + 16 * ItemCount          // chat template, and one <block name=… source=…> per item
Available = Window - Reserve - SystemTokens - Overhead
```

`SystemTokens` is `TokenEstimate` of the assembled System slot: the instruction plus any engine
suffix. Item sizes are the estimate of each item's text; their block tags are paid for in
`Overhead`, not in the item.

### The five policies

Declared per context item, and only on context items - `fit` on a tool argument, stdin, or an input
is refused at load with `'fit' applies only to context items`.

| `fit` | What happens when the prompt is too big |
|---|---|
| `keep` | never touched. The default |
| `drop` | removed, replaced by a one-line note |
| `squeeze` | whitespace and decoration removed; cut if still too big |
| `cut` | cut to its share of the space |
| `summarize` | the model rewrites it to its share; cut if the summary is still too big |

### The order

1. **Drop**, last declared first, until it fits. The note left behind is budgeted at 12 tokens.
2. **Squeeze**, in declared order. The saving is measured on the squeezed text itself, so the plan is
   exact rather than a guess. `Squeeze.Apply` normalizes line endings, trims trailing whitespace,
   collapses any run of blank lines to a single blank line, and shortens runs of 4+ identical
   punctuation or symbol characters (`----`, `====`, `****`) to 3 **only
   on lines with no letter or digit** - so rules and table separators shrink and code, comments and
   string literals do not. Leading indentation is never touched.
3. **Share what is left** among every `cut`, `summarize` and `squeeze` item, in proportion to size.
   Each first keeps a floor of `min(its target, 64)` tokens - `ContextFitter.MinimumShare` - so a
   small item keeps all of itself, and what remains of the pool is split in proportion to what each
   item has above its floor. Without this, one large item eats the space and a small one is cut to
   nothing.

A plan that still does not fit is **returned, not thrown**: `FitPlan.Fits` is false and the step
fails with all of the numbers.

### What `summarize` actually does

`GatewaySummarizer` in `engine/src/Harness.Engine/Steps/ModelStep.cs`. It calls through the gateway
with the **step's own model and window** - a different `num_ctx` would reload the model (~25 s).

```
instructionTokens = TokenEstimate(Instruction) + 32
perCall           = window - instructionTokens - 32 - 16
chunkTokens       = max(256, perCall - target/chunks - 16)   // settles over at most 5 rounds
chunks            = Split(text, max(64, chunkTokens - 32))   // line boundaries; a line longer than a
                                                             // chunk is split inside it, never
                                                             // between the halves of a surrogate pair
at most 8 chunks  -> the rest are named, not summarized:
                     "[... {n} more part(s), {chars:N0} characters, not included ...]"
share             = max(48, target / chunks.Count)           // each call is made with Reserve = share + 16
words             = max(20, share * 3 / 5)                   // "Use at most {words} words."
```

Chunks are sized with the same `TokenEstimate` as the budget, so a digit-heavy document does not
quietly produce oversized chunks. The instruction is engine-authored and fixed:

```
Summarize the document in the Input block so it can serve as reference material for a later task.
Keep identifiers, file paths, commands, error messages, and numbers exactly as written.
Drop repetition and filler. Reply with the summary only.
Use at most {words} words.
```

Summaries are joined with blank lines, cut to `max(target - 12, 64)` tokens from the end, and get a
closing note: `[summarized to fit the window from {chars:N0} characters]`. Each call is traced as
`model.replied` with `purpose: summarize` and counts against the run's token budget; the item ends
with one `fit.summarized` carrying `chars`, `summaryChars`, `chunks` and `droppedChars`.

### When it still does not fit

The step fails before the call, with the arithmetic:

```
step 'code': context does not fit: ~21,400 tokens needed, 13,900 available (window 16,384, reply 2,048, instruction 380)
  task               ~      12 tokens  KEEP
  rules              ~  21,300 tokens  KEEP   <- set fit: cut, squeeze, or summarize, or raise num_ctx
```

A `(~N after the fit policies)` clause follows `tokens needed` when the policies saved something and
it still did not fit. The arrow is printed against any `keep` item larger than a quarter of the
available space - the item you almost certainly meant to give a policy.

`fit.planned` is emitted only when something had to change, or when it does not fit. `neededTokens`
is the size before the actions; `fits` is whether the plan fits after them.

## Cutting

`Cutter.Cut(text, cap, from)` in `engine/src/Harness.Engine/Context/Resolution.cs`. Caps are in
**characters**; the fit stage converts a token target with `TokenEstimate.CharsFor`.

- It **prefers a line break** when that costs under 20% of the kept text: a head moves back to the
  last `\n` at or after 80% of the cap, a tail moves forward to the next `\n` when what remains is
  still at least 80% of what was asked for. Cutting mid-line is the fallback, not the rule.
- It **never splits a surrogate pair**: a head ending on a high surrogate steps back one, a tail
  starting on a low surrogate steps forward one.
- It **always leaves a visible marker**. A cut is never invisible to the model, to the operator, or
  to the trace.

The three forms:

```
end     {head}\n[... cut: kept {n:N0} of {total:N0} characters ...]
start   [... cut: kept the last {n:N0} of {total:N0} characters ...]\n{tail}
middle  {head}\n[... cut: kept {n:N0} of {total:N0} characters, from both ends ...]\n{tail}
```

`middle` takes `cap / 2` from the head and the rest from the tail.

Because characters per token varies, `FitApplier.CutTo` cuts to `CharsFor(target)` and then, while
the estimate is still over target, retries from the original text at `cap * 0.85` - at most 8 times,
stopping if the cap falls to 16. It cuts the original each time, never a cut of a cut.

## The per-binding controls

Written on any binding ([12-references.md](../specs/12-references.md)):

| Option | Meaning | Default |
|---|---|---|
| `max_chars` | cap the resolved text, in characters. 1 to 1,000,000 | 100,000 (`ContextResolver.DefaultCap`) |
| `cut_from` | `end` (keep the beginning), `start` (keep the end), `middle` (keep both ends) | `end` |
| `fit` | the policy above. Context items only | `keep` |
| `k` | `read` and `find` only: at most this many documents | `read` 5, `find` 3 (max 50 each) |

`max_chars` and `cut_from` apply at **resolution**, before anything is added up. `fit` applies at
**planning**, after everything is. Use `max_chars` to bound what a binding can ever contribute; use
`fit` to say what should give way when the total is still too much. `cut_from` governs both.

A `max_chars` cut is reported per binding in `context.bound`, with `originalChars`, `keptChars`,
`estTokens` and `truncated` - which is how you find out what actually filled the window.

### `read` and `find` cut whole documents

Both assemble their text through `DocumentBlocks.Assemble`, which treats `max_chars` as a budget for
whole documents rather than a character cap on the blob:

- Documents are added under a `--- path ---` header until the next one would cross the limit.
- A document that does not fit is **left out, not cut**. Half a document is worse than one fewer.
- **Only the first document may be cut**, and only because nothing else would fit at all.
- Whatever was left out is named in a closing note:
  `[... {n} more document(s) not included: {paths} ...]`, and the item is marked truncated.
- The result is `SelfCapped`, so the resolver does not cut it a second time.

A `find` binding's `query` is itself a binding, so **the query can carry its own `max_chars`**: a
repair step can search with the compiler's own output as the query, capped to its first lines. The
query is cut **without a marker** - a marker's words would be scored as query terms.

From `recipes/notes.yaml`, both kinds of control on one step:

```yaml
options: {num_ctx: 16384, temperature: 0.2}
context:
  question: input.question
  session:  {file_at: input.file, max_chars: 5000, cut_from: end, fit: cut}
  docs:     {find: kb, query: input.question, k: 2, max_chars: 3000, fit: cut}
```

## What else eats the window now

**The shared context buffer.** `harness ctx add` pins a block into `.session/context.md`. Each block
is cut to **4,000 characters** by default (`ContextBuffer.DefaultMax`); `--max <n>` changes it and
`--max 0` keeps all of it. The cut uses `Cutter.Cut` with `cut_from: end`, so a pinned block is
marked exactly the way a bound one is. `harness ctx show` prints the block count, total characters
and estimated tokens: that is the figure to look at before a run.

The 4,000 default is sized against the window, not against the terminal. One tool can print a
megabyte - `Coreinfo` printed about fifteen thousand characters, back when the Sysinternals tools
were declared here - and a 4,096-token window is about thirteen thousand characters in total. You
still see all of it on the terminal; the cut is only what the model is given.

**`harness ask` prepends the whole buffer.** Every `ask` puts the entire buffer - not one block, not a
cut of it - in front of the question, wrapped in
`--- context the operator shared ---` / `--- end of context ---`, and prints
`(+ N tokens of pinned context; --bare asks without it)` to stderr. `--bare` (or `--no-ctx`) asks
without it. There is **no fit stage on this path**: a large buffer plus a default 4,096-token window
is the most likely silent truncation in daily use.

A recipe that wants the buffer binds it like any file, and then it is subject to everything above -
`{file_at: input.file, max_chars: 5000, fit: cut}` in `recipes/notes.yaml` is the pattern.

## It does not fit. What do I do

In this order:

1. **Read the failure.** It already names every item, its size, and its policy. The arrow points at
   the `keep` item that is over a quarter of the space.
2. **Bound the binding.** Add `max_chars`, or lower `k` on a `read` or `find`. This is the cheapest
   fix and it costs nothing at run time.
3. **Choose what gives way.** Add `fit: cut` (with `cut_from: start` for a build log - the errors are
   at the end), or `fit: drop` on the item you would sacrifice first. `drop` is evaluated last
   declared first, so declare the least important last.
4. **`fit: squeeze`** on anything whitespace-heavy: markdown, tables, generated output. It is free -
   deterministic, no model call - and it is tried before any cutting.
5. **`fit: summarize`** only when the content genuinely must be there in full. It costs a model call
   per chunk, up to 8, at the step's own model and window, and those tokens come out of the run's
   budget.
6. **Raise `num_ctx`** last, and on the step or recipe rather than globally. Check `ollama ps`
   afterwards: if the model has fallen off the GPU, the larger window is costing more than the
   content is worth.
7. **Split the step.** Two steps at 16k, each seeing only what it needs, beat one step at 32k that
   cannot hold the GPU.
