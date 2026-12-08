package mib

import (
	"math"
	"testing"

	gm "github.com/gosnmp/gomib/mib"
)

// A declared SIZE is a number out of a MIB, and a MIB is a file the user drops
// in. The size this returns is an `int`, which is 32 bits on a 32-bit build: a
// SIZE above 2^31 must not come back NEGATIVE and reach make([]byte, n) — hence
// MaxInt32 rather than MaxInt, so the same file is refused everywhere. gomib's
// bounds can also be numbers above MaxInt64 and the symbolic MIN and MAX: none
// of those is a size either.
func TestGomibExactSizeRefusesWhatItCannotHold(t *testing.T) {
	signed := func(lo, hi int64) []gm.Range {
		return []gm.Range{{Min: gm.NewSignedRangeBound(lo), Max: gm.NewSignedRangeBound(hi)}}
	}
	cases := []struct {
		name  string
		sizes []gm.Range
		want  int
	}{
		{"SIZE (6)", signed(6, 6), 6},
		{"SIZE (0)", signed(0, 0), 0},
		{"a range", signed(1, 255), -1},
		{"no SIZE", nil, -1},
		{"two sizes", append(signed(4, 4), signed(16, 16)...), -1},
		{"negative", signed(-1, -1), -1},
		{"above MaxInt32", signed(math.MaxInt32+1, math.MaxInt32+1), -1},
		{"MaxInt64", signed(math.MaxInt64, math.MaxInt64), -1},
		{"unsigned, fits", []gm.Range{{Min: gm.NewUnsignedRangeBound(4), Max: gm.NewUnsignedRangeBound(4)}}, 4},
		{"unsigned above MaxInt64", []gm.Range{{Min: gm.NewUnsignedRangeBound(math.MaxUint64), Max: gm.NewUnsignedRangeBound(math.MaxUint64)}}, -1},
		{"MIN..MAX", []gm.Range{{Min: gm.RangeBound{Kind: gm.RangeBoundMin}, Max: gm.RangeBound{Kind: gm.RangeBoundMax}}}, -1},
	}
	for _, c := range cases {
		if got := gomibExactSize(c.sizes); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
