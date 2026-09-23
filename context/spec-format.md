# Reading a spec

A spec describes one unit of a program in pseudocode. Your job is translation: write that unit in
Go, following `runbooks/go.md`. The design decisions are already made in the spec - carry them out,
do not revisit them.

The spec is language-neutral on purpose. It says what the unit holds and does; the runbook says
what that becomes in Go.

## The header

- `name:` the unit's name. Its type and its files take this name exactly.
- `intent:` one line on what the unit is for.
- `uses:` the other units it calls, or `none`. Their files, exactly as already written, are given to
  you under `uses`.
- `constraints:` rules the code must keep, such as "no input or output of any kind".
- `role: entry` marks the unit that is the program's entry point. A program has exactly one. Its
  `function Main` is where the program starts; in Go that is `func main()` in `package main`, and
  its file is `src/main.go`. It is not an ordinary function with that name.

## Types

| Spec | Means |
|---|---|
| `string`, `int`, `bool` | text, a whole number, true or false |
| `list<T>` | an ordered list that can grow |
| `map<K,V>` | a lookup from K to V |
| `optional<T>` | a T, or nothing |
| `enum X { A, B }` | a closed set of named values |
| `record X` + fields | plain data: public fields in the order written, no behaviour |
| `class X` + `fields` + methods | the fields are private state, starting at the values given; the methods are public, in the order written |
| `function F(a: T) -> R` | a free function taking a T and returning an R |

`name : Type = value` is a field and its starting value.

`one X : name` declares the single X the program keeps for as long as it runs, named so that free
functions can reach it. A `function` written beside a class, rather than in it, is one that
something outside the program calls - it has no object of ours to be called on.

## What each type becomes in Go

| Spec | Go |
|---|---|
| `string`, `int`, `bool` | `string`, `int`, `bool` |
| `list<T>` | `[]T` |
| `map<K,V>` | `map[K]V` |
| `optional<T>` | `*T`, or `(T, bool)` where a pointer would be awkward |
| `enum X { A, B }` | a named type with `iota` constants, and a `String()` method if the spec prints it |
| `record X` | a struct with exported fields, in the order written |
| `class X` | a struct with unexported fields and exported methods, in the order written |
| `function F(a: T) -> R` | `func F(a T) R` |
| `one X : name` | a package-level `var name X` |

A unit whose spec can fail returns an `error` as its last result, even where the pseudocode does
not say so - that is Go's convention and the runbook's rule.

## Pseudocode

- Blocks are indented. `if` / `else`; `loop` repeats forever and is left by `return`; `while c`
  repeats while c holds; `break` leaves the loop and `continue` starts the next turn;
  `for each x in xs`; `for each x in xs, numbered from 1 as i` also counts.
- `sort xs by field descending` puts the list in that order - `ascending` too, and `then by other`
  decides ties. Items the order does not separate stay as they were.
- `match v` is followed by `Case -> result` lines, one per case.
- `print x` writes x and a newline. `write x` writes it with no newline. `read line` reads one line
  of input; `end of input` is true when there is no more.
- `a ? b : c`, `not`, `and`, `or`, `==`, `<`, `>`. `+` adds numbers and joins strings; a number
  joined to a string is written as its digits. `-`, `*`, `/` and `%` (the remainder) are numbers
  only. `length(xs)` is the number of items; `xs[i]` counts from 0;
  `append x to xs` adds x at the end.
- `[ {"Back", MainMenu, None} ]` is a list of records, their fields in declaration order. A record
  value is written that way wherever it appears - `{title, 1}`, the values alone in the order the
  record declares them, never with the field names in front of them. Enum values are written bare
  (`MainMenu`).
- On a `map<K,V>`: `m[k]` is the value at k, and the empty value (`0`, `""`) where there is none;
  `m[k] = v` sets it; `has(m, k)` is true when k is in the map; `for each k, v in m` visits every
  pair, in order of k.
- On text: `x starts with y` is true when x begins with y; `trim x` is x with the spaces at both
  ends taken off; `x after y` is what follows the first y in x.
- `take the first item of xs` removes it from the list and gives it back.
- `start a worker that` runs the block indented under it somewhere else, and the line after it runs
  at once, without waiting. Whatever the block touches has to be safe to touch from two places at
  the same time - a unit it hands work to says so in its `constraints:`.
- `#` starts a comment. Comments state rules: follow them exactly like code.

## Examples

The entry unit's spec ends with an `examples` section. Each line gives what is typed into the
program and what must then be true of what it prints. They are run against the built program, so
the code must make every one of them hold.

```
examples
    input 2 1 3     -> titles: Main menu, About; prints "invalid choice" once; last line: bye
    input (nothing) -> line: choices: 0, invalid: 0, screens: 1; exit: 0
```

- `input a b c` - each word is typed as its own line of input, in order. `(nothing)` types nothing
  and closes the input at once.
- `->` separates the input from the checks, and `;` separates one check from the next.

| Check | Holds when |
|---|---|
| `shows: a, b, c` | those texts appear in that order, each starting a line (`titles:` is the same check) |
| `prints "x" once` | exactly one line contains that text - `twice` and `3 times` too |
| `line: x` | one printed line is exactly that text (`summary:` is the same check) |
| `last line: x` | the last line that is not blank is exactly that text |
| `exit: 0` | the program ends with that exit code |

A check written any other way is an error, not a guess: keep to these.

## Rules

1. Implement exactly what the pseudocode says, in the order it says it. Add no behaviour, checks or
   output it does not ask for.
2. Use the names as written - types, fields, methods, enum values - and every string character for
   character.
3. Add no public member the spec does not have: no extra getters, setters or constructors.
4. When the files of a unit you use differ from how a spec words it, the files win: call what is
   actually there.
5. Where the spec is silent, choose the simplest thing and say what you chose in a one-line comment.
