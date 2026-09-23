// Package pathx holds RootedPath: the one place a path a recipe or tool names is checked against
// the root. Every file: / read: / find: / script: path goes through Parse, so root escape is
// refused in exactly one place.
package pathx

// file-kw: path root escape containment traversal drive-letter absolute backslash refuse security

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// RootedPath is a path known to stay inside Root. Rel is normalized, uses '/', is not absolute,
// and has no ".." segment that climbs above Root.
type RootedPath struct {
	Root string
	Rel  string
}

// Full is Rel joined to Root with OS separators.
func (p RootedPath) Full() string { return filepath.Join(p.Root, filepath.FromSlash(p.Rel)) }

func (p RootedPath) String() string { return p.Rel }

// Parse checks text and returns a RootedPath, or an error naming what is wrong.
//
// Backslashes are rejected rather than normalized: a Windows-authored "..\..\x" would otherwise
// sail past a '/'-only ".." check on Linux, and silently accepting one separator on a platform
// that does not use it hides the authoring mistake.
func Parse(root, text string) (RootedPath, error) {
	if strings.TrimSpace(text) == "" {
		return RootedPath{}, fmt.Errorf("a path is required")
	}
	if strings.ContainsRune(text, 0) {
		return RootedPath{}, fmt.Errorf("path %q contains a NUL", text)
	}
	if strings.ContainsRune(text, '\\') {
		return RootedPath{}, fmt.Errorf("path %q: use '/' to separate path segments, not '\\'", text)
	}
	// filepath.IsAbs does not recognise "C:\x" or "C:x" on Linux, so drive letters and UNC
	// prefixes are checked by hand. A tools.yaml may be authored on Windows.
	if hasDriveLetter(text) {
		return RootedPath{}, fmt.Errorf("path %q must be relative to the root, not a drive letter", text)
	}
	if strings.HasPrefix(text, "/") {
		return RootedPath{}, fmt.Errorf("path %q must be relative to the root, not absolute", text)
	}

	clean := path.Clean(text)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return RootedPath{}, fmt.Errorf("path %q leaves the root", text)
	}
	if clean == "." {
		return RootedPath{}, fmt.Errorf("path %q does not name a file", text)
	}
	return RootedPath{Root: root, Rel: clean}, nil
}

// hasDriveLetter reports whether text starts with a Windows drive specifier such as "C:\", "C:/"
// or the drive-relative "C:foo". A bare "C:" counts: it names a drive, never a file under the root.
func hasDriveLetter(text string) bool {
	if len(text) < 2 || text[1] != ':' {
		return false
	}
	c := text[0]
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}
