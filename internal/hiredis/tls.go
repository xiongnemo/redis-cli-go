package hiredis

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/libc"
)

// TLSErrorText words a failed handshake as hiredis does over OpenSSL:
// "SSL_connect failed: " and OpenSSL's reason. Go's TLS is not OpenSSL, so
// only the common reasons are the same words (AGENTS.md lists this as a
// known difference).
func TLSErrorText(err error) string {
	return "SSL_connect failed: " + tlsReason(err)
}

func tlsReason(err error) string {
	var (
		unknown  x509.UnknownAuthorityError
		invalid  x509.CertificateInvalidError
		hostname x509.HostnameError
		verify   *tls.CertificateVerificationError
		header   tls.RecordHeaderError
		alert    tls.AlertError
	)
	switch {
	case errors.As(err, &unknown), errors.As(err, &invalid), errors.As(err, &hostname), errors.As(err, &verify):
		return "certificate verify failed"
	case errors.As(err, &header):
		return "wrong version number"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		// SSL_ERROR_SYSCALL with errno left at 0.
		return "Success"
	case errors.As(err, &alert):
		return "ssl/tls alert " + strings.TrimPrefix(alert.Error(), "tls: ")
	}
	if e := libc.ErrnoOf(err); e != libc.EIO {
		return e.Error()
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, "tls: "); i >= 0 {
		msg = msg[i+len("tls: "):]
	}
	return msg
}
