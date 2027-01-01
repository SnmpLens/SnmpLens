package native

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// A dashboard being arranged: widgets added, taken out, moved and sized on the
// page itself, over the readings it has. Nothing is written before Save, and
// what is polled follows the widgets then. Several devices drawn together are
// arranged together, each with its own readings.

// boardDraft is one being arranged.
type boardDraft struct {
	// key is the board's it is of, and sessions what they are until it is
	// saved. A new one is of a session that does not exist yet.
	key      string
	sessions []storage.Session
	fresh    bool
	// open says other devices may join it, which those of one preset, the same
	// page for each, do not. shared is what its sessions have in common once
	// there are several, and lastOf the devices the last widget added was of.
	open   bool
	shared string
	lastOf []string

	name     widget.Editor
	called   string // as it was opened
	cadence  kit.Select
	cadences []int // ms
	every    int   // as it was opened

	// steps are what it has been, for undo and redo, and at the one shown.
	steps []draftStep
	at    int
	rev   int // counts what was done, undone or done again
	next  int // the next widget's number
	sel   int // the widget the keyboard is about, 0 for none

	// read is what the devices answered while a widget was chosen, by device:
	// what it shows until it is polled.
	read []map[string]point
	// shown is the step as the page draws it, and detail what it costs and what
	// is wrong with it, worked out again when checked no longer says it.
	shown   []storage.Session
	shownAt int
	detail  app.PresetDetail
	checked string
	wrongOf int // the device detail's first error is about

	drag   gesture.Drag
	move   *boardMove
	last   struct{ id, at int }
	grid   grid
	reveal bool

	save, cancel, add, addMore widget.Clickable
	undo, redo                 barButton
	saving                     bool
	problem                    string
	// others are the devices somebody else put in the dashboard meanwhile, which are
	// not in this one (catchUp).
	others []storage.Session
}

// draftStep is one state of the widgets: the same list for every device, each
// with its own readings, and what each computes. A step is never written once
// it is one.
type draftStep struct {
	ids     []int
	widgets [][]preset.Widget
	calcs   [][]calc.Value
}

// boardMove is a card held by the pointer.
type boardMove struct {
	i      int
	resize bool
	moved  bool
	// base and grid are the board as it was when it was taken: where the
	// others go is worked out from there each time.
	base []cell
	grid grid
	// at is the pointer, and grab how far from it the card's corner is.
	at, grab image.Point
	cells    []cell
}

func (m *boardMove) follow() {
	to := m.grid.movedTo(m.base[m.i], m.at.Sub(m.grab))
	if m.resize {
		to = m.grid.sizedTo(m.base[m.i], m.at.Sub(m.grab))
	}
	m.cells = pushed(m.base, m.i, to)
}

type barButton struct {
	click widget.Clickable
	tip   kit.Tip
}

func (u *ui) barIcon(gtx C, b *barButton, icon, text string, off bool) D {
	return u.th.Tip(&b.tip, text).Layout(gtx, u.th.IconButton(&b.click, icon).Off(off).Layout)
}

// barFor is one for whoever has a role that covers least.
func (u *ui) barFor(b *barButton, least accounts.Role, icon, text string) layout.Widget {
	may := u.may(least)
	if !may {
		text = u.say(roleOnly[least])
	}
	return func(gtx C) D { return u.barIcon(gtx, b, icon, text, !may) }
}

// boardCadences are the periods a dashboard may be read at, in ms.
var boardCadences = []int{5000, 10000, 30000, 60000, 300000, 900000, 3600000}

func newDraft(key string, sessions []storage.Session) *boardDraft {
	d := &boardDraft{key: key, sessions: sessions, shownAt: -1, every: sessions[0].IntervalMs, open: len(sessions) == 1}
	d.called = sessions[0].Name
	if p := sessions[0].Preset; p != nil {
		d.called, d.shared = cmpOr(p.Name, d.called), p.Board
	}
	together := d.shared != ""
	if together {
		d.open = true
	} else {
		d.shared = rand.Text()
	}
	single(&d.name, d.called)
	d.cadences = slices.Clone(boardCadences)
	if !slices.Contains(d.cadences, d.every) {
		d.cadences = append(d.cadences, d.every)
		slices.Sort(d.cadences)
	}
	d.cadence.Selected = slices.Index(d.cadences, d.every)
	var st draftStep
	for _, s := range sessions {
		var ws []preset.Widget
		if s.Preset != nil {
			ws = slices.Clone(s.Preset.Widgets)
		}
		st.widgets, st.calcs = append(st.widgets, ws), append(st.calcs, s.Calcs)
		d.read = append(d.read, map[string]point{})
	}
	for _, w := range st.widgets[0] {
		id := d.next + 1
		if together {
			id = w.Part // its number for good
		}
		st.ids = append(st.ids, id)
		d.next = max(d.next, id)
	}
	st.put(place(st.widgets[0])) // where they are now is where they are said to be
	d.steps = []draftStep{st}
	return d
}

func (d *boardDraft) step() draftStep { return d.steps[d.at] }

// clone is a step to change.
func (s draftStep) clone() draftStep {
	s.ids = slices.Clone(s.ids)
	s.widgets, s.calcs = slices.Clone(s.widgets), slices.Clone(s.calcs)
	for k := range s.widgets {
		s.widgets[k] = slices.Clone(s.widgets[k])
		s.calcs[k] = slices.Clip(s.calcs[k])
	}
	return s
}

