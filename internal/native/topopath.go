package native

import (
	"context"
	"image/color"
	"maps"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/topology"
)

// The way an address takes over the map: from a device, each one on the way is
// asked which of its routes takes it (routes.Follow), and the devices and the
// links it goes through stand out, to where it arrives or is lost.

// mapTrace is the path asked for, and where it goes on the map.
type mapTrace struct {
	open                                       bool
	toggle, run, clear, back, fromHere, toHere widget.Clickable
	widen                                      widget.Clickable
	from, to                                   traceEnd
	wrong                                      string

	stop  context.CancelFunc
	round int
	path  *routes.Path
	// goal is the device the address is of, "" when none is known.
	goal string
	// A device is named in the path by the address it is asked at, or by its
	// node when it is not one to ask: at has the node of each.
	at map[string]string
	// legs are what is drawn, from one device to the next one linked to it, on
	// the devices it goes through, those between two routers included, and
	// between those by "from>to".
	legs    []traceLeg
	on      map[string]bool
	between map[string][]string
	ends    map[string]routes.End
}

// traceEnd is one end of the path as it is written: a device chosen on the map
// is remembered, as names may be the same.
type traceEnd struct {
	ed     widget.Editor
	id, as string
}

// traceLeg is a stretch of the path: linked says that the map has a link there.
type traceLeg struct {
	a, b   string
	linked bool
}

func (e *traceEnd) text() string { return strings.TrimSpace(e.ed.Text()) }

func (e *traceEnd) set(id, name string) {
	e.id, e.as = id, name
	e.ed.SetText(name)
}

// chosen is the device the end is still written as.
func (e *traceEnd) chosen(p *topoPage) *topology.Node {
	if e.id == "" || e.text() != e.as {
		return nil
	}
	return p.node(e.id)
}

// forget lets go of the path, and of what is being asked for it.
func (t *mapTrace) forget() {
	if t.stop != nil {
		t.stop()
	}
	t.stop, t.path, t.wrong, t.goal = nil, nil, "", ""
	t.round++
	t.legs, t.on, t.between, t.ends = nil, nil, nil, nil
}

func (u *ui) mapPathUpdate(gtx C) {
	p := &u.network.topo
	t := &p.trace
	if t.toggle.Clicked(gtx) {
		p.bar.pop.Close()
		if t.open = !t.open; !t.open {
			t.forget()
		}
	}
	run := false
	if t.fromHere.Clicked(gtx) {
		u.pathBy(&t.from, p.selected)
	}
	if t.toHere.Clicked(gtx) {
		u.pathBy(&t.to, p.selected)
	}
	// A name chosen on the map follows Anonymous Mode, as it does there.
	for _, e := range []*traceEnd{&t.from, &t.to} {
		e.ed.SingleLine, e.ed.Submit = true, true
		if n := e.chosen(p); n != nil {
			if name := p.nameOf(n, &u.anon); name != e.as {
				e.set(n.ID, name)
			}
		}
	}
	if submitted(gtx, &t.from.ed, &t.to.ed) || t.run.Clicked(gtx) {
		if t.stop != nil {
			t.stop() // what was found stays
		} else {
			run = true
		}
	}
	if t.back.Clicked(gtx) && p.canGoBack() {
		from, to := p.node(t.at[t.goal]), p.node(t.at[t.path.From])
		t.from.set(from.ID, p.nameOf(from, &u.anon))
		t.to.set(to.ID, p.nameOf(to, &u.anon))
		run = true
	}
	if t.widen.Clicked(gtx) && t.path != nil && t.stop == nil {
		u.widenPath()
	}
	if t.clear.Clicked(gtx) {
		t.forget()
		t.from.set("", "")
		t.to.set("", "")
	}
	if run {
		u.tracePath()
	}
}

