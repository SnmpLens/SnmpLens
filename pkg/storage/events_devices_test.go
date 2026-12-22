package storage

import (
	"slices"
	"testing"

	"SnmpLens/pkg/events"
)

// The journal asked for certain devices gives theirs and no other's: a trap by
// the address it came from, anything else by the target it names.
func TestEventsOfCertainDevices(t *testing.T) {
	st := newTestStorage(t)
	add := func(category, source, oid string) {
		t.Helper()
		if _, err := st.InsertEvent(events.Event{
			Ts: "2026-12-22T10:00:00Z", Category: category, Kind: category + ".x", Severity: "minor",
			Source: source, OID: oid, TitleKey: "k", Summary: category + " " + source,
		}, ""); err != nil {
			t.Fatal(err)
		}
	}
	add(events.CategoryTrap, "10.0.0.5", ".1.3.6.1.6.3.1.1.5.3")
	add(events.CategoryReachability, "10.0.0.5:1161", "")
	add(events.CategoryReachability, "10.0.0.5", "")               // the same host at another port: another target
	add(events.CategoryTrap, "10.0.0.55", ".1.3.6.1.6.3.1.1.5.30") // contains the address, and is another's
	add(events.CategoryThreshold, "10.0.0.5:1161", "1.3.6.1.2.1.2.2.1.8.3")
	add(events.CategorySystem, "", "")

	got := func(f events.Filter) []string {
		t.Helper()
		page, err := st.QueryEvents(f)
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != len(page.Items) {
			t.Errorf("%d counted and %d given", page.Total, len(page.Items))
		}
		out := []string{}
		for _, e := range page.Items {
			out = append(out, e.Summary)
		}
		slices.Sort(out)
		return out
	}
	mine := events.Filter{Sources: []string{"10.0.0.5:1161"}, TrapSources: []string{"10.0.0.5"}}
	want := []string{"reachability 10.0.0.5:1161", "threshold 10.0.0.5:1161", "trap 10.0.0.5"}
	if g := got(mine); !slices.Equal(g, want) {
		t.Errorf("the device's events: %v, want %v", g, want)
	}
	for under, want := range map[string][]string{
		"1.3.6.1.6.3.1.1.5.3": {"trap 10.0.0.5"},
		"1.3.6.1.6.3":         {"trap 10.0.0.5"},
		".1.3.6.1.2.1.2.2":    {"threshold 10.0.0.5:1161"},
		"1.3.6.1.2.1.2.2.1.8": {"threshold 10.0.0.5:1161"},
		"1.3.6.1.4.1":         {},
	} {
		f := mine
		f.Under = under
		if g := got(f); !slices.Equal(g, want) {
			t.Errorf("under %s: %v, want %v", under, g, want)
		}
	}
	if g := got(events.Filter{Under: "1.3.6.1.6.3.1.1.5.3"}); !slices.Equal(g, []string{"trap 10.0.0.5"}) {
		t.Errorf("an arc is read as the beginning of another: %v", g)
	}
}
