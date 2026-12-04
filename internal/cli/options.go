package cli

import (
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/sds"
)

// Cluster manager command flags.
const (
	cmdFlagFix                       = 1 << 0
	cmdFlagSlave                     = 1 << 1
	cmdFlagYes                       = 1 << 2
	cmdFlagAutoweights               = 1 << 3
	cmdFlagEmptymaster               = 1 << 4
	cmdFlagSimulate                  = 1 << 5
	cmdFlagReplace                   = 1 << 6
	cmdFlagCopy                      = 1 << 7
	cmdFlagColor                     = 1 << 8
	cmdFlagCheckOwners               = 1 << 9
	cmdFlagFixWithUnreachableMasters = 1 << 10
	cmdFlagMastersOnly               = 1 << 11
	cmdFlagSlavesOnly                = 1 << 12
)

func strp(s string) *string { return &s }

func (c *CLI) clusterManagerMode() bool { return c.cfg.cmc.hasName }

// conversionError is the message for an option whose number does not read.
func (c *CLI) conversionError(opt string) {
	c.eprintf("%s conversion error.\n", opt)
	c.exit(1)
}

// optionNumber reads an option's number as strtoll does, refusing anything
// after it (but not an empty string, nor an overflow) and a negative.
func (c *CLI) optionNumber(s, opt, negative string) int64 {
	v, used, _ := strtoll(s)
	if used != len(s) {
		c.conversionError(opt)
	}
	if v < 0 {
		c.eprintf("%s %s.\n", opt, negative)
		c.exit(1)
	}
	return v
}