// deviceCalled finds a device by what is written of it: its name, one of its
// addresses, or the only one that is found so. One of the map shown comes first;
// the others are of the network it is a part of.
func (u *ui) deviceCalled(e *traceEnd) *topology.Node {
	p := &u.network.topo
	if n := e.chosen(p); n != nil {
		return n
	}
	text := strings.ToLower(e.text())
	if text == "" || p.all == nil {
		return nil
	}
	graphs := []*topology.Graph{p.all}
	if p.everyone != nil {
		graphs = append(graphs, p.entire)
	}
	for _, g := range graphs {
		var found []*topology.Node
		for i := range g.Nodes {
			n := &g.Nodes[i]
			is := func(s string) bool { return strings.EqualFold(s, text) }
			if is(p.nameOf(n, &u.anon)) || is(n.Name) || slices.ContainsFunc(p.addresses[n.ID], is) || is(n.Address) {
				return n
			}
			if u.matches(n, text) {
				found = append(found, n)
			}
		}
		if len(found) == 1 {
			return found[0]
		}
	}
	return nil
}

// addressOf is the address a device is reached at: the one it is asked at, or
// on its network when that one is this computer's, as the simulator's are.
func (p *topoPage) addressOf(n *topology.Node) netip.Addr {
	network, _ := netip.ParsePrefix(p.netOf[n.ID])
	var best netip.Addr
	for _, s := range append(slices.Clone(p.addresses[n.ID]), n.Address) {
		host, _ := netaddr.SplitTarget(s, 0)
		a, err := netip.ParseAddr(host)
		if a = a.Unmap().WithZone(""); err != nil || a.IsLoopback() || a.IsLinkLocalUnicast() {
			continue
		}
		if slices.Contains(p.asked[n.ID], s) {
			return a
		}
		if !best.IsValid() || network.IsValid() && network.Contains(a) && !network.Contains(best) {
			best = a
		}
	}
	return best
}

// traceKey is how the path names a device: the address it is asked at.
func (p *topoPage) traceKey(id string) string {
	if asked := p.asked[id]; len(asked) > 0 {
		return asked[0]
	}
	return id
}

