package native

import (
	"cmp"
	"encoding/json"
	"math"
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

// widgets are each as the first device it is of has it: the others' say the
// same things about their own readings.
func (b board) widgets() []preset.Widget {
	if len(b.sessions) == 0 || b.sessions[0].Preset == nil {
		return nil
	}
	ws := b.sessions[0].Preset.Widgets
	for i := range ws {
		if !ws[i].Absent {
			continue
		}
		ws = slices.Clone(ws)
		for ; i < len(ws); i++ {
			if on := b.having(i); len(on) > 0 {
				ws[i] = on[0].Preset.Widgets[i]
			}
		}
		break
	}
	return ws
}

// having are the sessions of the devices widget i is of.
func (b board) having(i int) []storage.Session {
	if !slices.ContainsFunc(b.sessions, func(s storage.Session) bool { return !hasWidget(s, i) }) {
		return b.sessions
	}
	return slices.DeleteFunc(slices.Clone(b.sessions), func(s storage.Session) bool { return !hasWidget(s, i) })
}

func hasWidget(s storage.Session, i int) bool {
	return s.Preset != nil && i < len(s.Preset.Widgets) && !s.Preset.Widgets[i].Absent
}

// elsewhere stands for a widget in the list of a device it is not of.
func elsewhere(w preset.Widget) preset.Widget {
	w.OIDs, w.OIDLabels, w.Calcs, w.Rows, w.Discover, w.From = nil, nil, nil, nil, nil, nil
	w.Absent = true
	return w
}

// sideBySide lines up what each device's session holds of one dashboard: the
// same widgets in the same order for all, each its own or none. They are in the
// order they are read in, the page's.
func sideBySide(parts []*storage.SessionPreset) []*storage.SessionPreset {
	var all []preset.Widget
	seen := map[int]bool{}
	for _, p := range parts {
		for _, w := range p.Widgets {
			if !seen[w.Part] {
				seen[w.Part] = true
				all = append(all, w)
			}
		}
	}
	at := func(w preset.Widget) (y, x int) {
		if w.Layout == nil {
			return math.MaxInt, 0
		}
		return w.Layout.Y, w.Layout.X
	}
	slices.SortStableFunc(all, func(a, b preset.Widget) int {
		ay, ax := at(a)
		by, bx := at(b)
		return cmp.Or(cmp.Compare(ay, by), cmp.Compare(ax, bx), cmp.Compare(a.Part, b.Part))
	})
	out := make([]*storage.SessionPreset, len(parts))
	for k, p := range parts {
		own := *p
		own.Widgets = make([]preset.Widget, len(all))
		for i, w := range all {
			own.Widgets[i] = elsewhere(w)
			if j := slices.IndexFunc(p.Widgets, func(h preset.Widget) bool { return h.Part == w.Part }); j >= 0 {
				own.Widgets[i] = p.Widgets[j]
			}
		}
		out[k] = &own
	}
	return out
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

// groupKey says two sessions are the same dashboard: one of several devices, or
// the same file drawn the same way. "" is a session that is none.
//
// The file's name is not enough: a session keeps the preset as it was when it
// was bound, so a file edited between two binds leaves two sessions naming it
// and drawing different things. The OIDs are left out, and the names discovery
// found: a switch of 24 ports and one of 48 are what this is for.
func groupKey(p *storage.SessionPreset) string {
	if p == nil || len(p.Widgets) == 0 {
		return ""
	}
	if p.Board != "" {
		return sharedPrefix + p.Board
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
// the first of its own. A dashboard of several devices is one entry: what each
// of its sessions holds is a part of it, and no page. keyOf is groupKey, or
// what remembers it.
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
		if s.Preset != nil && s.Preset.Board != "" && keys[i] != "" {
			if !said[keys[i]] {
				said[keys[i]] = true
				out = append(out, board{key: keys[i], sessions: members[keys[i]]})
			}
			continue
		}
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

// drawnSessions are the sessions that draw a dashboard and the dashboards they make, worked
// out once for the sessions there are: a frame of any tab asks for them, and with hundreds
// of devices watched it is most of what a frame would take.
type drawnSessions struct {
	made     bool
	rev      int
	locale   string
	sessions []storage.Session
	boards   []board
	// watched is how many devices something is read of now, and on those there is a session
	// for, be it stopped.
	watched int
	on      map[string]bool
}

func (d *drawnSessions) of(u *ui, all []storage.Session, running map[string]bool, rev int) ([]storage.Session, []board) {
	if !d.made || d.rev != rev || d.locale != u.tr.Locale() {
		*d = drawnSessions{made: true, rev: rev, locale: u.tr.Locale(), on: map[string]bool{}}
		read := map[string]bool{}
		for _, s := range all {
			for _, t := range s.Targets {
				d.on[t] = true
				if running[s.ID] {
					read[t] = true
				}
			}
			if s.Drawn() {
				d.sessions = append(d.sessions, u.local.say(u.tr, s))
			}
		}
		d.boards, d.watched = boardsOf(d.sessions, u.dash.keyOf), len(read)
	}
	return slices.Clip(d.sessions), slices.Clip(d.boards)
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

// groupPrefix starts the key of the devices one preset was bound to, drawn
// together, and sharedPrefix that of a dashboard made of several.
const (
	groupPrefix  = "group:"
	sharedPrefix = "shared:"
)
