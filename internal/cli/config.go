// Package cli is redis-cli: its options, its modes and its interactive
// prompt, ported from Redis 7.2's redis-cli.c (BSD-3-Clause, see
// THIRD_PARTY_NOTICES.md) and brought to what Redis 8.12.0's does, which
// is learnt by running it (AGENTS.md, "Licensing").
package cli

import (
	"bufio"
	"math/rand"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
	"github.com/xiongnemo/redis-cli-go/internal/linenoise"
	"github.com/xiongnemo/redis-cli-go/internal/term"
)

type atomicBool = atomic.Bool

// Output modes.
const (
	outputStandard = iota
	outputRaw
	outputCSV
	outputJSON
	outputQuotedJSON
)

const (
	keepaliveInterval  = 15 // seconds
	defaultPipeTimeout = 30 // seconds
	histfileEnv        = "REDISCLI_HISTFILE"
	histfileDefault    = ".rediscli_history"
	rcfileEnv          = "REDISCLI_RCFILE"
	rcfileDefault      = ".redisclirc"
	authEnv            = "REDISCLI_AUTH"
	clusterYesEnv      = "REDISCLI_CLUSTER_YES"
)

// connInfo is cliConnInfo.
type connInfo struct {
	hostip     string
	hostport   int
	inputDbnum int
	auth       *string
	user       *string
}

// sslConfig is cliSSLconfig.
type sslConfig struct {
	sni              string
	cacert           string
	cacertdir        string
	skipCertVerify   bool
	noVerifyHostname bool
	expectedPeerName string
	cert             string
	key              string
	ciphers          string
	ciphersuites     string
	groups           string
}

// clusterManagerCommand is the --cluster command and its options.
type clusterManagerCommand struct {
	name         string
	argv         []string
	stdinArg     *string
	flags        int
	replicas     int
	from         string
	to           string
	weight       []string
	masterID     string
	slots        int
	timeout      int
	pipeline     int
	threshold    float64
	backupDir    string
	fromUser     string
	fromPass     *string
	fromAskpass  bool
	hasName      bool
	argvAssigned bool
}

type config struct {
	connInfo       connInfo
	hostsocket     *string
	tls            bool
	ssl            sslConfig
	connectTimeout time.Duration
	preferIPv4     bool
	preferIPv6     bool
	clientName     *string

	repeat                   int64
	interval                 int64 // microseconds
	dbnum                    int
	interactive              bool
	shutdown                 bool
	monitorMode              bool
	pubsubMode               bool
	blockingStateAborted     bool
	latencyMode              bool
	latencyDistMode          bool
	latencyHistory           bool
	latencyPercentiles       []float64
	latencyPercentileText    []string
	lruTestMode              bool
	lruTestSampleSize        int64
	clusterMode              bool
	clusterReissueCommand    bool
	clusterSendAsking        bool
	slaveMode                bool
	pipeMode                 bool
	pipeTimeout              int
	getrdbMode               bool
	getFunctionsRdbMode      bool
	statMode                 bool
	scanMode                 bool
	count                    int
	intrinsicLatencyMode     bool
	intrinsicLatencyDuration int
	pattern                  *string
	rdbFilename              string
	bigkeys                  bool
	memkeys                  bool
	memkeysSamples           uint
	keystats                 bool
	keystatsSamples          uint
	cursor                   uint64
	topSizes                 int
	hotkeys                  bool
	vsetRecallKey            *string
	vsetRecallCount          int
	vsetRecallEF             int
	vsetRecallEle            int
	stdinLastarg             bool
	stdinTagArg              bool
	stdinTagName             string
	askpass                  bool
	quotedInput              bool
	output                   int
	pushOutput               bool
	mbDelim                  string
	cmdDelim                 string
	prompt                   string
	eval                     *string
	evalLdb                  bool
	evalLdbSync              bool
	evalLdbEnd               bool
	enableLdbOnEval          bool
	lastCmdType              hiredis.ReplyType
	lastReply                *hiredis.Reply
	verbose                  bool
	setErrcode               bool
	cmc                      clusterManagerCommand
	noAuthWarning            bool
	resp2                    bool
	resp3                    int // 1: -3, 2: implied by --json
	currentResp3             bool
	inMulti                  bool
	preMultiDbnum            int
	serverVersion            *string
	testHint                 *string
	testHintFile             *string
	mono                     bool
}

// CLI is one run of the program.
type CLI struct {
	name      string // what it calls itself
	cfg       config
	hints     bool // pref.hints
	ctx       *hiredis.Context
	stdout    *cfile
	stderr    *cfile
	stdin     *os.File
	stdinBuf  *bufio.Reader // stdio's stdin, for fgetc and fgets
	stdinTTY  bool
	stdoutTTY bool
	getenv    func(string) (string, bool)
	ln        *linenoise.Editor

	help       []helpEntry
	helpLoaded bool
	exitHooks  []func()
	exitMu     sync.Mutex

	origTermios *term.State

	sig        sigState
	sigCh      chan os.Signal
	sigMu      sync.Mutex
	sigHandler func()

	forceCancelLoop atomicBool

	clusterState *clusterManagerState
	random       *rand.Rand
}

// rng is the C library's rand(), seeded once.
func (c *CLI) rng() *rand.Rand {
	if c.random == nil {
		c.random = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	return c.random
}

// exitCode is panicked by exit and recovered by Main.
type exitCode int

// exit is C's exit(): what is buffered for stdout is written first.
func (c *CLI) exit(code int) {
	panic(exitCode(code))
}

func (c *CLI) finish() {
	for i := len(c.exitHooks) - 1; i >= 0; i-- {
		c.exitHooks[i]()
	}
	c.exitHooks = nil
	c.stdout.Flush()
}

func (c *CLI) env(name string) (string, bool) { return c.getenv(name) }

func (c *CLI) printf(format string, a ...any)  { c.stdout.printf(format, a...) }
func (c *CLI) eprintf(format string, a ...any) { c.stderr.printf(format, a...) }
func (c *CLI) fflush()                         { c.stdout.Flush() }
