package native

import (
	"image"
	"image/color"
	"io/fs"
	"maps"
	"strconv"
	"sync"
	"sync/atomic"

	gioapp "gioui.org/app"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

func alpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

// names gives OIDs the names the loaded MIBs give them, once the application
// has loaded them.
type names struct {
	mu     sync.Mutex
	name   func([]string) map[string]mib.OidName
	info   func(string) mib.OidInfo
	cache  map[string]mib.OidName
	counts map[string]countedBy
	loaded bool
	turn   int
}

// rev is another once the names are, in the MIBs or in the language.
func (n *names) rev(locale string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return locale + strconv.Itoa(n.turn)
}

// ready gives the names the loaded MIBs give, from now on.
func (n *names) ready(name func([]string) map[string]mib.OidName, info func(string) mib.OidInfo) {
	n.mu.Lock()
	n.name, n.info, n.loaded, n.cache, n.counts = name, info, true, map[string]mib.OidName{}, map[string]countedBy{}
	n.turn++
	n.mu.Unlock()
}

// forget has every name asked again: the MIBs loaded are others.
func (n *names) forget() {
	n.mu.Lock()
	n.cache, n.counts = map[string]mib.OidName{}, map[string]countedBy{}
	n.turn++
	n.mu.Unlock()
}

// of is the object and instance naming oid, or "" before the MIBs are loaded
// and for an OID none of them names.
func (n *names) of(oid string) (object, instance string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.loaded {
		return "", ""
	}
	name, ok := n.cache[oid]
	if !ok {
		name = n.name([]string{oid})[oid]
		n.cache[oid] = name
	}
	return name.Object, name.Instance
}

// figures is what those read at oid count, as the MIBs say.
func (n *names) figures(oid string) countedBy {
	object, _ := n.of(oid)
	n.mu.Lock()
	defer n.mu.Unlock()
	if object == "" || n.info == nil {
		return countedBy{name: object}
	}
	c, ok := n.counts[oid]
	if !ok {
		c = countedBy{object, n.info(oid).Writing.Measure()}
		n.counts[oid] = c
	}
	return c
}

// discovered is the name discovery found for a reading — the port's own — or
// "". A discovered label that is a bare number is a READING, not a name: the
// bundled Server preset discovers processors by walking hrProcessorLoad
// itself, so its labels are the loads at bind time.
func discovered(w preset.Widget, oid string) string {
	if l := w.OIDLabels[oid]; l != "" {
		if _, err := strconv.ParseFloat(l, 64); err != nil || calc.IsKey(oid) {
			return l
		}
	}
	return ""
}

// label is how a reading is called on screen: the name discovery found, else
// the MIB's, else the OID.
func (n *names) label(w preset.Widget, oid string) string {
	if l := discovered(w, oid); l != "" {
		return l
	}
	if obj, inst := n.of(oid); obj != "" {
		if inst != "" {
			return obj + "." + inst
		}
		return obj
	}
	return oid
}

type ui struct {
	hearing hearing
	// frames is held while a frame is laid out: the map's own window lays out this
	// same ui, from a goroutine of its own. Nothing is asked of a window under it, since
	// the other may be waiting for it.
	frames sync.Mutex
	aside  mapWindow
	docs   docsWindow
	// view is the window's handle, for the dialogs modal to it.
	view gioapp.ViewEvent
	th   *kit.Theme
	// zoom is the size chosen for the text, 1 being as it is.
	zoom float32
	// shut says that this window may not work, since the account has another: it says why
	// in the place of everything else.
	shut bool
	// dialogs are those SnmpLens's own window drew in its last frame.
	dialogs []*kit.Dialog
	// welcome is said the first time this window is the one SnmpLens opens.
	welcome welcome
	instead instead
	// browse opens a web address in the person's browser; a test records it.
	browse func(url string)
	// raise brings this window back in front of the browser, where a program may; nil where
	// there is none to raise.
	raise func()
	// debug is the SNMP debug panel under the pages.
	debug debugPanel
	// layoutDoc keeps the sizes dragged in this window (layoutdoc.go).
	layoutDoc layoutKeeper
	// upd is the update banner.
	upd updateBanner
	// heard, when set, is given each message as the window shows it: what a
	// test reads, since the frame is what takes them.
	heard func(string)
	// tr is the language the window speaks, and spoken the same for what is said by
	// another goroutine than the window's.
	tr     *i18n.Catalog
	spoken atomic.Pointer[i18n.Catalog]
	// team is the server this window works on, when it works on one (team.go), and
	// shared the files it has of it (teamfiles.go).
	team   teamUI
	sure   sureForm
	shared sharedUI
	// deco is the title bar's buttons while the window draws its own, nil
	// while the system draws one.
	deco    *widget.Decorations
	m       *model
	names   *names
	version string
	// app is what the window asks of the application beyond the samples,
	// and locales the translations, read again when the language changes.
	app     windowSource
	locales fs.FS
	// files is the system's file dialogs, which a test replaces.
	files fileDialogs
	// rich puts HTML and text on the system's clipboard together, where it
	// can (writeRich); a test replaces it, and never touches the system's.
	rich func(markup, plain string) error

	hdr header
	// anon is Anonymous Mode, this window's alone: off at every start.
	anon     anonymizer
	anonTip  kit.Tip
	panel    panel
	tab      kit.Choice
	settings settingsDialog
	targets  targetsDialog
	// checks is what the last test of each target gave, by its address, and
	// tests those under way: they outlive the window they are asked from.
	checks map[string]*targetCheck
	// off are the versions of SNMP that are not allowed, and refuses those the
	// supervision does not take (versions.go).
	off, refuses snmp.Versions
	told         targetFacts
	tests        targetTests
	sheet        sheetDialog
	toasts       kit.Toasts
	mib          mibTree
	ops          operations
	isolated     targetIsolation
	traps        trapsPage
	events       eventsPage
	incidents    incidentsPage
	maint        maintenancePage
	history      historyPage
	known        knownTargets
	watching     watchPage
	local        localBoards
	drawn        drawnSessions
	network      networkPage
	sim          simDialog
	timeServe    timeServe
	nets         simNets
	lib          libraryPage
	imp          mibImport
	editor       mibEditor
	finder       mibFinder

	dash dashPage

	trial *ruleTester // open, or nil
}

func newUI(m *model, n *names, version string, tr *i18n.Catalog, src windowSource, locales fs.FS) *ui {
	u := &ui{th: kit.NewTheme(), tr: tr, m: m, names: n, version: version, app: src, locales: locales, files: systemDialogs{}, rich: writeRich, browse: openURL}
	u.dash.init()
	u.mib.init()
	u.ops.init()
	// The webview's first tab.
	u.tab.Selected = indexOf(tabOperations)
	u.dress()
	u.speaks(tr)
	u.th.Glyph = u.glyphName
	return u
}

// speaks has the window say everything in a language.
func (u *ui) speaks(tr *i18n.Catalog) {
	u.tr = tr
	u.spoken.Store(tr)
	u.m.desk.setTranslator(tr)
}

// frame is what the window draws, from a snapshot of the model taken under
// its lock: the supervision's samples are appended while the frame is drawn.
type frame struct {
	status  message
	started bool
	head    head
	// mibs is how many MIBs loaded, -1 until they have.
	mibs int
	// sessions are the ones bound from a preset, the Dashboard's, boards what
	// it offers of them, and series the readings of the one it shows, by
	// session and OID.
	sessions []storage.Session
	boards   []board
	board    board
	series   map[string]map[string][]point
	// monitor is every session, the Monitor tab's, with which are polling,
	// what the poll clock said of the ones that cannot keep up.
	monitor []storage.Session
	running map[string]bool
	overrun map[string]monitor.Overrun
	// watch is what each session read last and what is in alert, the Monitor tab's.
	watch watchNews
	// waits are the sessions whose stored readings are being read.
	waits map[string]bool
}

func (u *ui) snapshot() frame {
	u.m.mu.Lock()
	defer u.m.mu.Unlock()
	f := frame{status: u.m.status, started: u.m.started, head: u.m.head, mibs: u.m.mibs,
		monitor: append([]storage.Session(nil), u.m.sessions...), running: maps.Clone(u.m.running), overrun: maps.Clone(u.m.overrun)}
	f.sessions, f.boards = u.drawn.of(u, f.monitor, f.running, u.m.watch.rev)
	if tabs[u.tab.Selected].id == tabMonitor {
		// A round and what stands are never written once they are one.
		f.watch = u.m.watchedLocked()
	}
	if len(f.boards) > 0 {
		f.board = u.dash.whole(f.boards[boardAt(f.boards, u.dash.sel)])
		f.series = map[string]map[string][]point{}
		for _, s := range f.board.sessions {
			f.series[s.ID] = maps.Clone(u.m.series[s.ID])
		}
	}
	if d := u.dash.draft; d != nil {
		for _, s := range d.sessions {
			if f.series == nil {
				f.series = map[string]map[string][]point{}
			}
			f.series[s.ID] = maps.Clone(u.m.series[s.ID])
		}
		d.over(&f)
	}
	if tabs[u.tab.Selected].id == tabDashboard {
		for _, s := range f.board.sessions {
			if !isNewBoard(s.ID) {
				u.m.wantLocked(s.ID)
			}
		}
	}
	f.waits = map[string]bool{}
	for id, c := range u.m.stored {
		if c == curvesAsked {
			f.waits[id] = true
		}
	}
	return f
}

// say is a message in the window's language.
func (u *ui) say(m message) string {
	if m.key == "" {
		return m.text
	}
	return u.tr.T(m.key, m.args...)
}

// label draws one line of text.
func (u *ui) label(gtx C, size unit.Sp, col color.NRGBA, s string, weight font.Weight, align text.Alignment) D {
	l := u.th.Label(size, col, s).Aligned(align)
	l.Weight = weight
	return l.Layout(gtx)
}

// measure is how wide one line of text is.
func (u *ui) measure(gtx C, size unit.Sp, s string, weight font.Weight) int {
	m := op.Record(gtx.Ops)
	defer m.Stop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Dp(100))}
	return u.label(gtx, size, color.NRGBA{A: 255}, s, weight, text.Start).Size.X
}

// labelAt draws one line of text in a box of the given width at (x, y).
func (u *ui) labelAt(gtx C, x, y, w int, size unit.Sp, col color.NRGBA, s string, weight font.Weight, align text.Alignment) D {
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(w, gtx.Dp(400))}
	if align != text.Start {
		// Centred or right-aligned text needs the whole width to align in;
		// text from the start measures itself, which a legend relies on.
		g.Constraints.Min.X = w
	}
	return u.label(g, size, col, s, weight, align)
}
