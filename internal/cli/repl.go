package cli

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/sds"
	"github.com/xiongnemo/redis-cli-go/internal/term"
)

// formatAddr is "host:port", or "[host]:port" for an IPv6 address.
func formatAddr(ip string, port int) string {
	ip = cstr(ip)
	if strings.Contains(ip, ":") {
		return "[" + ip + "]:" + strconv.Itoa(port)
	}
	return ip + ":" + strconv.Itoa(port)
}

// cliRefreshPrompt rebuilds the prompt: address, [db], (TX), (subscribed
// mode). It holds 127 bytes at most, as the C buffer does.
func (c *CLI) cliRefreshPrompt() {
	cfg := &c.cfg
	if cfg.evalLdb {
		return
	}
	var p string
	if cfg.hostsocket != nil {
		p = "redis " + cstr(*cfg.hostsocket)
	} else {
		a := formatAddr(cfg.connInfo.hostip, cfg.connInfo.hostport)
		if len(a) > 255 {
			a = a[:255]
		}
		p = a
	}
	if cfg.dbnum != 0 {
		p += "[" + strconv.Itoa(cfg.dbnum) + "]"
	}
	if cfg.inMulti {
		p += "(TX)"
	}
	if cfg.pubsubMode {
		p += "(subscribed mode)"
	}
	p += "> "
	if len(p) > 127 {
		p = p[:127]
	}
	cfg.prompt = p
}

// getDotfilePath is the file for a dotfile: the environment variable's
// value if set and not empty (none for /dev/null), else $HOME/dotfilename.
func (c *CLI) getDotfilePath(envoverride, dotfilename string) (string, bool) {
	if path, ok := c.env(envoverride); ok && path != "" {
		if path == "/dev/null" {
			return "", false
		}
		return path, true
	}
	home, ok := c.home()
	if ok && home != "" {
		return home + "/" + dotfilename, true
	}
	return "", false
}

// cliSetPreferences handles ":set hints" and ":set nohints".
func (c *CLI) cliSetPreferences(argv []string, interactive bool) {
	prefix := ".redisclirc: "
	if interactive {
		prefix = ""
	}
	if strings.EqualFold(cstr(argv[0]), ":set") && len(argv) >= 2 {
		switch {
		case strings.EqualFold(cstr(argv[1]), "hints"):
			c.hints = true
		case strings.EqualFold(cstr(argv[1]), "nohints"):
			c.hints = false
		default:
			c.printf("%s%s\n", prefix, c.named("unknown redis-cli preference '"+cstr(argv[1])+"'"))
		}
	} else {
		c.printf("%s%s\n", prefix, c.named("unknown redis-cli internal command '"+cstr(argv[0])+"'"))
	}
}

// cliLoadPreferences reads ~/.redisclirc.
func (c *CLI) cliLoadPreferences() {
	rcfile, ok := c.getDotfilePath(rcfileEnv, rcfileDefault)
	if !ok {
		return
	}
	f, err := os.Open(rcfile)
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, ok := fgets(r, 1024)
		if !ok {
			break
		}
		argv, ok := sds.SplitArgs(line)
		if ok && len(argv) > 0 {
			c.cliSetPreferences(argv, false)
		}
	}
}

// fgets reads a line of at most size-1 bytes, keeping its newline.
func fgets(r *bufio.Reader, size int) (string, bool) {
	var line []byte
	for len(line) < size-1 {
		ch, err := r.ReadByte()
		if err != nil {
			if len(line) == 0 {
				return "", false
			}
			break
		}
		line = append(line, ch)
		if ch == '\n' {
			break
		}
	}
	return cstr(string(line)), true
}

// isSensitiveCommand is true for commands that must not go to the history.
func isSensitiveCommand(argv []string) bool {
	argc := len(argv)
	switch {
	case eqFold(argv[0], "auth"):
		return true
	case argc > 1 && eqFold(argv[0], "acl") && eqFold(argv[1], "setuser"):
		return true
	case argc > 2 && eqFold(argv[0], "config") && eqFold(argv[1], "set"):
		for j := 2; j < argc; j += 2 {
			if eqFold(argv[j], "masterauth") || eqFold(argv[j], "masteruser") || eqFold(argv[j], "requirepass") {
				return true
			}
		}
		return false
	case argc > 4 && eqFold(argv[0], "hello"):
		for j := 2; j < argc; j++ {
			moreargs := argc - 1 - j
			if eqFold(argv[j], "AUTH") && moreargs >= 2 {
				return true
			} else if eqFold(argv[j], "SETNAME") && moreargs != 0 {
				j++
			} else {
				return false
			}
		}
	case argc > 7 && eqFold(argv[0], "migrate"):
		for j := 6; j < argc; j++ {
			moreargs := argc - 1 - j
			if eqFold(argv[j], "auth") && moreargs != 0 {
				return true
			} else if eqFold(argv[j], "auth2") && moreargs >= 2 {
				return true
			} else if eqFold(argv[j], "keys") && moreargs != 0 {
				return false
			}
		}
	}
	return false
}

