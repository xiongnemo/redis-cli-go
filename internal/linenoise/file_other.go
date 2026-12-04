//go:build !unix

package linenoise

import "os"

// createPrivate is fopen(name, "w"); there is no umask to set here.
func createPrivate(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
}
