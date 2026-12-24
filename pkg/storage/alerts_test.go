package storage

import (
	"fmt"
	"strings"
	"testing"

	"SnmpLens/pkg/events"
)

const (
	downOID = ".1.3.6.1.6.3.1.1.5.3"
	upOID   = ".1.3.6.1.6.3.1.1.5.4"
	authOID = ".1.3.6.1.6.3.1.1.5.5"
)

func trapOf(source, oid, port string) events.Event {
	e := events.Event{Category: events.CategoryTrap, Kind: events.KindTrapReceived, Severity: "minor",
		TitleKey: "t", Source: source, OID: oid, Params: map[string]any{"trapOid": oid}}
	if port != "" {
		e.Params["ifIndex"] = port
	}
	return e
}

func reading(source, state, corr string) events.Event {
	e := events.Event{Category: events.CategoryThreshold, Kind: events.KindThresholdOpened, Severity: "major", State: state,
		TitleKey: "t", Source: source, OID: "1.3.6.1.4.1.9.1", DedupKey: "s|1.3|" + source, CorrID: corr}
	if state == events.StateResolved {
		e.Kind, e.Severity = events.KindThresholdResolved, "info"
	}
	return e
}

func TestWhatEndedByItselfIsNoAlert(t *testing.T) {
	st := newTestStorage(t)
	put := func(list ...events.Event) (last events.Event) {
		t.Helper()
		for _, e := range list {
			var err error
			if last, err = st.InsertEvent(e, ""); err != nil {
				t.Fatal(err)
			}
		}
		return last
	}
	alerts := func(sources ...string) string {
		t.Helper()
		list, err := st.OpenAlerts(sources)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range list {
			line := fmt.Sprintf("%s %d:", s.Source, s.Total)
			for _, a := range s.Newest {
				line += fmt.Sprintf(" %s%s×%d", strings.TrimPrefix(a.Event.OID, ".1.3.6.1.6.3.1.1."), a.Event.Params["ifIndex"], a.Count)
			}
			out = append(out, strings.ReplaceAll(line, "%!s(<nil>)", ""))
		}
		return strings.Join(out, "\n")
	}
	want := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s", what, got, want)
		}
	}

	put(trapOf("10.0.0.1", downOID, "3"), trapOf("10.0.0.1", downOID, "4"), trapOf("10.0.0.1", upOID, "3"))
	want("a port came back, the other did not", alerts("10.0.0.1"), "10.0.0.1 1: 5.34×1")
	put(trapOf("10.0.0.1", downOID, "3"), trapOf("10.0.0.2", upOID, "4"))
	want("down again; and another device's port says nothing of this one's", alerts("10.0.0.1", "10.0.0.2"),
		"10.0.0.1 2: 5.33×1 5.34×1")

	put(trapOf("10.0.0.3", authOID, ""), trapOf("10.0.0.3", authOID, ""), trapOf("10.0.0.3", downOID, ""), trapOf("10.0.0.3", upOID, ""))
	want("the same trap twice is one alert; a linkDown that names no port cannot be ended", alerts("10.0.0.3"),
		"10.0.0.3 2: 5.3×1 5.5×2")

	put(reading("core", events.StateOpen, "c1"), reading("core", events.StateResolved, "c1"), reading("edge", events.StateOpen, "c2"))
	want("a reading back in its band", alerts("core", "edge"), "edge 1: 1.3.6.1.4.1.9.1×1")

	last := put(trapOf("10.0.0.4", authOID, ""))
	if err := st.AckEvents([]string{last.ID}); err != nil {
		t.Fatal(err)
	}
	want("acknowledged", alerts("10.0.0.4"), "")
	want("of nobody", alerts(), "")

	for i := range 48 {
		put(trapOf("10.0.0.5", downOID, fmt.Sprint(i+1)))
	}
	list, err := st.OpenAlerts([]string{"10.0.0.5"})
	if err != nil || len(list) != 1 || list[0].Total != 48 || len(list[0].Newest) != maxAlertsShown ||
		list[0].Newest[0].Event.Params["ifIndex"] != "48" {
		t.Errorf("48 ports down: %+v, %v", list, err)
	}
}