func (s draftStep) cells() []cell { return place(s.widgets[0]) }

// put places the widgets, every device's in the same cells.
func (s draftStep) put(cells []cell) {
	for i, c := range cells {
		at := &preset.Layout{X: c.x, Y: c.y, W: c.w, H: c.h}
		for k := range s.widgets {
			s.widgets[k][i].Layout = at
		}
	}
}

// take makes a step the one shown: what was undone before it is gone.
func (d *boardDraft) take(s draftStep) {
	d.steps = append(d.steps[:d.at+1:d.at+1], s)
	d.at++
	d.rev++
	d.problem = ""
}

func (d *boardDraft) goTo(at int) {
	if at >= 0 && at < len(d.steps) {
		d.at, d.move, d.problem = at, nil, ""
		d.rev++
		if d.index(d.sel) < 0 {
			d.sel = 0
		}
	}
}

// index is where a widget is among them, by its number.
func (d *boardDraft) index(id int) int { return slices.Index(d.step().ids, id) }

// placed moves the widgets, unless they are there already.
func (d *boardDraft) placed(cells []cell) {
	if slices.Equal(cells, d.step().cells()) {
		return
	}
	s := d.step().clone()
	s.put(cells)
	d.take(s)
	d.reveal = true
}

// insert adds a widget, each device's own, in the first room there is.
func (d *boardDraft) insert(ws []preset.Widget, calcs [][]calc.Value, w, h int) {
	s := d.step().clone()
	at := roomFor(s.cells(), w, h)
	d.next++
	s.ids = append(s.ids, d.next)
	for k := range s.widgets {
		own := ws[k]
		own.Layout = &preset.Layout{X: at.x, Y: at.y, W: at.w, H: at.h}
		s.widgets[k] = append(s.widgets[k], own)
		s.calcs[k] = append(s.calcs[k], calcs[k]...)
	}
	d.take(s)
	d.sel, d.reveal = d.next, true
}

// replace gives widget i other readings, in the same place.
func (d *boardDraft) replace(i int, ws []preset.Widget, calcs [][]calc.Value) {
	s := d.step().clone()
	for k := range s.widgets {
		own := ws[k]
		own.Layout = s.widgets[k][i].Layout
		s.widgets[k][i] = own
		s.calcs[k] = append(s.calcs[k], calcs[k]...)
	}
	d.take(s)
}

func (d *boardDraft) remove(id int) {
	i := d.index(id)
	if i < 0 {
		return
	}
	s := d.step().clone()
	s.ids = slices.Delete(s.ids, i, i+1)
	for k := range s.widgets {
		s.widgets[k] = slices.Delete(s.widgets[k], i, i+1)
	}
	s.put(compacted(s.cells()))
	d.take(s)
	d.sel = 0
}

// duplicate puts a copy of a widget under it.
func (d *boardDraft) duplicate(id int) {
	i := d.index(id)
	if i < 0 {
		return
	}
	s := d.step().clone()
	d.next++
	s.ids = append(s.ids, d.next)
	for k := range s.widgets {
		s.widgets[k] = append(s.widgets[k], s.widgets[k][i])
	}
	cells := s.cells()
	under := cells[i]
	under.y += under.h
	s.put(compacted(pushed(cells, len(cells)-1, under)))
	d.take(s)
	d.sel, d.reveal = d.next, true
}

// interval is how often it is to be read, in ms.
func (d *boardDraft) interval() int {
	if i := d.cadence.Selected; i >= 0 && i < len(d.cadences) {
		return d.cadences[i]
	}
	return d.every
}

// changed says whether giving it up loses anything.
func (d *boardDraft) changed() bool {
	return d.at > 0 || strings.TrimSpace(d.name.Text()) != d.called || d.interval() != d.every
}

// join is where a device is among the dashboard's, which it is one of from
// then on. In every step: it was no part of what was done before, and undoing
// that does not change where the others are.
func (d *boardDraft) join(target string) int {
	if k := d.device(target); k >= 0 {
		return k
	}
	d.sessions = append(slices.Clip(d.sessions), storage.Session{ID: newBoardID + " " + target, Name: d.called,
		Targets: []string{target}, IntervalMs: d.every, Preset: &storage.SessionPreset{}})
	d.read = append(d.read, map[string]point{})
	for i := range d.steps {
		st := &d.steps[i]
		ws := slices.Clone(st.widgets[0])
		for j := range ws {
			ws[j] = elsewhere(ws[j])
		}
		st.widgets, st.calcs = append(slices.Clip(st.widgets), ws), append(slices.Clip(st.calcs), nil)
	}
	d.rev++
	return len(d.sessions) - 1
}

// device is where a device is among the dashboard's, or -1.
func (d *boardDraft) device(target string) int {
	return slices.IndexFunc(d.sessions, func(s storage.Session) bool { return len(s.Targets) > 0 && s.Targets[0] == target })
}

// staying are the devices with a widget of their own: a text is of none. With
// no widget at all it is the first, whose dashboard is empty.
func (d *boardDraft) staying() []int {
	var out []int
	for k, ws := range d.step().widgets {
		if slices.ContainsFunc(ws, func(w preset.Widget) bool { return !w.Absent && w.Kind != preset.KindText }) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return []int{0}
	}
	return out
}

