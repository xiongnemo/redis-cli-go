// Package linenoise is the line editor of redis-cli: Redis 7.2's fork of
// linenoise (hints, mask mode, multi-line mode), byte for byte in what it
// writes to the terminal.
//
// Ported from linenoise (BSD-2-Clause, see THIRD_PARTY_NOTICES.md):
// Copyright (c) 2010-2016, Salvatore Sanfilippo; Copyright (c) 2010-2013,
// Pieter Noordhuis.
package linenoise

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/term"
)

const (
	defaultHistoryMaxLen = 100
	maxLine              = 4096
)

var unsupportedTerm = []string{"dumb", "cons25", "emacs"}

// Stdout is the C stdio stream linenoise prints its newline with.
type Stdout interface {
	io.Writer
	Flush()
}

// Editor is linenoise's global state.
type Editor struct {
	In     *os.File // the terminal's input, fd 0
	Out    *os.File // the terminal's output, fd 1
	Stdout Stdout   // stdio's stdout, for printf
	Stderr io.Writer
	// Stdin is stdio's stdin, for fgetc and fgets.
	Stdin  *bufio.Reader
	Getenv func(string) (string, bool)

	// Completion returns the completions of buf.
	Completion func(buf string) []string
	// Hints returns the hint for buf, its color (-1 for none) and bold;
	// ok is false for no hint.
	Hints func(buf string) (hint string, color int, bold bool, ok bool)

	MultiLine bool
	MaskMode  bool

	history       []string
	historyMaxLen int

	rawmode bool
	orig    *term.State
	inTTY   func() bool
}

// New returns an editor on the process's standard files.
func New(stdout Stdout, stderr io.Writer, stdin *bufio.Reader, getenv func(string) (string, bool)) *Editor {
	return &Editor{
		In: os.Stdin, Out: os.Stdout, Stdout: stdout, Stderr: stderr, Stdin: stdin,
		Getenv: getenv, historyMaxLen: defaultHistoryMaxLen,
	}
}

type state struct {
	buf          []byte
	buflen       int
	prompt       string
	plen         int
	pos          int
	oldpos       int
	len          int
	cols         int
	maxrows      int
	historyIndex int
}

func (e *Editor) isUnsupportedTerm() bool {
	t, ok := e.Getenv("TERM")
	if !ok {
		return false
	}
	for _, u := range unsupportedTerm {
		if strings.EqualFold(t, u) {
			return true
		}
	}
	return false
}

func (e *Editor) stdinTTY() bool { return term.IsTerminal(e.In.Fd()) }

func (e *Editor) enableRawMode() bool {
	if !e.stdinTTY() {
		return false
	}
	st, err := term.MakeRaw(e.In.Fd())
	if err != nil {
		return false
	}
	e.orig = st
	e.rawmode = true
	return true
}

// DisableRawMode puts the terminal back, if linenoise changed it (as its
// atexit function does).
func (e *Editor) DisableRawMode() {
	if e.rawmode && term.Restore(e.In.Fd(), e.orig) == nil {
		e.rawmode = false
	}
}

func (e *Editor) write(b []byte) bool {
	_, err := e.Out.Write(b)
	return err == nil
}

func (e *Editor) read1() (byte, bool) {
	var b [1]byte
	n, err := e.In.Read(b[:])
	if n != 1 || err != nil {
		return 0, false
	}
	return b[0], true
}

// getCursorPosition asks the terminal for the cursor's column.
func (e *Editor) getCursorPosition() int {
	if !e.write([]byte("\x1b[6n")) {
		return -1
	}
	var buf []byte
	for len(buf) < 31 {
		c, ok := e.read1()
		if !ok {
			break
		}
		if c == 'R' {
			break
		}
		buf = append(buf, c)
	}
	if len(buf) < 2 || buf[0] != 27 || buf[1] != '[' {
		return -1
	}
	var rows, cols int
	if n, _ := fmt.Sscanf(string(buf[2:]), "%d;%d", &rows, &cols); n != 2 {
		return -1
	}
	return cols
}

