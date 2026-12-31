package native

import (
	"cmp"
	"image"
	"slices"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// What is looked for on a map is looked for on the others too: a device is on the
// map of its site, and which one that is may be the question.

const (
	// awayTyped is how much is typed before the other maps are searched, and awayMost
	// how many devices are listed.
	awayTyped, awayMost = 2, 6
	// indexSlice is how long a frame spends reading the maps, and indexAgain how long
	// what was read is good for while the devices are being asked.
	indexSlice, indexAgain = 4 * time.Millisecond, 2 * time.Second
)

// mapIndex is which devices are on which maps, read when something is looked for.
type mapIndex struct {
	drawings int
	list     *app.TargetBook
	at       time.Time
	pages    []*mapPageOf // read, nil before the first time
	reading  []*mapPageOf // being read, in the order of todo
	todo     []*netMap

	found  []awayDevice
	of     awayAsked
	more   int
	clicks map[string]*widget.Clickable
	tag    int
}

// mapPageOf is a map as it would be drawn: the page it is on, of its outermost map,
// and its devices, all of them when has is nil.
type mapPageOf struct {
	m       *netMap
	root    *mapPageOf
	page    *topoPage
	graph   topology.Graph
	devices []string
	at      []string
	has     map[string]bool
}

// awayAsked is what a list of devices found answers to.
type awayAsked struct {
	text, shown string
	anon        bool
	pages       *mapPageOf
	drawings    int
}

// awayDevice is a device found that is not on the map shown: on others, those most
// like the one shown first, or on none, being only a target.
type awayDevice struct {
	id, name, address, kind string
	maps                    []*netMap
}

// readMaps finds which devices are on each map, a few at a frame.
func (u *ui) readMaps(gtx C) {
	p := &u.network.topo
	x := &p.index
	if x.todo == nil {
		if x.pages != nil && x.drawings == p.drawings && x.list == u.network.book {
			return
		}
		if due := x.at.Add(indexAgain); x.pages != nil && gtx.Now.Before(due) {
			gtx.Execute(op.InvalidateCmd{At: due})
			return
		}
		x.drawings, x.list = p.drawings, u.network.book
		x.todo, x.reading = slices.Clone(p.doc.Maps[:p.readMapsCount()]), nil // a plan has no device to go to
		slices.SortStableFunc(x.todo, func(a, b *netMap) int { return len(p.lineage(a)) - len(p.lineage(b)) })
	}
	for began := time.Now(); len(x.todo) > 0 && time.Since(began) < indexSlice; x.todo = x.todo[1:] {
		if q := u.readPage(x.todo[0], x.reading); q != nil {
			x.reading = append(x.reading, q)
		}
	}
	if len(x.todo) > 0 {
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	x.pages, x.reading, x.todo, x.at = x.reading, nil, nil, gtx.Now
}

// readPage draws a map aside: the one shown stays as it is. read are those done, the
// outermost first.
func (u *ui) readPage(m *netMap, read []*mapPageOf) *mapPageOf {
	p := &u.network.topo
	q := &mapPageOf{m: m, page: new(topoPage)}
	if m.Part == nil {
		*q.page = *p
		if u.network.book != nil {
			q.page.book = bookOf(u.network.book)
		}
		var seen []topology.Sighting
		q.graph, seen, q.devices, q.at = q.page.drawnFrom(m)
		q.page.sortNetworks(q.graph, seen, q.at)
		q.page.groupOf, q.root = nil, q
		return q
	}
	of := p.lineage(m)[0]
	i := slices.IndexFunc(read, func(o *mapPageOf) bool { return o.m == of })
	if i < 0 {
		return nil // taken away meanwhile
	}
	q.root = read[i]
	*q.page = *q.root.page
	in := q.page.partOf(m, q.root.graph, q.root.devices, q.root.at)
	// Those its cables lead to are of another map.
	last := q.page.partHas[len(q.page.partHas)-1]
	q.has = map[string]bool{}
	for id := range in {
		if last.kind != aloneNet || last.of[id] == last.id {
			q.has[id] = true
		}
	}
	q.page = nil
	return q
}

// foundAway are the devices looked for that the map shown has not.
func (u *ui) foundAway(gtx C) []awayDevice {
	p := &u.network.topo
	x := &p.index
	text := p.findText()
	if len([]rune(text)) < awayTyped || p.all == nil {
		x.found, x.more, x.of = nil, 0, awayAsked{}
		return nil
	}
	u.readMaps(gtx)
	if x.pages == nil {
		return nil
	}
	asked := awayAsked{text: text, shown: p.doc.Shown, anon: u.anon.on, pages: x.pages[0], drawings: p.drawings}
	if asked == x.of {
		return x.found
	}
	x.of, x.more = asked, 0
	var out []awayDevice
	at, on := map[string]int{}, map[string]bool{}
	for _, q := range x.pages {
		if p.mapByID(q.m.ID) != q.m {
			continue // taken away since
		}
		if q.m.Part != nil {
			for id := range q.has {
				if i, ok := at[id]; ok && slices.Contains(out[i].maps, q.root.m) {
					out[i].maps = append(out[i].maps, q.m)
				}
			}
			continue
		}
		for i := range q.graph.Nodes {
			n := &q.graph.Nodes[i]
			on[n.Address] = true
			for _, address := range q.page.asked[n.ID] {
				on[address] = true
			}
			if p.byID[n.ID] != nil || !u.matchesOn(q.page, n, text) {
				continue
			}
			j, ok := at[n.ID]
			if !ok {
				j = len(out)
				at[n.ID] = j
				out = append(out, awayDevice{id: n.ID, name: q.page.nameOf(n, &u.anon), address: u.anon.shownAddr(n.Address), kind: n.Kind})
			}
			out[j].maps = append(out[j].maps, q.m)
		}
	}
	for _, address := range p.targets {
		if name := u.anon.shownTarget(p.labels, address); !on[address] && strings.Contains(strings.ToLower(name+" "+u.anon.shownAddr(address)), text) {
			out = append(out, awayDevice{id: address, name: name, address: u.anon.shownAddr(address)})
		}
	}
	deep := func(m *netMap) int {
		d := len(p.lineage(m)) - len(p.lineage(p.shown()))
		return max(d, -d)
	}
	for i := range out {
		slices.SortStableFunc(out[i].maps, func(a, b *netMap) int {
			return cmp.Or(deep(a)-deep(b), slices.Index(p.doc.Maps, a)-slices.Index(p.doc.Maps, b))
		})
	}
	// One called just that comes before those that only have it in their name.
	slices.SortStableFunc(out, func(a, b awayDevice) int {
		rank := func(d awayDevice) int {
			switch {
			case strings.EqualFold(d.name, text) || d.address == text:
				return 0
			case len(d.maps) == 0:
				return 2
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	if len(out) > awayMost {
		x.more, out = len(out)-awayMost, out[:awayMost]
	}
	x.found = out
	return out
}

// goAway goes to a device that is not on the map shown: to one of its maps, or to its
// sheet when it is on none.
func (u *ui) goAway(d awayDevice, m *netMap) {
	p := &u.network.topo
	p.find.SetText("")
	if m == nil {
		u.openSheet(d.id, "")
		return
	}
	u.jump(m, d.id)
}

func (u *ui) awayUpdate(gtx C) {
	p := &u.network.topo
	for _, d := range u.foundAway(gtx) {
		if len(d.maps) == 0 && p.awayClick(d, nil).Clicked(gtx) {
			u.goAway(d, nil)
			return
		}
		for _, m := range d.maps {
			if p.awayClick(d, m).Clicked(gtx) {
				u.goAway(d, m)
				return
			}
		}
	}
}

func (p *topoPage) awayClick(d awayDevice, m *netMap) *widget.Clickable {
	if p.index.clicks == nil {
		p.index.clicks = map[string]*widget.Clickable{}
	}
	at := ""
	if m != nil {
		at = m.ID
	}
	return clickOf(p.index.clicks, d.id+"\n"+at)
}

// awayWide is how wide the list of them is.
const awayWide = 320

// awayList is those devices on the canvas, under where they are looked for, each with
// the maps it is on.
func (u *ui) awayList(gtx C, size image.Point) {
	p := &u.network.topo
	x := &p.index
	th, tr := u.th, u.tr
	c := th.C
	found := u.foundAway(gtx)
	cables := u.cablesFound()
	if len(found)+len(cables) == 0 {
		return
	}
	inset := gtx.Dp(mapInset)
	right := size.X - inset
	if p.described() {
		right -= min(gtx.Dp(mapDetails), size.X-2*inset) + inset
	}
	wide := min(gtx.Dp(awayWide), right-inset)
	if wide < gtx.Dp(200) {
		right, wide = size.X-inset, min(gtx.Dp(awayWide), size.X-2*inset)
	}
	const shown = 4 // maps of one device
	var rows []layout.Widget
	rows = append(rows, u.cablesFoundRows(cables)...)
	for i, d := range found {
		if i > 0 || len(cables) > 0 {
			rows = append(rows, func(gtx C) D { return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, th.Rule) })
		}
		if i == 0 {
			rows = append(rows, th.Label(12, c.TextLight, tr.T("native.map.away.title")).Medium().Layout, layout.Spacer{Height: 8}.Layout)
		}
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, topoKindIcon(d.kind), 14, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(13, c.Text, d.name).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					if d.address == d.name {
						return D{}
					}
					return th.Code(11, c.Muted, d.address).Layout(gtx)
				}))
		}, layout.Spacer{Height: 5}.Layout, func(gtx C) D {
			if len(d.maps) == 0 {
				return kit.Flow(gtx, 8,
					func(gtx C) D {
						return layout.Inset{Top: 4}.Layout(gtx, th.Label(12, c.Muted, tr.T("native.map.away.none")).Layout)
					},
					th.Button(p.awayClick(d, nil), kit.Tertiary, tr.T("native.sheet.open")).WithIcon(sheetIcon).Smaller().Layout)
			}
			var parts []func(C) D
			for _, m := range d.maps[:min(len(d.maps), shown)] {
				parts = append(parts, th.Button(p.awayClick(d, m), kit.Tertiary, u.mapName(m)).WithIcon("arrow-right-to-line").Smaller().Layout)
			}
			return kit.Flow(gtx, 6, parts...)
		})
	}
	if x.more > 0 {
		rows = append(rows, layout.Spacer{Height: 8}.Layout, th.Label(12, c.Muted, tr.T("native.map.more", "count", x.more)).Layout)
	}
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(wide, 0), Max: image.Pt(wide, max(size.Y-2*inset, 0))}
	dims := layout.UniformInset(12).Layout(g, func(gtx C) D { return u.rows(gtx, 0, rows...) })
	call := m.Stop()
	defer op.Offset(image.Pt(right-wide, inset)).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Card, r, gtx.Dp(8))
	kit.Outline(gtx, c.Border, r, gtx.Dp(8), gtx.Dp(1))
	// Its own handler, so that a press on it is not one on the map beneath.
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, &x.tag)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &x.tag, Kinds: pointer.Press}); !ok {
			break
		}
	}
	call.Add(gtx.Ops)
	area.Pop()
}