// tracePath follows the address from the device, showing the way as it is
// found.
func (u *ui) tracePath() {
	p := &u.network.topo
	t, tr := &p.trace, u.tr
	t.forget()
	p.board = boardNone // the path is told where the board is
	from := u.deviceCalled(&t.from)
	if from == nil {
		t.wrong = tr.T("native.map.pathNobody", "name", t.from.text())
		return
	}
	if len(p.asked[from.ID]) == 0 {
		t.wrong = tr.T("native.map.pathNotTarget", "device", p.nameOf(from, &u.anon))
		return
	}
	ends := []string{from.ID}
	to, err := netip.ParseAddr(t.to.text())
	if err != nil || to.IsLoopback() {
		n := u.deviceCalled(&t.to)
		if n == nil {
			t.wrong = tr.T("native.map.pathNobody", "name", t.to.text())
			return
		}
		if to = p.addressOf(n); !to.IsValid() {
			t.wrong = tr.T("native.map.pathNoAddress", "device", p.nameOf(n, &u.anon))
			return
		}
		ends = append(ends, n.ID)
	}
	// What is not on the map of a site is looked at on the map that has both.
	if m := p.nearestWith(ends...); slices.ContainsFunc(ends, func(id string) bool { return p.byID[id] == nil }) && m != p.shown() {
		u.jump(m, "")
		p.redraw()
	}

	// What is known of the network as it is now, on this map or not: whose each
	// address is, who may be asked, and who is linked to whom.
	owners, asks, links := routes.Owners{}, map[string]bool{}, map[string][]string{}
	for i := range p.entire.Nodes {
		id := p.entire.Nodes[i].ID
		key := p.traceKey(id)
		asks[key] = len(p.asked[id]) > 0
		for _, s := range append(slices.Clone(p.addresses[id]), p.entire.Nodes[i].Address) {
			host, _ := netaddr.SplitTarget(s, 0)
			if a, err := netip.ParseAddr(host); err == nil && !a.IsLoopback() && !a.IsLinkLocalUnicast() {
				owners.Know(key, a.Unmap())
			}
		}
	}
	for _, l := range p.entire.Links {
		if l.Over {
			continue
		}
		a, b := p.traceKey(l.A), p.traceKey(l.B)
		links[a], links[b] = append(links[a], b), append(links[b], a)
	}
	owner := func(from string, a netip.Addr) []string { return routes.Nearest(links, from, owners.Of(a)) }

	var tunnels routes.Tunnels // what the VPN layer shows, when it is on
	if p.shown().layer(layers.VPN) {
		tunnels = topology.TakenBy(p.entire.Links, p.traceKey)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.stop = cancel
	round, start, src := t.round, p.traceKey(from.ID), u.app
	if of := owner(start, to); len(of) > 0 {
		t.goal = of[0]
	}
	t.path = &routes.Path{From: start, To: to, Hops: []routes.Hop{{Device: start}}}
	p.layTrace()
	p.choose(chosen{})
	p.showAll(time.Now())
	show := func(found routes.Path, ended bool) {
		u.m.post(func() {
			if t.round != round {
				return
			}
			t.path = &found
			p.layTrace()
			if ended {
				t.stop = nil
				p.flyToPath(time.Now())
			}
		})
	}
	go func() {
		defer cancel()
		found := routes.Follow(ctx, start, to, func(ctx context.Context, device string, to netip.Addr) ([]routes.Route, bool, error) {
			if !asks[device] {
				return nil, false, routes.ErrUnasked
			}
			return src.RouteTo(ctx, device, to)
		}, owner, tunnels, func(found routes.Path) { show(found, false) })
		show(found, true)
	}()
}

// layTrace finds where the path goes on the map: the routing tables name the
// devices that route, and the switches between two of them are the map's to say.
func (p *topoPage) layTrace() {
	t := &p.trace
	t.legs, t.on, t.between, t.ends = nil, nil, nil, nil
	if t.path == nil || p.entire == nil {
		return
	}
	t.at, t.on, t.between, t.ends = map[string]string{}, map[string]bool{}, map[string][]string{}, map[string]routes.End{}
	links := map[string][]string{}
	for i := range p.entire.Nodes {
		id := p.entire.Nodes[i].ID
		t.at[id] = id
		for _, address := range p.asked[id] {
			t.at[address] = id
		}
	}
	for _, l := range p.entire.Links {
		if l.Passable() {
			links[l.A], links[l.B] = append(links[l.A], l.B), append(links[l.B], l.A)
		}
	}
	add := func(leg traceLeg) {
		if !slices.Contains(t.legs, leg) {
			t.legs = append(t.legs, leg)
		}
	}
	for _, h := range t.path.Hops {
		a := t.at[h.Device]
		if a == "" {
			continue // no longer in the network
		}
		t.on[a] = true
		for _, w := range h.Ways {
			b := t.at[w.Next]
			if w.End != routes.Goes && w.End != routes.Arrives {
				t.ends[a] = max(t.ends[a], w.End)
			} else if w.End == routes.Arrives && b != "" {
				t.ends[b] = max(t.ends[b], w.End)
			}
			if b == "" || b == a {
				continue
			}
			t.on[b] = true
			if w.Tunnel != "" {
				add(traceLeg{a, b, true})
				continue
			}
			way := wayBetween(links, a, b)
			if way == nil {
				add(traceLeg{a, b, false})
				continue
			}
			for i, id := range way[1:] {
				t.on[id] = true
				add(traceLeg{way[i], id, true})
			}
			t.between[h.Device+">"+w.Next] = way[1 : len(way)-1]
		}
	}
}

// wayBetween is the shortest way from one device to another over the links, both
// ends included, nil when there is none.
func wayBetween(links map[string][]string, a, b string) []string {
	from := map[string]string{a: a}
	for at := []string{a}; len(at) > 0; at = at[1:] {
		if at[0] == b {
			way := []string{b}
			for id := b; id != a; {
				id = from[id]
				way = append(way, id)
			}
			slices.Reverse(way)
			return way
		}
		for _, o := range links[at[0]] {
			if _, seen := from[o]; !seen {
				from[o] = at[0]
				at = append(at, o)
			}
		}
	}
	return nil
}

// offMap are the devices the path goes through that the map shown has not.
func (p *topoPage) offMap() []string {
	var out []string
	for id := range p.trace.on {
		if p.byID[id] == nil {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// widenPath shows the path on the nearest map that has all of it.
func (u *ui) widenPath() {
	p := &u.network.topo
	t := &p.trace
	path, goal := t.path, t.goal
	u.jump(p.nearestWith(slices.Collect(maps.Keys(t.on))...), "")
	t.path, t.goal = path, goal
	p.redraw()
	p.views.wayTo = true
}

func (p *topoPage) flyToPath(now time.Time) {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for id := range p.trace.on {
		if q := p.pos[p.drawnAs(id)]; q != nil {
			minX, minY, maxX, maxY = min(minX, q.X), min(minY, q.Y), max(maxX, q.X), max(maxY, q.Y)
		}
	}
	if minX <= maxX {
		p.flyTo(now, minX-spotRoom, minY-spotRoom, maxX+spotRoom, maxY+spotRoom, 1.6*p.readable())
	}
}

// endState is how an end is coloured: reached, not known further, or lost.
func endState(e routes.End) kit.State {
	switch {
	case e == routes.Arrives || e == routes.Delivered:
		return kit.StateGood
	case e.Lost():
		return kit.StateBad
	}
	return kit.StateWarn
}

// drawTrace draws the path over the links, an arrow on each stretch of it.
func (u *ui) drawTrace(gtx C, at func(topoPoint) f32.Point, unit float32) {
	p := &u.network.topo
	c := u.th.C
	dp := p.dp
	lines, lights := topoLines{seen: layout.FPt(gtx.Constraints.Max)}, topoLines{seen: layout.FPt(gtx.Constraints.Max)}
	light := runner{every: 130 * dp, long: 46 * dp, width: max(6*unit, 5*dp), trail: 6, col: kit.Mix(c.Text, c.Accent, 0.75)}
	along := flowAt(gtx.Now, 120*dp, light.every)
	// What leaves a device goes on from what came to it.
	come := map[string]float32{}
	var heads []traceLeg
	for _, leg := range p.trace.legs {
		// What a switch holds is where the switch is.
		leg.a, leg.b = p.drawnAs(leg.a), p.drawnAs(leg.b)
		if leg.a == "" || leg.b == "" || leg.a == leg.b {
			continue
		}
		var dash float32
		if !leg.linked {
			dash = 6 * unit
		}
		a, b := at(p.motion.at(leg.a, gtx.Now)), at(p.motion.at(leg.b, gtx.Now))
		lines.add(a, b, max(4*unit, 2*dp), kit.Mix(c.Accent, c.Bg, 0.6), dash, dash)
		light.at = along - come[leg.a]
		if _, known := come[leg.b]; !known {
			come[leg.b] = come[leg.a] + length(b.Sub(a))
		}
		if p.doc.Still {
			heads = append(heads, leg)
		} else {
			lights.run([]f32.Point{a, b}, light)
		}
	}
	lines.draw(gtx)
	lights.draw(gtx)
	for _, leg := range heads {
		topoArrow(gtx, at(*p.pos[leg.a]), at(*p.pos[leg.b]), 9*unit, c.Accent)
	}
	if len(lights.order) > 0 {
		flows(gtx)
	}
	for id, end := range p.trace.ends {
		if id = p.drawnAs(id); id != "" {
			topoCircle(gtx, at(p.motion.at(id, gtx.Now)), p.drawnRadius(id, unit)+6*unit, 3*unit, c.Kind(endState(end)))
		}
	}
}

// topoArrow is a head on a line, past its middle, towards its end.
func topoArrow(gtx C, a, b f32.Point, size float32, col color.NRGBA) {
	d := b.Sub(a)
	long := float32(math.Hypot(float64(d.X), float64(d.Y)))
	if long < 4*size {
		return
	}
	along := d.Mul(size / long)
	side := f32.Pt(-along.Y, along.X).Mul(0.8)
	mid := a.Add(d.Mul(0.62)) // so that two of them, there and back, are not one over the other
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(mid.Add(along))
	path.LineTo(mid.Sub(along).Add(side))
	path.LineTo(mid.Sub(along).Sub(side))
	path.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: path.End()}.Op())
}

// traceBar is where the path is asked for.
func (u *ui) traceBar(gtx C) D {
	p := &u.network.topo
	t := &p.trace
	th, tr := u.th, u.tr
	c := th.C
	labelled := func(label string, ed *widget.Editor, hint string, wide float32) func(C) D {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.TextLight, label).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Field(ed, hint).Wide(unit.Dp(wide)).Layout))
		}
	}
	run := th.Button(&t.run, kit.Primary, tr.T("native.map.pathShow")).WithIcon("route").Off(t.from.text() == "" || t.to.text() == "")
	if t.stop != nil {
		run = th.Button(&t.run, kit.Secondary, tr.T("topology.cancel")).WithIcon("square")
	}
	return th.Card(gtx, 12, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				parts := []func(C) D{
					labelled(tr.T("native.map.pathFrom"), &t.from.ed, tr.T("native.map.pathStart"), 210),
					labelled(tr.T("native.map.pathTo"), &t.to.ed, tr.T("native.map.pathEnd"), 230),
					run.Layout,
				}
				if t.path != nil && t.stop == nil {
					parts = append(parts, th.Button(&t.clear, kit.Tertiary, tr.T("native.map.pathClear")).WithIcon("x").Layout)
				}
				return kit.Flow(gtx, 12, parts...)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				if t.wrong != "" {
					return th.Label(13, c.Kind(kit.StateBad), t.wrong).Wrapped(3).Layout(gtx)
				}
				return th.Label(12, c.Muted, tr.T("native.map.pathHint")).Wrapped(3).Layout(gtx)
			}),
		)
	})
}

