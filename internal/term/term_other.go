//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !windows

package term

import "errors"

type state struct{}

var errNotSupported = errors.New("terminal not supported")

func isTerminal(fd uintptr) bool                     { return false }
func getState(fd uintptr) (state, error)             { return state{}, errNotSupported }
func setState(fd uintptr, s state, flush bool) error { return errNotSupported }
func makeRaw(fd uintptr, s state) error              { return errNotSupported }
func noEchoNoCanon(fd uintptr, s state) error        { return errNotSupported }
func size(fd uintptr) (int, int, error)              { return 0, 0, errNotSupported }
