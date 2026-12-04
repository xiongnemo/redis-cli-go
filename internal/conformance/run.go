package conformance

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Ports: one per case from basePort up, under Linux's ephemeral range, so
// that nothing else takes a case's port between its two runs.
const (
	basePort  = 23000
	hardLimit = 30 * time.Second
)

// A harness holds what every case shares.
type harness struct {
	ref    string // the reference redis-cli
	ours   string // redis-cli-go, through a link named redis-cli
	server string // the reference redis-server
	refDir string // and the older ones there
	root   string // per-case directories
}

// serverFor is the redis-server c runs against.
func (h *harness) serverFor(c *Case) string {
	if c.Redis != "" {
		return filepath.Join(h.refDir, "redis-server-"+c.Redis)
	}
	return h.server
}

func newHarness(refDir, ours string) (*harness, error) {
	// Short, so the Unix socket paths stay well under their limit.
	root, err := os.MkdirTemp("", "rcg")
	if err != nil {
		return nil, err
	}
	h := &harness{
		ref:    filepath.Join(refDir, "redis-cli"),
		server: filepath.Join(refDir, "redis-server"),
		refDir: refDir,
		root:   root,
	}
	for _, bin := range []string{h.ref, h.server} {
		if _, err := os.Stat(bin); err != nil {
			return nil, err
		}
	}
	if ours == "self" {
		h.ours = h.ref
		return h, nil
	}
	abs, err := filepath.Abs(ours)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, err
	}
	h.ours = filepath.Join(root, "bin", "redis-cli")
	if err := os.MkdirAll(filepath.Dir(h.ours), 0o755); err != nil {
		return nil, err
	}
	return h, os.Symlink(abs, h.ours)
}

// A place is where one case runs: the same for both of its runs.
type place struct {
	port  int
	sock  string
	home  string
	data  string // the server's
	nodes []int  // cluster nodes' ports
	certs *certs // the TLS files
}

func (h *harness) place(index int) place {
	dir := filepath.Join(h.root, strconv.Itoa(index))
	return place{
		port:  basePort + index,
		sock:  filepath.Join(dir, "redis.sock"),
		home:  filepath.Join(dir, "home"),
		data:  filepath.Join(dir, "data"),
		nodes: h.nodePorts(index),
	}
}

// A result is what one run printed and left.
type result struct {
	exit           string // "exit 0", "signal interrupt"
	stdout, stderr []byte
	tty            []byte
	files          map[string][]byte // nil: no such file
}

// replacer expands ${port}, ${sock}, ${home}, ${port1}... and the TLS
// files' ${cacert}, ${cert} (the client's) and ${key} for p.
func (c *Case) replacer(p place) *strings.Replacer {
	port := p.port
	if c.Nodes > 0 {
		port = p.nodes[0]
	}
	pairs := []string{"${port}", strconv.Itoa(port), "${sock}", p.sock, "${home}", p.home, "${sport}", strconv.Itoa(p.port)}
	if p.certs != nil {
		pairs = append(pairs, "${cacert}", p.certs.caCert, "${cert}", p.certs.clientCert, "${key}", p.certs.clientKey,
			"${tlsdir}", p.certs.dir)
	}
	for k, np := range p.nodes {
		pairs = append(pairs, "${port"+strconv.Itoa(k+1)+"}", strconv.Itoa(np))
	}
	return strings.NewReplacer(pairs...)
}

