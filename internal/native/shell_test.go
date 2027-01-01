package native

import (
	"context"
	"errors"
	"image"
	"maps"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/timewatch"
)

// The panel docks on a wide window, folds to a rail on a medium one and
// leaves a narrow one for a drawer; what the person chose holds until the
// window changes class.
func TestThePanelFoldsWithTheWidth(t *testing.T) {
	for _, c := range []struct {
		dp   float32
		want widthClass
	}{{360, narrow}, {899, narrow}, {900, medium}, {1199, medium}, {1200, wide}, {2560, wide}} {
		if got := classOf(c.dp); got != c.want {
			t.Errorf("%v dp: class %v, want %v", c.dp, got, c.want)
		}
	}
	var p panel
	if v := p.view(wide); v != panelDocked {
		t.Fatalf("wide: %v", v)
	}
	p.switchIt(wide)
	if v := p.view(wide); v != panelRail {
		t.Errorf("wide, folded: %v", v)
	}
	if v := p.view(medium); v != panelRail {
		t.Errorf("medium: %v", v)
	}
	p.switchIt(medium)
	if v := p.view(medium); v != panelDocked {
		t.Errorf("medium, unfolded: %v", v)
	}
	// Back to wide: the choice was made for another width.
	if v := p.view(wide); v != panelDocked {
		t.Errorf("wide again: %v", v)
	}
	if v := p.view(narrow); v != panelHidden || p.drawer {
		t.Errorf("narrow: %v, drawer %v", v, p.drawer)
	}
	p.switchIt(narrow)
	if !p.drawer {
		t.Error("the drawer did not open")
	}
	p.view(medium)
	if p.drawer {
		t.Error("the drawer stayed open on a wider window")
	}
}

// The header counts what the webview's counts.
func TestTheHeaderReadsWhatTheWebviewShows(t *testing.T) {
	src := fakeHead{
		settings: app.WindowSettings{Targets: "10.0.0.1\n\n10.0.0.2\n", SnmpVersion: "v3", TrapPort: 1162},
		running:  []string{"a", "b"},
		unacked:  120,
		devices:  []app.SimulatedDevice{{Running: true}, {}, {Running: true}},
	}
	h := readHead(src)
	if h.targets != 2 || h.version != "v3" || h.trapPort != 1162 || h.polling != 2 || h.unacked != 120 ||
		h.simulated.running != 2 || h.simulated.total != 3 || h.listening {
		t.Errorf("head %+v", h)
	}
	if capped(h.unacked) != "99+" || capped(7) != "7" {
		t.Error("the Events badge is not capped at 99+")
	}
}

type fakeHead struct {
	settings  app.WindowSettings
	listening bool
	running   []string
	unacked   int
	devices   []app.SimulatedDevice
	// off are the versions switched off, and refused those the supervision refuses.
	off, refused []string
}

func (f fakeHead) SnmpVersionsOff() []string     { return f.off }
func (f fakeHead) SnmpVersionsRefused() []string { return f.refused }
func (f fakeHead) Settings() app.WindowSettings  { return f.settings }
func (f fakeHead) TrapListenerRunning() bool     { return f.listening }
func (f fakeHead) TimeWatch() (timewatch.State, error) {
	return timewatch.State{Config: timewatch.Config{Servers: []string{"10.0.0.123"}}}, nil
}
func (f fakeHead) MonitorRunning() []string { return f.running }
func (f fakeHead) EventsCounts() (events.Counts, error) {
	return events.Counts{Unacked: f.unacked}, nil
}
func (f fakeHead) ListSimulatedDevices() []app.SimulatedDevice { return f.devices }

// shell drives the whole window through Gio's router, with no GPU.
type shell struct {
	t       *testing.T
	r       input.Router
	gtx     layout.Context
	u       *ui
	size    image.Point
	version chan string
	app     *fakeApp
	// said is every message the window showed, in order.
	said []string
	// notes is what the desktop was told.
	notes *fakeNotifier
	// ear reads what is drawn.
	ear listener
}