// traceDetails is the path told: how it ends, then each device on the way with
// the route that takes the address.
func (u *ui) traceDetails() []layout.Widget {
	p := &u.network.topo
	t := &p.trace
	th, tr := u.th, u.tr
	c := th.C
	name := func(device string) string {
		if n := p.node(t.at[device]); n != nil {
			return p.nameOf(n, &u.anon)
		}
		return u.anon.shownAddr(device)
	}
	to := u.anon.shownAddr(t.path.To.String())
	if n := p.node(t.at[t.goal]); n != nil {
		to = p.nameOf(n, &u.anon) + " (" + to + ")"
	}
	rows := []layout.Widget{
		th.Label(14, c.Text, tr.T("native.map.pathTitle", "from", name(t.path.From), "to", to)).Bold().Wrapped(3).Layout,
	}
	add := func(space int, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: unit.Dp(float32(space))}.Layout, w)
	}
	rule := func() {
		add(10, func(gtx C) D { return th.Rule(gtx) })
		rows = append(rows, layout.Spacer{Height: 4}.Layout)
	}
	said := func(col color.NRGBA, s string) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 5, Right: 8}.Layout(gtx, func(gtx C) D { return th.Mark(gtx, col, 8) })
				}),
				layout.Flexed(1, th.Label(13, c.Text, s).Wrapped(6).Layout))
		}
	}
	for _, h := range t.path.Ends() {
		add(8, said(c.Kind(endState(h.Ways[0].End)), u.endWord(name, h)))
	}
	if t.stop != nil {
		if last := t.path.Hops[len(t.path.Hops)-1]; len(last.Ways) == 0 {
			add(8, th.Label(13, c.Muted, tr.T("native.map.pathAsking", "device", name(last.Device))).Wrapped(2).Layout)
		}
	}
	if off := p.offMap(); len(off) > 0 && t.stop == nil {
		m := p.nearestWith(slices.Collect(maps.Keys(t.on))...)
		add(8, th.Label(13, c.Text, tr.T("native.map.pathOff", "count", len(off))).Wrapped(3).Layout)
		add(6, func(gtx C) D {
			return kit.Flow(gtx, 8, th.Button(&t.widen, kit.Tertiary, tr.T("native.map.pathOn", "map", u.mapName(m))).WithIcon("maximize").Smaller().Layout)
		})
	}
	rule()
	for _, h := range t.path.Hops {
		if id := t.at[h.Device]; p.byID[id] != nil {
			add(4, u.mapDeviceRow(id))
		} else {
			add(4, th.Label(13, c.Text, name(h.Device)).Layout)
		}
		for _, w := range h.Ways {
			if w.Route == nil {
				continue
			}
			add(2, u.wayLine(w, t.between[h.Device+">"+w.Next]))
		}
	}
	// Where it arrives has no route of its own to say.
	for _, h := range t.path.Ends() {
		if w := h.Ways[0]; w.End == routes.Arrives && w.Next != h.Device && p.byID[t.at[w.Next]] != nil {
			add(4, u.mapDeviceRow(t.at[w.Next]))
		}
	}
	if t.stop == nil {
		parts := u.askChip()
		if p.canGoBack() {
			parts = append([]func(C) D{th.Button(&t.back, kit.Tertiary, tr.T("native.map.pathBack")).WithIcon("refresh-cw").Smaller().Layout}, parts...)
		}
		if len(parts) > 0 {
			add(12, func(gtx C) D { return kit.Flow(gtx, 8, parts...) })
		}
	}
	return rows
}

