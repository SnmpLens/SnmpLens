package native

import (
	"math"
	"testing"
	"time"

	"SnmpLens/pkg/storage"
)

var noon = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func figures3(vs ...float64) []sample {
	var out []sample
	for i, v := range vs {
		s := sample{at: noon.Add(time.Duration(i) * time.Minute), n: 1}
		if !math.IsNaN(v) {
			s.v = ptr(v)
		}
		out = append(out, s)
	}
	return out
}

func TestAStepIsRoundAndCoversTheSpan(t *testing.T) {
	for _, c := range []struct {
		span, atLeast time.Duration
		n             int
		want          time.Duration
	}{
		{5 * time.Minute, time.Second, 300, time.Second},
		{6 * time.Hour, 10 * time.Second, 300, 2 * time.Minute},
		{24 * time.Hour, time.Minute, 300, 5 * time.Minute},
		{30 * 24 * time.Hour, time.Minute, 300, 3 * time.Hour},
		{time.Hour, 5 * time.Minute, 300, 5 * time.Minute}, // never finer than the readings
		{10000 * 24 * time.Hour, time.Minute, 300, 24 * time.Hour},
	} {
		if got := niceStep(c.span, c.atLeast, c.n); got != c.want {
			t.Errorf("%v from %v in %d steps is %v, want %v", c.span, c.atLeast, c.n, got, c.want)
		}
	}
}

// What the database gave is continued by what was read since, in the step it
// falls in: the last step was read half way through.
func TestTheHistoryIsContinuedByTheReadings(t *testing.T) {
	bucket := func(min int, avg, lo, hi float64, n int) storage.Bucket {
		return storage.Bucket{OID: "1.3", Timestamp: noon.Add(time.Duration(min) * time.Minute).Format(time.RFC3339),
			AvgValue: &avg, MinValue: &lo, MaxValue: &hi, Count: n}
	}
	p := &past{to: noon.Add(10*time.Minute + 30*time.Second), step: 5 * time.Minute}
	p.take([]storage.Bucket{bucket(0, 10, 5, 15, 5), bucket(5, 20, 18, 22, 5), bucket(10, 30, 30, 30, 1)})
	live := []point{
		{at: noon.Add(10 * time.Minute), value: ptr(30)}, // the database has it
		{at: noon.Add(11 * time.Minute), value: ptr(50)},
		{at: noon.Add(12 * time.Minute), err: "timeout"},
		{at: noon.Add(16 * time.Minute), value: ptr(7)},
	}
	r := reading{oid: "1.3", points: live}
	got := samplesOf(r, false, p, noon)
	if len(got) != 4 {
		t.Fatalf("%d steps, want 4: %+v", len(got), got)
	}
	if *got[2].v != 40 || *got[2].lo != 30 || *got[2].hi != 50 || got[2].n != 2 {
		t.Errorf("the step both know: %v from %v to %v of %d", *got[2].v, *got[2].lo, *got[2].hi, got[2].n)
	}
	if *got[3].v != 7 || got[3].lo != nil {
		t.Errorf("a step of one reading has a spread: %+v", got[3])
	}
	if want := noon.Add(150 * time.Second); !got[0].at.Equal(want) {
		t.Errorf("a step is drawn at %v, want its middle %v", got[0].at, want)
	}
	// The steps read are not written into.
	if again := samplesOf(r, false, p, noon); *again[2].v != 40 {
		t.Errorf("drawn twice, the step is %v", *again[2].v)
	}

	// The readings held going back far enough, they are what is drawn, with
	// one before so that the curve comes in from the edge.
	if got := samplesOf(r, false, p, noon.Add(11*time.Minute)); len(got) != 4 || *got[0].v != 30 {
		t.Errorf("readings that reach back give %+v", got)
	}
	// A session younger than the period has nothing in the database that is
	// not held.
	young := &past{to: p.to, step: 5 * time.Minute}
	young.take([]storage.Bucket{bucket(10, 30, 30, 30, 1)})
	if got := samplesOf(r, false, young, noon.Add(-time.Hour)); len(got) != 4 || *got[1].v != 50 {
		t.Errorf("a young session is drawn in steps: %+v", got)
	}
}

func TestACurveIsBrokenWhereNothingWasRead(t *testing.T) {
	ss := figures3(1, 2, 3, 4)
	ss[3].at = ss[2].at.Add(3 * time.Hour)
	if got := withGaps(ss, time.Minute); len(got) != 5 || got[3].v != nil {
		t.Errorf("a night without a reading is drawn across: %+v", got)
	}
	// A session that cannot keep up reads every two minutes, not every one.
	slow := figures3(1, 2, 3, 4, 5)
	for i := range slow {
		slow[i].at = noon.Add(time.Duration(i) * 5 * time.Minute)
	}
	if got := withGaps(slow, time.Minute); len(got) != 5 {
		t.Errorf("a slow session is drawn in pieces: %d samples", len(got))
	}
}

func TestBarsGatherTheirReadings(t *testing.T) {
	got := barred(figures3(2, 4, math.NaN(), 6, 10), 2*time.Minute)
	if len(got) != 3 || *got[0].v != 3 || *got[1].v != 6 || *got[2].v != 10 {
		t.Fatalf("bars: %+v", got)
	}
}

// Two devices are never read at the same instant: each line stands on the
// others as they are then.
func TestStackedLinesStandOnOneAnother(t *testing.T) {
	a := figures3(10, 20, 30)
	b := figures3(1, 3)
	for i := range b {
		b[i].at = b[i].at.Add(30 * time.Second)
	}
	got := stackedOn([]line{{points: a}, {points: b}})
	if len(got[0].points) != 5 || len(got[1].points) != 5 {
		t.Fatalf("lines of %d and %d", len(got[0].points), len(got[1].points))
	}
	top := got[1].points[1] // half a minute in: 15, then 1 on it
	if *top.v != 16 || *top.own != 1 || top.base != 15 {
		t.Errorf("the second line at its reading: %v, itself %v, on %v", *top.v, *top.own, top.base)
	}
	if got[1].points[0].v != nil {
		t.Error("a line starts before its first reading")
	}
	if a[0].own != nil {
		t.Error("the samples given were written into")
	}
}

func TestASummaryWeighsItsSteps(t *testing.T) {
	ss := []sample{{at: noon.Add(-time.Hour), v: ptr(1000), n: 1},
		{at: noon, v: ptr(10), lo: ptr(1), hi: ptr(19), n: 9}, {at: noon.Add(time.Minute), v: ptr(20), n: 1}, {at: noon.Add(2 * time.Minute)}}
	got := summaryOf(ss, noon)
	if got.n != 10 || got.avg != 11 || got.lo != 1 || got.hi != 20 {
		t.Errorf("summary: %+v", got)
	}
	if s := summaryOf(nil, noon); s.n != 0 {
		t.Errorf("of nothing: %+v", s)
	}
}
