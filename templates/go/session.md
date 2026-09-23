# {{Name}}

{{Name}} is a Go 1.26 program, standard library only, built with `go build` and held to `go vet`.
Sources are in `src/`, the pseudocode they are written from is in `specs/`, and the project keeps
its own git history so a spec change can be told from a code change.

Pin what you are looking at here and ask against it:

    cd $LOOM_WORKSPACE/{{name}} && go test ./... 2>&1 | pin tests
    q "which test is failing and why"

