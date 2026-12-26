package snmp

import (
	"context"
	"testing"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"

	"github.com/gosnmp/gosnmp"
)

// A walk asks for as many values at once as it is told, and reads the same whatever that is:
// some devices leave a request for fifty unanswered (issue #388).
func TestAWalkAsksForAsManyAtOnceAsItIsTold(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24"})
	c := NewClient()
	asks := func(reps int) SnmpRequest {
		r := pageRequest(d, "v2c", ifEntry)
		r.Repetitions = reps
		return r
	}
	requests := func(do func()) int {
		before := d.Stats().Packets
		do()
		return int(d.Stats().Packets - before)
	}
	var whole int
	walked := func(reps int) (n int) {
		return requests(func() {
			res := c.WalkWatched(asks(reps), nil, nil)[0]
			if res.Error != "" {
				t.Fatalf("%d at once: %s", reps, res.Error)
			}
			list := res.Result.Value.([]*Result)
			if whole == 0 {
				whole = len(list)
			}
			if len(list) != whole {
				t.Errorf("%d at once: %d objects, not %d", reps, len(list), whole)
			}
		})
	}
	none := walked(0)
	if whole < 300 {
		t.Fatalf("a table of %d objects says little", whole)
	}
	// The last request is the one that finds the end.
	for _, reps := range []int{50, 10, 1, 100} {
		if got, want := walked(reps), whole/reps+1; got != want {
			t.Errorf("%d at once: %d requests for %d objects, not %d", reps, got, whole, want)
		}
	}
	if none != whole/walkRepetitions+1 {
		t.Errorf("told nothing, %d requests", none)
	}

	// What every other walk goes through, and what an agent reads by pages.
	if got := requests(func() {
		if err := c.Record(context.Background(), asks(10), []string{ifEntry}, func(gosnmp.SnmpPDU) error { return nil }); err != nil {
			t.Error(err)
		}
	}); got != whole/10+1 {
		t.Errorf("a recording: %d requests", got)
	}
	if got := requests(func() {
		page, more, err := c.WalkPage(context.Background(), asks(10), "", 25)
		if err != nil || len(page) != 25 || !more {
			t.Errorf("%d, %v, %v", len(page), more, err)
		}
	}); got != 3 {
		t.Errorf("a page of 25: %d requests", got)
	}
	columns := []string{ifEntry + ".1", ifEntry + ".2", ifEntry + ".3", ifEntry + ".4"}
	all, _, err := c.TableRows(context.Background(), asks(0), columns, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, reps := range []int{8, 3, 1} {
		rows, _, err := c.TableRows(context.Background(), asks(reps), columns, "", 100)
		if err != nil || len(rows) != len(all) || len(rows[0].Cells) != len(columns) {
			t.Errorf("%d at once: %d rows, not %d, %v", reps, len(rows), len(all), err)
		}
	}
}
