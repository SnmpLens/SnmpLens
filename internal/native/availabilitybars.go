package native

import (
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/availability"
)

// The bars of a period: one a day, or an hour, filled from the bottom by what did not answer,
// then by what did, with the maintenances at the top; what nobody knows is left hollow.

// availBar is one.
type availBar struct {
	from, to int64
	availability.Sums
}

// barsOf are those of a device.
func barsOf(d *availability.Device, r *availRead) []availBar {
	if len(r.edges) < 2 {
		return nil
	}
	out := make([]availBar, 0, len(r.edges)-1)
	for i := range len(r.edges) - 1 {
		out = append(out, availBar{from: r.edges[i], to: r.edges[i+1], Sums: d.Part(i, r.edges, r.now)})
	}
	return out
}

// cornered is a rectangle with its top corners round, its bottom ones, or both.
type cornered struct {
	image.Rectangle
	top, bottom bool
}

// fillAll fills them as one shape: a page has thousands, and each would be one more for the
// graphics card.
func fillAll(gtx C, col color.NRGBA, list []cornered) {
	if len(list) == 0 {
		return
	}
	var p clip.Path
	p.Begin(gtx.Ops)
	for _, r := range list {
		trace(&p, r, float32(gtx.Dp(2)))
	}
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: p.End()}.Op())
}

func trace(p *clip.Path, r cornered, radius float32) {
	x0, y0, x1, y1 := float32(r.Min.X), float32(r.Min.Y), float32(r.Max.X), float32(r.Max.Y)
	radius = min(radius, (x1-x0)/2, (y1-y0)/2)
	top, bottom := radius, radius
	if !r.top {
		top = 0
	}
	if !r.bottom {
		bottom = 0
	}
	p.MoveTo(f32.Pt(x0+top, y0))
	p.LineTo(f32.Pt(x1-top, y0))
	p.QuadTo(f32.Pt(x1, y0), f32.Pt(x1, y0+top))
	p.LineTo(f32.Pt(x1, y1-bottom))
	p.QuadTo(f32.Pt(x1, y1), f32.Pt(x1-bottom, y1))
	p.LineTo(f32.Pt(x0+bottom, y1))
	p.QuadTo(f32.Pt(x0, y1), f32.Pt(x0, y1-bottom))
	p.LineTo(f32.Pt(x0, y0+top))
	p.QuadTo(f32.Pt(x0, y0), f32.Pt(x0+top, y0))
	p.Close()
}

// barAt is where bar i of n is in a width, a little room between two of them.
func barAt(gtx C, i, n, width int) (x0, x1 int) {
	gap := gtx.Dp(2)
	if n > 60 {
		gap = gtx.Dp(1)
	}
	return i * (width + gap) / n, max((i+1)*(width+gap)/n-gap, i*(width+gap)/n+1)
}

// drawAvailBars draws them over r, with an outline around the one that is pointed at.
func (u *ui) drawAvailBars(gtx C, r image.Rectangle, bars []availBar, lit int) {
	c := u.th.C
	var back, hollow, up, down, works []cornered
	least := gtx.Dp(4) // five minutes of a day are seen all the same
	for i, b := range bars {
		x0, x1 := barAt(gtx, i, len(bars), r.Dx())
		q := image.Rect(r.Min.X+x0, r.Min.Y, r.Min.X+x1, r.Max.Y)
		whole := b.Up + b.Down + b.Unknown + b.Maintenance
		if whole <= 0 {
			hollow = append(hollow, cornered{q, true, true})
			continue
		}
		h := func(ms int64) int {
			if ms <= 0 {
				return 0
			}
			return max(int(float64(ms)/float64(whole)*float64(q.Dy())+0.5), least)
		}
		red, blue := h(b.Down), h(b.Maintenance)
		blue = min(blue, q.Dy()-red)
		green := 0
		switch {
		case b.Up <= 0:
		case float64(b.Unknown) < 0.001*float64(whole):
			green = q.Dy() - red - blue
		default:
			green = min(int(float64(b.Up)/float64(whole)*float64(q.Dy())+0.5), q.Dy()-red-blue)
		}
		y, first := q.Max.Y, true
		put := func(list *[]cornered, n int) {
			if n <= 0 {
				return
			}
			part := image.Rect(q.Min.X, y-n, q.Max.X, y)
			*list = append(*list, cornered{part, part.Min.Y <= q.Min.Y, first})
			y, first = part.Min.Y, false
		}
		put(&down, red)
		put(&up, green)
		put(&works, blue)
		if y > q.Min.Y {
			back = append(back, cornered{q, true, true})
			if b.Unknown*50 > whole {
				hollow = append(hollow, cornered{q, true, true})
			}
		}
	}
	fillAll(gtx, kit.Mix(c.Muted, c.Card, 0.16), back)
	fillAll(gtx, c.Bad, down)
	fillAll(gtx, kit.Mix(c.Good, c.Card, 0.42), up)
	fillAll(gtx, kit.Mix(c.Accent, c.Card, 0.8), works)
	if len(hollow) > 0 {
		var p clip.Path
		p.Begin(gtx.Ops)
		for _, q := range hollow {
			trace(&p, q, float32(gtx.Dp(2)))
		}
		paint.FillShape(gtx.Ops, kit.Mix(c.Muted, c.Card, 0.6), clip.Stroke{Path: p.End(), Width: 1}.Op())
	}
	if lit >= 0 && lit < len(bars) {
		x0, x1 := barAt(gtx, lit, len(bars), r.Dx())
		kit.Outline(gtx, c.Text, image.Rect(r.Min.X+x0, r.Min.Y, r.Min.X+x1, r.Max.Y).Inset(-gtx.Dp(1)), gtx.Dp(3), gtx.Dp(1))
	}
}

