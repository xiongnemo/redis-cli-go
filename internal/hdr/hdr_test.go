package hdr

import "testing"

// The values are what redis-cli 8.12's --vset-recall summary printed for
// recalls recorded as hundredths of a percent plus one (probed in CI).
func TestRecallSummary(t *testing.T) {
	for _, tc := range []struct {
		value               int64
		min, max, median    int64
		mean                float64
		lowestAt0, highest1 int64
	}{
		{10001, 9984, 10047, 10047, 10016, 9984, 10047}, // 99.83 100.46 100.46 100.15
		{401, 400, 401, 401, 401, 400, 401},             // 3.99 4.00 4.00 4.00
		{301, 300, 301, 301, 301, 300, 301},             // 2.99 3.00 3.00 3.00
	} {
		h := New(1, 10001, 2)
		for i := 0; i < 1000; i++ {
			h.Record(tc.value)
		}
		if got := h.Min(); got != tc.min {
			t.Errorf("%d: Min = %d, want %d", tc.value, got, tc.min)
		}
		if got := h.Max(); got != tc.max {
			t.Errorf("%d: Max = %d, want %d", tc.value, got, tc.max)
		}
		if got := h.ValueAtPercentile(50); got != tc.median {
			t.Errorf("%d: median = %d, want %d", tc.value, got, tc.median)
		}
		if got := h.Mean(); got != tc.mean {
			t.Errorf("%d: Mean = %v, want %v", tc.value, got, tc.mean)
		}
		if got := h.ValueAtPercentile(0); got != tc.lowestAt0 {
			t.Errorf("%d: percentile 0 = %d, want %d", tc.value, got, tc.lowestAt0)
		}
		if got := h.ValueAtPercentile(0.1); got != tc.highest1 {
			t.Errorf("%d: percentile 0.1 = %d, want %d", tc.value, got, tc.highest1)
		}
	}
}

// 8.12 printed Median 80.30% for a mix of 20% to 100% recalls.
func TestRecallMedianBucket(t *testing.T) {
	h := New(1, 10001, 2)
	h.Record(8001)
	if got := h.ValueAtPercentile(50); got != 8031 {
		t.Errorf("median = %d, want 8031", got)
	}
	if got := h.Min(); got != 8000 {
		t.Errorf("Min = %d, want 8000", got)
	}
	h.Record(2001)
	if got := h.Min(); got != 2000 { // 19.99%
		t.Errorf("Min = %d, want 2000", got)
	}
}
