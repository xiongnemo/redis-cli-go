// Package hdr is the part of HdrHistogram redis-cli's --keystats uses: a
// histogram of values to a number of significant figures, its mean and
// standard deviation, and its percentile iteration, each as HdrHistogram_c
// computes them (the algorithm is public domain, CC0).
package hdr

import (
	"math"
	"math/bits"
)

// Histogram counts values in buckets of equal relative width.
type Histogram struct {
	lowest, highest       int64
	sigFigs               int
	unitMagnitude         int
	subBucketHalfCountMag int
	subBucketCount        int64
	subBucketHalfCount    int64
	subBucketMask         int64
	bucketCount           int
	counts                []int64
	totalCount            int64
	minValue, maxValue    int64
}

// New is hdr_init(lowest, highest, significant figures).
func New(lowest, highest int64, sigFigs int) *Histogram {
	if lowest < 1 {
		lowest = 1
	}
	largestSingle := 2 * int64(math.Pow10(sigFigs))
	subBucketCountMag := int(math.Ceil(math.Log2(float64(largestSingle))))
	halfMag := subBucketCountMag - 1
	if halfMag < 0 {
		halfMag = 0
	}
	unitMag := int(math.Floor(math.Log2(float64(lowest))))
	h := &Histogram{
		lowest: lowest, highest: highest, sigFigs: sigFigs,
		unitMagnitude:         unitMag,
		subBucketHalfCountMag: halfMag,
		subBucketCount:        1 << (halfMag + 1),
	}
	h.subBucketHalfCount = h.subBucketCount / 2
	h.subBucketMask = (h.subBucketCount - 1) << unitMag
	// buckets_needed_to_cover_value
	smallestUntrackable := h.subBucketCount << unitMag
	buckets := 1
	for smallestUntrackable <= highest {
		if smallestUntrackable > math.MaxInt64/2 {
			buckets++
			break
		}
		smallestUntrackable <<= 1
		buckets++
	}
	h.bucketCount = buckets
	h.counts = make([]int64, (buckets+1)*int(h.subBucketHalfCount))
	h.minValue = math.MaxInt64
	return h
}

func (h *Histogram) bucketIndex(v int64) int {
	pow2ceiling := 64 - bits.LeadingZeros64(uint64(v|h.subBucketMask))
	return pow2ceiling - h.unitMagnitude - (h.subBucketHalfCountMag + 1)
}

func (h *Histogram) subBucketIndex(v int64, bucket int) int64 {
	return v >> uint(bucket+h.unitMagnitude)
}

func (h *Histogram) countsIndex(bucket int, sub int64) int {
	base := (bucket + 1) << uint(h.subBucketHalfCountMag)
	return base + int(sub-h.subBucketHalfCount)
}

func (h *Histogram) countsIndexFor(v int64) int {
	b := h.bucketIndex(v)
	return h.countsIndex(b, h.subBucketIndex(v, b))
}

func (h *Histogram) valueFromIndex(bucket int, sub int64) int64 {
	return sub << uint(bucket+h.unitMagnitude)
}

func (h *Histogram) valueAtIndex(index int) int64 {
	bucket := (index >> uint(h.subBucketHalfCountMag)) - 1
	sub := int64(index&(int(h.subBucketHalfCount)-1)) + h.subBucketHalfCount
	if bucket < 0 {
		sub -= h.subBucketHalfCount
		bucket = 0
	}
	return h.valueFromIndex(bucket, sub)
}

func (h *Histogram) sizeOfEquivalentRange(v int64) int64 {
	b := h.bucketIndex(v)
	sub := h.subBucketIndex(v, b)
	adjusted := b
	if sub >= h.subBucketCount {
		adjusted++
	}
	return 1 << uint(h.unitMagnitude+adjusted)
}

func (h *Histogram) lowestEquivalent(v int64) int64 {
	b := h.bucketIndex(v)
	return h.valueFromIndex(b, h.subBucketIndex(v, b))
}

// HighestEquivalent is the largest value counted with v.
func (h *Histogram) HighestEquivalent(v int64) int64 {
	return h.lowestEquivalent(v) + h.sizeOfEquivalentRange(v) - 1
}

func (h *Histogram) medianEquivalent(v int64) int64 {
	return h.lowestEquivalent(v) + h.sizeOfEquivalentRange(v)>>1
}

