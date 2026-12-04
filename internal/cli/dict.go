package cli

import "encoding/binary"

// rdict is Redis 7.2's dict (dict.c) keyed by strings, hashed with
// SipHash-1-2 and redis-cli's seed (never set: zeros): it matters because
// redis-cli prints some tables in the dict's iteration order, which
// depends on the incremental rehashing done so far.
//
// Ported from Redis 7.2 (BSD-3-Clause) and its siphash.c (CC0), see
// THIRD_PARTY_NOTICES.md.

type rdictEntry[V any] struct {
	key  string
	val  V
	next *rdictEntry[V]
}

type rdict[V any] struct {
	table     [2][]*rdictEntry[V]
	used      [2]int
	rehashidx int
}

func newRdict[V any]() *rdict[V] { return &rdict[V]{rehashidx: -1} }

func rotl(x uint64, b uint) uint64 { return x<<b | x>>(64-b) }

// siphash is Redis's siphash(): SipHash-1-2.
func siphash(in []byte, k [16]byte) uint64 {
	v0 := uint64(0x736f6d6570736575)
	v1 := uint64(0x646f72616e646f6d)
	v2 := uint64(0x6c7967656e657261)
	v3 := uint64(0x7465646279746573)
	k0 := binary.LittleEndian.Uint64(k[:8])
	k1 := binary.LittleEndian.Uint64(k[8:])
	b := uint64(len(in)) << 56
	v3 ^= k1
	v2 ^= k0
	v1 ^= k1
	v0 ^= k0
	round := func() {
		v0 += v1
		v1 = rotl(v1, 13)
		v1 ^= v0
		v0 = rotl(v0, 32)
		v2 += v3
		v3 = rotl(v3, 16)
		v3 ^= v2
		v0 += v3
		v3 = rotl(v3, 21)
		v3 ^= v0
		v2 += v1
		v1 = rotl(v1, 17)
		v1 ^= v2
		v2 = rotl(v2, 32)
	}
	for len(in) >= 8 {
		m := binary.LittleEndian.Uint64(in[:8])
		v3 ^= m
		round()
		v0 ^= m
		in = in[8:]
	}
	for i := len(in) - 1; i >= 0; i-- {
		b |= uint64(in[i]) << (8 * uint(i))
	}
	v3 ^= b
	round()
	v0 ^= b
	v2 ^= 0xff
	round()
	round()
	return v0 ^ v1 ^ v2 ^ v3
}

func rdictHash(key string) uint64 { return siphash([]byte(key), [16]byte{}) }

func (d *rdict[V]) isRehashing() bool { return d.rehashidx != -1 }

func (d *rdict[V]) rehash(n int) bool {
	emptyVisits := n * 10
	if !d.isRehashing() {
		return false
	}
	for ; n > 0 && d.used[0] != 0; n-- {
		for d.table[0][d.rehashidx] == nil {
			d.rehashidx++
			emptyVisits--
			if emptyVisits == 0 {
				return true
			}
		}
		de := d.table[0][d.rehashidx]
		for de != nil {
			next := de.next
			h := rdictHash(de.key) & uint64(len(d.table[1])-1)
			de.next = d.table[1][h]
			d.table[1][h] = de
			d.used[0]--
			d.used[1]++
			de = next
		}
		d.table[0][d.rehashidx] = nil
		d.rehashidx++
	}
	if d.used[0] == 0 {
		d.table[0] = d.table[1]
		d.used[0] = d.used[1]
		d.table[1] = nil
		d.used[1] = 0
		d.rehashidx = -1
		return false
	}
	return true
}

// rehashStepIfNeeded is a step of the incremental rehash, done by a
// lookup or an insert of a key hashed h: the key's own bucket when it is
// still in the old table, else the next one. (8.12 does it so: 7.2 always
// took the next bucket. Fitted on what --bigkeys prints, see dict_test.go.)
func (d *rdict[V]) rehashStepIfNeeded(h uint64) {
	if !d.isRehashing() {
		return
	}
	idx := int(h & uint64(len(d.table[0])-1))
	if idx >= d.rehashidx && d.table[0][idx] != nil {
		d.rehashBucket(idx)
		return
	}
	d.rehash(1)
}

func (d *rdict[V]) rehashBucket(idx int) {
	de := d.table[0][idx]
	for de != nil {
		next := de.next
		h := rdictHash(de.key) & uint64(len(d.table[1])-1)
		de.next = d.table[1][h]
		d.table[1][h] = de
		d.used[0]--
		d.used[1]++
		de = next
	}
	d.table[0][idx] = nil
	if d.used[0] == 0 {
		d.table[0] = d.table[1]
		d.used[0] = d.used[1]
		d.table[1] = nil
		d.used[1] = 0
		d.rehashidx = -1
	}
}

func nextPow2(size int) int {
	if size <= 4 {
		return 4
	}
	n := 4
	for n < size {
		n *= 2
	}
	return n
}

func (d *rdict[V]) expand(size int) {
	if d.isRehashing() || d.used[0] > size {
		return
	}
	n := nextPow2(size)
	if n == len(d.table[0]) {
		return
	}
	t := make([]*rdictEntry[V], n)
	if d.table[0] == nil {
		d.table[0] = t
		return
	}
	d.table[1] = t
	d.rehashidx = 0
}

func (d *rdict[V]) expandIfNeeded() {
	if d.isRehashing() {
		return
	}
	if len(d.table[0]) == 0 {
		d.expand(4)
		return
	}
	if d.used[0] >= len(d.table[0]) {
		d.expand(d.used[0] + 1)
	}
}

// Find is dictFind.
func (d *rdict[V]) Find(key string) (*rdictEntry[V], bool) {
	if d.used[0]+d.used[1] == 0 {
		return nil, false
	}
	h := rdictHash(key)
	d.rehashStepIfNeeded(h)
	for t := 0; t <= 1; t++ {
		if len(d.table[t]) == 0 {
			continue
		}
		for he := d.table[t][h&uint64(len(d.table[t])-1)]; he != nil; he = he.next {
			if he.key == key {
				return he, true
			}
		}
		if !d.isRehashing() {
			return nil, false
		}
	}
	return nil, false
}

// Add is dictAdd: false when the key is there already.
func (d *rdict[V]) Add(key string, val V) bool {
	h := rdictHash(key)
	d.rehashStepIfNeeded(h)
	d.expandIfNeeded()
	var idx uint64
	for t := 0; t <= 1; t++ {
		idx = h & uint64(len(d.table[t])-1)
		for he := d.table[t][idx]; he != nil; he = he.next {
			if he.key == key {
				return false
			}
		}
		if !d.isRehashing() {
			break
		}
	}
	t := 0
	if d.isRehashing() {
		t = 1
	}
	e := &rdictEntry[V]{key: key, val: val, next: d.table[t][idx]}
	d.table[t][idx] = e
	d.used[t]++
	return true
}

// Replace is dictReplace: add, or set the value of the key there.
func (d *rdict[V]) Replace(key string, val V) {
	if d.Add(key, val) {
		return
	}
	if e, ok := d.Find(key); ok {
		e.val = val
	}
}

// Len is dictSize.
func (d *rdict[V]) Len() int { return d.used[0] + d.used[1] }

// Each calls f for every entry in iteration order (dictNext).
func (d *rdict[V]) Each(f func(key string, val V)) {
	for t := 0; t <= 1; t++ {
		for _, he := range d.table[t] {
			for ; he != nil; he = he.next {
				f(he.key, he.val)
			}
		}
		if !d.isRehashing() {
			break
		}
	}
}
