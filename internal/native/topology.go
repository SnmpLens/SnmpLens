package native

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// topoPage is TopologyMap.svelte: the devices to start from, how far to
// follow their neighbours, and the map drawn from what they say.
type topoPage struct {
	targets []string
	labels  map[string]string
	depth   kit.Select
	seeds   targetPick

	draw, cancel  widget.Clickable
	relayout, svg widget.Clickable
	drawing       bool

	graph *topology.Graph
	byID  map[string]*topology.Node
	// pos is where each device is drawn, in the drawing's units, laid out at
	// w × h: the canvas's size in dp when the map arrived or was laid out
	// again, one unit a dp as the webview's is one a pixel.
	pos  map[string]*topoPoint
	w, h float64
	// fresh asks for a layout at the canvas's size at its next frame.
	fresh    bool
	view     topoView
	selected string

	// What the last frame drew, which the pointer is read against: the
	// drawing's origin and pixels a unit in the canvas, and each label's
	// half width in units at scale 1.
	origin f32.Point
	fit    float32
	labelW map[string]float64
	drag   *topoDrag
	aside  int // the details' handler tag
	// sheet opens the sheet of the device whose details are shown, at.
	sheet   widget.Clickable
	sheetOf string
}

// topoView is the pan and the zoom: the drawing translated, then scaled.
type topoView struct{ x, y, scale float64 }

// topoDrag is a press held on the canvas: a pan from where it started, or a
// device moved, which is a click when it moved no more than two units.
type topoDrag struct {
	node  string
	from  topoPoint
	view  topoView
	at    topoPoint
	moved bool
}

// topoKindIcon is kindIcon: a device's kind as its icon.
func topoKindIcon(kind string) string {
	switch kind {
	case "switch":
		return "network"
	case "router":
		return "route"
	case "ap":
		return "wifi"
	case "phone":
		return "phone"
	case "host":
		return "server"
	}
	return "circle-dot"
}

// topoKindKey is topology.kind.<kind>, each key written out for keys_test.
func topoKindKey(kind string) string {
	switch kind {
	case "switch":
		return "topology.kind.switch"
	case "router":
		return "topology.kind.router"
	case "ap":
		return "topology.kind.ap"
	case "phone":
		return "topology.kind.phone"
	case "host":
		return "topology.kind.host"
	}
	return "topology.kind.unknown"
}

func (u *ui) topoUpdate(gtx C, book *app.TargetBook) {
	p := &u.network.topo
	p.targets, p.labels = enabledTargets(book)
	p.seeds.every = true
	p.seeds.update(gtx, p.targets, p.drawing)
	if p.draw.Clicked(gtx) && !p.drawing && len(p.seeds.list(p.targets)) > 0 {
		u.mapTopology()
	}
	if p.cancel.Clicked(gtx) && p.drawing {
		go u.app.TopologyCancel()
	}
	if p.sheet.Clicked(gtx) && p.sheetOf != "" {
		u.openSheet(p.sheetOf, "")
	}
	if p.relayout.Clicked(gtx) && p.graph != nil {
		p.fresh = true
	}
	if p.svg.Clicked(gtx) && p.graph != nil && p.pos != nil {
		u.saveExport(export{name: "network-map.svg", filter: svgFilter, data: []byte(p.svgOf(u.th.C, &u.anon))})
	}
}

// mapTopology is draw(): the devices chosen walked, their neighbours
// followed to the depth chosen.
func (u *ui) mapTopology() {
	p := &u.network.topo
	seeds, depth := p.seeds.list(p.targets), p.depth.Selected
	p.drawing, p.selected = true, ""
	u.m.clearNetProgress(func(n *netProgress) { n.topo = nil })
	go func() {
		g, err := u.app.MapTopology(seeds, depth)
		u.m.post(func() {
			p.drawing = false
			if err == nil {
				p.setGraph(&g)
			}
		})
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		}
	}()
}

func (p *topoPage) setGraph(g *topology.Graph) {
	p.graph, p.byID, p.pos, p.fresh, p.selected = g, map[string]*topology.Node{}, nil, true, ""
	for i := range g.Nodes {
		p.byID[g.Nodes[i].ID] = &g.Nodes[i]
	}
}

