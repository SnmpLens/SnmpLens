package simulator

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/gosnmp/gosnmp"
)

// formulaReading is a value worked out from what the device is set to.
type formulaReading struct {
	of  *liveShape
	f   *formula
	row int
	typ gosnmp.Asn1BER
	// words are what an OCTET STRING says for a number, and decimals how many
	// it is written with when it says the number.
	words    map[int]string
	decimals int
	// octets is how many octets it says the number in, bit by bit, unless it is 0.
	octets int
	// times is what a number is multiplied by, unless it is 0, and most what it is
	// kept under, unless it is: a share in percent said in kilobytes.
	times, most float64
	// oid and name are the object's, name as its file calls it, and states
	// those of the control or the computed value it is, if it is just that.
	oid, name string
	states    []State
}

// settingsAt is what a value of of reads at c: the device's settings, or its
// model's where no agent answers.
func settingsAt(of *liveShape, c clock) *liveView {
	if c.live != nil {
		return c.live
	}
	return of.rest.view(of.rest.started.Add(c.now.Sub(c.started)))
}

func (r *formulaReading) read(c clock) any { return r.value(r.f.at(settingsAt(r.of, c), r.row)) }

// value is x as the object says it.
func (r *formulaReading) value(x float64) any {
	if r.times != 0 {
		x *= r.times
	}
	if r.most > 0 {
		x = min(max(x, 0), r.most)
	}
	switch r.typ {
	case gosnmp.OctetString:
		if r.octets > 0 {
			return binary.BigEndian.AppendUint64(nil, uint64(max(x, 0)))[8-r.octets:]
		}
		if w, ok := r.words[int(math.Round(x))]; ok {
			return w
		}
		return strconv.FormatFloat(x, 'f', r.decimals, 64)
	case gosnmp.Integer:
		return int(min(max(math.Round(x), math.MinInt32), math.MaxInt32))
	case gosnmp.Counter64:
		return uint64(min(max(math.Round(x), 0), 1<<62))
	}
	return uint32(min(max(math.Round(x), 0), math.MaxUint32))
}

// written is x as the page writes it: "failed(4)" for a state.
func (r *formulaReading) written(x float64) string {
	for _, s := range r.states {
		if r.typ == gosnmp.Integer && float64(s.Value) == x {
			return fmt.Sprintf("%s(%d)", s.Name, s.Value)
		}
	}
	return shown(r.typ, r.value(x))
}

func (r *formulaReading) text(v *liveView) string { return r.written(r.f.at(v, r.row)) }

func (r *formulaReading) check(t gosnmp.Asn1BER) error {
	if t != r.typ {
		return fmt.Errorf("this formula gives a %v, not a %v", r.typ, t)
	}
	return nil
}

// formulaAt is a formula worked out for a row.
type formulaAt struct {
	f   *formula
	row int
}

// rateReading is a counter that grows by what formulas say: by scale times their
// sum, and what is fixed, a second.
type rateReading struct {
	of    *liveShape
	sum   []formulaAt
	fixed float64
	scale float64
	slot  int // among the shape's
	start uint64
	swing Swing
	wide  bool
	// whole is an INTEGER that counts all the same (IntegerCounter).
	whole bool
}

// newRate is a counter of the device of is the shape of.
func newRate(r rateReading) *rateReading {
	r.slot = len(r.of.rates)
	r.of.rates = append(r.of.rates, &r)
	return &r
}

func (r *rateReading) rate(v *liveView) float64 {
	x := r.fixed
	for _, a := range r.sum {
		x += min(max(a.f.at(v, a.row), 0), maxCustomRate)
	}
	return x * r.scale
}

// follows says that one of the controls that are true in which is one the
// counter's rate depends on.
func (r *rateReading) follows(which []bool) bool {
	for _, a := range r.sum {
		for i := range a.f.controls {
			if which[i] {
				return true
			}
		}
	}
	return false
}

// arrives is when the last of the controls its rate depends on does, zero when none
// is on its way.
func (r *rateReading) arrives(ends []time.Time) (last time.Time) {
	for _, a := range r.sum {
		for i := range a.f.controls {
			if ends[i].After(last) {
				last = ends[i]
			}
		}
	}
	return last
}

func (r *rateReading) read(c clock) any {
	v := settingsAt(r.of, c)
	if v.st.of != r.of {
		v = r.of.latest.Load().view(v.now)
	}
	n := r.start + uint64(v.st.tracks[r.slot].at(v.st.countedAt(v.now), r.swing))
	switch {
	case r.wide:
		return n
	case r.whole:
		return int(n % (1 << 31))
	}
	return uint32(n)
}

func (r *rateReading) check(t gosnmp.Asn1BER) error {
	want := gosnmp.Counter32
	switch {
	case r.wide:
		want = gosnmp.Counter64
	case r.whole:
		want = gosnmp.Integer
	}
	if t != want {
		return fmt.Errorf("this counter is a %v, not a %v", want, t)
	}
	return nil
}
