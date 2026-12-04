package cli

import (
	"bufio"
	"net"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
	"github.com/xiongnemo/redis-cli-go/internal/libc"
	"github.com/xiongnemo/redis-cli-go/internal/linenoise"
	"github.com/xiongnemo/redis-cli-go/internal/term"
)

// sigState is what the SIGINT handler needs, shared with the main
// goroutine under its lock.
type sigState struct {
	mu       sync.Mutex
	conn     net.Conn
	blocking bool // monitor or pub/sub mode
	aborted  bool
	handler  func() bool // a mode's own handler; true when handled
}

// syncSignal tells the SIGINT handler the current connection and mode.
func (c *CLI) syncSignal() {
	c.sig.mu.Lock()
	c.sig.conn = nil
	if c.ctx != nil {
		c.sig.conn = c.ctx.Conn()
	}
	c.sig.blocking = c.cfg.monitorMode || c.cfg.pubsubMode
	c.sig.mu.Unlock()
}

// takeAborted is config.blocking_state_aborted, read and cleared.
func (c *CLI) takeAborted() bool {
	c.sig.mu.Lock()
	defer c.sig.mu.Unlock()
	a := c.sig.aborted
	c.sig.aborted = false
	return a
}

func (c *CLI) peekAborted() bool {
	c.sig.mu.Lock()
	defer c.sig.mu.Unlock()
	return c.sig.aborted
}

// sigIntHandler is the interactive mode's SIGINT handler: in monitor or
// pub/sub mode it drops the connection, so the blocked read ends;
// otherwise it exits.
func (c *CLI) sigIntHandler() {
	c.sig.mu.Lock()
	if c.sig.blocking && c.sig.conn != nil {
		c.sig.conn.Close()
		c.sig.aborted = true
		c.sig.mu.Unlock()
		return
	}
	c.sig.mu.Unlock()
	c.osExit(1)
}

// osExit is exit() from outside the main goroutine.
func (c *CLI) osExit(code int) {
	c.exitMu.Lock()
	c.finish()
	os.Exit(code)
}

// installSigInt makes SIGINT call handler, as signal(SIGINT, handler).
func (c *CLI) installSigInt(handler func()) {
	if c.sigCh == nil {
		c.sigCh = make(chan os.Signal, 1)
		signal.Notify(c.sigCh, os.Interrupt)
		go func() {
			for range c.sigCh {
				c.sigMu.Lock()
				h := c.sigHandler
				c.sigMu.Unlock()
				h()
			}
		}()
	}
	c.sigMu.Lock()
	c.sigHandler = handler
	c.sigMu.Unlock()
}

func lookupEnv(name string) (string, bool) { return os.LookupEnv(name) }

// home is $HOME as getenv reads it; on Windows, %USERPROFILE%.
func (c *CLI) home() (string, bool) {
	if runtime.GOOS == "windows" {
		return c.env("USERPROFILE")
	}
	return c.env("HOME")
}

// Main runs redis-cli: name is what it calls itself, argv0 is argv[0] and
// args are the rest. It returns the exit status.
func Main(name, argv0 string, args []string) (code int) {
	c := &CLI{name: name, getenv: lookupEnv, stdin: os.Stdin, hints: true}
	c.stdinTTY = term.IsTerminal(os.Stdin.Fd())
	c.stdoutTTY = term.IsTerminal(os.Stdout.Fd())
	if c.stdoutTTY {
		term.EnableVT(os.Stdout.Fd())
	}
	c.stdout = newCfile(os.Stdout, c.stdoutTTY, false)
	c.stderr = newCfile(os.Stderr, false, true)
	c.stdinBuf = bufio.NewReaderSize(os.Stdin, 4096)
	c.ln = linenoise.New(c.stdout, c.stderr, c.stdinBuf, c.getenv)

	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(exitCode); ok {
				c.exitMu.Lock()
				c.finish()
				code = int(e)
				return
			}
			panic(r)
		}
		c.exitMu.Lock()
		c.finish()
	}()
	return c.main(append([]string{argv0}, args...))
}

