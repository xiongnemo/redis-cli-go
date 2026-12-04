package cli

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"sync"
)

// lineByLine is whether the C library flushes a line buffered stream at
// each newline (the BSDs, macOS) or at the last one written (glibc).
var lineByLine = runtime.GOOS != "linux" && runtime.GOOS != "windows"

// cfile is a C stdio output stream: a terminal's is line buffered, anything
// else is fully buffered, stderr is not buffered at all. What reaches the
// file, and when, is what the real redis-cli's printf and fwrite produce.
type cfile struct {
	mu   sync.Mutex
	f    *os.File
	buf  []byte
	line bool // flush at every newline
	none bool // unbuffered
	size int
}

func newCfile(f *os.File, tty, unbuffered bool) *cfile {
	return &cfile{f: f, line: tty, none: unbuffered, size: 4096}
}

func (c *cfile) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.write(p)
	return len(p), nil
}

func (c *cfile) write(p []byte) {
	if c.none {
		c.f.Write(p)
		return
	}
	if c.line && lineByLine {
		// The BSDs' stdio (macOS's) writes a line buffered stream a line
		// at a time; their terminals' ONLCR doubles the CR of a newline
		// that a longer write(2) is cut short at.
		for {
			i := bytes.IndexByte(p, '\n')
			if i < 0 {
				break
			}
			c.buf = append(c.buf, p[:i+1]...)
			c.flushLocked()
			p = p[i+1:]
		}
	}
	c.buf = append(c.buf, p...)
	if c.line {
		for i := len(p) - 1; i >= 0; i-- {
			if p[i] == '\n' {
				c.flushLocked()
				return
			}
		}
	}
	for len(c.buf) >= c.size {
		c.f.Write(c.buf[:c.size])
		c.buf = append(c.buf[:0], c.buf[c.size:]...)
	}
}

func (c *cfile) WriteString(s string) { c.Write([]byte(s)) }

func (c *cfile) printf(format string, a ...any) {
	c.WriteString(fmt.Sprintf(format, a...))
}

func (c *cfile) flushLocked() {
	if len(c.buf) > 0 {
		c.f.Write(c.buf)
		c.buf = c.buf[:0]
	}
}

// Flush is fflush.
func (c *cfile) Flush() {
	c.mu.Lock()
	c.flushLocked()
	c.mu.Unlock()
}
