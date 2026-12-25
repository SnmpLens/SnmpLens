package native

import (
	"SnmpLens/internal/native/kit"
	"fmt"

	"encoding/json"
	"log"
	"slices"
	"sort"
	"sync"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// keepPoints bounds the readings kept per OID and target: five minutes at
// the fastest cadence a preset may ask for, more than any chart here draws.
const keepPoints = 450

// point is one reading as the window draws it.
type point struct {
	at     time.Time
	target string
	value  *float64
	delta  *float64
	rate   *float64
	// latency is how long the target took to answer, in milliseconds.
	latency int
	err     string
	typ     string
}

// source is what the window reads, through the methods the renderer calls:
// the supervision this application drives, its own engine's or the service's.
type source interface {
	MonitorLoadSessions() ([]storage.Session, error)
	MonitorLoadSessionData(id string, limit int) ([]storage.DataPoint, error)
	MonitorRunning() []string
}

// model is what the window draws: the monitoring sessions, oldest first,
// which of them are polling, and their recent readings. Filled once from the
// database, then from the samples the supervision emits as it polls.
type model struct {
	mu       sync.Mutex
	src      source
	sessions []storage.Session
	running  map[string]bool
	// overrun is what the poll clock last said of a session that cannot keep
	// its cadence, until it says it keeps it again.
	overrun map[string]monitor.Overrun
	// series holds each session's readings by OID, every target's, oldest
	// first.
	series map[string]map[string][]point
	// status says what the window is waiting for, or what went wrong.
	status message
	// theme is the settings' "system", "dark" or "light", and desktopDark
	// what the desktop prefers, once it has said (see dark).
	theme       string
	desktopDark *bool
	// mibs is how many MIBs loaded, -1 until they have.
	mibs int
	// told and posted wait for the window's next frame (tell, post).
	told   []told
	posted []func()
	// trapsIn are the notifications that arrived since the last frame,
	// oldest first, for the Traps tab to take.
	trapsIn []*trapItem
	// eventsIn are what the journal wrote since the last frame, for the
	// Events tab and its notifications.
	eventsIn []events.Event
	// started is set once the application has started and its actions can
	// be asked for.
	started bool
	// head is what the header says (head.go), and refresh asks for it to be
	// read again.
	head    head
	refresh chan struct{}
	// progress is how far an update's download has got, and whether that
	// was said since the window last read it.
	progress     int
	progressSaid bool

	// net is what the Network tab's scans said of themselves.
	net netProgress
	// sim counts what the simulator said: its devices changed, its models
	// changed, and how many objects a recording has walked.
	sim simNews
	// symbols counts mib:symbols: the sources' object names read, which the
	// Library's page that said "reading" asks again for.
	symbols int
	// desk is what the desktop is told (notify.go).
	desk *desk
	// assist is the Assistant (assistant.go), touched by the window alone.
	assist *assistantPanel

	invalidate func()
}

func newModel(invalidate func()) *model {
	return &model{
		series:     map[string]map[string][]point{},
		overrun:    map[string]monitor.Overrun{},
		status:     message{key: "native.status.starting"},
		mibs:       -1,
		head:       head{targets: -1, version: "v2c"},
		refresh:    make(chan struct{}, 1),
		desk:       newDesk(nil),
		assist:     newAssistantPanel(),
		invalidate: invalidate,
	}
}

// setSource is called once the application has started and its supervision
// can be read.
func (m *model) setSource(src source) {
	m.mu.Lock()
	m.src = src
	m.started = true
	m.mu.Unlock()
	if err := m.reload(); err != nil {
		m.setStatus(message{text: err.Error()})
	}
}

// setMibs is how many MIBs the load read a module from.
func (m *model) setMibs(n int) {
	m.mu.Lock()
	m.mibs = n
	m.mu.Unlock()
	m.invalidate()
}

// setTheme is the theme the settings name.
func (m *model) setTheme(theme string) {
	m.mu.Lock()
	m.theme = theme
	m.mu.Unlock()
	m.invalidate()
}

// setDesktopDark is what the desktop prefers, as the application reads it.
func (m *model) setDesktopDark(dark bool) {
	m.mu.Lock()
	m.desktopDark = &dark
	m.mu.Unlock()
	m.invalidate()
}

// dark says which of the two themes to draw: the one the settings name, else
// the desktop's preference, else dark. Only Linux's desktop is read yet
// (pkg/portal, through the application), so a "system" theme on Windows and
// macOS is dark, as this window always was.
func (m *model) dark() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.theme {
	case "dark":
		return true
	case "light":
		return false
	}
	return m.desktopDark == nil || *m.desktopDark
}

// message is what the window says, as a translation's key and its values,
// or as text already written (an error from below, in English).
type message struct {
	key  string
	args []any
	text string
}

// told is a sentence for a toast, and the colour it is said in.
type told struct {
	msg   message
	state kit.State
}

