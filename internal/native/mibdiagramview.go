package native

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// The dependency diagram drawn (miblibrary/DependencyDiagram.svelte): the
// boxes and arrows mibdiagram.go lays out. A hover lights a module's arrows
// and dims the rest; a click shows that module, as on the Library's list; an
// import another path already reaches is drawn while one of its ends is
// pointed at, or always with "every import".

type diagramView struct {
	every   widget.Bool
	enlarge widget.Clickable
	// big is the enlarged copy, with room for more, while its dialog is open.
	big     *diagramView
	dlg     kit.Dialog
	close   widget.Clickable
	list    widget.List
	scroll  widget.List
	hovered string
	boxes   map[string]*widget.Clickable
	// down scrolls the canvas when the drawing is taller than it.
	down widget.List
}

// updateDiagram reads the diagram's clicks: the module of a box clicked.
func (u *ui) updateDiagram(gtx C, v *diagramView) (string, bool) {
	if v.enlarge.Clicked(gtx) {
		v.big = &diagramView{boxes: map[string]*widget.Clickable{}}
		v.big.list.Axis = layout.Vertical
	}
	if b := v.big; b != nil {
		if b.close.Clicked(gtx) || v.dlg.Dismissed(gtx) {
			v.big = nil
		} else if m, ok := u.updateDiagram(gtx, b); ok {
			return m, true
		}
	}
	for id, b := range v.boxes {
		if b.Clicked(gtx) && id != diagMoreID {
			return id, true
		}
	}
	return "", false
}

// diagramPane is the diagram with its summary, its tools, its legend and
// what it leaves out; ready is false while the graph is read.
func (u *ui) diagramPane(gtx C, v *diagramView, graph []mib.GraphNode, ready bool, module string, rootImports []string, rootStatus string, enlarged bool) D {
	th, tr := u.th, u.tr
	c := th.C
	if !ready {
		return th.Label(12, c.Muted, tr.T("common.loading")).Layout(gtx)
	}
	o := diagOptions{rootImports: rootImports, rootStatus: rootStatus, every: v.every.Value, maxImporters: 8, maxNodes: 60}
	if enlarged {
		o.maxImporters, o.maxNodes = 24, 150
	}
	d := diagramOf(graph, module, o)
	cycles, indexed := false, false
	for _, e := range d.Edges {
		cycles = cycles || e.Back
	}
	for _, n := range d.Nodes {
		indexed = indexed || n.Status == diagIndex
	}
	rows := []func(C) D{
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(12, c.Muted, tr.T("mibLibrary.diagram.summary", "needs", d.Needs, "importers", d.Importers)).Wrapped(2).Layout),
				layout.Rigid(func(gtx C) D {
					var ws []func(C) D
					if d.Implied > 0 || v.every.Value {
						ws = append(ws, th.Checkbox(&v.every, tr.T("mibLibrary.diagram.every")).Layout)
					}
					if !enlarged {
						ws = append(ws, func(gtx C) D { return u.link(gtx, &v.enlarge, "maximize-2", tr.T("mibLibrary.diagram.enlarge")) })
					}
					return kit.Flow(gtx, 14, ws...)
				}),
			)
		},
		th.Label(12, c.Muted, tr.T("mibLibrary.diagram.hint")).Wrapped(4).Layout,
		func(gtx C) D { return u.diagramCanvas(gtx, v, d, enlarged) },
		func(gtx C) D { return u.diagramLegend(gtx, indexed, cycles) },
	}
	if d.Hidden > 0 {
		rows = append(rows, th.Label(12, c.Muted, tr.T("mibLibrary.diagram.hidden", "count", d.Hidden)).Wrapped(3).Layout)
	}
	return u.stack(gtx, 6, rows)
}

// diagramOverlay draws the enlarged diagram's dialog.
func (u *ui) diagramOverlay(gtx C, v *diagramView, graph []mib.GraphNode, module string, rootImports []string, rootStatus string) {
	b := v.big
	if b == nil {
		return
	}
	th, tr := u.th, u.tr
	th.Dialog(&v.dlg, tr.T("mibLibrary.diagram.title", "module", module)).WithIcon("workflow").Wide(1600).Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &b.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
					return u.diagramPane(gtx, b, graph, true, module, rootImports, rootStatus, true)
				})
			})
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&b.close, kit.Secondary, tr.T("common.close")).Layout),
			)
		})
}