// devices are the sessions of those staying.
func (d *boardDraft) devices() []storage.Session {
	var out []storage.Session
	for _, k := range d.staying() {
		out = append(out, d.sessions[k])
	}
	return out
}

// boardOf is device k's part as it would be written, and which widgets are in
// it. What was not changed is kept as it is for each: two devices drawn
// together may be read at two cadences.
func (d *boardDraft) boardOf(k int) (b engine.Board, which []int) {
	b = boardWas(d.sessions[k])
	st := d.step()
	b.Widgets, b.Calcs, b.Shared = nil, st.calcs[k], ""
	if d.open && len(d.staying()) > 1 {
		b.Shared = d.shared
	}
	for i, w := range st.widgets[k] {
		if w.Absent && w.Kind != preset.KindText {
			continue
		}
		// A text is every device's: the page keeps it whichever leaves.
		w.Absent, w.Part = false, 0
		if b.Shared != "" {
			w.Part = st.ids[i]
		}
		b.Widgets, which = append(b.Widgets, w), append(which, i)
	}
	fresh := isNewBoard(d.sessions[k].ID)
	if name := strings.TrimSpace(d.name.Text()); fresh || name != d.called {
		b.Name = name
	}
	if ms := d.interval(); fresh || ms != d.every {
		b.IntervalMs = ms
	}
	return b, which
}

// boardWas is a session's dashboard as it stands.
func boardWas(s storage.Session) engine.Board {
	b := engine.Board{Name: s.Name, IntervalMs: s.IntervalMs, Calcs: s.Calcs}
	if s.Preset != nil {
		b.Name, b.Widgets, b.Shared = cmpOr(s.Preset.Name, s.Name), present(s.Preset.Widgets), s.Preset.Board
		b.Rev = s.Preset.Rev
	}
	return b
}

// overtaken is what became of a dashboard since it was opened.
type overtaken struct {
	is, gone bool
	by       string // who has saved it, on a server
}

func (d *boardDraft) overtaken(now []storage.Session) overtaken { return overtakenBy(d.sessions, now) }

// overtakenBy compares its sessions with what they are now.
func overtakenBy(was, now []storage.Session) (o overtaken) {
	for _, s := range was {
		if isNewBoard(s.ID) {
			continue
		}
		i := slices.IndexFunc(now, func(n storage.Session) bool { return n.ID == s.ID })
		switch {
		case i < 0:
			o.is, o.gone = true, true
		case revOf(now[i]) != revOf(s):
			o.is, o.by = true, now[i].Preset.By
		}
	}
	return o
}

func revOf(s storage.Session) int {
	if s.Preset == nil {
		return 0
	}
	return s.Preset.Rev
}

// overtakenSaid says it.
func (u *ui) overtakenSaid(o overtaken) string {
	switch {
	case o.gone:
		return u.tr.T("native.dash.goneMeanwhile")
	case o.by == "" || o.by == u.team.now.Name:
		return u.tr.T("native.dash.savedElsewhere")
	}
	return u.tr.T("native.dash.savedBy", "name", u.person(o.by))
}

// catchUp has the draft be of the dashboard as it is now, whatever became of it: saved,
// it takes its place. A session that was deleted is made again.
func (d *boardDraft) catchUp(now []storage.Session) {
	d.sessions, d.others = slices.Clone(d.sessions), nil
	for k, s := range d.sessions {
		if isNewBoard(s.ID) {
			continue
		}
		if i := slices.IndexFunc(now, func(n storage.Session) bool { return n.ID == s.ID }); i >= 0 {
			d.sessions[k] = now[i]
		} else {
			d.sessions[k].ID = newBoardID + " " + s.ID
		}
	}
	for _, s := range now {
		if s.Preset.Board != "" && s.Preset.Board == d.shared && !slices.ContainsFunc(d.sessions, func(o storage.Session) bool { return o.ID == s.ID }) {
			d.others = append(d.others, s)
		}
	}
	d.rev++
}

// present are the widgets a device has of those lined up.
func present(ws []preset.Widget) []preset.Widget {
	if !slices.ContainsFunc(ws, func(w preset.Widget) bool { return w.Absent }) {
		return ws
	}
	return slices.DeleteFunc(slices.Clone(ws), func(w preset.Widget) bool { return w.Absent })
}

// board is the draft as the page draws it.
func (d *boardDraft) board() board {
	if d.shownAt != d.rev {
		d.shownAt = d.rev
		d.shown = slices.Clone(d.sessions)
		for k := range d.shown {
			p := storage.SessionPreset{}
			if was := d.sessions[k].Preset; was != nil {
				p = *was
			}
			p.Widgets = d.step().widgets[k]
			d.shown[k].Preset, d.shown[k].Calcs = &p, d.step().calcs[k]
		}
	}
	return board{key: d.key, sessions: d.shown, ids: d.step().ids}
}

// over puts the draft in the place of the board it is of, with what was read
// for the widgets nothing polls yet.
func (d *boardDraft) over(f *frame) {
	f.board = d.board()
	if f.series == nil {
		f.series = map[string]map[string][]point{}
	}
	for k, s := range f.board.sessions {
		if f.series[s.ID] == nil {
			f.series[s.ID] = map[string][]point{}
		}
		for oid, p := range d.read[k] {
			if len(f.series[s.ID][oid]) == 0 {
				f.series[s.ID][oid] = []point{p}
			}
		}
	}
}

