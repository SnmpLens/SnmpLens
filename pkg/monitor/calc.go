package monitor

import (
	"slices"
	"strings"

	"SnmpLens/pkg/calc"
)

// Calc is a computed value a session works out at each round (pkg/calc).
type Calc struct {
	// Key stands where an OID does in its samples and its threshold.
	Key string
	// Name is what an alert calls it.
	Name    string
	Formula *calc.Formula
}

// polled is what a round asks for: the session's OIDs, then what its computed
// values read and it does not show. hidden are those: read, counted as an
// answer of the device, and neither stored nor drawn.
func (spec SessionSpec) polled() (oids []string, hidden map[string]bool) {
	if len(spec.Calcs) == 0 {
		return spec.OIDs, nil
	}
	oids, hidden = slices.Clone(spec.OIDs), map[string]bool{}
	asked := make(map[string]bool, len(oids))
	for _, oid := range oids {
		asked[strings.TrimPrefix(oid, ".")] = true
	}
	for _, c := range spec.Calcs {
		for _, oid := range c.Formula.OIDs() {
			if !asked[oid] {
				asked[oid], hidden[oid] = true, true
				oids = append(oids, oid)
			}
		}
	}
	return oids, hidden
}

// round is what one round read of one target, by OID.
type round struct {
	target  string
	read    map[string]calc.Reading
	latency int
}

// rounds sorts a round's readings by target, for the formulas.
type rounds []*round

func (rs *rounds) add(p Point) {
	var r *round
	if i := slices.IndexFunc(*rs, func(r *round) bool { return r.target == p.Target }); i >= 0 {
		r = (*rs)[i]
	} else {
		r = &round{target: p.Target, read: map[string]calc.Reading{}}
		*rs = append(*rs, r)
	}
	r.read[strings.TrimPrefix(p.OID, ".")] = calc.Reading{Value: p.Value, Delta: p.Delta, Rate: p.Rate, Err: p.Error}
	r.latency = max(r.latency, p.ResponseTimeMs)
}

// compute works the session's formulas out for each target. A value that has
// none yet, a rate in the first round or after an outage, is left out: stored,
// it would be read as a failure.
func (spec SessionSpec) compute(rs rounds, stamp string) (points []Point, samples []Sample) {
	for _, r := range rs {
		for _, c := range spec.Calcs {
			v, ok, err := c.Formula.Eval(func(oid string) (calc.Reading, bool) { got, found := r.read[oid]; return got, found })
			if !ok && err == nil {
				continue
			}
			p := Point{SessionID: spec.ID, Target: r.target, OID: c.Key, Timestamp: stamp, ResponseTimeMs: r.latency, SnmpType: calc.Type}
			if err != nil {
				p.Error = err.Error()
			} else {
				p.Value = &v
			}
			points = append(points, p)
			samples = append(samples, Sample{
				Target: r.target, OID: c.Key, Name: c.Name, Timestamp: stamp, Value: p.Value, Error: p.Error, Derived: true,
			})
		}
	}
	return points, samples
}
