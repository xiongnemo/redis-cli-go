package cli

import (
	"encoding/binary"
	"math"
	"strconv"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hdr"
	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

// recallThresholds are the rows of the summary's threshold table.
var recallThresholds = []float64{0, 50, 60, 70, 80, 85, 90, 95, 99, 100}

// vsetRecallMode is --vset-recall: queries a vector set with vectors mixed
// from its elements', each dimension from one of them at random, and
// reports how many of VSIM's results the exact search (TRUTH) agrees with.
// It runs until SIGINT, then prints a summary.
func (c *CLI) vsetRecallMode() {
	key := *c.cfg.vsetRecallKey
	reply := c.ctx.Command("VDIM", key)
	if reply == nil || reply.Type != hiredis.Integer {
		c.eprintf("Error: Cannot get dimension for key %s\n", cstr(key))
		c.exit(1)
	}
	dim := int(reply.Integer)
	count, ef, ele := max(c.cfg.vsetRecallCount, 1), c.cfg.vsetRecallEF, max(c.cfg.vsetRecallEle, 1)
	c.printf("\n# Testing recall for vector set: %s (dimension: %d)\n", cstr(key), dim)
	c.printf("# Mixing %d random element vectors, top %d results, EF=%d\n\n", ele, count, ef)
	c.fflush()
	c.installSigInt(c.longStatLoopModeStop)

	// Recalls are recorded in hundredths of a percent, one up so that
	// none is 0, and printed one down.
	hist := hdr.New(1, 10001, 2)
	rnd := c.rng()
	queries := 0
	total := 0.0
	lastRefresh := time.Now()
	countArg, efArg := strconv.Itoa(count), strconv.Itoa(ef)
	for !c.forceCancelLoop.Load() {
		members := c.ctx.Command("VRANDMEMBER", key, strconv.Itoa(ele))
		if members == nil || members.Type != hiredis.Array || len(members.Element) == 0 {
			c.eprintf("Error: Cannot get random elements from key %s\n", cstr(key))
			c.exit(1)
		}
		var vectors [][]float32
		for _, m := range members.Element {
			emb := c.ctx.Command("VEMB", key, m.Str)
			if emb == nil || emb.Type != hiredis.Array || len(emb.Element) != dim {
				continue
			}
			v := make([]float32, dim)
			for i, e := range emb.Element {
				v[i] = float32(atof(e.Str))
			}
			vectors = append(vectors, v)
		}
		if len(vectors) == 0 {
			continue
		}
		blob := make([]byte, 4*dim)
		for i := 0; i < dim; i++ {
			binary.LittleEndian.PutUint32(blob[4*i:], math.Float32bits(vectors[rnd.Intn(len(vectors))][i]))
		}
		query := string(blob)
		approx := c.ctx.Command("VSIM", key, "FP32", query, "COUNT", countArg, "EF", efArg)
		truth := c.ctx.Command("VSIM", key, "FP32", query, "COUNT", countArg, "TRUTH")
		if approx == nil || truth == nil || approx.Type != hiredis.Array || truth.Type != hiredis.Array {
			c.eprintf("Error: VSIM failed for key %s\n", cstr(key))
			c.exit(1)
		}
		want := map[string]bool{}
		for _, e := range truth.Element {
			want[e.Str] = true
		}
		found := 0
		for _, e := range approx.Element {
			if want[e.Str] {
				found++
			}
		}
		recall := float64(found) * 100 / float64(count)
		queries++
		total += recall
		hist.Record(int64(recall*100) + 1)
		if c.stdoutTTY {
			if time.Since(lastRefresh) >= refreshInterval {
				c.printf("\x1b[0G\x1b[2KQueries: %d | Avg recall: %.2f%%", queries, total/float64(queries))
				c.fflush()
				lastRefresh = time.Now()
			}
		} else {
			c.printf("Queries: %d | Avg recall: %.2f%%\n", queries, total/float64(queries))
		}
	}

	pct := func(v int64) float64 { return float64(v-1) / 100 }
	c.printf("\n")
	c.printf("\n====================================\n")
	c.printf("       Recall Test Results\n")
	c.printf("====================================\n\n")
	c.printf("Total queries:   %d\n", queries)
	c.printf("Average recall:  %.2f%%\n", total/float64(queries))
	c.printf("Mean recall:     %.2f%%\n", (hist.Mean()-1)/100)
	c.printf("Median recall:   %.2f%%\n", pct(hist.ValueAtPercentile(50)))
	c.printf("StdDev:          %.2f%%\n", hist.Stddev()/100)
	c.printf("Min recall:      %.2f%%\n", pct(hist.Min()))
	c.printf("Max recall:      %.2f%%\n", pct(hist.Max()))
	c.printf("\n--- Recall Thresholds ---\n")
	c.printf("At least    %% of queries\n")
	c.printf("--------    ------------\n")
	for _, t := range recallThresholds {
		// The share of queries at t or more is what is above the first
		// percentile, in steps of 0.1, whose recall reaches t; all of
		// them if none does.
		at := 0.0
		for p := 0.0; p <= 100; p += 0.1 {
			if pct(hist.ValueAtPercentile(p)) >= t {
				at = p
				break
			}
		}
		c.printf("%6.1f%%    %11.2f%%\n", t, 100-at)
	}
	c.exit(0)
}
