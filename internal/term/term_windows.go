package term

import "golang.org/x/sys/windows"

type state struct{ mode uint32 }

func isTerminal(fd uintptr) bool {
	var m uint32
	return windows.GetConsoleMode(windows.Handle(fd), &m) == nil
}

func getState(fd uintptr) (state, error) {
	var m uint32
	err := windows.GetConsoleMode(windows.Handle(fd), &m)
	return state{m}, err
}

func setState(fd uintptr, s state, flush bool) error {
	if flush {
		windows.FlushConsoleInputBuffer(windows.Handle(fd))
	}
	return windows.SetConsoleMode(windows.Handle(fd), s.mode)
}

func makeRaw(fd uintptr, s state) error {
	m := s.mode &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_LINE_INPUT)
	m |= windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	return windows.SetConsoleMode(windows.Handle(fd), m)
}

func noEchoNoCanon(fd uintptr, s state) error {
	m := s.mode &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT)
	return windows.SetConsoleMode(windows.Handle(fd), m)
}

func size(fd uintptr) (int, int, error) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(fd), &info); err != nil {
		return 0, 0, err
	}
	return int(info.Window.Right-info.Window.Left) + 1, int(info.Window.Bottom-info.Window.Top) + 1, nil
}

// EnableVT turns on escape sequence processing for a console output, so
// that what is written to it reads as it does on a Unix terminal.
func EnableVT(fd uintptr) {
	var m uint32
	h := windows.Handle(fd)
	if windows.GetConsoleMode(h, &m) == nil {
		windows.SetConsoleMode(h, m|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT)
	}
}
