package cli

import (
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
	"github.com/xiongnemo/redis-cli-go/internal/sds"
)

func ustime() int64 { return time.Now().UnixMicro() }
func mstime() int64 { return time.Now().UnixMilli() }

func usleep(us int64) {
	if us > 0 {
		time.Sleep(time.Duration(us) * time.Microsecond)
	}
}

// longStatLoopModeStop is the SIGINT handler of the scanning modes: the
// loop stops after the current step.
func (c *CLI) longStatLoopModeStop() { c.forceCancelLoop.Store(true) }

// reconnectingRedisCommand sends a command, reconnecting (and saying so)
// for as long as the connection is lost.
func (c *CLI) reconnectingRedisCommand(argv ...string) *hiredis.Reply {
	var reply *hiredis.Reply
	tries := 0
	ctx := c.ctx
	for reply == nil {
		for ctx.Err == hiredis.ErrIO || ctx.Err == hiredis.ErrEOF {
			c.printf("\r\x1b[0K")
			tries++
			c.printf("Reconnecting... %d\r", tries)
			c.fflush()
			ctx.Free()
			ctx = hiredis.ConnectTCP(c.cfg.connInfo.hostip, c.cfg.connInfo.hostport, c.connOptions())
			c.ctx = ctx
			if ctx.Err == 0 && c.cfg.tls {
				if errText, ok := c.cliSecureConnection(ctx); !ok && errText != "" {
					c.eprintf("TLS Error: %s\n", errText)
					c.exit(1)
				}
			}
			time.Sleep(time.Second)
		}
		reply = ctx.Command(argv...)
		if ctx.Err != 0 && ctx.Err != hiredis.ErrIO && ctx.Err != hiredis.ErrEOF {
			c.eprintf("Error: %s\n", ctx.Errstr)
			c.exit(1)
		} else if tries > 0 {
			c.printf("\r\x1b[0K")
		}
	}
	c.ctx = ctx
	return reply
}

// --- --scan, --bigkeys, --memkeys, --hotkeys ---

// sendScan is one SCAN, with MATCH and COUNT when there is a pattern.
func (c *CLI) sendScan(it *uint64) *hiredis.Reply {
	var reply *hiredis.Reply
	cur := strconv.FormatUint(*it, 10)
	if c.cfg.pattern != nil {
		reply = c.ctx.Command("SCAN", cur, "MATCH", *c.cfg.pattern, "COUNT", strconv.Itoa(c.cfg.count))
	} else {
		reply = c.ctx.Command("SCAN", cur, "COUNT", strconv.Itoa(c.cfg.count))
	}
	switch {
	case reply == nil:
		c.eprintf("\nI/O error\n")
		c.exit(1)
	case reply.Type == hiredis.Error:
		c.eprintf("SCAN error: %s\n", cstr(reply.Str))
		c.exit(1)
	case reply.Type != hiredis.Array:
		c.eprintf("Non ARRAY response from SCAN!\n")
		c.exit(1)
	case len(reply.Element) != 2:
		c.eprintf("Invalid element count from SCAN!\n")
		c.exit(1)
	}
	v, _, _ := strtoull(cstr(reply.Element[0].Str))
	*it = v
	return reply
}

func (c *CLI) getDbSize() int64 {
	reply := c.ctx.Command("DBSIZE")
	switch {
	case reply == nil:
		c.eprintf("\nI/O error\n")
		c.exit(1)
	case reply.Type == hiredis.Error:
		c.eprintf("Couldn't determine DBSIZE: %s\n", cstr(reply.Str))
		c.exit(1)
	case reply.Type != hiredis.Integer:
		c.eprintf("Non INTEGER response from DBSIZE!\n")
		c.exit(1)
	}
	return int64(int32(reply.Integer))
}

// scanMode is --scan: every key, one a line.
func (c *CLI) scanMode() {
	c.installSigInt(c.longStatLoopModeStop)
	var cur uint64
	for {
		reply := c.sendScan(&cur)
		for _, k := range reply.Element[1].Element {
			if c.cfg.output == outputStandard {
				c.printf("%s\n", sds.Repr(k.Str))
			} else {
				c.printf("%s\n", cstr(k.Str))
			}
		}
		if c.cfg.interval != 0 {
			usleep(c.cfg.interval)
		}
		if c.forceCancelLoop.Load() || cur == 0 {
			break
		}
	}
	c.exit(0)
}