// Record is hdr_record_value: false for a value out of range.
func (h *Histogram) Record(v int64) bool {
	if v < 0 {
		return false
	}
	i := h.countsIndexFor(v)
	if i < 0 || i >= len(h.counts) {
		return false
	}
	h.counts[i]++
	h.totalCount++
	if v != 0 && v < h.minValue {
		h.minValue = v
	}
	if v > h.maxValue {
		h.maxValue = v
	}
	return true
}

// TotalCount is the number of values recorded.
func (h *Histogram) TotalCount() int64 { return h.totalCount }

// Max is hdr_max: the highest equivalent of the largest value.
func (h *Histogram) Max() int64 {
	if h.maxValue == 0 {
		return 0
	}
	return h.HighestEquivalent(h.maxValue)
}

// Min is hdr_min: 0 if a 0 was recorded, else the lowest equivalent of the
// smallest value.
func (h *Histogram) Min() int64 {
	if h.counts[0] > 0 {
		return 0
	}
	if h.minValue == math.MaxInt64 {
		return math.MaxInt64
	}
	return h.lowestEquivalent(h.minValue)
}

// ValueAtPercentile is hdr_value_at_percentile: the highest equivalent of
// the value the percentile's count reaches, the lowest at percentile 0.
func (h *Histogram) ValueAtPercentile(percentile float64) int64 {
	requested := percentile
	if requested > 100 {
		requested = 100
	}
	countAt := int64(requested/100*float64(h.totalCount) + 0.5)
	if countAt < 1 {
		countAt = 1
	}
	var v, toIdx int64
	for i, n := range h.counts {
		toIdx += n
		if toIdx >= countAt {
			v = h.valueAtIndex(i)
			break
		}
	}
	if percentile == 0 {
		return h.lowestEquivalent(v)
	}
	return h.HighestEquivalent(v)
}

// Mean is hdr_mean, with each value counted as its bucket's median.
func (h *Histogram) Mean() float64 {
	if h.totalCount == 0 {
		return 0
	}
	var total float64
	for i, n := range h.counts {
		if n != 0 {
			total += float64(n) * float64(h.medianEquivalent(h.valueAtIndex(i)))
		}
	}
	return total / float64(h.totalCount)
}

// Stddev is hdr_stddev.
func (h *Histogram) Stddev() float64 {
	if h.totalCount == 0 {
		return 0
	}
	mean := h.Mean()
	var dev float64
	for i, n := range h.counts {
		if n != 0 {
			d := float64(h.medianEquivalent(h.valueAtIndex(i))) - mean
			dev += d * d * float64(n)
		}
	}
	return math.Sqrt(dev / float64(h.totalCount))
}

// A Step is one stop of the percentile iteration.
type Step struct {
	Value           int64 // the highest equivalent value at the stop
	CumulativeCount int64
	Percentile      float64 // the percentile iterated to
}

// Percentiles is hdr_iter_percentile_init/next: the stops at percentiles
// 0, 50, 75, 87.5, ... with ticksPerHalfDistance stops each halving, and
// the last at 100.
func (h *Histogram) Percentiles(ticksPerHalfDistance int) []Step {
	var steps []Step
	if h.totalCount == 0 {
		return nil
	}
	countsIndex := -1
	cumulative := int64(0)
	var count, value int64
	basicNext := func() bool {
		if cumulative >= h.totalCount {
			return false
		}
		for {
			countsIndex++
			if countsIndex >= len(h.counts) {
				return false
			}
			count = h.counts[countsIndex]
			cumulative += count
			value = h.valueAtIndex(countsIndex)
			return true
		}
	}
	pctTo := 0.0
	seenLast := false
	for {
		if cumulative >= h.totalCount && countsIndex != -1 {
			if seenLast {
				break
			}
			seenLast = true
			steps = append(steps, Step{Value: h.HighestEquivalent(value), CumulativeCount: cumulative, Percentile: 100})
			continue
		}
		if countsIndex == -1 && !basicNext() {
			break
		}
		found := false
		for {
			current := 100.0 * float64(cumulative) / float64(h.totalCount)
			if count != 0 && pctTo <= current {
				steps = append(steps, Step{Value: h.HighestEquivalent(value), CumulativeCount: cumulative, Percentile: pctTo})
				temp := int64(math.Log(100/(100.0-pctTo))/math.Log(2)) + 1
				halfDistance := int64(math.Pow(2, float64(temp)))
				ticks := int64(ticksPerHalfDistance) * halfDistance
				pctTo += 100.0 / float64(ticks)
				found = true
				break
			}
			if !basicNext() {
				break
			}
		}
		if !found {
			break
		}
	}
	return steps
}
