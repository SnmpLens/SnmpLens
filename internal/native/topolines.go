package native

import (
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// topoLines are lines drawn together, those of one colour as one shape. Gio
// has the graphics card go over the whole rectangle a shape is in, and a link
// across the map is in most of it: three hundred links on their own went over
// the window a hundred times. Together they go over it once, and each being cut
// in pieces, the rectangles they are worked out in are small.
type topoLines struct {
	seen  f32.Point // the size of what is drawn on; what is out of it is not
	order []color.NRGBA
	of    map[color.NRGBA][]lineRun
}

// lineRun is a stretch of a line, drawn as a rectangle along it.
// side and end are half its width across it, where it begins and where it ends.
type lineRun struct{ a, b, side, end f32.Point }

// linePiece is how far a piece of a line goes in the direction it goes least
// far in, in pixels.
const linePiece = 48

// lineCell is how large a part of the map is drawn as one shape, in pixels.
const lineCell = 512

// add has a line from a to b drawn, dashed when dash is not zero.
func (l *topoLines) add(a, b f32.Point, width float32, col color.NRGBA, dash, gap float32) {
	l.taper(a, b, width, width, col, dash, gap)
}

// taper is add for a line that is not as wide at its end as where it begins.
func (l *topoLines) taper(a, b f32.Point, width, last float32, col color.NRGBA, dash, gap float32) {
	d := b.Sub(a)
	whole := length(d)
	if whole == 0 || col.A == 0 {
		return
	}
	u := d.Mul(1 / whole)
	from, to, ok := l.within(a, u, whole, max(width, last))
	if !ok {
		return
	}
	if l.of == nil {
		l.of = map[color.NRGBA][]lineRun{}
	}
	runs, known := l.of[col]
	if !known {
		l.order = append(l.order, col)
	}
	// Thinner than a pixel it would come and go between two of them.
	side := func(at float32) f32.Point {
		return f32.Pt(-u.Y, u.X).Mul(max(width+(last-width)*min(at/whole, 1), 1) / 2)
	}
	put := func(from, to float32) {
		n := min(max(int(math.Ceil(float64(min(abs32(u.X), abs32(u.Y))*(to-from)/linePiece))), 1), 64)
		for i := range n {
			step := (to - from) / float32(n)
			at, end := from+step*float32(i), from+step*float32(i+1)
			runs = append(runs, lineRun{a.Add(u.Mul(at)), a.Add(u.Mul(end)), side(at), side(end)})
		}
	}
	if dash <= 0 {
		put(from, to)
	} else {
		// Each a little longer than asked, as the round ends of a stroke make it.
		every := dash + gap
		for i := math.Floor(float64(from / every)); ; i++ {
			at := float32(i) * every
			if at > to {
				break
			}
			put(max(at-width/2, 0), min(at+dash+width/2, whole))
		}
	}
	l.of[col] = runs
}

// loop has a closed line drawn, the dashes going on from a side to the next.
func (l *topoLines) loop(points []f32.Point, width float32, col color.NRGBA, on, off float32) {
	if len(points) < 2 {
		return
	}
	l.along(append(points[:len(points):len(points)], points[0]), width, col, on, off)
}

// along has a line drawn through several places, the dashes going on from one
// to the next.
func (l *topoLines) along(points []f32.Point, width float32, col color.NRGBA, on, off float32) {
	l.narrows(points, width, width, col, on, off)
}

// narrows is along for a line that is not as wide at its end as where it begins.
func (l *topoLines) narrows(points []f32.Point, first, last float32, col color.NRGBA, on, off float32) {
	drawing, left := true, on
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		k := float32(len(points) - 1)
		width, end := first+(last-first)*float32(i-1)/k, first+(last-first)*float32(i)/k
		d := b.Sub(a)
		whole := length(d)
		if whole == 0 {
			continue
		}
		u := d.Mul(1 / whole)
		if on <= 0 {
			// Into the next side by a little, or the outside of the corner is open.
			l.taper(a, b.Add(u.Mul(width/4)), width, end, col, 0, 0)
			continue
		}
		for done := float32(0); done < whole; {
			step := min(left, whole-done)
			if drawing {
				l.add(a.Add(u.Mul(done)), a.Add(u.Mul(done+step)), width, col, 0, 0)
			}
			done, left = done+step, left-step
			if left <= 0 {
				if drawing = !drawing; drawing {
					left = on
				} else {
					left = off
				}
			}
		}
	}
}

// within is the stretch of a line that is on what is drawn on.
func (l *topoLines) within(a, u f32.Point, whole, width float32) (from, to float32, ok bool) {
	from, to = 0, whole
	for _, s := range []struct{ at, dir, size float32 }{{a.X, u.X, l.seen.X}, {a.Y, u.Y, l.seen.Y}} {
		low, high := -width-s.at, s.size+width-s.at
		if s.dir == 0 {
			if low > 0 || high < 0 {
				return 0, 0, false
			}
			continue
		}
		t0, t1 := low/s.dir, high/s.dir
		from, to = max(from, min(t0, t1)), min(to, max(t0, t1))
	}
	return from, to, from < to
}

func (l *topoLines) draw(gtx C) {
	for _, col := range l.order {
		// Those near each other as one shape: of what is in two corners of the
		// map, the card would go over all there is between.
		near := map[[2]int][]lineRun{}
		var order [][2]int
		for _, r := range l.of[col] {
			cell := [2]int{int((r.a.X + r.b.X) / 2 / lineCell), int((r.a.Y + r.b.Y) / 2 / lineCell)}
			if near[cell] == nil {
				order = append(order, cell)
			}
			near[cell] = append(near[cell], r)
		}
		for _, cell := range order {
			var path clip.Path
			path.Begin(gtx.Ops)
			for _, r := range near[cell] {
				path.MoveTo(r.a.Add(r.side))
				path.LineTo(r.b.Add(r.end))
				path.LineTo(r.b.Sub(r.end))
				path.LineTo(r.a.Sub(r.side))
				path.Close()
			}
			paint.FillShape(gtx.Ops, col, clip.Outline{Path: path.End()}.Op())
		}
	}
}

func abs32(v float32) float32 { return max(v, -v) }

// topoLine draws a line from a to b on its own, dashed when dash is not zero.
func topoLine(gtx C, a, b f32.Point, width float32, col color.NRGBA, dash, gap float32) {
	l := topoLines{seen: layout.FPt(gtx.Constraints.Max)}
	l.add(a, b, width, col, dash, gap)
	l.draw(gtx)
}