type typeinfo struct {
	name       string
	sizecmd    string
	sizeunit   string
	biggest    uint64
	count      uint64
	totalsize  uint64
	biggestKey *string
}

// cfmt is printf with C's flags where Go's differ: Go pads "%05.2f" the
// same, so this is Sprintf.
func cfmt(format string, a ...any) string { return fmt.Sprintf(format, a...) }

func (c *CLI) getKeyTypes(types *rdict[*typeinfo], keys *hiredis.Reply) []*typeinfo {
	for _, k := range keys.Element {
		c.ctx.AppendCommand("TYPE", k.Str)
	}
	out := make([]*typeinfo, len(keys.Element))
	for i, k := range keys.Element {
		reply, ok := c.ctx.GetReply()
		if !ok {
			c.eprintf("Error getting type for key '%s' (%d: %s)\n", cstr(k.Str), c.ctx.Err, c.ctx.Errstr)
			c.exit(1)
		} else if reply.Type != hiredis.Status {
			if reply.Type == hiredis.Error {
				c.eprintf("TYPE returned an error: %s\n", cstr(reply.Str))
			} else {
				c.eprintf("Invalid reply type (%d) for TYPE on key '%s'!\n", int(reply.Type), cstr(k.Str))
			}
			c.exit(1)
		}
		name := cstr(reply.Str)
		var t *typeinfo
		if e, ok := types.Find(name); ok {
			t = e.val
		} else if name != "none" {
			// Module types, but not keys deleted since SCAN.
			t = &typeinfo{name: name, sizeunit: "?"}
			types.Add(name, t)
		}
		out[i] = t
	}
	return out
}

func (c *CLI) getKeySizes(keys *hiredis.Reply, types []*typeinfo, memkeys bool, samples uint) []uint64 {
	sizes := make([]uint64, len(keys.Element))
	for i, k := range keys.Element {
		if types[i] == nil || (types[i].sizecmd == "" && !memkeys) {
			continue
		}
		switch {
		case !memkeys:
			c.ctx.AppendCommand(types[i].sizecmd, k.Str)
		case samples == 0:
			c.ctx.AppendCommand("MEMORY", "USAGE", k.Str)
		default:
			c.ctx.AppendCommand("MEMORY", "USAGE", k.Str, "SAMPLES", strconv.FormatUint(uint64(samples), 10))
		}
	}
	for i, k := range keys.Element {
		if types[i] == nil || (types[i].sizecmd == "" && !memkeys) {
			continue
		}
		reply, ok := c.ctx.GetReply()
		if !ok {
			c.eprintf("Error getting size for key '%s' (%d: %s)\n", cstr(k.Str), c.ctx.Err, c.ctx.Errstr)
			c.exit(1)
		} else if reply.Type != hiredis.Integer {
			cmd := "MEMORY USAGE"
			if !memkeys {
				cmd = types[i].sizecmd
			}
			c.eprintf("Warning:  %s on '%s' failed (may have changed type)\n", cmd, cstr(k.Str))
		} else {
			sizes[i] = uint64(reply.Integer)
		}
	}
	return sizes
}

// newTypes is the type table of --bigkeys and --memkeys, in the order the
// real one adds its types.
func newTypes() *rdict[*typeinfo] {
	types := newRdict[*typeinfo]()
	for _, t := range []*typeinfo{
		{name: "string", sizecmd: "STRLEN", sizeunit: "bytes"},
		{name: "list", sizecmd: "LLEN", sizeunit: "items"},
		{name: "set", sizecmd: "SCARD", sizeunit: "members"},
		{name: "hash", sizecmd: "HLEN", sizeunit: "fields"},
		{name: "zset", sizecmd: "ZCARD", sizeunit: "members"},
		{name: "stream", sizecmd: "XLEN", sizeunit: "entries"},
		{name: "bitmap", sizecmd: "BITCOUNT", sizeunit: "set bits"},
	} {
		types.Add(t.name, t)
	}
	return types
}

