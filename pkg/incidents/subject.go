package incidents

import (
	"strings"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
)

// Whether what an event is about begins or ends with it. Neither, for most.
const (
	Begins = "begins"
	Ends   = "ends"
)

// Subject is what an event is about. Two events of the same one are of the same kind: the
// second comes by itself into the open incident the first is in.
type Subject struct {
	Key   string
	Phase string
	// Repeats says that another event can have the same key.
	Repeats bool
}

// SubjectOf says what an event is about. pairs are the traps that end one another, by the
// rules, and varbinds gives the OIDs a trap carries, asked for only when a pair needs them.
func SubjectOf(e events.Event, pairs []notify.TrapPair, varbinds func() []string) Subject {
	lasting := notify.IncidentOf(e, pairs, varbinds)
	s := Subject{Repeats: true}
	switch {
	case e.Kind == events.KindThresholdUnwatched, strings.HasPrefix(e.TitleKey, "events.timeUnwatched"):
		// Nobody looks any more: it did not end.
	case lasting.Start:
		s.Phase = Begins
	case lasting.End:
		s.Phase = Ends
	}
	switch {
	case e.Category != events.CategoryTrap && e.DedupKey != "":
		// What it is about, where its correlation is of this one time.
		s.Key = e.DedupKey
	case lasting.Key != "":
		s.Key = lasting.Key
	case e.DedupKey != "":
		s.Key = e.DedupKey
	case e.Source != "":
		s.Key = e.Kind + "|" + e.Source + "|" + e.OID
	default:
		s.Key, s.Repeats = "event|"+e.ID, false
	}
	return s
}
