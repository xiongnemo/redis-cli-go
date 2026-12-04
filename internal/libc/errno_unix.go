//go:build unix

package libc

import (
	"errors"
	"syscall"
)

var fromSys = map[syscall.Errno]Errno{
	syscall.EPERM:           EPERM,
	syscall.ENOENT:          ENOENT,
	syscall.ESRCH:           ESRCH,
	syscall.EINTR:           EINTR,
	syscall.EIO:             EIO,
	syscall.ENXIO:           ENXIO,
	syscall.E2BIG:           E2BIG,
	syscall.ENOEXEC:         ENOEXEC,
	syscall.EBADF:           EBADF,
	syscall.ECHILD:          ECHILD,
	syscall.EAGAIN:          EAGAIN,
	syscall.ENOMEM:          ENOMEM,
	syscall.EACCES:          EACCES,
	syscall.EFAULT:          EFAULT,
	syscall.ENOTBLK:         ENOTBLK,
	syscall.EBUSY:           EBUSY,
	syscall.EEXIST:          EEXIST,
	syscall.EXDEV:           EXDEV,
	syscall.ENODEV:          ENODEV,
	syscall.ENOTDIR:         ENOTDIR,
	syscall.EISDIR:          EISDIR,
	syscall.EINVAL:          EINVAL,
	syscall.ENFILE:          ENFILE,
	syscall.EMFILE:          EMFILE,
	syscall.ENOTTY:          ENOTTY,
	syscall.ETXTBSY:         ETXTBSY,
	syscall.EFBIG:           EFBIG,
	syscall.ENOSPC:          ENOSPC,
	syscall.ESPIPE:          ESPIPE,
	syscall.EROFS:           EROFS,
	syscall.EMLINK:          EMLINK,
	syscall.EPIPE:           EPIPE,
	syscall.EDOM:            EDOM,
	syscall.ERANGE:          ERANGE,
	syscall.EDEADLK:         EDEADLK,
	syscall.ENAMETOOLONG:    ENAMETOOLONG,
	syscall.ENOLCK:          ENOLCK,
	syscall.ENOSYS:          ENOSYS,
	syscall.ENOTEMPTY:       ENOTEMPTY,
	syscall.ELOOP:           ELOOP,
	syscall.ENOTSOCK:        ENOTSOCK,
	syscall.EDESTADDRREQ:    EDESTADDRREQ,
	syscall.EMSGSIZE:        EMSGSIZE,
	syscall.EPROTOTYPE:      EPROTOTYPE,
	syscall.ENOPROTOOPT:     ENOPROTOOPT,
	syscall.EPROTONOSUPPORT: EPROTONOSUPPORT,
	syscall.ESOCKTNOSUPPORT: ESOCKTNOSUPPORT,
	syscall.EOPNOTSUPP:      EOPNOTSUPP,
	syscall.EPFNOSUPPORT:    EPFNOSUPPORT,
	syscall.EAFNOSUPPORT:    EAFNOSUPPORT,
	syscall.EADDRINUSE:      EADDRINUSE,
	syscall.EADDRNOTAVAIL:   EADDRNOTAVAIL,
	syscall.ENETDOWN:        ENETDOWN,
	syscall.ENETUNREACH:     ENETUNREACH,
	syscall.ENETRESET:       ENETRESET,
	syscall.ECONNABORTED:    ECONNABORTED,
	syscall.ECONNRESET:      ECONNRESET,
	syscall.ENOBUFS:         ENOBUFS,
	syscall.EISCONN:         EISCONN,
	syscall.ENOTCONN:        ENOTCONN,
	syscall.ESHUTDOWN:       ESHUTDOWN,
	syscall.ETOOMANYREFS:    ETOOMANYREFS,
	syscall.ETIMEDOUT:       ETIMEDOUT,
	syscall.ECONNREFUSED:    ECONNREFUSED,
	syscall.EHOSTDOWN:       EHOSTDOWN,
	syscall.EHOSTUNREACH:    EHOSTUNREACH,
	syscall.EALREADY:        EALREADY,
	syscall.EINPROGRESS:     EINPROGRESS,
}

func sysErrno(err error) (Errno, bool) {
	var e syscall.Errno
	if !errors.As(err, &e) {
		return 0, false
	}
	if n, ok := fromSys[e]; ok {
		return n, true
	}
	return Errno(e), true
}
