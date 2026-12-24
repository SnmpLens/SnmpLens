package storage

import (
	"fmt"
	"path/filepath"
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