// findBigKeys is --bigkeys and --memkeys.
func (c *CLI) findBigKeys(memkeys bool, samples uint) {
	var sampled, totlen uint64
	var it uint64
	var scanLoops uint64
	var pct float64
	types := newTypes()

	c.installSigInt(c.longStatLoopModeStop)
	totalKeys := c.getDbSize()

	c.printf("\n# Scanning the entire keyspace to find biggest keys as well as\n")
	c.printf("# average sizes per key type.  You can use -i 0.1 to sleep 0.1 sec\n")
	c.printf("# per 100 SCAN commands (not usually needed).\n\n")

	unit := func(t *typeinfo) string {
		if memkeys {
			return "bytes"
		}
		return t.sizeunit
	}
	// On a terminal, 8.12 draws a progress bar and the biggest keys so
	// far, every refreshInterval, instead of a line for each new one.
	d := &liveDisplay{c: c, tty: c.stdoutTTY}
	lastRefresh := time.Now()
	for {
		pct = 100 * float64(sampled) / float64(totalKeys)
		reply := c.sendScan(&it)
		scanLoops++
		keys := reply.Element[1]
		kt := c.getKeyTypes(types, keys)
		sizes := c.getKeySizes(keys, kt, memkeys, samples)
		for i, k := range keys.Element {
			t := kt[i]
			if t == nil {
				continue
			}
			t.totalsize += sizes[i]
			t.count++
			totlen += uint64(len(k.Str))
			sampled++
			if t.biggest < sizes[i] {
				r := sds.Repr(k.Str)
				t.biggestKey = &r
				if !d.tty {
					c.printf("[%s%%] Biggest %-6s found so far %s with %d %s\n",
						pct052(pct), t.name, cstr(r), sizes[i], unit(t))
				}
				t.biggest = sizes[i]
			}
			if !d.tty && sampled%1000000 == 0 {
				c.printf("[%s%%] Sampled %d keys so far\n", pct052(pct), sampled)
			}
		}
		if c.cfg.interval != 0 && scanLoops%100 == 0 {
			usleep(c.cfg.interval)
		}
		done := c.forceCancelLoop.Load() || it == 0
		if d.tty && !done && time.Since(lastRefresh) >= refreshInterval {
			d.progress(100*float64(sampled)/float64(totalKeys), "")
			d.line("Keys sampled: %d", sampled)
			d.line("")
			types.Each(func(_ string, t *typeinfo) {
				if t.biggestKey != nil {
					d.line("Biggest %-10s found so far %s with %d %s", t.name, cstr(*t.biggestKey), t.biggest, unit(t))
				}
			})
			d.rewind()
			c.fflush()
			lastRefresh = time.Now()
		}
		if done {
			break
		}
	}
	if d.tty {
		d.progress(100*float64(sampled)/float64(totalKeys), "")
		d.line("Keys sampled: %d", sampled)
		d.clearBelow(types.Len())
	}

	c.printf("\n-------- summary -------\n\n")
	if !d.tty {
		if c.forceCancelLoop.Load() {
			c.printf("[%s%%] ", pct052(pct))
		}
		c.printf("Sampled %d keys in the keyspace!\n", sampled)
	}
	avg := 0.0
	if totlen != 0 {
		avg = float64(totlen) / float64(sampled)
	}
	c.printf("Total key length in bytes is %d (avg len %.2f)\n\n", totlen, avg)
	types.Each(func(_ string, t *typeinfo) {
		if t.biggestKey != nil {
			c.printf("Biggest %6s found %s has %d %s\n", t.name, cstr(*t.biggestKey), t.biggest, unit(t))
		}
	})
	c.printf("\n")
	types.Each(func(_ string, t *typeinfo) {
		share, size := 0.0, 0.0
		if sampled != 0 {
			share = 100 * float64(t.count) / float64(sampled)
		}
		if t.count != 0 {
			size = float64(t.totalsize) / float64(t.count)
		}
		c.printf("%d %ss with %d %s (%s%% of keys, avg size %.2f)\n",
			t.count, t.name, t.totalsize, unit(t), pct052(share), size)
	})
	c.exit(0)
}

