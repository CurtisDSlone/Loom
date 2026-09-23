# 38 — Find: ranking a directory of documents

**Project:** `Harness.Engine` (the search), `Harness.Recipes` (what counts as a document)

## Purpose

Put the runbooks that match a query into a step's context, instead of the operator naming the file
every time. This is Ratchet's knowledge-base search: BM25 over whole documents, the best `k` of them
concatenated into one context item.

`read` is for documents the recipe names. `find` is for a corpus the recipe searches.

## The recipe side

```yaml
context:
  task: input.task
  runbooks: {find: context/runbooks, query: input.task, k: 3, max_chars: 4000}
```

| Key | Meaning |
|---|---|
| `find` | the directory to search, relative to the root. Searched recursively, at any depth |
| `query` | a binding: a reference, `{value: ...}`, `{file: ...}`, or `{env: ...}` — never another search |
| `k` | how many documents to take, best first. Default 3, cap 50 |
| `max_chars`, `cut_from`, `fit` | as for any binding; documents are cut whole, as in `read` ([12](12-references.md)) |

The query is a binding so it can carry its own `max_chars`: a repair step can search with the
compiler's own output as the query, capped to its first lines, which is how Ratchet's fix node
grounds itself.

## Depends on

- `IFileReader`, `RootedPath`, `Cutter`, `TraceScope`, and `SearchIndex` when the corpus has one
  ([39](39-index.md)) - nothing else. `DocumentFiles`, below, lives in `Harness.Recipes` so that the
  lint, the engine and `harness index` agree on what a corpus is.

## Provides

```
// Harness.Recipes - the corpus rule, shared by lint and the engine
static class DocumentFiles
    IReadOnlyList<string> Extensions      = [".md", ".markdown", ".txt", ".text"]
    IReadOnlyList<string> SkipDirectories = [".git", ".index", "bin", "obj", "dist", "node_modules"]
    const int MaxDocuments = 1_000        // what a search may read; `harness index` lifts it
    const int NoLimit      = int.MaxValue // what a build passes, having no window to fill
    bool IsDocument(RootedPath path)
    IReadOnlyList<RootedPath> Under(RootedPath directory, IFileReader fs, int limit = MaxDocuments)
    (int Documents, long Newest) Stamp(RootedPath directory, IFileReader fs)   // metadata only (39)

// Harness.Engine
static class SearchWords
    List<string> Of(string text)          // lowercase [a-z0-9_] runs, each stemmed
    string       Stem(string word)

record SearchDocument(string Id, string Title, string Text)
record SearchHit(string Id, double Score)
record SearchResult(IReadOnlyList<SearchHit> Hits, int Matched,     // Matched >= Hits.Count
                    IReadOnlyList<string> Terms)                    // the words that were allowed to score

static class SearchTerms
    const int Enough = 50                 // below this, every query word scores
    IReadOnlyList<string> Scoring(terms, Func<string, int> documentFrequency, int documents)

static class Bm25
    const double K1 = 1.5, B = 0.75
    SearchResult Rank(IReadOnlyList<SearchDocument> documents, string query, int k)

static class DocumentCorpus
    (string Meta, string Body) Split(string text)   // a leading HTML comment, and the rest
    string Title(string text, RootedPath path)      // the first non-empty line decides
    string Body(string text)                        // what the model is shown
    string Heading(string text, RootedPath path)    // what is scored: the title, plus any metadata

class FindSource : IBindingSource                      // registered in ContextResolver.Default
```

## Scoring

Ported from Ratchet's `search.go`, constant for constant, so a directory that is a knowledge base
there ranks the same here:

```
tokens(text)  = lowercase, split on anything outside [a-z0-9_], stem each token
stem(word)    = first of "izations|ization|ies|ing|edly|ed" that leaves >= 3 characters
                  (ies -> y); else "es" after ch/sh/s/x/z -> strip 2, other "es" -> strip 1 (len >= 5);
                  else trailing "s" when len >= 4 and not "ss"
document      = one whole file; its text is Title + " " + body, so the title counts once more
                a leading HTML comment (Ratchet's <!--icm ... --> header) is dropped first
                an empty document is not a candidate at all: its file name would be all it scored on
idf(term)     = ln(1 + (N - df + 0.5) / (df + 0.5))         // stays positive, as in Lucene
score(doc)    = sum over the query's distinct terms of
                idf * (f * (k1 + 1)) / (f + k1 * (1 - b + b * len / avglen))
keep          = score > 0
order         = score descending, then path ordinal
```

**No stopword list**, and none is needed: `idf` already discounts a word that is in every document.