// run runs c through cli at p, with a fresh home and, unless the case
// shares its servers between runs (stop is then nil), fresh servers.
func (h *harness) run(c *Case, cli string, p place, shared bool) (*result, error) {
	x := c.replacer(p)
	if err := os.RemoveAll(p.home); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(p.home, 0o755); err != nil {
		return nil, err
	}
	for _, put := range c.Puts {
		path := filepath.Join(p.home, x.Replace(put.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(x.Replace(string(put.Data))), 0o644); err != nil {
			return nil, err
		}
	}
	if !shared {
		stop, err := h.startServers(c, p)
		if err != nil {
			return nil, err
		}
		defer stop()
	}
	return h.execute(c, cli, p, x)
}

// startServers starts what the case runs against, fresh, and sets it up.
func (h *harness) startServers(c *Case, p place) (stop func(), err error) {
	x := c.replacer(p)
	if err := os.RemoveAll(p.data); err != nil {
		return nil, err
	}
	switch {
	case c.Nodes > 0:
		var nodes []*server
		nodes, err = h.startNodes(p, c, expand(x, c.Server)) // err: the deferred stop sees it
		if err != nil {
			return nil, err
		}
		var standalone *server
		if c.Standalone {
			standalone, err = startServer(h.serverFor(c), filepath.Join(p.data, "standalone"), p.port, p.sock, nil)
			if err != nil {
				stopAll(nodes)
				return nil, err
			}
			nodes = append(nodes, standalone) // stopped with them
		}
		stopNodes := func() { stopAll(nodes) }
		stop = stopNodes
		defer func() {
			if err != nil { // stop is nil by then: return set it
				stopNodes()
			}
		}()
		if c.Masters > 0 {
			if err := joinCluster(nodes[:c.Masters*(c.Replicas+1)], c.Masters, c.Replicas); err != nil {
				return nil, fmt.Errorf("cluster: %w", err)
			}
		}
		for _, cmd := range c.Setup {
			// "@3 SET k v" runs on the third node, "@s SET k v" on the
			// standalone server; the first node by default.
			target := nodes[0]
			if len(cmd) > 1 && cmd[0] == "@s" && standalone != nil {
				target, cmd = standalone, cmd[1:]
			} else if len(cmd) > 1 && strings.HasPrefix(cmd[0], "@") {
				k, err := strconv.Atoi(cmd[0][1:])
				if err != nil || k < 1 || k > c.Nodes {
					return nil, fmt.Errorf("setup: no node %s", cmd[0])
				}
				target, cmd = nodes[k-1], cmd[1:]
			}
			if err := target.send([][]string{expand(x, cmd)}); err != nil {
				return nil, fmt.Errorf("setup: %w", err)
			}
		}
	case c.TLS:
		cfg, err := p.certs.clientConfig()
		if err != nil {
			return nil, err
		}
		args := append(p.certs.tlsArgs(p.port, c.TLSAuth), expand(x, c.Server)...)
		srv, err := startServerTLS(h.server, p.data, p.port, p.sock, args, cfg)
		if err != nil {
			return nil, err
		}
		stop = srv.stop
		for _, cmd := range c.Setup {
			if err := srv.send([][]string{expand(x, cmd)}); err != nil {
				srv.stop()
				return nil, fmt.Errorf("setup: %w", err)
			}
		}
	case !c.NoServer:
		srv, err := startServer(h.serverFor(c), p.data, p.port, p.sock, expand(x, c.Server))
		if err != nil {
			return nil, err
		}
		stop = srv.stop
		setup := make([][]string, len(c.Setup))
		for i, cmd := range c.Setup {
			setup[i] = expand(x, cmd)
		}
		if err := srv.send(setup); err != nil {
			srv.stop()
			return nil, fmt.Errorf("setup: %w", err)
		}
	default:
		stop = func() {}
	}
	return stop, nil
}

// execute runs the program and reads the files it left.
func (h *harness) execute(c *Case, cli string, p place, x *strings.Replacer) (*result, error) {
	res, err := execute(c, cli, p, x)
	if err != nil {
		return res, err
	}
	res.files = map[string][]byte{}
	for _, f := range c.Files {
		data, err := os.ReadFile(filepath.Join(p.home, x.Replace(f)))
		switch {
		case err == nil:
			res.files[f] = data
		case !os.IsNotExist(err):
			return res, err
		}
	}
	return res, nil
}

func execute(c *Case, cli string, p place, x *strings.Replacer) (*result, error) {
	cmd := exec.Command(cli, expand(x, c.Args)...)
	// The same argv[0] for both: the real one prints it in some messages.
	cmd.Args[0] = "redis-cli"
	cmd.Dir = p.home
	cmd.Env = []string{"HOME=" + p.home, "PATH=/usr/local/bin:/usr/bin:/bin", "TERM=xterm", "LANG=C", "TZ=UTC"}
	for _, e := range c.Env {
		cmd.Env = append(cmd.Env, x.Replace(e))
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdin = bytes.NewReader([]byte(x.Replace(string(c.Stdin))))
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var term *terminal
	if c.TTY.Any() {
		var err error
		if term, err = newTerminal(); err != nil {
			return nil, err
		}
		ctty := -1
		for fd, is := range []bool{c.TTY.Stdin, c.TTY.Stdout, c.TTY.Stderr} {
			if !is {
				continue
			}
			if ctty < 0 {
				ctty = fd
			}
			switch fd {
			case 0:
				cmd.Stdin = term.slave
			case 1:
				cmd.Stdout = term.slave
			case 2:
				cmd.Stderr = term.slave
			}
		}
		cmd.SysProcAttr = ttyAttr(ctty)
	}
	err := cmd.Start()
	if term != nil {
		term.slave.Close() // the child has its own; the master sees EIO once it closes it
		if err != nil {
			term.master.Close()
			return nil, err
		}
		go term.record()
	}
	if err != nil {
		return nil, err
	}
	var waitErr error
	exited := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()

	for _, k := range c.Keys {
		if !term.settle(exited) {
			break
		}
		if k == nil { // an interrupt step
			_ = cmd.Process.Signal(os.Interrupt)
			term.typed()
			continue
		}
		if _, err := term.master.Write([]byte(x.Replace(string(k)))); err != nil {
			break
		}
		term.typed()
	}
	var interrupt <-chan time.Time
	limit := hardLimit
	if c.Timeout > 0 {
		interrupt = time.After(c.Timeout)
		limit = c.Timeout + 10*time.Second
	}
	hard := time.After(limit)
	hung := false
wait:
	for {
		select {
		case <-exited:
			break wait
		case <-interrupt:
			_ = cmd.Process.Signal(os.Interrupt)
			interrupt = nil
		case <-hard:
			_ = cmd.Process.Kill()
			hung = true
			hard = nil
		}
	}
	res := &result{stdout: stdout.Bytes(), stderr: stderr.Bytes(), exit: exitStatus(cmd.ProcessState, waitErr)}
	if term != nil {
		res.tty = term.drain()
	}
	if hung {
		return res, fmt.Errorf("still running after %s, killed", limit)
	}
	return res, nil
}

func exitStatus(ps *os.ProcessState, err error) string {
	if ps == nil {
		return fmt.Sprintf("no status: %v", err)
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return "signal " + ws.Signal().String()
	}
	return "exit " + strconv.Itoa(ps.ExitCode())
}

func expand(x *strings.Replacer, words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = x.Replace(w)
	}
	return out
}
