package native

import (
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"maps"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// The chart palette of utils/chartPalette.js: series are told apart by it in
// both themes.
var palette = []color.NRGBA{rgb(0x3987e5), rgb(0xd95926), rgb(0x199e70), rgb(0xc98500),
	rgb(0xd55181), rgb(0x008300), rgb(0x9085e9), rgb(0xe66767)}

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

func alpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

// names gives OIDs the names the loaded MIBs give them, once the application
// has loaded them.
type names struct {
	mu     sync.Mutex
	name   func([]string) map[string]mib.OidName
	cache  map[string]mib.OidName
	loaded bool
}

// ready gives the names the loaded MIBs give, from now on.
func (n *names) ready(name func([]string) map[string]mib.OidName) {
	n.mu.Lock()
	n.name, n.loaded, n.cache = name, true, map[string]mib.OidName{}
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
	th *kit.Theme
	// welcome is said the first time this window is the one SnmpLens opens.
	welcome welcome
	// browse opens a web address in the person's browser; a test records it.
	browse func(url string)
	// debug is the SNMP debug panel under the pages.
	debug debugPanel
	// layoutDoc keeps the sizes dragged in this window (layoutdoc.go).
	layoutDoc layoutKeeper
	// upd is the update banner.
	upd updateBanner
	// heard, when set, is given each message as the window shows it: what a
	// test reads, since the frame is what takes them.
	heard func(string)
	// tr is the language the window speaks.
	tr *i18n.Catalog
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
	toasts   kit.Toasts
	mib      mibTree
	ops      operations
	traps    trapsPage
	events   eventsPage
	history  historyPage
	monitor  monitorPage
	network  networkPage
	sim      simDialog
	lib      libraryPage
	imp      mibImport
	editor   mibEditor
	finder   mibFinder

	// The Dashboard's: one tab per bound session, the one shown, the page's
	// scrolling and each chart's state.
	sessionTabs []widget.Clickable
	// dashAccept is the overrun banner's "keep my cadence" over the
	// Dashboard.
	dashAccept    widget.Clickable
	dashMake      widget.Clickable
	dashAcceptTip kit.Tip
	sel           int
	list          widget.List
	charts        map[string]*chartState
}

func newUI(m *model, n *names, version string, tr *i18n.Catalog, src windowSource, locales fs.FS) *ui {
	u := &ui{th: kit.NewTheme(), tr: tr, m: m, names: n, version: version, app: src, locales: locales, files: systemDialogs{}, rich: writeRich, browse: openURL, charts: map[string]*chartState{}}
	u.list.Axis = layout.Vertical
	u.mib.init()
	u.ops.init()
	// The webview's first tab.
	u.tab.Selected = indexOf(tabOperations)
	u.dress()
	m.desk.setTranslator(tr)
	return u
}

// dress takes the colours of the theme the window is to be drawn in, at the
// start of every frame: the desktop may switch while the window is open.
func (u *ui) dress() {
	u.th.SetDark(u.m.dark())
}

// frame is what the window draws, from a snapshot of the model taken under
// its lock: the supervision's samples are appended while the frame is drawn.
type frame struct {
	status  message
	started bool
	head    head
	// mibs is how many MIBs loaded, -1 until they have.
	mibs int
	// sessions are the ones bound from a preset, the Dashboard's, and
	// series the readings of the one it shows.
	sessions []storage.Session
	series   map[string][]point
	// monitor is every session, the Monitor tab's, with which are polling,
	// what the poll clock said of the ones that cannot keep up, and every
	// session's readings by OID.
	monitor []storage.Session
	running map[string]bool
	overrun map[string]monitor.Overrun
	all     map[string]map[string][]point
}

func (u *ui) snapshot() frame {
	u.m.mu.Lock()
	defer u.m.mu.Unlock()
	f := frame{status: u.m.status, started: u.m.started, head: u.m.head, mibs: u.m.mibs,
		monitor: append([]storage.Session(nil), u.m.sessions...), running: maps.Clone(u.m.running), overrun: maps.Clone(u.m.overrun)}
	for _, s := range f.monitor {
		if s.Preset != nil {
			f.sessions = append(f.sessions, s)
		}
	}
	if tabs[u.tab.Selected].id == tabMonitor {
		// The slices are only ever appended to or re-sliced, so their
		// headers, copied now, stay valid for this frame; the maps are not.
		f.all = make(map[string]map[string][]point, len(u.m.series))
		for id, byOID := range u.m.series {
			f.all[id] = maps.Clone(byOID)
		}
	}
	if u.sel >= len(f.sessions) {
		u.sel = 0
	}
	if len(f.sessions) > 0 {
		// The slices are only ever appended to or re-sliced, so their
		// headers, copied now, stay valid for this frame.
		f.series = map[string][]point{}
		for oid, ps := range u.m.series[f.sessions[u.sel].ID] {
			f.series[oid] = ps
		}
	}
	return f
}

// dashboardPage is the Dashboard tab: one tab per session bound from a
// preset, and the one chosen drawn on the twelve-column grid.
func (u *ui) dashboardPage(gtx C, f frame) D {
	for len(u.sessionTabs) < len(f.sessions) {
		u.sessionTabs = append(u.sessionTabs, widget.Clickable{})
	}
	for i := range f.sessions {
		if u.sessionTabs[i].Clicked(gtx) {
			u.sel = i
			f = u.snapshot()
		}
	}
	if len(f.sessions) == 0 {
		if u.dashMake.Clicked(gtx) {
			u.askToMakePreset()
		}
		return layout.Center.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return u.label(gtx, 14, u.th.C.Muted, u.say(f.status), font.Normal, text.Middle)
				}),
				layout.Rigid(func(gtx C) D {
					if !u.m.assist.found {
						return D{}
					}
					return layout.Inset{Top: 14}.Layout(gtx,
						u.th.Button(&u.dashMake, kit.Secondary, u.tr.T("native.assistant.makeButton")).WithIcon("message-square").Layout)
				}),
			)
		})
	}
	s := f.sessions[u.sel]
	if u.dashAccept.Clicked(gtx) {
		go u.app.MonitorAcceptSlow(s.ID)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.sessionBar(gtx, f) }),
		layout.Flexed(1, func(gtx C) D {
			return material.List(u.th.Material(), &u.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx C) D {
					// The guardrail's question, asked over the dashboard as
					// the webview asks it: the session polls slower than it
					// was bound to.
					o, slow := f.overrun[s.ID]
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							if !slow {
								return D{}
							}
							return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
								return u.overrunBanner(gtx, o, &u.dashAccept, &u.dashAcceptTip)
							})
						}),
						layout.Rigid(func(gtx C) D { return u.dashboard(gtx, s, f.series) }),
					)
				})
			})
		}),
	)
}