// label is a device's name as drawn, Host-N in Anonymous Mode.
func (p *topoPage) label(id string, a *anonymizer) string {
	if n := p.byID[id]; n != nil {
		return a.shownHost(n.Name)
	}
	return ""
}

// topoView is TopologyMap.svelte's .tool-section.
func (u *ui) topoView(gtx C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	if len(p.targets) == 0 {
		return th.Card(gtx, 28, func(gtx C) D {
			return layout.Center.Layout(gtx, th.Label(14, c.TextLight, tr.T("topology.noTargets")).Layout)
		})
	}
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	parts := []layout.FlexChild{layout.Rigid(u.topoSetup)}
	if g := p.graph; g != nil {
		parts = append(parts, gap, layout.Rigid(u.topoToolbar))
		for _, w := range g.Warnings {
			parts = append(parts, layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Rigid(u.note(w, true)))
		}
		if len(g.Nodes) == 0 {
			parts = append(parts, gap, layout.Rigid(func(gtx C) D {
				return th.Card(gtx, 28, func(gtx C) D {
					return layout.Center.Layout(gtx, th.Label(14, c.TextLight, tr.T("topology.nothing")).Layout)
				})
			}))
		} else {
			parts = append(parts, gap, layout.Flexed(1, u.topoCanvas),
				layout.Rigid(layout.Spacer{Height: 8}.Layout),
				layout.Rigid(th.Label(12, c.Muted, tr.T("topology.help")).Layout))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// topoSetup is .setup: the depth, Draw or Stop, and the devices to start
// from.
func (u *ui) topoSetup(gtx C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	action := func(gtx C) D {
		if !p.drawing {
			return th.Button(&p.draw, kit.Primary, tr.T("topology.draw")).WithIcon("network").
				Off(len(p.seeds.list(p.targets)) == 0).Layout(gtx)
		}
		text := tr.T("topology.walking")
		if pr := u.m.netProgressNow().topo; pr != nil {
			text = tr.T("topology.progress", "walked", pr.Walked, "pending", pr.Pending)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 14, c.Muted) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Label(13, c.Muted, text).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Button(&p.cancel, kit.Secondary, tr.T("topology.cancel")).WithIcon("square").Layout),
		)
	}
	depths := []string{tr.T("topology.depthNone"),
		tr.T("topology.depthHops", "count", 1), tr.T("topology.depthHops", "count", 2), tr.T("topology.depthHops", "count", 3)}
	return th.Card(gtx, 14, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return u.inline(gtx, tr.T("topology.depth"), func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return kit.Flow(gtx, 14, th.Select(&p.depth, depths...).Wide(240).Layout, action)
						}),
						layout.Rigid(func(gtx C) D {
							if p.depth.Selected == 0 {
								return D{}
							}
							return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, c.Muted, tr.T("topology.depthHint")).Wrapped(4).Layout)
						}),
					)
				})
			}),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Rigid(func(gtx C) D {
				return u.inlineTop(gtx, tr.T("topology.devices"), 3, func(gtx C) D {
					return u.targetPickView(gtx, &p.seeds, p.targets, p.labels)
				})
			}),
		)
	})
}

// topoToolbar is .toolbar: what was found, the legend, Lay out again and the
// SVG.
func (u *ui) topoToolbar(gtx C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	legend := func(mark func(gtx C) D, text string) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(mark), layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Label(13, c.Muted, text).Layout))
		}
	}
	ring := func(managed bool) func(gtx C) D {
		return func(gtx C) D {
			s := gtx.Dp(16)
			k := float32(gtx.Dp(1))
			topoRing(gtx, f32.Pt(float32(s)/2, float32(s)/2), 6*k, 1.5*k, managed, c, 2.5*k, 2*k)
			return D{Size: image.Pt(s, s)}
		}
	}
	line := func(gtx C) D {
		w, h := gtx.Dp(22), gtx.Dp(16)
		k := float32(gtx.Dp(1))
		topoLine(gtx, f32.Pt(k, float32(h)/2), f32.Pt(float32(w)-k, float32(h)/2), 2*k, c.Muted, 4*k, 3*k)
		return D{Size: image.Pt(w, h)}
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return kit.Flow(gtx, 18,
				th.Label(13, c.Text, tr.T("topology.summary", "nodes", len(p.graph.Nodes), "links", len(p.graph.Links))).Bold().Layout,
				legend(ring(true), tr.T("topology.managed")),
				legend(ring(false), tr.T("topology.heard")),
				legend(line, tr.T("topology.oneSided")),
			)
		}),
		layout.Rigid(th.Button(&p.relayout, kit.Tertiary, tr.T("topology.relayout")).WithIcon("refresh-cw").Smaller().Layout),
		layout.Rigid(layout.Spacer{Width: 10}.Layout),
		layout.Rigid(th.Button(&p.svg, kit.Tertiary, "SVG").WithIcon("download").Smaller().Layout),
	)
}