// pct052 is C's "%05.2f" (Go pads NaN and Inf with zeros too, C with
// spaces).
func pct052(v float64) string {
	if math.IsNaN(v) {
		return "  nan"
	}
	if math.IsInf(v, 1) {
		return "  inf"
	}
	if math.IsInf(v, -1) {
		return " -inf"
	}
	return fmt.Sprintf("%05.2f", v)
}

const hotkeysSample = 16

// findHotKeys is --hotkeys.
func (c *CLI) findHotKeys() {
	var counters [hotkeysSample]uint64
	var hotkeys [hotkeysSample]string
	var sampled, it, scanLoops uint64
	var pct float64

	c.installSigInt(c.longStatLoopModeStop)
	totalKeys := c.getDbSize()

	c.printf("\n# Scanning the entire keyspace to find hot keys as well as\n")
	c.printf("# average sizes per key type.  You can use -i 0.1 to sleep 0.1 sec\n")
	c.printf("# per 100 SCAN commands (not usually needed).\n\n")

	d := &liveDisplay{c: c, tty: c.stdoutTTY}
	lastRefresh := time.Now()
	for {
		pct = 100 * float64(sampled) / float64(totalKeys)
		reply := c.sendScan(&it)
		scanLoops++
		keys := reply.Element[1]
		freqs := c.getKeyFreqs(keys)
		for i, k := range keys.Element {
			sampled++
			if !d.tty && sampled%1000000 == 0 {
				c.printf("[%s%%] Sampled %d keys so far\n", pct052(pct), sampled)
			}
			j := 0
			for j < hotkeysSample && freqs[i] > counters[j] {
				j++
			}
			if j == 0 {
				continue
			}
			j--
			if j != 0 && counters[j] != 0 {
				copy(counters[:j], counters[1:j+1])
				copy(hotkeys[:j], hotkeys[1:j+1])
			}
			counters[j] = freqs[i]
			hotkeys[j] = sds.Repr(k.Str)
			if !d.tty {
				c.printf("[%s%%] Hot key %s found so far with counter %d\n", pct052(pct), cstr(hotkeys[j]), freqs[i])
			}
		}
		if c.cfg.interval != 0 && scanLoops%100 == 0 {
			usleep(c.cfg.interval)
		}
		done := c.forceCancelLoop.Load() || it == 0
		if d.tty && !done && time.Since(lastRefresh) >= refreshInterval {
			d.progress(100*float64(sampled)/float64(totalKeys), "")
			d.line("Keys sampled: %d", sampled)
			d.line("")
			for k := hotkeysSample - 1; k >= 0; k-- {
				if counters[k] > 0 {
					d.line("Hot key %s found so far with counter %d", cstr(hotkeys[k]), counters[k])
				}
			}
			d.rewind()
			c.fflush()
			lastRefresh = time.Now()
		}
		if done {
			break
		}
	}
	if d.tty {
		d.progress(100*float64(sampled)/float64(totalKeys), "")
		d.line("Keys sampled: %d", sampled)
		d.clearBelow(1 + hotkeysSample)
	}
	c.printf("\n-------- summary -------\n\n")
	if !d.tty {
		if c.forceCancelLoop.Load() {
			c.printf("[%s%%] ", pct052(pct))
		}
		c.printf("Sampled %d keys in the keyspace!\n", sampled)
	}
	for i := 1; i <= hotkeysSample; i++ {
		k := hotkeysSample - i
		if counters[k] > 0 {
			c.printf("hot key found with counter: %d\tkeyname: %s\n", counters[k], cstr(hotkeys[k]))
		}
	}
	c.exit(0)
}

