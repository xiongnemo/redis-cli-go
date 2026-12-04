//go:build unix

package linenoise

import (
	"os"
	"syscall"
)

// createPrivate is fopen(name, "w") under umask 0177, then fchmod 0600.
func createPrivate(name string) (*os.File, error) {
	old := syscall.Umask(0o177)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	f.Chmod(0o600)
	return f, nil
}
