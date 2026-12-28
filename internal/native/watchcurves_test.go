package native

import (
	"testing"
	"time"

	"SnmpLens/pkg/storage"
)

// A question about lines that just came on screen leaves the curves already read as they
// are: it did not ask for them.
func TestACurveIsNotEmptiedByAQuestionAboutOthers(t *testing.T) {
	s := newShell(t, 1200)
	at := time.Now()
	one := 1.0
	curves := &s.u.watching.curves
	session := &storage.Session{ID: "s"}
	value := func(reading string) *watchedValue {
		return &watchedValue{session: session, curveOf: curveOf{reading, "10.0.0.1"}}
	}
	s.app.fakeDash.steps = func(oid, from, to string, _ int) []storage.Bucket {
		return []storage.Bucket{{Target: "10.0.0.1", OID: oid, Timestamp: at.UTC().Format(time.RFC3339Nano), AvgValue: &one, Count: 1}}
	}
	drawn := func(readings ...string) (n int) {
		s.gtx.Now = at
		for _, r := range readings {
			if values, ok := s.u.curveOver(s.gtx, value(r), lastFor(time.Hour), false); ok && len(values) == 1 {
				n++
			}
		}
		s.u.readCurves(s.gtx)
		return n
	}
	drawn("1.1")
	s.settle("the first curve", func() bool { return curves.flying == 0 })
	if n := drawn("1.1", "1.2"); n != 1 {
		t.Fatalf("%d curves drawn, want the first", n)
	}
	s.settle("the second", func() bool { return curves.flying == 0 })
	if n := drawn("1.1", "1.2"); n != 2 {
		t.Errorf("%d curves drawn once both were read", n)
	}
	if asked := s.app.fakeDash.readings(); len(asked) != 2 || asked[1] != "s [1.2] 60s" {
		t.Errorf("asked %q", asked)
	}
}
