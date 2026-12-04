package conformance

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// openPTY opens a pseudo-terminal of cols x rows. The master is
// non-blocking, so reads from it can be given a deadline.
func openPTY(cols, rows uint16) (master, slave *os.File, err error) {
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*os.File, *os.File, error) {
		unix.Close(m)
		return nil, nil, err
	}
	if err := unix.IoctlSetPointerInt(m, unix.TIOCSPTLCK, 0); err != nil {
		return fail(fmt.Errorf("unlocking the pty: %w", err))
	}
	n, err := unix.IoctlGetUint32(m, unix.TIOCGPTN)
	if err != nil {
		return fail(fmt.Errorf("naming the pty: %w", err))
	}
	name := fmt.Sprintf("/dev/pts/%d", n)
	s, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail(err)
	}
	if err := unix.IoctlSetWinsize(s, unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows}); err != nil {
		unix.Close(s)
		return fail(fmt.Errorf("sizing the pty: %w", err))
	}
	if err := unix.SetNonblock(m, true); err != nil {
		unix.Close(s)
		return fail(err)
	}
	return os.NewFile(uintptr(m), "/dev/ptmx"), os.NewFile(uintptr(s), name), nil
}

// canonical reports whether the terminal of master is in canonical mode:
// not at linenoise's prompt, which is raw, but running a command, or not yet
// started.
func canonical(master *os.File) bool {
	rc, err := master.SyscallConn() // not Fd, which would make it blocking
	if err != nil {
		return false
	}
	canon := false
	_ = rc.Control(func(fd uintptr) {
		t, err := unix.IoctlGetTermios(int(fd), unix.TCGETS)
		canon = err == nil && t.Lflag&unix.ICANON != 0
	})
	return canon
}

// ttyAttr makes the child a session leader with the terminal, which is its
// descriptor ctty, as its controlling terminal: as a shell would run it.
func ttyAttr(ctty int) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: ctty}
}
