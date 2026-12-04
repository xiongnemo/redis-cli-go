package conformance

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A Case is one invocation, run by both binaries. doc.go describes the
// directives its fields come from.
type Case struct {
	File string // the testdata file it is in, without .txt
	Name string
	Line int // of its "-- name --"

	Args     []string
	Stdin    []byte
	HasStdin bool
	TTY      TTY
	Keys     [][]byte
	Env      []string
	Puts     []Put
	Setup    [][]string
	Server   []string
	NoServer bool
	// Nodes is how many cluster-enabled servers to start instead of the
	// one server; Masters and Replicas, when Masters is not 0, say how
	// the harness joins them into a cluster first.
	Nodes    int
	Masters  int
	Replicas int
	// Shared runs both sides against the same servers, for cases that do
	// not change them: a server's own order (a cluster node's list of the
	// others) is then the same for both.
	Shared bool
	// Standalone also starts, beside the nodes, a server not in cluster
	// mode, on ${sport}.
	Standalone bool
	// TLS has the server speak TLS only, with the harness's certificates;
	// TLSAuth also has it ask clients for theirs.
	TLS, TLSAuth bool
	// SortStdout and SortTerminal compare those lines whatever their
	// order.
	SortStdout   bool
	SortTerminal bool
	Masks        []*regexp.Regexp
	Timeout      time.Duration
	Files        []string
	Pending      string
	// LinuxOnly says why the case runs on Linux only (RunsOn).
	LinuxOnly string
	// Redis is an older redis-server to run against, "7.2" or "6.2";
	// empty for the reference's.
	Redis string
}

// OldServers are the versions the redis directive takes, built with the
// reference (scripts/redis-ref.sh) as redis-server-<version>.
var OldServers = []string{"7.2", "6.2"}

// RunsOn reports whether the case runs on goos. Linux runs every case;
// macOS, the cases about the terminal (AGENTS.md, "Testing"), but not
// those of clusters, or the ones whose words are glibc's or Linux's.
func (c *Case) RunsOn(goos string) bool {
	if goos == "linux" {
		return true
	}
	return c.TTY.Any() && c.Nodes == 0 && c.LinuxOnly == "" && c.Redis == ""
}

// TTY says which of stdin, stdout and stderr are the terminal.
type TTY struct{ Stdin, Stdout, Stderr bool }

// Any reports whether the case needs a terminal at all.
func (t TTY) Any() bool { return t.Stdin || t.Stdout || t.Stderr }

// A Put is a file written in $HOME before the run.
type Put struct {
	Path string
	Data []byte
}

// Where reports the case's place, as file:line.
func (c *Case) Where() string { return fmt.Sprintf("testdata/%s.txt:%d", c.File, c.Line) }

// Load reads every case in dir/*.txt, in file name order.
func Load(dir string) ([]*Case, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	var all []*Case
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		cases, err := Parse(strings.TrimSuffix(filepath.Base(p), ".txt"), string(data))
		if err != nil {
			return nil, err
		}
		all = append(all, cases...)
	}
	return all, nil
}

// Parse reads the cases of one file, named file (without .txt).
func Parse(file, data string) ([]*Case, error) {
	var cases []*Case
	var c *Case
	names := map[string]bool{}
	for i, line := range strings.Split(data, "\n") {
		where := fmt.Sprintf("testdata/%s.txt:%d", file, i+1)
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, ok := header(line); ok {
			if names[name] {
				return nil, fmt.Errorf("%s: a second case named %q", where, name)
			}
			names[name] = true
			c = &Case{File: file, Name: name, Line: i + 1}
			cases = append(cases, c)
			continue
		}
		if c == nil {
			return nil, fmt.Errorf("%s: a directive before the first case", where)
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("%s: want \"key: value\" or \"-- name --\", have %q", where, line)
		}
		if err := c.set(strings.TrimSpace(key), strings.TrimSpace(value)); err != nil {
			return nil, fmt.Errorf("%s: %s: %v", where, strings.TrimSpace(key), err)
		}
	}
	for _, c := range cases {
		if err := c.check(); err != nil {
			return nil, fmt.Errorf("%s: %v", c.Where(), err)
		}
	}
	return cases, nil
}

