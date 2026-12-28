package incidents

import (
	"errors"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
)

func trap(oid string, params map[string]any) events.Event {
	return events.Event{ID: "e", Category: events.CategoryTrap, Kind: events.KindTrapReceived, State: events.StateOneshot,
		Source: "10.0.0.7", OID: oid, DedupKey: "trap|10.0.0.7|" + oid, Params: params}
}

// Two events are of the same kind when somebody would say that it is the same thing again.
func TestWhatIsOfTheSameKind(t *testing.T) {
	const down, up = ".1.3.6.1.6.3.1.1.5.3", ".1.3.6.1.6.3.1.1.5.4"
	reading := func(state, kind, corr string) events.Event {
		return events.Event{Category: events.CategoryThreshold, Kind: kind, State: state, Source: "10.0.0.7", OID: "1.2.3",
			DedupKey: "threshold|s|10.0.0.7|1.2.3", CorrID: corr}
	}
	pairs := []notify.TrapPair{{Start: "1.9.1", End: "1.9.2", Object: "1.9.3"}}
	peer := func(ip string) func() []string {
		return func() []string { return []string{"1.3.6.1.2.1.1.3.0", ".1.9.3." + ip} }
	}
	of := func(e events.Event) Subject { return SubjectOf(e, nil, nil) }

	for name, c := range map[string]struct {
		a, b         Subject
		same         bool
		phaseA, both string // what each says of its beginning or its end
	}{
		"a port that falls and comes back":    {of(trap(down, map[string]any{"ifIndex": 3.0})), of(trap(up, map[string]any{"ifIndex": "3"})), true, Begins, Ends},
		"two ports":                           {of(trap(down, map[string]any{"ifIndex": 3.0})), of(trap(down, map[string]any{"ifIndex": 4.0})), false, Begins, Begins},
		"a port nobody can name":              {of(trap(down, nil)), of(trap(down, nil)), true, "", ""},
		"the same trap again":                 {of(trap("1.5.5", nil)), of(trap("1.5.5", nil)), true, "", ""},
		"another trap":                        {of(trap("1.5.5", nil)), of(trap("1.5.6", nil)), false, "", ""},
		"the same reading, another day":       {of(reading(events.StateOpen, events.KindThresholdOpened, "c1")), of(reading(events.StateResolved, events.KindThresholdResolved, "c2")), true, Begins, Ends},
		"a reading nobody watches any more":   {of(reading(events.StateOpen, events.KindThresholdOpened, "c1")), of(reading(events.StateResolved, events.KindThresholdUnwatched, "c1")), true, Begins, ""},
		"a pair the rules give, of one peer":  {SubjectOf(trap("1.9.1", nil), pairs, peer("10.1.1.1")), SubjectOf(trap("1.9.2", nil), pairs, peer("10.1.1.1")), true, Begins, Ends},
		"a pair the rules give, of two peers": {SubjectOf(trap("1.9.1", nil), pairs, peer("10.1.1.1")), SubjectOf(trap("1.9.2", nil), pairs, peer("10.1.1.2")), false, Begins, Ends},
		"what a device refused, twice":        {of(events.Event{ID: "a", Kind: "operation.failed", Source: "h", OID: "1"}), of(events.Event{ID: "b", Kind: "operation.failed", Source: "h", OID: "1"}), true, "", ""},
		"what is of no device":                {of(events.Event{ID: "a", Kind: "system.info"}), of(events.Event{ID: "b", Kind: "system.info"}), false, "", ""},
	} {
		if (c.a.Key == c.b.Key) != c.same || c.a.Phase != c.phaseA || c.b.Phase != c.both {
			t.Errorf("%s: %+v and %+v", name, c.a, c.b)
		}
		if c.a.Key == "" || c.a.Repeats == strings.HasPrefix(c.a.Key, "event|") {
			t.Errorf("%s: %+v", name, c.a)
		}
	}
}

func TestWhatMayBeWrittenOfAnIncident(t *testing.T) {
	d, err := Draft{Title: "  Port 3 ", Severity: "major", Note: " a "}.Check()
	if err != nil || d.Title != "Port 3" || d.Note != "a" || d.Severity != "major" {
		t.Errorf("%+v, %v", d, err)
	}
	for _, c := range []struct {
		draft Draft
		want  error
	}{
		{Draft{Title: " "}, ErrNoTitle},
		{Draft{Title: strings.Repeat("é", MaxTitle)}, nil},
		{Draft{Title: strings.Repeat("é", MaxTitle+1)}, ErrTooLong},
		{Draft{Title: "a", Note: strings.Repeat("a", MaxText+1)}, ErrTooLong},
		{Draft{Title: "a", Events: make([]string, MaxEvents+1)}, ErrTooLong},
	} {
		if _, err := c.draft.Check(); !errors.Is(err, c.want) {
			t.Errorf("%.20q: %v, not %v", c.draft.Title, err, c.want)
		}
	}
	for _, c := range []struct {
		edit Edit
		want error
	}{
		{Edit{Field: DidTitle, Is: " a "}, nil}, {Edit{Field: DidTitle}, ErrNoTitle}, {Edit{Field: DidDevice}, nil},
		{Edit{Field: DidSeverity, Is: "major"}, nil}, {Edit{Field: DidSeverity, Is: "loud"}, errField},
		{Edit{Field: DidStatus, Is: Closed}, nil}, {Edit{Field: DidStatus, Is: "gone"}, errField},
		{Edit{Field: DidFollows, Is: "yes"}, nil}, {Edit{Field: DidFollows, Is: "1"}, errField},
		{Edit{Field: "number", Is: "3"}, errField}, {Edit{Field: "title = 'x' --", Is: "a"}, errField}, {Edit{Field: DidNote, Is: "a"}, errField},
	} {
		if _, err := c.edit.Check(); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v, not %v", c.edit, err, c.want)
		}
	}
}

// Nothing happening says that it may be forgotten: only of one that is open, and never that
// it is over.
func TestHowLongAnIncidentLasts(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	i := Incident{Status: Open, OpenedAt: "2026-12-18T10:00:00Z", FirstAt: "2026-12-18T09:00:00Z", TouchedAt: "2026-12-20T12:00:00Z"}
	if got := i.Lasted(now); got != 10*24*time.Hour+3*time.Hour {
		t.Errorf("so far: %v", got)
	}
	if got := i.Quiet(now); got != 8*24*time.Hour {
		t.Errorf("quiet for %v", got)
	}
	if got := i.Quiet(now.Add(-2 * 24 * time.Hour)); got != 0 {
		t.Errorf("quiet for %v after six days", got)
	}
	i.Status, i.EndedAt = Resolved, "2026-12-18T09:30:00Z"
	if i.Lasted(now) != 30*time.Minute || i.Quiet(now) != 0 {
		t.Errorf("once resolved: %v, quiet for %v", i.Lasted(now), i.Quiet(now))
	}
	if got := (Incident{OpenedAt: "2026-12-28T11:00:00Z"}).Lasted(now); got != time.Hour {
		t.Errorf("with no event: %v", got)
	}
}
