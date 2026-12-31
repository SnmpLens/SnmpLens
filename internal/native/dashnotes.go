package native

import (
	"image"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/preset"
)

// What a dashboard shows that is no reading: the journal's events about its
// devices, and text.

// ---- events ----

// eventsKey is what an events widget asks of the journal.
type eventsKey struct {
	devices, only string
	top           int
}

// dashEvents are the journal's answer, asked again once something was
// journalled.
type dashEvents struct {
	items                []events.Event
	read, stale, loading bool
	asked                time.Time
}

const (
	// eventsPause is how long the journal is left between two questions: a
	// storm of traps would otherwise be a question a trap.
	eventsPause = 2 * time.Second
	// eventsKeep is how long an answer stands when nothing says it moved: an
	// event deleted in another tab says nothing.
	eventsKeep = time.Minute
)

// eventsMoved has every events widget ask again.
func (u *ui) eventsMoved() {
	for _, e := range u.dash.events {
		e.stale = true
	}
	u.network.topo.alertsStale, u.told.stale = true, true
}

// eventsOf are what an events widget shows, asked for when they are not held.
func (u *ui) eventsOf(gtx C, d drawing) *dashEvents {
	var devices []string
	for _, s := range d.sessions {
		devices = append(devices, s.Targets...)
	}
	slices.Sort(devices)
	devices = slices.Compact(devices)
	k := eventsKey{strings.Join(devices, "\n"), d.view.Only, d.view.Top}
	e := u.dash.events[k]
	if e == nil {
		if len(u.dash.events) > 64 {
			clear(u.dash.events)
		}
		e = &dashEvents{stale: true}
		u.dash.events[k] = e
	}
	if e.read && !e.stale && time.Since(e.asked) > eventsKeep {
		e.stale = true
	}
	if !e.stale || e.loading || u.away() {
		return e
	}
	if wait := eventsPause - time.Since(e.asked); wait > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
		return e
	}
	e.stale, e.loading, e.asked = false, true, time.Now()
	f := events.Filter{Limit: d.view.Top}
	switch d.view.Only {
	case preset.OnlyTraps:
		f.Categories = []string{events.CategoryTrap}
	case preset.OnlyIncidents:
		f.Categories = []string{events.CategoryThreshold, events.CategoryReachability}
	}
	src := u.app
	go func() {
		page, err := src.DeviceEvents(devices, f)
		u.m.post(func() {
			e.loading, e.read = false, true
			if err == nil {
				e.items = page.Items
			}
		})
	}()
	return e
}

// eventSizes are how high an event's line is.
var eventSizes = map[string]struct {
	line unit.Dp
	text unit.Sp
}{preset.SizeSmall: {20, 11}, preset.SizeNormal: {26, 12}, preset.SizeLarge: {36, 15}}

func (u *ui) eventLinesHeight(gtx C, d drawing) int {
	n := min(d.view.Top, len(u.eventsOf(gtx, d).items))
	return max(1, n) * gtx.Dp(eventSizes[d.view.Size].line)
}

