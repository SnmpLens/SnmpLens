package native

import (
	"SnmpLens/internal/native/kit"

	"encoding/json"
	"log"
	"sort"
	"sync"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// keepPoints bounds the readings kept per OID: five minutes at the fastest
// cadence a preset may ask for, more than any chart here draws.
const keepPoints = 450

// point is one reading as the window draws it.
type point struct {
	at    time.Time
	value *float64
	rate  *float64
	err   string
	typ   string
}

// source is what the window reads, through the methods the renderer calls:
// the supervision this application drives, its own engine's or the service's.
type source interface {
	MonitorLoadSessions() ([]storage.Session, error)
	MonitorLoadSessionData(id string, limit int) ([]storage.DataPoint, error)
}

// model is what the window draws: the sessions bound from a preset, oldest
// first, and their recent readings. Filled once from the database, then from
// the samples the supervision emits as it polls.
type model struct {
	mu       sync.Mutex
	src      source
	sessions []storage.Session
	// series holds each session's readings by OID, oldest first.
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

	invalidate func()
}

func newModel(invalidate func()) *model {
	return &model{
		series:     map[string]map[string][]point{},
		status:     message{key: "native.status.starting"},
		mibs:       -1,
		head:       head{targets: -1, version: "v2c"},
		refresh:    make(chan struct{}, 1),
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
	var bound []storage.Session
	for _, s := range all {
		if s.Preset != nil {
			bound = append(bound, s)
		}
	}
	sort.SliceStable(bound, func(i, j int) bool { return bound[i].StartedAt < bound[j].StartedAt })
	loaded := map[string]map[string][]point{}
	for _, s := range bound {
		pts, err := src.MonitorLoadSessionData(s.ID, keepPoints*64)
		if err != nil {
			return err
		}
		byOID := map[string][]point{}
		for _, p := range pts {
			byOID[p.OID] = append(byOID[p.OID], fromStored(p))
		}
		for oid, ps := range byOID {
			if len(ps) > keepPoints {
				byOID[oid] = ps[len(ps)-keepPoints:]
			}
		}
		loaded[s.ID] = byOID
	}
	m.mu.Lock()
	m.sessions = bound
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

func fromStored(p storage.DataPoint) point {
	t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
	return point{at: t, value: p.Value, rate: p.Rate, err: p.Error, typ: p.SnmpType}
}

// onEvent takes what the application emits, by the names the renderer listens
// to. The payload is read as the renderer reads it — through its JSON — so this
// window depends on the same contract as the other and on no Go type behind it.
func (m *model) onEvent(name string, data ...interface{}) {
	switch name {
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
		for _, p := range msg.Points {
			t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
			ps := append(byOID[p.OID], point{at: t, value: p.Value, rate: p.Rate, err: p.Error, typ: p.SnmpType})
			if len(ps) > keepPoints {
				ps = ps[len(ps)-keepPoints:]
			}
			byOID[p.OID] = ps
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
			} else {
				log.Printf("native: event:new: %v", err)
			}
		}
		m.refreshHead()
	case "simulator:changed":
		m.refreshHead()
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

// takeProgress is how far an update's download has got, when that was said
// since the window last asked.
func (m *model) takeProgress() (int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	said := m.progressSaid
	m.progressSaid = false
	return m.progress, said
}

// latest is the most recent reading of oid in a session.
func latest(byOID map[string][]point, oid string) *point {
	ps := byOID[oid]
	if len(ps) == 0 {
		return nil
	}
	return &ps[len(ps)-1]
}
