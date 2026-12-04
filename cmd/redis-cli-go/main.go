// Command redis-cli-go is redis-cli reimplemented in Go, to behave exactly
// like the real one. AGENTS.md says what that means and what is pinned.
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/cli"
)

// defaultName is what the program calls itself when argv[0] says nothing.
const defaultName = "redis-cli-go"

func main() {
	var arg0 string
	var args []string
	if len(os.Args) > 0 {
		arg0, args = os.Args[0], os.Args[1:]
	}
	os.Exit(cli.Main(programName(arg0), arg0, args))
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