// canGoBack says whether the other end is a device that can be asked for the way
// back, which need not be the same.
func (p *topoPage) canGoBack() bool {
	t := &p.trace
	return t.path != nil && t.goal != t.path.From && len(p.asked[t.at[t.goal]]) > 0 && p.node(t.at[t.path.From]) != nil
}

// wayLine is the route that takes the address: its destination, its interface
// and where it comes from, then what is between the two devices.
func (u *ui) wayLine(w routes.Way, between []string) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	r := w.Route
	dest := u.anon.shownNetwork(r.Dest.String())
	if r.Dest.Bits() == 0 {
		dest = tr.T("native.routes.default")
	}
	words := []string{dest}
	if w.Gateway.IsValid() {
		words = append(words, "→ "+u.anon.shownAddr(w.Gateway.String()))
	}
	if r.Port != "" {
		words = append(words, "· "+r.Port)
	}
	if r.Proto > routes.ProtoLocal {
		words = append(words, "· "+u.originName(r.Proto))
	}
	if w.Tunnel != "" {
		words = append(words, "· "+tr.T("native.map.pathTunnel", "name", u.anon.shownHost(w.Tunnel)))
	}
	var through []string
	for _, id := range between {
		if n := p.node(id); n != nil {
			through = append(through, p.nameOf(n, &u.anon))
		}
	}
	return func(gtx C) D {
		return layout.Inset{Left: 20}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "chevron-right", 12, c.Muted) }),
						layout.Rigid(layout.Spacer{Width: 4}.Layout),
						layout.Flexed(1, th.Label(12, c.Muted, strings.Join(words, " ")).Wrapped(2).Layout))
				}),
				layout.Rigid(func(gtx C) D {
					if len(through) == 0 {
						return D{}
					}
					return layout.Inset{Left: 16}.Layout(gtx, th.Label(12, c.Muted, tr.T("native.map.pathThrough", "devices", strings.Join(through, ", "))).Wrapped(3).Layout)
				}))
		})
	}
}

