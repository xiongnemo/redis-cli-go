package cli

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hdr"
	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
	"github.com/xiongnemo/redis-cli-go/internal/sds"
)

// humanBytes is a size as --keystats shows it: 31B, 2.84K, 1.50M.
func humanBytes(n int64) string {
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
	case n < 1024*1024*1024*1024*1024:
		return sign + fmt.Sprintf("%.2fT", float64(n)/(1024*1024*1024*1024))
	}
	return sign + fmt.Sprintf("%.2fP", float64(n)/(1024*1024*1024*1024*1024))
}

// liveDisplay prints a scanning mode's lines: on a terminal each clears
// its line first, so a frame can be drawn over the last one.
type liveDisplay struct {
	c     *CLI
	tty   bool
	lines int
}

func (d *liveDisplay) line(format string, a ...any) {
	if d.tty {
		d.c.printf("\x1b[2K\r")
	}
	d.c.printf(format+"\n", a...)
	d.lines++
}

// rewind moves back to the top of the frame drawn, for the next.
func (d *liveDisplay) rewind() {
	if d.tty && d.lines > 0 {
		d.c.printf("\x1b[%dA\r", d.lines)
	}
	d.lines = 0
}

// clearBelow blanks n lines and comes back up over them, so that what is
// printed next starts where the last frame's lines did.
func (d *liveDisplay) clearBelow(n int) {
	for i := 0; i < n; i++ {
		d.c.printf("\x1b[2K\r\n")
	}
	d.c.printf("\x1b[%dA\r", n)
	d.lines = 0
}

// progressLine is the percentage, with a bar on a terminal.
func (d *liveDisplay) progress(pct float64, words string) {
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		pct = 0 // an empty database
	}
	if !d.tty {
		d.line("%s%% %s", fmt.Sprintf("%6.2f", pct), words)
		return
	}
	_ = words
	const width = 60
	done := int(math.Round(pct * width / 100))
	if done > width {
		done = width
	}
	if done < 0 {
		done = 0
	}
	d.line("%s%% \x1b[32m%s\x1b[31m%s\x1b[39m", fmt.Sprintf("%6.2f", pct), strings.Repeat("|", done), strings.Repeat("-", width-done))
}

type keyStat struct {
	key  string // as sdscatrepr shows it
	size int64
	typ  string
}

type typeStat struct {
	info       *typeinfo
	count      int64
	totalSize  int64
	totalLen   int64
	topSize    int64
	topSizeKey string
	topLen     int64
	topLenKey  string
}

// refreshInterval is how often a scanning mode redraws, on a terminal.
const refreshInterval = 300 * time.Millisecond

