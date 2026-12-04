package conformance

import (
	"bytes"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPTY opens a pseudo-terminal of cols x rows: posix_openpt, grantpt,
// unlockpt and ptsname, as macOS's ioctls. The master is non-blocking, so
// reads from it can be given a deadline.
func openPTY(cols, rows uint16) (master, slave *os.File, err error) {
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*os.File, *os.File, error) {
		unix.Close(m)
		return nil, nil, err
	}
	if err := ioctl(m, unix.TIOCPTYGRANT, 0); err != nil {
		return fail(fmt.Errorf("granting the pty: %w", err))
	}
	if err := ioctl(m, unix.TIOCPTYUNLK, 0); err != nil {
		return fail(fmt.Errorf("unlocking the pty: %w", err))
	}
	var buf [128]byte
	if err := ioctl(m, unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&buf[0]))); err != nil {
		return fail(fmt.Errorf("naming the pty: %w", err))
	}
	name := string(buf[:bytes.IndexByte(buf[:], 0)])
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

func ioctl(fd int, req uint, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(req), arg); e != 0 {
		return e
	}
	return nil
}

// canonical is as on Linux: whether the terminal is in canonical mode.
func canonical(master *os.File) bool {
	rc, err := master.SyscallConn()
	if err != nil {
		return false
	}
	canon := false
	_ = rc.Control(func(fd uintptr) {
		t, err := unix.IoctlGetTermios(int(fd), unix.TIOCGETA)
		canon = err == nil && t.Lflag&unix.ICANON != 0
	})
	return canon
}

// ttyAttr is as on Linux.
func ttyAttr(ctty int) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: ctty}
}