func (u *ui) eventLines(gtx C, d drawing) {
	c := u.th.C
	width := gtx.Constraints.Max.X
	size := eventSizes[d.view.Size]
	e := u.eventsOf(gtx, d)
	if len(e.items) == 0 {
		word := u.tr.T("native.dash.noEvents")
		if !e.read {
			word = u.tr.T("common.loading")
		}
		u.labelAt(gtx, 0, 0, width, 12, c.Muted, word, font.Normal, text.Start)
		return
	}
	if d.card.open == nil {
		d.card.open = map[string]*widget.Clickable{}
	}
	line := gtx.Dp(size.line)
	for i, ev := range e.items[:min(d.view.Top, len(e.items))] {
		click := clickOf(d.card.open, ev.ID)
		if click.Clicked(gtx) && !d.trial {
			u.m.post(func() { u.showEventsOf(ev.Source) })
		}
		st := op.Offset(image.Pt(0, i*line)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(width, line))
		click.Layout(g, func(gtx C) D {
			box := image.Rectangle{Max: image.Pt(width, line-gtx.Dp(1))}
			if click.Hovered() {
				kit.Fill(gtx, c.Hover(), box, gtx.Dp(3))
			}
			if col, ok := severityColour(c, ev.Severity); ok {
				paint.FillShape(gtx.Ops, col, clip.UniformRRect(image.Rect(0, gtx.Dp(4), gtx.Dp(3), box.Max.Y-gtx.Dp(4)), gtx.Dp(1)).Op(gtx.Ops))
			}
			y := (line - gtx.Sp(size.text)*13/10) / 2
			x := gtx.Dp(10)
			when := u.labelAt(gtx, x, y, width, size.text, c.Muted, whenShort(ev.Ts, gtx.Now), font.Normal, text.Start)
			x += max(when.Size.X, gtx.Dp(unit.Dp(size.text)*6)) + gtx.Dp(10)
			right := width
			if d.several && ev.Source != "" {
				right -= width / 4
				u.labelAt(gtx, right+gtx.Dp(8), y, width/4-gtx.Dp(8), size.text, c.TextLight, u.anon.shownTarget(targetLabels(u.known.book), ev.Source), font.Normal, text.End)
			}
			if ev.TakenBy != "" {
				by := min(width/5, gtx.Dp(130))
				right -= by
				u.labelAt(gtx, right+gtx.Dp(8), y, by-gtx.Dp(8), size.text, c.Accent, u.person(ev.TakenBy), font.Normal, text.End)
			}
			u.labelAt(gtx, x, y, max(0, right-x), size.text, c.Text, u.eventTitle(ev), font.Normal, text.Start)
			pointer.CursorPointer.Add(gtx.Ops)
			return D{Size: image.Pt(width, line)}
		})
		st.Pop()
	}
}

// whenShort is an event's time: the day is left out of today's.
func whenShort(ts string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ts
	}
	t, now = t.Local(), now.Local()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04:05")
	}
	return t.Format("02/01 15:04")
}

// showEventsOf opens the Events tab on one device's.
func (u *ui) showEventsOf(source string) {
	if u.anon.on {
		source = "" // it would be written in the search
	}
	single(&u.events.search, source)
	u.events.shown = false
	u.tab.Selected = indexOf(tabEvents)
}

// ---- text ----

// textBlocks are a text widget's blocks, read once.
type textBlocks struct {
	from   string
	blocks []noteBlock
}

// headingH is how high a heading alone is.
const headingH = unit.Dp(34)

// isHeading says whether a widget is a title over those under it, and no card.
func isHeading(w preset.Widget) bool {
	return w.Kind == preset.KindText && strings.TrimSpace(w.Text) == ""
}

func (u *ui) heading(gtx C, d drawing, tools func(gtx C, width int) int) {
	c := u.th.C
	size := gtx.Constraints.Min
	right := 0
	if tools != nil {
		right = tools(gtx, size.X)
	}
	u.labelAt(gtx, 0, gtx.Dp(6), max(0, size.X-right), 16, c.Text, d.w.Title, font.Bold, text.Start)
	y := gtx.Dp(headingH) - gtx.Dp(3)
	paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, y), Max: image.Pt(size.X, y+gtx.Dp(1))}.Op())
}

// noteSizes scale a text: its notes are written at 13.
var noteSizes = map[string]float32{preset.SizeSmall: 0.87, preset.SizeNormal: 1, preset.SizeLarge: 1.35}

// noted lays a text out at the size asked for.
func (u *ui) noted(gtx C, d drawing) D {
	n := &d.card.notes
	if n.from != d.w.Text {
		n.from, n.blocks = d.w.Text, parseNotes(d.w.Text)
	}
	gtx.Metric.PxPerSp *= noteSizes[d.view.Size]
	rows := make([]layout.FlexChild, len(n.blocks))
	for i := range rows {
		rows[i] = layout.Rigid(func(gtx C) D { return u.noteView(gtx, n.blocks, i) })
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (u *ui) textHeight(gtx C, d drawing, width int) int {
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(width, 1<<20)}
	dims := u.noted(g, d)
	m.Stop()
	return dims.Size.Y
}

func (u *ui) textOf(gtx C, d drawing) {
	gtx.Constraints.Min = image.Point{}
	u.noted(gtx, d)
}
