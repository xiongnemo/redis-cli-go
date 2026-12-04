package cli

import (
	"math"
	"strconv"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/sds"
)

// The C library's number conversions, as redis-cli calls them: atoi and
// friends stop at the first byte that is not part of the number and give 0
// for none; strtol and friends say how far they got.

// cNumPrefix is the longest prefix of s strtol(s, &end, 10) reads: blanks,
// a sign, digits. It returns the digits (with sign) and where it stopped;
// stop is 0 when there are no digits.
func cNumPrefix(s string) (num string, stop int) {
	i := 0
	for i < len(s) && sds.IsSpace(s[i]) {
		i++
	}
	start := i
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	d := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == d {
		return "", 0
	}
	return s[start:i], i
}

// strtoll is strtoll(s, &end, 10): the value (clamped on overflow), how many
// bytes were used, and whether it overflowed (errno ERANGE).
func strtoll(s string) (v int64, used int, rangeErr bool) {
	num, stop := cNumPrefix(s)
	if stop == 0 {
		return 0, 0, false
	}
	v, err := strconv.ParseInt(strings.TrimPrefix(num, "+"), 10, 64)
	if err != nil {
		if strings.HasPrefix(num, "-") {
			return math.MinInt64, stop, true
		}
		return math.MaxInt64, stop, true
	}
	return v, stop, false
}

// strtoull is strtoull(s, &end, 10), which takes a minus sign as negation
// modulo 2^64.
func strtoull(s string) (v uint64, used int, rangeErr bool) {
	num, stop := cNumPrefix(s)
	if stop == 0 {
		return 0, 0, false
	}
	neg := strings.HasPrefix(num, "-")
	digits := strings.TrimLeft(num, "+-")
	u, err := strconv.ParseUint(digits, 10, 64)
	if err != nil {
		return math.MaxUint64, stop, true
	}
	if neg {
		u = -u
	}
	return u, stop, false
}

// atoll is atoll(3): strtoll without the errors, wrapping like the C
// library does on overflow (it clamps).
func atoll(s string) int64 {
	v, _, _ := strtoll(s)
	return v
}

// atoi is atoi(3): the int of strtol's result, truncated to 32 bits as glibc
// does ((int) strtol(...)).
func atoi(s string) int {
	return int(int32(atoll(s)))
}

// atof is atof(3): strtod without the errors.
func atof(s string) float64 {
	v, _ := strtod(s)
	return v
}

// strtod is strtod(s, &end): the value and how many bytes were used.
func strtod(s string) (float64, int) {
	i := 0
	for i < len(s) && sds.IsSpace(s[i]) {
		i++
	}
	start := i
	j := i
	if j < len(s) && (s[j] == '+' || s[j] == '-') {
		j++
	}
	rest := strings.ToLower(s[j:])
	switch {
	case strings.HasPrefix(rest, "infinity"):
		return signed(s[start:j], math.Inf(1)), j + 8
	case strings.HasPrefix(rest, "inf"):
		return signed(s[start:j], math.Inf(1)), j + 3
	case strings.HasPrefix(rest, "nan"):
		k := j + 3
		if k < len(s) && s[k] == '(' {
			if e := strings.IndexByte(s[k:], ')'); e >= 0 {
				k += e + 1
			}
		}
		return math.NaN(), k
	case strings.HasPrefix(rest, "0x"):
		return hexFloat(s, start, j)
	}
	k := j
	digits := 0
	for k < len(s) && s[k] >= '0' && s[k] <= '9' {
		k++
		digits++
	}
	if k < len(s) && s[k] == '.' {
		k++
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
			digits++
		}
	}
	if digits == 0 {
		return 0, 0
	}
	if k < len(s) && (s[k] == 'e' || s[k] == 'E') {
		e := k + 1
		if e < len(s) && (s[e] == '+' || s[e] == '-') {
			e++
		}
		ed := e
		for e < len(s) && s[e] >= '0' && s[e] <= '9' {
			e++
		}
		if e > ed {
			k = e
		}
	}
	v, err := strconv.ParseFloat(s[start:k], 64)
	if err != nil {
		// Out of range: ParseFloat gives ±Inf or 0 as strtod does.
		return v, k
	}
	return v, k
}

func signed(sign string, v float64) float64 {
	if sign == "-" {
		return -v
	}
	return v
}

func hexFloat(s string, start, j int) (float64, int) {
	k := j + 2
	digits := 0
	for k < len(s) && sds.IsXDigit(s[k]) {
		k++
		digits++
	}
	if k < len(s) && s[k] == '.' {
		k++
		for k < len(s) && sds.IsXDigit(s[k]) {
			k++
			digits++
		}
	}
	if digits == 0 {
		// Just the "0".
		return 0, j + 1
	}
	mant := s[start:k]
	exp := "p0"
	if k < len(s) && (s[k] == 'p' || s[k] == 'P') {
		e := k + 1
		if e < len(s) && (s[e] == '+' || s[e] == '-') {
			e++
		}
		ed := e
		for e < len(s) && s[e] >= '0' && s[e] <= '9' {
			e++
		}
		if e > ed {
			exp = s[k:e]
			k = e
		}
	}
	v, _ := strconv.ParseFloat(mant+exp, 64)
	return v, k
}
