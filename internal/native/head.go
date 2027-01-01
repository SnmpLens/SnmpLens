package native

import (
	"SnmpLens/internal/native/kit"

	"log"
	"sync"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/timewatch"
)

// head is what the header says, as the webview's top bar says it: how many
// targets there are, the default SNMP version, whether the trap listener is
// listening and on which port, how many simulated devices run, and the tabs'
// badges.
type head struct {
	targets int
	version string
	// off are the versions that are not allowed, and refused those the supervision
	// neither speaks nor hears: a service another account set up may have others.
	off, refused snmp.Versions
	trapPort     int
	listening    bool
	simulated    struct{ running, total int }
	// polling is how many monitoring sessions are running: the Monitor
	// tab's mark.
	polling int
	// unacked is the Events tab's badge.
	unacked int
	// notify is what the settings say the desktop is told.
	notify deskPrefs
	// refs are the servers the settings refer to.
	refs app.References
	// time is what the supervision watches of the time (timewatch.go).
	time timewatch.State
	// traps is how many notifications arrived since the window opened: the
	// Traps tab's badge. The webview counts the list its Traps tab keeps,
	// which this window does not draw yet.
	traps int
}

// headSource is where the header's figures are read: the settings document,
// the supervision and the simulator, through the application.
type headSource interface {
	Settings() app.WindowSettings
	SnmpVersionsOff() []string
	SnmpVersionsRefused() []string
	TrapListenerRunning() bool
	TimeWatch() (timewatch.State, error)
	MonitorRunning() []string
	EventsCounts() (events.Counts, error)
	ListSimulatedDevices() []app.SimulatedDevice
}

// readHead reads every figure but the traps counted, which only the events
// say.
func readHead(src headSource) head {
	s := src.Settings()
	h := head{
		targets:   len(s.TargetList()),
		version:   s.SnmpVersion,
		off:       snmp.VersionsOf(src.SnmpVersionsOff()),
		refused:   snmp.VersionsOf(src.SnmpVersionsRefused()),
		trapPort:  s.TrapPort,
		listening: src.TrapListenerRunning(),
		polling:   len(src.MonitorRunning()),
		notify:    toldOf(s),
		refs:      s.References,
	}
	// One of an earlier version, which cannot say, watches nothing.
	h.time, _ = src.TimeWatch()
	if c, err := src.EventsCounts(); err == nil {
		h.unacked = c.Unacked
	}
	for _, d := range src.ListSimulatedDevices() {
		h.simulated.total++
		if d.Running {
			h.simulated.running++
		}
	}
	return h
}

// toldOf is what the settings have the desktop told.
func toldOf(s app.WindowSettings) deskPrefs {
	return deskPrefs{traps: s.TrapNotifications, events: s.MonitorNotifications, sound: s.AlertSound}
}

// headEvery is how often the header is read again when nothing said it
// changed: the trap listener says nothing when it starts or stops. A server is asked
// less often, each window of a team asking it, and no sooner than headPause after
// the last time, whatever arrives.
const (
	headEvery     = 3 * time.Second
	headEveryTeam = 10 * time.Second
	headPause     = 500 * time.Millisecond
	// headWait is how long a window waits for its header before it opens (freshHead).
	headWait = time.Second
)

// watchHead reads the header now, whenever asked (refresh), and every
// headEvery, until stop is closed. While there is no window to show it, which may
// be for days, all that is read of it is what the desktop is told.
func (m *model) watchHead(src headSource, stop <-chan struct{}) {
	var one sync.Mutex // a window that opens reads it too
	read := func() {
		one.Lock()
		defer one.Unlock()
		if t := m.teamOf(); t.Joined && !t.Connected {
			return // what was there stays, until it is there again
		}
		if !m.windowed() {
			m.desk.setPrefs(toldOf(src.Settings()))
			return
		}
		h := readHead(src)
		m.mu.Lock()
		h.traps = m.head.traps
		m.head = h
		m.mu.Unlock()
		m.desk.setPrefs(h.notify)
		m.invalidate()
	}
	m.mu.Lock()
	m.readHead = read
	m.mu.Unlock()
	every, pause := headEvery, time.Duration(0)
	if m.teamOf().Joined {
		every, pause = headEveryTeam, headPause
	}
	read()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		case <-m.refresh:
		}
		read()
		if pause > 0 {
			select {
			case <-stop:
				return
			case <-time.After(pause):
			}
		}
	}
}

// freshHead reads the header for a window about to open, which would otherwise show
// what it was when the last one was closed. A supervision that does not answer holds
// no window up: its header is what was there, until the answer comes.
func (m *model) freshHead() {
	m.mu.Lock()
	read := m.readHead
	m.mu.Unlock()
	if read == nil {
		return // the application is starting, and the window says so
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		read()
	}()
	select {
	case <-done:
	case <-time.After(headWait):
	}
}

// changeNotify changes what the header says the desktop is told, before the
// settings are read again.
func (m *model) changeNotify(change func(*deskPrefs)) {
	m.mu.Lock()
	change(&m.head.notify)
	n := m.head.notify
	m.mu.Unlock()
	m.desk.setPrefs(n)
	m.invalidate()
}

// refreshHead asks for the header to be read again, without waiting: a
// refresh already asked for is enough.
func (m *model) refreshHead() {
	select {
	case m.refresh <- struct{}{}:
	default:
	}
}

// setVersion switches the default SNMP version, as the webview's switcher
// does, and reads the header again so that it shows what was written.
func (m *model) setVersion(set func(string) error, v string) {
	m.mu.Lock()
	m.head.version = v
	m.mu.Unlock()
	go func() {
		if err := set(v); err != nil {
			log.Printf("native: switching to %s: %v", v, err)
			m.tell(message{text: err.Error()}, kit.StateBad)
		}
		m.refreshHead()
	}()
}
