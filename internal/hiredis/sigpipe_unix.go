//go:build unix

package hiredis

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// raiseSigpipe dies of SIGPIPE, as a C program writing to a closed socket.
// Go only lets SIGPIPE kill a program for a write to stdout or stderr, so
// stderr becomes a pipe nobody reads, and is written to.
func raiseSigpipe() {
	var p [2]int
	if unix.Pipe(p[:]) != nil {
		return
	}
	unix.Close(p[0])
	if unix.Dup2(p[1], 2) != nil {
		return
	}
	os.Stderr.Write([]byte{0})
	time.Sleep(time.Second)
}
