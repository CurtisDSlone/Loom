# Writing Go: the rules every unit follows

The base runbook for writing Go in this harness. It holds what is true of every unit, whatever the
task. What only some tasks need is under `supplemental/`, pulled by a search against the task, so
this file stays short enough to send on every call.

Read it with whatever supplemental the task pulled in.

## The shape of a unit

- One `package` clause, then imports, then the code.
- Exported names carry a doc comment that starts with the name. Unexported ones carry one when the
  reason is not obvious from the code.
- Errors are values: return them, do not panic. A library never calls `os.Exit`.

## What the checker rejects

The check is `gofmt -e` then `go vet`, so code that parses but is wrong still fails.

| Rejected | Why |
|---|---|
| An unused import or variable | A compile error in Go, not a warning |
| `fmt.Printf("%d", "text")` | vet checks format verbs against their arguments |
| A missing `package` clause | Nothing compiles without one |
| A lock copied by value | vet catches `sync.Mutex` passed or returned by value |

## Naming

- Packages are one lower-case word, no underscores: `search`, not `search_utils`.
- An interface of one method is named for the method: `Reader`, `Stringer`.
- Acronyms keep their case: `URL`, `ID`, `HTTP` - `userID`, never `userId`.

## Comments say why

The code says what it does. A comment earns its place by recording a decision, a measurement, or a
trap. Do not narrate the next line.