// tell says msg in a toast, from any goroutine: StateValue for what is
// said, StateGood, StateBad or StateWarn for how something went.
func (m *model) tell(msg message, state kit.State) {
	m.mu.Lock()
	m.told = append(m.told, told{msg, state})
	m.mu.Unlock()
	m.invalidate()
}

// post runs f on the window's goroutine at its next frame: how what a
// goroutine finds reaches the state the window draws from. A goroutine that
// both says and changes something tells first: a frame takes what was told,
// and whoever waits for the change — a test, the next frame — must find the
// message already there.
func (m *model) post(f func()) {
	m.mu.Lock()
	m.posted = append(m.posted, f)
	m.mu.Unlock()
	m.invalidate()
}

// takeTold and takePosted hand over what was said and posted since the last
// frame.
func (m *model) takeTold() []told {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.told
	m.told = nil
	return t
}

func (m *model) takePosted() []func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.posted
	m.posted = nil
	return p
}

// takeTraps hands over the notifications that arrived since the last frame.
func (m *model) takeTraps() []*trapItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.trapsIn
	m.trapsIn = nil
	return t
}

// takeEvents hands over what the journal wrote since the last frame.
func (m *model) takeEvents() []events.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.eventsIn
	m.eventsIn = nil
	return e
}

// clearTraps is the Traps tab's Clear All: the badge counts the list, and
// the list is empty.
func (m *model) clearTraps() {
	m.mu.Lock()
	m.head.traps = 0
	m.trapsIn = nil
	m.mu.Unlock()
	m.refreshHead()
}

// setStatus is what the Dashboard says while it has nothing to draw.
func (m *model) setStatus(s message) {
	m.mu.Lock()
	m.status = s
	m.mu.Unlock()
	m.invalidate()
}

// reload reads the sessions and their recent history again: at start, and
// whenever one starts or stops.
func (m *model) reload() error {
	m.mu.Lock()
	src := m.src
	m.mu.Unlock()
	if src == nil {
		return nil
	}
	all, err := src.MonitorLoadSessions()
	if err != nil {
		return err
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].StartedAt < all[j].StartedAt })
	running := map[string]bool{}
	for _, id := range src.MonitorRunning() {
		running[id] = true
	}
	loaded := map[string]map[string][]point{}
	for _, s := range all {
		pts, err := src.MonitorLoadSessionData(s.ID, keepPoints*64*max(1, len(s.Targets)))
		if err != nil {
			return err
		}
		byOID := map[string][]point{}
		for _, p := range pts {
			byOID[p.OID] = append(byOID[p.OID], fromStored(p))
		}
		for oid, ps := range byOID {
			byOID[oid] = keepNewest(ps, len(s.Targets))
		}
		loaded[s.ID] = byOID
	}
	m.mu.Lock()
	m.sessions, m.running = all, running
	for id := range m.overrun {
		if !running[id] {
			delete(m.overrun, id)
		}
	}
	// A sample that arrived while the history was being read is newer than
	// anything in it: keep it.
	for id, byOID := range m.series {
		if l, ok := loaded[id]; ok {
			for oid, ps := range byOID {
				if len(ps) > 0 && (len(l[oid]) == 0 || ps[len(ps)-1].at.After(l[oid][len(l[oid])-1].at)) {
					l[oid] = append(l[oid], ps[len(ps)-1])
				}
			}
		}
	}
	m.series = loaded
	m.status = message{key: "native.status.noDashboard"}
	m.mu.Unlock()
	m.invalidate()
	return nil
}