// parseOptions is parseOptions: argv[0] is the program, and the index of
// the first argument that is not an option is returned.
func (c *CLI) parseOptions(argv []string) int {
	cfg := &c.cfg
	argc := len(argv)
	i := 1
	for ; i < argc; i++ {
		lastarg := i == argc-1
		a := argv[i]
		switch {
		case a == "-h" && !lastarg:
			i++
			cfg.connInfo.hostip = argv[i]
		case a == "-h" && lastarg:
			c.usage(0)
		case a == "--help":
			c.usage(0)
		case a == "-x":
			cfg.stdinLastarg = true
		case a == "-X" && !lastarg:
			cfg.stdinTagArg = true
			i++
			cfg.stdinTagName = argv[i]
		case a == "-p" && !lastarg:
			i++
			cfg.connInfo.hostport = atoi(argv[i])
			if cfg.connInfo.hostport < 0 || cfg.connInfo.hostport > 65535 {
				c.eprintf("Invalid server port.\n")
				c.exit(1)
			}
		case a == "-t" && !lastarg:
			i++
			v, used := strtod(argv[i])
			if used == 0 || used != len(argv[i]) || v < 0 || v != v {
				c.eprintf("Invalid connection timeout for -t.\n")
				c.exit(1)
			}
			if ns := v * float64(time.Second); ns < float64(1<<62) {
				cfg.connectTimeout = time.Duration(ns)
				if cfg.connectTimeout == 0 && v > 0 {
					cfg.connectTimeout = time.Millisecond
				}
			} else {
				// Beyond what a timeval holds: no limit, in effect.
				cfg.connectTimeout = 0
			}
		case a == "-s" && !lastarg:
			i++
			cfg.hostsocket = strp(argv[i])
		case a == "-r" && !lastarg:
			i++
			cfg.repeat = atoll(argv[i])
		case a == "-i" && !lastarg:
			i++
			cfg.interval = int64(atof(argv[i]) * 1000000)
		case a == "-n" && !lastarg:
			i++
			cfg.connInfo.inputDbnum = atoi(argv[i])
		case a == "--name" && !lastarg:
			i++
			cfg.clientName = strp(argv[i])
		case a == "--no-auth-warning":
			cfg.noAuthWarning = true
		case a == "--askpass":
			cfg.askpass = true
		case (a == "-a" || a == "--pass") && !lastarg:
			i++
			cfg.connInfo.auth = strp(argv[i])
		case a == "--user" && !lastarg:
			i++
			cfg.connInfo.user = strp(argv[i])
		case a == "-u" && !lastarg:
			i++
			c.parseRedisURI(argv[i])
			if cfg.connInfo.hostport < 0 || cfg.connInfo.hostport > 65535 {
				c.eprintf("Invalid server port.\n")
				c.exit(1)
			}
		case a == "--raw":
			cfg.output = outputRaw
		case a == "--no-raw":
			cfg.output = outputStandard
		case a == "--quoted-input":
			cfg.quotedInput = true
		case a == "--csv":
			cfg.output = outputCSV
		case a == "--json":
			if cfg.resp3 == 0 {
				cfg.resp3 = 2
			}
			cfg.output = outputJSON
		case a == "--quoted-json":
			if cfg.resp3 == 0 {
				cfg.resp3 = 2
			}
			cfg.output = outputQuotedJSON
		case a == "--latency":
			cfg.latencyMode = true
		case a == "--latency-dist":
			cfg.latencyDistMode = true
		case a == "--mono":
			cfg.mono = true
		case a == "--latency-history":
			cfg.latencyMode = true
			cfg.latencyHistory = true
		case a == "--latency-percentiles" && !lastarg:
			i++
			c.parsePercentiles(argv[i])
			cfg.latencyMode = true
		case a == "--lru-test" && !lastarg:
			cfg.lruTestMode = true
			i++
			cfg.lruTestSampleSize = atoll(argv[i])
		case a == "--slave", a == "--replica":
			cfg.slaveMode = true
		case a == "--stat":
			cfg.statMode = true
		case a == "--scan":
			cfg.scanMode = true
		case a == "--pattern" && !lastarg:
			i++
			cfg.pattern = strp(argv[i])
		case a == "--count" && !lastarg:
			i++
			cfg.count = atoi(argv[i])
		case a == "--quoted-pattern" && !lastarg:
			i++
			p, ok := sds.Unquote(argv[i])
			if !ok {
				c.eprintf("Invalid quoted string specified for --quoted-pattern.\n")
				c.exit(1)
			}
			cfg.pattern = &p
		case a == "--intrinsic-latency" && !lastarg:
			cfg.intrinsicLatencyMode = true
			i++
			cfg.intrinsicLatencyDuration = atoi(argv[i])
		case a == "--rdb" && !lastarg:
			cfg.getrdbMode = true
			i++
			cfg.rdbFilename = argv[i]
		case a == "--functions-rdb" && !lastarg:
			cfg.getFunctionsRdbMode = true
			i++
			cfg.rdbFilename = argv[i]
		case a == "--pipe":
			cfg.pipeMode = true
		case a == "--pipe-timeout" && !lastarg:
			i++
			cfg.pipeTimeout = atoi(argv[i])
		case a == "--bigkeys":
			cfg.bigkeys = true
		case a == "--memkeys":
			cfg.memkeys = true
			cfg.memkeysSamples = 0
		case a == "--memkeys-samples" && !lastarg:
			cfg.memkeys = true
			i++
			cfg.memkeysSamples = uint(c.optionNumber(argv[i], "--memkeys-samples", "value should be positive"))
		case a == "--keystats":
			cfg.keystats = true
		case a == "--keystats-samples" && !lastarg:
			cfg.keystats = true
			i++
			cfg.keystatsSamples = uint(c.optionNumber(argv[i], "--keystats-samples", "value should be positive"))
		case a == "--cursor" && !lastarg:
			i++
			cfg.cursor = uint64(c.optionNumber(argv[i], "--cursor", "should be followed by a positive integer"))
		case a == "--top" && !lastarg:
			i++
			cfg.topSizes = int(c.optionNumber(argv[i], "--top", "should be followed by a positive integer"))
		case a == "--hotkeys":
			cfg.hotkeys = true
		case a == "--vset-recall" && !lastarg:
			i++
			cfg.vsetRecallKey = strp(argv[i])
		case a == "--vset-recall-count" && !lastarg:
			i++
			cfg.vsetRecallCount = atoi(argv[i])
		case a == "--vset-recall-ef" && !lastarg:
			i++
			cfg.vsetRecallEF = atoi(argv[i])
		case a == "--vset-recall-ele" && !lastarg:
			i++
			cfg.vsetRecallEle = atoi(argv[i])
		case a == "--eval" && !lastarg:
			i++
			cfg.eval = strp(argv[i])
		case a == "--ldb":
			cfg.evalLdb = true
			cfg.output = outputRaw
		case a == "--ldb-sync-mode":
			cfg.evalLdb = true
			cfg.evalLdbSync = true
			cfg.output = outputRaw
		case a == "-c":
			cfg.clusterMode = true
		case a == "-d" && !lastarg:
			i++
			cfg.mbDelim = argv[i]
		case a == "-D" && !lastarg:
			i++
			cfg.cmdDelim = argv[i]
		case a == "-e":
			cfg.setErrcode = true
		case a == "--verbose":
			cfg.verbose = true
		case a == "-4":
			cfg.preferIPv4 = true
		case a == "-6":
			cfg.preferIPv6 = true
		case a == "--cluster" && !lastarg:
			if c.clusterManagerMode() {
				c.usage(1)
			}
			i++
			cmd := argv[i]
			j := i
			for j < argc && !strings.HasPrefix(argv[j], "-") {
				j++
			}
			if j > i {
				j--
			}
			if err := c.createClusterManagerCommand(cmd, argv[i+1:j+1]); err != 0 {
				c.exit(err)
			}
			i = j
		case a == "--cluster" && lastarg:
			c.usage(1)
		case a == "--cluster-only-masters":
			cfg.cmc.flags |= cmdFlagMastersOnly
		case a == "--cluster-only-replicas":
			cfg.cmc.flags |= cmdFlagSlavesOnly
		case a == "--cluster-replicas" && !lastarg:
			i++
			cfg.cmc.replicas = atoi(argv[i])
		case a == "--cluster-master-id" && !lastarg:
			i++
			cfg.cmc.masterID = argv[i]
		case a == "--cluster-from" && !lastarg:
			i++
			cfg.cmc.from = argv[i]
		case a == "--cluster-to" && !lastarg:
			i++
			cfg.cmc.to = argv[i]
		case a == "--cluster-from-user" && !lastarg:
			i++
			cfg.cmc.fromUser = argv[i]
		case a == "--cluster-from-pass" && !lastarg:
			i++
			cfg.cmc.fromPass = strp(argv[i])
		case a == "--cluster-from-askpass":
			cfg.cmc.fromAskpass = true
		case a == "--cluster-weight" && !lastarg:
			if cfg.cmc.weight != nil {
				c.eprintf("WARNING: you cannot use --cluster-weight more than once.\n" +
					"You can set more weights by adding them as a space-separated list, ie:\n" +
					"--cluster-weight n1=w n2=w\n")
				c.exit(1)
			}
			widx := i + 1
			var weight []string
			for ; widx < argc; widx++ {
				if strings.HasPrefix(argv[widx], "--") {
					break
				}
				if !strings.Contains(argv[widx], "=") {
					break
				}
				weight = append(weight, argv[widx])
			}
			if len(weight) > 0 {
				cfg.cmc.weight = weight
				i += len(weight)
			}
		case a == "--cluster-slots" && !lastarg:
			i++
			cfg.cmc.slots = atoi(argv[i])
		case a == "--cluster-timeout" && !lastarg:
			i++
			cfg.cmc.timeout = atoi(argv[i])
		case a == "--cluster-pipeline" && !lastarg:
			i++
			cfg.cmc.pipeline = atoi(argv[i])
		case a == "--cluster-threshold" && !lastarg:
			i++
			cfg.cmc.threshold = float64(float32(atof(argv[i])))
		case a == "--cluster-yes":
			cfg.cmc.flags |= cmdFlagYes
		case a == "--cluster-simulate":
			cfg.cmc.flags |= cmdFlagSimulate
		case a == "--cluster-replace":
			cfg.cmc.flags |= cmdFlagReplace
		case a == "--cluster-copy":
			cfg.cmc.flags |= cmdFlagCopy
		case a == "--cluster-slave":
			cfg.cmc.flags |= cmdFlagSlave
		case a == "--cluster-use-empty-masters":
			cfg.cmc.flags |= cmdFlagEmptymaster
		case a == "--cluster-search-multiple-owners":
			cfg.cmc.flags |= cmdFlagCheckOwners
		case a == "--cluster-fix-with-unreachable-masters":
			cfg.cmc.flags |= cmdFlagFixWithUnreachableMasters
		case a == "--test_hint" && !lastarg:
			i++
			cfg.testHint = strp(argv[i])
		case a == "--test_hint_file" && !lastarg:
			i++
			cfg.testHintFile = strp(argv[i])
		case a == "--tls":
			cfg.tls = true
		case a == "--sni" && !lastarg:
			i++
			cfg.ssl.sni = argv[i]
		case a == "--cacertdir" && !lastarg:
			i++
			cfg.ssl.cacertdir = argv[i]
		case a == "--cacert" && !lastarg:
			i++
			cfg.ssl.cacert = argv[i]
		case a == "--cert" && !lastarg:
			i++
			cfg.ssl.cert = argv[i]
		case a == "--key" && !lastarg:
			i++
			cfg.ssl.key = argv[i]
		case a == "--tls-ciphers" && !lastarg:
			i++
			cfg.ssl.ciphers = argv[i]
		case a == "--insecure":
			cfg.ssl.skipCertVerify = true
		case a == "--no-verify-hostname":
			cfg.ssl.noVerifyHostname = true
		case a == "--tls-expected-peer-name" && !lastarg:
			i++
			cfg.ssl.expectedPeerName = argv[i]
		case a == "--tls-ciphersuites" && !lastarg:
			i++
			cfg.ssl.ciphersuites = argv[i]
		case a == "--tls-groups" && !lastarg:
			i++
			cfg.ssl.groups = argv[i]
		case a == "-v" || a == "--version":
			c.printf("%s\n", c.versionLine())
			c.exit(0)
		case a == "-2":
			cfg.resp2 = true
		case a == "-3":
			cfg.resp3 = 1
		case a == "--show-pushes" && !lastarg:
			i++
			argval := argv[i]
			switch {
			case len(argval) > 0 && (argval[0] == 'n' || argval[0] == 'N'):
				cfg.pushOutput = false
			case len(argval) > 0 && (argval[0] == 'y' || argval[0] == 'Y'):
				cfg.pushOutput = true
			default:
				c.eprintf("Unknown --show-pushes value '%s' (valid: '[y]es', '[n]o')\n", argval)
			}
		case c.clusterManagerMode() && !strings.HasPrefix(a, "-"):
			if !cfg.cmc.argvAssigned && len(cfg.cmc.argv) == 0 {
				j := i + 1
				for j < argc && !strings.HasPrefix(argv[j], "-") {
					j++
				}
				cfg.cmc.argv = argv[i:j]
				cfg.cmc.argvAssigned = true
				if j-i > 1 {
					i = j - 1
				}
			}
		default:
			if strings.HasPrefix(a, "-") {
				c.eprintf("Unrecognized option or bad number of args for: '%s'\n", a)
				c.exit(1)
			}
			// Likely the command name, stop here.
			return c.checkOptions(argv, i)
		}
	}
	return c.checkOptions(argv, i)
}

