# Testing: table-driven tests, and what a test is for

Read on demand, beside `go.md`, when a task writes or changes tests.

**Search words:** test, testing, table-driven, subtest, benchmark, fuzz, mock, fake, coverage,
assert, t.Run, golden, fixture, TestMain

## The rules

- **A test that cannot fail is not a test.** When a test is written for a bug, check it against the
  unfixed code first and watch it fail. A test written after the fix, never run against the break,
  proves nothing.
- **Table-driven by default.** One `[]struct` of cases, one loop, `t.Run(c.name, ...)` so a failure
  names itself. Adding a case is a line, not a function.
- **The failure message carries the numbers.** `t.Errorf("Stem(%q) = %q, want %q", in, got, want)`
  - not `t.Error("wrong")`. A failure you have to re-run under a debugger wasted its own report.
- **Test what the package promises, not how it keeps the promise.** A test that breaks on every
  refactor is testing the implementation.
- **`t.TempDir()` and `t.Setenv()` clean up on their own.** Never write to a fixed path under
  `/tmp`, and never leave an environment variable set.

## The shape

```go
func TestStem(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"plural", "files", "file"},
		{"already singular", "file", "file"},
		{"not a plural", "class", "class"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Stem(c.in); got != c.want {
				t.Errorf("Stem(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
```

## Both directions

A check that only tests what should be refused is half a test. Test what must still be allowed too:
a rule that blocks ordinary work gets worked around, so what stays permitted is as much the
contract as what does not.
