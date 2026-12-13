package store

import (
	"fmt"
	"strings"
)

// base62Digits is strictly ordered by ASCII byte value ('0'<'9'<'A'<'Z'<'a'<'z'),
// ensuring SQLite ORDER BY sort_key ASC matches lexicographical comparison.
const base62Digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var digitIndex [128]int

func init() {
	for i := range digitIndex {
		digitIndex[i] = -1
	}
	for i := 0; i < len(base62Digits); i++ {
		digitIndex[base62Digits[i]] = i
	}
}

func idxOf(b byte) int {
	if int(b) < len(digitIndex) && digitIndex[b] >= 0 {
		return digitIndex[b]
	}
	return 0
}

// KeyBetween returns a base-62 fractional-indexing sort key k such that:
//   - if a != "", a < k
//   - if b != "", k < b
//
// Passing ("", "") returns the initial key "V" (middle of the alphabet).
// Keys never end with '0' so there is always room to insert before any key.
func KeyBetween(a, b string) string {
	if a != "" && b != "" && a >= b {
		panic(fmt.Sprintf("store.KeyBetween: invalid order %q >= %q", a, b))
	}
	if a == "" && b == "" {
		return "V"
	}

	const base = len(base62Digits) // 62

	// Walk position by position until we find a gap between a[i] and b[i].
	var out strings.Builder
	for i := 0; ; i++ {
		lo := 0
		if i < len(a) {
			lo = idxOf(a[i])
		}
		hi := base
		if b != "" {
			if i < len(b) {
				hi = idxOf(b[i])
			} else {
				// b is shorter than or equal to the shared prefix; impossible if a < b.
				hi = 0
			}
		}

		// When a == "" (prepend before b), look for the first non-zero digit in b.
		if a == "" {
			if hi > 1 {
				mid := hi / 2
				out.WriteByte(base62Digits[mid])
				return out.String()
			}
			// hi is 0 or 1: emit '0' and continue to the next position;
			// if hi == 1 we are already strictly < b as soon as we add a non-zero digit.
			out.WriteByte(base62Digits[0])
			if hi == 1 {
				out.WriteByte(base62Digits[base/2])
				return out.String()
			}
			continue
		}

		// When b == "" (append after a), increment if there's room below max digit.
		if b == "" {
			if i >= len(a) {
				out.WriteByte(base62Digits[base/2])
				return out.String()
			}
			if lo < base-1 {
				// Take a step toward the upper half for long append runs.
				next := lo + 1
				if i == len(a)-1 && lo+1 < base {
					next = lo + 1
				}
				out.WriteByte(base62Digits[next])
				return out.String()
			}
			out.WriteByte(base62Digits[lo])
			continue
		}

		// Both a and b are present and a < b.
		if hi-lo > 1 {
			mid := (lo + hi) / 2
			out.WriteByte(base62Digits[mid])
			return out.String()
		}

		// Digits are equal or adjacent (hi - lo <= 1):
		// Copy lo and keep going. If hi == lo+1, then any suffix > a[i+1:] works,
		// so we treat b as unbounded from the next position onward.
		out.WriteByte(base62Digits[lo])
		if hi == lo+1 {
			b = ""
		}
	}
}