func (e *Editor) getColumns() int {
	if cols, _, err := term.Size(os.Stdout.Fd()); err == nil && cols != 0 {
		return cols
	}
	start := e.getCursorPosition()
	if start == -1 {
		return 80
	}
	if !e.write([]byte("\x1b[999C")) {
		return 80
	}
	cols := e.getCursorPosition()
	if cols == -1 {
		return 80
	}
	if cols > start {
		e.write([]byte(fmt.Sprintf("\x1b[%dD", cols-start)))
	}
	return cols
}

// ClearScreen is linenoiseClearScreen.
func (e *Editor) ClearScreen() {
	e.Out.Write([]byte("\x1b[H\x1b[2J"))
}

func (e *Editor) beep() {
	e.Stderr.Write([]byte("\x07"))
}

func (e *Editor) completeLine(l *state) int {
	lc := e.Completion(string(l.buf[:l.len]))
	var c byte
	if len(lc) == 0 {
		e.beep()
		return 0
	}
	stop := false
	i := 0
	for !stop {
		if i < len(lc) {
			saved := *l
			cb := []byte(lc[i])
			l.len, l.pos = len(cb), len(cb)
			l.buf = cb
			e.refreshLine(l)
			l.len, l.pos, l.buf = saved.len, saved.pos, saved.buf
		} else {
			e.refreshLine(l)
		}
		b, ok := e.read1()
		if !ok {
			return -1
		}
		c = b
		switch c {
		case 9:
			i = (i + 1) % (len(lc) + 1)
			if i == len(lc) {
				e.beep()
			}
		case 27:
			if i < len(lc) {
				e.refreshLine(l)
			}
			stop = true
		default:
			if i < len(lc) {
				n := copy(l.buf[:l.buflen+1], lc[i])
				if n > l.buflen {
					n = l.buflen
				}
				l.len, l.pos = n, n
			}
			stop = true
		}
	}
	// The C returns a char: a byte above 127 is negative there.
	return int(int8(c))
}

func (e *Editor) refreshShowHints(ab []byte, l *state, plen int) []byte {
	if e.Hints != nil && plen+l.len < l.cols {
		hint, color, bold, ok := e.Hints(string(l.buf[:l.len]))
		if ok {
			if i := strings.IndexByte(hint, 0); i >= 0 {
				hint = hint[:i]
			}
			hintlen := len(hint)
			hintmaxlen := l.cols - (plen + l.len)
			if hintlen > hintmaxlen {
				hintlen = hintmaxlen
			}
			b := 0
			if bold {
				b = 1
			}
			if b == 1 && color == -1 {
				color = 37
			}
			if color != -1 || b != 0 {
				ab = append(ab, fmt.Sprintf("\033[%d;%d;49m", b, color)...)
			}
			ab = append(ab, hint[:hintlen]...)
			if color != -1 || b != 0 {
				ab = append(ab, "\033[0m"...)
			}
		}
	}
	return ab
}

func (e *Editor) refreshSingleLine(l *state) {
	plen := len(l.prompt)
	buf := l.buf
	length := l.len
	pos := l.pos
	start := 0
	for plen+pos >= l.cols {
		start++
		length--
		pos--
	}
	for plen+length > l.cols {
		length--
	}
	var ab []byte
	ab = append(ab, '\r')
	ab = append(ab, l.prompt...)
	if e.MaskMode {
		for ; length > 0; length-- {
			ab = append(ab, '*')
		}
	} else {
		ab = append(ab, buf[start:start+length]...)
	}
	ab = e.refreshShowHints(ab, l, plen)
	ab = append(ab, "\x1b[0K"...)
	ab = append(ab, fmt.Sprintf("\r\x1b[%dC", pos+plen)...)
	e.write(ab)
}

