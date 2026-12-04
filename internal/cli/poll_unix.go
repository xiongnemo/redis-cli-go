//go:build unix

package cli

import (
	"crypto/tls"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

// rawFD is the socket under a connection.
func rawFD(conn net.Conn) (int, bool) {
	if tc, ok := conn.(*tls.Conn); ok {
		conn = tc.NetConn()
	}
	sc, ok := conn.(syscall.Conn)
	if !ok {
		return -1, false
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return -1, false
	}
	fd := -1
	rc.Control(func(f uintptr) { fd = int(f) })
	return fd, fd >= 0
}

// waitReadable is select(2) on the connection and stdin, for at most
// timeout. A connection that was closed under it reads as readable.
func waitReadable(ctx *hiredis.Context, stdin *os.File, timeout time.Duration, aborted func() bool) (sock, in bool) {
	fds := []unix.PollFd{{Fd: int32(stdin.Fd()), Events: unix.POLLIN}}
	sfd, ok := rawFD(ctx.Conn())
	if ok {
		fds = append(fds, unix.PollFd{Fd: int32(sfd), Events: unix.POLLIN})
	}
	deadline := time.Now().Add(timeout)
	for {
		left := time.Until(deadline)
		if left < 0 {
			left = 0
		}
		// Short slices, so that a connection closed by SIGINT is noticed.
		ms := int(left / time.Millisecond)
		if ms > 100 {
			ms = 100
		}
		n, err := unix.Poll(fds, ms)
		if aborted() {
			return false, false
		}
		if err == nil && n > 0 {
			in = fds[0].Revents != 0
			if len(fds) > 1 {
				sock = fds[1].Revents != 0
			}
			return sock, in
		}
		if time.Now().After(deadline) {
			return false, false
		}
	}
}

func ignoreSigpipe() {
	signal.Ignore(syscall.SIGPIPE)
	hiredis.SigpipeIgnored = true
}
