//go:build !unix && !windows

package libc

func sysErrno(err error) (Errno, bool) { return 0, false }