func (u *ui) sessionBar(gtx C, f frame) D {
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
		children := make([]layout.FlexChild, 0, len(f.sessions)+2)
		for i, s := range f.sessions {
			children = append(children, layout.Rigid(func(gtx C) D {
				return u.sessionTab(gtx, &u.sessionTabs[i], i == u.sel, s)
			}))
		}
		// Whether the session shown is polling, as the webview's .state says.
		c := u.th.C
		state, col := u.tr.T("monitor.stopped"), c.Muted
		if f.running[f.sessions[u.sel].ID] {
			state, col = u.tr.T("monitor.running"), c.Good
		}
		children = append(children,
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D { return u.pill(gtx, state, col, kit.Mix(col, c.Card, 0.15)) })
			}),
		)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// sessionTab is one session's: the preset's name and the target, as a pill
// under the page's tabs.
func (u *ui) sessionTab(gtx C, click *widget.Clickable, active bool, s storage.Session) D {
	return layout.Inset{Right: 6, Top: 6, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Left: 10, Right: 10, Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
				name := s.Preset.Name
				if name == "" {
					name = s.Name
				}
				col := u.th.C.Muted
				if active || click.Hovered() {
					col = u.th.C.Text
				}
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return u.label(gtx, 13, col, name, font.Medium, text.Start) }),
					layout.Rigid(func(gtx C) D {
						target := ""
						if len(s.Targets) > 0 {
							target = s.Targets[0]
						}
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
							return u.th.Code(11, u.th.C.Muted, u.anon.shownAddr(target)).Layout(gtx)
						})
					}),
				)
			})
			call := m.Stop()
			r := image.Rectangle{Max: dims.Size}
			switch {
			case active:
				kit.Fill(gtx, kit.Wash(u.th.C.Accent, 0.15), r, gtx.Dp(5))
				kit.Outline(gtx, kit.Wash(u.th.C.Accent, 0.4), r, gtx.Dp(5), gtx.Dp(1))
			case click.Hovered():
				kit.Fill(gtx, u.th.C.Hover(), r, gtx.Dp(5))
			}
			call.Add(gtx.Ops)
			if gtx.Focused(click) {
				kit.FocusRing(gtx, u.th, dims.Size, gtx.Dp(5))
			}
			pointer.CursorPointer.Add(gtx.Ops)
			return dims
		})
	})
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

