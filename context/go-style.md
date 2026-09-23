# What the checker rejects

The check is `gofmt -e` followed by `go vet`, so code that parses but is wrong still fails.

- **Unused imports and variables are errors**, not warnings. Import only what the code uses.
- **`fmt.Printf` verbs are checked against their arguments.** `%d` with a string fails vet.
- **A package clause is required.** The file starts with `package main`.
- Formatting is not checked, only that the file parses. Correctness matters, layout does not.

## The shape of a compilation unit

```go
package main

import "fmt"

func main() {
	fmt.Println("hello")
}
```

A function the task asks for goes beside `main`, and `main` may call it.
