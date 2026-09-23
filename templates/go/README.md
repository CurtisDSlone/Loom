# {{Name}}

A Go program, made by loom from `templates/go`.

    go build -o /dev/null ./...    # does it compile
    go vet ./...                   # does it look right
    go test ./...

`specs/` holds the pseudocode each unit is written from; `src/` holds the Go. They are committed
together, so `loom tool spec_status {{name}}` can tell a unit whose spec moved from one whose has
not.
