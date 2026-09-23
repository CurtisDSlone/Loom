# 41 — Step: `generate`

## Purpose

The model writes: free text, or — with `fills` — a JSON object for a tool's arguments. Optionally
checked by a tool and repaired ([42](42-check-repair.md)).

## Syntax (`Harness.Recipes`)

```
GenerateSyntax : IStepSyntax
    Kind = "generate"
    Parse(m, common):
        instruction = exactly one of:
            m.OptionalText("instruction")                  -> Instruction(Text)
            m.OptionalPath("instruction_file")             -> Instruction(File)
          neither or both -> problem "a generate step needs instruction or instruction_file"
        context = m.OptionalMapping("context", ParseContext) ?? Context.Empty
                    // name -> binding, FieldKind.Reference, order kept
        model   = m.OptionalText("model")
        options = m.OptionalMapping("options", ParseModelOptions) ?? ModelOptions.None
        fills   = m.OptionalName("fills")
        check   = m.OptionalMapping("check", CheckSyntax.Parse)       // 42
        extract = m.OptionalEnum("extract", none|code_block) ?? None
        return GenerateStep(common..., instruction, context, model, options, fills, check, extract)
```

Context names are `[a-z0-9_]+`. The names `previous_attempt`, `check_output`, and `choices` are
reserved for items the engine adds.

## Executor (`Harness.Engine`)

```
GenerateExecutor : IStepExecutor
    Handles = typeof(GenerateStep)

    RunAsync(step, env, ct):
        instruction = ModelStep.LoadInstruction(step.Instruction, env.Scope)  // text, or file via Fs
        context     = env.Resolver.ResolveContext(step.Context, env.Scope)

        (format, suffix) = step.Fills is { } toolName
            ? (SchemaBuilder.ForTool(tool), SchemaBuilder.ContractText(tool))
                  where tool = env.ToolCatalog.Find(toolName)
            : (null, null)

        plan = await env.Models.PlanAsync(step.Model, step.Options, ct)      // model and window, once

        attempt = (AttemptInput input) =>            // one model call; used directly or by 42
            prompt = await ModelStep.PrepareAsync(env, plan, input.Instruction ?? instruction,
                                                  context + input.ExtraItems, suffix, ct)
                     // fits the items to the window (37) - or throws ContextException with the
                     // numbers - then assembles the prompt and emits prompt.assembled
            reply  = await env.Models.CallAsync(plan, prompt, format, env.Trace, ct)
            return Interpret(step, reply.Text, reply.ReplyCut, format)

        if step.Check is null:
            a = await attempt(AttemptInput.First)
            return a.Problem is null ? Succeeded(a.Output) : Failed(a.Problem, a.Output)

        return await CheckRepair.RunAsync(step, step.Check, instruction, attempt, env, ct)   // 42

    Interpret(step, replyText, replyCut, format):
        text   = step.Extract == CodeBlock ? CodeBlocks.First(replyText) ?? replyText : replyText
        output = StepOutput(text)
        if format is null: return Attempt(output, problem: null)
        checked = ReplyChecker.Check(replyText, format)                  // 32
        emit reply.checked
        return checked.Ok
            ? Attempt(output with { Json = checked.Value }, problem: null)
            : Attempt(output, problem: "reply did not match the tool's arguments: " + checked.Error
                                       + (replyCut ? " (the reply hit its token limit; raise options.num_predict)" : ""))

record AttemptInput(string? Instruction, IReadOnlyList<ResolvedItem> ExtraItems)
        static AttemptInput First = (null, [])
record Attempt(StepOutput Output, string? Problem)
```

`Attempt` is the seam between this unit and check-repair: 42 decides *when* to call again and with
what extras; this unit decides *how* one call is made and read.

## Output

- `code` — the reply text, as written.
- With `fills`: also `code.<arg>` for each argument in the parsed object.

Leading and trailing whitespace are kept exactly as the model wrote them. With `extract:
code_block`, the output is the contents of the first fenced block (the reply unchanged when there
is none); the recipe asks for it, so it is never a silent engine behavior. Measured: `native` fenced
its code in 3 of 3 runs even when told not to ([90](90-open-questions.md) #6).

## Fails when

- An instruction file or context binding cannot be read.
- The context does not fit the window after its `fit` policies ([37](37-fit.md)).
- The model call fails.
- With `fills`: the reply does not match the tool's arguments — unless a check exists, in which
  case that counts as a failed attempt and repair runs ([42](42-check-repair.md)).
- With a check: the last attempt still fails.

## Trace

Emitted by the units it uses: `context.bound` per item; `fit.planned` (and `fit.summarized`) when
fitting changed something; `prompt.assembled` and `model.called` / `model.replied` per attempt;
`reply.checked` with `fills`.

## Tests

With a fake `ModelGateway`:
- Plain text in, plain text out; nothing parsed.
- `fills` with a valid reply exposes each field; with an invalid one, fails with the checker's
  message.
- `extract: code_block` keeps the fenced code and leaves an unfenced reply alone.
- `instruction_file` is read through `IFileReader`; a missing file fails the step.
- The prompt handed to the gateway has the context items in declared order.