func header(line string) (string, bool) {
	name, ok := strings.CutPrefix(line, "-- ")
	if !ok {
		return "", false
	}
	name, ok = strings.CutSuffix(name, " --")
	name = strings.TrimSpace(name)
	return name, ok && name != ""
}

func (c *Case) set(key, value string) error {
	switch key {
	case "args":
		w, err := words(value)
		c.Args = append(c.Args, w...)
		return err
	case "stdin":
		b, err := text(value, "\n")
		c.Stdin = append(c.Stdin, b...)
		c.HasStdin = true
		return err
	case "tty":
		for _, f := range strings.Fields(value) {
			switch f {
			case "stdin":
				c.TTY.Stdin = true
			case "stdout":
				c.TTY.Stdout = true
			case "stderr":
				c.TTY.Stderr = true
			case "all":
				c.TTY = TTY{true, true, true}
			default:
				return fmt.Errorf("%q is not stdin, stdout, stderr or all", f)
			}
		}
		if !c.TTY.Any() {
			return fmt.Errorf("name stdin, stdout, stderr or all")
		}
	case "keys":
		b, err := text(value, "")
		if len(b) == 0 && err == nil {
			err = fmt.Errorf("no keys")
		}
		c.Keys = append(c.Keys, b)
		return err
	case "env":
		b, err := text(value, "")
		if name, _, ok := strings.Cut(string(b), "="); err == nil && (!ok || name == "") {
			err = fmt.Errorf("want NAME=value")
		}
		c.Env = append(c.Env, string(b))
		return err
	case "put":
		path, content, _ := strings.Cut(value, " ")
		b, err := text(strings.TrimSpace(content), "\n")
		if path == "" && err == nil {
			err = fmt.Errorf("want a path and its content")
		}
		c.Puts = append(c.Puts, Put{path, b})
		return err
	case "setup":
		w, err := words(value)
		if len(w) == 0 && err == nil {
			err = fmt.Errorf("no command")
		}
		c.Setup = append(c.Setup, w)
		return err
	case "server":
		if value == "none" {
			c.NoServer = true
			return nil
		}
		w, err := words(value)
		c.Server = append(c.Server, w...)
		return err
	case "nodes":
		n, err := strconv.Atoi(value)
		if err == nil && (n < 1 || n > maxNodes) {
			err = fmt.Errorf("from 1 to %d nodes", maxNodes)
		}
		c.Nodes = n
		return err
	case "cluster":
		f := strings.Fields(value)
		if len(f) != 2 {
			return fmt.Errorf("want masters and replicas per master")
		}
		m, err1 := strconv.Atoi(f[0])
		r, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || m < 1 || r < 0 {
			return fmt.Errorf("want two numbers, masters (at least 1) and replicas")
		}
		c.Masters, c.Replicas = m, r
	case "shared":
		if value != "yes" {
			return fmt.Errorf("say yes")
		}
		c.Shared = true
	case "standalone":
		if value != "yes" {
			return fmt.Errorf("say yes")
		}
		c.Standalone = true
	case "sort":
		switch value {
		case "stdout":
			c.SortStdout = true
		case "terminal":
			c.SortTerminal = true
		default:
			return fmt.Errorf("stdout or terminal")
		}
	case "tls":
		switch value {
		case "yes":
			c.TLS = true
		case "auth":
			c.TLS, c.TLSAuth = true, true
		default:
			return fmt.Errorf("yes, or auth for client certificates too")
		}
	case "interrupt":
		// SIGINT, as a step between keys (once the terminal is quiet).
		if value != "" {
			return fmt.Errorf("takes no value")
		}
		c.Keys = append(c.Keys, nil)
	case "mask":
		re, err := regexp.Compile(value)
		c.Masks = append(c.Masks, re)
		return err
	case "timeout":
		d, err := time.ParseDuration(value)
		if err == nil && d <= 0 {
			err = fmt.Errorf("not a positive duration")
		}
		c.Timeout = d
		return err
	case "file":
		if value == "" {
			return fmt.Errorf("no path")
		}
		c.Files = append(c.Files, value)
	case "pending":
		if value == "" {
			return fmt.Errorf("say what is missing")
		}
		c.Pending = value
	case "linux":
		if value == "" {
			return fmt.Errorf("say why the case is for Linux only")
		}
		c.LinuxOnly = value
	case "redis":
		if !slices.Contains(OldServers, value) {
			return fmt.Errorf("one of %s", strings.Join(OldServers, ", "))
		}
		c.Redis = value
	default:
		return fmt.Errorf("not a directive (doc.go lists them)")
	}
	return nil
}