// diagramCanvas is .canvas: the drawing in a frame at most 560 dp tall
// unless enlarged, scrolled either way when it does not fit, centred
// across when it is narrower.
func (u *ui) diagramCanvas(gtx C, v *diagramView, d diagram, enlarged bool) D {
	c := u.th.C
	v.scroll.Axis, v.down.Axis = layout.Horizontal, layout.Vertical
	size := image.Pt(gtx.Dp(dpOf(d.Width)), gtx.Dp(dpOf(d.Height)))
	h := size.Y
	if size.X > gtx.Constraints.Max.X {
		h += gtx.Dp(12) // the sideways scrollbar's room
	}
	if !enlarged {
		h = min(h, gtx.Dp(560))
	}
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, h)
	gtx.Constraints.Max.Y = h
	// A sideways list offers its item an unbounded width: the width seen is
	// the frame's.
	w := max(size.X, gtx.Constraints.Max.X)
	m := op.Record(gtx.Ops)
	dims := material.List(u.th.Material(), &v.down).Layout(gtx, 1, func(gtx C, _ int) D {
		return material.List(u.th.Material(), &v.scroll).Layout(gtx, 1, func(gtx C, _ int) D {
			gtx.Constraints.Min.Y = 0
			return layout.N.Layout(withWidth(gtx, w), func(gtx C) D {
				return u.diagramDrawing(gtx, v, d, size)
			})
		})
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Bg, r, gtx.Dp(6))
	st := clip.UniformRRect(r, gtx.Dp(6)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
	kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	return dims
}

func withWidth(gtx C, w int) C {
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
	return gtx
}

func dpOf(x float64) unit.Dp { return unit.Dp(x) }

// diagramDrawing draws the arrows, then the boxes over them.
func (u *ui) diagramDrawing(gtx C, v *diagramView, d diagram, size image.Point) D {
	c := u.th.C
	scale := gtx.Metric.PxPerDp
	at := func(p diagPt) f32.Point { return f32.Pt(float32(p.X)*scale, float32(p.Y)*scale) }
	litNodes, litEdges := diagNeighbourhood(d, v.hovered)
	hovering := v.hovered != ""

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	for i, e := range d.Edges {
		lit := litEdges[i]
		if e.Implied && !lit {
			continue
		}
		col, width := fade(c.Muted, 0.55), float32(1.3)
		switch {
		case e.Back:
			col = fade(c.Bad, 0.9)
		case lit:
			col, width = c.Accent, 2
		}
		if hovering && !lit {
			col = fade(col, 0.12/0.55)
		}
		drawArrow(gtx, e.segs, at, col, width*scale, e.Back)
	}

	for _, n := range d.Nodes {
		r := image.Rect(int(float32(n.X)*scale), int(float32(n.Y)*scale), int(float32(n.X+n.W)*scale), int(float32(n.Y+n.H)*scale))
		stack := op.Offset(r.Min).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(r.Size())
		if n.More > 0 {
			layout.Center.Layout(g, u.th.Label(11, c.Muted, u.tr.T("mibLibrary.diagram.more", "count", n.More)).Layout)
			stack.Pop()
			continue
		}
		dim := hovering && !litNodes[n.ID]
		click := clickOf(v.boxes, n.ID)
		click.Layout(g, func(gtx C) D {
			u.diagramBox(gtx, n, click.Hovered(), dim)
			pointer.CursorPointer.Add(gtx.Ops)
			return D{Size: gtx.Constraints.Max}
		})
		stack.Pop()
	}

	// What the pointer rests on lights its arrows from the next frame.
	hovered := ""
	for _, n := range d.Nodes {
		if b := v.boxes[n.ID]; b != nil && n.More == 0 && b.Hovered() {
			hovered = n.ID
		}
	}
	if hovered != v.hovered {
		v.hovered = hovered
		gtx.Execute(op.InvalidateCmd{})
	}
	return D{Size: size}
}

// diagramBox is one module's box, drawn by its status.
func (u *ui) diagramBox(gtx C, n diagNode, hover, dim bool) {
	c := u.th.C
	size := gtx.Constraints.Max
	r := image.Rectangle{Max: size}
	radius := gtx.Dp(6)
	fill, edge, dot, ink := c.Card, c.Border, c.Muted, c.Text
	edgeW, dashed := float32(1.2), false
	switch n.Status {
	case diagLoaded:
		dot = c.Good
	case diagOff:
		dashed, ink = true, c.Muted
	case diagMissing:
		fill, edge, dot, dashed = kit.Mix(c.Warn, c.Card, 0.12), c.Warn, c.Warn, true
	case diagBuiltIn:
		ink, dot = c.Muted, kit.Mix(c.Muted, c.Card, 0.5)
	case diagIndex:
		edge, dot, dashed = c.Accent, c.Accent, true
	}
	if n.Root {
		fill, edge, edgeW, dashed = kit.Mix(c.Accent, c.Card, 0.2), c.Accent, 2, false
	}
	if hover {
		edge, edgeW, dashed = c.Accent, 2, false
	}
	alpha := 1.0
	if dim {
		alpha = 0.35
	}
	kit.Fill(gtx, fade(fill, alpha), r, radius)
	px := edgeW * gtx.Metric.PxPerDp
	if dashed {
		dashedRect(gtx, r, radius, fade(edge, alpha), px, 4*gtx.Metric.PxPerDp, 3*gtx.Metric.PxPerDp)
	} else {
		kit.Outline(gtx, fade(edge, alpha), r, radius, max(1, int(px+0.5)))
	}
	cx, cy, rad := gtx.Dp(13), size.Y/2, gtx.Dp(4)
	paint.FillShape(gtx.Ops, fade(dot, alpha), clip.Ellipse{Min: image.Pt(cx-rad, cy-rad), Max: image.Pt(cx+rad, cy+rad)}.Op(gtx.Ops))
	l := u.th.Code(11, fade(ink, alpha), n.Label)
	if n.Root {
		l = l.Bold()
	}
	g := gtx
	g.Constraints = layout.Exact(image.Pt(max(0, size.X-gtx.Dp(30)), size.Y))
	stack := op.Offset(image.Pt(gtx.Dp(24), 0)).Push(gtx.Ops)
	// West keeps the height it is given as the label's minimum: without
	// this the text sits at the top of the box.
	layout.W.Layout(g, func(gtx C) D {
		gtx.Constraints.Min.Y = 0
		return l.Layout(gtx)
	})
	stack.Pop()
}

// diagramLegend is the legend: what each look means.
func (u *ui) diagramLegend(gtx C, indexed, cycles bool) D {
	th, tr := u.th, u.tr
	c := th.C
	item := func(swatch func(gtx C) D, label string) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(swatch),
				layout.Rigid(layout.Spacer{Width: 5}.Layout),
				layout.Rigid(th.Label(11, c.Muted, label).Layout),
			)
		}
	}
	box := func(edge, fill color.NRGBA, dashed bool) func(gtx C) D {
		return func(gtx C) D {
			r := image.Rect(0, 0, gtx.Dp(14), gtx.Dp(10))
			kit.Fill(gtx, fill, r, gtx.Dp(3))
			w := 1.5 * gtx.Metric.PxPerDp
			if dashed {
				dashedRect(gtx, r, gtx.Dp(3), edge, w, 3*gtx.Metric.PxPerDp, 2*gtx.Metric.PxPerDp)
			} else {
				kit.Outline(gtx, edge, r, gtx.Dp(3), max(1, int(w+0.5)))
			}
			return D{Size: r.Max}
		}
	}
	stroke := func(col color.NRGBA, dashed bool) func(gtx C) D {
		return func(gtx C) D {
			w, h := gtx.Dp(18), gtx.Dp(10)
			a, b := f32.Pt(0, float32(h)/2), f32.Pt(float32(w), float32(h)/2)
			dash := float32(0)
			if dashed {
				dash = 4 * gtx.Metric.PxPerDp
			}
			strokeLine(gtx, []f32.Point{a, b}, col, 1.5*gtx.Metric.PxPerDp, dash, dash*0.75)
			return D{Size: image.Pt(w, h)}
		}
	}
	ws := []func(C) D{
		item(box(c.Good, c.Card, false), tr.T("mibLibrary.diagram.legend.loaded")),
		item(box(c.Muted, c.Card, true), tr.T("mibLibrary.diagram.legend.notloaded")),
		item(box(c.Warn, kit.Mix(c.Warn, c.Card, 0.12), true), tr.T("mibLibrary.diagram.legend.missing")),
		item(box(kit.Mix(c.Muted, c.Card, 0.5), c.Card, false), tr.T("mibLibrary.diagram.legend.builtin")),
	}
	if indexed {
		ws = append(ws, item(box(c.Accent, c.Card, true), tr.T(libStateKey+libIndex)))
	}
	if cycles {
		ws = append(ws, item(stroke(c.Bad, true), tr.T("mibLibrary.diagram.legend.cycle")))
	}
	ws = append(ws, item(stroke(c.Muted, false), tr.T("mibLibrary.diagram.legend.arrow")))
	return kit.Flow(gtx, 14, ws...)
}

