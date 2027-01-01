package native

import (
	"context"
	"image"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// dashSource is what the Dashboard asks of the application.
type dashSource interface {
	SetBoard(sessionID string, b engine.Board) (storage.Session, error)
	CreateBoard(target string, b engine.Board) (storage.Session, error)
	DraftPreset(file, target string) (engine.Board, error)
	ReadWidget(ctx context.Context, target string, w preset.Widget) (app.WidgetRead, error)
	FindObjects(text string, limit int) []mib.ObjectInfo
	TableOf(oid string) (*mib.TableInfo, error)
	LoadSeries(sessionID string, oids []string, from, to string, stepSec int) ([]storage.Bucket, error)
	LoadStates(sessionID string, oids []string, from, to string, stepSec int, states bool) ([]storage.StateBucket, error)
	DeviceEvents(targets []string, f events.Filter) (events.Page, error)
	MapPicture(name string) ([]byte, error)
}

// dashPage is the Dashboard's own: which board is shown, over how long, and
// what each card remembers between frames.
type dashPage struct {
	sel    string
	tabs   map[string]*widget.Clickable
	accept map[string]*widget.Clickable
	tips   map[string]*kit.Tip
	make   widget.Clickable
	list   widget.List
	// period, past its first choice, is what every widget shows whatever its
	// own says: looking back over a day is not setting six widgets.
	period kit.Select
	cards  map[string]*dashCard
	// full is the chart shown alone, "" for none.
	full string
	past map[pastKey]*past
	// pictures are the maps' backgrounds, read once.
	pictures map[string]*mapPicture
	// events are what the boards' events widgets show (dashnotes.go).
	events map[eventsKey]*dashEvents
	form   *widgetForm
	// draft is the board being arranged (dashedit.go), adding the widget being
	// added to it (dashadd.go), and starting, saving and deleting the dialogs
	// about a whole board (dashnew.go).
	draft    *boardDraft
	adding   *addForm
	starting *newBoard
	asking   *boardQuestion
	bar      struct{ create, edit, keep, remove, begin barButton }
	// keys remembers groupKey, by the snapshot it was worked out of: a
	// session's is replaced and never written.
	keys map[*storage.SessionPreset]string
	// parts are the snapshots sideBySide was last given, and lined what it made
	// of them.
	parts, lined []*storage.SessionPreset
}

// pastKey is what one reading of the database answers: every curve of a
// session shown over a period.
type pastKey struct {
	session string
	period  time.Duration
	of      pastOf
}

// pastOf is what is read of a series: its figures, its states, or no more than
// whether it answered.
type pastOf int

const (
	pastFigures pastOf = iota
	pastStates
	pastAnswers
)

func (p *dashPage) init() {
	p.list.Axis = layout.Vertical
	p.tabs, p.accept, p.tips = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[string]*kit.Tip{}
	p.cards, p.past, p.keys = map[string]*dashCard{}, map[pastKey]*past{}, map[*storage.SessionPreset]string{}
	p.events = map[eventsKey]*dashEvents{}
}

func (p *dashPage) keyOf(s *storage.SessionPreset) string {
	if s == nil {
		return ""
	}
	k, ok := p.keys[s]
	if !ok {
		if len(p.keys) > 8192 {
			clear(p.keys) // of sessions read again and again
		}
		k = groupKey(s)
		p.keys[s] = k
	}
	return k
}

// whole is a board with its devices' parts side by side.
func (p *dashPage) whole(b board) board {
	if b.sessions[0].Preset.Board == "" {
		return b
	}
	parts := make([]*storage.SessionPreset, len(b.sessions))
	for k, s := range b.sessions {
		parts[k] = s.Preset
	}
	if !slices.Equal(parts, p.parts) {
		p.parts, p.lined = parts, sideBySide(parts)
	}
	b.sessions = slices.Clone(b.sessions)
	for k := range b.sessions {
		b.sessions[k].Preset = p.lined[k]
	}
	return b
}

// dashCard is one widget's between frames.
type dashCard struct {
	set, live, enlarge, png, csv widget.Clickable
	setTip, fullTip              kit.Tip
	// What its card offers while the board is arranged, how wide that is, and
	// where the pointer takes it.
	shows, copy, remove          widget.Clickable
	showsTip, copyTip, removeTip kit.Tip
	toolsW                       int
	over, corner                 byte
	st                           chartState
	scope                        scope
	// zoom is what was read of the window zoomed into, by session.
	zoom map[string]*past
	// table is a table's, and lines what it shows (dashtable.go).
	table kit.Table
	model kit.TableModel
	lines tableLines
	// notes are a text's blocks, and open an events widget's lines.
	notes textBlocks
	open  map[string]*widget.Clickable
}

func (p *dashPage) card(key string) *dashCard {
	c := p.cards[key]
	if c == nil {
		c = &dashCard{scope: scope{follow: true}, zoom: map[string]*past{}}
		p.cards[key] = c
	}
	return c
}

// zoomed says whether the card shows a window the person chose.
func (c *dashCard) zoomed() bool { return !c.scope.follow && c.scope.to.After(c.scope.from) }

// drawing is a widget about to be drawn: what it is, which is what its options
// are being set to while they are, and what it draws.
type drawing struct {
	w        preset.Widget
	view     preset.View
	readings []reading
	several  bool
	card     *dashCard
	period   time.Duration
	// until is the newest reading's time, which from is the period before.
	until time.Time
	past  func(sessionID string) *past
	// trial is the widget its options are being set on.
	trial bool
	// sessions are those of the devices it is of, for what asks about them, and
	// device the one it is of on a board of several.
	sessions []storage.Session
	device   string
	// waits says that what is stored of one of them is being read.
	waits bool
}

func (d drawing) from() time.Time {
	if d.card.zoomed() {
		return d.card.scope.from
	}
	return d.until.Add(-d.period)
}

// periods are what a widget may show, in seconds, after its own choice.
var periods = []int{300, 900, 3600, 6 * 3600, 24 * 3600, 7 * 86400, 30 * 86400}

// periodText is how long that is, in the window's language.
func (u *ui) periodText(d time.Duration) string {
	switch {
	case d >= 48*time.Hour && d%(24*time.Hour) == 0:
		return u.tr.T("native.dash.days", "count", int(d/(24*time.Hour)))
	case d >= time.Hour && d%time.Hour == 0:
		return trim(d.Hours()) + " h"
	}
	return trim(math.Round(d.Minutes())) + " min"
}

// drawingOf is widget i of the board shown, or w in its place.
func (u *ui) drawingOf(f frame, i int, w *preset.Widget, card *dashCard) drawing {
	d := u.drawingIn(f.board, f.series, i, w, card)
	d.waits = slices.ContainsFunc(d.sessions, func(s storage.Session) bool { return f.waits[s.ID] })
	return d
}

func (u *ui) drawingIn(b board, series map[string]map[string][]point, i int, w *preset.Widget, card *dashCard) drawing {
	on := b.having(i)
	d := drawing{w: *w, view: w.Drawn(), readings: b.readings(i, series), several: len(on) > 1, card: card, sessions: on}
	if b.several() && len(on) == 1 && w.Kind != preset.KindText && len(on[0].Targets) > 0 {
		d.device = on[0].Targets[0]
	}
	cadence := 0
	for _, s := range b.sessions {
		cadence = max(cadence, s.IntervalMs/1000)
	}
	d.period = time.Duration(w.Period(cadence)) * time.Second
	if n := u.dash.period.Selected; n > 0 && n <= len(periods) {
		d.period = time.Duration(periods[n-1]) * time.Second
	}
	for _, r := range d.readings {
		if n := len(r.points); n > 0 && r.points[n-1].at.After(d.until) {
			d.until = r.points[n-1].at
		}
	}
	d.past = func(id string) *past {
		if card.zoomed() {
			if z := card.zoom[id]; z.read() {
				return z
			}
		}
		return u.dash.past[pastKey{id, d.period, d.asks()}]
	}
	return d
}

// looksBack says whether a widget draws anything older than its latest
// reading.
func (d drawing) looksBack() bool {
	switch d.w.Kind {
	case preset.KindChart:
		return true
	case preset.KindValue, preset.KindRate:
		return d.view.Spark || d.view.Trend || len(*d.view.Stats) > 0
	case preset.KindRanking:
		return d.view.By != preset.ByLast
	case preset.KindTimeline, preset.KindAvailability:
		return true
	}
	return false
}

// asks is what it reads of the database for it: an average says nothing of a
// state, and each figure of a measurement would be a state of its own.
func (d drawing) asks() pastOf {
	switch d.w.Kind {
	case preset.KindTimeline:
		return pastStates
	case preset.KindAvailability:
		if len(d.w.Labels)+len(d.w.States) > 0 {
			return pastStates
		}
		return pastAnswers
	}
	return pastFigures
}

// dashboardPage is the Dashboard tab: a tab per session bound from a preset,
// and one for the devices of each preset bound to several; the one chosen is
// drawn on the twelve-column grid.
func (u *ui) dashboardPage(gtx C, f frame) D {
	p := &u.dash
	u.targetsNow(gtx)
	for _, b := range f.boards {
		if clickOf(p.tabs, b.key).Clicked(gtx) {
			p.sel, p.full = b.key, ""
			f = u.snapshot()
		}
	}
	if u.boardsUpdate(gtx, f) {
		f = u.snapshot()
	}
	if p.draft != nil && u.draftUpdate(gtx, f) {
		f = u.snapshot()
	}
	defer u.boardDialogs(gtx, f)
	if len(f.boards) == 0 && p.draft == nil {
		if p.make.Clicked(gtx) {
			u.askToMakePreset()
		}
		return layout.Center.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return u.label(gtx, 14, u.th.C.Muted, u.say(f.status), font.Normal, text.Middle)
				}),
				layout.Rigid(func(gtx C) D {
					buttons := []func(C) D{u.forRole(&p.bar.begin.click, accounts.Operator, u.th.Button(&p.bar.begin.click, kit.Primary, u.tr.T("native.dash.newBoard")).WithIcon("plus"))}
					if u.m.assist.found {
						buttons = append(buttons, u.th.Button(&p.make, kit.Secondary, u.tr.T("native.assistant.makeButton")).WithIcon("message-square").Layout)
					}
					return layout.Inset{Top: 14}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 10, buttons...) })
				}),
			)
		})
	}
	p.period.Update(gtx, len(periods)+1)
	for _, s := range f.board.sessions {
		if clickOf(p.accept, s.ID).Clicked(gtx) {
			go u.app.MonitorAcceptSlow(s.ID)
		}
	}

	ws := f.board.widgets()
	ds := make([]drawing, len(ws))
	for i := range ws {
		card := p.card(cardKey(f.board, i))
		u.cardUpdate(gtx, f, i, card)
		ds[i] = u.drawingOf(f, i, &ws[i], card)
	}
	u.widgetFormUpdate(gtx, u.formFrame(f))
	over := u.formFrame(f)
	trial, setting := u.widgetFormDrawing(over)
	if setting {
		u.readBack(f, append(slices.Clone(ds), trial))
	} else {
		u.readBack(f, ds)
	}

	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if p.draft != nil {
				return u.draftBar(gtx, f)
			}
			return u.boardBar(gtx, f, ds)
		}),
		layout.Flexed(1, func(gtx C) D {
			for i, d := range ds {
				if p.full == cardKey(f.board, i) && d.w.Kind == preset.KindChart {
					return u.boardChart(gtx, d)
				}
			}
			view := gtx.Constraints.Max.Y
			return material.List(u.th.Material(), &p.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
					top := 0
					children := []layout.FlexChild{}
					for _, s := range f.board.sessions {
						// The guardrail's question, asked over the dashboard
						// as the webview asks it: the session polls slower
						// than it was bound to.
						o, slow := f.overrun[s.ID]
						if !slow {
							continue
						}
						children = append(children, layout.Rigid(func(gtx C) D {
							if p.tips[s.ID] == nil {
								p.tips[s.ID] = &kit.Tip{}
							}
							dims := layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
								return u.overrunBanner(gtx, o, clickOf(p.accept, s.ID), p.tips[s.ID])
							})
							top += dims.Size.Y
							return dims
						}))
					}
					children = append(children,
						layout.Rigid(func(gtx C) D {
							// What is far out of sight is not drawn: forty
							// charts would be drawn for the three on screen.
							from := p.list.Position.Offset - top
							seen := image.Pt(from-view/2, from+view*3/2)
							if p.draft != nil {
								return u.saidBoard(gtx, ds, func(gtx C) D { return u.draftBoard(gtx, ds, seen, image.Pt(from, from+view)) })
							}
							return u.board(gtx, ds, seen)
						}),
						layout.Rigid(func(gtx C) D {
							if p.draft != nil {
								return D{}
							}
							return u.boardNote(gtx, f.board)
						}),
					)
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
				})
			})
		}),
	)
	if setting {
		u.widgetFormView(gtx, over, trial)
	}
	return dims
}

