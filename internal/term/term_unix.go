//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package term

import "golang.org/x/sys/unix"

type state struct{ t unix.Termios }

func isTerminal(fd uintptr) bool {
	_, err := unix.IoctlGetTermios(int(fd), ioctlGet)
	return err == nil
}

func getState(fd uintptr) (state, error) {
	t, err := unix.IoctlGetTermios(int(fd), ioctlGet)
	if err != nil {
		return state{}, err
	}
	return state{*t}, nil
}

func setState(fd uintptr, s state, flush bool) error {
	req := uint(ioctlSet)
	if flush {
		req = ioctlSetFlush
	}
	t := s.t
	return unix.IoctlSetTermios(int(fd), req, &t)
}

func makeRaw(fd uintptr, s state) error {
	raw := s.t
	raw.Iflag &^= unix.BRKINT | unix.ICRNL | unix.INPCK | unix.ISTRIP | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Cflag |= unix.CS8
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.IEXTEN | unix.ISIG
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	return unix.IoctlSetTermios(int(fd), ioctlSet, &raw)
}

func noEchoNoCanon(fd uintptr, s state) error {
	m := s.t
	m.Lflag &^= unix.ECHO | unix.ICANON
	return unix.IoctlSetTermios(int(fd), ioctlSet, &m)
}

func size(fd uintptr) (int, int, error) {
	ws, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	return int(ws.Col), int(ws.Row), nil
}
