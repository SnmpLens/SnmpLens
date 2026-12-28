package native

import (
	"math"
	"strconv"
	"time"

	"SnmpLens/internal/app"
)

// knownTargets is the target list as the pages that name devices last read it.
type knownTargets struct {
	book   *app.TargetBook
	bookAt time.Time
}

// targetsNow reads the targets again when they were read a while ago: whichever page is
// opened first has them.
func (u *ui) targetsNow(gtx C) {
	if p := &u.known; p.book == nil || gtx.Now.Sub(p.bookAt) > 3*time.Second {
		p.book, p.bookAt = u.app.Targets(), gtx.Now
	}
}

// cadence is formatCadence: a poll period as an operator reads one.
func cadence(ms int) string {
	n := float64(ms)
	if n < 1000 {
		return strconv.Itoa(int(math.Round(n))) + " ms"
	}
	fixed := func(v float64, digits int) string {
		p := math.Pow(10, float64(digits))
		return strconv.FormatFloat(math.Round(v*p)/p, 'f', -1, 64)
	}
	s := n / 1000
	if s < 60 {
		return fixed(s, map[bool]int{true: 1, false: 0}[s < 10]) + " s"
	}
	m := s / 60
	if m < 60 {
		return fixed(m, map[bool]int{true: 1, false: 0}[m < 10]) + " min"
	}
	return fixed(m/60, 1) + " h"
}
