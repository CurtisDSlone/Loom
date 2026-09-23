# 35 — Model gateway

**Project:** `Harness.Engine`

## Purpose

The one way a step calls the model. It decides which model and settings apply, spends the token
budget, checks whether the prompt fit, and records the call. Steps pass a prompt and get a reply.

## Depends on

- `ITextGenerator`, `GenerationOptions`, `TokenUsage` (`Harness.Core`)
- `TokenEstimate` ([30](30-context.md)), the same estimate fitting plans with
- `IModelFacts` — what `/api/show` says about a model: its Modelfile `num_ctx`, template tokens,
  capabilities
- `Prompt` ([31](31-prompt.md)), `ModelOptions` ([20](20-recipe-model.md))
- `Budget` ([50-engine.md](50-engine.md)), `ITraceSink`

## Provides

```
record ModelDefaults(string? Model, ModelOptions Options, string Origin)   // one per layer

class ModelGateway(ITextGenerator generator, IModelFacts facts, IOsEnvironment os,
                   Budget budget, IReadOnlyList<ModelDefaults> layers) : IModelGateway
    // layers, most specific first:
    //   CLI (-m, --ctx)  >  the current recipe  >  each calling recipe, inner to outer  >  settings
    // The engine builds a new gateway view when a recipe call pushes a layer.

    // Decide model, settings, and window BEFORE the call, so the fit stage (37) can plan.
    Task<ModelPlan> PlanAsync(string? stepModel, ModelOptions stepOptions, CancellationToken ct)
    Task<ModelReply> CallAsync(ModelPlan plan, Prompt prompt, JsonObject? format,
                               TraceScope trace, CancellationToken ct, string purpose = "step")

    IModelGateway WithRecipeLayer(string? model, ModelOptions options, string origin)

record ModelPlan(string Model, string ModelFrom, ModelOptions Options,
                 int Window, string WindowFrom, int Reserve, ModelDescription? Description)
        bool Think => Options.Think == true && Description can think

interface IModelFacts                           // /api/show, cached per model
    Task<ModelDescription?> DescribeAsync(string model, CancellationToken ct)

record ModelReply(string Model, string Text, TokenUsage? Usage, string? DoneReason,
                  int Window, bool PromptCut, string? Thinking, TimeSpan Duration)
        bool ReplyCut => DoneReason == "length"

class OllamaModelFacts(OllamaClient client) : IModelFacts   // /api/show, once per model;
                                                            // a server error reads as "unknown"
class ModelCallException(string message) : Exception

static bool LooksCut(int estimatedTokens, int promptTokens, int window)
```

## Providers and profiles

The `ITextGenerator` and `IModelFacts` the gateway is handed are the seam where the provider is
chosen; the gateway decides nothing about it. With no `models` array in `harness.json`, both are the
Ollama client and `OllamaModelFacts`, exactly as before. With profiles, the CLI hands the gateway a
`ProfileRouter` (`Harness.Core`) and `RoutedFacts` (`Harness.Cli`):

- `ProfileRouter` resolves the model name to its profile and dispatches to `OllamaClient` for
  `kind: ollama` — and for a bare name with no profile — or to `OpenAiClient` for `kind: openai`: one
  adapter over `/chat/completions` for Ollama's `/v1`, vLLM, OpenRouter and OpenAI, streamed over SSE,
  the API key read from the environment variable the profile's `apiKeyEnv` names, never from the file.
- `RoutedFacts` returns `null` for an openai profile — there is no `/api/show` to ask — so `PlanAsync`
  falls through to the requested window, then `OLLAMA_CONTEXT_LENGTH`, then 4096. An openai endpoint's
  model owns its own window, and the gateway trusts the number it was told to plan for.

The gateway is unchanged: it calls `generator.GenerateAsync(model, ...)` and never knows which
provider answered. See [60](60-cli.md) for the config shape and `refdocs/QRG.md` for the profile
fields.

## Pseudocode