// cardKey is by the widget's own number while the board is arranged, when its
// place among them changes.
func cardKey(b board, i int) string {
	if i < len(b.ids) {
		return b.key + "/w" + trim(float64(b.ids[i]))
	}
	return b.key + "/" + trim(float64(i))
}

// boardNote says where the dashboard comes from and what changing the file
// does, which is nothing.
func (u *ui) boardNote(gtx C, b board) D {
	p := b.sessions[0].Preset
	if p == nil || p.File == "" || p.Board != "" {
		return D{}
	}
	note := ""
	if b.several() {
		note = u.tr.T("dashboard.snapshotNoteGroup", "file", p.File, "count", len(b.sessions))
	} else if t := b.sessions[0].Targets; len(t) > 0 {
		note = u.tr.T("dashboard.snapshotNote", "file", p.File, "target", u.anon.shownAddr(t[0]))
	}
	return layout.Inset{Top: 12}.Layout(gtx, u.th.Label(11, u.th.C.Muted, note).Wrapped(3).Layout)
}

// boardBar is the boards, over how long they are looked at, and whether the
// one shown is polling.
func (u *ui) boardBar(gtx C, f frame, ds []drawing) D {
	p := &u.dash
	th, tr := u.th, u.tr
	c := th.C
	return layout.Inset{Left: 12, Right: 12, Top: 4}.Layout(gtx, func(gtx C) D {
		tabs := make([]func(C) D, len(f.boards))
		for i, b := range f.boards {
			tabs[i] = func(gtx C) D { return u.boardTab(gtx, clickOf(p.tabs, b.key), b.key == f.board.key, b) }
		}
		state, col := tr.T("monitor.stopped"), c.Muted
		if slices.ContainsFunc(f.board.sessions, func(s storage.Session) bool { return f.running[s.ID] }) {
			state, col = tr.T("monitor.running"), c.Good
			if u.heldBoard(f) {
				state, col = tr.T("native.versions.tag"), c.Warn
			}
		}
		return layout.Flex{Alignment: layout.Start}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				d := kit.Flow(gtx, 0, tabs...)
				d.Size.X = gtx.Constraints.Max.X
				return d
			}),
			layout.Rigid(func(gtx C) D {
				if !slices.ContainsFunc(ds, drawing.looksBack) {
					return D{}
				}
				choices := []string{tr.T("native.dash.ownPeriod")}
				for _, s := range periods {
					choices = append(choices, u.periodText(time.Duration(s)*time.Second))
				}
				return layout.Inset{Top: 4, Left: 10, Right: 10}.Layout(gtx, th.Select(&p.period, choices...).Wide(190).Called(tr.T("native.dash.period")).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 11, Right: 6}.Layout(gtx, func(gtx C) D { return u.pill(gtx, state, col, kit.Mix(col, c.Card, 0.15)) })
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D { return u.boardButtons(gtx, f.board) })
			}),
		)
	})
}