// checkDraft works out what the dashboard costs, over every device, and what is
// wrong with it.
func (u *ui) checkDraft(d *boardDraft) app.PresetDetail {
	now := fmt.Sprint(d.rev, d.interval(), d.name.Text())
	if now == d.checked {
		return d.detail
	}
	var all app.PresetDetail
	for _, k := range d.staying() {
		b, which := d.boardOf(k)
		own := u.app.CheckPreset(b.Preset(false))
		all.Cost.OIDs += own.Cost.OIDs
		for _, e := range own.Errors {
			// Its widgets are not all of the page's.
			var i int
			if n, _ := fmt.Sscanf(e.Field, "widgets[%d]", &i); n == 1 && i < len(which) {
				e.Field = strings.Replace(e.Field, fmt.Sprintf("[%d]", i), fmt.Sprintf("[%d]", which[i]), 1)
			}
			if len(all.Errors) == 0 {
				d.wrongOf = k
			}
			all.Errors = append(all.Errors, e)
		}
	}
	all.Cost.Widgets = len(d.step().ids)
	d.checked, d.detail = now, all
	return all
}

// draftProblem is what keeps a dashboard from being saved, naming the widget
// it is about, "" when nothing does.
func (u *ui) draftProblem(d *boardDraft) string {
	if d.problem != "" {
		return d.problem
	}
	errs := u.checkDraft(d).Errors
	ws := d.board().widgets()
	if len(errs) == 0 || len(ws) == 0 {
		return "" // the page says it has none
	}
	e := errs[0]
	said := u.tr.T(e.Message, presetArgs(e.Args)...)
	var i int
	switch {
	case e.Field == "name":
		return u.tr.T("common.name") + ": " + said
	case strings.HasPrefix(e.Field, "widgets["):
		if _, err := fmt.Sscanf(e.Field, "widgets[%d]", &i); err == nil && i < len(ws) {
			return cmp.Or(ws[i].Title, u.kindName(ws[i].Kind)) + ": " + said
		}
	case len(d.staying()) > 1:
		return u.targetsShown(d.sessions[d.wrongOf:d.wrongOf+1]) + ": " + said
	}
	return said
}

// openDraft starts arranging the board shown.
func (u *ui) openDraft(f frame) *boardDraft {
	if u.dash.draft == nil && len(f.board.sessions) > 0 {
		u.dash.draft = newDraft(f.board.key, slices.Clone(f.board.sessions))
		u.dash.full = ""
	}
	return u.dash.draft
}

// draftUpdate reads what was done to the board, and says whether the page has
// to be read again.
func (u *ui) draftUpdate(gtx C, f frame) bool {
	p := &u.dash
	d := p.draft
	was := d.rev
	d.cadence.Update(gtx, len(d.cadences))
	submitted(gtx, &d.name)
	if d.save.Clicked(gtx) && !d.saving {
		if d.overtaken(f.sessions).is {
			p.asking = &boardQuestion{of: askOver}
		} else {
			u.saveDraft()
		}
	}
	if d.cancel.Clicked(gtx) && !d.saving {
		u.leaveDraft()
		if p.draft == nil {
			return true
		}
	}
	if d.saving || p.modal() {
		return false
	}
	if d.add.Clicked(gtx) || d.addMore.Clicked(gtx) {
		u.openAddForm(-1)
	}
	if d.undo.click.Clicked(gtx) {
		d.goTo(d.at - 1)
	}
	if d.redo.click.Clicked(gtx) {
		d.goTo(d.at + 1)
	}
	for i, id := range d.step().ids {
		card := p.card(cardKey(d.board(), i))
		switch {
		case card.shows.Clicked(gtx):
			d.sel = id
			u.openAddForm(i)
		case card.copy.Clicked(gtx):
			d.duplicate(id)
		case card.remove.Clicked(gtx):
			d.remove(id)
		}
	}
	u.draftDrag(gtx, f, d)
	u.draftKeys(gtx, f, d)
	return d.rev != was
}

// draftDrag moves and sizes the cards with the pointer.
func (u *ui) draftDrag(gtx C, f frame, d *boardDraft) {
	for {
		e, ok := d.drag.Update(gtx.Metric, gtx.Source, gesture.Both)
		if !ok {
			return
		}
		at := e.Position.Round()
		switch e.Kind {
		case pointer.Press:
			d.move = nil
			gtx.Execute(key.FocusCmd{Tag: &d.drag})
			i := d.grid.at(at)
			if i < 0 || i >= len(d.step().ids) {
				d.sel = 0
				continue
			}
			id := d.step().ids[i]
			d.sel = id
			r := d.grid.rect(d.grid.cells[i])
			if at.X >= r.Max.X-u.dash.card(cardKey(d.board(), i)).toolsW-gtx.Dp(6) && at.Y < r.Min.Y+gtx.Dp(30) {
				continue // its buttons
			}
			now := int(e.Time / time.Millisecond)
			if d.last.id == id && now-d.last.at < 400 {
				d.last.id = 0
				u.openWidgetForm(f, i)
				continue
			}
			d.last.id, d.last.at = id, now
			m := &boardMove{i: i, base: d.grid.cells, grid: d.grid, cells: d.grid.cells, at: at, grab: at.Sub(r.Min)}
			if c := gtx.Dp(cornerSize); at.X >= r.Max.X-c && at.Y >= r.Max.Y-c {
				m.resize, m.grab = true, at.Sub(r.Max)
			}
			d.move = m
		case pointer.Drag:
			if m := d.move; m != nil && (m.moved || far(at, m.at, gtx.Dp(3))) {
				m.at, m.moved = at, true
				m.follow()
			}
		case pointer.Release:
			if m := d.move; m != nil && m.moved {
				d.placed(compacted(m.cells))
			}
			d.move = nil
		case pointer.Cancel:
			d.move = nil
		}
	}
}

