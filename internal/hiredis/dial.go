package hiredis

// A prefixedError is a system call's error as hiredis words it: the call,
// a colon and strerror, or strerror alone without a prefix.
type prefixedError struct {
	prefix string
	err    error
}

func (e *prefixedError) Error() string { return e.prefix + ": " + e.err.Error() }
func (e *prefixedError) Unwrap() error { return e.err }

// A socketError is socket(2) failing: hiredis tries the next address.
type socketError struct{ err error }

func (e *socketError) Error() string { return "socket: " + e.err.Error() }
func (e *socketError) Unwrap() error { return e.err }
