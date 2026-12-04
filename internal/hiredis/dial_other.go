//go:build !darwin

package hiredis

import (
	"net"
	"strconv"
	"time"
)

// dialTCP connects to ip:port: Go's dialer, whose errors are the ones
// hiredis meets on Linux.
func dialTCP(ip net.IP, port int, timeout time.Duration) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout, KeepAlive: -1}
	return d.Dial("tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
}
