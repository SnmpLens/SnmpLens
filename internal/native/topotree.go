package native

import (
	"image/color"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// The spanning tree layer: the root is named, the links that lead to it are lit,
// and one that is closed is dashed, with a bar at the end that closes it.

// treeLook dresses a link in what it is of the tree, false for one that is of
// none.
func treeLook(k *lineLook, l *topology.Link, c kit.Colours) bool {
	if l.Branch == nil || l.Branch.ToRoot == "" {
		return false
	}
	k.col = c.Accent
	k.first, k.last = max(k.first, 2.4), max(k.last, 2.4)
	return true
}

// shut dresses a link nothing goes through, whatever else is said of it.
func (k *lineLook) shut(c kit.Colours) {
	k.strands, k.core = nil, color.NRGBA{}
	k.col, k.dash, k.gap = c.Muted, 6, 5
	k.first = min(max(k.first, 1.6), 2.6)
	k.last = k.first
}

// drawBars puts a bar across the links that are closed, at the end that closes
// them.
func (u *ui) drawBars(gtx C, at func(topoPoint) f32.Point, unit float32, shown func(string) float64) {
	p := &u.network.topo
	if !p.shown().layer(layers.Tree) {
		return
	}
	c := u.th.C
	lines, thick := topoLines{seen: layout.FPt(gtx.Constraints.Max)}, p.thick(unit)
	for i := range p.graph.Links {
		l := &p.graph.Links[i]
		b := l.Branch
		if b == nil || !b.ClosedAtA && !b.ClosedAtB || p.threaded[i] || p.pos[l.A] == nil || p.pos[l.B] == nil {
			continue
		}
		pa, pb := beside(p.motion.at(l.A, gtx.Now), p.motion.at(l.B, gtx.Now), p.lanes[i])
		for _, e := range []struct {
			closed   bool
			from, to f32.Point
			id       string
		}{{b.ClosedAtA, at(pa), at(pb), l.A}, {b.ClosedAtB, at(pb), at(pa), l.B}} {
			d := e.to.Sub(e.from)
			whole, away := length(d), p.drawnRadius(e.id, unit)+7*unit
			if !e.closed || whole < 2.5*away {
				continue
			}
			o := e.from.Add(d.Mul(away / whole))
			half := f32.Pt(-d.Y, d.X).Mul(6.5 * thick / whole)
			lines.add(o.Sub(half), o.Add(half), 2.6*thick, faded(c.TextLight, min(shown(l.A), shown(l.B), p.linkThere(*l))), 0, 0)
		}
	}
	lines.draw(gtx)
}

// treeOf is the tree of a root, nil when the map has none.
func (p *topoPage) treeOf(root string) *topology.Spanning {
	if i := slices.IndexFunc(p.trees, func(t topology.Spanning) bool { return t.Root == root }); i >= 0 {
		return &p.trees[i]
	}
	return nil
}

func (p *topoPage) spotTree(root string) *spotted {
	t := p.treeOf(root)
	if t == nil {
		return nil
	}
	on := &spotted{nodes: map[string]bool{}, links: map[string]bool{}}
	for _, id := range t.Nodes {
		on.nodes[id] = true
	}
	for i := range p.all.Links {
		if l := &p.all.Links[i]; on.nodes[l.A] && on.nodes[l.B] {
			on.links[linkKey(*l)] = true
		}
	}
	return on
}

// rootName is what the root of a tree is called: the device it is, or its address
// when it is not on the map.
func (u *ui) rootName(t *topology.Spanning) string {
	if t.At != "" {
		return u.network.topo.label(t.At, &u.anon)
	}
	return u.anon.shownText(t.Root)
}

// treeBadges says that a device is the root of a tree. One that is alone in its
// own is no news.
func (u *ui) treeBadges(n *topology.Node) []mapBadge {
	for i := range u.network.topo.trees {
		if t := &u.network.topo.trees[i]; t.At == n.ID && len(t.Nodes) > 1 {
			return []mapBadge{{u.tr.T("native.map.treeRoot"), u.th.C.Accent}}
		}
	}
	return nil
}

// treeFaults is what is worth knowing of a link for its tree.
func (u *ui) treeFaults(b *topology.Branch) []linkFault {
	if b == nil || !b.Apart {
		return nil
	}
	return []linkFault{{u.tr.T("native.map.treeApart"), u.tr.T("native.map.treeApartWhy"), harmless}}
}

// treeRecent is how lately a tree must have changed for it to be said first.
const treeRecent = time.Hour

// treeState is what is to be said of a tree, and how it is.
func (u *ui) treeState(t *topology.Spanning, now time.Time) (string, kit.State) {
	tr := u.tr
	if t.Changed != "" {
		if at := u.network.topo.treeSaid[t.Changed].Changed; now.Sub(at) < treeRecent {
			return tr.T("native.map.treeChanged", "when", whenShort(at.Format(time.RFC3339), now)), kit.StateWarn
		}
	}
	switch {
	case !t.Chosen && len(t.Nodes) > 1:
		return tr.T("native.map.treeUnchosen"), kit.StateWarn
	case t.At == "":
		return tr.T("native.map.treeElsewhere"), kit.StateUnknown
	}
	return tr.T("native.map.treeClosedCount", "count", len(t.Closed)), kit.StateGood
}

func (u *ui) treeLayerRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.Widget
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	add(2, layout.Spacer{}.Layout)
	for i := range p.trees[:min(len(p.trees), rowsListed)] {
		t := &p.trees[i]
		rows = append(rows, func(gtx C) D {
			word, state := u.treeState(t, gtx.Now)
			return u.spotLine(gtx, layers.Tree, t.Root, nil, tr.T("native.map.treeRootOf", "name", u.rootName(t)), word, state, len(t.Nodes))
		})
	}
	var closed []*topology.Link
	for i := range p.all.Links {
		if b := p.all.Links[i].Branch; b != nil && (b.ClosedAtA || b.ClosedAtB) {
			closed = append(closed, &p.all.Links[i])
		}
	}
	if len(closed) == 0 {
		add(8, th.Label(12, c.Muted, tr.T("native.map.treeNoSecondWay")).Wrapped(4).Layout)
		return rows
	}
	add(8, th.Label(12, c.Muted, tr.T("native.map.treeClosedList")).Wrapped(3).Layout)
	for _, l := range closed[:min(len(closed), rowsListed)] {
		add(2, u.linkRow(l, u.closedWords(l), kit.StateUnknown))
	}
	if more := len(closed) - rowsListed; more > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// closedWords says which end closes a link, and for what.
func (u *ui) closedWords(l *topology.Link) string {
	b, end := l.Branch, l.A
	if !b.ClosedAtA {
		end = l.B
	}
	name := u.network.topo.label(end, &u.anon)
	if len(b.VLANs) > 0 {
		return u.tr.T("native.map.treeClosedFor", "name", name, "ids", idsOf(b.VLANs))
	}
	return u.tr.T("native.map.treeClosedBy", "name", name)
}

func (u *ui) treeSpotWords() string {
	p := &u.network.topo
	t := p.treeOf(p.layers.spot.id)
	if t == nil {
		return ""
	}
	return u.tr.T("native.map.treeShown", "name", u.rootName(t), "count", len(t.Nodes))
}

// treeDetails is what a link is of the spanning tree.
func (u *ui) treeDetails(l topology.Link) []layout.Widget {
	b := l.Branch
	if b == nil {
		return nil
	}
	th, tr := u.th, u.tr
	c := th.C
	var words, why string
	switch {
	case b.ClosedAtA || b.ClosedAtB:
		words, why = u.closedWords(&l), tr.T("native.map.treeClosedWhy")
	case b.ToRoot != "":
		words = tr.T("native.map.treeWay", "name", u.network.topo.label(b.ToRoot, &u.anon))
	case !b.Apart:
		return nil
	}
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 8}.Layout,
		th.Label(13, c.Text, tr.T("native.map.tree")).Bold().Layout}
	if words != "" {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, th.Label(12, c.TextLight, words).Wrapped(3).Layout)
	}
	if why != "" {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, th.Label(12, c.Muted, why).Wrapped(5).Layout)
	}
	return append(rows, u.faultWords(u.treeFaults(b))...)
}