// availStripOf draws the bars of a device over the width there is, and says what one of them
// was under the pointer. at is nil where there is no pointer: in a picture.
func (u *ui) availStripOf(gtx C, at *availStrip, name string, d *availability.Device, r *availRead, high int) D {
	size := image.Pt(gtx.Constraints.Max.X, high)
	bars := barsOf(d, r)
	if at == nil || len(bars) == 0 {
		u.drawAvailBars(gtx, image.Rectangle{Max: size}, bars, -1)
		return D{Size: size}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: at, Kinds: pointer.Enter | pointer.Move | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			at.hover = e.Kind == pointer.Enter || e.Kind == pointer.Move
			if at.hover {
				at.at = e.Position.Round()
			}
		}
	}
	lit := -1
	if at.hover && at.at.In(image.Rectangle{Max: size}) {
		for i := range bars {
			if x0, _ := barAt(gtx, i, len(bars), size.X); x0 <= at.at.X {
				lit = i
			}
		}
	}
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, at)
	area.Pop()
	u.drawAvailBars(gtx, image.Rectangle{Max: size}, bars, lit)
	if lit >= 0 {
		u.barTip(gtx, at, size, name, d, bars[lit])
	}
	return D{Size: size}
}

// barTip says what a bar was: under it, or over it when the window ends there.
func (u *ui) barTip(gtx C, at *availStrip, size image.Point, name string, d *availability.Device, b availBar) {
	c, tr := u.th.C, u.tr
	rows := []tipRow{}
	if _, known := b.Share(); known {
		rows = append(rows, tipRow{kit.Mix(c.Good, c.Card, 0.42), tr.T("native.avail.share"), u.shareOf(b.Sums)})
	}
	if b.Down > 0 {
		rows = append(rows, tipRow{c.Bad, tr.T("native.avail.cut"), u.cutText(b.Sums)})
	}
	if b.Unknown > 0 {
		rows = append(rows, tipRow{kit.Mix(c.Muted, c.Card, 0.6), tr.T("native.avail.unknown"), u.lengthText(b.Unknown)})
	}
	if b.Maintenance > 0 {
		rows = append(rows, tipRow{kit.Mix(c.Accent, c.Card, 0.8), tr.T("native.avail.maintenance"), u.lengthText(b.Maintenance)})
	}
	var numbers []string
	for _, l := range d.Listed {
		if l.Incident > 0 && l.From < b.to && l.To > b.from {
			numbers = append(numbers, numbered(l.Incident))
		}
	}
	if len(numbers) > 0 {
		rows = append(rows, tipRow{c.TextLight, tr.T("native.avail.incident"), strings.Join(numbers, ", ")})
	}
	window, origin := u.th.Window(), u.th.Origin(at.at)
	y, high := size.Y+gtx.Dp(6), gtx.Dp(10)+gtx.Dp(17)*(len(rows)+1)
	if origin.Y+y+high > window.Y {
		y = -high - gtx.Dp(6)
	}
	m := op.Record(gtx.Ops)
	u.tipBox(gtx, at.at.X, y, window.X-origin.X, name+" · "+u.barWhen(b, gtx.Now), rows)
	op.Defer(gtx.Ops, m.Stop())
}

// barWhen is when a bar is of: its day, or from when to when.
func (u *ui) barWhen(b availBar, now time.Time) string {
	from, to := time.UnixMilli(b.from).Local(), time.UnixMilli(b.to).Local()
	if to.Sub(from) >= 23*time.Hour {
		return u.weekDay(from, now)
	}
	end := to.Format("15:04")
	if end == "00:00" {
		end = "24:00"
	}
	if to.Sub(from) <= time.Hour {
		return from.Format("15:04") + " – " + end
	}
	return u.weekDay(from, now) + " " + from.Format("15:04") + " – " + end
}