// endWord says how a way ends, on which device.
func (u *ui) endWord(name func(string) string, h routes.Hop) string {
	tr, w := u.tr, h.Ways[0]
	device := name(h.Device)
	switch w.End {
	case routes.Arrives:
		return tr.T("native.map.pathArrives", "device", name(w.Next))
	case routes.Delivered:
		return tr.T("native.map.pathDelivered", "device", device)
	case routes.Leaves:
		return tr.T("native.map.pathLeaves", "device", device, "address", u.anon.shownAddr(w.Gateway.String()))
	case routes.Loops:
		return tr.T("native.map.pathLoops", "device", device, "next", name(w.Next))
	case routes.Refused:
		return tr.T("native.map.pathRefused", "device", device)
	case routes.Dropped:
		return tr.T("native.map.pathDropped", "device", device)
	case routes.NoRoute:
		return tr.T("native.map.pathNoRoute", "device", device)
	case routes.Untold:
		return tr.T("native.map.pathUntold", "device", device)
	case routes.Unasked:
		return tr.T("native.map.pathUnasked", "device", device)
	case routes.Cut:
		return tr.T("native.map.pathCut", "count", len(u.network.topo.trace.path.Hops))
	}
	return tr.T("native.map.pathUnread", "device", device, "why", u.anon.shownText(w.Why))
}

// endAsked is how a way goes on or ends, for the assistant.
var endAsked = map[routes.End]string{
	routes.Goes: "goes to", routes.Arrives: "arrives at", routes.Delivered: "delivered on a network of the device's, to a host the map does not know",
	routes.Leaves: "goes to an address of no device of the map", routes.Loops: "comes back to, and goes round,", routes.Refused: "refused by the route",
	routes.Dropped: "dropped by the route", routes.NoRoute: "lost, there is no route to it", routes.Untold: "the device does not give its routing table",
	routes.Unread: "the device did not answer", routes.Unasked: "not a target, so its routes were not asked", routes.Cut: "not followed further",
}
