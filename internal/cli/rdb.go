package cli

import (
	"bytes"
	"math"
	"math/rand"
	"os"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
	"github.com/xiongnemo/redis-cli-go/internal/libc"
)

const rdbEOFMarkSize = 40

// sendReplconf sends REPLCONF arg1 arg2, saying so on stderr.
func (c *CLI) sendReplconf(arg1, arg2 string) bool {
	c.eprintf("sending REPLCONF %s %s\n", arg1, arg2)
	reply := c.ctx.Command("REPLCONF", arg1, arg2)
	if reply == nil {
		c.eprintf("\nI/O error\n")
		c.exit(1)
	} else if reply.Type == hiredis.Error {
		c.eprintf("REPLCONF %s error: %s\n", arg1, cstr(reply.Str))
		return false
	}
	return true
}

func (c *CLI) sendCapa()    { c.sendReplconf("capa", "eof") }
func (c *CLI) sendRdbOnly() { c.sendReplconf("rdb-only", "1") }

// readConn reads raw bytes, past hiredis's parser (what it buffered first).
func readConn(ctx *hiredis.Context, buf []byte) int {
	if ctx.Reader.Pending() > 0 {
		b := ctx.Reader.TakeBuffered()
		n := copy(buf, b)
		if n < len(b) {
			ctx.Reader.Feed(b[n:])
		}
		return n
	}
	return ctx.Read(buf)
}

// readSyncLine reads up to "\n" one byte at a time, as sendSync does.
func (c *CLI) readSyncLine(ctx *hiredis.Context, what string) string {
	var line []byte
	b := make([]byte, 1)
	for {
		n := readConn(ctx, b)
		if n <= 0 {
			c.eprintf("Error reading bulk length while %s\n", what)
			c.exit(1)
		}
		if b[0] == '\n' && len(line) > 0 {
			break
		}
		if b[0] != '\n' {
			line = append(line, b[0])
		}
		if len(line) >= 4095 {
			break
		}
	}
	return cstr(string(line))
}

// sendSync sends SYNC (or what is buffered) and reads the payload's size;
// 0 for an EOF marker (copied to eof) or for +CONTINUE (fullMode false).
func (c *CLI) sendSync(ctx *hiredis.Context, sendSync bool, eof *[rdbEOFMarkSize]byte) (payload uint64, fullMode bool) {
	fullMode = true
	if sendSync {
		if ctx.Write([]byte("SYNC\r\n")) != 6 {
			c.eprintf("Error writing to master\n")
			c.exit(1)
		}
	} else {
		for ctx.Pending() > 0 {
			if done, ok := ctx.BufferWrite(); !ok {
				c.eprintf("Error writing to master\n")
				c.exit(1)
			} else if done {
				break
			}
		}
	}
	buf := c.readSyncLine(ctx, "SYNCing")
	if strings.HasPrefix(buf, "-") {
		c.eprintf("SYNC with master failed: %s\n", buf)
		c.exit(1)
	}
	if strings.HasPrefix(buf, "+FULLRESYNC") || strings.HasPrefix(buf, "+CONTINUE") {
		partial := strings.HasPrefix(buf, "+CONTINUE")
		c.eprintf("PSYNC replied %s\n", buf)
		buf = c.readSyncLine(ctx, "PSYNCing")
		if partial {
			return 0, false
		}
	}
	if len(buf) >= 5 && buf[1:5] == "EOF:" && len(buf[5:]) >= rdbEOFMarkSize {
		copy(eof[:], buf[5:5+rdbEOFMarkSize])
		return 0, true
	}
	if len(buf) < 1 {
		return 0, true
	}
	v, _, _ := strtoull(buf[1:])
	return v, true
}

