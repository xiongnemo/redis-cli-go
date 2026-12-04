// Package term is the little of termios(3) (or the Windows console) that
// redis-cli uses: is a file a terminal, its size, and the modes linenoise
// and redis-cli put it in.
package term

// State is a terminal's mode, to put back later.
type State struct{ state }

// IsTerminal is isatty(3).
func IsTerminal(fd uintptr) bool { return isTerminal(fd) }

// GetState saves a terminal's mode.
func GetState(fd uintptr) (*State, error) {
	s, err := getState(fd)
	if err != nil {
		return nil, err
	}
	return &State{s}, nil
}

// Restore puts a saved mode back, at once (TCSANOW).
func Restore(fd uintptr, s *State) error { return setState(fd, s.state, false) }

// MakeRaw is linenoise's enableRawMode: no echo, no line editing, no
// signals from keys, no output processing, one byte at a time, at once
// (TCSANOW). It returns the mode before.
func MakeRaw(fd uintptr) (*State, error) {
	s, err := getState(fd)
	if err != nil {
		return nil, err
	}
	if err := makeRaw(fd, s); err != nil {
		return nil, err
	}
	return &State{s}, nil
}

// NoEchoNoCanon is redis-cli's "press any key" mode: echo and canonical
// input off, nothing else changed (TCSANOW). It returns the mode before.
func NoEchoNoCanon(fd uintptr) (*State, error) {
	s, err := getState(fd)
	if err != nil {
		return nil, err
	}
	if err := noEchoNoCanon(fd, s); err != nil {
		return nil, err
	}
	return &State{s}, nil
}

// Size is the terminal's width and height (TIOCGWINSZ).
func Size(fd uintptr) (cols, rows int, err error) { return size(fd) }
