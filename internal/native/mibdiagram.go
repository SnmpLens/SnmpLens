package native

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"SnmpLens/pkg/mib"
)

// The dependency diagram of the MIB Library, laid out as
// utils/mibDiagram.js lays it out (miblibrary/DependencyDiagram.svelte): one
// module, the modules importing it above, and what it imports in layers
// below, an arrow per IMPORTS. A layered drawing in the manner of
// Sugiyama's: every module in the layer of the longest chain leading to it,
// an arrow crossing layers routed through a point in each, the layers
// ordered by barycentre and placed so that arrows run straight.
//
// Held to the JavaScript by testdata/mibdiagram.json, which both tests read:
// the same boxes at the same places and the same curves, to the tenth of a
// pixel the SVG writes.

// The geometry, in pixels at one pixel per dp. A box's width follows its
// label.
const (
	diagH       = 28.0
	diagRowGap  = 46.0
	diagGap     = 14.0
	diagPad     = 16.0
	diagChar    = 6.7
	diagInset   = 34.0
	diagMinW    = 84.0
	diagMaxW    = 250.0
	diagMoreW   = 110.0
	diagDummyW  = 6.0
	diagLoop    = 56.0
	diagChars   = 32
	diagIndex   = "index"
	diagMoreID  = "+more"
	diagLoaded  = "loaded"
	diagOff     = "notloaded"
	diagMissing = "missing"
	diagBuiltIn = "builtin"
)

// diagOptions are diagramOf's: rootImports stands for the module's imports
// when the graph does not know it, rootStatus for its state (diagIndex);
// zero bounds are the webview's defaults.
type diagOptions struct {
	rootImports  []string
	rootStatus   string
	maxImporters int
	maxNodes     int
	maxDepth     int
	every        bool
}

