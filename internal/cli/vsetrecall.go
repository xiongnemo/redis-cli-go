package cli

import (
	"strconv"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

// vsetRecallMode is --vset-recall: queries a vector set with vectors mixed
// from its elements', and reports how many of VSIM's results the exact
// search (TRUTH) agrees with, on average.
func (c *CLI) vsetRecallMode() {
	key := *c.cfg.vsetRecallKey
	reply := c.ctx.Command("VDIM", key)
	if reply == nil || reply.Type != hiredis.Integer {
		c.eprintf("Error: Cannot get dimension for key %s\n", cstr(key))
		c.exit(1)
	}
	dim := int(reply.Integer)
	count, ef, ele := c.cfg.vsetRecallCount, c.cfg.vsetRecallEF, c.cfg.vsetRecallEle
	c.printf("\n# Testing recall for vector set: %s (dimension: %d)\n", cstr(key), dim)
	c.printf("# Mixing %d random element vectors, top %d results, EF=%d\n\n", ele, count, ef)
	rnd := c.rng()
	queries := 0
	total := 0.0
	for {
		members := c.ctx.Command("VRANDMEMBER", key, strconv.Itoa(ele))
		if members == nil || members.Type != hiredis.Array || len(members.Element) == 0 {
			c.eprintf("Error: Cannot get random elements from key %s\n", cstr(key))
			c.exit(1)
		}
		var vectors [][]string
		for _, m := range members.Element {
			emb := c.ctx.Command("VEMB", key, m.Str)
			if emb == nil || emb.Type != hiredis.Array || len(emb.Element) != dim {
				continue
			}
			v := make([]string, dim)
			for i, e := range emb.Element {
				v[i] = e.Str
			}
			vectors = append(vectors, v)
		}
		if len(vectors) == 0 {
			continue
		}
		query := make([]string, dim)
		for i := range query {
			query[i] = vectors[rnd.Intn(len(vectors))][i]
		}
		args := append([]string{"VSIM", key, "VALUES", strconv.Itoa(dim)}, query...)
		approx := c.ctx.Command(append(args, "COUNT", strconv.Itoa(count), "EF", strconv.Itoa(ef))...)
		truth := c.ctx.Command(append(args, "COUNT", strconv.Itoa(count), "TRUTH")...)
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
		queries++
		total += float64(found) / float64(count) * 100
		c.printf("Queries: %d | Avg recall: %.2f%%\n", queries, total/float64(queries))
		c.fflush()
	}
}
