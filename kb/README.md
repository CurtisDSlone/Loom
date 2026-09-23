# kb — the knowledge base

Corpora a `find` binding searches. A recipe names a directory, `find` ranks every document under it
with BM25 against the task, and the best `k` go into the prompt whole.

## How this differs from a runbook

A **runbook** (`context/runbooks/`) is guidance: what is true of every task of its kind, written by
you, read on every call that binds it. A **knowledge-base document** is reference: one API, one
error, one technique, read only when a task's words match it.

The practical difference is cost. A runbook is paid for on every run that pulls it, so it stays
short. A corpus can hold thirty thousand documents, because a search reads only the few that matched.

## Indexing

Under about a thousand documents, a search reads the directory. Past that it needs an index:

```
loom index            # every corpus a find binding names
loom index kb/go      # just one
```

The index stores postings, not the text, and says "up to date" when the corpus has not changed.
Delete `.index/` whenever you like — it rebuilds.

## What BM25 can and cannot do

The ranking is lexical: it matches the words a query and a document share, weighted so a rare word
counts for more than a common one. It has no idea what anything means.

Measured on this corpus:

| Query | Picked | Score |
|---|---|---|
| `how do I cancel with a context deadline` | `context.md` | 7.5 |
| `context cancellation` | `context.md` | 5.3 |
| `how do I cancel a slow operation` | `strings.md` | 3.3 |

The third is wrong, and it is wrong for a reason worth knowing: the query and `context.md` share
almost no vocabulary, so a weak match elsewhere wins. A search is only as good as the words the
document happens to use.

Two things follow. **Write a document in the words someone would search for** - if it is about
cancelling slow work, the word "cancel" belongs in it. And **check what is actually being pulled**
with the retrieval section below, rather than assuming the corpus is doing its job.

## Seeing whether it earns its window

```
loom run ask "how do I wrap an error" --trace t.jsonl
loom stats t.jsonl
```

The `retrieval` section names every document a corpus actually put in front of the model and how
often. A document that never appears is not being found; a corpus whose searches mostly find
nothing is the wrong corpus for those questions.