// cell is a widget's place on the twelve-column grid, in cells.
type cell struct{ x, y, w, h int }

// place is the CSS grid's placement as the stylesheet asks for it: a widget the
// preset places goes where it says, the others to the first room in reading
// order.
func place(ws []preset.Widget) []cell {
	taken := map[[2]int]bool{}
	mark := func(c cell) {
		for y := c.y; y < c.y+c.h; y++ {
			for x := c.x; x < c.x+c.w; x++ {
				taken[[2]int{x, y}] = true
			}
		}
	}
	free := func(c cell) bool {
		for y := c.y; y < c.y+c.h; y++ {
			for x := c.x; x < c.x+c.w; x++ {
				if taken[[2]int{x, y}] {
					return false
				}
			}
		}
		return true
	}
	out := make([]cell, len(ws))
	placed := make([]bool, len(ws))
	for i, w := range ws {
		if w.Layout != nil && w.Layout.W > 0 {
			out[i] = cell{w.Layout.X, w.Layout.Y, w.Layout.W, w.Layout.Height()}
			placed[i] = true
			mark(out[i])
		}
	}
	for i, w := range ws {
		if placed[i] {
			continue
		}
		c := cell{w: 6, h: 1}
		if w.Kind == preset.KindChart {
			c.w = 12
		}
	search:
		for y := 0; ; y++ {
			for x := 0; x+c.w <= 12; x++ {
				if free(cell{x, y, c.w, c.h}) {
					c.x, c.y = x, y
					break search
				}
			}
		}
		out[i] = c
		mark(c)
	}
	return out
}

const (
	cardPad   = 10 // dp
	titleH    = 22 // dp
	minRowH   = 92 // dp
	gridGap   = 12 // dp
	cellMinW  = 66 // dp
	cellH     = 40 // dp
	cellGap   = 6  // dp
	chartH    = 190
	statusH   = 52
	valueLine = 22
)

// natural is the height a widget's content needs at a width, in pixels: rows
// size themselves to their content, the preset's h being a minimum.
func (u *ui) natural(gtx C, w preset.Widget, width int) int {
	inner := width - 2*gtx.Dp(cardPad)
	head := gtx.Dp(cardPad*2 + titleH)
	switch w.Kind {
	case preset.KindValue, preset.KindRate:
		if len(w.OIDs) == 1 {
			return head + gtx.Dp(46)
		}
		return head + len(w.OIDs)*gtx.Dp(valueLine)
	case preset.KindStatus:
		return head + len(w.OIDs)*(gtx.Dp(statusH)+gtx.Dp(cellGap))
	case preset.KindGrid:
		per := max(1, (inner+gtx.Dp(cellGap))/(gtx.Dp(cellMinW)+gtx.Dp(cellGap)))
		rows := (len(w.OIDs) + per - 1) / per
		return head + rows*gtx.Dp(cellH) + max(0, rows-1)*gtx.Dp(cellGap)
	case preset.KindChart:
		return head + gtx.Dp(chartH)
	case preset.KindMap:
		aspect := 4.0 / 3
		if w.Map != nil {
			aspect = w.Map.AspectOr()
		}
		return head + int(float64(inner)/aspect)
	}
	return head + gtx.Dp(40)
}