func (e *Editor) refreshMultiLine(l *state) {
	plen := len(l.prompt)
	rows := (plen + l.len + l.cols - 1) / l.cols
	rpos := (plen + l.oldpos + l.cols) / l.cols
	oldRows := l.maxrows

	if rows > l.maxrows {
		l.maxrows = rows
	}
	var ab []byte
	if oldRows-rpos > 0 {
		ab = append(ab, fmt.Sprintf("\x1b[%dB", oldRows-rpos)...)
	}
	for j := 0; j < oldRows-1; j++ {
		ab = append(ab, "\r\x1b[0K\x1b[1A"...)
	}
	ab = append(ab, "\r\x1b[0K"...)
	ab = append(ab, l.prompt...)
	if e.MaskMode {
		for i := 0; i < l.len; i++ {
			ab = append(ab, '*')
		}
	} else {
		ab = append(ab, l.buf[:l.len]...)
	}
	ab = e.refreshShowHints(ab, l, plen)
	if l.pos != 0 && l.pos == l.len && (l.pos+plen)%l.cols == 0 {
		ab = append(ab, '\n', '\r')
		rows++
		if rows > l.maxrows {
			l.maxrows = rows
		}
	}
	rpos2 := (plen + l.pos + l.cols) / l.cols
	if rows-rpos2 > 0 {
		ab = append(ab, fmt.Sprintf("\x1b[%dA", rows-rpos2)...)
	}
	col := (plen + l.pos) % l.cols
	if col != 0 {
		ab = append(ab, fmt.Sprintf("\r\x1b[%dC", col)...)
	} else {
		ab = append(ab, '\r')
	}
	l.oldpos = l.pos
	e.write(ab)
}

func (e *Editor) refreshLine(l *state) {
	if e.MultiLine {
		e.refreshMultiLine(l)
	} else {
		e.refreshSingleLine(l)
	}
}

func (e *Editor) editInsert(l *state, c byte) bool {
	if l.len < l.buflen {
		if l.len == l.pos {
			l.buf[l.pos] = c
			l.pos++
			l.len++
			l.buf[l.len] = 0
			if !e.MultiLine && l.plen+l.len < l.cols && e.Hints == nil {
				d := c
				if e.MaskMode {
					d = '*'
				}
				if !e.write([]byte{d}) {
					return false
				}
			} else {
				e.refreshLine(l)
			}
		} else {
			copy(l.buf[l.pos+1:], l.buf[l.pos:l.len])
			l.buf[l.pos] = c
			l.len++
			l.pos++
			l.buf[l.len] = 0
			e.refreshLine(l)
		}
	}
	return true
}

func (e *Editor) moveLeft(l *state) {
	if l.pos > 0 {
		l.pos--
		e.refreshLine(l)
	}
}

func (e *Editor) moveRight(l *state) {
	if l.pos != l.len {
		l.pos++
		e.refreshLine(l)
	}
}

func (e *Editor) moveHome(l *state) {
	if l.pos != 0 {
		l.pos = 0
		e.refreshLine(l)
	}
}

func (e *Editor) moveEnd(l *state) {
	if l.pos != l.len {
		l.pos = l.len
		e.refreshLine(l)
	}
}

const (
	historyNext = 0
	historyPrev = 1
)

// cstr is buf up to its first NUL.
func cstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

func (e *Editor) historyNext(l *state, dir int) {
	hl := len(e.history)
	if hl > 1 {
		e.history[hl-1-l.historyIndex] = cstr(l.buf[:l.len+1])
		if dir == historyPrev {
			l.historyIndex++
		} else {
			l.historyIndex--
		}
		if l.historyIndex < 0 {
			l.historyIndex = 0
			return
		} else if l.historyIndex >= hl {
			l.historyIndex = hl - 1
			return
		}
		h := e.history[hl-1-l.historyIndex]
		for i := range l.buf[:l.buflen+1] {
			l.buf[i] = 0
		}
		copy(l.buf[:l.buflen], h)
		l.buf[l.buflen] = 0
		n := len(cstr(l.buf))
		l.len, l.pos = n, n
		e.refreshLine(l)
	}
}

