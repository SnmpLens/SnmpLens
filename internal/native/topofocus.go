package native

import (
	"image"
	"maps"
	"slices"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// A part of the map seen alone, what would be cut off without a device, and the
// devices something depends on.

// mapFocus is what the page keeps of it.
type mapFocus struct {
	only  *isolation
	toFit bool // all that is drawn is brought to the middle, once it has its places
	// falls are the devices shown as if they stopped, and cut what goes with them: those of
	// the map, and how many in all.
	falls            []string
	cut              map[string]bool
	cutAll, cutCores int
	// toFall are the addresses of those to be shown so, once the map is drawn.
	toFall []string
	board  mapBoard
	weak   []topology.WeakPoint
	// link is the link chosen, by its key.
	link string

	coreOnly, weakest, boardClose, barClose widget.Clickable
	// ask asks the assistant about what is described beside the map.
	ask, askMap     widget.Clickable
	coreTip         kit.Tip
	weakRows        map[string]*widget.Clickable
	barTag, busyTag int
	toName          bool // the name of the network chosen is to be written
	// makeRoom is a device whose own have just been drawn: what they are over
	// goes aside.
	makeRoom string
	menu     mapMenu
}

// isolated is what is seen alone.
type isolated int

const (
	aloneLinks  isolated = iota // a device and those it is linked to
	aloneBehind                 // a device and all that is reached through it
	aloneNet                    // a network, and what it is linked to
	aloneLink                   // a link and its two ends
	aloneThread                 // the links between two networks
)

// isolation is the part of the map seen alone, and the view to go back to.
type isolation struct {
	kind isolated
	// id is a device's, a network's prefix or a link's key; a and b are what a
	// thread is between.
	id   string
	a, b threadEnd
	of   map[string]string // the group of each device
	// groups are those, for a part of a map.
	groups map[string]*mapGroup
	back   topoView
}

// has says whether a link is of what is seen alone.
func (o *isolation) has(l topology.Link) bool {
	if o == nil {
		return true
	}
	switch o.kind {
	case aloneLinks:
		return l.A == o.id || l.B == o.id
	case aloneNet:
		return o.of[l.A] == o.id || o.of[l.B] == o.id
	case aloneLink:
		return linkKey(l) == o.id
	case aloneThread:
		return o.a.is(l.A, o.of) && o.b.is(l.B, o.of) || o.a.is(l.B, o.of) && o.b.is(l.A, o.of)
	}
	return true
}

// isolated are the devices seen alone, nil when the whole map is. What is no
// more on the map is let go of.
func (p *topoPage) isolated() map[string]bool {
	o := p.only
	if o == nil {
		return nil
	}
	o.of = p.groupOf
	out := p.within(o)
	if len(out) == 0 {
		p.only = nil
		return nil
	}
	return out
}

// within are the devices of a part of the map.
func (p *topoPage) within(o *isolation) map[string]bool {
	out := map[string]bool{}
	switch o.kind {
	case aloneBehind:
		if p.byID[o.id] != nil {
			for _, id := range p.tree.under(o.id) {
				out[id] = true
			}
		}
	case aloneNet:
		if n := p.groupAt[o.id]; n != nil {
			for _, id := range n.nodes {
				out[id] = true
			}
		}
	case aloneLinks:
		if p.byID[o.id] != nil {
			out[o.id] = true
		}
	}
	if o.kind != aloneBehind && (len(out) > 0 || o.kind == aloneLink || o.kind == aloneThread) {
		for _, l := range p.all.Links {
			if o.has(l) {
				out[l.A], out[l.B] = true, true
			}
		}
	}
	return out
}

// isolate shows a part of the map alone.
func (p *topoPage) isolate(o isolation) {
	p.rest()
	p.sway = nil
	if o.back = p.view; p.only != nil {
		o.back = p.only.back
	}
	p.only, p.falls = &o, nil
	p.stale, p.toFit, p.flow.soon = true, true, true
}

// showAll ends what is seen alone, and what is shown of a device that stops.
func (p *topoPage) showAll(now time.Time) {
	p.falls = nil
	p.findCuts()
	if p.only == nil {
		return
	}
	p.rest()
	p.sway = nil
	back := p.only.back
	p.only, p.stale, p.flow.soon = nil, true, true
	p.motion.flight = &mapFlight{from: p.view, began: now, to: back}
}

// partly says that a part of the map is seen alone, or as if a device stopped.
func (p *topoPage) partly() bool { return p.only != nil || len(p.falls) > 0 }

// down says that a device is shown as if it stopped, or as cut off with those that do.
func (p *topoPage) down(id string) bool { return p.cut[id] || slices.Contains(p.falls, id) }

// fitDrawn brings all that is drawn to the middle of the canvas.
func (p *topoPage) fitDrawn(now time.Time) {
	ids := make([]string, len(p.graph.Nodes))
	for i := range p.graph.Nodes {
		ids[i] = p.graph.Nodes[i].ID
	}
	p.flyToDevices(now, ids)
}

// findCuts brings what is said of the devices that stop up to date with the
// map.
func (p *topoPage) findCuts() {
	p.cut, p.weak = nil, nil
	p.falls = slices.DeleteFunc(slices.Clone(p.falls), func(id string) bool { return p.node(id) == nil })
	if len(p.falls) > 0 {
		p.cut, p.cutAll, p.cutCores = map[string]bool{}, 0, 0
		network, cut := p.stops(p.falls...)
		core := topology.Core(&network.Graph)
		for _, id := range cut {
			if p.cutAll++; core[id] {
				p.cutCores++
			}
			p.cut[p.here(network, id)] = true
		}
	}
	if p.board == boardWeak {
		p.weak = p.weakPoints()
	}
}

// network is what is asked what stops with some devices (design/outage.md): all that was ever
// read, and no less for what the map shows of it, or for who answers now. A plan is as it is
// drawn.
func (p *topoPage) network() *topology.Remembered {
	if p.shown().Plan != nil {
		return topology.Drawn(p.entire)
	}
	return p.readNetwork()
}

func (p *topoPage) readNetwork() *topology.Remembered {
	if p.remembered == nil {
		var seen []topology.Sighting
		var said []layers.Said
		for _, address := range slices.Sorted(maps.Keys(p.seen)) {
			s := p.seen[address].Sighting
			s.Address = address
			seen, said = append(seen, s), append(said, p.seen[address].Said)
		}
		p.remembered = topology.Remember(seen, said)
	}
	return p.remembered
}

// stops are the devices of the network cut off when some of the map stop.
func (p *topoPage) stops(ids ...string) (*topology.Remembered, []string) {
	n := p.network()
	there := make([]string, len(ids))
	for i, id := range ids {
		there[i] = id
		for _, address := range p.asked[id] {
			if at, ok := n.Node[address]; ok {
				there[i] = at
			}
		}
	}
	return n, slices.Concat(n.Stops(there, p.own).Cut...)
}

// here is what a device of the network is on the map: one that is asked at two addresses may
// be called after the other.
func (p *topoPage) here(n *topology.Remembered, id string) string {
	if p.node(id) == nil {
		for _, address := range n.Asked[id] {
			if at := topology.WalkedAs(address); p.node(at) != nil {
				return at
			}
		}
	}
	return id
}

// weakPoints are the devices of the map shown something depends on, wherever on
// the network that is.
func (p *topoPage) weakPoints() []topology.WeakPoint {
	n := p.network()
	list := n.Weak(p.own)
	for i := range list {
		list[i].ID = p.here(n, list[i].ID)
	}
	return slices.DeleteFunc(list, func(w topology.WeakPoint) bool { return p.byID[w.ID] == nil })
}

// fallWords says what is cut off with the devices that are shown as if they stopped, and how
// much of it is on the map shown.
func (u *ui) fallWords() (text string, any bool) {
	p, tr := &u.network.topo, u.tr
	all, here := p.cutAll, 0
	for id := range p.cut {
		if p.byID[id] != nil {
			here++
		}
	}
	name, more := p.label(p.falls[0], &u.anon), len(p.falls)-1
	switch {
	case all == 0 && more > 0:
		return tr.T("native.map.fallNothings", "device", name, "more", more), false
	case all == 0:
		return tr.T("native.map.fallNothing", "device", name), false
	case more > 0:
		text = tr.T("native.map.falls", "device", name, "more", more, "count", all)
	default:
		text = tr.T("native.map.fall", "device", name, "count", all)
	}
	if p.cutCores > 0 {
		text += " · " + tr.T("native.map.cutCore", "count", p.cutCores)
	}
	if here < all {
		text += " · " + tr.T("native.map.cutHere", "count", here)
	}
	return text, true
}

// fell shows what is cut off when some devices stop.
func (p *topoPage) fell(ids ...string) {
	p.falls = ids
	p.findCuts()
}

// The boards: lists beside the map, of what is worth looking at on it.
type mapBoard int

const (
	boardNone      mapBoard = iota
	boardWeak               // the devices something depends on
	boardLoad               // the links that carry the most
	boardLayers             // what else is drawn, and what it found
	boardProblems           // the devices something is wrong with
	boardUnwatched          // the devices nothing is read of
	boardBeside             // what of a plan is not as it was drawn
)

// showBoard opens a list, or closes it when it is the one that is open.
func (p *topoPage) showBoard(b mapBoard) {
	if p.board == b && !p.named() {
		b = boardNone // it is what is shown
	}
	p.openBoard(b)
}

func (p *topoPage) openBoard(b mapBoard) {
	p.board, p.falls = b, nil
	p.bar.pop.Close()
	p.choose(chosen{})
	p.findCuts()
}

// boardWeakRows is the list of the devices something depends on.
func (u *ui) boardWeakRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{
		u.boardTitle("circle-alert", tr.T("native.map.weak")),
		layout.Spacer{Height: 8}.Layout,
		th.Label(12, c.Muted, tr.T("native.map.weakHint")).Wrapped(9).Layout,
	}
	if len(p.weak) == 0 {
		return append(rows, layout.Spacer{Height: 10}.Layout, th.Label(13, c.Text, tr.T("native.map.weakNone")).Wrapped(3).Layout)
	}
	const listed = 40
	for _, w := range p.weak[:min(len(p.weak), listed)] {
		click := clickOf(p.weakRows, w.ID)
		n := p.byID[w.ID]
		rows = append(rows, layout.Spacer{Height: 2}.Layout, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				return u.mapRow(gtx, click, chosen{node: w.ID}, func(gtx C) D {
					col := c.Text
					if slices.Contains(p.falls, w.ID) {
						col = c.Bad
					}
					said := tr.T("native.map.cutCount", "count", w.Cut)
					if w.Core > 0 {
						said += " · " + tr.T("native.map.cutCore", "count", w.Core)
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, topoKindIcon(n.Kind), 14, c.Muted) }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(th.Label(13, col, p.nameOf(n, &u.anon)).Layout),
								layout.Rigid(th.Label(12, c.Muted, said).Wrapped(2).Layout))
						}))
				})
			})
		})
	}
	if more := len(p.weak) - listed; more > 0 {
		rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// boardTitle is a list's title, with what closes it.
func (u *ui) boardTitle(glyph, title string) layout.Widget {
	p := &u.network.topo
	th := u.th
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 16, th.C.Text) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(14, th.C.Text, title).Bold().Wrapped(2).Layout),
			layout.Rigid(th.Button(&p.boardClose, kit.Tertiary, "").WithIcon("x").Smaller().Layout))
	}
}

