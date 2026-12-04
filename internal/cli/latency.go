package cli

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	latencySampleRate         = 10    // milliseconds
	latencyHistoryDefaultIntv = 15000 // milliseconds
	latencyDistDefaultIntv    = 1000  // milliseconds
)

// percentile is the nearest-rank percentile of sorted samples: a
// percentile finer than 100/samples resolves to the maximum, as 8.12's
// --help says.
func percentile(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func pctLabel(p float64) string { return strconv.FormatFloat(p, 'g', -1, 64) }

// latencyModePrint prints one sample line; times are microseconds, shown
// as milliseconds.
func (c *CLI) latencyModePrint(min, max int64, avg float64, count int64, samples []int64) {
	ms := func(us int64) string { return fmt.Sprintf("%.3f", float64(us)/1000) }
	avgs := fmt.Sprintf("%.3f", avg/1000)
	var sorted []int64
	if len(c.cfg.latencyPercentiles) > 0 {
		sorted = append([]int64(nil), samples...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	}
	switch c.cfg.output {
	case outputStandard:
		var b strings.Builder
		fmt.Fprintf(&b, "min: %s, max: %s, avg: %s (%d samples)", ms(min), ms(max), avgs, count)
		for _, p := range c.cfg.latencyPercentiles {
			fmt.Fprintf(&b, ", p%s: %s", pctLabel(p), ms(percentile(sorted, p)))
		}
		c.printf("%s", b.String())
		c.fflush()
	case outputCSV:
		var b strings.Builder
		fmt.Fprintf(&b, "%s,%s,%s,%d", ms(min), ms(max), avgs, count)
		for _, p := range c.cfg.latencyPercentiles {
			b.WriteString("," + ms(percentile(sorted, p)))
		}
		c.printf("%s\n", b.String())
	case outputRaw:
		var b strings.Builder
		fmt.Fprintf(&b, "%s %s %s %d", ms(min), ms(max), avgs, count)
		for _, p := range c.cfg.latencyPercentiles {
			b.WriteString(" " + ms(percentile(sorted, p)))
		}
		c.printf("%s\n", b.String())
	case outputJSON:
		var b strings.Builder
		fmt.Fprintf(&b, "{\"min\": %s, \"max\": %s, \"avg\": %s, \"count\": %d", ms(min), ms(max), avgs, count)
		if len(c.cfg.latencyPercentiles) > 0 {
			b.WriteString(", \"percentiles\": {")
			for i, p := range c.cfg.latencyPercentiles {
				if i > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "\"%s\": %s", pctLabel(p), ms(percentile(sorted, p)))
			}
			b.WriteString("}")
		}
		c.printf("%s}\n", b.String())
	}
}

// latencyMode is --latency and --latency-history.
func (c *CLI) latencyMode() {
	cfg := &c.cfg
	var min, max, tot, count int64
	var avg float64
	var samples []int64
	historyInterval := int64(latencyHistoryDefaultIntv)
	if cfg.interval != 0 {
		historyInterval = cfg.interval / 1000
	}
	historyStart := mstime()
	if cfg.interval == 0 {
		cfg.interval = 1000
	} else {
		cfg.interval /= 1000
	}
	if c.ctx == nil {
		c.exit(1)
	}
	for {
		start := ustime()
		reply := c.reconnectingRedisCommand("PING")
		if reply == nil {
			c.eprintf("\nI/O error\n")
			c.exit(1)
		}
		latency := ustime() - start
		count++
		samples = append(samples, latency)
		if count == 1 {
			min, max, tot = latency, latency, latency
			avg = float64(latency)
		} else {
			if latency < min {
				min = latency
			}
			if latency > max {
				max = latency
			}
			tot += latency
			avg = float64(tot) / float64(count)
		}
		if cfg.output == outputStandard {
			c.printf("\x1b[0G\x1b[2K")
			c.latencyModePrint(min, max, avg, count, samples)
		} else if cfg.latencyHistory {
			c.latencyModePrint(min, max, avg, count, samples)
		} else if mstime()-historyStart > cfg.interval {
			c.latencyModePrint(min, max, avg, count, samples)
			c.exit(0)
		}
		if cfg.latencyHistory && mstime()-historyStart > historyInterval {
			c.printf(" -- %.2f seconds range\n", float32(mstime()-historyStart)/1000)
			historyStart = mstime()
			min, max, tot, count = 0, 0, 0, 0
			samples = samples[:0]
		}
		usleep(latencySampleRate * 1000)
	}
}

var (
	spectrumPaletteColor = []int{0, 233, 234, 235, 237, 239, 241, 243, 245, 247, 144, 143, 142, 184, 226, 214, 208, 202, 196}
	spectrumPaletteMono  = []int{0, 233, 234, 235, 237, 239, 241, 243, 245, 247, 249, 251, 253}
)

func (c *CLI) palette() []int {
	if c.cfg.mono {
		return spectrumPaletteMono
	}
	return spectrumPaletteColor
}

type distSample struct {
	max   int64
	count int64
	char  byte
}

func (c *CLI) showLatencyDistSamples(samples []distSample, tot int64) {
	pal := c.palette()
	c.printf("\033[38;5;0m")
	for j := range samples {
		idx := int(math.Ceil(float64(samples[j].count) / float64(tot) * float64(len(pal)-1)))
		c.printf("\033[48;5;%dm%c", pal[idx], samples[j].char)
		samples[j].count = 0
		if samples[j].max == 0 {
			break
		}
	}
	c.printf("\033[0m\n")
	c.fflush()
}

func (c *CLI) showLatencyDistLegend() {
	c.printf("---------------------------------------------\n")
	c.printf(". - * #          .01 .125 .25 .5 milliseconds\n")
	c.printf("1,2,3,...,9      from 1 to 9     milliseconds\n")
	c.printf("A,B,C,D,E        10,20,30,40,50  milliseconds\n")
	c.printf("F,G,H,I,J        .1,.2,.3,.4,.5       seconds\n")
	c.printf("K,L,M,N,O,P,Q,?  1,2,4,8,16,30,60,>60 seconds\n")
	c.printf("From 0 to 100%%: ")
	for _, p := range c.palette() {
		c.printf("\033[48;5;%dm ", p)
	}
	c.printf("\033[0m\n")
	c.printf("---------------------------------------------\n")
}

// latencyDistMode is --latency-dist: a spectrum line every interval.
func (c *CLI) latencyDistMode() {
	var count int64
	historyInterval := int64(latencyDistDefaultIntv)
	if c.cfg.interval != 0 {
		historyInterval = c.cfg.interval / 1000
	}
	historyStart := ustime()
	outputs := 0
	samples := []distSample{
		{10, 0, '.'}, {125, 0, '-'}, {250, 0, '*'}, {500, 0, '#'},
		{1000, 0, '1'}, {2000, 0, '2'}, {3000, 0, '3'}, {4000, 0, '4'}, {5000, 0, '5'},
		{6000, 0, '6'}, {7000, 0, '7'}, {8000, 0, '8'}, {9000, 0, '9'},
		{10000, 0, 'A'}, {20000, 0, 'B'}, {30000, 0, 'C'}, {40000, 0, 'D'}, {50000, 0, 'E'},
		{100000, 0, 'F'}, {200000, 0, 'G'}, {300000, 0, 'H'}, {400000, 0, 'I'}, {500000, 0, 'J'},
		{1000000, 0, 'K'}, {2000000, 0, 'L'}, {4000000, 0, 'M'}, {8000000, 0, 'N'},
		{16000000, 0, 'O'}, {30000000, 0, 'P'}, {60000000, 0, 'Q'}, {0, 0, '?'},
	}
	if c.ctx == nil {
		c.exit(1)
	}
	for {
		start := ustime()
		reply := c.reconnectingRedisCommand("PING")
		if reply == nil {
			c.eprintf("\nI/O error\n")
			c.exit(1)
		}
		latency := ustime() - start
		count++
		for j := range samples {
			if samples[j].max == 0 || latency <= samples[j].max {
				samples[j].count++
				break
			}
		}
		if count != 0 && (ustime()-historyStart)/1000 > historyInterval {
			if outputs%20 == 0 {
				c.showLatencyDistLegend()
			}
			outputs++
			c.showLatencyDistSamples(samples, count)
			historyStart = ustime()
			count = 0
		}
		usleep(latencySampleRate * 1000)
	}
}