// topoCanvas is .canvas: the map, panned and zoomed by the pointer, its
// devices moved by it, and the one chosen described beside it.
func (u *ui) topoCanvas(gtx C) D {
	p := &u.network.topo
	th := u.th
	c := th.C
	size := gtx.Constraints.Max
	size.Y = max(size.Y, gtx.Dp(360))
	dp := float64(gtx.Metric.PxPerDp)
	if p.fresh || p.pos == nil {
		// relayout(): laid out at the size of the box, one unit a dp.
		p.w, p.h = float64(size.X)/dp, float64(size.Y)/dp
		p.pos = topoLayout(*p.graph, p.w, p.h)
		p.view, p.fresh, p.labelW = topoView{scale: 1}, false, map[string]float64{}
	}
	// The drawing in its box as an SVG's viewBox is: scaled to fit, centred.
	fit := float32(math.Min(float64(size.X)/p.w, float64(size.Y)/p.h))
	p.fit = fit
	p.origin = f32.Pt((float32(size.X)-float32(p.w)*fit)/2, (float32(size.Y)-float32(p.h)*fit)/2)
	u.topoPointer(gtx)

	r := image.Rectangle{Max: size}
	radius := gtx.Dp(6)
	func() {
		defer clip.UniformRRect(r, radius).Push(gtx.Ops).Pop()
		paint.Fill(gtx.Ops, c.Bg)
		u.topoDraw(gtx)
		event.Op(gtx.Ops, p)
		if p.drag != nil && p.drag.node == "" {
			pointer.CursorGrabbing.Add(gtx.Ops)
		} else {
			pointer.CursorGrab.Add(gtx.Ops)
		}
	}()
	kit.Outline(gtx, c.Border, r, radius, gtx.Dp(1))
	if n := p.byID[p.selected]; n != nil {
		inset := gtx.Dp(10)
		w := min(gtx.Dp(300), size.X-2*inset)
		off := op.Offset(image.Pt(size.X-inset-w, inset)).Push(gtx.Ops)
		dgtx := gtx
		dgtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, size.Y-2*inset)}
		u.topoDetails(dgtx, n)
		off.Pop()
	}
	return D{Size: size}
}

// unitAt is svgPoint: a position in the canvas in the drawing's units,
// before the pan and the zoom.
func (p *topoPage) unitAt(pos f32.Point) topoPoint {
	if p.fit <= 0 {
		return topoPoint{}
	}
	return topoPoint{float64((pos.X - p.origin.X) / p.fit), float64((pos.Y - p.origin.Y) / p.fit)}
}

// nodeAt is the device under a point of the drawing, its circle or its
// label: the one drawn last, which is on top.
func (p *topoPage) nodeAt(at topoPoint) string {
	s := p.view.scale
	for i := len(p.graph.Nodes) - 1; i >= 0; i-- {
		id := p.graph.Nodes[i].ID
		q := p.pos[id]
		if q == nil {
			continue
		}
		dx, dy := at.X-(p.view.x+q.X*s), at.Y-(p.view.y+q.Y*s)
		if math.Hypot(dx, dy) <= 18*s {
			return id
		}
		if math.Abs(dx) <= max(p.labelW[id], 18)*s && dy >= 18*s && dy <= 40*s {
			return id
		}
	}
	return ""
}

