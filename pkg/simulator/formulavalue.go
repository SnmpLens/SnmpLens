package simulator

import (
	"fmt"
	"math"
	"strconv"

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
	switch r.typ {
	case gosnmp.OctetString:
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
	return fmt.Sprint(r.value(x))
}

func (r *formulaReading) text(v *liveView) string { return r.written(r.f.at(v, r.row)) }

func (r *formulaReading) check(t gosnmp.Asn1BER) error {
	if t != r.typ {
		return fmt.Errorf("this formula gives a %v, not a %v", r.typ, t)
	}
	return nil
}

// rateReading is a counter that grows by what a formula says.
type rateReading struct {
	of    *liveShape
	f     *formula
	row   int
	slot  int // among the device's
	start uint64
	swing Swing
	wide  bool
}

func (r *rateReading) read(c clock) any {
	v := settingsAt(r.of, c)
	n := r.start + uint64(v.st.tracks[r.slot].at(v.st.countedAt(v.now), r.swing))
	if r.wide {
		return n
	}
	return uint32(n)
}

func (r *rateReading) check(t gosnmp.Asn1BER) error {
	if want := map[bool]gosnmp.Asn1BER{true: gosnmp.Counter64, false: gosnmp.Counter32}[r.wide]; t != want {
		return fmt.Errorf("this counter is a %v, not a %v", want, t)
	}
	return nil
}