// fade is a colour at a fraction of its opacity.
func fade(col color.NRGBA, f float64) color.NRGBA {
	col.A = uint8(math.Round(float64(col.A) * min(1, f)))
	return col
}

// drawArrow strokes an arrow's path, dashed when it closes a cycle, and puts
// its head at the end.
func drawArrow(gtx C, segs []diagSeg, at func(diagPt) f32.Point, col color.NRGBA, width float32, dashed bool) {
	if len(segs) < 2 {
		return
	}
	var pts []f32.Point
	var last, before f32.Point
	for _, s := range segs {
		switch s.op {
		case 'M', 'L':
			p := at(s.pts[0])
			before, last = last, p
			pts = append(pts, p)
		case 'C':
			p0 := last
			c1, c2, p3 := at(s.pts[0]), at(s.pts[1]), at(s.pts[2])
			for k := 1; k <= 16; k++ {
				t := float32(k) / 16
				mt := 1 - t
				p := p0.Mul(mt * mt * mt).Add(c1.Mul(3 * mt * mt * t)).Add(c2.Mul(3 * mt * t * t)).Add(p3.Mul(t * t * t))
				pts = append(pts, p)
			}
			before, last = c2, p3
			if before == last {
				before = c1
			}
		}
	}
	dash := float32(0)
	if dashed {
		dash = 5 * gtx.Metric.PxPerDp
	}
	strokeLine(gtx, pts, col, width, dash, dash*0.8)
	// The head: a triangle whose tip is the end, along the last tangent.
	dir := last.Sub(before)
	l := float32(math.Hypot(float64(dir.X), float64(dir.Y)))
	if l == 0 {
		return
	}
	dir = dir.Mul(1 / l)
	size := max(7*gtx.Metric.PxPerDp, width*4.5)
	back := last.Sub(dir.Mul(size))
	side := f32.Pt(-dir.Y, dir.X).Mul(size / 2)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(last)
	p.LineTo(back.Add(side))
	p.LineTo(back.Sub(side))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: p.End()}.Op())
}

