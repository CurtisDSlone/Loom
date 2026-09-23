# How a runbook is shaped

A runbook is standing guidance a recipe hands the model, or that you read yourself. This note is the
convention the others follow, so a new one is written the same way and read the same way. It is not
itself a runbook and no recipe pulls it.

## Two layers

- A **base runbook** is bound by name and read on every call of its kind. `go.md` is the one here:
  it holds what is true of every Go unit, and it is paid for on every run that binds it.
- A **supplemental** under `supplemental/` is pulled on demand, by a `find` binding that searches
  this directory against the task. It holds what only some tasks need - concurrency, errors,
  testing - so a task about string handling does not pay for the goroutine rules.

That split is the whole point. A base runbook that tried to cover every sub-scenario would be too
long to send on every call; a set of supplementals with no base would have nothing holding the
common rules. Together, a run pays for the common guidance once and for the specific guidance only
when the task actually calls for it.

## The header, which does not vary

- **The title says what it is and when it is read.** "Writing Go: the rules every unit follows",
  not a bare noun.
- **The first paragraph gives the scope and the companion.** What this covers, and the runbook it
  is read beside when there is one.
- **A supplemental declares its trigger.** It is chosen by a search matching it, so it opens by
  saying it is read on demand and lists the words that select it. This is the one field that does
  work rather than orient a reader: get it wrong and the runbook is never pulled. A base runbook
  bound by name has no trigger and needs none - the field exists exactly where it is load-bearing.

## What a runbook is not

A runbook holds what is true of **every** unit or task of its kind. It does not hold one project's
facts - those go in the project's own notes. It does not hold one API's details - those are in the
knowledge base, read only when a task asks. A runbook is read on every call that pulls it and paid
for on every one, so a section half the readers do not need is in the wrong place.

When a runbook starts to name a specific address, a specific file, a specific version, that line
belongs somewhere else.
