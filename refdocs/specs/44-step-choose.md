# 44 — Step: `choose`

## Purpose

The model picks one route from a list the recipe wrote. The model decides **which** declared path;
it can never name a path the recipe did not offer.

## Syntax (`Harness.Recipes`)

```
ChooseSyntax : IStepSyntax
    Kind = "choose"
    Parse(m, common):
        instruction = exactly one of instruction / instruction_file      (as generate)
        context     = m.OptionalMapping("context", ParseContext) ?? Context.Empty
        model       = m.OptionalText("model")
        options     = m.OptionalMapping("options", ParseModelOptions) ?? ModelOptions.None
        choices     = m.RequiredMapping("choices", ParseChoices)         // key order kept
        default     = m.RequiredName("default")
        return ChooseStep(common..., instruction, context, model, options, choices, default)

ParseChoices(mapping):
    for each (key, node):                            // key: [a-z0-9_]+
        c = MappingReader(node)
        when   = c.RequiredText("when")
        target = exactly one of:
            c.OptionalName("goto")                   -> GotoTarget
            c.OptionalName("recipe")                 -> RecipeTarget(recipe,
                                                          c.OptionalMapping("inputs", ...) ?? [])
        `inputs` without `recipe` -> problem
        c.RejectUnknownKeys()
```

## Executor (`Harness.Engine`)

```
ChooseExecutor : IStepExecutor
    Handles = typeof(ChooseStep)

    RunAsync(step, env, ct):
        instruction = ModelStep.LoadInstruction(step.Instruction, env.Scope)
        context     = env.Resolver.ResolveContext(step.Context, env.Scope)
        listing     = engine item "choices", source "recipe choices":
                          one line "- {key}: {when}" per choice
        schema      = SchemaBuilder.ForChoices(step.Choices)

        try:
            plan   = await env.Models.PlanAsync(step.Model, step.Options, ct)
            prompt = await ModelStep.PrepareAsync(env, plan, instruction, context + [listing],
                                                  SchemaBuilder.ContractText(step.Choices), ct)
                     // a context that does not fit throws ContextException: the step FAILS
                     // (it is a recipe problem, not an undecided model)
            reply  = await env.Models.CallAsync(plan, prompt, schema, env.Trace, ct)
            checked = ReplyChecker.Check(reply.Text, schema); emit reply.checked
            if not checked.Ok:
                return Defaulted(step, reason: "reply did not match the choices: " + checked.Error)
        catch ModelCallException e:                        // includes "no model"
            return Defaulted(step, reason: "model call failed: " + e.Message)

        key    = checked.Value["choice"]
        reason = checked.Value["reason"]
        choice = step.Choices.Find(key)
        output = StepOutput(key, Json: checked.Value)
        switch choice.Target:
            GotoTarget(t)        => emit ChoiceMade(step.Id, key, reason, offered, false, route: t)
                                    return Succeeded(output, RouteTo: t)
            RecipeTarget(r, ins) => emit ChoiceMade(..., route: "recipe " + r)
                call = await env.Calls.CallAsync(r, ins, env, ct)
                output = output with { Text = call.Output?.Text ?? key }   // see Output
                return call.Status == Success
                    ? Succeeded(output)                  // continue at step.Goto or next
                    : Failed($"recipe '{r}' (chosen) failed: {call.Message}", output)

    Defaulted(step, reason):
        env.Trace.Emit(ChoiceMade(step.Id, choice: null, reason, offered, defaulted: true,
                                  route: step.Default))
        return Succeeded(StepOutput(step.Default, Json: {"choice": null, "reason": reason}),
                         RouteTo: step.Default)
```

## Output

- `route.choice` — the key picked (null when defaulted).
- `route.reason` — the model's stated reason, or why the default was used.
- `route` (text) — the key, or, when the choice called a recipe, that recipe's output.

## Design choices

- **`default` is for failure, not for "none of these".** A closed list always yields a pick, so
  "nothing fits" must be a listed choice; the lint warns when no choice leads to a failure exit
  ([22](22-lint.md)).
- **A malformed reply defaults instead of failing**, because routing on a guess is worse than taking
  the route the author named for "could not decide".
- **No repair.** A choice is either inside the list or it is not, and constrained decoding keeps it
  inside. Retrying a bad pick would just be asking again until the answer changes.
- **The reason is recorded, not trusted.** It is the model's account after the fact. It is useful for
  measuring decisions — a reason that says "unrelated" next to a real route is a signal to add a way
  out — but nothing routes on it.

## Trace

```
{ "event": "choice.made", "step": "route", "choice": "edit",
  "reason": "The request asks to rename a method in an existing class.",
  "offered": ["question", "edit", "new_file", "none"], "defaulted": false,
  "route": "recipe edit_file" }
```

Across runs, `choice.made` events give the distribution of routes per recipe and per model — which
is how you see a router that always picks the same key.

## Tests

With a fake model gateway and a fake recipe caller:
- A valid reply routes to its `goto`.
- A recipe choice calls the caller with the mapped inputs; child success continues, child failure
  fails.
- A model error and an invalid reply both route to `default`, with the cause recorded.
- The prompt contains the choices block and the contract text.