// fakeApp is the application as the window asks it, holding its settings in
// memory.
type fakeApp struct {
	fakeRepeats
	version chan string
	general app.GeneralSettings
	saved   []app.GeneralSettings
	state   map[string]string
	stateMu sync.Mutex
	// The targets, the presets the library holds, the sessions bound; what
	// was asked of the network, behind mu since goroutines ask it.
	book     *app.TargetBook
	presets  []preset.Info
	sessions []storage.Session
	// slowLibrary, when set, holds ListPresets until it is closed.
	slowLibrary chan struct{}
	// checked are the targets tested, and detected the questions asked about
	// addresses to add; there is what each of those answers. slowCheck and
	// slowDetect, when set, hold them until they are closed.
	checked, detected []string
	there             map[string]app.FoundTarget
	// who is what a target says of itself, sw-core when it is nobody.
	who                   devicesheet.Who
	slowCheck, slowDetect chan struct{}
	mu                    sync.Mutex
	bound                 []string
	fakeUpdates
	fakeService
	fakeAgent
	fakeAssistant
	fakeSnmp
	fakeOps
	fakeOverrides
	fakeTraps
	fakeJournal
	fakeIncidents
	fakeMonitor
	fakeDash
	fakeWatch
	fakeAvailability
	fakeModels
	fakeNetwork
	fakeMibSettings
	fakePresetLibrary
	fakeNotify
	fakeBackup
	fakeSimulator
	fakeLibrary
	fakeEditor
	fakeInterface
	fakeDebug
	fakeTeam
	fakeShared
	fakeThemes
	fakeSelf
}

func (f *fakeApp) Targets() *app.TargetBook { return f.book }
func (f *fakeApp) ChangeTargets(change func(*app.TargetBook) error) error {
	return f.book.Dated(change, time.Now())
}

// CheckTarget fails for 10.9.x.x, as an unreachable device does.
func (f *fakeApp) CheckTarget(ctx context.Context, address string) app.TargetCheck {
	f.mu.Lock()
	f.checked = append(f.checked, address)
	f.mu.Unlock()
	if f.slowCheck != nil {
		select {
		case <-f.slowCheck:
		case <-ctx.Done():
		}
	}
	c := app.TargetCheck{At: time.Date(2026, 12, 24, 14, 32, 0, 0, time.Local), Took: 12 * time.Millisecond, Who: f.who}
	if f.who == (devicesheet.Who{}) {
		c.Who = devicesheet.Who{Name: "sw-core", Location: "rack A1"}
	}
	if strings.HasPrefix(address, "10.9.") {
		c.Who, c.Error = devicesheet.Who{}, "request timeout"
	}
	return c
}

// DetectTargets answers what the test gave for each address, and says which
// identifiers it was asked with.
func (f *fakeApp) DetectTargets(ctx context.Context, addresses []string, profile *string, found func(app.FoundTarget)) error {
	f.mu.Lock()
	with := "any"
	if profile != nil {
		with = "profile " + *profile
	}
	f.detected = append(f.detected, strings.Join(addresses, " ")+" "+with)
	there := f.there
	f.mu.Unlock()
	if f.slowDetect != nil {
		select {
		case <-f.slowDetect:
		case <-ctx.Done():
			return nil
		}
	}
	for _, a := range addresses {
		got := there[a]
		got.IP = a
		found(got)
	}
	return nil
}

func (f *fakeApp) BindPreset(file, target string) (storage.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bound = append(f.bound, file+"@"+target)
	return storage.Session{}, nil
}

func (f *fakeApp) ListPresets() []preset.Info {
	if f.slowLibrary != nil {
		<-f.slowLibrary
	}
	return f.presets
}
func (f *fakeApp) MonitorLoadSessions() ([]storage.Session, error) { return f.sessions, nil }

func (f *fakeApp) StateSave(key, value string) error {
	f.stateMu.Lock()
	defer f.stateMu.Unlock()
	if f.state == nil {
		f.state = map[string]string{}
	}
	f.state[key] = value
	return nil
}

// stateOf is a document as last written, read under the lock a goroutine
// writes it under.
func (f *fakeApp) stateOf(key string) string {
	f.stateMu.Lock()
	defer f.stateMu.Unlock()
	return f.state[key]
}

func (f *fakeApp) SetSnmpVersion(v string) error { f.version <- v; return nil }
func (f *fakeApp) GeneralSettings() app.GeneralSettings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.general
}

func (f *fakeApp) StateLoad() (map[string]string, error) {
	f.stateMu.Lock()
	defer f.stateMu.Unlock()
	return maps.Clone(f.state), nil
}

