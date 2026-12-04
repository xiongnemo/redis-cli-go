package conformance

import (
	"bytes"
	"os"
	"sync"
	"time"
)

// settleTime is how long a terminal prints nothing before it counts as
// waiting for the next key. Both binaries answer a local server well within
// it, even redis-cli-go built with the race detector.
const settleTime = 200 * time.Millisecond

// A terminal is the master side of a pseudo-terminal, recording all the
// program prints to it.
type terminal struct {
	master, slave *os.File
	done          chan struct{} // closed when the master reads EOF or EIO

	mu   sync.Mutex
	out  bytes.Buffer
	last time.Time // of the last output, or of the start
}

func newTerminal() (*terminal, error) {
	master, slave, err := openPTY(80, 24)
	if err != nil {
		return nil, err
	}
	return &terminal{master: master, slave: slave, done: make(chan struct{}), last: time.Now()}, nil
}

// record copies the program's output until every slave is closed. Call it
// once the program has started and the parent's slave is closed.
func (t *terminal) record() {
	defer close(t.done)
	buf := make([]byte, 4096)
	for {
		n, err := t.master.Read(buf)
		if n > 0 {
			t.mu.Lock()
			t.out.Write(buf[:n])
			t.last = time.Now()
			t.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// settle waits until the terminal has printed nothing for settleTime and,
// for up to rawWait more, until it is raw, as at the prompt: a command can
// take longer than settleTime to answer on a busy machine, and keys typed
// meanwhile would be echoed and read as one line. A program that waits in
// canonical mode, reading a line or running MONITOR, only costs the wait.
// It reports false if the program exited first.
func (t *terminal) settle(exited <-chan struct{}) bool {
	start := time.Now()
	for {
		t.mu.Lock()
		idle := time.Since(t.last)
		t.mu.Unlock()
		wait := settleTime - idle
		if wait <= 0 {
			if !canonical(t.master) || time.Since(start) >= settleTime+rawWait {
				return true
			}
			wait = 20 * time.Millisecond
		}
		select {
		case <-exited:
			return false
		case <-time.After(wait):
		}
	}
}

const rawWait = 1500 * time.Millisecond

// typed marks a step sent (keys or SIGINT): settle then waits from now, not
// from output the program printed before it saw the step.
func (t *terminal) typed() {
	t.mu.Lock()
	t.last = time.Now()
	t.mu.Unlock()
}

// drain waits for the last output after the program exited, then closes the
// terminal and returns everything printed.
func (t *terminal) drain() []byte {
	select {
	case <-t.done:
	case <-time.After(2 * time.Second): // a child of the program holds it open
		_ = t.master.SetReadDeadline(time.Now())
		<-t.done
	}
	t.master.Close()
	t.mu.Lock()
	defer t.mu.Unlock()
	return bytes.Clone(t.out.Bytes())
}
