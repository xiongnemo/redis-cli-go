package hiredis

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/libc"
)

// Options say how to connect.
type Options struct {
	// ConnectTimeout limits the connection; zero means none.
	ConnectTimeout time.Duration
	// PreferIPv4 and PreferIPv6 order the DNS lookup. With neither, IPv4
	// is tried first and IPv6 only when there is no IPv4 address; with
	// both, the resolver's own order is used.
	PreferIPv4, PreferIPv6 bool
}

// SigpipeIgnored says SIGPIPE is ignored; when it is not, a write to a
// connection the server closed kills the program, as send(2) does.
var SigpipeIgnored bool

// PushFunc receives RESP3 push replies that arrive while waiting for a reply.
type PushFunc func(*Reply)

// DiscardPush is hiredis's default push handler: it drops the push.
func DiscardPush(*Reply) {}

// Context is a redisContext in blocking mode.
type Context struct {
	Err    int
	Errstr string
	// Errno is errno after the failure that set Err, as the C library
	// would have left it.
	Errno libc.Errno

	conn   net.Conn
	obuf   []byte
	Reader *Reader
	// Push handles push replies; nil hands them to the caller as replies.
	Push PushFunc

	tcp      bool
	host     string
	port     int
	path     string
	opts     Options
	closed   bool
	readBuf  []byte
	deadline time.Duration
}

func (c *Context) setError(typ int, str string) {
	c.Err = typ
	if len(str) > 127 {
		str = str[:127]
	}
	c.Errstr = str
}

func (c *Context) setErrno(typ int, prefix string, err error) {
	c.Errno = libc.ErrnoOf(err)
	s := c.Errno.Error()
	if prefix != "" {
		s = prefix + ": " + s
	}
	c.setError(typ, s)
}

func newContext() *Context {
	return &Context{Reader: NewReader(), Push: DiscardPush}
}

// resolve is getaddrinfo(3) for one address family ("ip4" or "ip6", or
// "ip" for both).
func resolve(host, network string) ([]net.IP, libc.GaiError) {
	if host == "" {
		return nil, libc.EAI_NONAME
	}
	if ip := net.ParseIP(host); ip != nil {
		is4 := ip.To4() != nil
		switch {
		case network == "ip4" && !is4, network == "ip6" && is4:
			return nil, libc.EAI_ADDRFAMILY
		}
		return []net.IP{ip}, 0
	}
	ips, err := net.DefaultResolver.LookupIP(context.Background(), network, host)
	if err != nil {
		var de *net.DNSError
		if errors.As(err, &de) {
			switch {
			case de.IsNotFound:
				return nil, libc.EAI_NONAME
			case de.IsTimeout, de.IsTemporary:
				return nil, libc.EAI_AGAIN
			}
		}
		var ae *net.AddrError
		if errors.As(err, &ae) {
			return nil, libc.EAI_NODATA
		}
		return nil, libc.EAI_FAIL
	}
	if len(ips) == 0 {
		return nil, libc.EAI_NODATA
	}
	return ips, 0
}

// ConnectTCP is redisConnectWithOptions for host:port.
func ConnectTCP(host string, port int, opts Options) *Context {
	c := newContext()
	c.tcp, c.host, c.port, c.opts = true, host, port, opts
	c.connectTCP()
	return c
}

