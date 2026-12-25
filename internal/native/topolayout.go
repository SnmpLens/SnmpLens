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
	nodes := g.Nodes
	n := len(nodes)
	// A step compares every device with every other: past a few hundred, fewer
	// of them, or a thousand devices held the window for three seconds.
	iterations := 300
	if n > 300 {
		iterations = max(60, 300*300*300/(n*n))
	}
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
	// By place in a slice from here: a map of hundreds of devices reads each
	// of them hundreds of thousands of times.
	at := make([]*topoPoint, n)
	place := make(map[string]int, n)
	for i, node := range nodes {
		at[i], place[node.ID] = pos[node.ID], i
	}
	type pull struct{ a, b int }
	var links []pull
	for _, l := range g.Links {
		a, okA := place[l.A]
		b, okB := place[l.B]
		if okA && okB && l.A != l.B {
			links = append(links, pull{a, b})
		}
	}
	k := math.Sqrt((w*h)/float64(n)) * 0.75
	t := math.Min(w, h) / 8
	cool := t / float64(iterations+1)
	disp := make([]topoPoint, n)
	for it := 0; it < iterations; it++ {
		clear(disp)
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				a, b := at[i], at[j]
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
				disp[i].X += fx
				disp[i].Y += fy
				disp[j].X -= fx
				disp[j].Y -= fy
			}
		}
		for _, l := range links {
			a, b := at[l.a], at[l.b]
			dx, dy := a.X-b.X, a.Y-b.Y
			d := math.Max(topoHypot(dx, dy), 0.01)
			f := (d * d) / k
			fx, fy := float64((dx/d)*f), float64((dy/d)*f)
			disp[l.a].X -= fx
			disp[l.a].Y -= fy
			disp[l.b].X += fx
			disp[l.b].Y += fy
		}
		for i, p := range at {
			dp := &disp[i]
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
	link                              topology.Link
	i                                 int // its place among the map's
}

// topoLinksOf is linksOf: the links of one device, from its end.
func topoLinksOf(g *topology.Graph, id string) []topoLink {
	var out []topoLink
	for i, l := range g.Links {
		switch id {
		case l.A:
			out = append(out, topoLink{l.B, l.APort, l.BPort, l.Protocol, l, i})
		case l.B:
			out = append(out, topoLink{l.A, l.BPort, l.APort, l.Protocol, l, i})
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
