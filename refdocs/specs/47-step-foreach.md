# 47 — Step: `foreach`

## Purpose

Run a recipe once per item in a list, in order. The list is a value — usually a model's plan — and
each item is handed to the child recipe as an input.

## Format

```yaml
- id: files
  kind: foreach
  items: plan                   # binding (reference field). One item per line
  recipe: write_file            # runs once per item
  inputs:                       # child input -> binding; `item` is the current item
    path: item
    request: input.request
  max_items: 20                 # optional. Default 20, cap 100. More items is a failure, not a cut
  on_item_fail: stop            # optional. stop (default) | continue
```

## Canonical items

```
Items(text):
    if text parses as a JSON array:
        each element: a string as-is, anything else as compact JSON
    else:
        normalize CRLF and CR to LF
        for each line:
            trim
            remove one leading list marker: "- ", "* ", "+ ", "1. ", "1) "
            trim again
            skip if empty
    return items in order
```

The same text always yields the same items. A model that writes a numbered or bulleted list and a
model that writes bare lines produce the same list.

## Syntax (`Harness.Recipes`)

```
ForeachSyntax : IStepSyntax
    Kind = "foreach"
    items       = m.RequiredBinding("items", Reference)
    recipe      = m.RequiredName("recipe")
    inputs      = m.OptionalMapping("inputs", bindings)
    max_items   = m.OptionalInt("max_items", 1, 100) ?? 20
    on_item_fail= m.OptionalEnum("on_item_fail", stop|continue) ?? stop
```

The reference root `item` is valid only inside a `foreach` step's `inputs`. `item.field` reads a
field when the item is a JSON object.

## Executor (`Harness.Engine`)

```
ForeachExecutor.RunAsync(step, env, ct):
    resolved = env.Resolver.ResolveValue(step.Items, "items", env.Scope)
    resolved.Truncated -> Failed("the items were cut to fit max_chars ...")   // a cut list is not a shorter list
    list = Items(resolved.Text)
    list.Count > step.MaxItems -> Failed("{n} items, over max_items {max}")
    list is empty              -> Succeeded(text "", json [])

    results = []
    for (item, index) in list:
        scope = env.Scope with { Values = ItemValues(env.Scope.Values, item) }
        call  = await env.Calls.CallAsync(step.Recipe, step.Inputs, env with { Scope = scope }, ct)
                // a ContextException building this item's inputs is this item's failure
        results.add({ item, status, output: call.Output?.Text, message: call.Message })
        emit foreach.item(index, item, status)
        if call failed and step.OnItemFail == Stop: break

    output = StepOutput(
        Text: the successful outputs joined by blank lines,
        Json: results as an array)
    any failed -> Failed("{failed} of {n} items failed; first: item {i} '{item}': {message}", output)
    else       -> Succeeded(output)
```

With `continue`, every item runs and the step still fails if any item failed — so `on_fail` sees the
failure, and `files.2.status` shows which.

## Output

- `files` — the successful children's outputs, in order, separated by blank lines.
- `files.N.item`, `files.N.status` (`success` | `failure`), `files.N.output`, `files.N.message`.

## Budget

Every child's steps and tokens count against the run's budget; a long list ends at the step budget
like anything else.

## Trace

`foreach.item` per item: index, item (first 200 characters), status. The children's own events nest
under the step's scope.

## Tests

- Canonical items: bullets, numbers, CRLF, blank lines, a JSON array, a JSON array of objects.
- Items over `max_items` fail before any child runs.
- `stop` ends at the first failure; `continue` runs all and still fails.
- `item` resolves to the current item; `item.name` reads a JSON object item.
- Outputs are addressable by index.
