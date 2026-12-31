package native

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"slices"
	"strings"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// What the layers say of a device is written over it, in a word or two: that it is
// the root of the spanning tree, what it does for the others.

// mapBadge is one of these.
type mapBadge struct {
	text string
	col  color.NRGBA
}

// badgesOf are those of a device, of the layers that are on.
func (u *ui) badgesOf(n *topology.Node) []mapBadge {
	return slices.Concat(u.maintenanceBadge(n), u.startBadge(n), u.treeBadges(n), u.routingBadges(n), u.serviceBadges(n), u.machineBadges(n))
}

// drawBadges writes them over the devices, those of the switches and the routers
// first: one there is no room for is in the details alone.
func (u *ui) drawBadges(gtx C, at func(topoPoint) f32.Point, unit float32, shown func(string) float64, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	if m := p.shown(); len(m.Layers) == 0 && len(m.From) == 0 && len(u.maint.until) == 0 {
		return taken
	}
	size := min(max(10*unit, float32(gtx.Sp(10))), float32(gtx.Sp(14)))
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	for _, core := range []bool{true, false} {
		for i := range p.graph.Nodes {
			n := &p.graph.Nodes[i]
			if p.core[n.ID] != core || p.pos[n.ID] == nil {
				continue
			}
			badges := u.badgesOf(n)
			if len(badges) == 0 {
				continue
			}
			k := shown(n.ID)
			o, r := at(p.motion.at(n.ID, gtx.Now)), p.drawnRadius(n.ID, unit)
			if !image.Pt(int(o.X), int(o.Y)).In(image.Rectangle{Max: gtx.Constraints.Max}) {
				continue
			}
			type pill struct {
				call op.CallOp
				size image.Point
			}
			var pills []pill
			gap, wide, high := int(3*unit), 0, 0
			for _, b := range badges {
				m := op.Record(gtx.Ops)
				dims := u.th.Label(unit2sp(gtx, size), faded(c.Text, k), b.text).Bold().Layout(lgtx)
				pills = append(pills, pill{m.Stop(), dims.Size})
				wide += dims.Size.X + int(size*0.8) + gap
				high = max(high, dims.Size.Y+int(size*0.2))
			}
			// Over the device, or beside it where a name is over it.
			wide -= gap
			away := int(r + 4*unit)
			var row image.Rectangle
			for _, by := range []image.Point{{X: -wide / 2, Y: -away - high}, {X: away, Y: -high / 2}, {X: -away - wide, Y: -high / 2}} {
				if row = image.Rect(0, 0, wide, high).Add(image.Pt(int(o.X), int(o.Y)).Add(by)); !slices.ContainsFunc(taken, row.Overlaps) {
					break
				}
				row = image.Rectangle{}
			}
			if row.Empty() {
				continue
			}
			taken = append(taken, row)
			x := row.Min.X
			for j, l := range pills {
				box := image.Rect(x, row.Min.Y, x+l.size.X+int(size*0.8), row.Max.Y)
				kit.Fill(gtx, faded(c.Card, k), box, high/2)
				kit.Outline(gtx, faded(badges[j].col, k), box, high/2, max(gtx.Dp(1), 1))
				off := op.Offset(box.Min.Add(image.Pt((box.Dx()-l.size.X)/2, (high-l.size.Y)/2))).Push(gtx.Ops)
				l.call.Add(gtx.Ops)
				off.Pop()
				x = box.Max.X + gap
			}
		}
	}
	return taken
}

// svgBadges are those of a device in an SVG file, r being its radius.
func (u *ui) svgBadges(b *strings.Builder, n *topology.Node, r float64) {
	badges := u.badgesOf(n)
	if len(badges) == 0 {
		return
	}
	var words []string
	for _, g := range badges {
		words = append(words, g.text)
	}
	col, bg := badges[0].col, u.th.C.Bg
	fmt.Fprintf(b, `<text y="%.1f" font-size="10" font-weight="bold" text-anchor="middle" fill="#%02x%02x%02x" stroke="#%02x%02x%02x" stroke-width="3" paint-order="stroke">%s</text>`,
		-r-7, col.R, col.G, col.B, bg.R, bg.G, bg.B, html.EscapeString(strings.Join(words, " · ")))
}