// slaveMode is --replica: SYNC, drop the RDB, then show every command the
// master sends, in CSV.
func (c *CLI) slaveMode(sendSync bool) {
	var eof, last [rdbEOFMarkSize]byte
	usemark := false
	payload, full := c.sendSync(c.ctx, sendSync, &eof)
	info := "Partial resync"
	if full {
		info = "Full resync"
	}
	switch {
	case full && payload == 0:
		payload = math.MaxUint64
		usemark = true
		c.eprintf("%s with master, discarding bytes of bulk transfer until EOF marker...\n", info)
	case full && payload != 0:
		c.eprintf("%s with master, discarding %d bytes of bulk transfer...\n", info, payload)
	case !full && payload == 0:
		c.eprintf("%s with master...\n", info)
	}
	buf := make([]byte, 1024)
	for payload > 0 {
		n := uint64(len(buf))
		if payload < n {
			n = payload
		}
		nread := readConn(c.ctx, buf[:n])
		if nread <= 0 {
			c.eprintf("Error reading RDB payload while %sing\n", info)
			c.exit(1)
		}
		payload -= uint64(nread)
		if usemark {
			updateLast(&last, buf[:nread])
			if last == eof {
				break
			}
		}
	}
	if usemark {
		offset := math.MaxUint64 - payload
		c.eprintf("%s done after %d bytes. Logging commands from master.\n", info, offset)
		time.Sleep(time.Second)
		c.sendReplconf("ACK", "0")
	} else {
		c.eprintf("%s done. Logging commands from master.\n", info)
	}
	original := c.cfg.output
	c.cfg.output = outputCSV
	for c.cliReadReply(false) {
	}
	c.cfg.output = original
}

func updateLast(last *[rdbEOFMarkSize]byte, b []byte) {
	if len(b) >= rdbEOFMarkSize {
		copy(last[:], b[len(b)-rdbEOFMarkSize:])
		return
	}
	rem := rdbEOFMarkSize - len(b)
	copy(last[:rem], last[len(b):])
	copy(last[rem:], b)
}

// getRDB is --rdb and --functions-rdb (and a node's file for --cluster
// backup): the replication's RDB, into a file or stdout.
func (c *CLI) getRDB(node *clusterNode) {
	ctx := c.ctx
	filename := c.cfg.rdbFilename
	if node != nil {
		ctx = node.ctx
		filename = c.nodeRDBFilename(node)
	}
	var eof, last [rdbEOFMarkSize]byte
	usemark := false
	payload, _ := c.sendSync(ctx, true, &eof)
	if payload == 0 {
		payload = math.MaxUint64
		usemark = true
		c.eprintf("SYNC sent to master, writing bytes of bulk transfer until EOF marker to '%s'\n", filename)
	} else {
		c.eprintf("SYNC sent to master, writing %d bytes to '%s'\n", payload, filename)
	}
	toStdout := filename == "-"
	var f *os.File
	if toStdout {
		c.fflush()
		f = os.Stdout
	} else {
		var err error
		f, err = os.OpenFile(filename, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			c.eprintf("Error opening '%s': %s\n", filename, libc.Strerror(err))
			c.exit(1)
		}
	}
	buf := make([]byte, 4096)
	for payload > 0 {
		n := uint64(len(buf))
		if payload < n {
			n = payload
		}
		nread := readConn(ctx, buf[:n])
		if nread <= 0 {
			c.eprintf("I/O Error reading RDB payload from socket\n")
			c.exit(1)
		}
		nw, err := f.Write(buf[:nread])
		if nw != nread {
			msg := "short write"
			if err != nil {
				msg = libc.Strerror(err)
			}
			c.eprintf("Error writing data to file: %s\n", msg)
			c.exit(1)
		}
		payload -= uint64(nread)
		if usemark {
			updateLast(&last, buf[:nread])
			if last == eof {
				break
			}
		}
	}
	if usemark {
		payload = math.MaxUint64 - payload - rdbEOFMarkSize
		if !toStdout {
			if err := f.Truncate(int64(payload)); err != nil {
				c.eprintf("ftruncate failed: %s.\n", libc.Strerror(err))
			}
		}
		c.eprintf("Transfer finished with success after %d bytes\n", payload)
	} else {
		c.eprintf("Transfer finished with success.\n")
	}
	ctx.Free()
	if node != nil {
		node.ctx = nil
	} else {
		c.ctx = nil
	}
	if !toStdout {
		if err := f.Sync(); err != nil {
			c.eprintf("Fail to fsync '%s': %s\n", filename, libc.Strerror(err))
			c.exit(1)
		}
		f.Close()
	}
	if node != nil {
		return
	}
	c.exit(0)
}

