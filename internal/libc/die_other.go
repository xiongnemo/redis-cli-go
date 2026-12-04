//go:build !linux

package libc

import (
	"os"
	"syscall"
)

// DieOfSignal ends the program as if by sig: here with the status a shell
// gives a process killed by it.
func DieOfSignal(sig syscall.Signal) {
	os.Exit(128 + int(sig))
}