// boardTab is one board's: the preset's name and the device, or how many, as a
// pill under the page's tabs.
func (u *ui) boardTab(gtx C, click *widget.Clickable, active bool, b board) D {
	s := b.sessions[0]
	name, target := cmpOr(s.Preset.Name, s.Name), ""
	if s.Preset.Board != "" {
		target = u.targetsShown(b.sessions)
	} else if b.several() {
		name = u.tr.T("dashboard.allEquipments", "name", name, "count", len(b.sessions))
	} else if len(s.Targets) > 0 {
		target = u.anon.shownTarget(targetLabels(u.known.book), s.Targets[0])
	}
	tint, faint := kit.Wash(u.th.C.Accent, 0.15), u.th.C.Muted
	if active {
		faint = u.th.C.OnTint(faint, tint)
	}
	return layout.Inset{Right: 6, Top: 6, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return u.th.Among(gtx, &u.dash.tabs, click, "", active, func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Left: 10, Right: 10, Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
				col := u.th.C.Muted
				if active || click.Hovered() {
					col = u.th.C.Text
				}
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return u.label(gtx, 13, col, name, font.Medium, text.Start) }),
					layout.Rigid(func(gtx C) D {
						if target == "" {
							return D{}
						}
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, u.th.Code(11, faint, target).Layout)
					}),
				)
			})
			call := m.Stop()
			r := image.Rectangle{Max: dims.Size}
			switch {
			case active:
				kit.Fill(gtx, tint, r, gtx.Dp(5))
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
		switch {
		case w.Kind == preset.KindChart, w.Kind == preset.KindTable, w.Kind == preset.KindTimeline, isHeading(w):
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
	cardPad = 10 // dp
	titleH  = 22 // dp
	minRowH = 92 // dp
	gridGap = 12 // dp
	cellGap = 6  // dp
)

// gridOf lays the cards out: rows size themselves to what is in them, none
// under what floor says it is.
func (u *ui) gridOf(gtx C, ds []drawing, cells []cell, floor []int) grid {
	gap := gtx.Dp(gridGap)
	g := grid{cells: cells, gap: gap, colW: float64(gtx.Constraints.Max.X-11*gap) / 12, spare: gtx.Dp(minRowH)}
	g.rowH = make([]int, bottom(cells))
	for r := range g.rowH {
		// Under a heading and nothing else, a row is as high as it.
		over, headings := 0, 0
		for i, c := range cells {
			if c.y <= r && r < c.y+c.h {
				over++
				if isHeading(ds[i].w) {
					headings++
				}
			}
		}
		if over == 0 || over > headings {
			g.rowH[r] = g.spare
		}
		if r < len(floor) {
			g.rowH[r] = max(g.rowH[r], floor[r])
		}
	}
	// One-row widgets first, then taller ones grow their last row if what
	// they span is not enough — roughly what a CSS grid's auto rows do.
	order := make([]int, len(ds))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return cells[order[a]].h < cells[order[b]].h })
	for _, i := range order {
		c := cells[i]
		need := u.natural(gtx, ds[i], g.widthOf(c.w))
		have := (c.h - 1) * gap
		for r := c.y; r < c.y+c.h; r++ {
			have += g.rowH[r]
		}
		if need > have {
			g.rowH[c.y+c.h-1] += need - have
		}
	}
	g.tops = make([]int, len(g.rowH)+1)
	for r, h := range g.rowH {
		g.tops[r+1] = g.tops[r] + h + gap
	}
	return g
}

