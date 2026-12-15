package native

import (
	"math"

	"SnmpLens/pkg/topology"
)

// topoPoint is where a device is drawn, in the drawing's own units.
type topoPoint struct{ X, Y float64 }

// topoLayout is topology.js's layout, operation for operation: a
// force-directed layout (Fruchterman and Reingold), linked devices pulled
// together and every pair pushed apart, with a pull towards the centre that
// keeps a device with no link on the page. It starts every device on a circle
// in the order Go gave them, so the same map is drawn the same way every
// time, inside width × height with a margin left for the labels.
//
// The two windows draw a map alike and not to the bit: Go's sine and cosine
// differ from V8's in the last bit for some angles, and three hundred steps
// carry that bit a few units across a large map (topolayout_test.go).
func topoLayout(g topology.Graph, width, height float64) map[string]*topoPoint {
	const iterations = 300
	nodes := g.Nodes
	n := len(nodes)
	pos := map[string]*topoPoint{}
	if n == 0 {
		return pos
	}
	const margin = 60.0
	w, h := width-2*margin, height-2*margin
	cx, cy := width/2, height/2
	if n == 1 {
		pos[nodes[0].ID] = &topoPoint{cx, cy}
		return pos
	}
	r := math.Min(w, h) / 2
	for i, node := range nodes {
		a := (2 * math.Pi * float64(i)) / float64(n)
		pos[node.ID] = &topoPoint{cx + float64(r*math.Cos(a)), cy + float64(r*math.Sin(a))}
	}
	var links []topology.Link
	for _, l := range g.Links {
		if pos[l.A] != nil && pos[l.B] != nil && l.A != l.B {
			links = append(links, l)
		}
	}
	k := math.Sqrt((w*h)/float64(n)) * 0.75
	t := math.Min(w, h) / 8
	cool := t / (iterations + 1)
	ids := make([]string, n)
	for i, node := range nodes {
		ids[i] = node.ID
	}
	for it := 0; it < iterations; it++ {
		disp := map[string]*topoPoint{}
		for _, id := range ids {
			disp[id] = &topoPoint{}
		}
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				a, b := pos[ids[i]], pos[ids[j]]
				dx, dy := a.X-b.X, a.Y-b.Y
				d := topoHypot(dx, dy)
				if d < 0.01 {
					// Two devices on one spot: parted along a direction their
					// places give.
					dx, dy = float64(i-j)*0.1, float64(j-i)*0.07
					d = topoHypot(dx, dy)
				}
				f := (k * k) / d
				fx, fy := float64((dx/d)*f), float64((dy/d)*f)
				disp[ids[i]].X += fx
				disp[ids[i]].Y += fy
				disp[ids[j]].X -= fx
				disp[ids[j]].Y -= fy
			}
		}
		for _, l := range links {
			a, b := pos[l.A], pos[l.B]
			dx, dy := a.X-b.X, a.Y-b.Y
			d := math.Max(topoHypot(dx, dy), 0.01)
			f := (d * d) / k
			fx, fy := float64((dx/d)*f), float64((dy/d)*f)
			disp[l.A].X -= fx
			disp[l.A].Y -= fy
			disp[l.B].X += fx
			disp[l.B].Y += fy
		}
		for _, id := range ids {
			p, dp := pos[id], disp[id]
			dp.X += (cx - p.X) * 0.02 * k / 10
			dp.Y += (cy - p.Y) * 0.02 * k / 10
			d := math.Max(topoHypot(dp.X, dp.Y), 0.01)
			step := math.Min(d, t)
			p.X = math.Min(width-margin, math.Max(margin, p.X+float64((dp.X/d)*step)))
			p.Y = math.Min(height-margin, math.Max(margin, p.Y+float64((dp.Y/d)*step)))
		}
		t = math.Max(t-cool, 0.5)
	}
	return pos
}

// topoLink is a link as seen from one of its ends: the other, and the ports.
type topoLink struct {
	other, port, remotePort, protocol string
}

// topoLinksOf is linksOf: the links of one device, from its end.
func topoLinksOf(g *topology.Graph, id string) []topoLink {
	var out []topoLink
	for _, l := range g.Links {
		switch id {
		case l.A:
			out = append(out, topoLink{l.B, l.APort, l.BPort, l.Protocol})
		case l.B:
			out = append(out, topoLink{l.A, l.BPort, l.APort, l.Protocol})
		}
	}
	return out
}

// topoHypot is math.Hypot as amd64 computes it, on every architecture. Go
// may fuse a product and a sum into one rounding (FMA), and does on arm64:
// the explicit conversions round each product, as JavaScript and amd64 do,
// and math.Hypot is assembly on amd64 and fused Go elsewhere. Over three
// hundred steps a last bit that differs moved a device of a small map by a
// whole unit on macOS.
func topoHypot(x, y float64) float64 {
	p, q := math.Abs(x), math.Abs(y)
	if p < q {
		p, q = q, p
	}
	if p == 0 {
		return 0
	}
	q /= p
	return p * math.Sqrt(1+float64(q*q))
}