**An index, when the corpus has one.** A directory of runbooks is read and scored on every search.
A knowledge base is not: `harness index` builds a postings index and a search then touches only the
documents holding the query's words ([39](39-index.md)). Without an index a corpus over
`MaxDocuments` fails with the message that names the verb. Ratchet cached a corpus's *text* under
`.index/`, which removes the file-read cost but not the scoring cost; this stores postings, which
removes both.

**Common words do not decide.** BM25's IDF discounts a word that is everywhere, but it never stops it
from matching. On the 24,537-document corpus this was first tried against, `how do I P/Invoke
GetWindowText` matched 8,627 documents and the top three scores were 14.3, 14.2 and 14.1 - all noise,
because "how", "do" and "i" swamped the words that meant something. So on a corpus of at least 50
documents, a word in more than a tenth of them does not score while the query has a rarer word to
offer. A query of nothing but common words still scores on them, and below 50 documents nothing is
dropped, because a tenth of a small corpus says nothing. The words that scored are in the trace.

**An empty query skips the corpus.** A step that searches several libraries can decide one of them
has nothing to offer and pass it an empty query - the shape Ratchet's planner uses. Nothing is
searched and the item says `[kb/x was not searched: the query was empty]`, rather than arriving
silently empty.

**A metadata block is searched but not shown.** A leading HTML comment - Ratchet's
`<!--icm ... -->` header - is scored with the title and kept out of the prompt, because an operator
who wrote `"keywords": ["P/Invoke", "DllImport"]` meant those words to find the document, and the
model does not need the bookkeeping.

**Directory links are not followed**, by the file reader, for every binding. A junction pointing at
its own parent would otherwise walk the same documents at 17 different paths - which fills the `k`
slots with one file and collapses BM25, because every term then appears in every "document" - and a
link can also point outside the root, which is the one thing `RootedPath` exists to prevent.

**Five deliberate differences from Ratchet**, all for repeatability and observability:

1. Query terms are summed in a fixed order, and documents that tie are ordered by path. Ratchet's Go
   map iteration and unstable sort can reorder equal hits between runs.
2. The ranking is recorded (`find.ranked`) and shown. Ratchet never surfaces a score.
3. A query that matches nothing leaves a visible note in the context item rather than an empty slot.
4. Empty documents are skipped, directory links are not followed, and the block separator is derived
   from the documents when one of them contains a line shaped like a block header - so a document
   cannot pass its own text off as another document's.
5. Common words are held back from the ranking on a corpus large enough for that to mean something,
   and a metadata block is scored without being shown.

One accepted difference: a first-line title is cut at 80 **characters** here and 80 **bytes** in
Ratchet, so a non-ASCII first line can title slightly differently. Nothing else about ranking
depends on it.

## Pseudocode

```
FindSource.Fetch(binding, scope):
    query = the query binding, resolved by its own source, cut to its max_chars from its cut_from
            end, WITHOUT a marker (a marker's words would be scored as query terms)
    query is blank                      -> the corpus is skipped, visibly (above)
    stamp = DocumentFiles.Stamp(directory, fs)          // count and newest write time, metadata only
    no documents                        -> ContextException "no documents to search (.md, ...)"
    a fresh index for this corpus       -> rank against it, read only the hits ([39](39-index.md))
    over MaxDocuments and no index      -> ContextException naming `harness index`
    documents = for each path: (path, Heading(text, path), Body(text)), skipping empty ones
                                                        // only without an index: every file is read
    none left                           -> ContextException "every document under it is empty"
    hits = Bm25.Rank(documents, query, k)          // also reports how many matched at all
    text = hits empty
        ? "[nothing under {directory} matched: {query}]"
        : the hits' documents, best first, assembled exactly as `read` assembles its documents:
          "--- {path} ---" then the text, whole documents only, a closing note for anything
          left out for space ([30](30-context.md))
    emit find.ranked(directory, query (flattened to one line, 120 characters), documents searched,
                     how many matched, whether an index answered, the words that were allowed
                     to score, and each kept hit with its score and whether it was included)
    return Fetched(text, SelfCapped: true, Truncated: anything was left out)
```

A document's **title** is decided by the **first line with anything on it**: the text after `# ` if
it is a heading, the heading text if it starts with any number of `#`, otherwise the line itself (80
characters), and the file name when the document is all whitespace. That is Ratchet's rule, and the
reason for it is that the title is scored with the body: a heading buried in the middle of a file
must not rank the whole file. Naming a runbook well is how an operator steers retrieval.

## Errors

| When | What the step sees |
|---|---|
| the directory holds no documents | `find kb: no documents to search (.md, .markdown, .txt, .text files, there or below)` |
| every document is empty | `find kb: every document under it is empty` |
| over 1,000 documents, no index | `find kb: 30,668 documents, over the 1,000 a search can read; run harness index to build an index for it, or point find at a narrower directory` ([39](39-index.md)) |
| a document cannot be read | the file reader's own message |