// board draws the cards of the page between seen.X and seen.Y.
func (u *ui) board(gtx C, ds []drawing, seen image.Point) D {
	ws := make([]preset.Widget, len(ds))
	for i, d := range ds {
		ws[i] = d.w
	}
	g := u.gridOf(gtx, ds, place(ws), nil)
	for i, d := range ds {
		if r := g.rect(g.cells[i]); r.Min.Y <= seen.Y && r.Max.Y >= seen.X {
			u.cardAt(gtx, d, r, func(gtx C, width int) int { return u.cardTools(gtx, d, width) })
		}
	}
	return D{Size: image.Pt(gtx.Constraints.Max.X, g.height())}
}

// cardAt draws a card in a rectangle of the board.
func (u *ui) cardAt(gtx C, d drawing, r image.Rectangle, tools func(C, int) int) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	u.card(gtx, d, tools)
}

// natural is the height a widget's content needs at a width, in pixels: rows
// size themselves to their content, the preset's h being a minimum.
func (u *ui) natural(gtx C, d drawing, width int) int {
	inner := width - 2*gtx.Dp(cardPad)
	head := gtx.Dp(cardPad*2 + titleH)
	switch d.w.Kind {
	case preset.KindValue, preset.KindRate:
		return head + u.valuesHeight(gtx, d, inner)
	case preset.KindGauge:
		return head + u.gaugesHeight(gtx, d, inner)
	case preset.KindRanking:
		return head + u.rankingHeight(gtx, d)
	case preset.KindTable:
		return head + u.tableHeight(gtx, d)
	case preset.KindTimeline:
		return head + u.timelineHeight(gtx, d)
	case preset.KindAvailability:
		return head + u.availabilityHeight(gtx, d)
	case preset.KindEvents:
		return head + u.eventLinesHeight(gtx, d)
	case preset.KindText:
		if isHeading(d.w) {
			return gtx.Dp(headingH)
		}
		return head + u.textHeight(gtx, d, inner)
	case preset.KindStatus, preset.KindGrid:
		return head + u.cellsHeight(gtx, d, inner)
	case preset.KindChart:
		return head + gtx.Dp(chartHeights[d.view.Size])
	case preset.KindMap:
		aspect := preset.DefaultMapAspect
		if d.w.Map != nil {
			aspect = d.w.Map.AspectOr()
		}
		h := head + int(float64(inner)/aspect)
		if d.several || u.missingPicture(d.w) {
			h += gtx.Dp(noteH)
		}
		return h
	}
	return head + gtx.Dp(40)
}

