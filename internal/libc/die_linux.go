package libc

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

// DieOfSignal ends the program by sig, with the signal's default action,
// as a C program that crashes (or is killed) does. The Go runtime handles
// most signals itself, so the default action is put back first.
func DieOfSignal(sig syscall.Signal) {
	var act [64]byte // a struct sigaction of zeros: SIG_DFL, no flags
	for _, setsize := range []uintptr{8, 16} {
		_, _, e := syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(sig), uintptr(unsafe.Pointer(&act[0])), 0, setsize, 0, 0)
		if e == 0 {
			break
		}
	}
	syscall.Kill(syscall.Getpid(), sig)
	time.Sleep(time.Second)
	os.Exit(128 + int(sig))
}