// Document and SaveDocument are the documents as others may change them.
func (f *fakeApp) Document(key string) (string, error)    { return f.stateOf(key), nil }
func (f *fakeApp) SaveDocument(key, was, is string) error { return f.StateSave(key, is) }
func (f *fakeApp) TraySetLabels(show, quit string)        {}
func (f *fakeApp) MonitorCleanup(int) (int64, error)      { return 12, nil }
func (f *fakeApp) SaveGeneralSettings(_, g app.GeneralSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.general = g
	f.saved = append(f.saved, g)
	return nil
}

// catalogs are the words of each language a test asked for, read once: reading them for each
// test was a quarter of what the tests of the window took.
var catalogs = struct {
	sync.Mutex
	of map[string]*i18n.Catalog
}{of: map[string]*i18n.Catalog{}}

func inWords(t testing.TB, locale string) *i18n.Catalog {
	t.Helper()
	catalogs.Lock()
	defer catalogs.Unlock()
	if tr := catalogs.of[locale]; tr != nil {
		return tr
	}
	tr, err := i18n.Load(os.DirFS("../../frontend/src/i18n"), locale)
	if err != nil {
		t.Fatal(err)
	}
	catalogs.of[locale] = tr
	return tr
}

func newShell(t *testing.T, width int) *shell {
	t.Helper()
	tr := inWords(t, "en")
	s := &shell{t: t, size: image.Pt(width, 700), version: make(chan string, 4)}
	s.app = &fakeApp{version: s.version, general: app.GeneralSettings{
		Port: 161, TrapPort: 162, Timeout: 5, Retries: 1, WalkRepetitions: 50, RetentionDays: 30,
		TimeWatch: app.TimeWatch{Every: 5, Most: 5}, TrapNotifications: true, AutoCheckUpdates: true, Theme: "system",
		Look: app.Look{Theme: "lagune", Density: app.Comfortable, TextSize: 100},
	}, book: &app.TargetBook{
		List:   []app.Target{{Address: "127.0.0.1", Enabled: true}},
		Groups: []app.TargetGroup{{ID: "default", Name: "Default"}},
	}}
	m := newModel(func() {})
	m.teamOf = s.app.Team
	s.app.fakeIncidents.journal = &s.app.fakeJournal
	// No test tells the desktop: one that does reads what it was told.
	s.notes = &fakeNotifier{}
	m.desk.out = s.notes
	s.u = newUI(m, &names{}, "test", tr, s.app, os.DirFS("../../frontend/src/i18n"))
	s.u.heard = func(text string) { s.said = append(s.said, text) }
	// No test opens the browser: one that does records what it asked for.
	s.u.browse = func(string) {}
	// No test opens the system's dialogs: one that saves gives its own.
	s.u.files = &fakeDialogs{}
	// Linux's case everywhere: Gio's clipboard, which the router holds.
	s.u.rich = func(string, string) error { return errors.New("no rich clipboard in a test") }
	s.gtx = layout.Context{Ops: new(op.Ops), Source: s.r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	s.frame()
	return s
}

func (s *shell) frame() {
	s.gtx.Reset()
	s.gtx.Now = time.Now()
	s.gtx.Constraints = layout.Exact(s.size)
	s.ear.hears(s.u.th, s.gtx)
	s.u.layout(s.gtx)
	s.r.Frame(s.gtx.Ops)
	s.ear.heard(s.t, s.u.th, &s.r, s.gtx, s.size)
}

func (s *shell) press(name key.Name, mods key.Modifiers) {
	s.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	s.frame()
}

// push presses c as the keyboard does: the focus, then Return.
func (s *shell) push(c *widget.Clickable) {
	s.gtx.Execute(key.FocusCmd{Tag: c})
	s.frame()
	s.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	s.frame()
}

// shows says whether c is drawn and can be pressed.
func (s *shell) shows(c any) bool {
	s.gtx.Execute(key.FocusCmd{Tag: c})
	s.frame()
	return s.gtx.Focused(c)
}

// fromPanel presses what one of the panels of the map's toolbar holds, and closes it.
func (s *shell) fromPanel(p *topoPage, which barPanel, c *widget.Clickable) {
	s.t.Helper()
	p.openPanel(which)
	s.frame()
	s.push(c)
	p.bar.pop.Close()
	s.frame()
}

// panelWants opens one of these panels for what it says, and closes it.
func (s *shell) panelWants(p *topoPage, which barPanel, texts ...string) {
	s.t.Helper()
	p.openPanel(which)
	s.frame()
	s.wants(texts...)
	p.bar.pop.Close()
	s.frame()
}

func (s *shell) click(x, y int) {
	p := f32.Pt(float32(x), float32(y))
	s.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
	)
	s.frame()
}