// card draws a widget in its frame: its title, what sets it, and what it
// shows. tools draws what it offers in a width and says how much of it that
// takes; there are none on the one being set, shown over its options.
func (u *ui) card(gtx C, d drawing, tools func(gtx C, width int) int) {
	size := gtx.Constraints.Min
	c := u.th.C
	if isHeading(d.w) {
		u.heading(gtx, d, tools)
		return
	}
	r := image.Rectangle{Max: size}
	kit.Fill(gtx, c.Card, r, gtx.Dp(6))
	kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	defer clip.Rect(r).Push(gtx.Ops).Pop()

	pad := gtx.Dp(cardPad)
	inner := image.Pt(size.X-2*pad, size.Y-2*pad-gtx.Dp(titleH))
	right := 0
	if tools != nil {
		right = tools(gtx, size.X)
	}
	room := max(0, inner.X-right)
	if d.device != "" {
		// Whose it is, which its title does not say.
		of := u.anon.shownTarget(targetLabels(u.known.book), d.device)
		title := u.measure(gtx, 12, strings.ToUpper(d.w.Title), font.Bold)
		name := min(u.measure(gtx, 12, of, font.Normal), room/2)
		at := min(title, max(0, room-name-gtx.Dp(8)))
		if title > 0 {
			at += gtx.Dp(8)
		}
		u.labelAt(gtx, pad+at, pad, max(0, room-at), 12, c.TextLight, of, font.Normal, text.Start)
		room = max(0, at-gtx.Dp(8))
	}
	u.labelAt(gtx, pad, pad, room, 12, c.Muted, strings.ToUpper(d.w.Title), font.Bold, text.Start)

	defer op.Offset(image.Pt(pad, pad+gtx.Dp(titleH))).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Exact(inner)
	switch d.w.Kind {
	case preset.KindValue, preset.KindRate:
		u.values(g, d)
	case preset.KindStatus, preset.KindGrid:
		u.stateCells(g, d)
	case preset.KindChart:
		ch := u.dashChart(g, d)
		u.plotWith(g, &d.card.st, ch.lines, ch.spec)
	case preset.KindMap:
		u.drawMap(g, d)
	case preset.KindGauge:
		u.gauges(g, d)
	case preset.KindRanking:
		u.ranking(g, d)
	case preset.KindTable:
		u.tableOf(g, d)
	case preset.KindTimeline:
		u.timeline(g, d)
	case preset.KindAvailability:
		u.availability(g, d)
	case preset.KindEvents:
		u.eventLines(g, d)
	case preset.KindText:
		u.textOf(g, d)
	default:
		u.labelAt(g, 0, 0, inner.X, 12, c.Muted, u.tr.T("native.models.unknownWidget", "kind", d.w.Kind), font.Normal, text.Start)
	}
}