func far(a, b image.Point, by int) bool { return abs(a.X-b.X) > by || abs(a.Y-b.Y) > by }

// cornerSize is how much of a card's corner sizes it.
const cornerSize = 18 // dp

// draftKeys are the keyboard's, once the board has it.
func (u *ui) draftKeys(gtx C, f frame, d *boardDraft) {
	focus := key.FocusFilter{Target: &d.drag}
	filters := []event.Filter{focus}
	for _, n := range []key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow} {
		filters = append(filters, key.Filter{Focus: &d.drag, Name: n, Optional: key.ModShift | key.ModShortcut})
	}
	for _, n := range []key.Name{key.NameDeleteForward, key.NameDeleteBackward, key.NameReturn, key.NameEnter} {
		filters = append(filters, key.Filter{Focus: &d.drag, Name: n})
	}
	if d.sel != 0 {
		filters = append(filters, key.Filter{Focus: &d.drag, Name: key.NameEscape})
	}
	filters = append(filters, key.Filter{Focus: &d.drag, Name: "D", Required: key.ModShortcut})
	if !gtx.Focused(&d.name) { // which undoes its own typing
		filters = append(filters, key.Filter{Name: "Z", Required: key.ModShortcut, Optional: key.ModShift}, key.Filter{Name: "Y", Required: key.ModShortcut})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		switch e.Name {
		case "Z":
			if e.Modifiers.Contain(key.ModShift) {
				d.goTo(d.at + 1)
			} else {
				d.goTo(d.at - 1)
			}
			continue
		case "Y":
			d.goTo(d.at + 1)
			continue
		case key.NameEscape:
			d.sel = 0
			continue
		}
		i := d.index(d.sel)
		dx, dy := 0, 0
		switch e.Name {
		case key.NameLeftArrow:
			dx = -1
		case key.NameRightArrow:
			dx = 1
		case key.NameUpArrow:
			dy = -1
		case key.NameDownArrow:
			dy = 1
		}
		if n := len(d.step().ids); n > 0 && dx+dy != 0 && (i < 0 || e.Modifiers.Contain(key.ModShortcut)) {
			d.sel, d.reveal = d.step().ids[neighbour(d.step().cells(), i, dx, dy)], true
			continue
		}
		if i < 0 {
			continue
		}
		cells := d.step().cells()
		switch {
		case e.Name == key.NameReturn || e.Name == key.NameEnter:
			u.openWidgetForm(f, i)
			return
		case e.Name == key.NameDeleteForward || e.Name == key.NameDeleteBackward:
			d.remove(d.sel)
		case e.Name == "D":
			d.duplicate(d.sel)
		case e.Modifiers.Contain(key.ModShift):
			d.placed(resized(cells, i, dx, dy))
			u.th.Tell(u.cellSaid(d.step().cells()[i]))
		case dx+dy != 0:
			d.placed(nudged(cells, i, dx, dy))
			u.th.Tell(u.cellSaid(d.step().cells()[i]))
		}
	}
}

// neighbour is the card nearest to i in a direction, or i when there is none;
// the first of the page while none is chosen.
func neighbour(cells []cell, i, dx, dy int) int {
	best, least := max(i, 0), 1<<30
	for k, c := range cells {
		if i < 0 {
			if d := c.y*preset.LayoutColumns + c.x; d < least {
				best, least = k, d
			}
			continue
		}
		// Twice the distance between the middles, to stay whole.
		x, y := 2*c.x+c.w-2*cells[i].x-cells[i].w, 2*c.y+c.h-2*cells[i].y-cells[i].h
		along, aside := x*dx+y*dy, abs(x*dy)+abs(y*dx)
		if d := along + 3*aside; k != i && along > 0 && d < least {
			best, least = k, d
		}
	}
	return best
}

// saidBoard is the board being arranged for a screen reader: a list of its cards, of which
// the arrows choose one, and the one chosen with where it is.
func (u *ui) saidBoard(gtx C, ds []drawing, board layout.Widget) D {
	d := u.dash.draft
	if !u.th.Hears() {
		return board(gtx)
	}
	on := gtx.Focused(&d.drag)
	said := a11y.Said{Role: a11y.List, Key: &d.drag, Takes: &d.drag, Name: u.tr.T("native.dash.arrange"), About: u.tr.T("native.dash.arrangeHint"),
		State: a11y.Active.When(on && d.index(d.sel) < 0)}
	return u.th.As(gtx, said, board)
}

