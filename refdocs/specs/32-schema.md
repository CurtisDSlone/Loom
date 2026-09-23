# 32 — Schema: shaping the model's JSON

**Project:** `Harness.Engine`

## Purpose

Build the JSON schema that constrains a model's reply — from a tool's declared arguments (`fills`)
or from a list of choices (`choose`) — and check the reply against it afterwards.

The schema is sent as Ollama's `format`, so the server constrains decoding and the model cannot
emit a key outside it (measured: 3 of 3 replies stayed inside a closed list, even for an off-topic
request). The check afterwards is deterministic and runs anyway: it does not assume the server did
its part.

## Depends on

- `ToolSpec`, `ArgSpec`, `Choice` ([20](20-recipe-model.md), [21](21-tools-model.md))
- `System.Text.Json` node types (`JsonObject`, `JsonDocument`) — no reflection serializer

## The change it needed in `Harness.Core` (done)

`GenerationOptions.Format` (a JSON schema, or null) is sent as the request's `format` field.

## Provides

```
static class SchemaBuilder
    JsonObject ForTool(ToolSpec tool)
    JsonObject ForChoices(IReadOnlyList<Choice> choices)

    string ContractText(ToolSpec tool)                   // the systemSuffix for fills
    string ContractText(IReadOnlyList<Choice> choices)   // the systemSuffix for choose

static class ReplyChecker
    Result<JsonObject> Check(string replyText, JsonObject schema)
        // ok: the parsed object. error: a message naming the first problem
    string AsArgument(JsonNode? value)   // how a reply value becomes a tool argument:
                                         // strings as-is, true/false, whole numbers canonical

static class StrictJson                  // System.Text.Json with duplicate properties refused
    JsonNode? Parse(string text)         // throws JsonException
    JsonNode? TryParse(string text)      // null when it does not parse

static class CodeBlocks
    string? First(string text)           // the first fenced block (``` or ~~~), or null;
                                         // an unclosed fence runs to the end
```

## Pseudocode

```
ForTool(tool):
    props = JsonObject()
    required = []
    for arg in tool.Args:                                  // declared order
        p = { "type": WholeNumber ? "integer" : TrueFalse ? "boolean" : "string",
              "description": arg.Description }
        if arg.Enum is not null:    p["enum"] = arg.Enum as values of the arg's type
                                    // ["1","2"] is [1, 2] for an integer; otherwise no value fits
        if arg.Pattern is not null: p["pattern"] = arg.Pattern     // measured: enforced
        props[arg.Name] = p
        if arg.MustSupply: required.add(arg.Name)
    return { "type": "object", "properties": props,
             "required": required, "additionalProperties": false }

ForChoices(choices):
    return { "type": "object",
             "properties": {
                 "reason": { "type": "string" },           // FIRST, on purpose - see below
                 "choice": { "type": "string", "enum": [c.Key for c in choices] } },
             "required": ["reason", "choice"],
             "additionalProperties": false }

Check(replyText, schema):
    text = replyText trimmed; if it starts with a code fence, the fence's contents
    parse text strictly as a JSON object
        a repeated key                           error "reply repeats a field: {first 200 chars}"
        anything else that is not an object      error "reply is not a JSON object: {first 200 chars}"
    for each required key: present              else error "missing '{key}'"
    for each key in reply: declared             else error "unexpected '{key}'"
    for each key: type matches                  else error "'{key}' should be text | a whole number | true or false"
                  in enum, if any (compared as AsArgument text)
                                                else error "'{key}' = '{value}' is not one of {enum}"
                  matches pattern, if any (ArgRules.Matches: `$` is the very end)
                                                else error "'{key}' = '{value}' does not match {pattern}"
    return ok(parsed)
```

### Why `reason` comes before `choice`

The model writes the reply in schema order. Asking for the reason first means the choice is made
**after** the model has written out its assessment, not before. The pizza test showed the cost of
the other order: a reason saying "not related to programming" attached to a programming route.
Whether reason-first changes the choice rate is measurable from traces, and worth measuring.

### Contract text

```
fills:
  "Reply with only a JSON object for the tool `new_project`: Create a new C# project in workspace/.
   Fields:
   - name: Project name. Text matching ^[A-Za-z][A-Za-z0-9_]{0,40}$.
   - template: Project kind. One of: console, winforms, library."
  // per field, the first that applies: "One of: ...", "A whole number.", "true or false.",
  // "Text matching ..."; then " Optional." or " Optional; default X." when it need not be given.
  // A tool with no arguments: "The object has no fields: reply with {}."

choose:
  "Reply with only a JSON object: `reason` (one sentence) then `choice` (one key from the
   `choices` block). If none fits, pick the choice that says so."
```

The schema constrains the shape; the contract text tells the model what the fields mean.

## Measured (Ollama 0.34)

- `pattern` is enforced by the grammar. A pattern with an unbounded quantifier that the model
  "disagrees" with runs on until `num_predict` and leaves truncated JSON — use bounded quantifiers
  (`{0,40}`), and treat a reply cut at its limit as a failed parse (the engine says so).
- Output follows the schema's `properties` order, so reason-first works.
- `enum: [no, yes]` stays strings.

## Errors

`Check` failures become step failures, or repair attempts when the step has a check
([42-check-repair.md](42-check-repair.md)); in `choose` they take the default
([44](44-step-choose.md)). A `fills` reply cut at its token limit says so in the failure.

## Trace

`reply.checked` (ok, or the first problem). Whether a schema was sent is `model.called.format`.

## Tests

- `ForTool` on the `new_project` spec: two properties, both required, enum carried.
- An arg with a default is not required.
- `Check` accepts a valid reply and names the problem for each kind of invalid one.
- `yes` in an `enum` stays the string `"yes"`.