// focusUpdate reads what ends what is seen alone, and the lists.
func (u *ui) focusUpdate(gtx C) {
	p := &u.network.topo
	if p.weakRows == nil {
		p.weakRows = map[string]*widget.Clickable{}
	}
	u.askChipUpdate(gtx)
	if p.coreOnly.Clicked(gtx) {
		p.showView(!p.shown().Core, p.shown().Group)
	}
	if p.weakest.Clicked(gtx) {
		p.showBoard(boardWeak)
	}
	if p.boardClose.Clicked(gtx) {
		if p.board == boardBeside {
			p.showBeside(false)
		}
		p.board, p.falls = boardNone, nil
		p.findCuts()
	}
	if p.barClose.Clicked(gtx) {
		if p.partly() {
			p.showAll(gtx.Now)
		} else {
			p.layers.spot = spotlight{}
			p.findSpot()
		}
	}
	for _, w := range p.weak {
		if clickOf(p.weakRows, w.ID).Clicked(gtx) {
			p.fell(w.ID)
			p.flyToDevice(gtx.Now, p.drawnAs(w.ID))
			break // the list is another one now
		}
	}
}

// focusBar says that the map is not shown whole, or what is cut off, over it.
func (u *ui) focusBar(gtx C, size image.Point) {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	glyph, text, tint := "eye", "", c.Accent
	switch {
	case len(p.falls) > 0:
		glyph, tint = "circle-x", c.Bad
		var any bool
		if text, any = u.fallWords(); !any {
			tint = c.Good
		}
	case p.only != nil:
		text = tr.T("native.map.alone", "what", u.aloneName(), "count", p.standing(nil))
	default:
		if text = u.spotWords(); text == "" {
			return
		}
	}
	m := op.Record(gtx.Ops)
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(size.X-2*gtx.Dp(mapInset), 0), size.Y)}
	if p.described() {
		gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-gtx.Dp(mapDetails+mapInset), gtx.Dp(120))
	}
	dims := layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 16, tint) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = 0
				return th.Label(13, c.Text, text).Wrapped(2).Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(func(gtx C) D {
				part := p.partNow()
				if part == nil || len(p.falls) > 0 {
					return D{}
				}
				label := tr.T("native.map.ownKeep")
				if p.ownMap(part) != nil {
					label = tr.T("native.map.ownOpen")
				} else if !u.may(accounts.Operator) {
					return D{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, th.Button(&p.keep, kit.Tertiary, label).WithIcon("arrow-right-to-line").Smaller().Layout)
			}),
			layout.Rigid(func(gtx C) D {
				if u.maint.waits != nil && len(p.falls) > 0 {
					return th.Button(&p.barClose, kit.Secondary, tr.T("native.outage.back")).WithIcon(maintenanceIcon).Smaller().Layout(gtx)
				}
				return th.Button(&p.barClose, kit.Secondary, tr.T("native.map.showAll")).Smaller().Layout(gtx)
			}))
	})
	call := m.Stop()
	defer op.Offset(image.Pt(gtx.Dp(mapInset), gtx.Dp(mapInset))).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Card, r, gtx.Dp(6))
	kit.Outline(gtx, tint, r, gtx.Dp(6), gtx.Dp(1))
	// Its own handler, so that a press on it is not one on the map beneath.
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, &p.barTag)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &p.barTag, Kinds: pointer.Press}); !ok {
			break
		}
	}
	call.Add(gtx.Ops)
	area.Pop()
}

// aloneName is what is seen alone, in words.
func (u *ui) aloneName() string {
	p := &u.network.topo
	o := p.only
	name := func(e threadEnd) string {
		if e.net != "" {
			return u.groupTitle(e.net)
		}
		return p.label(e.node, &u.anon)
	}
	switch o.kind {
	case aloneNet:
		return name(threadEnd{net: o.id})
	case aloneThread:
		return name(o.a) + " — " + name(o.b)
	case aloneLink:
		for _, l := range p.graph.Links {
			if linkKey(l) == o.id {
				return p.label(l.A, &u.anon) + " — " + p.label(l.B, &u.anon)
			}
		}
		return ""
	}
	return p.label(o.id, &u.anon)
}

// chosen is what is described beside the map: one of a device, a network, a
// joined line and a link, or nothing.
type chosen struct{ node, net, thread, link string }

func (p *topoPage) choose(c chosen) {
	p.selected, p.net, p.thread, p.link = c.node, c.net, c.thread, c.link
}
