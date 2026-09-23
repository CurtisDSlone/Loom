// Package config finds the loom root and reads the model profiles.
package config

// file-kw: root discover find walk-up loom_root flag recipes tools directory

import (
	"fmt"
	"os"
	"path/filepath"
)

// FindRoot resolves the root, first that applies winning:
//
//  1. --root on the command line
//  2. LOOM_ROOT in the environment
//  3. walking up from the current directory for one holding both recipes/ and tools/tools.yaml
func FindRoot(flagRoot string, getenv func(string) string, cwd string) (string, error) {
	if flagRoot != "" {
		abs, err := filepath.Abs(flagRoot)
		if err != nil {
			return "", err
		}
		if !isRoot(abs) {
			return "", fmt.Errorf("%s is not a loom root (it needs recipes/ and tools/tools.yaml)", flagRoot)
		}
		return abs, nil
	}
	if env := getenv("LOOM_ROOT"); env != "" {
		abs, err := filepath.Abs(env)
		if err != nil {
			return "", err
		}
		if !isRoot(abs) {
			return "", fmt.Errorf("LOOM_ROOT=%s is not a loom root (it needs recipes/ and tools/tools.yaml)", env)
		}
		return abs, nil
	}
	dir := cwd
	for {
		if isRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("no loom root found (looked for recipes/ and tools/tools.yaml above %s; use --root)", cwd)
}

// isRoot reports whether a directory holds the two things every root has.
func isRoot(dir string) bool {
	if st, err := os.Stat(filepath.Join(dir, "recipes")); err != nil || !st.IsDir() {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "tools", "tools.yaml"))
	return err == nil && !st.IsDir()
}