// readJSON reads an event's payload as the renderer reads it: through its
// JSON.
func readJSON(payload any, into any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func fromStored(p storage.DataPoint) point {
	t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
	return point{at: t, target: p.Target, value: p.Value, delta: p.Delta, rate: p.Rate, latency: p.ResponseTimeMs, err: p.Error, typ: p.SnmpType}
}

// keepNewest keeps the newest keepPoints readings of each of n targets.
func keepNewest(ps []point, n int) []point {
	if limit := keepPoints * max(1, n); len(ps) > limit {
		return ps[len(ps)-limit:]
	}
	return ps
}

// onEvent takes what the application emits, by the names the renderer listens
// to. The payload is read as the renderer reads it — through its JSON — so this
// window depends on the same contract as the other and on no Go type behind it.
func (m *model) onEvent(name string, data ...interface{}) {
	switch name {
	case "document:failed":
		if len(data) > 1 {
			m.tell(message{key: "native.notWritten", args: []any{"why", fmt.Sprint(data[1])}}, kit.StateBad)
		}
	case "team:refused":
		// The prototype says it as the server does.
		if len(data) > 0 {
			m.tell(message{text: fmt.Sprint(data[0])}, kit.StateBad)
		}
	case "monitor:samples":
		if len(data) == 0 {
			return
		}
		raw, err := json.Marshal(data[0])
		if err != nil {
			return
		}
		var msg struct {
			SessionID string          `json:"sessionId"`
			Points    []monitor.Point `json:"points"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			log.Printf("native: monitor:samples: %v", err)
			return
		}
		m.mu.Lock()
		byOID := m.series[msg.SessionID]
		if byOID == nil {
			byOID = map[string][]point{}
			m.series[msg.SessionID] = byOID
		}
		targets := 1
		for _, s := range m.sessions {
			if s.ID == msg.SessionID {
				targets = len(s.Targets)
			}
		}
		for _, p := range msg.Points {
			t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
			byOID[p.OID] = keepNewest(append(byOID[p.OID], point{at: t, target: p.Target, value: p.Value, delta: p.Delta,
				rate: p.Rate, latency: p.ResponseTimeMs, err: p.Error, typ: p.SnmpType}), targets)
		}
		m.mu.Unlock()
		m.invalidate()
	case "monitor:overrun":
		var o monitor.Overrun
		if len(data) == 0 || readJSON(data[0], &o) != nil || o.SessionID == "" {
			return
		}
		m.mu.Lock()
		if o.Recovered {
			delete(m.overrun, o.SessionID)
		} else {
			m.overrun[o.SessionID] = o
		}
		m.mu.Unlock()
		m.invalidate()
	case "monitor:state", "backend:changed":
		go func() {
			if err := m.reload(); err != nil {
				log.Printf("native: reloading the sessions: %v", err)
			}
		}()
		m.refreshHead()
	case "newTrap":
		var t *trapItem
		if len(data) > 0 {
			var err error
			if t, err = readTrap(data[0]); err != nil {
				log.Printf("native: newTrap: %v", err)
			}
		}
		m.mu.Lock()
		m.head.traps = min(m.head.traps+1, maxTraps)
		if t != nil {
			// A storm the window does not draw fast enough keeps the newest.
			m.trapsIn = append(m.trapsIn, t)
			if len(m.trapsIn) > maxTraps {
				m.trapsIn = m.trapsIn[len(m.trapsIn)-maxTraps:]
			}
		}
		m.mu.Unlock()
		if t != nil {
			m.desk.offer(t)
		}
		m.refreshHead()
	case "trapError":
		if len(data) > 0 {
			m.tell(trapListenerMessage(data[0]), kit.StateBad)
		}
		m.refreshHead()
	case "event:new":
		if len(data) > 0 {
			if e, err := readEvent(data[0]); err == nil {
				m.mu.Lock()
				m.eventsIn = append(m.eventsIn, e)
				if len(m.eventsIn) > maxLiveEvents {
					m.eventsIn = m.eventsIn[len(m.eventsIn)-maxLiveEvents:]
				}
				m.mu.Unlock()
				m.desk.offer(e)
			} else {
				log.Printf("native: event:new: %v", err)
			}
		}
		m.refreshHead()
	case "simulator:changed":
		m.mu.Lock()
		m.sim.devices++
		m.mu.Unlock()
		m.invalidate()
		m.refreshHead()
	case "mib:symbols":
		m.mu.Lock()
		m.symbols++
		m.mu.Unlock()
		m.invalidate()
	case "simulator:models":
		m.mu.Lock()
		m.sim.models++
		m.mu.Unlock()
		m.invalidate()
	case "simulator:recording":
		var n int
		if len(data) == 0 || readJSON(data[0], &n) != nil {
			return
		}
		m.mu.Lock()
		m.sim.recorded = n
		m.mu.Unlock()
		m.invalidate()
	case "discoveryProgress", "tracerouteProgress", "portmap:progress":
		if len(data) > 0 {
			m.onNetEvent(name, data[0])
		}
	case "update:progress":
		if len(data) == 0 {
			return
		}
		var pct int
		switch v := data[0].(type) {
		case int:
			pct = v
		case int64:
			pct = int(v)
		case float64:
			pct = int(v)
		default:
			return
		}
		m.mu.Lock()
		m.progress, m.progressSaid = pct, true
		m.mu.Unlock()
		m.invalidate()
	}
}

// simNews is what the simulator said since the window started: a count
// of each change, which the dialog compares with what it last read.
type simNews struct {
	devices, models, recorded int
}

func (m *model) simNews() simNews {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sim
}

// symbolsRead counts the times the sources' object names were read.
func (m *model) symbolsRead() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.symbols
}

// takeProgress is how far an update's download has got, when that was said
// since the window last asked.
func (m *model) takeProgress() (int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	said := m.progressSaid
	m.progressSaid = false
	return m.progress, said
}

// putSession draws a session as it was just written, without waiting for the
// sessions to be read again. The slice is replaced, frames holding the old one.
func (m *model) putSession(s storage.Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(m.sessions, func(o storage.Session) bool { return o.ID == s.ID }); i >= 0 {
		m.sessions = slices.Clone(m.sessions)
		m.sessions[i] = s
	}
}
