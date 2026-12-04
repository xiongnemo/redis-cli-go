package hiredis

import (
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// dialTCP connects as hiredis's _redisContextConnectTcp does, with the
// same system calls in the same order: macOS answers some of them in its
// own way, and the errors are those it gives. A refused connection to
// localhost, for one, completes the second connect(2) and then fails
// setting TCP_NODELAY ("setsockopt(TCP_NODELAY): Invalid argument").
func dialTCP(ip net.IP, port int, timeout time.Duration) (net.Conn, error) {
	var sa unix.Sockaddr
	family := unix.AF_INET
	if ip4 := ip.To4(); ip4 != nil {
		a := &unix.SockaddrInet4{Port: port}
		copy(a.Addr[:], ip4)
		sa = a
	} else {
		family = unix.AF_INET6
		a := &unix.SockaddrInet6{Port: port}
		copy(a.Addr[:], ip.To16())
		sa = a
	}
	fd, err := unix.Socket(family, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, &socketError{err: err}
	}
	unix.CloseOnExec(fd)
	fail := func(prefix string, err error) (net.Conn, error) {
		unix.Close(fd)
		return nil, &prefixedError{prefix: prefix, err: err}
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		return fail("fcntl(F_SETFL)", err)
	}
	err = unix.Connect(fd, sa)
	switch {
	case err == nil:
		// Connected at once: no TCP_NODELAY on this path, as in hiredis.
	case err == unix.EHOSTUNREACH:
		unix.Close(fd)
		return nil, err
	default:
		// redisContextWaitReady, then redisSetTcpNoDelay.
		if err != unix.EINPROGRESS {
			return fail("", err)
		}
		ms := -1
		if timeout > 0 {
			ms = int(timeout / time.Millisecond)
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		n, err := unix.Poll(fds, ms)
		if err != nil {
			return fail("poll(2)", err)
		}
		if n == 0 {
			return fail("", unix.ETIMEDOUT)
		}
		if done, err := checkConnectDone(fd, sa); !done {
			// redisCheckSocketError
			soerr, gerr := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
			if gerr != nil {
				return fail("getsockopt(SO_ERROR)", gerr)
			}
			if soerr != 0 {
				err = syscall.Errno(soerr)
			}
			return fail("", err)
		}
		if err := unix.SetsockoptInt(fd, unix.IPPROTO_TCP, unix.TCP_NODELAY, 1); err != nil {
			return fail("setsockopt(TCP_NODELAY)", err)
		}
	}
	f := os.NewFile(uintptr(fd), "tcp")
	defer f.Close()
	return net.FileConn(f)
}

// checkConnectDone is redisCheckConnectDone: connect(2) again, and if it is
// still in progress, the socket's pending error.
func checkConnectDone(fd int, sa unix.Sockaddr) (bool, error) {
	err := unix.Connect(fd, sa)
	if err == nil {
		return true, nil
	}
	if err == unix.EINPROGRESS {
		soerr, gerr := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
		if gerr == nil {
			if soerr == 0 {
				return true, nil
			}
			err = syscall.Errno(soerr)
		}
	}
	switch err {
	case unix.EISCONN:
		return true, nil
	}
	// Not completed (EALREADY) or failed: errno is err either way, which
	// redisCheckSocketError reports if the socket has no error of its own.
	return false, err
}