Nothing matching is **not** an error: the item reads
`[nothing under {directory} matched: {the query, one line, 120 characters}]`, and the step decides
what that means.

## Lint

`files-exist` warns when the directory does not exist or holds no documents, before a run starts.
A find binding's `query` is walked like any other binding ([22](22-lint.md)), so `refs-resolve`,
`refs-on-path`, `fields-known` and `unused-inputs` all see it.

## Trace

```
{ "event": "find.ranked", "directory": "kb",
  "query": "snippet.cs(7,23): error CS1056: Unexpected character '$'",
  "documents": 8, "matched": 2, "indexed": true, "terms": ["cs1056", "snippet", "unexpected"],
  "hits": [{"path": "kb/errors/cs1056.md", "score": 8.107, "included": true},
           {"path": "kb/errors/cs0246.md", "score": 1.513, "included": true}] }
```

`documents` is how many were searched (empty ones are not), `matched` how many scored above zero,
and `hits` the best `k` of those - so `matched` can be larger than `hits`. `terms` is the words that
were allowed to score, which is how a surprising ranking gets explained; `indexed` says whether an
index answered ([39](39-index.md)).

The console shows one line — `find  kb  2 of 8 documents matched (index)  kb/errors/cs1056.md 8.1 · ...` — and
`harness stats` totals, per step, how many searches ran, how many found nothing, and which documents
were actually put in the window. That last number is the one worth watching: a runbook that never
gets retrieved is a runbook the corpus does not need.

## Measured (2026-09-17, `native`, an 8-document corpus of C# error and topic runbooks)

| Query | Retrieved |
|---|---|
| `snippet.cs(7,23): error CS1056: Unexpected character '$'` | `errors/cs1056.md` 8.1, `errors/cs0246.md` 1.5 |
| `how do I reverse a string and join a list` | `topics/strings.md` 6.6, `topics/collections.md` 3.6 |
| `error CS1644: ... expression-bodied member` | `errors/cs1644.md` 19.5, `errors/cs1056.md` 3.9 |
| `what is the airspeed velocity of an unladen swallow` | `errors/cs1644.md` 3.7, `errors/cs0103.md` 1.4 |

The first three are the point of the feature: the model answered each from the right runbook in
about 320 prompt tokens. The fourth is BM25 with no floor: an off-topic query still shares ordinary
words with some document, so it retrieves something. Ratchet behaves the same way. The harness's
answer is that the scores are on screen and in the trace, so the cost is visible — and `max_chars`
bounds it. A relevance floor (drop a hit below a fraction of what the query could score) is easy to
add if traces show it earning its place; it is not in, because a long query such as a compiler
report legitimately matches only a few of its words.

## Measured (the same day, the ported knowledge base: 30,668 documents, 178 MB)

| | |
|---|---|
| a whole `harness run search`, indexed, cold | ~230 ms, process start included |
| the same corpus with no index | refused: over the 1,000-document cap |
| `how do I P/Invoke GetWindowText` before the common-word rule | 8,627 of 24,537 matched; the top three scored 14.3, 14.2, 14.1 |
| the same query after it | the P/Invoke runbooks, and the trace naming the words that scored |

A corpus this size is what `find` was ported for, and it is why [39](39-index.md) exists. Nothing
about the ranking changes with it: the indexed and unindexed searches return the same documents, in
the same order, with the same scores.

## Tests

- Tokenizer and stemmer against Ratchet's own cases (channels/matches/indexing/policies/goroutines/
  boxes/dishes, and is/bus/css untouched); non-ASCII is not a word.
- Ranking: the relevant document first across word forms; the title counts; a shorter document wins
  over a padded one; only positive scores; at most `k`; equal scores in path order.
- `DocumentFiles.Under`: subdirectories, extension filter, skip list, path order, missing directory.
- `FindSource`: the ranking reaches the context item; `k` and `max_chars` behave as in `read`; a
  query binding's own `max_chars` applies before scoring; an empty query, an empty directory, and a
  query that matches nothing each behave as above; the same query gives the same text every run.
- A whole run: the retrieved document is in the prompt, and `harness stats` counts it, per corpus
  when a step searches more than one.
- The awkward cases the review found: a directory link is not followed, a document at any depth is
  found, an empty document is skipped, a document cannot forge another's block header, and a query
  can be cut from either end.
- The common-word rule: a word in more than a tenth of a large corpus does not score while a rarer
  one is on offer; a query of nothing but common words still scores; a small corpus drops nothing.
- A metadata block is scored and not shown; an empty query skips the corpus with a visible note.
- Indexed and unindexed searches agree, to nine decimal places ([39](39-index.md)).