func (u *ui) dashboard(gtx C, s storage.Session, series map[string][]point) D {
	ws := s.Preset.Widgets
	cells := place(ws)
	W := gtx.Constraints.Max.X
	gap := gtx.Dp(gridGap)
	colW := float64(W-11*gap) / 12
	widthOf := func(c cell) int { return int(math.Round(colW*float64(c.w))) + (c.w-1)*gap }

	rows := 0
	for _, c := range cells {
		rows = max(rows, c.y+c.h)
	}
	rowH := make([]int, rows)
	for i := range rowH {
		rowH[i] = gtx.Dp(minRowH)
	}
	// One-row widgets first, then taller ones grow their last row if what
	// they span is not enough — roughly what a CSS grid's auto rows do.
	order := make([]int, len(ws))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return cells[order[a]].h < cells[order[b]].h })
	for _, i := range order {
		c := cells[i]
		need := u.natural(gtx, ws[i], widthOf(c))
		have := (c.h - 1) * gap
		for r := c.y; r < c.y+c.h; r++ {
			have += rowH[r]
		}
		if need > have {
			rowH[c.y+c.h-1] += need - have
		}
	}
	tops := make([]int, rows+1)
	for r := 0; r < rows; r++ {
		tops[r+1] = tops[r] + rowH[r] + gap
	}

	for i, w := range ws {
		c := cells[i]
		x := int(math.Round(float64(c.x) * (colW + float64(gap))))
		y := tops[c.y]
		h := tops[c.y+c.h] - gap - y
		stack := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(widthOf(c), h))
		u.card(g, fmt.Sprintf("%s/%d", s.ID, i), w, s, series)
		stack.Pop()
	}
	return D{Size: image.Pt(W, max(0, tops[rows]-gap))}
}

func (u *ui) card(gtx C, key string, w preset.Widget, s storage.Session, series map[string][]point) {
	size := gtx.Constraints.Min
	rr := clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6))
	paint.FillShape(gtx.Ops, u.th.C.Card, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, u.th.C.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())

	pad := gtx.Dp(cardPad)
	inner := image.Pt(size.X-2*pad, size.Y-2*pad-gtx.Dp(titleH))
	u.labelAt(gtx, pad, pad, inner.X, 12, u.th.C.Muted, strings.ToUpper(w.Title), font.Bold, text.Start)

	defer op.Offset(image.Pt(pad, pad+gtx.Dp(titleH))).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Exact(inner)
	switch w.Kind {
	case preset.KindValue, preset.KindRate:
		u.values(g, w, series)
	case preset.KindStatus:
		u.statuses(g, w, series)
	case preset.KindGrid:
		u.grid(g, w, s, series)
	case preset.KindChart:
		st := u.charts[key]
		if st == nil {
			st = &chartState{}
			u.charts[key] = st
		}
		u.chart(g, st, w, s, series)
	case preset.KindMap:
		u.drawMap(g, w, series)
	default:
		u.labelAt(g, 0, 0, inner.X, 12, u.th.C.Muted, u.tr.T("dashboard.unknownWidget", "kind", w.Kind), font.Normal, text.Start)
	}
}

