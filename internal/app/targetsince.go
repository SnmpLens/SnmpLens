package app

import (
	"bytes"
	"cmp"
	"encoding/json"
	"strings"
	"time"
)

// How a target came to be in the list, in TargetSince.From: anything else, or nothing, is
// one added before this was written down, or by the classic window.
const (
	FromHand      = "hand"
	FromDiscovery = "discovery"
	FromScan      = "scan"
	FromMap       = "map"
	FromPlan      = "plan"
	FromSimulator = "simulator"
)

// TargetSince is when a target was added and what was written of it last changed, zero
// when nobody wrote it down, and how it came.
type TargetSince struct {
	Added   time.Time `json:"added,omitzero"`
	Changed time.Time `json:"changed,omitzero"`
	From    string    `json:"from,omitempty"`
}

// TargetSinceField is TargetSince by address in the settings: a field of its own, which a version that does not
// know it keeps, as targetAssets is.
const TargetSinceField = "targetSince"

// sinceOf is the document's, of targets the list holds, each read by itself.
func sinceOf(d settingsDoc, list []Target) map[string]TargetSince {
	var raws map[string]json.RawMessage
	field(d, &raws, TargetSinceField)
	out := map[string]TargetSince{}
	for _, t := range list {
		var s TargetSince
		if raw, ok := raws[t.Address]; ok && json.Unmarshal(raw, &s) == nil {
			switch s.From {
			case FromHand, FromDiscovery, FromScan, FromMap, FromPlan, FromSimulator:
			default:
				s.From = ""
			}
			if s != (TargetSince{}) {
				out[t.Address] = s
			}
		}
	}
	return out
}

// Since is when a target was added and changed, and how it came.
func (b *TargetBook) Since(address string) TargetSince { return b.since[address] }

// targetWritten is what a book says of a target and a person writes: whether it is enabled is
// not, which is switched on and off all day.
type targetWritten struct {
	label, group, asset string
	place               TargetPlace
	override            json.RawMessage
}

func (b *TargetBook) writtenOf(t Target) targetWritten {
	return targetWritten{t.Label, b.GroupOf(t.Address), b.assets[t.Address], b.places[t.Address], b.overrides[t.Address]}
}

func (w targetWritten) same(o targetWritten) bool {
	return w.label == o.label && w.group == o.group && w.asset == o.asset && w.place == o.place && bytes.Equal(w.override, o.override)
}

// look is what is said of every target before a change.
func (b *TargetBook) look() map[string]targetWritten {
	out := make(map[string]targetWritten, len(b.List))
	for _, t := range b.List {
		out[t.Address] = b.writtenOf(t)
	}
	return out
}

// Dated changes the book, and dates what it did.
func (b *TargetBook) Dated(change func(*TargetBook) error, now time.Time) error {
	was := b.look()
	if err := change(b); err != nil {
		return err
	}
	b.stamp(was, now)
	b.renamed, b.From = nil, ""
	return nil
}

// stamp writes down when the targets that a change added were, and which it changed. One
// given another address is changed: it is known by what it was called before.
func (b *TargetBook) stamp(was map[string]targetWritten, now time.Time) {
	now = now.UTC().Truncate(time.Second)
	for _, t := range b.List {
		s := b.since[t.Address]
		before, there := was[t.Address]
		if from, renamed := b.renamed[t.Address]; renamed {
			_, there = was[from]
			before = targetWritten{}
		}
		switch {
		case !there:
			s = TargetSince{Added: now, From: cmp.Or(b.From, FromHand)}
		case before.same(b.writtenOf(t)):
			continue
		default:
			s.Changed = now
		}
		if b.since == nil {
			b.since = map[string]TargetSince{}
		}
		b.since[t.Address] = s
	}
}

// TargetSaid is what a target last said of itself, kept from one session to the next.
type TargetSaid struct {
	// At is when it last answered, and Took how long it took then, in milliseconds.
	At   time.Time `json:"at"`
	Took int64     `json:"took,omitempty"`
	// Up is since when it has been up.
	Up     time.Time `json:"up,omitzero"`
	Kind   string    `json:"kind,omitempty"`
	Vendor string    `json:"vendor,omitempty"`
	Model  string    `json:"model,omitempty"`
}

// TargetsSaidKey is the document of what the targets last said, by address: one on this
// computer, and one for each server a window works on.
const TargetsSaidKey = "snmplens_native_targets_seen"

// ReadTargetsSaid reads it, a line that cannot be read left out.
func ReadTargetsSaid(raw string) map[string]TargetSaid {
	var lines map[string]json.RawMessage
	out := map[string]TargetSaid{}
	if json.Unmarshal([]byte(raw), &lines) != nil {
		return out
	}
	for address, line := range lines {
		var s TargetSaid
		if json.Unmarshal(line, &s) == nil {
			s.Vendor, s.Model = shortLine(s.Vendor), shortLine(s.Model)
			out[address] = s
		}
	}
	return out
}

// shortLine is a text of a device on one line, of so many characters at most.
func shortLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	return s
}