// cardTools is what a card offers, at the right of its title: back to the
// newest readings once zoomed, the chart alone, and its options. It gives back
// the width it takes.
func (u *ui) cardTools(gtx C, d drawing, width int) int {
	c := u.th.C
	card := d.card
	var items []layout.FlexChild
	if loading := d.reading(); loading {
		items = append(items, layout.Rigid(u.th.Label(11, c.Muted, u.tr.T("common.loading")).Layout), layout.Rigid(layout.Spacer{Width: 6}.Layout))
	}
	if card.zoomed() {
		items = append(items, layout.Rigid(func(gtx C) D { return u.liveButton(gtx, &card.live, false) }), layout.Rigid(layout.Spacer{Width: 4}.Layout))
	}
	if d.w.Kind == preset.KindChart {
		items = append(items, layout.Rigid(func(gtx C) D {
			return u.th.Tip(&card.fullTip, u.tr.T("monitor.fullscreen")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &card.enlarge, "maximize", c.Muted) })
		}))
	}
	if u.may(accounts.Operator) {
		items = append(items, layout.Rigid(func(gtx C) D {
			return u.th.Tip(&card.setTip, u.tr.T("native.dash.set")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &card.set, "sliders-horizontal", c.Muted) })
		}))
	}
	return u.atTitle(gtx, width, items)
}

