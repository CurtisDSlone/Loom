// Command loom runs recipes: the operator writes the steps, the model produces values at each one,
// and the engine decides what happens with them.
package main

import (
	"os"

	"github.com/CurtisDSlone/loom/internal/cli"
)

func main() {
	cwd, _ := os.Getwd()
	os.Exit(cli.Main(cli.Env{
		Args:   os.Args[1:],
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Getenv: os.Getenv,
		Cwd:    cwd,
	}))
}
