package cli

import (
	"io"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
	"github.com/xiongnemo/redis-cli-go/internal/libc"
	"github.com/xiongnemo/redis-cli-go/internal/sds"
)

func eqFold(a, b string) bool { return strings.EqualFold(cstr(a), b) }

// cliReadReply reads one reply and prints it.
func (c *CLI) cliReadReply(outputRawStrings bool) bool {
	cfg := &c.cfg
	cfg.lastReply = nil

	c.syncSignal()
	reply, ok := c.ctx.GetReply()
	if !ok {
		if c.takeAborted() {
			cfg.monitorMode = false
			cfg.pubsubMode = false
			return c.cliConnect(ccForce)
		}
		if cfg.shutdown {
			c.ctx.Free()
			c.ctx = nil
			return true
		}
		if cfg.interactive {
			if c.ctx.Err == hiredis.ErrIO && (c.ctx.Errno == libc.ECONNRESET || c.ctx.Errno == libc.EPIPE) {
				return false
			}
			if c.ctx.Err == hiredis.ErrEOF {
				return false
			}
		}
		c.cliPrintContextError()
		c.exit(1)
	}

	cfg.lastReply = reply
	cfg.lastCmdType = reply.Type

	output := true
	if cfg.clusterMode && reply.Type == hiredis.Error &&
		(strings.HasPrefix(reply.Str, "MOVED ") || strings.HasPrefix(reply.Str, "ASK ")) {
		output = false
		c.clusterRedirect(reply.Str)
	} else if !cfg.interactive && cfg.setErrcode && reply.Type == hiredis.Error {
		c.eprintf("%s\n", cstr(reply.Str))
		c.exit(1)
	}

	if output {
		out := c.cliFormatReply(reply, cfg.output, outputRawStrings)
		c.stdout.Write(out)
		c.fflush()
	}
	return true
}

// clusterRedirect follows -MOVED or -ASK: "MOVED 3999 127.0.0.1:6381".
func (c *CLI) clusterRedirect(msg string) {
	cfg := &c.cfg
	s := strings.IndexByte(msg, ' ')
	p := s + 1 + strings.IndexByte(msg[s+1:], ' ')
	slot := atoi(msg[s+1 : p])
	addr := cstr(msg[p+1:])
	colon := strings.LastIndexByte(addr, ':')
	if colon > 0 {
		cfg.connInfo.hostip = addr[:colon]
	}
	cfg.connInfo.hostport = atoi(addr[colon+1:])
	if cfg.interactive {
		c.printf("-> Redirected to slot [%d] located at %s:%d\n", slot, cfg.connInfo.hostip, cfg.connInfo.hostport)
	}
	cfg.clusterReissueCommand = true
	if strings.HasPrefix(msg, "ASK ") {
		cfg.clusterSendAsking = true
	}
	c.cliRefreshPrompt()
}

// outputRawCommand is true for the commands whose reply is shown as it is,
// even on a terminal.
func outputRawCommand(argv []string) bool {
	argc := len(argv)
	cmd := argv[0]
	a1 := func(s ...string) bool {
		if argc < 2 {
			return false
		}
		for _, x := range s {
			if eqFold(argv[1], x) {
				return true
			}
		}
		return false
	}
	switch {
	case eqFold(cmd, "info"), eqFold(cmd, "lolwut"):
		return true
	case argc >= 2 && eqFold(cmd, "debug") && a1("htstats", "htstats-key", "client-eviction"):
		return true
	case argc >= 2 && eqFold(cmd, "memory") && a1("malloc-stats", "doctor"):
		return true
	case argc == 2 && eqFold(cmd, "cluster") && a1("nodes", "info"):
		return true
	case argc >= 2 && eqFold(cmd, "client") && a1("list", "info"):
		return true
	case argc == 3 && eqFold(cmd, "latency") && a1("graph"):
		return true
	case argc == 2 && eqFold(cmd, "latency") && a1("doctor"):
		return true
	case argc >= 2 && eqFold(cmd, "proxy") && a1("info"):
		return true
	}
	return false
}

