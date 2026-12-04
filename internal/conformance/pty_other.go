//go:build !linux

package conformance

import (
	"errors"
	"os"
	"syscall"
)

// The cases run on Linux, in CI; elsewhere a case that needs a terminal
// fails to start.
func openPTY(cols, rows uint16) (master, slave *os.File, err error) {
	return nil, nil, errors.New("terminal cases run on Linux only")
}

func ttyAttr(ctty int) *syscall.SysProcAttr { return nil }

func canonical(master *os.File) bool { return false }