// treeOfDevice is what a switch says of its tree.
func (u *ui) treeOfDevice(id string) []layout.Widget {
	p := &u.network.topo
	s := p.treeSaid[id]
	if s == nil || s.Root == "" {
		return nil
	}
	th, tr := u.th, u.tr
	c := th.C
	t := p.treeOf(s.Root)
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout,
		th.Label(12, c.Muted, tr.T("native.map.tree")).Layout}
	say := func(s string) {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, th.Label(12, c.Text, s).Wrapped(3).Layout)
	}
	if t.At == id {
		say(tr.T("native.map.treeIsRoot", "priority", s.Priority))
		if !t.Chosen && len(t.Nodes) > 1 {
			rows = append(rows, u.faultWords([]linkFault{{tr.T("native.map.treeUnchosen"), tr.T("native.map.treeUnchosenWhy"), harmSome}})...)
		}
	} else {
		by := ""
		if len(s.Way) > 0 {
			by = s.Way[0].Name
		}
		say(tr.T("native.map.treeReaches", "name", u.rootName(t), "port", by))
	}
	if len(s.Closed) > 0 {
		var names []string
		for _, q := range s.Closed {
			names = append(names, q.Name)
		}
		say(tr.T("native.map.treeCloses", "ports", strings.Join(names, ", ")))
	}
	if !s.Changed.IsZero() {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, func(gtx C) D {
			return th.Label(12, c.TextLight, tr.T("native.map.treeChanges", "count", s.Changes, "when", whenShort(s.Changed.Format(time.RFC3339), gtx.Now))).Wrapped(2).Layout(gtx)
		})
	}
	return rows
}

// treeLegend is what is lit and what is dashed.
func (u *ui) treeLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	c := u.th.C
	if !p.shown().layer(layers.Tree) || len(p.trees) == 0 {
		return nil
	}
	var out []func(C) D
	if !p.shown().layer(layers.Links) && !p.shown().layer(layers.Vlans) {
		out = append(out, legend(func(gtx C) D { return lineMark(gtx, lineLook{first: 2.6, last: 2.6, col: c.Accent}) }, u.tr.T("native.map.treeLink")))
	}
	closed := 0
	for i := range p.all.Links {
		if p.all.Links[i].Branch.Closed() {
			closed++
		}
	}
	if closed > 0 {
		k := lineLook{first: 2.6}
		k.shut(c)
		out = append(out, legend(func(gtx C) D { return lineMark(gtx, k) }, u.tr.T("native.map.treeClosedLinks", "count", closed)))
	}
	return out
}
