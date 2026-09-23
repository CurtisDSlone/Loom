# templates

What a new project starts as. `spec_new` copies one of these into the workspace and substitutes the
project's name; nothing here is built into a tool, so changing what a project starts with is
editing a file, not editing a script.

```
loom tool spec_new todo                    # templates/go, the default
loom tool spec_new todo template=go
```

## Substitution

Two placeholders, replaced in every text file including the dotfiles:

| Placeholder | Becomes |
|---|---|
| `{{name}}` | the project's name as given: `todo` |
| `{{Name}}` | the same with its first letter capitalised: `Todo` |

A file with no placeholder is copied unchanged, and a binary file is copied untouched.

## What a template holds

`go/` is the worked example:

```
go.mod              module {{name}}
src/main.go         the entry point, so a fresh project builds before it does anything
README.md           what the project is, for whoever opens it
session.md          the per-project context buffer - see below
.gitignore          the built binary takes the module's name, so it is named here
.vscode/            build, vet and test as tasks, and gofmt on save
```

`spec_new` adds `specs/` and `src/` if the template does not have them, and runs `git init` so the
project keeps its own history — which is how `spec_status` tells a unit whose spec moved from one
whose has not.

## session.md is the point

Every template carries one, and it is the project's own context buffer:

```sh
session workspace/todo/session.md      # point pin, ctx and q at it
go test ./... 2>&1 | pin tests
q "which test is failing and why"
```

It starts with a paragraph saying what the project is and how it is built, so a question asked
against it is answered in the project's own terms before anything has been pinned. That paragraph
is the thing worth writing carefully when you add a template: it is read on every question asked in
that project.

## Adding one

Make a directory, put the files in it with `{{name}}` where the name goes, and add its name to the
`template` argument's `enum` in `tools/tools.yaml` — the enum is what stops a value naming a
directory that is not a template.
