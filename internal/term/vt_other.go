//go:build !windows

package term

// EnableVT does nothing: a Unix terminal reads escape sequences already.
func EnableVT(fd uintptr) {}
