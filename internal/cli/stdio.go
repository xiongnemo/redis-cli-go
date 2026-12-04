package cli

import (
	"fmt"
	"os"
	"sync"
)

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