// topoPointer is onWheel, startPan, startNode, onMove and endDrag.
func (u *ui) topoPointer(gtx C) {
	p := &u.network.topo
	f := pointer.Filter{Target: p, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
		ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}
	for {
		ev, ok := gtx.Event(f)
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		at := p.unitAt(e.Position)
		switch e.Kind {
		case pointer.Scroll:
			if e.Scroll.Y == 0 {
				break
			}
			// A notch is about ten units and zooms by a tenth, as a wheel
			// event does in the webview; down zooms out. The point under
			// the pointer stays under it.
			steps := math.Max(-3, math.Min(3, float64(e.Scroll.Y)/10))
			scale := math.Min(4, math.Max(0.3, p.view.scale*math.Pow(1.1, -steps)))
			p.view = topoView{
				x:     at.X - (at.X-p.view.x)*scale/p.view.scale,
				y:     at.Y - (at.Y-p.view.y)*scale/p.view.scale,
				scale: scale,
			}
		case pointer.Press:
			if e.Buttons != pointer.ButtonPrimary {
				break
			}
			if id := p.nodeAt(at); id != "" {
				p.drag = &topoDrag{node: id, from: at, at: *p.pos[id]}
			} else {
				p.drag, p.selected = &topoDrag{from: at, view: p.view}, ""
			}
		case pointer.Drag:
			d := p.drag
			if d == nil {
				break
			}
			if d.node == "" {
				p.view.x, p.view.y = d.view.x+at.X-d.from.X, d.view.y+at.Y-d.from.Y
				break
			}
			dx, dy := (at.X-d.from.X)/p.view.scale, (at.Y-d.from.Y)/p.view.scale
			if math.Abs(dx)+math.Abs(dy) > 2 {
				d.moved = true
			}
			p.pos[d.node] = &topoPoint{d.at.X + dx, d.at.Y + dy}
		case pointer.Release:
			if d := p.drag; d != nil && d.node != "" && !d.moved {
				p.selected = d.node
			}
			p.drag = nil
		case pointer.Cancel:
			p.drag = nil
		}
	}
}

// topoDraw draws the links, then the devices over them.
func (u *ui) topoDraw(gtx C) {
	p := &u.network.topo
	th := u.th
	c := th.C
	s, fit := float32(p.view.scale), p.fit
	at := func(q *topoPoint) f32.Point {
		return f32.Pt(p.origin.X+fit*(float32(p.view.x)+float32(q.X)*s), p.origin.Y+fit*(float32(p.view.y)+float32(q.Y)*s))
	}
	unit := fit * s // pixels a unit of the drawing, zoomed
	for _, l := range p.graph.Links {
		a, b := p.pos[l.A], p.pos[l.B]
		if a == nil || b == nil {
			continue
		}
		dash, gap := float32(0), float32(0)
		if !l.Both {
			dash, gap = 5*unit, 4*unit
		}
		topoLine(gtx, at(a), at(b), 2*unit, c.Muted, dash, gap)
	}
	for _, n := range p.graph.Nodes {
		q := p.pos[n.ID]
		if q == nil {
			continue
		}
		o := at(q)
		width := 1.5 * unit
		if p.selected == n.ID {
			width = 3 * unit
		}
		topoRing(gtx, o, 18*unit, width, n.Managed, c, 3*unit, 3*unit)
		side := 18 * unit
		off := op.Offset(image.Pt(int(o.X-side/2), int(o.Y-side/2))).Push(gtx.Ops)
		icon.Layout(gtx, topoKindIcon(n.Kind), unit2dp(gtx, side), c.Text)
		off.Pop()

		// The label under it, on the background so that a line does not run
		// through it: the webview's paint-order stroke.
		lgtx := gtx
		lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
		m := op.Record(gtx.Ops)
		dims := th.Label(unit2sp(gtx, 12*unit), c.Text, u.anon.shownHost(n.Name)).Layout(lgtx)
		call := m.Stop()
		if unit > 0 {
			p.labelW[n.ID] = float64(float32(dims.Size.X) / 2 / unit)
		}
		top := int(o.Y+34*unit) - (dims.Size.Y - dims.Baseline)
		left := int(o.X) - dims.Size.X/2
		pad := int(math.Ceil(float64(1.5 * unit)))
		kit.Fill(gtx, color.NRGBA{R: c.Bg.R, G: c.Bg.G, B: c.Bg.B, A: 0xd8},
			image.Rect(left-pad, top, left+dims.Size.X+pad, top+dims.Size.Y), pad)
		off = op.Offset(image.Pt(left, top)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
	}
}

func unit2dp(gtx C, px float32) unit.Dp { return unit.Dp(px / gtx.Metric.PxPerDp) }
func unit2sp(gtx C, px float32) unit.Sp { return unit.Sp(px / gtx.Metric.PxPerSp) }

// topoLine strokes a line from a to b, dashed when dash is not zero.
func topoLine(gtx C, a, b f32.Point, width float32, col color.NRGBA, dash, gap float32) {
	var path clip.Path
	path.Begin(gtx.Ops)
	d := b.Sub(a)
	length := float32(math.Hypot(float64(d.X), float64(d.Y)))
	if dash <= 0 || length == 0 {
		path.MoveTo(a)
		path.LineTo(b)
	} else {
		u := d.Mul(1 / length)
		for t := float32(0); t < length; t += dash + gap {
			path.MoveTo(a.Add(u.Mul(t)))
			path.LineTo(a.Add(u.Mul(min(t+dash, length))))
		}
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: width}.Op())
}

