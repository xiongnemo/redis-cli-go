package cli

import (
	"os"
	"time"

	"golang.org/x/sys/windows"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

var (
	kernel32                      = windows.NewLazySystemDLL("kernel32.dll")
	getNumberOfConsoleInputEvents = kernel32.NewProc("GetNumberOfConsoleInputEvents")
)

func consoleHasInput(f *os.File) bool {
	var n uint32
	r, _, _ := getNumberOfConsoleInputEvents.Call(f.Fd(), uintptr(unsafePointer(&n)))
	return r != 0 && n > 0
}

// waitReadable waits for the connection or the console, for at most
// timeout. There is no select(2) for both here: the connection is read
// into hiredis's buffer in short slices instead.
func waitReadable(ctx *hiredis.Context, stdin *os.File, timeout time.Duration, aborted func() bool) (sock, in bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if aborted() {
			return false, false
		}
		if consoleHasInput(stdin) {
			return false, true
		}
		if ctx.Reader.Pending() > 0 {
			return true, false
		}
		if ctx.PollRead(100 * time.Millisecond) {
			return true, false
		}
	}
	return false, false
}

func ignoreSigpipe() {}