// keyStats is --keystats: sizes (MEMORY USAGE) and lengths of the keys,
// the biggest, and their distribution.
func (c *CLI) keyStats(samples uint, cursor uint64, top int) {
	types := newTypes()
	stats := map[string]*typeStat{}
	c.installSigInt(c.longStatLoopModeStop)
	totalKeys := c.getDbSize()
	if totalKeys == 0 {
		c.printf("The database is empty.\n")
		c.exit(0)
	}
	c.printf("\n# Scanning the entire keyspace to find the biggest keys and distribution information.\n")
	c.printf("# Use -i 0.1 to sleep 0.1 sec per 100 SCAN commands (not usually needed).\n")
	c.printf("# Use --cursor <n> to start the scan at the cursor <n> (usually after a Ctrl-C).\n")
	c.printf("# Use --top <n> to display <n> top key sizes (default is 10).\n")
	c.printf("# Ctrl-C to stop the scan.\n\n")

	sizes := hdr.New(1, 1<<46, 4)
	var sampled, totalSize, totalNameLen int64
	var biggest []keyStat
	it := cursor
	var scanLoops uint64
	d := &liveDisplay{c: c, tty: c.stdoutTTY}
	lastRefresh := time.Now()
	var maxNameLen int64
	for {
		reply := c.sendScan(&it)
		scanLoops++
		keys := reply.Element[1]
		kt := c.getKeyTypes(types, keys)
		memSizes := c.getMemSizes(keys, kt, samples)
		lengths := c.getKeySizes(keys, kt, false, 0)
		for i, k := range keys.Element {
			t := kt[i]
			if t == nil {
				continue
			}
			st := stats[t.name]
			if st == nil {
				st = &typeStat{info: t}
				stats[t.name] = st
			}
			size := memSizes[i]
			sampled++
			totalSize += size
			nameLen := int64(len(k.Str))
			totalNameLen += nameLen
			if nameLen > maxNameLen {
				maxNameLen = nameLen
			}
			sizes.Record(size)
			st.count++
			st.totalSize += size
			st.totalLen += int64(lengths[i])
			repr := sds.Repr(k.Str)
			if size > st.topSize {
				st.topSize, st.topSizeKey = size, repr
			}
			if int64(lengths[i]) > st.topLen {
				st.topLen, st.topLenKey = int64(lengths[i]), repr
			}
			if top > 0 {
				pos := len(biggest)
				for j, b := range biggest {
					if b.size < size {
						pos = j
						break
					}
				}
				if pos < top {
					biggest = append(biggest, keyStat{})
					copy(biggest[pos+1:], biggest[pos:])
					biggest[pos] = keyStat{key: repr, size: size, typ: t.name}
					if len(biggest) > top {
						biggest = biggest[:top]
					}
				}
			}
		}
		if c.cfg.interval != 0 && scanLoops%100 == 0 {
			usleep(c.cfg.interval)
		}
		done := c.forceCancelLoop.Load() || it == 0
		if d.tty && !done && time.Since(lastRefresh) >= refreshInterval {
			c.keyStatsFrame(d, sampled, totalKeys, totalSize, top, biggest, types, stats)
			d.rewind()
			c.fflush()
			lastRefresh = time.Now()
		}
		if done {
			break
		}
	}
	if sampled == 0 {
		c.printf("No keys matched the specified pattern.\n")
		c.exit(0)
	}
	c.keyStatsFrame(d, sampled, totalKeys, totalSize, top, biggest, types, stats)
	d.line("")
	d.line("Key size Percentile Total keys")
	d.line("-------- ---------- -----------")
	var last int64 = -1
	for _, s := range sizes.Percentiles(1) {
		if s.Value == last {
			continue
		}
		last = s.Value
		d.line("%8s %9.4f%% %11d", humanBytes(s.Value), 100*float64(s.CumulativeCount)/float64(sizes.TotalCount()), s.CumulativeCount)
	}
	d.line("Note: 0.01%% size precision, Mean: %s, StdDeviation: %s", humanBytes(int64(sizes.Mean())), humanBytes(int64(sizes.Stddev())))
	d.line("")
	d.line("Key name length Percentile Total keys")
	d.line("--------------- ---------- -----------")
	d.line("%15s %9.4f%% %11d", humanBytes(maxNameLen), 100.0, sampled)
	d.line("Total key length is %s (%s avg)", humanBytes(totalNameLen), humanBytes(totalNameLen/sampled))
	d.line("")
	d.line("Type        Total keys  Keys %% Tot size Avg size  Total length/card Avg ln/card")
	d.line("--------- ------------ ------- -------- -------- ------------------ -----------")
	types.Each(func(name string, t *typeinfo) {
		st := stats[name]
		if st == nil || st.count == 0 {
			return
		}
		share := 100 * float64(st.count) / float64(sampled)
		avgSize := humanBytes(st.totalSize / st.count)
		switch {
		case t.sizecmd == "":
			d.line("%-9s %12d %6.2f%% %8s %8s %17s %11s ", name, st.count, share, humanBytes(st.totalSize), avgSize, "-", "-")
		case name == "string":
			d.line("%-9s %12d %6.2f%% %8s %8s %18s %11s", name, st.count, share, humanBytes(st.totalSize), avgSize,
				// The average length is rounded, the average size not.
				humanBytes(st.totalLen), humanBytes(int64(math.Round(float64(st.totalLen)/float64(st.count)))))
		default:
			d.line("%-9s %12d %6.2f%% %8s %8s %18s %11.2f", name, st.count, share, humanBytes(st.totalSize), avgSize,
				fmt.Sprintf("%d %s", st.totalLen, t.sizeunit), float64(st.totalLen)/float64(st.count))
		}
	})
	if c.forceCancelLoop.Load() {
		c.printf("\nScan interrupted.\n")
		c.printf("Use '%s --keystats --cursor %d' to restart from the last cursor.\n", c.name, it)
	}
	c.exit(0)
}

// keyStatsFrame draws the part of --keystats shown while scanning.
func (c *CLI) keyStatsFrame(d *liveDisplay, sampled, totalKeys, totalSize int64, top int, biggest []keyStat, types *rdict[*typeinfo], stats map[string]*typeStat) {
	d.progress(100*float64(sampled)/float64(totalKeys), "keys scanned")
	d.line("Keys sampled: %d", sampled)
	d.line("Keys size:    %s", humanBytes(totalSize))
	d.line("")
	d.line("--- Top %d key sizes ---", top)
	for i, b := range biggest {
		d.line("%3d %8s %-10s %s", i+1, humanBytes(b.size), b.typ, b.key)
	}
	d.line("")
	d.line("--- Top size per type ---")
	types.Each(func(name string, t *typeinfo) {
		if st := stats[name]; st != nil && st.topSizeKey != "" {
			d.line("%-10s %s is %s", name, st.topSizeKey, humanBytes(st.topSize))
		}
	})
	d.line("")
	d.line("--- Top length and cardinality per type ---")
	types.Each(func(name string, t *typeinfo) {
		st := stats[name]
		if st == nil || st.topLenKey == "" || t.sizecmd == "" {
			return
		}
		if name == "string" {
			d.line("%-10s %s has %s", name, st.topLenKey, humanBytes(st.topLen))
		} else {
			d.line("%-10s %s has %d %s", name, st.topLenKey, st.topLen, t.sizeunit)
		}
	})
}

// getMemSizes is MEMORY USAGE for each key, pipelined.
func (c *CLI) getMemSizes(keys *hiredis.Reply, types []*typeinfo, samples uint) []int64 {
	for i, k := range keys.Element {
		if types[i] == nil {
			continue
		}
		if samples == 0 {
			c.ctx.AppendCommand("MEMORY", "USAGE", k.Str)
		} else {
			c.ctx.AppendCommand("MEMORY", "USAGE", k.Str, "SAMPLES", strconv.FormatUint(uint64(samples), 10))
		}
	}
	out := make([]int64, len(keys.Element))
	for i, k := range keys.Element {
		if types[i] == nil {
			continue
		}
		reply, ok := c.ctx.GetReply()
		if !ok {
			c.eprintf("Error getting size for key '%s' (%d: %s)\n", cstr(k.Str), c.ctx.Err, c.ctx.Errstr)
			c.exit(1)
		}
		if reply.Type == hiredis.Integer {
			out[i] = reply.Integer
		}
	}
	return out
}
