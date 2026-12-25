package native

import (
	"slices"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// Where a drawing starts: the middle of a star or of rings, the top of a tree.
// It is what is nearest to all the rest, unless a person says otherwise: the core
// they think of, or the router the lines come in by. It changes the drawing and
// nothing that is said of the network: what is behind a device, what stops with it
// and what a switch holds are read from the links alone (ranksOf).

// maxStarts bounds the devices and the groups a map keeps as chosen.
const maxStarts = 32

// startNodes are what the starts chosen are drawn as now, with how recently each
// was chosen: a device a switch holds is that switch, a folded group its bubble.
func (p *topoPage) startNodes() map[string]int {
	out := map[string]int{}
	drawn := map[string]bool{}
	for i := range p.graph.Nodes {
		drawn[p.graph.Nodes[i].ID] = true
	}
	for at, start := range p.shown().Starts {
		ids := []string{p.calledNow(start)}
		if o := p.groupAt[start]; o != nil {
			ids = append([]string{foldID(start)}, o.nodes...)
		}
		for _, id := range ids {
			for range 3 {
				if id == "" || drawn[id] {
					break
				}
				id = p.held[id]
			}
			if drawn[id] {
				out[id] = at + 1
				break
			}
		}
	}
	return out
}

// startedFrom takes what a drawing was laid out from, and forgets the starts that
// were chosen before another that is linked to them.
func (p *topoPage) startedFrom(from, lost []string) {
	m := p.shown()
	m.From = from
	if len(lost) == 0 {
		return
	}
	nodes := p.startNodes()
	kept := m.Starts[:0]
	for at, start := range m.Starts {
		gone := slices.ContainsFunc(lost, func(id string) bool { return nodes[id] == at+1 })
		if !gone {
			kept = append(kept, start)
		}
	}
	m.Starts = kept
}

// startAt lays the map out again from a device or a group.
func (p *topoPage) startAt(id string) {
	p.layAnew()
	m := p.shown()
	m.Starts = append(slices.DeleteFunc(slices.Clone(m.Starts), func(s string) bool { return s == id }), id)
	m.Starts = m.Starts[max(0, len(m.Starts)-maxStarts):]
}

// startAnywhere lays it out again from what is nearest to all the rest, where a
// device or a group was chosen.
func (p *topoPage) startAnywhere(id string) {
	p.layAnew()
	m := p.shown()
	m.Starts = slices.DeleteFunc(slices.Clone(m.Starts), func(s string) bool { return p.startIs(s, id) })
}

// startIs says that a start chosen is a device or a group, or a device of it.
func (p *topoPage) startIs(start, id string) bool {
	now := p.calledNow(start)
	return start == id || now == id || now != "" && p.groupOf[now] == id
}

// findStarts takes the devices and the groups chosen as they are on the map drawn.
func (p *topoPage) findStarts() {
	p.chose = map[string]bool{}
	for _, start := range p.shown().Starts {
		p.chose[start] = true
		if now := p.calledNow(start); now != "" {
			p.chose[now], p.chose[p.groupOf[now]] = true, true
		}
	}
}

// starts says whether the drawing starts from a device or a group, and whether a
// person chose it.
func (p *topoPage) starts(id string) (is, chosen bool) {
	m := p.shown()
	if slices.Contains(m.From, id) {
		return true, p.chose[id]
	}
	// Its group is where it starts, because of it.
	in := p.groupOf[id]
	is = p.chose[id] && in != "" && slices.Contains(m.From, in)
	return is, is
}

// mapStart is what the page keeps of where the drawing starts.
type mapStart struct {
	chose     map[string]bool
	startFree widget.Clickable
}

// startBadge marks the device a drawing starts from. One nobody chose is marked in
// the shapes that show it.
func (u *ui) startBadge(n *topology.Node) []mapBadge {
	p := &u.network.topo
	is, chosen := p.starts(n.ID)
	switch {
	case !is || !chosen && p.shown().Shape == shapeOrganic:
		return nil
	case chosen:
		return []mapBadge{{u.tr.T("native.map.start"), u.th.C.Accent}}
	}
	return []mapBadge{{u.tr.T("native.map.start"), u.th.C.Muted}}
}

// startEntry offers to lay the map out from a device or a group, in its menu.
func (u *ui) startEntry(id string) {
	p := &u.network.topo
	if len(p.graph.Nodes) < 2 {
		return
	}
	if _, chosen := p.starts(id); chosen {
		p.menu.add("workflow", u.tr.T("native.map.startAny"), func(gtx C) { p.startAnywhere(id) })
		return
	}
	p.menu.add("workflow", u.tr.T("native.map.startHere"), func(gtx C) { p.startAt(id) })
}

// startRow says that the drawing starts from what is described, nil when it does
// not.
func (u *ui) startRow(id string) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	is, chosen := p.starts(id)
	if !is || !chosen && p.shown().Shape == shapeOrganic {
		return nil
	}
	if !chosen {
		return th.Label(12, th.C.Muted, tr.T("native.map.startFound")).Wrapped(3).Layout
	}
	return func(gtx C) D {
		return kit.Flow(gtx, 8, th.Label(12, th.C.Muted, tr.T("native.map.startChosen")).Layout,
			th.Button(&p.startFree, kit.Tertiary, tr.T("native.map.startAny")).WithIcon("workflow").Smaller().Layout)
	}
}

// startUpdate reads that button, which is the device's or the group's described.
func (u *ui) startUpdate(gtx C) {
	p := &u.network.topo
	if p.startFree.Clicked(gtx) {
		if id := p.selected + p.net; id != "" {
			p.startAnywhere(id)
		}
	}
}