// The window opens on Operations, as the webview does, and Ctrl and a tab's
// figure goes to that tab, in the webview's numbering: the Dashboard is 8.
func TestTheTabsAnswerTheWebviewsShortcuts(t *testing.T) {
	s := newShell(t, 1400)
	if tabs[s.u.tab.Selected].id != tabOperations {
		t.Fatalf("the window opened on tab %d", s.u.tab.Selected)
	}
	for _, c := range []struct {
		figure key.Name
		want   tabID
	}{{"3", tabHistory}, {"5", tabNetwork}, {"7", tabMIB}, {"8", tabDashboard}, {"1", tabOperations}, {"8", tabDashboard}} {
		s.press(c.figure, key.ModShortcut)
		s.frame()
		if got := tabs[s.u.tab.Selected].id; got != c.want {
			t.Errorf("Ctrl+%s: tab %d, want %d", c.figure, got, c.want)
		}
	}
	// A figure without the shortcut key is not one.
	s.press("3", 0)
	s.frame()
	if tabs[s.u.tab.Selected].id != tabDashboard {
		t.Error("3 alone changed the tab")
	}
}

// Ctrl+B folds the docked panel and unfolds it; on a narrow window it opens
// the drawer, which Escape and a click beside it close.
// The panel's right edge is App.svelte's resize handle: dragged, it sets the
// panel's width within the webview's bounds and what leaves the page room;
// focused, the arrows move it, Shift by more, Home and End to the bounds.
func TestTheMibPanelIsResized(t *testing.T) {
	s := newShell(t, 1400)
	edge, y := float32(panelWidth)-4, float32(400)
	drag := func(from, to float32) {
		s.r.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(from, y)},
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(to, y)},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(to, y)},
		)
		s.frame()
		s.frame()
	}
	drag(edge, edge+100)
	if s.u.panel.width != panelWidth+100 {
		t.Fatalf("dragged 100 dp to the right: %v", s.u.panel.width)
	}
	// A drag is many moves, each in a frame of its own, and the panel
	// follows the pointer through them: the handle moving with the width
	// does not count a move twice.
	at := float32(panelWidth+100) - 4
	s.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(at, y)})
	s.frame()
	for _, x := range []float32{at + 20, at + 40, at + 60, at + 30, at - 50} {
		s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)})
		s.frame()
		if want := panelWidth + 100 + unit.Dp(x-at); s.u.panel.width != want {
			t.Errorf("the pointer %v dp from where it took the handle: width %v, want %v", x-at, s.u.panel.width, want)
		}
	}
	s.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(at-50, y)})
	s.frame()
	if s.u.panel.width != panelWidth+50 {
		t.Fatalf("released 50 dp left of where it was taken: %v", s.u.panel.width)
	}
	drag(float32(panelWidth+50)-4, float32(panelWidth+100)-4)
	drag(float32(panelWidth+100)-4, 1300)
	if s.u.panel.width != maxPanelWidth {
		t.Errorf("dragged past the webview's bound: %v", s.u.panel.width)
	}
	drag(float32(maxPanelWidth)-4, 0)
	if s.u.panel.width != minPanelWidth {
		t.Errorf("dragged past the left: %v", s.u.panel.width)
	}
	// The page beside it keeps 500 dp of a 1200 dp window.
	s.size.X = 1200
	s.frame()
	drag(float32(minPanelWidth)-4, 1100)
	if s.u.panel.width != 700 {
		t.Errorf("dragged past the page's room: %v", s.u.panel.width)
	}
	s.size.X = 1400
	s.frame()

	s.u.panel.width = 0
	s.gtx.Execute(key.FocusCmd{Tag: &s.u.panel.resize})
	s.frame()
	for _, k := range []struct {
		name key.Name
		mods key.Modifiers
		want unit.Dp
	}{
		{key.NameRightArrow, 0, panelWidth + 10},
		{key.NameLeftArrow, key.ModShift, panelWidth - 40},
		{key.NameEnd, 0, maxPanelWidth},
		{key.NameHome, 0, minPanelWidth},
	} {
		s.press(k.name, k.mods)
		if s.u.panel.width != k.want {
			t.Errorf("%v %v: width %v, want %v", k.mods, k.name, s.u.panel.width, k.want)
		}
	}
	if w := s.u.panel.widthIn(s.gtx, panelWidth, 10000); w != int(minPanelWidth) {
		t.Errorf("the panel is drawn %d px wide", w)
	}
}