func (c *CLI) getKeyFreqs(keys *hiredis.Reply) []uint64 {
	for _, k := range keys.Element {
		c.ctx.AppendCommand("OBJECT", "FREQ", k.Str)
	}
	freqs := make([]uint64, len(keys.Element))
	for i, k := range keys.Element {
		reply, ok := c.ctx.GetReply()
		if !ok {
			c.eprintf("Error getting freq for key '%s' (%d: %s)\n", cstr(sds.Repr(k.Str)), c.ctx.Err, c.ctx.Errstr)
			c.exit(1)
		} else if reply.Type != hiredis.Integer {
			if reply.Type == hiredis.Error {
				c.eprintf("Error: %s\n", cstr(reply.Str))
				c.exit(1)
			}
			c.eprintf("Warning: OBJECT freq on '%s' failed (may have been deleted)\n", cstr(sds.Repr(k.Str)))
		} else {
			freqs[i] = uint64(reply.Integer)
		}
	}
	return freqs
}

// --- --stat ---

// getInfoField is a field of INFO's text, up to "\r" or ",".
func getInfoField(info, field string) (string, bool) {
	p := strings.Index(info, field)
	if p < 0 {
		return "", false
	}
	p += len(field) + 1
	if p > len(info) {
		return "", true
	}
	rest := info[p:]
	n1 := strings.IndexByte(rest, '\r')
	n2 := strings.IndexByte(rest, ',')
	if n2 >= 0 && (n1 < 0 || n2 < n1) {
		n1 = n2
	}
	if n1 < 0 {
		n1 = len(rest)
	}
	return rest[:n1], true
}

func getLongInfoField(info, field string) int64 {
	v, ok := getInfoField(info, field)
	if !ok {
		return math.MinInt64
	}
	n, _, _ := strtoll(v)
	return n
}

// bytesToHuman is 100B, 4.00K, 2.50M, 1.00G.
func bytesToHuman(n int64) string {
	sign := ""
	if n < 0 {
		sign = "-"
		n = -n
	}
	switch {
	case n < 1024:
		return sign + strconv.FormatInt(n, 10) + "B"
	case n < 1024*1024:
		return sign + fmt.Sprintf("%.2fK", float64(n)/1024)
	case n < 1024*1024*1024:
		return sign + fmt.Sprintf("%.2fM", float64(n)/(1024*1024))
	case n < 1024*1024*1024*1024:
		return sign + fmt.Sprintf("%.2fG", float64(n)/(1024*1024*1024))
	}
	return sign
}

// statMode is --stat: a line of numbers every interval.
func (c *CLI) statMode() {
	var requests int64
	i := 0
	for {
		reply := c.reconnectingRedisCommand("INFO")
		if reply == nil {
			c.eprintf("\nI/O error\n")
			c.exit(1)
		} else if reply.Type == hiredis.Error {
			c.eprintf("ERROR: %s\n", cstr(reply.Str))
			c.exit(1)
		}
		info := cstr(reply.Str)
		if i%20 == 0 {
			c.printf("------- data ------ --------------------- load -------------------- - child -\n" +
				"keys       mem      clients blocked requests            connections          \n")
		}
		i++
		var aux int64
		for j := 0; j < 20; j++ {
			k := getLongInfoField(info, "db"+strconv.Itoa(j)+":keys")
			if k == math.MinInt64 {
				continue
			}
			aux += k
		}
		c.printf("%-11s", strconv.FormatInt(aux, 10))
		c.printf("%-8s", bytesToHuman(getLongInfoField(info, "used_memory")))
		c.printf(" %-8s", strconv.FormatInt(getLongInfoField(info, "connected_clients"), 10))
		c.printf("%-8s", strconv.FormatInt(getLongInfoField(info, "blocked_clients"), 10))
		aux = getLongInfoField(info, "total_commands_processed")
		delta := int64(0)
		if requests != 0 {
			delta = aux - requests
		}
		c.printf("%-19s", fmt.Sprintf("%d (+%d)", aux, delta))
		requests = aux
		c.printf(" %-12s", strconv.FormatInt(getLongInfoField(info, "total_connections_received"), 10))
		aux = getLongInfoField(info, "bgsave_in_progress")
		aux |= getLongInfoField(info, "aof_rewrite_in_progress") << 1
		aux |= getLongInfoField(info, "loading") << 2
		switch aux {
		case 1:
			c.printf("SAVE")
		case 2:
			c.printf("AOF")
		case 3:
			c.printf("SAVE+AOF")
		case 4:
			c.printf("LOAD")
		}
		c.printf("\n")
		usleep(c.cfg.interval)
	}
}