// pipeMode is --pipe: raw protocol from stdin to the server, replies
// counted, then an ECHO to know all were read.
func (c *CLI) pipeMode() {
	var errors, replies int64
	eof := false
	done := false
	var magic [20]byte
	lastRead := time.Now().Unix()
	rnd := rand.New(rand.NewSource(time.Now().Unix()))
	conn := c.ctx.Conn()

	// Replies are read by a goroutine, so writing never waits for them.
	type event struct {
		data []byte
		err  bool
	}
	events := make(chan event, 64)
	go func() {
		for {
			b := make([]byte, 16*1024)
			n, err := conn.Read(b)
			if n > 0 {
				events <- event{data: b[:n]}
			}
			if err != nil {
				events <- event{err: true}
				return
			}
		}
	}()
	readErr := false
	handle := func(ev event) {
		if ev.err {
			readErr = true
			return
		}
		c.ctx.Reader.Feed(ev.data)
		for {
			reply, ok := c.ctx.GetReplyFromReader()
			if !ok {
				c.eprintf("Error reading replies from server\n")
				c.exit(1)
			}
			if reply == nil {
				break
			}
			lastRead = time.Now().Unix()
			if reply.Type == hiredis.Error {
				c.eprintf("%s\n", cstr(reply.Str))
				errors++
			} else if eof && reply.Type == hiredis.String && len(reply.Str) == 20 {
				if bytes.Equal([]byte(reply.Str), magic[:]) {
					c.printf("Last reply received from server.\n")
					done = true
					replies--
				}
			}
			replies++
		}
	}
	obuf := make([]byte, 16*1024)
	for !done {
		// Drain what came in.
		for drained := false; !drained; {
			select {
			case ev := <-events:
				handle(ev)
			default:
				drained = true
			}
		}
		if readErr {
			c.exit(1)
		}
		if !eof {
			n, err := c.stdin.Read(obuf)
			if n == 0 && (err != nil) {
				if err.Error() != "EOF" {
					if le := libc.ErrnoOf(err); le != libc.EIO || !isEOF(err) {
						if !isEOF(err) {
							c.eprintf("Error reading from stdin: %s\n", libc.Strerror(err))
							c.exit(1)
						}
					}
				}
				eof = true
				for j := range magic {
					magic[j] = byte(rnd.Intn(256))
				}
				echo := append([]byte("\r\n*2\r\n$4\r\nECHO\r\n$20\r\n"), magic[:]...)
				echo = append(echo, '\r', '\n')
				if _, err := conn.Write(echo); err != nil {
					c.eprintf("Error writing to the server: %s\n", libc.Strerror(err))
					c.exit(1)
				}
				c.printf("All data transferred. Waiting for the last reply...\n")
			} else if n > 0 {
				if _, err := conn.Write(obuf[:n]); err != nil {
					c.eprintf("Error writing to the server: %s\n", libc.Strerror(err))
					c.exit(1)
				}
			}
			continue
		}
		select {
		case ev := <-events:
			handle(ev)
		case <-time.After(time.Second):
		}
		if readErr {
			c.exit(1)
		}
		if eof && c.cfg.pipeTimeout > 0 && time.Now().Unix()-lastRead > int64(c.cfg.pipeTimeout) {
			c.eprintf("No replies for %d seconds: exiting.\n", c.cfg.pipeTimeout)
			errors++
			break
		}
	}
	c.printf("errors: %d, replies: %d\n", errors, replies)
	if errors != 0 {
		c.exit(1)
	}
	c.exit(0)
}

func isEOF(err error) bool { return err != nil && err.Error() == "EOF" }