type diagNode struct {
	ID     string  `json:"id"`
	Module string  `json:"module"`
	Label  string  `json:"label"`
	Status string  `json:"status"`
	Root   bool    `json:"root"`
	More   int     `json:"more"`
	Layer  int     `json:"layer"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
}

// diagSeg is one step of an arrow's path: a move, a line or a cubic curve,
// whose last point is where it ends.
type diagSeg struct {
	op  byte
	pts []diagPt
}

type diagPt struct{ X, Y float64 }

type diagEdge struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Back    bool   `json:"back"`
	Implied bool   `json:"implied"`
	segs    []diagSeg
}

type diagram struct {
	Nodes     []diagNode `json:"nodes"`
	Edges     []diagEdge `json:"edges"`
	Width     float64    `json:"width"`
	Height    float64    `json:"height"`
	Needs     int        `json:"needs"`
	Importers int        `json:"importers"`
	More      int        `json:"more"`
	Hidden    int        `json:"hidden"`
	Implied   int        `json:"implied"`
}

// diagLabel is a module's name as its box shows it, cut with an ellipsis.
func diagLabel(module string) string {
	if utf8.RuneCountInString(module) <= diagChars {
		return module
	}
	return string([]rune(module)[:diagChars-1]) + "…"
}

// diagWidth is the width of a box showing this label: a dot, the text, a
// margin.
func diagWidth(label string) float64 {
	w := jsRound(diagInset + float64(utf8.RuneCountInString(label))*diagChar)
	return min(diagMaxW, max(diagMinW, w))
}

// jsRound is Math.round: half up, towards positive infinity.
func jsRound(x float64) float64 { return math.Floor(x + 0.5) }

// diagStatus is mibGraph.js's statusOf.
func diagStatus(n *mib.GraphNode) string {
	switch {
	case n == nil:
		return diagMissing
	case !n.Present && n.BuiltIn:
		return diagBuiltIn
	case !n.Present:
		return diagMissing
	case n.Loaded:
		return diagLoaded
	}
	return diagOff
}

func diagUnique(list []string, not string) []string {
	out := []string{}
	for _, s := range list {
		if s != "" && s != not && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func diagMean(xs []float64) float64 {
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

type diagRouted struct {
	from, to  string
	chain     []string
	outX, inX float64
}

// diagramOf is mibDiagram.js's diagramOf: what the module imports followed
// breadth first within the bounds, what imports it as one layer above (the
// first maxImporters by name and a box for the rest), an import another path
// reaches drawn only when asked (implied), and one closing a cycle the arrow
// going back up.
func diagramOf(graph []mib.GraphNode, root string, o diagOptions) diagram {
	if o.maxImporters == 0 {
		o.maxImporters = 8
	}
	if o.maxNodes == 0 {
		o.maxNodes = 60
	}
	if o.maxDepth == 0 {
		o.maxDepth = 8
	}
	byModule := map[string]*mib.GraphNode{}
	for i := range graph {
		if graph[i].Module != "" {
			byModule[graph[i].Module] = &graph[i]
		}
	}
	if root == "" {
		return diagram{Nodes: []diagNode{}, Edges: []diagEdge{}}
	}
	importsOf := func(m string) []string {
		if n := byModule[m]; n != nil {
			return diagUnique(n.Imports, m)
		}
		if m == root {
			return diagUnique(o.rootImports, m)
		}
		return nil
	}

	// What it needs, breadth first: the bounds cut at the shallowest place.
	discovered := []string{root}
	depth := map[string]int{root: 0}
	for i := 0; i < len(discovered); i++ {
		m := discovered[i]
		if depth[m] >= o.maxDepth {
			continue
		}
		for _, dep := range importsOf(m) {
			if _, ok := depth[dep]; ok || len(discovered) >= o.maxNodes {
				continue
			}
			depth[dep] = depth[m] + 1
			discovered = append(discovered, dep)
		}
	}
	drawn := map[string]bool{}
	for _, m := range discovered {
		drawn[m] = true
	}
	hidden := map[string]bool{}
	for _, m := range discovered {
		for _, dep := range importsOf(m) {
			if !drawn[dep] {
				hidden[dep] = true
			}
		}
	}

	// Depth first over what is drawn: an arrow to a module still on the path
	// closes a cycle; the finish order is a topological order of the rest.
	kids := map[string][]string{}
	var back [][2]string
	var finished []string
	state := map[string]int{}
	var visit func(m string)
	visit = func(m string) {
		state[m] = 1
		list := []string{}
		for _, dep := range importsOf(m) {
			if !drawn[dep] {
				continue
			}
			if state[dep] == 1 {
				back = append(back, [2]string{m, dep})
				continue
			}
			list = append(list, dep)
			if state[dep] == 0 {
				visit(dep)
			}
		}
		kids[m] = list
		state[m] = 2
		finished = append(finished, m)
	}
	visit(root)

	// The layer of the longest chain from the module: every arrow goes down.
	layer := map[string]int{root: 0}
	for i := len(finished) - 1; i >= 0; i-- {
		m := finished[i]
		for _, c := range kids[m] {
			layer[c] = max(layer[c], layer[m]+1)
		}
	}

	// Which imports another path already reaches.
	reach := map[string]map[string]bool{}
	for _, m := range finished {
		r := map[string]bool{}
		for _, c := range kids[m] {
			r[c] = true
			for x := range reach[c] {
				r[x] = true
			}
		}
		reach[m] = r
	}
	type forwardArc struct {
		from, to string
		implied  bool
	}
	var forward []forwardArc
	for _, m := range discovered {
		list := kids[m]
		for _, dep := range list {
			implied := false
			for _, c := range list {
				if c != dep && reach[c][dep] {
					implied = true
					break
				}
			}
			forward = append(forward, forwardArc{m, dep, implied && !o.every})
		}
	}

	// The importers, one layer above; those already below (a cycle through
	// the module) are drawn there.
	var all []string
	if n := byModule[root]; n != nil {
		for _, m := range diagUnique(n.ImportedBy, "") {
			if !drawn[m] {
				all = append(all, m)
			}
		}
	}
	sort.Strings(all)
	importers := all[:min(len(all), o.maxImporters)]
	more := len(all) - len(importers)

	// The boxes, and a point in each layer an arrow crosses.
	layers := map[int][]string{}
	width := map[string]float64{}
	place := func(id string, l int, w float64) {
		layers[l] = append(layers[l], id)
		layer[id] = l
		width[id] = w
	}
	for _, m := range importers {
		place(m, -1, diagWidth(diagLabel(m)))
	}
	if more > 0 {
		place(diagMoreID, -1, diagMoreW)
	}
	for _, m := range discovered {
		place(m, layer[m], diagWidth(diagLabel(m)))
	}

	var routed []*diagRouted
	for _, m := range importers {
		routed = append(routed, &diagRouted{from: m, to: root})
	}
	for _, e := range forward {
		if !e.implied {
			routed = append(routed, &diagRouted{from: e.from, to: e.to})
		}
	}
	ups := map[string][]string{}
	downs := map[string][]string{}
	for k, e := range routed {
		e.chain = []string{e.from}
		for l := layer[e.from] + 1; l < layer[e.to]; l++ {
			id := fmt.Sprintf("~%d~%d", k, l)
			place(id, l, diagDummyW)
			e.chain = append(e.chain, id)
		}
		e.chain = append(e.chain, e.to)
		for i := 1; i < len(e.chain); i++ {
			downs[e.chain[i-1]] = append(downs[e.chain[i-1]], e.chain[i])
			ups[e.chain[i]] = append(ups[e.chain[i]], e.chain[i-1])
		}
	}

	// The order within each layer: each box near the boxes its arrows come
	// from, then near those they go to, a few times over.
	var keys []int
	for l := range layers {
		keys = append(keys, l)
	}
	sort.Ints(keys)
	pos := map[string]float64{}
	index := func(l int) {
		ids := layers[l]
		for i, id := range ids {
			pos[id] = float64(i) - float64(len(ids)-1)/2
		}
	}
	for _, l := range keys {
		index(l)
	}
	reorder := func(l int, neighbours map[string][]string) {
		if l < 0 {
			return
		}
		type keyed struct {
			id string
			k  float64
		}
		var list []keyed
		for _, id := range layers[l] {
			k := pos[id]
			if ns := neighbours[id]; len(ns) > 0 {
				ps := make([]float64, len(ns))
				for i, n := range ns {
					ps[i] = pos[n]
				}
				k = diagMean(ps)
			}
			list = append(list, keyed{id, k})
		}
		sort.SliceStable(list, func(a, b int) bool { return list[a].k < list[b].k })
		ids := make([]string, len(list))
		for i, x := range list {
			ids[i] = x.id
		}
		layers[l] = ids
		index(l)
	}
	reversed := slices.Clone(keys)
	slices.Reverse(reversed)
	for range 4 {
		for _, l := range keys[1:] {
			reorder(l, ups)
		}
		for _, l := range reversed[1:] {
			reorder(l, downs)
		}
	}
	for _, l := range keys[1:] {
		reorder(l, ups)
	}

	// The places: each box over the mean of its neighbours, the order kept and
	// the gaps respected — pushed right in one pass, left in another, and the
	// two averaged.
	left := map[string]float64{}
	for _, l := range keys {
		x := 0.0
		for _, id := range layers[l] {
			left[id] = x
			x += width[id] + diagGap
		}
		shift := -(x - diagGap) / 2
		for _, id := range layers[l] {
			left[id] = left[id] + shift
		}
	}
	centre := func(id string) float64 { return left[id] + width[id]/2 }
	for pass := range 10 {
		down := pass%2 == 0
		order, ns := keys, ups
		if !down {
			order, ns = reversed, downs
		}
		for _, l := range order {
			ids := layers[l]
			want := make([]float64, len(ids))
			for i, id := range ids {
				c := centre(id)
				if list := ns[id]; len(list) > 0 {
					cs := make([]float64, len(list))
					for j, n := range list {
						cs[j] = centre(n)
					}
					c = diagMean(cs)
				}
				want[i] = c - width[id]/2
			}
			a := make([]float64, len(ids))
			for i := range ids {
				a[i] = want[i]
				if i > 0 {
					a[i] = max(want[i], a[i-1]+width[ids[i-1]]+diagGap)
				}
			}
			b := make([]float64, len(ids))
			for i := len(ids) - 1; i >= 0; i-- {
				b[i] = want[i]
				if i < len(ids)-1 {
					b[i] = min(want[i], b[i+1]-diagGap-width[ids[i]])
				}
			}
			for i, id := range ids {
				left[id] = (a[i] + b[i]) / 2
			}
		}
	}
	minLeft := math.Inf(1)
	for _, x := range left {
		minLeft = min(minLeft, x)
	}
	for id, x := range left {
		left[id] = x - minLeft + diagPad
	}
	top := func(id string) float64 {
		return diagPad + float64(slices.Index(keys, layer[id]))*(diagH+diagRowGap)
	}

	d := diagram{Nodes: []diagNode{}, Edges: []diagEdge{}}
	for _, l := range keys {
		for _, id := range layers[l] {
			if strings.HasPrefix(id, "~") {
				continue
			}
			n := diagNode{ID: id, Layer: l, X: left[id], Y: top(id), W: width[id], H: diagH, Root: id == root}
			if id == diagMoreID {
				n.More = more
			} else {
				n.Module, n.Label = id, diagLabel(id)
				switch {
				case id == root && o.rootStatus != "":
					n.Status = o.rootStatus
				default:
					n.Status = diagStatus(byModule[id])
				}
			}
			d.Nodes = append(d.Nodes, n)
		}
	}

	// The arrows: those leaving one box spread along its bottom in the order
	// of where they go, those reaching one along its top in the order they
	// come from.
	type port struct {
		e *diagRouted
		x float64
	}
	outs := map[string][]port{}
	ins := map[string][]port{}
	var outOrder, inOrder []string
	for _, e := range routed {
		next, prev := e.chain[1], e.chain[len(e.chain)-2]
		if _, ok := outs[e.from]; !ok {
			outOrder = append(outOrder, e.from)
		}
		outs[e.from] = append(outs[e.from], port{e, centre(next)})
		if _, ok := ins[e.to]; !ok {
			inOrder = append(inOrder, e.to)
		}
		ins[e.to] = append(ins[e.to], port{e, centre(prev)})
	}
	spread := func(order []string, list map[string][]port, set func(*diagRouted, float64)) {
		for _, id := range order {
			arrows := list[id]
			sort.SliceStable(arrows, func(a, b int) bool { return arrows[a].x < arrows[b].x })
			for i, p := range arrows {
				set(p.e, left[id]+(width[id]*float64(i+1))/float64(len(arrows)+1))
			}
		}
	}
	spread(outOrder, outs, func(e *diagRouted, x float64) { e.outX = x })
	spread(inOrder, ins, func(e *diagRouted, x float64) { e.inX = x })

	for _, e := range routed {
		points := []diagPt{{e.outX, top(e.from) + diagH}}
		for _, id := range e.chain[1 : len(e.chain)-1] {
			points = append(points, diagPt{centre(id), top(id)}, diagPt{centre(id), top(id) + diagH})
		}
		points = append(points, diagPt{e.inX, top(e.to)})
		d.Edges = append(d.Edges, diagEdge{From: e.from, To: e.to, segs: diagRoute(points)})
	}
	for _, e := range forward {
		if e.implied {
			points := []diagPt{{centre(e.from), top(e.from) + diagH}, {centre(e.to), top(e.to)}}
			d.Edges = append(d.Edges, diagEdge{From: e.from, To: e.to, Implied: true, segs: diagRoute(points)})
		}
	}
	loops := 0.0
	for _, e := range back {
		x1, y1 := left[e[0]]+width[e[0]], top(e[0])+diagH/2
		x2, y2 := left[e[1]]+width[e[1]], top(e[1])+diagH/2
		out := max(x1, x2) + diagLoop
		loops = max(loops, out)
		d.Edges = append(d.Edges, diagEdge{From: e[0], To: e[1], Back: true, segs: []diagSeg{
			{'M', []diagPt{{x1, y1}}},
			{'C', []diagPt{{out, y1}, {out, y2}, {x2, y2}}},
		}})
	}

	right := loops
	for id, x := range left {
		right = max(right, x+width[id])
	}
	d.Width = math.Ceil(right + diagPad)
	d.Height = diagPad*2 + float64(len(keys))*diagH + float64(len(keys)-1)*diagRowGap
	d.Needs = len(discovered) - 1
	d.Importers = len(all)
	d.More = more
	d.Hidden = len(hidden)
	for _, e := range d.Edges {
		if e.Implied {
			d.Implied++
		}
	}
	return d
}

// diagRoute is routePath: down from one box, straight through each layer an
// arrow crosses, and into the next box from above.
func diagRoute(points []diagPt) []diagSeg {
	if len(points) < 2 {
		return nil
	}
	segs := []diagSeg{{'M', []diagPt{points[0]}}}
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if i%2 == 0 {
			segs = append(segs, diagSeg{'L', []diagPt{b}})
			continue
		}
		dy := (b.Y - a.Y) / 2
		segs = append(segs, diagSeg{'C', []diagPt{{a.X, a.Y + dy}, {b.X, b.Y - dy}, b}})
	}
	return segs
}

// path is the arrow as the webview's SVG writes it, to the tenth of a pixel.
func (e diagEdge) path() string {
	num := func(x float64) string {
		return strconv.FormatFloat(jsRound(x*10)/10, 'f', -1, 64)
	}
	var b strings.Builder
	for i, s := range e.segs {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(s.op)
		for j, p := range s.pts {
			if j > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(num(p.X) + "," + num(p.Y))
		}
	}
	return b.String()
}

// diagNeighbourhood is neighbourhood: the arrows touching a module and the
// modules at their other ends, what a hover lights.
func diagNeighbourhood(d diagram, id string) (nodes map[string]bool, edges map[int]bool) {
	nodes, edges = map[string]bool{}, map[int]bool{}
	if id == "" {
		return
	}
	nodes[id] = true
	for i, e := range d.Edges {
		if e.From == id || e.To == id {
			edges[i] = true
			nodes[e.From] = true
			nodes[e.To] = true
		}
	}
	return
}