func (c *CLI) main(argv []string) int {
	cfg := &c.cfg
	cfg.connInfo.hostip = "127.0.0.1"
	cfg.connInfo.hostport = 6379
	cfg.repeat = 1
	cfg.count = 10
	cfg.pipeTimeout = defaultPipeTimeout
	cfg.lastCmdType = -1
	cfg.cmc.timeout = clusterManagerMigrateTimeout
	cfg.cmc.pipeline = clusterManagerMigratePipeline
	cfg.cmc.threshold = clusterManagerRebalanceThreshold
	cfg.topSizes = 10
	cfg.vsetRecallCount = 100
	cfg.vsetRecallEF = 500
	cfg.vsetRecallEle = 1

	_, faketty := c.env("FAKETTY")
	if !c.stdoutTTY && !faketty {
		cfg.output = outputRaw
		cfg.pushOutput = false
	} else {
		cfg.output = outputStandard
		cfg.pushOutput = true
	}
	cfg.mbDelim = "\n"
	cfg.cmdDelim = "\n"

	firstarg := c.parseOptions(argv)
	args := argv[firstarg:]

	c.parseEnv()

	if cfg.askpass {
		auth, ok := c.askPassword("Please input password: ")
		if ok {
			cfg.connInfo.auth = &auth
		} else {
			cfg.connInfo.auth = nil
		}
	}
	if cfg.cmc.fromAskpass {
		p, ok := c.askPassword("Please input import source node password: ")
		if ok {
			cfg.cmc.fromPass = &p
		} else {
			cfg.cmc.fromPass = nil
		}
	}

	if c.clusterManagerMode() {
		proc := c.validateClusterManagerCommand()
		if proc == nil {
			c.exit(1)
		}
		c.clusterManagerModeRun(proc)
	}

	if cfg.latencyMode {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.latencyMode()
	}
	if cfg.latencyDistMode {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.latencyDistMode()
	}
	if cfg.vsetRecallKey != nil {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.vsetRecallMode()
	}
	if cfg.slaveMode {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.sendCapa()
		c.sendReplconf("rdb-filter-only", "")
		c.slaveMode(true)
	}
	if cfg.getrdbMode || cfg.getFunctionsRdbMode {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.sendCapa()
		c.sendRdbOnly()
		if cfg.getFunctionsRdbMode && !c.sendReplconf("rdb-filter-only", "functions") {
			c.eprintf("Failed requesting functions only RDB from server, aborting\n")
			c.exit(1)
		}
		c.getRDB(nil)
	}
	if cfg.pipeMode {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.pipeMode()
	}
	if cfg.bigkeys {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.findBigKeys(false, 0)
	}
	if cfg.memkeys {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.findBigKeys(true, cfg.memkeysSamples)
	}
	if cfg.keystats {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.keyStats(cfg.keystatsSamples, cfg.cursor, cfg.topSizes)
	}
	if cfg.hotkeys {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.findHotKeys()
	}
	if cfg.statMode {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		if cfg.interval == 0 {
			cfg.interval = 1000000
		}
		c.statMode()
	}
	if cfg.scanMode {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.scanMode()
	}
	if cfg.lruTestMode {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		c.lruTestMode()
	}
	if cfg.intrinsicLatencyMode {
		c.intrinsicLatencyMode()
	}
	if cfg.testHint != nil {
		c.testHint(*cfg.testHint)
	}
	if cfg.testHintFile != nil {
		c.testHintSuite(*cfg.testHintFile)
	}

	if len(args) == 0 && cfg.eval == nil {
		ignoreSigpipe()
		c.installSigInt(c.sigIntHandler)
		c.cliConnect(0)
		c.repl()
	}

	if cfg.eval != nil {
		if !c.cliConnect(0) {
			c.exit(1)
		}
		return c.evalMode(args)
	}
	c.cliConnect(ccQuiet)
	return c.noninteractive(args)
}

// askPassword reads a password with linenoise in mask mode.
func (c *CLI) askPassword(msg string) (string, bool) {
	c.ln.MaskMode = true
	s, ok := c.ln.Line(msg)
	c.ln.MaskMode = false
	return s, ok
}

// testHint prints the hint for input, for redis-cli's own tests.
func (c *CLI) testHint(input string) {
	c.cliInitHelp()
	hint, ok := c.getHintForInput(input)
	if !ok {
		// printf("%s\n", NULL) is puts(NULL) once compiled: a crash.
		libc.DieOfSignal(syscall.SIGSEGV)
	}
	c.printf("%s\n", hint)
	c.exit(0)
}

var _ = hiredis.Nil