// cliSplitArgs splits a typed line; in the Lua debugger, "eval ..." and
// "e ..." keep the rest of the line as one argument.
func (c *CLI) cliSplitArgs(line string) ([]string, bool) {
	if c.cfg.evalLdb && (strings.HasPrefix(line, "eval ") || strings.HasPrefix(line, "e ")) {
		elen := 5
		if line[1] == ' ' {
			elen = 2
		}
		return []string{line[:elen-1], line[elen:]}, true
	}
	return sds.SplitArgs(line)
}

// cliPressAnyKeyTTY turns echo and canonical mode off while waiting for
// pub/sub messages, so that any key ends the wait.
func (c *CLI) cliPressAnyKeyTTY() {
	if !c.stdinTTY {
		return
	}
	if c.origTermios == nil {
		st, err := term.GetState(c.stdin.Fd())
		if err != nil {
			return
		}
		c.origTermios = st
		c.exitHooks = append(c.exitHooks, c.cliRestoreTTY)
	}
	term.NoEchoNoCanon(c.stdin.Fd())
}

func (c *CLI) cliRestoreTTY() {
	if c.origTermios != nil {
		term.Restore(c.stdin.Fd(), c.origTermios)
	}
}

// repl is the interactive loop (also used, without a terminal, for
// commands read from stdin).
func (c *CLI) repl() {
	cfg := &c.cfg
	var historyfile string
	hasHistoryfile := false
	history := false

	if !cfg.evalLdb && c.stdinTTY {
		c.cliInitHelp()
	}

	cfg.interactive = true
	c.ln.MultiLine = true
	c.ln.Completion = c.completionCallback
	c.ln.Hints = func(buf string) (string, int, bool, bool) { return c.hintsCallback(buf) }

	if c.stdinTTY {
		historyfile, hasHistoryfile = c.getDotfilePath(histfileEnv, histfileDefault)
		history = true
		if hasHistoryfile {
			c.ln.HistoryLoad(historyfile)
		}
		c.cliLoadPreferences()
	}

	c.cliRefreshPrompt()
	for {
		prompt := "not connected> "
		if c.ctx != nil {
			prompt = cfg.prompt
		}
		line, ok := c.ln.Line(prompt)
		if !ok {
			if cfg.pubsubMode {
				cfg.pubsubMode = false
				if c.cliConnect(ccForce) {
					continue
				}
			}
			break
		}
		if line != "" {
			argv, ok := c.cliSplitArgs(line)
			if !ok {
				c.printf("Invalid argument(s)\n")
				c.fflush()
				if history {
					c.ln.HistoryAdd(line)
				}
				if hasHistoryfile {
					c.ln.HistorySave(historyfile)
				}
				continue
			} else if len(argv) == 0 {
				continue
			}

			// "3 PING" runs PING three times: strtol, with its end pointer
			// at the end of the word.
			repeat := int64(1)
			skipargs := 0
			first := cstr(argv[0])
			r, end, rangeErr := strtoll(first)
			if len(argv) > 1 && end == len(first) {
				if rangeErr || r <= 0 {
					c.stdout.WriteString(c.named("Invalid redis-cli repeat command option value.\n"))
					continue
				}
				repeat = r
				skipargs = 1
			}

			if !isSensitiveCommand(argv[skipargs:]) {
				if history {
					c.ln.HistoryAdd(line)
				}
				if hasHistoryfile {
					c.ln.HistorySave(historyfile)
				}
			}

			switch {
			case eqFold(argv[0], "quit") || eqFold(argv[0], "exit"):
				c.exit(0)
			case strings.HasPrefix(argv[0], ":"):
				c.cliSetPreferences(argv, true)
				continue
			case eqFold(argv[0], "restart"):
				if cfg.eval != nil {
					cfg.evalLdb = true
					cfg.output = outputRaw
					return
				}
				c.printf("Use 'restart' only in Lua debugging mode.\n")
				c.fflush()
			case len(argv) == 3 && eqFold(argv[0], "connect"):
				cfg.connInfo.hostip = argv[1]
				cfg.connInfo.hostport = atoi(argv[2])
				c.cliRefreshPrompt()
				c.cliConnect(ccForce)
			case len(argv) == 1 && eqFold(argv[0], "clear"):
				c.ln.ClearScreen()
			default:
				start := time.Now()
				c.issueCommandRepeat(argv[skipargs:], repeat)
				if cfg.evalLdbEnd {
					cfg.evalLdbEnd = false
					c.cliReadReply(false)
					rolled := " -- dataset changes rolled back"
					if cfg.evalLdbSync {
						rolled = ""
					}
					c.printf("\n(Lua debugging session ended%s)\n\n", rolled)
					c.cliInitHelp()
				}
				elapsed := time.Since(start).Milliseconds()
				if elapsed >= 500 && cfg.output == outputStandard {
					c.printf("(%.2fs)\n", float64(elapsed)/1000)
				}
			}
		}
		if cfg.pubsubMode {
			c.cliWaitForMessagesOrStdin()
		}
	}
	c.exit(0)
}

var errAborted = errors.New("aborted")
