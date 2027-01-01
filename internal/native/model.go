package native

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/library"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/theme"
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
	MonitorRunning() []string
	Readings(ctx context.Context, most int, of []string, each func(team.SessionCurves)) error
	// Standing is what is in alert now, and the devices that do not answer.
	Standing() ([]monitor.Standing, error)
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
	// series holds each session's readings by OID, every target's, oldest first:
	// those that arrive, and before them the stored ones of the sessions that
	// were drawn, as stored says (reload.go).
	series map[string]map[string][]point
	stored map[string]curves
	asked  []string
	asking bool
	reads  reloads
	// watch is what each session read last, and what is in alert (watchmodel.go).
	watch watchNews
	// status says what the window is waiting for, or what went wrong.
	status message
	// theme is the settings' "system", "dark" or "light", and desktopDark
	// what the desktop prefers, once it has said (see dark).
	theme       string
	desktopDark *bool
	// look and worn are the rest of how the window looks (themes.go).
	look app.Look
	worn *theme.Theme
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
	// windowed says whether there is a window for it to be read for, and readHead reads it,
	// once the application has started (watchHead).
	windowed func() bool
	readHead func()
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
	// teamOf says where the window is with its server (team.go): given before the
	// application starts. came is closed once that server is there for the first time.
	teamOf func() app.TeamState
	came   chan struct{}
	here   bool
	// docsIn are the documents others changed since the last frame, eventsDone that
	// something was done to events, by whomever, and another that the supervision is not
	// the one there was, or was away for a while.
	docsIn              map[string]bool
	eventsDone, another bool
	incidentsDone       bool // something was done to an incident, by whomever
	maintenancesDone    bool // the same of a maintenance, which may also have begun or ended
	// filesIn are the kinds of the team's files that are not as they were (teamfiles.go).
	filesIn map[library.Kind]bool

	invalidate func()
}

// headNow is the header's figures as they were last read.
func (m *model) headNow() head {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.head
}

func newModel(invalidate func()) *model {
	return &model{
		series:     map[string]map[string][]point{},
		stored:     map[string]curves{},
		overrun:    map[string]monitor.Overrun{},
		watch:      watchNews{latest: map[string]*round{}, asked: map[string]bool{}},
		status:     message{key: "native.status.starting"},
		mibs:       -1,
		head:       head{targets: -1, version: "v2c"},
		refresh:    make(chan struct{}, 1),
		windowed:   func() bool { return true },
		desk:       newDesk(nil),
		assist:     newAssistantPanel(),
		teamOf:     func() app.TeamState { return app.TeamState{} },
		came:       make(chan struct{}),
		docsIn:     map[string]bool{},
		invalidate: invalidate,
	}
}

// awaitServer waits for the server the window works on to be there for the first time,
// not at all for a window that works on its own: false when the application ended
// before.
func (m *model) awaitServer(ctx context.Context) bool {
	if !m.teamOf().Joined {
		return true
	}
	select {
	case <-m.came:
		return true
	case <-ctx.Done():
		return false
	}
}

// takeDone says whether something was done to events since the last frame, and whether
// the supervision is another one.
func (m *model) takeDone() (events, another bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	events, another = m.eventsDone, m.another
	m.eventsDone, m.another = false, false
	return events, another
}

// takeIncidents says whether something was done to an incident since the last frame.
func (m *model) takeIncidents() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	done := m.incidentsDone
	m.incidentsDone = false
	return done
}

// takeMaintenances says whether something happened to a maintenance since the last frame.
func (m *model) takeMaintenances() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	done := m.maintenancesDone
	m.maintenancesDone = false
	return done
}

// takeDocs hands over the documents others changed since the last frame.
func (m *model) takeDocs() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.docsIn) == 0 {
		return nil
	}
	docs := m.docsIn
	m.docsIn = map[string]bool{}
	return docs
}

// takeFiles hands over the kinds of the team's files that have changed since the last frame.
func (m *model) takeFiles() map[library.Kind]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	files := m.filesIn
	m.filesIn = nil
	return files
}

// setSource is called once the application has started and its supervision
// can be read.
func (m *model) setSource(src source) {
	m.mu.Lock()
	m.src = src
	m.started = true
	m.mu.Unlock()
	if err := m.reload(true); err != nil {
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

// setLook is the rest of how the window looks, and the theme it names: nil when
// it is not there.
func (m *model) setLook(l app.Look, t *theme.Theme) {
	m.mu.Lock()
	m.look, m.worn = l, t
	m.mu.Unlock()
	m.invalidate()
}

// looks is light, dark or the system's, and what setLook was given.
func (m *model) looks() (mode string, l app.Look, t *theme.Theme) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.theme, m.look, m.worn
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
	mode, _, _ := m.looks()
	return m.darkIn(mode)
}

// darkIn is the same of a mode that is being chosen.
func (m *model) darkIn(mode string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch mode {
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
// message already there: TestWhatIsFoundIsSaidBeforeItChangesAnything.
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

// readJSON reads an event's payload as the renderer reads it: through its
// JSON.
func readJSON(payload any, into any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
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
	case "team:state":
		connected := m.teamOf().Connected
		m.mu.Lock()
		if connected && !m.here {
			m.here = true
			close(m.came)
		}
		m.mu.Unlock()
		m.invalidate()
	case "team:documents":
		var keys []string
		if len(data) == 0 || readJSON(data[0], &keys) != nil {
			return
		}
		m.mu.Lock()
		for _, k := range keys {
			m.docsIn[k] = true
		}
		m.mu.Unlock()
		m.invalidate()
	case "team:library":
		var kinds []library.Kind
		if len(data) == 0 || readJSON(data[0], &kinds) != nil {
			return
		}
		m.mu.Lock()
		if m.filesIn == nil {
			m.filesIn = map[library.Kind]bool{}
		}
		for _, k := range kinds {
			m.filesIn[k] = true
		}
		m.mu.Unlock()
		m.invalidate()
	case "team:refused":
		if len(data) > 1 {
			m.tell(message{key: "native.team.notChanged", args: []any{"why", fmt.Sprint(data[1])}}, kit.StateBad)
		}
	case "event:changed":
		m.mu.Lock()
		m.eventsDone = true
		m.mu.Unlock()
		m.refreshHead()
		m.invalidate()
	case "maintenance:changed":
		m.mu.Lock()
		m.maintenancesDone = true
		m.mu.Unlock()
		m.invalidate()
	case "incidents:changed":
		m.mu.Lock()
		m.incidentsDone = true
		m.mu.Unlock()
		m.invalidate()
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
		m.takeSamples(msg.SessionID, msg.Points)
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
	case "monitor:time":
		m.refreshHead()
	case "monitor:state":
		m.reloadSoon(false)
		m.refreshHead()
	case "backend:changed":
		// Another supervision, or one that was away, has readings and a journal of
		// its own.
		m.mu.Lock()
		m.another = true
		m.mu.Unlock()
		m.reloadSoon(true)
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
				if changesStanding(e) {
					m.standSoon()
				}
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
	case "portmap:progress":
		var pr app.PortMapProgress
		if len(data) == 0 || readJSON(data[0], &pr) != nil {
			return
		}
		m.setNetProgress(func(n *netProgress) { n.ports = &pr })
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
		m.watch.rev++
	}
}
