//go:build !unix

package hiredis

// raiseSigpipe does nothing: there is no SIGPIPE here.
func raiseSigpipe() {}
