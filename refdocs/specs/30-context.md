# 30 — Context: resolving bindings

**Project:** `Harness.Engine`

## Purpose

Turn bindings into text: for a step's context (labeled items for the prompt), and for single values
(tool arguments, stdin, recipe inputs, branch values, foreach items, exit output). Applies caps,
marks cuts, and reports sizes.

It does not format anything for the model — that is [31-prompt.md](31-prompt.md).

## Depends on

- `Binding`, `Reference`, `NamedBinding` records ([20-recipe-model.md](20-recipe-model.md))
- `IFileReader`, `RootedPath`, `Glob` ([13-layout.md](13-layout.md))
- `IRunValues`, a read-only view of run state ([50-engine.md](50-engine.md) implements it)
- `IEnvReader`, a read-only view of the env table ([33-env.md](33-env.md))
- `TokenEstimate` — the engine's one size estimate, shared with fitting ([37](37-fit.md))
- `TraceScope` ([51-trace.md](51-trace.md))

## Provides

```
interface IRunValues
    string?     Input(string name)
    StepOutput? Output(string stepId)         // null: the step has not run on this path
    StepOutput? MostRecentOutput()            // the last step in this recipe that produced one
    string?     Run(string name)              // run.workspace, run.id
    string?     Item                          // the current foreach item, or null

record StepOutput(string Text, JsonNode? Json = null)   // Json set for fills / choose / branch /
                                                        // foreach / JSON tools / exits that carry it

record ResolveScope(IRunValues Values, IEnvReader Env, IFileReader Fs, TraceScope Trace, string Root)

class ContextResolver(IReadOnlyList<IBindingSource> sources)
    const int DefaultCap = 100_000
    static ContextResolver Default                        // the six sources below
    IReadOnlyList<ResolvedItem> ResolveContext(IReadOnlyList<NamedBinding> items, ResolveScope scope)
    Resolved                    ResolveValue(Binding binding, string label, ResolveScope scope)

record Resolved(string Text, string Source, int OriginalChars, bool Truncated, JsonNode? Json = null)
record ResolvedItem(string Name, Resolved Value, FitPolicy Fit = Keep, CutFrom CutFrom = End)

class ContextException(string message) : Exception     // a binding that cannot resolve

static class Cutter
    (string Text, bool Cut) Cut(string text, int cap, CutFrom from = End)
static class JsonPath
    JsonNode? Navigate(JsonNode? node, IEnumerable<string> fields, string reference)
    string    Render(JsonNode? node)                     // string as itself; null as ""; else compact JSON
```

### One source per binding form

```
interface IBindingSource
    bool    Handles(Binding binding)
    string  Describe(Binding binding)                    // "input.task", "file context/x.md"
    Fetched Fetch(Binding binding, ResolveScope scope)   // raw text, before capping

record Fetched(string Text, JsonNode? Json = null, bool SelfCapped = false, bool Truncated = false)
    // SelfCapped: the source applied max_chars itself (whole-document reads), so the resolver
    // does not cut again; Truncated says whether it left anything out

ContextResolver.Default = [ RefSource, ValueSource, FileSource, EnvSource, ReadSource, FindSource ]
```

A new source is one class and one registry line; `FindSource` ([38](38-find.md)) is the newest one.

## Pseudocode