func (u *ui) cellSaid(c cell) string {
	return u.tr.T("native.heard.cell", "x", c.x+1, "y", c.y+1, "w", c.w, "h", c.h)
}

// saidCard is one of them.
func (u *ui) saidCard(gtx C, d *boardDraft, w drawing, i int, size image.Point) {
	if !u.th.Hears() {
		return
	}
	cells := d.step().cells()
	at, chosen := cells[i], d.sel != 0 && d.sel == d.step().ids[i]
	said := a11y.Said{Role: a11y.Option, Key: w.card, Takes: &d.drag, Place: a11y.Place{At: i + 1, Of: len(cells)},
		Name:  cmp.Or(strings.TrimSpace(w.w.Title), u.tr.T(presetKey("preset.widget.", w.w.Kind))),
		About: u.cellSaid(at),
		State: a11y.Selects | a11y.Selected.When(chosen) | a11y.Active.When(chosen && gtx.Focused(&d.drag))}
	u.th.As(gtx, said, func(gtx C) D { return D{Size: size} })
}

// draftBoard draws the board being arranged: the cards as they are, which no
// longer answer, and over each what can be done with it. view is what of it is
// on screen.
func (u *ui) draftBoard(gtx C, ds []drawing, seen, view image.Point) D {
	p := &u.dash
	d := p.draft
	c := u.th.C
	W := gtx.Constraints.Max.X
	if len(ds) == 0 {
		d.grid = grid{}
		return layout.Inset{Top: 60, Bottom: 60}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = W
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.th.Label(14, c.Muted, u.tr.T("native.dash.noWidget")).Wrapped(3).Layout),
				layout.Rigid(layout.Spacer{Height: 14}.Layout),
				layout.Rigid(u.th.Button(&d.addMore, kit.Primary, u.tr.T("native.dash.addWidget")).WithIcon("plus").Layout),
			)
		})
	}
	cells := d.step().cells()
	var floor []int
	m := d.move
	moving := m != nil && m.moved && m.i < len(ds)
	if moving {
		// The rows keep their heights while a card is held: what is under the
		// pointer must not move because of it.
		cells, floor = m.cells, m.grid.rowH
	}
	g := u.gridOf(gtx, ds, cells, floor)
	d.grid = g
	size := image.Pt(W, g.height()+g.gap+g.spare)

	area := clip.Rect{Max: size}.Push(gtx.Ops)
	d.drag.Add(gtx.Ops)
	if moving {
		for x := range preset.LayoutColumns {
			kit.Fill(gtx, kit.Wash(c.Border, 0.25), image.Rect(g.left(x), 0, g.left(x)+g.widthOf(1), size.Y), 0)
		}
	}
	for i := range ds {
		if r := g.rect(cells[i]); r.Min.Y <= seen.Y && r.Max.Y >= seen.X && !(moving && i == m.i) {
			u.draftCard(gtx, d, ds[i], i, r)
		}
	}
	func() {
		defer op.Offset(image.Pt(0, g.height()+g.gap)).Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Exact(image.Pt(W, g.spare))
		layout.Center.Layout(gtx, u.th.Button(&d.addMore, kit.Secondary, u.tr.T("native.dash.addWidget")).WithIcon("plus").Layout)
	}()
	if moving {
		r := g.rect(cells[m.i])
		kit.Fill(gtx, kit.Wash(c.Accent, 0.12), r, gtx.Dp(6))
		if m.resize {
			u.draftCard(gtx, d, ds[m.i], m.i, r)
		} else {
			kit.Outline(gtx, c.Accent, r, gtx.Dp(6), gtx.Dp(1))
			held := g.rect(m.base[m.i])
			held = held.Sub(held.Min).Add(m.at.Sub(m.grab))
			see := paint.PushOpacity(gtx.Ops, 0.85)
			u.draftCard(gtx, d, ds[m.i], m.i, held)
			see.Pop()
		}
	}
	area.Pop()

	scroll := 0
	if i := d.index(d.sel); d.reveal && i >= 0 {
		r := g.rect(cells[i])
		switch {
		case r.Min.Y < view.X:
			scroll = r.Min.Y - view.X - g.gap
		case r.Max.Y > view.Y:
			scroll = min(r.Max.Y-view.Y+g.gap, r.Min.Y-view.X)
		}
	}
	d.reveal = false
	if moving {
		// Held near an edge, the page goes on under it.
		edge, by := gtx.Dp(36), gtx.Dp(10)
		switch {
		case m.at.Y < view.X+edge && view.X > 0:
			scroll = -min(by, view.X)
		case m.at.Y > view.Y-edge && view.Y < size.Y:
			scroll = min(by, size.Y-view.Y)
		}
		if scroll != 0 {
			m.at.Y += scroll
			m.follow()
		}
	}
	if scroll != 0 {
		p.list.Position.Offset += scroll
		p.list.Position.BeforeEnd = true
		gtx.Execute(op.InvalidateCmd{})
	}
	return D{Size: size}
}

