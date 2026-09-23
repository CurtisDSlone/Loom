# 31 — Prompt: assembling System and Input

**Project:** `Harness.Engine`

## Purpose

Turn an instruction and resolved context into the two strings sent to the model: **System** (the
operator's instruction, verbatim) and **Input** (every context item, labeled as data). Pure
formatting; no I/O.

## Depends on

- `ResolvedItem` ([30-context.md](30-context.md)), `TokenEstimate`, `TraceScope` (for `Record`)

## Provides

```
record Prompt(string System, string Input, string Tag = "")
        int TotalChars

static class PromptAssembler
    Prompt Assemble(string instruction, IReadOnlyList<ResolvedItem> items, string? systemSuffix)
    void   Record(Prompt prompt, IReadOnlyList<ResolvedItem> items, TraceScope trace)  // prompt.assembled
    string PickTag(IReadOnlyList<ResolvedItem> items)
```

`systemSuffix` is fixed text a step kind adds after the instruction — the output rules for `fills`
and `choose` ([41](41-step-generate.md), [44](44-step-choose.md)). It is engine-authored, never
derived from context.

Steps add their own items before calling `Assemble`: a repair adds `previous_attempt` and
`check_output`; `choose` adds `choices`. The assembler treats every item the same way.

## Pseudocode

```
Assemble(instruction, items, systemSuffix):
    system = instruction.TrimEnd()
    if systemSuffix is not empty:
        system += "\n\n" + systemSuffix
    if items is empty: return Prompt(system, "", tag: "")

    tag = PickTag(items)                              // e.g. "ctx-3f9a1c"
    input = StringBuilder()
    for item in items:
        attrs = $"name=\"{Escape(item.Name)}\" source=\"{Escape(item.Value.Source)}\""
        if item.Value.Truncated: attrs += " truncated=\"true\""
        input += $"<{tag} {attrs}>\n" + item.Value.Text
        input += "\n" unless the text already ends with one
        input += $"</{tag}>\n\n"
    return Prompt(system, input.TrimEnd(), tag)

Escape(text): & " < > as entities; a newline becomes a space

PickTag(items):
    // The block delimiter must not occur inside any block, or content could close its own block
    // early and the rest would read as if it were outside. A tag derived from the content is
    // deterministic, so the same inputs always produce the same prompt.
    hash = Sha256(concat of every item's text)
    loop:
        for n in 0 .. 58:                             // every 6-char window of the 64 hex digits
            tag = "ctx-" + hex(hash)[n .. n+6]
            if no item text contains "</" + tag: return tag
        hash = Sha256(hash)                           // all taken (adversarial input): next round
```

Rendered, for the `csharp` recipe:

```
SYSTEM
Write a complete C# 5 compilation unit for the task. Output only the source.

INPUT
<ctx-3f9a1c name="task" source="input.task">
a function that reverses a string
</ctx-3f9a1c>

<ctx-3f9a1c name="rules" source="file context/csharp5.md" truncated="true">
# C# 5 rules
...
[... cut: kept 6,000 of 14,212 characters ...]
</ctx-3f9a1c>
```

## What this is and is not

The System/Input split keeps context out of the instruction, and the labels tell the model which
text is data. That improves how reliably a model follows the instruction. It is **not** a security
boundary. Measured earlier: Ollama inserts message content into the chat template without escaping,
so text containing a model's own role tokens (`<|end|><|system|>`) was obeyed as a new system
instruction. The unique tag stops content from breaking *this* structure; it cannot stop a model
from being persuaded. The model gateway warns when the Input contains the model's own role tokens
([35](35-model-gateway.md), [90](90-open-questions.md) #9); it changes nothing.

## How it reaches the model

`generate` and `choose` call `ITextGenerator.GenerateAsync(model, prompt: Input, system: System,
options)`. `/api/generate` with a `system` field, single-shot: no conversation history, so every
step sees exactly its own prompt and nothing from earlier steps except what its bindings name.

## Errors

None. Formatting cannot fail.

## Trace

`prompt.assembled`:

```
{ "event": "prompt.assembled", "systemChars": 412, "inputChars": 6380,
  "estTokens": 1698, "items": ["task", "rules"], "tag": "ctx-3f9a1c",
  "system": "<full text>", "input": "<full text>" }
```

`estTokens` is `TokenEstimate` of the System plus the Input. The full texts are included so a run
can show exactly what the model saw; a trace file stores them inline ([51-trace.md](51-trace.md)).

## Tests

- Items appear in order, each wrapped once, with `truncated` only when set.
- A context item containing `</ctx-…>` for the first candidate tag forces the next candidate.
- Same inputs produce byte-identical output.
- An empty item list yields an empty Input and an unchanged System.
