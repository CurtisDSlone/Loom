package engine

import (
	"regexp"
	"testing"
)

type regexpWrap = regexp.Regexp

// compileForTest anchors a pattern the way the tool loader does.
func compileForTest(t *testing.T, s string) *regexp.Regexp {
	t.Helper()
	re, err := regexp.Compile(`\A(?:` + s + `)\z`)
	if err != nil {
		t.Fatal(err)
	}
	return re
}