// reading is what a value or rate tile shows for one OID.
func (u *ui) reading(w preset.Widget, oid string, series map[string][]point) (string, color.NRGBA) {
	p := latest(series, oid)
	if p == nil || p.absent() {
		return "—", u.th.C.Muted
	}
	if p.err != "" {
		return p.why(), u.th.C.Bad
	}
	obj, _ := u.names.of(oid)
	if w.Kind == preset.KindRate {
		if p.rate == nil {
			return "—", u.th.C.Muted
		}
		return formatter(obj, p.typ, w.Unit, true)(*p.rate), u.th.C.Text
	}
	if p.value == nil {
		return "—", u.th.C.Muted
	}
	return formatter(obj, p.typ, w.Unit, false)(*p.value), u.th.C.Text
}

func (u *ui) values(gtx C, w preset.Widget, series map[string][]point) {
	width := gtx.Constraints.Max.X
	if len(w.OIDs) == 1 {
		v, col := u.reading(w, w.OIDs[0], series)
		u.labelAt(gtx, 0, 0, width, 26, col, v, font.Bold, text.Start)
		u.reference(gtx, 0, gtx.Dp(32), width, 11, w, w.OIDs[0])
		return
	}
	for i, oid := range w.OIDs {
		y := i * gtx.Dp(valueLine)
		v, col := u.reading(w, oid, series)
		u.reference(gtx, 0, y+gtx.Dp(1), width*6/10, 11, w, oid)
		u.labelAt(gtx, width*6/10, y, width*4/10, 13, col, v, font.Bold, text.End)
	}
}

func (u *ui) statuses(gtx C, w preset.Widget, series map[string][]point) {
	width := gtx.Constraints.Max.X
	for i, oid := range w.OIDs {
		y := i * (gtx.Dp(statusH) + gtx.Dp(cellGap))
		word, kind := stateOf(latest(series, oid), w.Labels)
		u.stateCell(gtx, image.Rect(0, y, width, y+gtx.Dp(statusH)), u.names.label(w, oid), word, kind, 18)
	}
}

func (u *ui) grid(gtx C, w preset.Widget, s storage.Session, series map[string][]point) {
	width := gtx.Constraints.Max.X
	gap := gtx.Dp(cellGap)
	per := max(1, (width+gap)/(gtx.Dp(cellMinW)+gap))
	cw := (width - (per-1)*gap) / per
	for i, oid := range w.OIDs {
		x := (i % per) * (cw + gap)
		y := (i / per) * (gtx.Dp(cellH) + gap)
		name := shortPort(w.OIDLabels[oid])
		if name == "" {
			name = instanceOf(oid)
		}
		word, kind := cellOf(latest(series, oid), w, s.Thresholds[oid])
		u.stateCell(gtx, image.Rect(x, y, x+cw, y+gtx.Dp(cellH)), name, word, kind, 12)
	}
}

// cellOf is what a grid's cell says: a state's word, or a measurement, which is
// written in the widget's unit and is bad when it leaves the band an alert is
// raised for.
func cellOf(p *point, w preset.Widget, band *storage.Thresholds) (string, kit.State) {
	word, kind := stateOf(p, w.Labels)
	if kind != kit.StateValue || w.Labels[strconv.FormatInt(int64(math.Round(*p.value)), 10)] != "" {
		return word, kind
	}
	if w.Unit != "" || p.typ == calc.Type {
		word = inUnit(w.Unit)(*p.value)
	}
	if classify(p.value, band) {
		kind = kit.StateBad
	}
	return word, kind
}

