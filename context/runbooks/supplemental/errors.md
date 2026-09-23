# Errors: wrapping, checking and what a caller can do

Read on demand, beside `go.md`, when a task returns or inspects errors.

**Search words:** error, err, wrap, unwrap, errors.Is, errors.As, sentinel, fmt.Errorf, panic,
recover, fail, failure, validation, custom error

## The rules

- **Wrap with `%w` when the caller might want the original.** `fmt.Errorf("reading config: %w", err)`
  keeps `errors.Is` and `errors.As` working through the chain. `%v` flattens it to text and throws
  the type away.
- **Wrap with context the caller does not already have.** "reading config" is worth adding;
  "error:" is not. The message reads as a sentence from outermost to innermost:
  `reading config: opening /etc/x.conf: permission denied`.
- **A sentinel is a package-level `var ErrThing = errors.New("thing")`**, compared with
  `errors.Is`. Never compare error strings.
- **A custom type is for an error carrying data.** Implement `Error() string`, and reach it with
  `errors.As(err, &target)`.
- **Panic is for a bug, not a condition.** A missing file is an error; an index out of range in
  code that computed the index is a panic, and it should stay one.

## Checking

```go
var ErrNotFound = errors.New("not found")

// errors.Is walks the %w chain looking for a sentinel.
if errors.Is(err, ErrNotFound) {
	return defaultValue, nil
}

// errors.As walks it looking for a type, and fills the target.
var perr *fs.PathError
if errors.As(err, &perr) {
	log.Printf("failed on %s", perr.Path)
}
```

## What not to do

- Do not log an error and return it too: the caller decides, and two lines for one failure is noise.
- Do not return a bare `err` from a function whose name is the only context: wrap it.
- Do not use `panic` to unwind across a package boundary. A caller cannot see it coming.