// atTitle draws items at the right of a card's title, and gives back their
// width.
func (u *ui) atTitle(gtx C, width int, items []layout.FlexChild) int {
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(width, gtx.Dp(30))}
	dims := layout.Flex{Alignment: layout.Middle}.Layout(g, items...)
	call := m.Stop()
	defer op.Offset(image.Pt(width-dims.Size.X-gtx.Dp(6), gtx.Dp(cardPad+8)-dims.Size.Y/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return dims.Size.X
}

// reading says whether what a card shows is being read from the database.
func (d drawing) reading() bool {
	return d.waits || slices.ContainsFunc(d.readings, func(r reading) bool {
		if z := d.card.zoom[r.session.ID]; d.card.zoomed() && z != nil && z.loading {
			return true
		}
		p := d.past(r.session.ID)
		return p != nil && p.loading && !p.read()
	})
}

// cardUpdate reads what was asked of a card.
func (u *ui) cardUpdate(gtx C, f frame, i int, card *dashCard) {
	p := &u.dash
	if card.set.Clicked(gtx) {
		u.openWidgetForm(f, i)
	}
	if card.live.Clicked(gtx) {
		card.scope.live()
		clear(card.zoom)
	}
	if card.enlarge.Clicked(gtx) {
		key := cardKey(f.board, i)
		// From the next frame: this one is already drawing the page.
		u.m.post(func() {
			if p.full == key {
				p.full = ""
			} else {
				p.full = key
			}
		})
	}
}

// boardChart is one chart alone over the page, with what can be done with it.
func (u *ui) boardChart(gtx C, d drawing) D {
	th, tr := u.th, u.tr
	card := d.card
	return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
		return th.Card(gtx, 12, func(gtx C) D {
			ch := u.dashChart(gtx, d)
			if card.png.Clicked(gtx) {
				u.chartPicture(gtx, &card.st, ch)
			}
			if card.csv.Clicked(gtx) {
				u.saveExport(export{name: "snmp-monitor-" + ch.mode + ".csv", filter: csvFilter,
					data:  []byte(visibleCSV(ch.lines, card.st.t0, card.st.t0.Add(card.st.span), ch.mode, ch.unit)),
					saved: message{key: "monitor.csvExported"}})
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(14, th.C.Text, d.w.Title).Bold().Layout),
						layout.Rigid(func(gtx C) D {
							tools := []func(C) D{}
							if card.zoomed() {
								tools = append(tools, func(gtx C) D { return u.liveButton(gtx, &card.live, false) })
							}
							tools = append(tools,
								th.Button(&card.png, kit.Tertiary, "PNG").WithIcon("download").Smaller().Layout,
								th.Button(&card.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout)
							if u.may(accounts.Operator) {
								tools = append(tools, th.Button(&card.set, kit.Tertiary, tr.T("native.dash.set")).WithIcon("sliders-horizontal").Smaller().Layout)
							}
							tools = append(tools, func(gtx C) D {
								return th.Tip(&card.fullTip, tr.T("monitor.fullscreen")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &card.enlarge, "minimize", th.C.Muted) })
							})
							return kit.Flow(gtx, 6, tools...)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Height: 8}.Layout),
				layout.Flexed(1, func(gtx C) D {
					gtx.Constraints = layout.Exact(gtx.Constraints.Max)
					u.plotWith(gtx, &card.st, ch.lines, ch.spec)
					return D{Size: gtx.Constraints.Max}
				}),
				layout.Rigid(layout.Spacer{Height: 4}.Layout),
				layout.Rigid(th.Label(11, th.C.Muted, tr.T("native.dash.zoomHint")).Layout),
			)
		})
	})
}

