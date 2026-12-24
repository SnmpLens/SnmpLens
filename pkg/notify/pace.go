package notify

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"SnmpLens/pkg/events"
)

// Pace is how a rule writes: what it waits for before an alert leaves, and how
// often it may send a message. The zero value sends each alert at once.
type Pace struct {
	// WaitSec holds an alert that can end, and drops it with its end when it
	// ends, or is acknowledged, before that.
	WaitSec int `json:"waitSec,omitempty"`
	// EverySec gathers: one message at most in that time for each By.
	EverySec int `json:"everySec,omitempty"`
	// By is what one message is about, a By* value.
	By string `json:"by,omitempty"`
	// Max sends the message sooner, once so many alerts are in it. 0 waits.
	Max int `json:"max,omitempty"`
	// First sends the first alert at once and gathers the ones after it.
	First bool `json:"first,omitempty"`
	// Ends sends the end of an incident where its beginning would go, whatever
	// severity the rule asks for.
	Ends bool `json:"ends,omitempty"`
	// Pairs are the traps that end one another, linkDown and linkUp aside.
	Pairs []TrapPair `json:"pairs,omitempty"`
}

// TrapPair is two traps, the second of which says the first is over.
type TrapPair struct {
	Start string `json:"start"`
	End   string `json:"end"`
	// Object is the column whose instance, in both, says which one is meant: a
	// BGP peer, a disk. Without it the pair is about the device as a whole.
	Object string `json:"object,omitempty"`
}

// What one message is about.
const (
	ByDevice = ""       // one message a device
	ByRepeat = "repeat" // one a device and kind of alert
	ByAll    = "all"    // one for everything
)

// The bounds of a rule's pace.
const (
	MaxWaitSec  = 3600
	MinEverySec = 10
	MaxEverySec = 24 * 3600
	MaxGathered = 1000
	MaxPairs    = 50
)

// IsZero reports whether each alert leaves at once.
func (p Pace) IsZero() bool {
	return p.WaitSec == 0 && p.EverySec == 0 && p.By == "" && p.Max == 0 && !p.First && !p.Ends && len(p.Pairs) == 0
}

// Holds reports whether a delivery may have to wait.
func (p Pace) Holds() bool { return p.WaitSec > 0 || p.EverySec > 0 }

// Validate refuses a pace that would hold an alert for good, or pair nothing.
func (p Pace) Validate() error {
	switch {
	case p.WaitSec < 0 || p.WaitSec > MaxWaitSec:
		return fmt.Errorf("the wait before an alert must be an hour at most")
	case p.EverySec != 0 && (p.EverySec < MinEverySec || p.EverySec > MaxEverySec):
		return fmt.Errorf("alerts can be gathered for %d seconds to 24 hours", MinEverySec)
	case p.By != ByDevice && p.By != ByRepeat && p.By != ByAll:
		return fmt.Errorf("unknown way to gather alerts %q", p.By)
	case p.Max < 0 || p.Max > MaxGathered:
		return fmt.Errorf("a message can be sent sooner once 2 to %d alerts are waiting", MaxGathered)
	case p.EverySec == 0 && (p.Max > 0 || p.First):
		return fmt.Errorf("alerts can only be gathered over a time: say how often a message may leave")
	case len(p.Pairs) > MaxPairs:
		return fmt.Errorf("a rule may hold %d pairs of traps at most", MaxPairs)
	}
	for _, pair := range p.Pairs {
		for _, oid := range []string{pair.Start, pair.End} {
			if !numericOID(oid) {
				return fmt.Errorf("%q is not a trap's OID", oid)
			}
		}
		if pair.Object != "" && !numericOID(pair.Object) {
			return fmt.Errorf("%q is not an object's OID", pair.Object)
		}
		if bareOID(pair.Start) == bareOID(pair.End) {
			return fmt.Errorf("the trap %s cannot end itself", pair.Start)
		}
	}
	return nil
}

func numericOID(s string) bool {
	arcs := strings.Split(bareOID(s), ".")
	if len(arcs) < 2 {
		return false
	}
	for _, a := range arcs {
		if _, ok := atoi(a); !ok {
			return false
		}
	}
	return true
}