func (c *CLI) checkOptions(argv []string, i int) int {
	cfg := &c.cfg
	if cfg.hostsocket != nil && cfg.clusterMode {
		c.eprintf("Options -c and -s are mutually exclusive.\n")
		c.exit(1)
	}
	if cfg.resp2 && cfg.resp3 == 1 {
		c.eprintf("Options -2 and -3 are mutually exclusive.\n")
		c.exit(1)
	}
	if cfg.evalLdb && cfg.eval == nil {
		c.eprintf("Options --ldb and --ldb-sync-mode require --eval.\n")
		c.eprintf("Try %s --help for more information.\n", argv[0])
		c.exit(1)
	}
	if !cfg.noAuthWarning && cfg.connInfo.auth != nil {
		c.stderr.WriteString("Warning: Using a password with '-a' or '-u' option on the command line interface may not be safe.\n")
	}
	if cfg.getFunctionsRdbMode && cfg.getrdbMode {
		c.eprintf("Option --functions-rdb and --rdb are mutually exclusive.\n")
		c.exit(1)
	}
	if cfg.stdinLastarg && cfg.stdinTagArg {
		c.eprintf("Options -x and -X are mutually exclusive.\n")
		c.exit(1)
	}
	if cfg.preferIPv4 && cfg.preferIPv6 {
		c.eprintf("Options -4 and -6 are mutually exclusive.\n")
		c.exit(1)
	}
	return i
}