func (c *Case) check() error {
	switch {
	case len(c.Keys) > 0 && !c.TTY.Stdin:
		return fmt.Errorf("keys and interrupt need tty: stdin")
	case c.HasStdin && c.TTY.Stdin:
		return fmt.Errorf("stdin is the terminal, so it takes keys, not stdin")
	case c.NoServer && (len(c.Setup) > 0 || len(c.Server) > 0):
		return fmt.Errorf("server: none, yet setup or server arguments")
	case c.TLS && (c.NoServer || c.Nodes > 0):
		return fmt.Errorf("tls is for the one server")
	case c.NoServer && c.Nodes > 0:
		return fmt.Errorf("server: none, yet nodes")
	case c.Redis != "" && (c.NoServer || c.TLS):
		return fmt.Errorf("redis is for a server without TLS")
	case c.Standalone && c.Nodes == 0:
		return fmt.Errorf("standalone is a server beside nodes")
	case c.Redis == "6.2" && c.Nodes > 0:
		return fmt.Errorf("6.2 has no --cluster-port: its nodes are 7.2's")
	case c.Masters > 0 && c.Nodes < c.Masters*(c.Replicas+1):
		return fmt.Errorf("cluster: %d masters with %d replicas each need %d nodes", c.Masters, c.Replicas, c.Masters*(c.Replicas+1))
	}
	return nil
}

// words splits at spaces; see doc.go for the quoting.
func words(s string) ([]string, error) {
	var out []string
	for {
		s = strings.TrimLeft(s, " \t")
		if s == "" {
			return out, nil
		}
		var w string
		switch s[0] {
		case '"':
			q, err := strconv.QuotedPrefix(s)
			if err != nil {
				return nil, fmt.Errorf("an unterminated or bad quoted word: %s", s)
			}
			w, _ = strconv.Unquote(q)
			s = s[len(q):]
		case '\'':
			end := strings.IndexByte(s[1:], '\'')
			if end < 0 {
				return nil, fmt.Errorf("an unterminated quoted word: %s", s)
			}
			w, s = s[1:1+end], s[2+end:]
		default:
			end := strings.IndexAny(s, " \t")
			if end < 0 {
				end = len(s)
			}
			w, s = s[:end], s[end:]
		}
		if s != "" && s[0] != ' ' && s[0] != '\t' {
			return nil, fmt.Errorf("a quoted word must end at a space: %s", s)
		}
		out = append(out, w)
	}
}

// text is a quoted Go string's bytes, or else s and then suffix.
func text(s, suffix string) ([]byte, error) {
	if !strings.HasPrefix(s, `"`) {
		return []byte(s + suffix), nil
	}
	u, err := strconv.Unquote(s)
	if err != nil {
		return nil, fmt.Errorf("a bad quoted string: %s", s)
	}
	return []byte(u), nil
}
