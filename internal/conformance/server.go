package conformance

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A server is one redis-server, fresh for one run of one case.
type server struct {
	cmd     *exec.Cmd
	port    int
	log     string
	exited  chan struct{}
	waitErr error
	// tlsConfig is set for a server that speaks TLS.
	tlsConfig *tls.Config
}

// startServer starts redis-server on port and sock, keeping its files in
// dir, and returns once it answers PING.
func startServer(bin, dir string, port int, sock string, extra []string) (*server, error) {
	return startServerTLS(bin, dir, port, sock, extra, nil)
}

// startServerTLS is startServer for a server that speaks TLS (tlsConfig
// not nil), the harness's connections to it using tlsConfig.
func startServerTLS(bin, dir string, port int, sock string, extra []string, tlsConfig *tls.Config) (*server, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &server{port: port, log: filepath.Join(dir, "server.log"), exited: make(chan struct{}), tlsConfig: tlsConfig}
	args := []string{
		"--port", strconv.Itoa(port),
		"--bind", "127.0.0.1", "-::1",
		"--unixsocket", sock,
		"--save", "",
		"--appendonly", "no",
		"--dir", dir,
		"--logfile", s.log,
		"--daemonize", "no",
	}
	if !strings.HasSuffix(bin, "-6.2") { // 6.2 has DEBUG, and no setting for it
		args = append(args, "--enable-debug-command", "local")
	}
	s.cmd = exec.Command(bin, append(args, extra...)...)
	s.cmd.Dir = dir
	if err := s.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		s.waitErr = s.cmd.Wait()
		close(s.exited)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if err := s.ping(); err == nil {
			return s, nil
		}
		select {
		case <-s.exited:
			return nil, fmt.Errorf("redis-server exited (%v):\n%s", s.waitErr, tail(s.log))
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			s.stop()
			return nil, fmt.Errorf("redis-server on port %d did not answer PING in 10s:\n%s", port, tail(s.log))
		}
	}
}

// ping is nil once the server answers PING, even with an error (NOAUTH,
// for one started with --requirepass).
func (s *server) ping() error {
	if err := s.send([][]string{{"PING"}}); err != nil && !errors.Is(err, errReply) {
		return err
	}
	return nil
}

// send runs commands on one connection, as setup does. An error reply is
// an error.
func (s *server) send(commands [][]string) error {
	conn, err := s.dial()
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	for _, cmd := range commands {
		if _, err := conn.Write(encode(cmd)); err != nil {
			return err
		}
		if err := readReply(r); err != nil {
			return fmt.Errorf("%q: %w", cmd, err)
		}
	}
	return nil
}

// stop shuts the server down and waits for it.
func (s *server) stop() {
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.exited:
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.exited
	}
}

func encode(args []string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
	}
	return b.Bytes()
}

var errReply = errors.New("an error reply")

// readReply reads one reply of any RESP2 or RESP3 type and drops it. An
// error reply at the top is an error.
func readReply(r *bufio.Reader) error {
	line, err := r.ReadString('\n')
	if err != nil {
		return err
	}
	line = strings.TrimSuffix(line, "\r\n")
	if line == "" {
		return fmt.Errorf("an empty reply line")
	}
	n, _ := strconv.Atoi(line[1:])
	switch line[0] {
	case '+', ':', ',', '#', '(', '_':
		return nil
	case '-':
		return fmt.Errorf("%w: %s", errReply, line[1:])
	case '$', '=', '!':
		if n < 0 {
			return nil
		}
		if _, err := r.Discard(n + 2); err != nil {
			return err
		}
		if line[0] == '!' {
			return fmt.Errorf("%w (blob)", errReply)
		}
		return nil
	case '*', '~', '>', '%', '|':
		if line[0] == '%' || line[0] == '|' {
			n *= 2
		}
		for range max(n, 0) {
			if err := readReply(r); err != nil && !errors.Is(err, errReply) {
				return err
			}
		}
		if line[0] == '|' { // attributes come before the reply they describe
			return readReply(r)
		}
		return nil
	}
	return fmt.Errorf("not a RESP reply: %q", line)
}

// tail is the end of a log, for an error message.
func tail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return err.Error()
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-20):], "\n")
}

// settleRehash waits, up to two seconds, until no database of the server
// on port is rehashing.
func settleRehash(port int) {
	s := &server{port: port}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		busy := false
		for db := 0; db < 16; db++ {
			out, err := s.query("DEBUG", "HTSTATS", strconv.Itoa(db))
			if err != nil {
				return
			}
			if strings.Contains(out, "rehashing") {
				busy = true
				break
			}
		}
		if !busy {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// dial connects to the server, over TLS when it speaks it.
func (s *server) dial() (net.Conn, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(s.port))
	if s.tlsConfig != nil {
		d := &net.Dialer{Timeout: time.Second}
		return tls.DialWithDialer(d, "tcp", addr, s.tlsConfig)
	}
	return net.DialTimeout("tcp", addr, time.Second)
}
