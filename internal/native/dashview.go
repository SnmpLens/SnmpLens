package native

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// What a dashboard draws, worked out of the sessions bound from a preset: the
// rule of frontend/src/utils/dashboardGroup.js, whose cases dashview_test.go
// takes.
//
// A session is one device: the cost, the credentials and the guardrail are
// each a device's. Several bound from one file and drawn the same way are
// drawn together as well, and polling knows nothing of it.

// board is one entry of the Dashboard: a session, or the sessions of every
// device one preset was bound to.
type board struct {
	key      string
	sessions []storage.Session
	// ids number the widgets of one being arranged.
	ids []int
}

// several says whether it is more than one device's.
func (b board) several() bool { return len(b.sessions) > 1 }

// widgets are the first session's: the others' say the same things about their
// own readings.
func (b board) widgets() []preset.Widget {
	if len(b.sessions) == 0 || b.sessions[0].Preset == nil {
		return nil
	}
	return b.sessions[0].Preset.Widgets
}

// reading is one thing a widget draws: a series, of one device, under the name
// that device's own widget gives it. A list of these and not of OIDs, because
// port 3 is one OID on eight switches.
type reading struct {
	session *storage.Session
	target  string
	oid     string
	widget  *preset.Widget
	points  []point
}

// cadence is how often it is read.
func (r reading) cadence() time.Duration {
	return time.Duration(r.session.IntervalMs) * time.Millisecond
}

// readings are what widget i draws, device after device.
func (b board) readings(i int, series map[string]map[string][]point) []reading {
	var out []reading
	for k := range b.sessions {
		s := &b.sessions[k]
		if s.Preset == nil || i >= len(s.Preset.Widgets) {
			continue
		}
		target := ""
		if len(s.Targets) > 0 {
			target = s.Targets[0]
		}
		w := &s.Preset.Widgets[i]
		for _, oid := range w.OIDs {
			out = append(out, reading{session: s, target: target, oid: oid, widget: w, points: series[s.ID][oid]})
		}
	}
	return out
}

// groupKey says two sessions are the same dashboard: the same file, drawn the
// same way. "" is a session that is none.
//
// The file's name is not enough: a session keeps the preset as it was when it
// was bound, so a file edited between two binds leaves two sessions naming it
// and drawing different things. The OIDs are left out, and the names discovery
// found: a switch of 24 ports and one of 48 are what this is for.
func groupKey(p *storage.SessionPreset) string {
	if p == nil || len(p.Widgets) == 0 {
		return ""
	}
	ws := slices.Clone(p.Widgets)
	for i := range ws {
		ws[i].OIDs, ws[i].OIDLabels, ws[i].Calcs, ws[i].Rows, ws[i].Discover, ws[i].From = nil, nil, nil, nil, nil, nil
	}
	drawn, err := json.Marshal(ws)
	if err != nil {
		return ""
	}
	from := p.File
	if from == "" {
		from = "\x00" + p.Name // made here: two of one drawing are two places
	}
	return from + "\x00" + string(drawn)
}

// boardsOf are the Dashboard's entries, in the sessions' order, a group before
// the first of its own. keyOf is groupKey, or what remembers it.
func boardsOf(sessions []storage.Session, keyOf func(*storage.SessionPreset) string) []board {
	members := map[string][]storage.Session{}
	keys := make([]string, len(sessions))
	for i, s := range sessions {
		if keys[i] = keyOf(s.Preset); keys[i] != "" {
			members[keys[i]] = append(members[keys[i]], s)
		}
	}
	var out []board
	said := map[string]bool{}
	for i, s := range sessions {
		if m := members[keys[i]]; len(m) > 1 && !said[keys[i]] {
			said[keys[i]] = true
			// By its first session, which a reload does not change: by what
			// it draws, setting a widget would be leaving the page.
			out = append(out, board{key: groupPrefix + m[0].ID, sessions: m})
		}
		out = append(out, board{key: s.ID, sessions: []storage.Session{s}})
	}
	return out
}

// boardAt is where the board chosen is. A group whose devices are no longer
// drawn the same way leaves its first one, and a session deleted from another
// tab the first board.
func boardAt(boards []board, key string) int {
	at := func(key string) int {
		return slices.IndexFunc(boards, func(b board) bool { return b.key == key })
	}
	if i := at(key); i >= 0 {
		return i
	}
	return max(0, at(strings.TrimPrefix(key, groupPrefix)))
}

// groupPrefix starts the key of a board of several devices.
const groupPrefix = "group:"