func TestCtrlBSwitchesThePanel(t *testing.T) {
	s := newShell(t, 1400)
	if s.u.panel.view(wide) != panelDocked {
		t.Fatal("a wide window opened without the panel")
	}
	s.press("B", key.ModShortcut)
	s.frame()
	if s.u.panel.view(wide) != panelRail {
		t.Error("Ctrl+B did not fold the panel")
	}
	// The rail's button unfolds it.
	s.click(railWidth/2, headerHeight+8+16)
	s.frame()
	if s.u.panel.view(wide) != panelDocked {
		t.Error("the rail's button did not unfold the panel")
	}

	s = newShell(t, 800)
	s.press("B", key.ModShortcut)
	s.frame()
	if !s.u.panel.drawer {
		t.Fatal("Ctrl+B did not open the drawer")
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if s.u.panel.drawer {
		t.Error("Escape did not close the drawer")
	}
	s.press("B", key.ModShortcut)
	s.frame()
	// Inside the drawer: it stays open.
	s.click(100, 300)
	s.frame()
	if !s.u.panel.drawer {
		t.Error("a click in the drawer closed it")
	}
	// Beside it, on the scrim.
	s.click(780, 300)
	s.frame()
	if s.u.panel.drawer {
		t.Error("a click beside the drawer did not close it")
	}
}

// The version switch writes the default version, and the header shows what
// was written.
func TestTheVersionSwitchWritesTheSettings(t *testing.T) {
	s := newShell(t, 1400)
	// The switch is in the header's right half; the first option met from
	// the right is v3.
	for x := s.size.X - 1; x > s.size.X/2 && versions[s.u.hdr.version.Selected] != "v3"; x -= 9 {
		s.click(x, headerHeight/2)
		s.u.docs.open = false
	}
	select {
	case v := <-s.version:
		if v != "v3" {
			t.Errorf("wrote %q", v)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("nothing was written")
	}
	s.frame()
	if s.u.m.head.version != "v3" || versions[s.u.hdr.version.Selected] != "v3" {
		t.Errorf("the header shows %q", s.u.m.head.version)
	}
}

// The header's simulator button opens the simulator, the buttons on the way
// opening their dialogs, which are closed again.
func TestTheHeadersSimulatorButtonOpensTheSimulator(t *testing.T) {
	s := newShell(t, 1400)
	x := 60
	for ; x < s.size.X && !s.u.sim.open; x += 9 {
		s.click(x, headerHeight/2)
		s.frame()
		s.u.targets.open, s.u.settings.open = false, false
	}
	if !s.u.sim.open {
		t.Fatal("the header's simulator button opened nothing")
	}
	// It is the middle of the status, which is centred on the window as the
	// webview's top bar centres it: it was against the settings, on the right.
	if mid := s.size.X / 2; x < mid-150 || x > mid+150 {
		t.Errorf("the simulator button starts at %d, in a header %d wide", x, s.size.X)
	}
	s.press(key.NameEscape, 0)
	if s.u.sim.open || s.u.toasts.Len() != 0 {
		t.Fatalf("the simulator is open: %v; %d toasts", s.u.sim.open, s.u.toasts.Len())
	}
}

// The status is centred on the window, short of the controls either side.
func TestTheStatusIsCentredBetweenTheControls(t *testing.T) {
	for _, c := range []struct{ width, from, to, w, want int }{
		{1400, 300, 1100, 400, 500}, // room: centred on the window
		{1400, 600, 1100, 400, 600}, // the left side is long: as near the centre as it may
		{1400, 300, 800, 400, 400},  // the right side is long
		{1000, 400, 600, 400, 400},  // no room: against the left side
	} {
		if got := centredBetween(c.width, c.from, c.to, c.w); got != c.want {
			t.Errorf("centredBetween(%d, %d, %d, %d) = %d, want %d", c.width, c.from, c.to, c.w, got, c.want)
		}
	}
}
