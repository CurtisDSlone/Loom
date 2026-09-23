# 39 — Index: searching a corpus that does not fit in a read

**Project:** `Harness.Engine` (the index), `Harness.Cli` (the verb that builds it)

## Purpose

`find` reads and scores every document under its directory ([38](38-find.md)). That is the right
answer for a folder of runbooks and the wrong one for a knowledge base: 30,668 documents is 178 MB,
and reading it for one query takes seconds and a gigabyte of memory.

An index turns the search around. Instead of asking every document whether it matches, the query's
own words name the documents that hold them.

The index never changes what a search finds — the same corpus and query give the same documents, in
the same order, with the same scores, indexed or not. It changes only what a search costs.

## The operator side

```
harness index                         # every corpus the recipes search
harness index kb/win32 kb/errors      # just these
harness index --force                 # rebuild even when the corpus has not changed
```

With no directory named, `harness index` reads the recipes and indexes every directory a `find`
binding names — the operator should not have to keep a list the recipes already hold.

An index is a build artifact of a corpus. It lives next to it, under `<root>/.index/`, one file per
corpus, named after the directory (`kb/win32` → `.index/kb_win32.idx`). Deleting `.index` costs
nothing but the rebuild.

This is the one thing the engine writes under the root besides the workspace, and only this verb
writes it ([13](13-layout.md)). A run never builds an index: a corpus is the operator's to prepare,
and a model call should not be waiting behind a 60-second walk.

## Depends on

- `DocumentFiles` for what a corpus is and what its stamp is ([38](38-find.md))
- `SearchWords`, `Bm25` constants — the index scores exactly as the scan does
- `IFileReader` for the walk; `System.IO` for the index file itself

## Provides

```
class SearchIndex
    const string Directory = ".index"
    static string FileFor(string root, RootedPath corpus)
    static int    Write(string file, IReadOnlyList<SearchDocument> documents, (int Documents, long Newest) stamp)
    static SearchIndex? Open(string root, RootedPath corpus, (int Documents, long Newest) stamp)
    int Documents
    SearchResult Rank(string query, int k)

// in Harness.Recipes, beside the corpus rule
DocumentFiles.Stamp(RootedPath directory, IFileReader fs) -> (int Documents, long Newest)
```

## The file

Binary, little-endian, written once and read many times:

```
"HIDX", version
stamp:      document count, newest write time in ticks
average document length, in words
documents:  count, then for each: path, length in words        // the order is the document id
terms:      count, then for each, in ordinal order:
              word, how many documents hold it, then that many (document id, times it occurs)
```

Reading it is one pass. The query's words are sorted the same way the file is, so the reader walks
both together, reads the postings for the words the query asks about, and seeks past the rest. A
document's path is needed only for the handful of hits that come back.

**Size**, measured on this corpus: 32.6 MB for 30,668 documents holding 178 MB of text — about 18%.
Per corpus: `kb/win32` 16,819 documents in 18.5 MB, `kb/cppref` 6,640 in 7 MB, `kb/errors` 2,539 in
1.4 MB, `kb/dotnet4x` 67 in 0.2 MB.

## Freshness

The stamp is Ratchet's rule: **how many documents the corpus holds, and the newest write time among
them**. Metadata only — no file is read — so a search can check it every time and a corpus of tens
of thousands checks in milliseconds.

```
Open(root, corpus, stamp):
    no file, wrong magic, wrong version   -> null
    stamp in the file != stamp now        -> null      // added, removed or edited since it was built
    a truncated or unreadable file        -> null      // a killed build is the same as no index
```

`null` means "no index": `find` falls back to reading the corpus when it is small enough
(`MaxDocuments`, 1,000), and otherwise fails with the message that names the verb:

```
find kb: 30,668 documents, over the 1,000 a search can read; run `harness index` to build an index
for it, or point find at a narrower directory
```

What the stamp cannot see is an edit that leaves both the count and the newest write time unchanged —
restoring an older file over a newer one, say. `harness index --force` is the answer, and it is why
the flag exists.

## Measured (2026-09-17, this machine, the ported knowledge base)

| | Scan | Index |
|---|---|---|
| 1,000 documents, warm | 0.61–0.66 s | — |
| 9,990 documents, warm | 2.3–2.5 s | — |
| 48,210 documents, warm | 12.1–12.8 s, 1.12 GB peak | — |
| 30,668 documents (`kb`), a whole `harness run` cold | refused over the cap | **~230 ms**, including process start |

Building: all nine corpora in **7 s** warm (`kb/win32` 16,819 documents in 2.1 s); the first build of
`kb` from cold disk, 178 MB unread, took 58.6 s. A build reads every document once; a search reads
none of them, only the hits it returns.

The scan numbers above 1,000 documents come from the survey that sized this work; the harness itself
refuses them, which is why an index exists.

## Errors

| When | What the operator sees |
|---|---|
| the corpus has not changed | `kb/cppref: up to date (6,640 documents)`, and nothing is read |
| the directory holds no documents | `kb/x: no documents to index (.md, .markdown, .txt, .text)` |
| a document cannot be read | it is skipped; the count of skipped documents is printed to stderr |
| the index cannot be written | `kb: cannot write <path>: <reason>`, and the verb exits 1 |
| no recipe searches anything, and no directory was named | a message naming the verb's argument form, exit 1 |

## Trace

`find.ranked` carries `indexed`, so a trace says which path a search took, and the console shows
`(index)` on the line. Nothing else changes: the ranking, the scores and the hits are the same either
way ([38](38-find.md)).

## Tests

- **The agreement property**: over a 60-document corpus, the indexed and unindexed searches return
  the same documents, in the same order, with the same scores to nine decimal places, and the same
  scoring words — for a matching query, a common-word query, and one that matches nothing.
- A document added, and an edit that leaves the count alone, each make the index stale.
- A truncated index, a file that is not an index, and no file at all all read as "no index".
- The index file is named after its corpus and lives under `.index`, which the corpus walk skips.