// parsePercentiles reads --latency-percentiles' list.
func (c *CLI) parsePercentiles(list string) {
	if list == "" {
		c.eprintf("Invalid --latency-percentiles list.\n")
		c.exit(1)
	}
	var ps []float64
	var texts []string
	for _, p := range strings.Split(list, ",") {
		v, used := strtod(p)
		if used == 0 || used != len(p) || v != v || v < 0 || v > 100 {
			c.eprintf("Invalid percentile '%s' in --latency-percentiles (must be a number between 0 and 100).\n", p)
			c.exit(1)
		}
		ps = append(ps, v)
		texts = append(texts, p)
	}
	c.cfg.latencyPercentiles = ps
	c.cfg.latencyPercentileText = texts
}

// parseEnv is parseEnv: REDISCLI_AUTH, unless -a gave a password, and
// REDISCLI_CLUSTER_YES.
func (c *CLI) parseEnv() {
	if auth, ok := c.env(authEnv); ok && c.cfg.connInfo.auth == nil {
		c.cfg.connInfo.auth = &auth
	}
	if yes, ok := c.env(clusterYesEnv); ok && yes == "1" {
		c.cfg.cmc.flags |= cmdFlagYes
	}
}

// createClusterManagerCommand is createClusterManagerCommand.
func (c *CLI) createClusterManagerCommand(name string, argv []string) int {
	cmd := &c.cfg.cmc
	cmd.name = name
	cmd.hasName = true
	cmd.argv = append([]string(nil), argv...)
	cmd.argvAssigned = len(argv) > 0
	if c.isColorTerm() {
		cmd.flags |= cmdFlagColor
	}
	if c.cfg.stdinLastarg {
		arg := c.readArgFromStdin()
		cmd.stdinArg = &arg
		cmd.argv = append(cmd.argv, arg)
		cmd.argvAssigned = true
	} else if c.cfg.stdinTagArg {
		arg := c.readArgFromStdin()
		cmd.stdinArg = &arg
		match := false
		for i := range argv {
			if argv[i] != c.cfg.stdinTagName {
				continue
			}
			match = true
			cmd.argv[i] = arg
			break
		}
		if !match {
			c.eprintf("Using -X option but stdin tag not match.\n")
			return 1
		}
	}
	return 0
}

// isColorTerm is true when TERM names an xterm.
func (c *CLI) isColorTerm() bool {
	t, ok := c.env("TERM")
	return ok && strings.Contains(t, "xterm")
}