// topoRing is a device's circle: filled with the card's colour, ringed in
// the accent when SnmpLens walked it, dashed in the muted colour when it was
// only heard of.
func topoRing(gtx C, o f32.Point, r, width float32, managed bool, c kit.Colours, dash, gap float32) {
	box := image.Rect(int(o.X-r), int(o.Y-r), int(math.Ceil(float64(o.X+r))), int(math.Ceil(float64(o.Y+r))))
	paint.FillShape(gtx.Ops, c.Card, clip.Ellipse(box).Op(gtx.Ops))
	var path clip.Path
	path.Begin(gtx.Ops)
	circumference := 2 * math.Pi * float64(r)
	if managed || dash <= 0 {
		const steps = 48
		for i := 0; i <= steps; i++ {
			a := 2 * math.Pi * float64(i) / steps
			pt := f32.Pt(o.X+r*float32(math.Cos(a)), o.Y+r*float32(math.Sin(a)))
			if i == 0 {
				path.MoveTo(pt)
			} else {
				path.LineTo(pt)
			}
		}
		path.Close()
	} else {
		n := int(circumference / float64(dash+gap))
		for i := 0; i < n; i++ {
			from := 2 * math.Pi * float64(i) / float64(n)
			span := 2 * math.Pi * float64(dash) / circumference
			for j := 0; j <= 3; j++ {
				a := from + span*float64(j)/3
				pt := f32.Pt(o.X+r*float32(math.Cos(a)), o.Y+r*float32(math.Sin(a)))
				if j == 0 {
					path.MoveTo(pt)
				} else {
					path.LineTo(pt)
				}
			}
		}
	}
	col := c.Muted
	if managed {
		col = c.Accent
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: width}.Op())
}

// topoDetails is .details: the device chosen, what it is, and its links.
func (u *ui) topoDetails(gtx C, n *topology.Node) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 12, Bottom: 12, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
		kind := tr.T(topoKindKey(n.Kind))
		seen := tr.T("topology.heard")
		if n.Managed {
			seen = tr.T("topology.managed")
		}
		rows := []layout.FlexChild{layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					s := gtx.Dp(30)
					kit.Outline(gtx, c.Border, image.Rectangle{Max: image.Pt(s, s)}, s/2, gtx.Dp(1))
					off := op.Offset(image.Pt((s-gtx.Dp(16))/2, (s-gtx.Dp(16))/2)).Push(gtx.Ops)
					icon.Layout(gtx, topoKindIcon(n.Kind), 16, c.Text)
					off.Pop()
					return D{Size: image.Pt(s, s)}
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(th.Label(14, c.Text, u.anon.shownHost(n.Name)).Bold().Wrapped(2).Layout),
						layout.Rigid(th.Label(12, c.Muted, kind+" · "+seen).Layout),
					)
				}),
			)
		})}
		gap := layout.Rigid(layout.Spacer{Height: 6}.Layout)
		if n.Address != "" {
			rows = append(rows, gap, layout.Rigid(th.Code(12, c.Text, u.anon.shownAddr(n.Address)).Layout))
		}
		if n.Vendor != "" {
			rows = append(rows, gap, layout.Rigid(th.Label(12, c.Text, u.anon.shownVendor(n.Vendor)).Bold().Layout))
		}
		if n.Descr != "" {
			rows = append(rows, gap, layout.Rigid(th.Label(12, c.Muted, u.anon.shownDescr(n.Descr)).Wrapped(6).Layout))
		}
		if p.sheetOf = n.Address; n.Address != "" {
			rows = append(rows, layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(th.Button(&p.sheet, kit.Tertiary, tr.T("native.sheet.open")).WithIcon(sheetIcon).Smaller().Layout))
		}
		links := topoLinksOf(p.graph, n.ID)
		if len(links) > 0 {
			rows = append(rows, layout.Rigid(layout.Spacer{Height: 10}.Layout), layout.Rigid(func(gtx C) D {
				kit.Fill(gtx, c.Border, image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Dp(1)), 0)
				return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))}
			}), layout.Rigid(layout.Spacer{Height: 8}.Layout))
		}
		for _, l := range links {
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(th.Code(12, c.Text, cmpOr(l.port, "?")).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "chevron-right", 12, c.Muted) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(th.Label(12, c.Text, p.label(l.other, &u.anon)).Layout),
								layout.Rigid(layout.Spacer{Width: 6}.Layout),
								layout.Rigid(th.Code(12, c.Muted, l.remotePort).Layout),
							)
						}),
					)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	defer clip.UniformRRect(r, gtx.Dp(6)).Push(gtx.Ops).Pop()
	// Its own handler, so that a press on it is not one on the map beneath.
	event.Op(gtx.Ops, &p.aside)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &p.aside, Kinds: pointer.Press | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}); !ok {
			break
		}
	}
	paint.Fill(gtx.Ops, c.Card)
	call.Add(gtx.Ops)
	kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	return dims
}