// strokeLine strokes a polyline, in dashes when dash is not zero.
func strokeLine(gtx C, pts []f32.Point, col color.NRGBA, width, dash, gap float32) {
	if len(pts) < 2 {
		return
	}
	var p clip.Path
	p.Begin(gtx.Ops)
	if dash <= 0 {
		p.MoveTo(pts[0])
		for _, q := range pts[1:] {
			p.LineTo(q)
		}
	} else {
		on, left := true, dash
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			seg := b.Sub(a)
			n := float32(math.Hypot(float64(seg.X), float64(seg.Y)))
			if n == 0 {
				continue
			}
			unitV := seg.Mul(1 / n)
			done := float32(0)
			for done < n {
				step := min(left, n-done)
				if on {
					p.MoveTo(a.Add(unitV.Mul(done)))
					p.LineTo(a.Add(unitV.Mul(done + step)))
				}
				done += step
				left -= step
				if left <= 0 {
					on = !on
					left = gap
					if on {
						left = dash
					}
				}
			}
		}
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: width}.Op())
}

// dashedRect is a box's border in dashes, along its straight sides.
func dashedRect(gtx C, r image.Rectangle, radius int, col color.NRGBA, width, dash, gap float32) {
	x0, y0 := float32(r.Min.X)+width/2, float32(r.Min.Y)+width/2
	x1, y1 := float32(r.Max.X)-width/2, float32(r.Max.Y)-width/2
	rd := float32(radius) * 0.6
	for _, side := range [][2]f32.Point{
		{f32.Pt(x0+rd, y0), f32.Pt(x1-rd, y0)},
		{f32.Pt(x1, y0+rd), f32.Pt(x1, y1-rd)},
		{f32.Pt(x1-rd, y1), f32.Pt(x0+rd, y1)},
		{f32.Pt(x0, y1-rd), f32.Pt(x0, y0+rd)},
	} {
		strokeLine(gtx, side[:], col, width, dash, gap)
	}
}
