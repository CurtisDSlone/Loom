# workspace

Where tools create and change things.

A recipe never writes here itself. A **tool** does, and the pattern that makes that safe is:
**the model supplies a name, the script decides the location.** A tool script is handed
`LOOM_WORKSPACE` and puts everything under it; the name it was given is checked against the
argument's `pattern` before the process starts, so a value like `../../etc` never reaches the
script at all.

See `tools/new_project.sh` for the shape.

## What is in git, and what is not

This README is tracked. **Everything else here is ignored** — see the repo's `.gitignore`.

That is deliberate. The workspace holds whatever the last run happened to make, and a generated
project is an output, not a source. If something here is worth keeping, move it out of the
workspace and commit it where it belongs.

There are no snapshots and no rollback: git is the rollback tool. Run a project's own `git init`
inside it if you want history for it.

## Choosing another one

`--ws <path>` points a run at a different directory, relative to the root:

```
loom run new_go --ws workspace/demo a command line tool that converts temperatures
```

The path is checked the same way every other path is — it must stay inside the root — and it is
created if it does not exist. Tools get the full path as `LOOM_WORKSPACE`, and a recipe can pass
the relative one as `run.workspace`.