// svgFilter is the dialog's filter for the map.
var svgFilter = app.FileFilter{DisplayName: "SVG", Pattern: "*.svg"}

// svgOf is the map as an SVG file: what the canvas shows, panned and zoomed
// as it is, in the colours of the theme it is shown in, written out rather
// than left to a stylesheet the file does not carry.
//
// In Anonymous Mode the names are masked, as the webview's export is the
// drawing it shows.
func (p *topoPage) svgOf(c kit.Colours, anon *anonymizer) string {
	hex := func(col color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B) }
	num := func(f float64) string { return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64) }
	esc := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %s %s" width="%s" height="%s" font-family="sans-serif">`+"\n",
		num(p.w), num(p.h), num(p.w), num(p.h))
	fmt.Fprintf(&b, `<rect width="100%%" height="100%%" fill="%s"/>`+"\n", hex(c.Bg))
	fmt.Fprintf(&b, `<g transform="translate(%s %s) scale(%s)">`+"\n", num(p.view.x), num(p.view.y), num(p.view.scale))
	for _, l := range p.graph.Links {
		a, z := p.pos[l.A], p.pos[l.B]
		if a == nil || z == nil {
			continue
		}
		dash := ""
		if !l.Both {
			dash = ` stroke-dasharray="5 4"`
		}
		title := strings.TrimSpace(p.label(l.A, anon)+" "+l.APort) + " — " + strings.TrimSpace(p.label(l.B, anon)+" "+l.BPort) +
			" (" + strings.ToUpper(l.Protocol) + ")"
		fmt.Fprintf(&b, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="2"%s><title>%s</title></line>`+"\n",
			num(a.X), num(a.Y), num(z.X), num(z.Y), hex(c.Muted), dash, esc(title))
	}
	for _, n := range p.graph.Nodes {
		q := p.pos[n.ID]
		if q == nil {
			continue
		}
		ring, dash, width := hex(c.Muted), ` stroke-dasharray="3 3"`, "1.5"
		if n.Managed {
			ring, dash = hex(c.Accent), ""
		}
		if p.selected == n.ID {
			width = "3"
		}
		glyph, _ := icon.SVG(topoKindIcon(n.Kind))
		fmt.Fprintf(&b, `<g transform="translate(%s %s)">`, num(q.X), num(q.Y))
		fmt.Fprintf(&b, `<circle r="18" fill="%s" stroke="%s" stroke-width="%s"%s/>`, hex(c.Card), ring, width, dash)
		fmt.Fprintf(&b, `<svg x="-9" y="-9" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="%s" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">%s</svg>`,
			hex(c.Text), glyph)
		fmt.Fprintf(&b, `<text y="34" font-size="12" text-anchor="middle" fill="%s" stroke="%s" stroke-width="3" paint-order="stroke">%s</text></g>`+"\n",
			hex(c.Text), hex(c.Bg), esc(anon.shownHost(n.Name)))
	}
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}
