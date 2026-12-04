package cli

import (
	"reflect"
	"testing"
)

func order(d *rdict[int]) []string {
	var out []string
	d.Each(func(k string, _ int) { out = append(out, k) })
	return out
}

// TestBigkeysTypeOrder checks the dict port against the order Redis
// 8.12.0's --bigkeys lists its types in (probe 3): with no key looked up,
// after the lookups of its test data (the types of the keys in SCAN
// order, a module type among them), and after those of --pattern s*.
func TestBigkeysTypeOrder(t *testing.T) {
	mk := func() *rdict[int] {
		d := newRdict[int]()
		for i, k := range []string{"string", "list", "set", "hash", "zset", "stream", "bitmap"} {
			d.Add(k, i)
		}
		return d
	}
	lookup := func(d *rdict[int], types ...string) {
		for _, ty := range types {
			if _, ok := d.Find(ty); !ok {
				d.Add(ty, 0)
			}
		}
	}
	d := mk()
	if got, want := order(d), []string{"hash", "list", "stream", "string", "bitmap", "set", "zset"}; !reflect.DeepEqual(got, want) {
		t.Errorf("no lookups: %v, want %v", got, want)
	}
	lookup(d, "string", "string", "hash", "string", "stream", "string", "zset", "vectorset", "string", "list", "set", "list")
	if got, want := order(d), []string{"vectorset", "list", "hash", "stream", "string", "bitmap", "set", "zset"}; !reflect.DeepEqual(got, want) {
		t.Errorf("all keys: %v, want %v", got, want)
	}
	d = mk()
	lookup(d, "string", "string", "set")
	if got, want := order(d), []string{"list", "hash", "stream", "string", "bitmap", "set", "zset"}; !reflect.DeepEqual(got, want) {
		t.Errorf("pattern s*: %v, want %v", got, want)
	}
}
