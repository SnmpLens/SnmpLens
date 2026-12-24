package storage

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A chart of a month is drawn from steps, and each says what the average
// hides: the minute the port was full.
func TestASeriesIsReadInSteps(t *testing.T) {
	s, err := Init(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	id, err := s.CreateSession("s", "1.1,1.2", []string{"a"}, 60000, "v2c", at.Format(time.RFC3339), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var points []DataPoint
	for i := range 20 {
		for n, oid := range []string{"1.1", "1.2"} {
			v, r := float64(i), float64(10*(i%10))
			p := DataPoint{SessionID: id, Target: "a", OID: oid, Timestamp: at.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano), Value: &v, Rate: &r}
			if n == 1 && i == 3 {
				p.Value, p.Rate, p.Error = nil, nil, "timeout"
			}
			points = append(points, p)
		}
	}
	s.QueueDataPoints(points)
	s.flushBatch()
	iso := func(m int) string { return at.Add(time.Duration(m) * time.Minute).Format(time.RFC3339) }

	got, err := s.QuerySeries(id, []string{"1.1"}, iso(0), iso(20), 600)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d steps of ten minutes in twenty: %+v", len(got), got)
	}
	b := got[0]
	if b.Timestamp != iso(0) || b.OID != "1.1" || b.Count != 10 || *b.AvgValue != 4.5 || *b.MinValue != 0 || *b.MaxValue != 9 ||
		*b.AvgRate != 45 || *b.MinRate != 0 || *b.MaxRate != 90 {
		t.Errorf("the first step: %s", show(b))
	}
	if got, _ = s.QuerySeries(id, []string{"1.1", "1.2"}, iso(0), iso(5), 600); len(got) != 2 || got[1].ErrorCount != 1 {
		t.Errorf("two series, one of them missing a reading: %+v", got)
	}
	if got, err = s.QuerySeries(id, nil, iso(0), iso(20), 600); err != nil || len(got) != 0 {
		t.Errorf("no series asked: %+v, %v", got, err)
	}
	if got, err = s.QuerySeries(id, []string{"1.1"}, iso(0), iso(20), 0); err != nil || len(got) != 20 {
		t.Errorf("steps of nothing are of a second: %d, %v", len(got), err)
	}
}

func show(b Bucket) string {
	return fmt.Sprintf("%s ×%d value %v/%v/%v rate %v/%v/%v", b.Timestamp, b.Count, *b.AvgValue, *b.MinValue, *b.MaxValue, *b.AvgRate, *b.MinRate, *b.MaxRate)
}

// A port that went down for one reading out of ten is in both states during
// that step, and the reading that failed in neither.
func TestStatesAreCountedInSteps(t *testing.T) {
	s, err := Init(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	id, err := s.CreateSession("s", "1.1", []string{"a"}, 60000, "v2c", at.Format(time.RFC3339), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var points []DataPoint
	for i := range 20 {
		v := 1.0
		p := DataPoint{SessionID: id, Target: "a", OID: "1.1", Timestamp: at.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano), Value: &v}
		switch i {
		case 3:
			v = 2
		case 4:
			p.Value, p.Error = nil, "timeout"
		case 5:
			p.Value = nil // a text
		}
		points = append(points, p)
	}
	s.QueueDataPoints(points)
	s.flushBatch()
	iso := func(m int) string { return at.Add(time.Duration(m) * time.Minute).Format(time.RFC3339) }
	said := func(bs []StateBucket) (out []string) {
		for _, b := range bs {
			state := "none"
			if b.State != nil {
				state = fmt.Sprint(*b.State)
			}
			out = append(out, fmt.Sprintf("%s %s ×%d, %d failed", b.Timestamp[11:16], state, b.Count, b.Errors))
		}
		return out
	}
	for _, c := range []struct {
		states bool
		want   []string
	}{
		{true, []string{"10:00 none ×2, 1 failed", "10:00 1 ×7, 0 failed", "10:00 2 ×1, 0 failed", "10:10 1 ×10, 0 failed"}},
		{false, []string{"10:00 none ×10, 1 failed", "10:10 none ×10, 0 failed"}},
	} {
		got, err := s.QueryStates(id, []string{"1.1"}, iso(0), iso(20), 600, c.states)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(said(got), c.want) {
			t.Errorf("states %v: %q, want %q", c.states, said(got), c.want)
		}
	}
	if got, err := s.QueryStates(id, nil, iso(0), iso(20), 600, true); err != nil || len(got) != 0 {
		t.Errorf("no series asked: %+v, %v", got, err)
	}
}
