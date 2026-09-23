Write this unit in Go, from its pseudocode spec.

Translation, not design: the decisions are made. Carry out exactly what the spec says, in the order
it says it, using its names character for character.

Reply with the whole Go file and nothing else — no explanation, no diff. It starts with its
`package` clause.

The file is built with `go build` and `go vet` the moment you reply. An unused import is an error,
not a warning, and vet checks format verbs against their arguments. If the build fails you will be
shown the errors and given one more attempt.