func (c *Context) connectTCP() {
	network := "ip4"
	switch {
	case c.opts.PreferIPv4 && c.opts.PreferIPv6:
		network = "ip"
	case c.opts.PreferIPv6:
		network = "ip6"
	}
	ips, gerr := resolve(c.host, network)
	if gerr != 0 && network != "ip" {
		if network == "ip4" {
			network = "ip6"
		} else {
			network = "ip4"
		}
		ips, gerr = resolve(c.host, network)
	}
	if gerr != 0 {
		c.setError(ErrOther, gerr.Error())
		return
	}
	var lastErr error
	for _, ip := range ips {
		conn, err := dialTCP(ip, c.port, c.opts.ConnectTimeout)
		if err != nil {
			var pe *prefixedError
			var se *socketError
			switch {
			case errors.As(err, &pe):
				c.setErrno(ErrIO, pe.prefix, pe.err)
				return
			case errors.As(err, &se):
				lastErr = se.err
				continue
			case isTimeout(err):
				c.setErrno(ErrIO, "", libc.ETIMEDOUT)
				return
			case libc.ErrnoOf(err) == libc.EHOSTUNREACH:
				lastErr = err
				continue
			}
			c.setErrno(ErrIO, "", err)
			return
		}
		c.conn = conn
		return
	}
	c.setError(ErrOther, "Can't create socket: "+libc.Strerror(lastErr))
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// ConnectUnix is redisConnectWithOptions for a Unix socket.
func ConnectUnix(path string, opts Options) *Context {
	c := newContext()
	c.path, c.opts = path, opts
	c.connectUnix()
	return c
}

func (c *Context) connectUnix() {
	d := net.Dialer{Timeout: c.opts.ConnectTimeout}
	path := c.path
	if len(path) > 107 {
		path = path[:107]
	}
	conn, err := d.Dial("unix", path)
	if err != nil {
		if isTimeout(err) {
			c.setErrno(ErrIO, "", libc.ETIMEDOUT)
			return
		}
		c.setErrno(ErrIO, "", err)
		return
	}
	c.conn = conn
}

// Reconnect is redisReconnect: a new connection to the same place.
func (c *Context) Reconnect() bool {
	c.Err, c.Errstr = 0, ""
	c.Close()
	c.closed = false
	c.obuf = nil
	c.Reader = NewReader()
	if c.tcp {
		c.connectTCP()
	} else {
		c.connectUnix()
	}
	if c.Err == 0 && c.deadline > 0 {
		c.SetTimeout(c.deadline)
	}
	return c.Err == 0
}

// Conn is the connection, for reading and writing past hiredis.
func (c *Context) Conn() net.Conn { return c.conn }

// SetConn replaces the connection (after a TLS handshake).
func (c *Context) SetConn(conn net.Conn) { c.conn = conn }

// StartTLS is redisInitiateSSL: the handshake over the connection.
func (c *Context) StartTLS(cfg *tls.Config) bool {
	tc := tls.Client(c.conn, cfg)
	if err := tc.Handshake(); err != nil {
		c.setError(ErrIO, TLSErrorText(err))
		return false
	}
	c.conn = tc
	return true
}

// SetTimeout is redisSetTimeout: reads and writes fail after d.
func (c *Context) SetTimeout(d time.Duration) {
	c.deadline = d
}

// Close closes the connection.
func (c *Context) Close() {
	if c.conn != nil && !c.closed {
		c.conn.Close()
		c.closed = true
	}
}

// Free is redisFree.
func (c *Context) Free() {
	if c != nil {
		c.Close()
	}
}

// Read reads from the connection into buf, setting the context's error on
// failure (redisNetRead).
func (c *Context) Read(buf []byte) int {
	if c.deadline > 0 {
		c.conn.SetReadDeadline(time.Now().Add(c.deadline))
	}
	n, err := c.conn.Read(buf)
	if n > 0 {
		return n
	}
	if err == nil {
		return 0
	}
	if errors.Is(err, io.EOF) {
		c.setError(ErrEOF, "Server closed the connection")
		return -1
	}
	if errors.Is(err, net.ErrClosed) {
		c.setErrno(ErrIO, "", libc.EBADF)
		return -1
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		c.setErrno(ErrIO, "", libc.EAGAIN)
		return -1
	}
	c.setErrno(ErrIO, "", err)
	return -1
}

// Write writes buf to the connection, setting the context's error on
// failure (redisNetWrite). It returns what was written.
func (c *Context) Write(buf []byte) int {
	if c.deadline > 0 {
		c.conn.SetWriteDeadline(time.Now().Add(c.deadline))
	}
	n, err := c.conn.Write(buf)
	if err != nil && n == 0 {
		if !SigpipeIgnored && libc.ErrnoOf(err) == libc.EPIPE {
			// send(2) without MSG_NOSIGNAL: SIGPIPE ends the program.
			raiseSigpipe()
		}
		if errors.Is(err, net.ErrClosed) {
			c.setErrno(ErrIO, "", libc.EBADF)
		} else if errors.Is(err, os.ErrDeadlineExceeded) {
			c.setErrno(ErrIO, "", libc.EAGAIN)
		} else {
			c.setErrno(ErrIO, "", err)
		}
		return -1
	}
	return n
}

// BufferRead is redisBufferRead: read once, feed the reader.
func (c *Context) BufferRead() bool {
	if c.Err != 0 {
		return false
	}
	if c.readBuf == nil {
		c.readBuf = make([]byte, 16*1024)
	}
	n := c.Read(c.readBuf)
	if n < 0 {
		return false
	}
	if n > 0 && !c.Reader.Feed(c.readBuf[:n]) {
		c.setError(c.Reader.Err, c.Reader.Errstr)
		return false
	}
	return true
}

// BufferWrite is redisBufferWrite: write what is pending; done says
// whether all of it went.
func (c *Context) BufferWrite() (done bool, ok bool) {
	if c.Err != 0 {
		return false, false
	}
	if len(c.obuf) > 0 {
		n := c.Write(c.obuf)
		if n < 0 {
			return false, false
		}
		c.obuf = c.obuf[n:]
	}
	return len(c.obuf) == 0, true
}

// Pending is the number of bytes waiting to be written.
func (c *Context) Pending() int { return len(c.obuf) }

// AppendRaw appends bytes to the output buffer.
func (c *Context) AppendRaw(b []byte) { c.obuf = append(c.obuf, b...) }

// FormatCommand is redisFormatCommandArgv.
func FormatCommand(dst []byte, argv []string) []byte {
	dst = append(dst, '*')
	dst = strconv.AppendInt(dst, int64(len(argv)), 10)
	dst = append(dst, '\r', '\n')
	for _, a := range argv {
		dst = append(dst, '$')
		dst = strconv.AppendInt(dst, int64(len(a)), 10)
		dst = append(dst, '\r', '\n')
		dst = append(dst, a...)
		dst = append(dst, '\r', '\n')
	}
	return dst
}

// AppendCommand is redisAppendCommandArgv.
func (c *Context) AppendCommand(argv ...string) {
	c.obuf = FormatCommand(c.obuf, argv)
}

func (c *Context) handledPush(r *Reply) bool {
	if r != nil && c.Push != nil && r.Type == Push {
		c.Push(r)
		return true
	}
	return false
}

// GetReplyFromReader is redisGetReplyFromReader.
func (c *Context) GetReplyFromReader() (*Reply, bool) {
	r, ok := c.Reader.GetReply()
	if !ok {
		c.setError(c.Reader.Err, c.Reader.Errstr)
		return nil, false
	}
	return r, true
}

func (c *Context) nextInBand() (*Reply, bool) {
	for {
		r, ok := c.GetReplyFromReader()
		if !ok {
			return nil, false
		}
		if !c.handledPush(r) {
			return r, true
		}
	}
}

// GetReply is redisGetReply for a blocking context: flush what is
// pending, then read until a reply (not handled as a push) is complete.
func (c *Context) GetReply() (*Reply, bool) {
	r, ok := c.nextInBand()
	if !ok {
		return nil, false
	}
	if r == nil {
		for {
			done, ok := c.BufferWrite()
			if !ok {
				return nil, false
			}
			if done {
				break
			}
		}
		for r == nil {
			if !c.BufferRead() {
				return nil, false
			}
			if r, ok = c.nextInBand(); !ok {
				return nil, false
			}
		}
	}
	return r, true
}

// Command is redisCommandArgv: send a command and wait for its reply.
// It returns nil on an error of the context.
func (c *Context) Command(argv ...string) *Reply {
	c.AppendCommand(argv...)
	r, ok := c.GetReply()
	if !ok {
		return nil
	}
	return r
}

// PollRead waits up to d for something to read, and feeds it to the reader.
// It is true when there was something (or an error to read next).
func (c *Context) PollRead(d time.Duration) bool {
	if c.readBuf == nil {
		c.readBuf = make([]byte, 16*1024)
	}
	c.conn.SetReadDeadline(time.Now().Add(d))
	n, err := c.conn.Read(c.readBuf)
	c.conn.SetReadDeadline(time.Time{})
	if n > 0 {
		c.Reader.Feed(c.readBuf[:n])
		return true
	}
	return !errors.Is(err, os.ErrDeadlineExceeded)
}