// readBack asks the database for what the board's curves show and the window
// does not hold. One question a session and period, whatever the number of
// curves: what it costs is going through the session's readings, once.
func (u *ui) readBack(f frame, ds []drawing) {
	type want struct {
		until time.Time
		oids  []string
		lack  bool
	}
	wants := map[pastKey]*want{}
	for i, d := range ds {
		if !d.looksBack() || d.until.IsZero() {
			continue
		}
		for _, r := range d.readings {
			if isNewBoard(r.session.ID) || f.waits[r.session.ID] {
				continue // nothing of it is anywhere yet, or what the window will hold is on its way
			}
			k := pastKey{r.session.ID, d.period, d.asks()}
			w := wants[k]
			if w == nil {
				w = &want{}
				wants[k] = w
			}
			if d.until.After(w.until) {
				w.until = d.until
			}
			w.oids = append(w.oids, r.oid)
			step := niceStep(d.period, r.cadence(), maxSteps)
			w.lack = w.lack || !readsBack(r.points, d.until.Add(-d.period), step)
		}
		if d.card.zoomed() && !d.card.st.pressed && !d.trial && d.asks() == pastFigures {
			u.readZoom(f, i, d)
		}
	}
	for k, w := range wants {
		if !w.lack {
			continue
		}
		i := slices.IndexFunc(f.board.sessions, func(s storage.Session) bool { return s.ID == k.session })
		if i < 0 {
			continue
		}
		cadence := time.Duration(f.board.sessions[i].IntervalMs) * time.Millisecond
		p := u.dash.past[k]
		if p == nil {
			p = &past{}
			u.dash.past[k] = p
		}
		slices.Sort(w.oids)
		w.oids = slices.Compact(w.oids)
		// Read again before the readings held since stop reaching back to it.
		fresh := p.read() && w.until.Sub(p.to) < keepPoints/2*max(cadence, time.Second)
		if fresh && holdsAll(p.oids, w.oids) {
			continue
		}
		u.loadPast(p, k.of, k.session, w.oids, w.until.Add(-k.period), w.until.Add(-unwritten), niceStep(k.period, cadence, maxSteps))
	}
}

// unwritten is how long a reading may take to be in the database, which is
// written every five seconds: asked up to now, it would leave those out and
// the window would think it has them.
const unwritten = 15 * time.Second

func holdsAll(have, want []string) bool {
	for _, w := range want {
		if _, ok := slices.BinarySearch(have, w); !ok {
			return false
		}
	}
	return true
}

// readZoom reads the window zoomed into, finer than the period it is part of.
func (u *ui) readZoom(f frame, i int, d drawing) {
	from, to := d.card.scope.from, d.card.scope.to
	by := map[string][]string{}
	for _, r := range d.readings {
		if !readsBack(r.points, from, r.cadence()) {
			by[r.session.ID] = append(by[r.session.ID], r.oid)
		}
	}
	for _, s := range f.board.sessions {
		oids := by[s.ID]
		if len(oids) == 0 {
			continue
		}
		cadence := time.Duration(s.IntervalMs) * time.Millisecond
		z := d.card.zoom[s.ID]
		if z == nil || z.window != [2]time.Time{from, to} {
			z = &past{window: [2]time.Time{from, to}}
			d.card.zoom[s.ID] = z
		}
		if z.read() && (!z.to.Before(to) || d.until.Sub(z.to) < keepPoints/2*cadence) {
			continue
		}
		until := to
		if last := d.until.Add(-unwritten); last.Before(until) {
			until = last
		}
		if until.After(from) {
			slices.Sort(oids)
			u.loadPast(z, pastFigures, s.ID, oids, from, until, niceStep(to.Sub(from), cadence, maxSteps))
		}
	}
}

// loadPast reads p once, off the window's goroutine. A database that refuses
// is asked again after a while, and says so once.
func (u *ui) loadPast(p *past, of pastOf, sessionID string, oids []string, from, to time.Time, step time.Duration) {
	if p.loading || u.away() || p.failed && time.Since(p.asked) < pastRetry {
		return
	}
	p.loading, p.asked = true, time.Now()
	src := u.app
	go func() {
		iso := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
		var steps []storage.Bucket
		var states []storage.StateBucket
		var err error
		if of == pastFigures {
			steps, err = src.LoadSeries(sessionID, oids, iso(from), iso(to), int(step/time.Second))
		} else {
			states, err = src.LoadStates(sessionID, oids, iso(from), iso(to), int(step/time.Second), of == pastStates)
		}
		u.m.post(func() {
			if p.loading = false; err != nil {
				if !p.failed {
					u.m.tell(message{key: "monitor.historyFailed"}, kit.StateBad)
				}
				p.failed = true
				return
			}
			p.failed, p.to, p.step, p.oids = false, to, step, oids
			if of == pastFigures {
				p.take(steps)
			} else {
				p.takeStates(states)
			}
		})
	}()
}