func (e *Editor) editDelete(l *state) {
	if l.len > 0 && l.pos < l.len {
		copy(l.buf[l.pos:], l.buf[l.pos+1:l.len])
		l.len--
		l.buf[l.len] = 0
		e.refreshLine(l)
	}
}

func (e *Editor) editBackspace(l *state) {
	if l.pos > 0 && l.len > 0 {
		copy(l.buf[l.pos-1:], l.buf[l.pos:l.len])
		l.pos--
		l.len--
		l.buf[l.len] = 0
		e.refreshLine(l)
	}
}

func (e *Editor) deletePrevWord(l *state) {
	oldPos := l.pos
	for l.pos > 0 && l.buf[l.pos-1] == ' ' {
		l.pos--
	}
	for l.pos > 0 && l.buf[l.pos-1] != ' ' {
		l.pos--
	}
	diff := oldPos - l.pos
	copy(l.buf[l.pos:], l.buf[oldPos:l.len+1])
	l.len -= diff
	e.refreshLine(l)
}

// edit is linenoiseEdit: it returns the line's length, or -1 for Ctrl-C and
// Ctrl-D on an empty line.
func (e *Editor) edit(buf []byte, prompt string) int {
	l := &state{
		buf:    buf,
		buflen: len(buf) - 1,
		prompt: prompt,
		plen:   len(prompt),
		cols:   e.getColumns(),
	}
	l.buf[0] = 0
	e.HistoryAdd("")

	if !e.write([]byte(prompt)) {
		return -1
	}
	for {
		b, ok := e.read1()
		if !ok {
			return l.len
		}
		c := int(int8(b))
		if c == 9 && e.Completion != nil {
			c = e.completeLine(l)
			if c < 0 {
				return l.len
			}
			if c == 0 {
				continue
			}
		}
		switch c {
		case 10:
		case 13:
			e.history = e.history[:len(e.history)-1]
			if e.MultiLine {
				e.moveEnd(l)
			}
			if e.Hints != nil {
				hc := e.Hints
				e.Hints = nil
				e.refreshLine(l)
				e.Hints = hc
			}
			return l.len
		case 3:
			return -1
		case 127, 8:
			e.editBackspace(l)
		case 4:
			if l.len > 0 {
				e.editDelete(l)
			} else {
				e.history = e.history[:len(e.history)-1]
				return -1
			}
		case 20:
			if l.pos > 0 && l.pos < l.len {
				l.buf[l.pos-1], l.buf[l.pos] = l.buf[l.pos], l.buf[l.pos-1]
				if l.pos != l.len-1 {
					l.pos++
				}
				e.refreshLine(l)
			}
		case 2:
			e.moveLeft(l)
		case 6:
			e.moveRight(l)
		case 16:
			e.historyNext(l, historyPrev)
		case 14:
			e.historyNext(l, historyNext)
		case 27:
			var seq [3]byte
			var ok bool
			if seq[0], ok = e.read1(); !ok {
				break
			}
			if seq[1], ok = e.read1(); !ok {
				break
			}
			if seq[0] == '[' {
				if seq[1] >= '0' && seq[1] <= '9' {
					if seq[2], ok = e.read1(); !ok {
						break
					}
					if seq[2] == '~' && seq[1] == '3' {
						e.editDelete(l)
					}
				} else {
					switch seq[1] {
					case 'A':
						e.historyNext(l, historyPrev)
					case 'B':
						e.historyNext(l, historyNext)
					case 'C':
						e.moveRight(l)
					case 'D':
						e.moveLeft(l)
					case 'H':
						e.moveHome(l)
					case 'F':
						e.moveEnd(l)
					}
				}
			} else if seq[0] == 'O' {
				switch seq[1] {
				case 'H':
					e.moveHome(l)
				case 'F':
					e.moveEnd(l)
				}
			}
		default:
			if !e.editInsert(l, byte(c)) {
				return -1
			}
		case 21:
			l.buf[0] = 0
			l.pos, l.len = 0, 0
			e.refreshLine(l)
		case 11:
			l.buf[l.pos] = 0
			l.len = l.pos
			e.refreshLine(l)
		case 1:
			e.moveHome(l)
		case 5:
			e.moveEnd(l)
		case 12:
			e.ClearScreen()
			e.refreshLine(l)
		case 23:
			e.deletePrevWord(l)
		}
	}
}