// --- --lru-test ---

func powerLawRand(r *rand.Rand, min, max int64, alpha float64) int64 {
	max++
	x := r.Float64()
	pl := math.Pow((math.Pow(float64(max), alpha+1)-math.Pow(float64(min), alpha+1))*x+math.Pow(float64(min), alpha+1), 1.0/(alpha+1))
	return (max - 1 - int64(pl)) + min
}

// lruTestMode is --lru-test: a cache workload with an 80-20 distribution.
func (c *CLI) lruTestMode() {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	const period = 1000
	const pipeline = 250
	genKey := func() string {
		return "lru:" + strconv.FormatInt(powerLawRand(r, 1, c.cfg.lruTestSampleSize, 6.2), 10)
	}
	for {
		start := mstime()
		var hits, misses int64
		for mstime()-start < period {
			for j := 0; j < pipeline; j++ {
				val := make([]byte, 5)
				for i := range val {
					val[i] = byte('A' + r.Intn('z'-'A'))
				}
				c.ctx.AppendCommand("SET", genKey(), string(val))
			}
			for j := 0; j < pipeline; j++ {
				c.ctx.GetReply()
			}
			for j := 0; j < pipeline; j++ {
				c.ctx.AppendCommand("GET", genKey())
			}
			for j := 0; j < pipeline; j++ {
				if reply, ok := c.ctx.GetReply(); ok {
					switch reply.Type {
					case hiredis.Error:
						c.eprintf("%s\n", cstr(reply.Str))
					case hiredis.Nil:
						misses++
					default:
						hits++
					}
				}
			}
			if c.ctx.Err != 0 {
				c.eprintf("I/O error during LRU test\n")
				c.exit(1)
			}
		}
		tot := float64(hits + misses)
		c.printf("%d Gets/sec | Hits: %d (%s%%) | Misses: %d (%s%%)\n",
			hits+misses, hits, cfloat2(float64(hits)/tot*100), misses, cfloat2(float64(misses)/tot*100))
	}
}

// cfloat2 is C's "%.2f", which writes nan and inf as words.
func cfloat2(v float64) string {
	switch {
	case math.IsNaN(v):
		if math.Signbit(v) {
			return "-nan"
		}
		return "nan"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	return fmt.Sprintf("%.2f", v)
}

// --- --intrinsic-latency ---

func computeSomethingFast() uint64 {
	var s [256]byte
	for k := range s {
		s[k] = byte(k)
	}
	var i, j byte
	var output uint64
	for count := 1000; count > 0; count-- {
		i++
		j = j + s[i]
		s[i], s[j] = s[j], s[i]
		output += uint64(s[byte(s[i]+s[j])])
	}
	return output
}

var sink uint64

// intrinsicLatencyMode is --intrinsic-latency: the longest the process
// went without running, over the test.
func (c *CLI) intrinsicLatencyMode() {
	var maxLatency, runs int64
	runTime := int64(c.cfg.intrinsicLatencyDuration) * 1000000
	testEnd := ustime() + runTime
	c.installSigInt(c.longStatLoopModeStop)
	for {
		start := ustime()
		sink += computeSomethingFast()
		end := ustime()
		latency := end - start
		runs++
		if latency <= 0 {
			continue
		}
		if latency > maxLatency {
			maxLatency = latency
			c.printf("Max latency so far: %d microseconds.\n", maxLatency)
		}
		avgUs := float64(runTime) / float64(runs)
		avgNs := avgUs * 1e3
		if c.forceCancelLoop.Load() || end > testEnd {
			c.printf("\n%d total runs (avg latency: %s microseconds / %s nanoseconds per run).\n",
				runs, cfloatN(avgUs, 4), cfloat2(avgNs))
			c.printf("Worst run took %sx longer than the average latency.\n", cfloatN(float64(maxLatency)/avgUs, 0))
			c.exit(0)
		}
	}
}

// cfloatN is C's "%.Nf".
func cfloatN(v float64, n int) string {
	switch {
	case math.IsNaN(v):
		return "nan"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	return strconv.FormatFloat(v, 'f', n, 64)
}
