// Command redis-cli-go is redis-cli reimplemented in Go, to behave exactly
// like the real one. AGENTS.md says what that means and what is pinned.
//
// This is the skeleton: only -v / --version works so far.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/version"
)

// defaultName is what the program calls itself when argv[0] says nothing.
const defaultName = "redis-cli-go"

func main() {
	var arg0 string
	var args []string
	if len(os.Args) > 0 {
		arg0, args = os.Args[0], os.Args[1:]
	}
	os.Exit(run(programName(arg0), args, os.Stdout, os.Stderr))
}

// programName is the name the program was run as, which its own text uses
// wherever the real redis-cli prints "redis-cli" (AGENTS.md, "Name"): the
// basename of argv[0], without .exe on Windows.
func programName(arg0 string) string {
	name := filepath.Base(arg0)
	if ext := filepath.Ext(name); runtime.GOOS == "windows" && strings.EqualFold(ext, ".exe") && len(name) > len(ext) {
		name = name[:len(name)-len(ext)]
	}
	switch name {
	case "", ".", "..", string(filepath.Separator):
		return defaultName
	}
	return name
}

// run is the whole program, so tests can drive it. name is what it calls
// itself. The real option parser replaces this loop.
func run(name string, args []string, stdout, stderr io.Writer) int {
	for _, arg := range args {
		switch arg {
		case "-v", "--version":
			fmt.Fprintln(stdout, version.Describe(name))
			return 0
		}
	}
	fmt.Fprintf(stderr, "%s: not implemented yet\n", name)
	return 1
}