// cliSendCommand sends a command repeat times (forever if negative) and
// prints the replies.
func (c *CLI) cliSendCommand(argv []string, repeat int64) bool {
	cfg := &c.cfg
	if c.ctx == nil {
		return false
	}
	argc := len(argv)
	command := argv[0]
	rawOutput := outputRawCommand(argv)

	if eqFold(command, "shutdown") {
		cfg.shutdown = true
	}
	if eqFold(command, "monitor") {
		cfg.monitorMode = true
	}
	isSubscribe := eqFold(command, "subscribe") || eqFold(command, "psubscribe") || eqFold(command, "ssubscribe")
	isUnsubscribe := eqFold(command, "unsubscribe") || eqFold(command, "punsubscribe") || eqFold(command, "sunsubscribe")
	if eqFold(command, "sync") || eqFold(command, "psync") {
		cfg.slaveMode = true
	}

	if argc == 3 && eqFold(argv[0], "script") && eqFold(argv[1], "debug") {
		cfg.enableLdbOnEval = eqFold(argv[2], "yes") || eqFold(argv[2], "sync")
	}
	if eqFold(command, "eval") && cfg.enableLdbOnEval {
		cfg.evalLdb = true
		cfg.output = outputRaw
	}

	for repeat < 0 || func() bool { r := repeat > 0; repeat--; return r }() {
		c.ctx.AppendCommand(argv...)

		if cfg.monitorMode {
			for {
				if !c.cliReadReply(rawOutput) {
					c.cliPrintContextError()
					c.exit(1)
				}
				c.fflush()
				if cfg.lastCmdType == hiredis.Error {
					cfg.monitorMode = false
				}
				if !cfg.monitorMode {
					break
				}
			}
			return true
		}

		numExpectedPubsubPush := 0
		if isSubscribe || isUnsubscribe {
			numExpectedPubsubPush = 1
			if argc > 1 {
				numExpectedPubsubPush = argc - 1
			}
			c.ctx.Push = nil
		}

		if cfg.slaveMode {
			c.printf("Entering replica output mode...  (press Ctrl-C to quit)\n")
			c.slaveMode(false)
			cfg.slaveMode = false
			return false
		}

		for {
			if !c.cliReadReply(rawOutput) {
				return false
			}
			c.fflush()
			if cfg.pubsubMode || numExpectedPubsubPush > 0 {
				if c.isPubsubPush(cfg.lastReply) {
					if numExpectedPubsubPush > 0 && eqFold(cfg.lastReply.Element[0].Str, cstr(command)) {
						if isSubscribe && !cfg.pubsubMode {
							cfg.pubsubMode = true
							c.cliRefreshPrompt()
						}
						numExpectedPubsubPush--
						if numExpectedPubsubPush > 0 {
							continue
						}
					} else {
						continue
					}
				} else if cfg.lastReply.Type == hiredis.Push {
					continue
				}
			}

			switch {
			case eqFold(command, "select") && argc == 2 && cfg.lastCmdType != hiredis.Error:
				cfg.dbnum = atoi(argv[1])
				cfg.connInfo.inputDbnum = cfg.dbnum
				c.cliRefreshPrompt()
			case eqFold(command, "auth") && (argc == 2 || argc == 3):
				c.cliSelect()
			case eqFold(command, "multi") && argc == 1 && cfg.lastCmdType != hiredis.Error:
				cfg.inMulti = true
				cfg.preMultiDbnum = cfg.dbnum
				c.cliRefreshPrompt()
			case eqFold(command, "exec") && argc == 1 && cfg.inMulti:
				cfg.inMulti = false
				if cfg.lastCmdType == hiredis.Error || cfg.lastCmdType == hiredis.Nil {
					cfg.dbnum = cfg.preMultiDbnum
					cfg.connInfo.inputDbnum = cfg.dbnum
				}
				c.cliRefreshPrompt()
			case eqFold(command, "discard") && argc == 1 && cfg.lastCmdType != hiredis.Error:
				cfg.inMulti = false
				cfg.dbnum = cfg.preMultiDbnum
				cfg.connInfo.inputDbnum = cfg.dbnum
				c.cliRefreshPrompt()
			case eqFold(command, "reset") && argc == 1 && cfg.lastCmdType != hiredis.Error:
				cfg.inMulti = false
				cfg.dbnum = 0
				cfg.connInfo.inputDbnum = 0
				cfg.currentResp3 = false
				if cfg.pubsubMode && cfg.pushOutput {
					c.ctx.Push = c.cliPushHandler
				}
				cfg.pubsubMode = false
				c.cliRefreshPrompt()
			case eqFold(command, "hello"):
				if cfg.lastCmdType == hiredis.Map {
					cfg.currentResp3 = true
				} else if cfg.lastCmdType == hiredis.Array {
					cfg.currentResp3 = false
				}
			case (isSubscribe || isUnsubscribe) && !cfg.pubsubMode:
				if cfg.pushOutput {
					c.ctx.Push = c.cliPushHandler
				}
			}
			break
		}
		if cfg.clusterReissueCommand {
			break
		}
		if cfg.interval != 0 {
			time.Sleep(time.Duration(cfg.interval) * time.Microsecond)
		}
		c.fflush()
	}
	return true
}