// draftCard is a card of the board being arranged.
func (u *ui) draftCard(gtx C, d *boardDraft, w drawing, i int, r image.Rectangle) {
	c := u.th.C
	card := w.card
	u.th.As(gtx, a11y.Said{Role: a11y.Hidden}, func(gtx C) D { // drawn, and answering nothing
		u.cardAt(gtx.Disabled(), w, r, func(C, int) int { return card.toolsW })
		return D{Size: r.Max}
	})

	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	size := r.Size()
	gtx.Constraints = layout.Exact(size)
	u.saidCard(gtx, d, w, i, size)
	over := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, &card.over)
	pointer.CursorGrab.Add(gtx.Ops)
	over.Pop()

	side := gtx.Dp(cornerSize)
	corner := clip.Rect(image.Rectangle{Min: size.Sub(image.Pt(side, side)), Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, &card.corner)
	pointer.CursorNorthWestSouthEastResize.Add(gtx.Ops)
	corner.Pop()
	grip := c.Muted
	chosen := d.sel != 0 && d.sel == d.step().ids[i]
	if chosen {
		grip = c.Accent
		kit.Outline(gtx, c.Accent, image.Rectangle{Max: size}, gtx.Dp(6), gtx.Dp(2))
	}
	for n := 1; n <= 3; n++ {
		at, dot := gtx.Dp(4), gtx.Dp(2)
		for k := range n {
			x, y := size.X-at-(n-k)*2*dot, size.Y-at-(k+1)*2*dot
			kit.Fill(gtx, grip, image.Rect(x, y, x+dot, y+dot), 0)
		}
	}

	tool := func(click *widget.Clickable, tip *kit.Tip, icon, text string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return u.th.Tip(tip, text).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, click, icon, c.Muted) })
		})
	}
	var items []layout.FlexChild
	if preset.TakesReadings(w.w.Kind) && w.w.Kind != preset.KindMap {
		items = append(items, tool(&card.shows, &card.showsTip, "list-filter", u.tr.T("native.dash.whatShown")))
	}
	items = append(items,
		tool(&card.set, &card.setTip, "sliders-horizontal", u.tr.T("native.dash.set")),
		tool(&card.copy, &card.copyTip, "copy", u.tr.T("native.dash.duplicate")),
		tool(&card.remove, &card.removeTip, "trash-2", u.tr.T("common.remove")),
	)
	card.toolsW = u.atTitle(gtx, size.X, items)
}

// draftBar takes the place of the boards while one is arranged: what it is
// called, how often it is read, and what was done and undone.
func (u *ui) draftBar(gtx C, f frame) D {
	d := u.dash.draft
	th, tr := u.th, u.tr
	c := th.C
	gap := func(w float32) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: unit.Dp(w)}.Layout) }
	return layout.Inset{Left: 14, Right: 14, Top: 8}.Layout(gtx, func(gtx C) D {
		choices := make([]string, len(d.cadences))
		for i, ms := range d.cadences {
			choices[i] = tr.T("native.dash.every", "cadence", cadence(ms))
		}
		detail := u.checkDraft(d)
		said, col := tr.T("native.dash.arrangeHint"), c.Muted
		if p := u.draftProblem(d); p != "" {
			said, col = p, c.Bad
		}
		about := u.targetsShown(d.devices())
		meanwhile := func(C) D { return D{} }
		if o := d.overtaken(f.sessions); o.is && !d.saving {
			meanwhile = func(gtx C) D {
				return layout.Inset{Top: 3}.Layout(gtx, th.Label(12, c.Warn, u.overtakenSaid(o)).Wrapped(2).Layout)
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Field(&d.name, tr.T("native.dash.boardName")).Wide(240).Layout), gap(8),
					layout.Rigid(th.Select(&d.cadence, choices...).Wide(150).Called(tr.T("monitor.intervalLabel")).Layout), gap(8),
					layout.Rigid(th.Button(&d.add, kit.Secondary, tr.T("native.dash.addWidget")).WithIcon("plus").Layout), gap(8),
					layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &d.undo, "undo-2", tr.T("native.dash.undo"), d.at == 0) }), gap(2),
					layout.Rigid(func(gtx C) D {
						return u.barIcon(gtx, &d.redo, "redo-2", tr.T("native.dash.redo"), d.at == len(d.steps)-1)
					}),
					layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, 0)} }),
					layout.Rigid(th.Button(&d.cancel, kit.Secondary, tr.T("common.cancel")).Off(d.saving).Layout), gap(8),
					layout.Rigid(th.Button(&d.save, kit.Primary, tr.T("common.save")).Off(d.saving || len(detail.Errors) > 0).Layout),
				)
			}),
			layout.Rigid(func(gtx C) D {
				line := tr.T("preset.summaryLine", "widgets", detail.Cost.Widgets, "oids", detail.Cost.OIDs, "cadence", cadence(d.interval()))
				return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, c.Text, about+" · "+line).Layout)
			}),
			layout.Rigid(meanwhile),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 3, Bottom: 2}.Layout(gtx, th.Label(12, col, said).Wrapped(2).Layout)
			}),
		)
	})
}

// targetsShown is the device a board is of, or how many.
func (u *ui) targetsShown(sessions []storage.Session) string {
	if len(sessions) > 1 {
		return u.tr.T("native.dash.devices", "count", len(sessions))
	}
	if t := sessions[0].Targets; len(t) > 0 {
		return u.anon.shownTarget(targetLabels(u.known.book), t[0])
	}
	return ""
}

// boardChange is what one session's dashboard becomes, and what it was.
type boardChange struct {
	id      string
	to, was engine.Board
}