```
PlanAsync(stepModel, stepOptions, ct):
    (model, modelFrom) = first non-null of:
        stepModel                             "step"
        layers[i].Model for each layer        layers[i].Origin     // CLI, then recipes, then settings
    model ?? throw ModelCallException("no model: set one on the step or the recipe, -m, or harness.json")
    options = stepOptions; for layer in layers: options = options.Over(layer.Options)
    description = await facts.DescribeAsync(model)
    (window, windowFrom) = options.NumCtx | description.NumCtx | OLLAMA_CONTEXT_LENGTH | 4096
    reserve = options.NumPredict ?? min(2048, window / 4)
    return ModelPlan(...)

CallAsync(plan, prompt, format, trace, ct, purpose):
    budget.EnsureTokensLeft()                  // throws BudgetExceeded before spending more
    warn if options.think but the model cannot think; warn per role token found in prompt.Input
    generation = { NumCtx = plan.Window, NumPredict = plan.Reserve, Temperature, Format = format,
                   Think = plan.Think ? true : options.Think == false ? false : null }
    trace.Emit(ModelCalled(...))
    stream: thinking deltas -> trace.Live.Thinking; text deltas -> trace.Live.Reply
    // OllamaException (including an error frame mid-stream, or a stream that ends without its
    // done frame), HttpRequestException, IOException (a dropped connection), and JsonException
    // (a malformed frame) -> ModelCallException("{model}: {message}")
    estimated = TokenEstimate(prompt.System) + TokenEstimate(prompt.Input)
    promptCut = LooksCut(estimated, promptTokens, window)
    budget.AddTokens(prompt + reply tokens)
    trace.Emit(ModelReplied(...)); return reply

LooksCut(estimated, promptTokens, window):
    (estimated >= 2 * promptTokens and estimated - promptTokens >= 512)   // read far less than sent
    or promptTokens >= window - 16                                        // older servers: cut to the window
    or (promptTokens == window/2 + 2 and estimated > window/2)            // 0.34: cut to half
```

The reply is collected, not streamed to stdout: a run prints only its final output there. Thinking
text, and with `--verbose` the reply itself, stream to stderr through `ILiveText`
([51](51-trace.md)).

### The window, always sent

`PlanAsync` resolves the window as described in [37](37-fit.md) — options, then the model's own
`num_ctx`, then `OLLAMA_CONTEXT_LENGTH`, then 4096 — and the call always sends it as `num_ctx`. The
window the fit stage planned for is then the window the server uses.

### Thinking

`options.think: true` sends Ollama's `think` flag. Thinking text arrives separately from the reply;
it is streamed to stderr and recorded in `model.replied.thinking`, and never becomes step output.
`think: true` is sent only to a model whose `/api/show` capabilities include `thinking` (otherwise a
`model.warning` says it was not sent); `think: false` is sent as written, which any model accepts
(measured with `phi3:mini`).

### Role tokens

Before a call, the gateway checks the Input text for the model's chat-template tokens (its `stop`
parameters, and `<|...|>` markers in its template). A match emits `model.warning`; nothing is
changed ([90](90-open-questions.md) #9).

Context that the fit stage cannot make fit fails the step **before** the call ([37](37-fit.md)).
After the call, a prompt the server cut anyway, or a reply that hit its token limit, does **not**
fail the step: both are recorded and shown as warnings, and the step's own logic decides what
matters (a `fills` reply cut short fails to parse, and its failure says why).

## Measured (Ollama 0.34)

- Default window 4096. Changing `num_ctx` between calls reloads the model (~25 s here), so the
  gateway sends the same resolved window every time.
- An oversized prompt is cut silently to 4 head tokens plus a tail, and reported as `num_ctx/2 + 2`
  prompt tokens; the gateway flags that value as a cut.
- A prompt that fits, plus a reply that does not, shifts context mid-reply with no sign. The reply
  reserve is therefore always sent as `num_predict`.
- `think: true` to a model without the `thinking` capability is an HTTP 400; the gateway sends it
  only when `/api/show` lists the capability. The layout of thinking output is not yet measured (no
  thinking model is pulled).

## Errors

`ModelCallException` for a server error, a broken stream, or no model: it fails the step (a
`choose` step takes its default). `BudgetExceededException` when the token budget is spent: it ends
the whole run ([50](50-engine.md)).

## Trace

```
{ "event": "model.called", "model": "native", "modelFrom": "recipe csharp",
  "options": {"num_ctx": 16384, "num_predict": 2048, "temperature": 0.2},
  "window": 16384, "windowFrom": "recipe csharp", "format": false, "purpose": "step" }

{ "event": "model.replied", "model": "native",
  "promptTokens": 1712, "estSentTokens": 1698, "window": 16384, "promptCut": false,
  "replyTokens": 311, "doneReason": "stop", "replyCut": false,
  "tokensPerSecond": 36.2, "ms": 9120, "evalMs": 8590, "purpose": "step",
  "text": "<full reply>", "thinking": null }
```

`modelFrom` answers "why did this step use that model"; `promptTokens` against `estSentTokens` and
`window` answers "did it fit".

## Tests

With a fake `ITextGenerator` that returns scripted chunks:
- Model precedence: step, then each layer in order, then the no-model error.
- Options merge field by field.
- A reply of 2,050 prompt tokens for a 54,000-character prompt sets `PromptCut`, and so does one for
  2,400 characters of digits (about 2,100 estimated tokens).
- A stream that breaks mid-reply is a `ModelCallException`.
- `done_reason: length` sets `ReplyCut`.
- Tokens are added to the budget; an exhausted budget stops the call before it is made.