func (e *Editor) raw(buf []byte, prompt string) int {
	if !e.enableRawMode() {
		return -1
	}
	count := e.edit(buf, prompt)
	e.DisableRawMode()
	e.Stdout.Write([]byte("\n"))
	return count
}

// noTTY reads a line of any length with fgetc, for a stdin that is not a
// terminal.
func (e *Editor) noTTY() (string, bool) {
	var line []byte
	for {
		c, err := e.Stdin.ReadByte()
		if err != nil || c == '\n' {
			if err != nil && len(line) == 0 {
				return "", false
			}
			return cstr(line), true
		}
		line = append(line, c)
	}
}

// fgets is fgets(buf, size, stdin): a line of at most size-1 bytes.
func (e *Editor) fgets(size int) (string, bool) {
	var line []byte
	for len(line) < size-1 {
		c, err := e.Stdin.ReadByte()
		if err != nil {
			if len(line) == 0 {
				return "", false
			}
			break
		}
		line = append(line, c)
		if c == '\n' {
			break
		}
	}
	return cstr(line), true
}

// Line is linenoise(): the line typed, or false for Ctrl-C, Ctrl-D or the
// end of the input.
func (e *Editor) Line(prompt string) (string, bool) {
	if !e.stdinTTY() {
		return e.noTTY()
	}
	if e.isUnsupportedTerm() {
		e.Stdout.Write([]byte(prompt))
		e.Stdout.Flush()
		s, ok := e.fgets(maxLine)
		if !ok {
			return "", false
		}
		for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
			s = s[:len(s)-1]
		}
		return s, true
	}
	buf := make([]byte, maxLine)
	count := e.raw(buf, prompt)
	if count == -1 {
		return "", false
	}
	return cstr(buf), true
}

// HistoryAdd is linenoiseHistoryAdd.
func (e *Editor) HistoryAdd(line string) bool {
	if e.historyMaxLen == 0 {
		return false
	}
	if len(e.history) > 0 && e.history[len(e.history)-1] == line {
		return false
	}
	if len(e.history) == e.historyMaxLen {
		e.history = append(e.history[:0], e.history[1:]...)
	}
	e.history = append(e.history, line)
	return true
}

// HistorySave writes the history to a file, one line each, readable by
// its owner only.
func (e *Editor) HistorySave(filename string) bool {
	f, err := createPrivate(filename)
	if err != nil {
		return false
	}
	w := bufio.NewWriter(f)
	for _, h := range e.history {
		w.WriteString(h)
		w.WriteByte('\n')
	}
	w.Flush()
	f.Close()
	return true
}

// HistoryLoad reads a history file, if there is one.
func (e *Editor) HistoryLoad(filename string) bool {
	f, err := os.Open(filename)
	if err != nil {
		return false
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, ok := fgetsFrom(r, maxLine)
		if !ok {
			break
		}
		if i := strings.IndexByte(line, '\r'); i >= 0 {
			line = line[:i]
		} else if i := strings.IndexByte(line, '\n'); i >= 0 {
			line = line[:i]
		}
		e.HistoryAdd(line)
	}
	return true
}

func fgetsFrom(r *bufio.Reader, size int) (string, bool) {
	var line []byte
	for len(line) < size-1 {
		c, err := r.ReadByte()
		if err != nil {
			if len(line) == 0 {
				return "", false
			}
			break
		}
		line = append(line, c)
		if c == '\n' {
			break
		}
	}
	return cstr(line), true
}