// issueCommandRepeat runs a command typed or given on the command line.
func (c *CLI) issueCommandRepeat(argv []string, repeat int64) bool {
	cfg := &c.cfg
	if !cfg.evalLdb && (eqFold(argv[0], "help") || eqFold(argv[0], "?")) {
		c.cliOutputHelp(argv[1:])
		return true
	}
	for {
		if cfg.clusterReissueCommand || c.ctx == nil || c.ctx.Err == hiredis.ErrIO || c.ctx.Err == hiredis.ErrEOF {
			if !c.cliConnect(ccForce) {
				c.cliPrintContextError()
				cfg.clusterReissueCommand = false
				return false
			}
		}
		cfg.clusterReissueCommand = false
		if cfg.clusterSendAsking {
			if !c.cliSendAsking() {
				c.cliPrintContextError()
				return false
			}
		}
		if !c.cliSendCommand(argv, repeat) {
			c.cliPrintContextError()
			if c.ctx != nil {
				c.ctx.Free()
			}
			c.ctx = nil
			return false
		}
		if cfg.clusterMode && cfg.clusterReissueCommand {
			continue
		}
		break
	}
	return true
}

func (c *CLI) issueCommand(argv []string) bool {
	return c.issueCommandRepeat(argv, c.cfg.repeat)
}

// readArgFromStdin reads all of stdin, for -x and -X.
func (c *CLI) readArgFromStdin() string {
	var b []byte
	buf := make([]byte, 1024)
	for {
		n, err := c.stdin.Read(buf)
		b = append(b, buf[:n]...)
		if err == io.EOF || (n == 0 && err == nil) {
			break
		}
		if err != nil {
			c.eprintf("Reading from standard input: %s\n", libc.Strerror(err))
			c.exit(1)
		}
	}
	return string(b)
}

// getSdsArrayFromArgv is getSdsArrayFromArgv: the arguments as they are, or
// unquoted for --quoted-input.
func getSdsArrayFromArgv(argv []string, quoted bool) ([]string, bool) {
	res := make([]string, len(argv))
	for i, a := range argv {
		if quoted {
			u, ok := sds.Unquote(a)
			if !ok {
				return nil, false
			}
			res[i] = u
		} else {
			res[i] = a
		}
	}
	return res, true
}

// noninteractive runs the command given on the command line.
func (c *CLI) noninteractive(argv []string) int {
	cfg := &c.cfg
	args, ok := getSdsArrayFromArgv(argv, cfg.quotedInput)
	if !ok {
		c.printf("Invalid quoted string\n")
		return 1
	}
	if cfg.stdinLastarg {
		args = append(args, c.readArgFromStdin())
	} else if cfg.stdinTagArg {
		match := false
		for i := range args {
			if cfg.stdinTagName != args[i] {
				continue
			}
			match = true
			args[i] = c.readArgFromStdin()
			break
		}
		if !match {
			c.eprintf("Using -X option but stdin tag not match.\n")
			return 1
		}
	}
	ok = c.issueCommand(args)
	for cfg.pubsubMode {
		if !c.cliReadReply(false) {
			c.cliPrintContextError()
			c.exit(1)
		}
		c.fflush()
	}
	if ok {
		return 0
	}
	return 1
}