```
ResolveContext(items, scope):
    for each (name, binding), in declared order:
        ResolvedItem(name, ResolveValue(binding, name, scope), binding.Fit, binding.CutFrom)

ResolveValue(binding, label, scope):
    source  = sources.First(s => s.Handles(binding))
    fetched = source.Fetch(binding, scope)               // throws ContextException on failure
    cap     = binding.MaxChars ?? DefaultCap
    (text, cut) = fetched.SelfCapped ? (fetched.Text, false) : Cut(fetched.Text, cap, binding.CutFrom)
    truncated   = cut or fetched.Truncated
    result = Resolved(text, source.Describe(binding), fetched.Text.Length, truncated,
                      Json: cut ? null : fetched.Json)   // cut text no longer matches its JSON
    scope.Trace.Emit(ContextBound(label, result.Source,
                                  originalChars: fetched.Text.Length, keptChars: text.Length,
                                  estTokens: TokenEstimate.Of(text), truncated))
    return result

RefSource.Fetch(b, scope):
    ref = b.Ref
    Input: scope.Values.Input(ref.Name)  ?? throw "input '{name}' has no value"
    Run:   scope.Values.Run(ref.Name)    ?? throw "'{ref}' has no value"
    Item:  item = scope.Values.Item      ?? throw "'item' is only available inside a foreach step"
           no fields: item
           fields:    parse item as strict JSON, else throw "the item is text, not a JSON object"
                      navigate the fields
    Step:  output = scope.Values.Output(ref.Root) ?? throw "step '{root}' has not run on this path"
           no fields: output.Text, with output.Json
           fields:    output.Json ?? throw "step '{root}' produced text, not JSON; '{ref}' has no fields"
                      navigate the fields
    navigate: an object field by name     (missing  => "'{ref}': no field '{f}'")
              an array element by index   (past end => "'{ref}': index {i} is past the end (n items)")
    a navigated value renders with JsonPath.Render, and keeps its JSON when it is an object or array

ValueSource.Fetch(b)   => b.Text
FileSource.Fetch(b)    => scope.Fs.ReadText(b.Path) or throw "file not found: {path}"
EnvSource.Fetch(b)     => scope.Env.Get(b.Name) ?? throw "{name} is not in the run's environment"
                          // HARNESS_ENV reads as absent: the export file is per tool run

FindSource.Fetch(b):     // 38-find.md: BM25 over every document under a directory, best k, whole
                         // documents assembled exactly as ReadSource assembles them

ReadSource.Fetch(b):                                     // see 12-references.md
    paths = for each pattern, in the order written: Glob.Match (ordinal path order);
            no match => throw "'{pattern}' matches no files"; a path already taken is skipped
    limit = b.MaxChars ?? DefaultCap
    for each path, by position:
        position >= k                                  => left out
        block = "--- {path} ---\n" + text.TrimEnd() + "\n"
        over the limit and it is the first document   => Cut(block, limit, cut_from); truncated
        over the limit otherwise                        => left out
        else append block and a blank line
    anything left out => "[... {n} more document(s) not included: {paths} ...]"; truncated
    return Fetched(text, SelfCapped: true, Truncated: ...)
```

### Cutting

```
Cut(text, cap, from):
    if text.Length <= cap: return (text, false)
    end   (default): keep a head of `cap` characters
                     "{head}\n[... cut: kept {n:N0} of {total:N0} characters ...]"
    start:           keep a tail of `cap` characters
                     "[... cut: kept the last {n:N0} of {total:N0} characters ...]\n{tail}"
    middle:          keep cap/2 from the head and the rest from the tail
                     "{head}\n[... cut: kept {n:N0} of {total:N0} characters, from both ends ...]\n{tail}"
    a head or tail moves to a line break when that costs under 20% of it,
    and never splits a surrogate pair
```

The marker is in the text the model sees. A cut is never invisible to the model, the operator, or
the trace.

## Errors

A binding that cannot resolve throws `ContextException`. The step fails with that message, and the
step's `on_fail` route applies:

```
step 'create': step 'plan' has not run on this path
```

## Trace

`context.bound` for every resolved binding — context items, tool args, stdin, recipe inputs, branch
values, foreach items, exit output:

```
{ "event": "context.bound", "label": "rules", "source": "file context/csharp5.md",
  "originalChars": 14212, "keptChars": 6043, "estTokens": 1889, "truncated": true }
```

Those fields answer the measurement questions directly: what filled the window, how big each piece
was, and what was cut. Labels are the item name for context, and `args.x`, `stdin`, `inputs.x`,
`value`, `items`, or `output` for single values.

## Tests

- Each source, alone, with fake `IRunValues`, `IEnvReader`, and `IFileReader`.
- `plan.name` on JSON; `plan.count` renders `3`; `plan` on a text-only step with a field fails;
  `files.0.output` indexes an array.
- A reference to a step with no output names the step.
- `Cut` at the cap, with a line break inside the last 20%, outside it, and on a surrogate pair;
  `start` keeps the end and `middle` keeps both ends.
- `read`: path order, `k`, whole-document cuts with the closing note, and a first document over the
  limit cut with the marker.
- `find`: see [38-find.md](38-find.md).
- Every resolution emits exactly one `context.bound`.