// stateCell is StatusTile's cell: the colour on the left border only, "a
// wall of forty-eight filled cells is a wall of colour, and the one that is
// down has to be the thing you see".
func (u *ui) stateCell(gtx C, r image.Rectangle, name, word string, kind kit.State, size unit.Sp) {
	rr := clip.UniformRRect(r, gtx.Dp(3))
	bg := u.th.C.Cell
	if kind == kit.StateBad {
		bg = kit.Mix(u.th.C.Bad, u.th.C.Cell, 0.16)
	}
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	pad := gtx.Dp(7)
	w := r.Dx() - 2*pad
	u.labelAt(gtx, r.Min.X+pad, r.Min.Y+gtx.Dp(3), w, 10, u.th.C.Muted, name, font.Normal, text.Start)
	col := u.th.C.Text
	if kind == kit.StateFailed {
		col = u.th.C.Bad
	}
	// The state's mark beside its word, as a port's LED is beside its number.
	y := r.Max.Y - gtx.Dp(4) - gtx.Sp(size) - gtx.Dp(3)
	side := gtx.Dp(7)
	func() {
		defer op.Offset(image.Pt(r.Min.X+pad, y+(gtx.Sp(size)+gtx.Dp(4)-side)/2)).Push(gtx.Ops).Pop()
		u.mark(gtx, u.th.C.Kind(kind), 7)
	}()
	u.labelAt(gtx, r.Min.X+pad+side+gtx.Dp(5), y, w-side-gtx.Dp(5), size, col, word, font.Medium, text.Start)
}

// drawMap draws a map widget's shapes, placed in percentages of a box of the
// drawing's own aspect, coloured as the cells are.
func (u *ui) drawMap(gtx C, w preset.Widget, series map[string][]point) {
	if w.Map == nil {
		return
	}
	width := gtx.Constraints.Max.X
	height := int(float64(width) / w.Map.AspectOr())
	if height > gtx.Constraints.Max.Y {
		height = gtx.Constraints.Max.Y
	}
	px := func(xp, yp float64) image.Point {
		return image.Pt(int(xp/100*float64(width)), int(yp/100*float64(height)))
	}
	paint.FillShape(gtx.Ops, u.th.C.Cell, clip.UniformRRect(image.Rect(0, 0, width, height), gtx.Dp(4)).Op(gtx.Ops))
	for _, sh := range w.Map.Shapes {
		var kind kit.State = -1
		if sh.OID != "" {
			_, kind = stateOf(latest(series, sh.OID), w.Labels)
		}
		switch sh.Type {
		case "rect":
			r := image.Rectangle{Min: px(sh.X, sh.Y), Max: px(sh.X+sh.W, sh.Y+sh.H)}
			rr := clip.UniformRRect(r, gtx.Dp(2))
			fill := u.th.C.Cell
			if kind >= 0 {
				fill = alpha(u.th.C.Kind(kind), 0x70)
			}
			paint.FillShape(gtx.Ops, fill, rr.Op(gtx.Ops))
			border := u.th.C.Border
			if kind >= 0 {
				border = u.th.C.Kind(kind)
			}
			paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
			if sh.Text != "" {
				u.labelAt(gtx, r.Min.X, r.Min.Y+(r.Dy()-gtx.Sp(10))/2-gtx.Dp(2), r.Dx(), 10, u.th.C.Text, sh.Text, font.Medium, text.Middle)
			}
		case "line":
			var p clip.Path
			p.Begin(gtx.Ops)
			a, b := px(sh.X, sh.Y), px(sh.X2, sh.Y2)
			p.MoveTo(layoutPt(a))
			p.LineTo(layoutPt(b))
			col := u.th.C.Muted
			if kind >= 0 {
				col = u.th.C.Kind(kind)
			}
			paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(2))}.Op())
		case "dot":
			c := px(sh.X, sh.Y)
			r := gtx.Dp(6)
			col := u.th.C.Muted
			if kind >= 0 {
				col = u.th.C.Kind(kind)
			}
			paint.FillShape(gtx.Ops, col, clip.Ellipse{Min: c.Sub(image.Pt(r, r)), Max: c.Add(image.Pt(r, r))}.Op(gtx.Ops))
		case "label":
			c := px(sh.X, sh.Y)
			bw := gtx.Dp(260)
			u.labelAt(gtx, c.X-bw/2, c.Y-gtx.Sp(11)/2-gtx.Dp(2), bw, 11, u.th.C.Muted, sh.Text, font.Normal, text.Middle)
		}
	}
}