func bareOID(s string) string { return strings.TrimLeft(strings.TrimSpace(s), ".") }

// GroupOf is what a message of this pace holds the event with.
func (p Pace) GroupOf(e events.Event) string {
	switch p.By {
	case ByAll:
		return ""
	case ByRepeat:
		if e.DedupKey != "" {
			return e.DedupKey
		}
		return e.Kind + "|" + e.Source
	default:
		return e.Source
	}
}

// --- what lasts ---

// Incident is what an event says of something that lasts.
type Incident struct {
	// Key names it: its beginning and its end have the same. Empty for an event
	// that is neither.
	Key        string
	Start, End bool
}

// The standard notifications of a link (RFC 2863), an SNMPv1 one included: it is
// journalled under the OID RFC 3584 gives it.
const (
	linkDownOID = "1.3.6.1.6.3.1.1.5.3"
	linkUpOID   = "1.3.6.1.6.3.1.1.5.4"
)

// IncidentOf says which incident an event begins or ends. varbinds gives the
// OIDs a trap carries, and is asked for only when a pair needs them.
func IncidentOf(e events.Event, pairs []TrapPair, varbinds func() []string) Incident {
	switch e.State {
	case events.StateOpen, events.StateResolved:
		key := e.CorrID
		if key == "" {
			key = e.DedupKey
		}
		if key == "" {
			return Incident{}
		}
		return Incident{Key: key, Start: e.State == events.StateOpen, End: e.State == events.StateResolved}
	}
	if e.Category != events.CategoryTrap || e.OID == "" {
		return Incident{}
	}
	oid := bareOID(e.OID)
	if oid == linkDownOID || oid == linkUpOID {
		// A link nobody can name is nobody's: the end of another would drop it.
		port := stringifyParam(e.Params["ifIndex"])
		if port == "" {
			return Incident{}
		}
		return Incident{Key: "link|" + e.Source + "|" + port, Start: oid == linkDownOID, End: oid == linkUpOID}
	}
	for _, p := range pairs {
		start, end := bareOID(p.Start), bareOID(p.End)
		if oid != start && oid != end {
			continue
		}
		key := "pair|" + e.Source + "|" + start
		if p.Object != "" {
			instance := ""
			if varbinds != nil {
				instance = instanceOf(varbinds(), bareOID(p.Object))
			}
			if instance == "" {
				return Incident{}
			}
			key += "|" + instance
		}
		return Incident{Key: key, Start: oid == start, End: oid == end}
	}
	return Incident{}
}

// instanceOf is what follows a column in the first varbind that is one of it.
func instanceOf(varbinds []string, column string) string {
	for _, v := range varbinds {
		if rest, ok := strings.CutPrefix(bareOID(v), column+"."); ok {
			return rest
		}
	}
	return ""
}

// VarbindOIDs reads the OIDs of a trap's varbinds from its journalled payload.
func VarbindOIDs(payload string) []string {
	var vars []struct {
		OID string `json:"oid"`
	}
	if json.Unmarshal([]byte(payload), &vars) != nil {
		return nil
	}
	out := make([]string, 0, len(vars))
	for _, v := range vars {
		out = append(out, v.OID)
	}
	return out
}

// asItBegan is the end of an incident with the severity its beginning had,
// which is the one a rule that also sends the ends is asked about.
func asItBegan(e events.Event) events.Event {
	if e.State == events.StateResolved && events.ParseSeverity(e.Severity) < events.SevIncident {
		e.Severity = events.SevIncident.String()
	}
	return e
}

// Lasted is a duration as a message says it: its two largest units.
func Lasted(d time.Duration) string {
	s := int64(d.Round(time.Second) / time.Second)
	if s < 0 {
		s = 0
	}
	units := []struct {
		of   int64
		name string
	}{{86400, "d"}, {3600, "h"}, {60, "min"}, {1, "s"}}
	for i, u := range units {
		if s < u.of && u.of > 1 {
			continue
		}
		out := fmt.Sprintf("%d %s", s/u.of, u.name)
		if i+1 < len(units) {
			if rest := s % u.of / units[i+1].of; rest > 0 {
				out += fmt.Sprintf(" %d %s", rest, units[i+1].name)
			}
		}
		return out
	}
	return "0 s"
}