// setBoards writes every device's or none: drawn differently, they are no
// longer one dashboard. It gives back the sessions as they are then.
func setBoards(src windowSource, changes []boardChange) (done []storage.Session, err error) {
	for i, c := range changes {
		s, err := src.SetBoard(c.id, c.to)
		if err != nil {
			return putBack(src, done, changes[:i]), err
		}
		done = append(done, s)
	}
	return done, nil
}

// putBack has the dashboards be what they were, done being what they became.
func putBack(src windowSource, done []storage.Session, changes []boardChange) []storage.Session {
	for i, c := range changes {
		c.was.Rev = revOf(done[i])
		if s, err := src.SetBoard(c.id, c.was); err == nil {
			done[i] = s
		}
	}
	return done
}

// readAgain reads the sessions again when what was to be saved is not what there is any
// more: what somebody did meanwhile is then on the page.
func (u *ui) readAgain(err error) {
	if errors.Is(err, engine.ErrOvertaken) || errors.Is(err, engine.ErrGone) {
		_ = u.m.reload(false)
	}
}

func (u *ui) writeBoards(changes []boardChange, then func(error)) {
	src := u.app
	go func() {
		done, err := setBoards(src, changes)
		u.readAgain(err)
		u.m.post(func() {
			for _, s := range done {
				u.m.putSession(s)
			}
			then(err)
		})
	}()
}

// saveDraft writes the dashboard: the part of every device it had, one more
// session for each that joined, polling from then on, and the session of one
// that is no longer in it left by itself.
func (u *ui) saveDraft() {
	d := u.dash.draft
	if d.saving || len(u.checkDraft(d).Errors) > 0 {
		return
	}
	d.saving, d.problem = true, ""
	type part struct {
		target string
		board  engine.Board
	}
	var changes []boardChange
	var joining []part
	var leaving []storage.Session
	staying := d.staying()
	for k, s := range d.sessions {
		b, _ := d.boardOf(k)
		was, fresh := boardWas(s), isNewBoard(s.ID)
		switch stays := slices.Contains(staying, k); {
		case stays && fresh:
			joining = append(joining, part{s.Targets[0], b})
		case stays:
			changes = append(changes, boardChange{s.ID, b, was})
		case !fresh:
			leaving = append(leaving, s)
			if was.Shared != "" {
				changes = append(changes, boardChange{s.ID, alone(was), was})
			}
		}
	}
	for _, s := range d.others {
		was := boardWas(s)
		changes = append(changes, boardChange{s.ID, alone(was), was})
	}
	sel := sharedPrefix + d.shared
	if len(staying) == 1 || !d.open {
		sel = d.key
		if s := d.sessions[staying[0]]; d.open {
			sel = s.ID // "" of a new one, until it has one
		}
	}
	left := make([]string, len(leaving))
	for i, s := range leaving {
		left[i] = u.targetsShown([]storage.Session{s})
	}
	src := u.app
	go func() {
		done, err := setBoards(src, changes)
		var made []string
		for _, p := range joining {
			if err != nil {
				break
			}
			var s storage.Session
			if s, err = src.CreateBoard(p.target, p.board); err != nil {
				// Nothing was read by them yet: they are as they never were.
				for _, id := range made {
					_ = src.MonitorStop(id)
					_ = src.MonitorDeleteSession(id)
				}
				done = putBack(src, done, changes)
				break
			}
			made = append(made, s.ID)
		}
		if err == nil {
			for i, s := range leaving {
				if err := src.MonitorStop(s.ID); err != nil {
					u.failed(err)
					continue
				}
				u.m.tell(message{key: "native.dash.leftBoard", args: []any{"device", left[i]}}, kit.StateValue)
			}
			if len(made)+len(leaving) > 0 {
				if err := u.m.reload(false); err != nil {
					u.failed(err)
				}
			}
		}
		u.readAgain(err)
		u.m.post(func() {
			d.saving = false
			if err != nil || len(made)+len(leaving) == 0 {
				for _, s := range done {
					u.m.putSession(s)
				}
			}
			if err != nil {
				for _, s := range done { // put back, they are another writing of what they were
					if k := slices.IndexFunc(d.sessions, func(o storage.Session) bool { return o.ID == s.ID }); k >= 0 {
						d.sessions[k] = s
					}
				}
				if errors.Is(err, engine.ErrOvertaken) || errors.Is(err, engine.ErrGone) {
					u.dash.asking = &boardQuestion{of: askOver}
					return
				}
				d.problem = u.reason(err)
				return
			}
			if u.dash.draft == d {
				if isNewBoard(sel) && len(made) > 0 {
					sel = made[0]
				}
				u.dash.draft, u.dash.sel = nil, sel
			}
		})
	}()
}

// alone is a device's part as a dashboard of its own.
func alone(b engine.Board) engine.Board {
	b.Shared, b.Widgets = "", slices.Clone(b.Widgets)
	for i := range b.Widgets {
		b.Widgets[i].Part = 0
	}
	return b
}

// leaveDraft gives the draft up, asking first when that loses something.
func (u *ui) leaveDraft() {
	if d := u.dash.draft; d.changed() || d.fresh && len(d.step().ids) > 0 {
		u.dash.asking = &boardQuestion{of: askLeave}
		return
	}
	u.dash.draft = nil
}
