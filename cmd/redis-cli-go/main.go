// Command redis-cli-go is redis-cli reimplemented in Go, to behave exactly
// like the real one. AGENTS.md says what that means and what is pinned.
//
// This is the skeleton: only -v / --version works so far.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/xiongnemo/redis-cli-go/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is the whole program, so tests can drive it. The real option parser
// replaces this loop.
func run(args []string, stdout, stderr io.Writer) int {
	for _, arg := range args {
		switch arg {
		case "-v", "--version":
			fmt.Fprintln(stdout, version.Describe())
			return 0
		}
	}
	fmt.Fprintln(stderr, "redis-cli-go: not implemented yet")
	return 1
}
