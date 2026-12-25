package native

import (
	"context"
	"image"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/vpn"
)

// The layers of a map (design/map-layers.md): what is drawn over the links, each
// asked of the devices for as long as it is on, and only then. Each has a file of
// its own: topocables.go, topovlans.go,
// topotree.go, toporouting.go, toposervices.go, topovpn.go.

// mapLayer is one of them.
type mapLayer struct {
	id, icon string
	// every is the least time between two readings of it with the map's rounds:
	// what is plugged where moves less than what is up. It is 0 for what the map
	// knows without asking.
	every time.Duration
}

var mapLayerList = []mapLayer{
	{layerNets, "globe", 0},
	{layers.Links, "network", 5 * layersEvery},
	{layers.Vlans, "tag", 5 * layersEvery},
	{layers.Tree, "workflow", layersEvery},
	{layers.Routes, "route", layersEvery},
	{layers.Served, "server", 5 * layersEvery},
	{layers.Plugged, "monitor", 10 * layersEvery},
	{layers.VPN, "shield", layersEvery},
}

func isLayer(id string) bool {
	return slices.ContainsFunc(mapLayerList, func(y mapLayer) bool { return y.id == id })
}

// layerWords are a layer's name, what it draws, and what is said when no device
// of the map has any of it.
func (u *ui) layerWords(id string) (name, hint, none string) {
	tr := u.tr
	switch id {
	case layerNets:
		return tr.T("native.map.networks"), tr.T("native.map.networksLayer"), tr.T("native.map.networksNobody")
	case layers.Links:
		return tr.T("native.map.links"), tr.T("native.map.linksHint"), tr.T("native.map.linksNobody")
	case layers.Vlans:
		return tr.T("native.map.vlans"), tr.T("native.map.vlansHint"), tr.T("native.map.vlansNobody")
	case layers.Tree:
		return tr.T("native.map.tree"), tr.T("native.map.treeHint"), tr.T("native.map.treeNobody")
	case layers.Routes:
		return tr.T("native.map.routing"), tr.T("native.map.routingHint"), tr.T("native.map.routingNobody")
	case layers.Served:
		return tr.T("native.map.services"), tr.T("native.map.servicesHint"), tr.T("native.map.servicesNobody")
	case layers.Plugged:
		return tr.T("native.map.plugged"), tr.T("native.map.pluggedHint"), tr.T("native.map.pluggedNobody")
	case layers.VPN:
		return tr.T("native.map.vpn"), tr.T("native.map.vpnHint"), tr.T("native.map.vpnNobody")
	}
	return id, "", ""
}

// layerRows is what a layer found, and what of it needs looking at.
func (u *ui) layerRows(id string) []layout.Widget {
	switch id {
	case layerNets:
		return u.netLayerRows()
	case layers.Links:
		return u.cableLayerRows()
	case layers.Vlans:
		return u.vlanLayerRows()
	case layers.Tree:
		return u.treeLayerRows()
	case layers.Routes:
		return u.routingLayerRows()
	case layers.Served:
		return u.serviceLayerRows()
	case layers.Plugged:
		return u.machineLayerRows()
	case layers.VPN:
		return u.vpnLayerRows()
	}
	return nil
}

const (
	// layersEvery is the least time between two readings of the layers, however
	// often the devices are asked.
	layersEvery = time.Minute
	// countsEvery is how often what counts what it carries is read while the
	// traffic is shown.
	countsEvery = 30 * time.Second
)

// mapLayers is what the page keeps of them.
type mapLayers struct {
	toggle widget.Clickable
	tip    kit.Tip
	on     map[string]*widget.Bool
	tips   map[string]*kit.Tip
	// folds hides what a layer found in the list of them, folded those hidden.
	folds  map[string]*widget.Clickable
	folded map[string]bool

	stop  context.CancelFunc
	round int
	// done and total are how far the reading under way is, began when it did,
	// byHand that a person asked for it, and unheard that nothing was said of
	// one of them before.
	done, total     int
	began           time.Time
	byHand, unheard bool
	// now are the layers asked for by the person: every device is asked, those
	// that had nothing to say too. under are those being read.
	now, under map[layerOf]bool
	// read is when each was last read.
	read map[layerOf]time.Time
	// counts has the last reading of each device, rates what went through each
	// of its tunnels since the one before, and wrong why it did not answer.
	counts map[string]app.LayerReading
	rates  map[string]map[string]vpn.Rate
	wrong  map[string]string
	// first says that something was counted for the first time: what goes
	// through it comes with the next reading.
	first bool

	// rows are the links, the devices and the rest listed, by what they are.
	rows map[string]*widget.Clickable
	// spot is the one thing of a layer that is shown, the rest standing back.
	spot              spotlight
	vpnGo, vpnAlone   widget.Clickable
	vpnView, vpnBoard widget.Clickable
}

// layerOf is a layer of a map.
type layerOf struct{ m, layer string }

// layer says whether a map shows one.
func (m *netMap) layer(id string) bool { return slices.Contains(m.Layers, id) }

func (l *mapLayers) ensure() {
	if l.on != nil {
		return
	}
	l.on, l.read, l.now, l.under = map[string]*widget.Bool{}, map[layerOf]time.Time{}, map[layerOf]bool{}, map[layerOf]bool{}
	l.tips = map[string]*kit.Tip{}
	for _, y := range mapLayerList {
		l.on[y.id], l.tips[y.id] = new(widget.Bool), new(kit.Tip)
	}
	l.counts, l.rates, l.wrong = map[string]app.LayerReading{}, map[string]map[string]vpn.Rate{}, map[string]string{}
	l.rows, l.folds, l.folded = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[string]bool{}
}

// giveUp ends the reading under way.
func (l *mapLayers) giveUp() {
	if l.stop != nil {
		l.stop()
		l.stop = nil
	}
	l.round++
	l.done, l.total, l.unheard = 0, 0, false
	clear(l.under)
}

// askAgain has every layer of a map read, for the person asked.
func (l *mapLayers) askAgain(m *netMap) {
	l.ensure()
	for _, y := range mapLayerList {
		if y.every > 0 && m.reads(y.id) {
			l.now[layerOf{m.ID, y.id}] = true
		}
	}
}

// setLayer shows a layer, or does not any more.
func (p *topoPage) setLayer(id string, on bool) {
	m := p.shown()
	if m.layer(id) == on {
		return
	}
	l := &p.layers
	l.ensure()
	// Those being read are begun again with it.
	maps.Copy(l.now, l.under)
	l.giveUp()
	key := layerOf{m.ID, id}
	if m.Layers = slices.DeleteFunc(m.Layers, func(o string) bool { return o == id }); on {
		m.Layers = append(m.Layers, id)
		p.askLayer(id)
		delete(l.folded, id)
	} else if !m.reads(id) {
		delete(l.now, key)
	}
	p.stale, p.flow.stale = true, true
	p.touch(0)
}

// askLayer has a layer of the map shown read now.
func (p *topoPage) askLayer(id string) {
	m := p.shown()
	if id == layerNets {
		return
	}
	p.layers.now[layerOf{m.ID, id}] = true
	if p.reading == nil && !slices.ContainsFunc(p.devicesOf(m), func(d string) bool { return p.seen[d] != nil }) {
		p.askNow = m.ID // nothing is known of the devices a layer is drawn on
	}
}

// layersUpdate reads the list of the layers, then the devices when it is time
// to, for as long as the map is drawn.
func (u *ui) layersUpdate(gtx C) {
	p := &u.network.topo
	l, m := &p.layers, p.shown()
	l.ensure()
	if l.toggle.Clicked(gtx) {
		p.showBoard(boardLayers)
	}
	for _, y := range mapLayerList {
		if b := l.on[y.id]; b.Update(gtx) {
			p.setLayer(y.id, b.Value)
		} else {
			b.Value = m.layer(y.id)
		}
		if c := l.folds[y.id]; c != nil && c.Clicked(gtx) {
			l.folded[y.id] = !l.folded[y.id]
		}
	}
	if m.layer(layers.Served) && p.own == nil {
		if p.own = u.app.OwnAddresses(); len(p.own) > 0 {
			p.stale = true
		} else {
			p.own = []netip.Addr{}
		}
	}
	p.layerClicks(gtx)
	u.machinesUpdate(gtx)
	u.vpnLayerUpdate(gtx)
	if p.stale {
		gtx.Execute(op.InvalidateCmd{}) // whom to ask is what is about to be drawn
		return
	}
	if !slices.ContainsFunc(mapLayerList, func(y mapLayer) bool { return y.every > 0 && m.reads(y.id) }) || p.graph == nil || !p.adopted || p.reading != nil || p.askNow == m.ID || l.stop != nil {
		return
	}
	ask := map[string][]string{}
	byHand, unheard := false, false
	var next time.Time
	for _, y := range mapLayerList {
		if y.every == 0 || !m.reads(y.id) {
			continue
		}
		key := layerOf{m.ID, y.id}
		last, asked, counted := l.read[key], l.now[key], false
		due := last.Add(y.every)
		switch {
		case asked:
			due = time.Time{}
		case p.ended[m.ID].After(last):
		case m.Traffic && y.id == layers.VPN && !last.IsZero():
			if counted, due = true, last.Add(countsEvery); l.first {
				due = last.Add(trafficFirst)
			}
		default:
			continue
		}
		if gtx.Now.Before(due) {
			if next.IsZero() || due.Before(next) {
				next = due
			}
			continue
		}
		devices := p.layerDevices(m, y.id, asked, counted)
		if delete(l.now, key); len(devices) == 0 {
			if l.read[key] = gtx.Now; counted {
				// Nothing counts what it carries: the map's rounds are enough.
				l.read[key] = gtx.Now.Add(y.every)
			}
			continue
		}
		l.under[key] = true
		byHand, unheard = byHand || asked, unheard || last.IsZero()
		for _, d := range devices {
			ask[d] = append(ask[d], y.id)
		}
	}
	switch {
	case len(ask) > 0:
		l.byHand, l.unheard = byHand, unheard
		u.readLayers(ask)
	case !next.IsZero():
		gtx.Execute(op.InvalidateCmd{At: next})
	}
}

// layerDevices are the devices to ask for a layer of a map: not those that did
// not answer the map, nor, unless the person asks, those that have nothing to say
// of it. counted leaves those that count what their tunnels carry.
func (p *topoPage) layerDevices(m *netMap, layer string, all, counted bool) []string {
	devices := p.devicesOf(m)
	for _, f := range m.Followed {
		if !slices.Contains(devices, f) {
			devices = append(devices, f)
		}
	}
	return slices.DeleteFunc(devices, func(d string) bool {
		if p.answers[d] != "" {
			return true
		}
		k := p.seen[d]
		if counted {
			return k == nil || k.VPN == nil || !countsTunnels(k.VPN)
		}
		return !all && k != nil && k.Nothing(layer)
	})
}

// countsTunnels says that a device counts what its tunnels carry.
func countsTunnels(s *vpn.Summary) bool {
	return slices.ContainsFunc(s.Lines, func(l vpn.Line) bool { return l.In != nil && l.Out != nil && l.Gone.IsZero() })
}

func (u *ui) readLayers(ask map[string][]string) {
	p := &u.network.topo
	l := &p.layers
	l.round++
	ctx, cancel := context.WithCancel(context.Background())
	l.stop, l.done, l.total, l.began = cancel, 0, len(ask), time.Now()
	round, src := l.round, u.app
	go func() {
		got, err := src.ReadLayers(ctx, app.LayerRound{Ask: ask}, func(done, _ int) {
			u.m.post(func() {
				if l.round == round {
					l.done = done
				}
			})
		})
		cancel()
		u.m.post(func() {
			if l.round != round {
				return // given up, or another map's
			}
			l.stop, l.done, l.total, l.unheard = nil, 0, 0, false
			for key := range l.under {
				l.read[key] = time.Now()
			}
			clear(l.under)
			if err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
				return
			}
			p.layersRead(got)
		})
	}()
}

// layersRead is what the devices said for the layers. What one did not answer
// stays as it was last said.
func (p *topoPage) layersRead(got map[string]app.LayerReading) {
	l := &p.layers
	l.first = false
	for device, r := range got {
		if delete(l.wrong, device); r.Wrong != "" {
			l.wrong[device] = r.Wrong
		}
		k := p.seen[device]
		if r.VPN != nil {
			was, before := l.counts[device]
			delete(l.rates, device)
			if between := r.At.Sub(was.At); before && between < 3*layersEvery {
				if rates := r.VPN.Rates(was.VPN, between); len(rates) > 0 {
					l.rates[device] = rates
				}
			} else if countsTunnels(r.VPN) {
				l.first = true
			}
			l.counts[device] = r
			if k != nil {
				r.VPN.Since(k.VPN, r.At)
			}
		}
		if k != nil && r.Routing != nil {
			r.Routing.Remember(k.Routing, r.At)
		}
		if k != nil && r.Services != nil {
			r.Services.Against(k.Services)
		}
		if k != nil {
			now := *k
			now.Take(r.Said)
			p.seen[device] = &now
			p.seenDirty = true
		}
	}
	p.stale, p.flow.stale = true, true
}

// forgetCounts leaves what was counted too long ago to say what goes through
// now.
func (l *mapLayers) forgetCounts() { clear(l.counts); clear(l.rates) }

// drawLayers adds to a map what its layers show. at are its devices' nodes, in
// the order they were asked in.
func (p *topoPage) drawLayers(g *topology.Graph, devices, at []string) {
	m := p.shown()
	heard := !p.lineage(m)[0].HideHeard
	if m.layer(layers.Links) {
		topology.AddCables(g, saidOf(p, devices, at, func(k *mapSeen) (*layers.Ports, int) {
			if k.Ports == nil {
				return nil, 0
			}
			return k.Ports, len(k.Ports.Ports)
		}))
	}
	if p.vlans = nil; m.reads(layers.Vlans) {
		said := saidOf(p, devices, at, saidVLANs)
		topology.AddVLANs(g, said)
		p.vlans = topology.VLANsOf(g, said)
	}
	if p.trees, p.treeSaid = nil, nil; m.layer(layers.Tree) {
		p.treeSaid = saidOf(p, devices, at, func(k *mapSeen) (*layers.SpanningTree, int) {
			if k.Tree == nil {
				return nil, 0
			}
			return k.Tree, len(k.Tree.Root)
		})
		topology.AddTree(g, p.treeSaid)
		p.trees = topology.TreesOf(g, p.treeSaid)
	}
	if m.layer(layers.VPN) {
		topology.AddTunnels(g, saidOf(p, devices, at, func(k *mapSeen) (*vpn.Summary, int) {
			if k.VPN == nil {
				return nil, 0
			}
			return k.VPN, len(k.VPN.Lines)
		}), p.addresses, heard)
	}
	// Last: a provider's router may be what a tunnel leads to.
	if p.routing, p.shared, p.speak = nil, nil, nil; m.layer(layers.Routes) {
		p.routing = saidOf(p, devices, at, func(k *mapSeen) (*layers.Routing, int) {
			if k.Routing == nil {
				return nil, 0
			}
			return k.Routing, len(k.Routing.Sessions) + len(k.Routing.Shared)
		})
		topology.AddSessions(g, p.routing, p.addresses, heard)
		p.speak, p.shared = speakersOf(g), topology.GatewaysOf(g, p.routing)
	}
	if p.served, p.services = nil, nil; m.layer(layers.Served) {
		p.served = saidOf(p, devices, at, func(k *mapSeen) (*layers.Services, int) {
			if k.Services == nil {
				return nil, 0
			}
			return k.Services, len(k.Services.Asks) + len(k.Services.Gives)
		})
		p.services = topology.AddServices(g, p.served, p.addresses, p.own, heard)
	}
	if p.plugged.found, p.plugged.on = nil, nil; m.layer(layers.Plugged) {
		p.drawMachines(g, devices, at)
	}
}

// saidOf is what each device of a map said of one thing, by its node: a device
// asked at two addresses says it twice, and the longest is kept.
func saidOf[T any](p *topoPage, devices, at []string, of func(*mapSeen) (*T, int)) map[string]*T {
	said, long := map[string]*T{}, map[string]int{}
	for i, id := range at {
		k := p.seen[devices[i]]
		if k == nil || p.part != nil && !p.part[id] {
			continue
		}
		if t, n := of(k); t != nil && (said[id] == nil || n > long[id]) {
			said[id], long[id] = t, n
		}
	}
	return said
}

// layerClicks reads the lists of what the layers found: a row goes to the link or
// to the device it is about.
func (p *topoPage) layerClicks(gtx C) {
	for key, click := range p.layers.rows {
		if !click.Clicked(gtx) {
			continue
		}
		if p.spotRow(key) {
			continue
		}
		what, id, _ := strings.Cut(key, " ")
		if _, drawn := p.linkAt[id]; what == "link" && drawn {
			p.choose(chosen{link: id})
			p.flyToLink(gtx.Now, id)
		} else if what == "node" && p.byID[id] != nil {
			p.choose(chosen{node: id})
			p.flyToDevice(gtx.Now, id)
		}
	}
}

// boardLayersRows is the list of the layers, what each found, and what of it
// needs looking at.
func (u *ui) boardLayersRows() []layout.Widget {
	p := &u.network.topo
	l := &p.layers
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{
		u.boardTitle("layers", tr.T("native.map.layers")),
		layout.Spacer{Height: 8}.Layout,
	}
	if len(p.shown().Layers) == 0 {
		rows = append(rows, th.Label(12, c.Muted, tr.T("native.map.layersHint")).Wrapped(6).Layout)
	}
	if quiet := p.silentLayers(); len(quiet) > 0 {
		rows = append(rows, layout.Spacer{Height: 8}.Layout,
			th.Label(12, c.Warn, tr.T("native.map.layersUnread", "count", len(quiet), "device", u.anon.shownTarget(p.labels, quiet[0]),
				"why", u.anon.shownText(l.wrong[quiet[0]]))).Wrapped(4).Layout)
	}
	rows = append(rows, layout.Spacer{Height: 8}.Layout)
	some := len(p.shown().Layers) > 0
	for _, y := range p.shown().offered() {
		name, hint, _ := u.layerWords(y.id)
		rows = append(rows, u.layerBox(y, name, hint))
		if !some {
			// What each draws is said while the person chooses, and by its tip alone
			// after: what the layers found is what matters then.
			rows = append(rows, th.Label(12, c.Muted, hint).Wrapped(3).Layout, layout.Spacer{Height: 8}.Layout)
		}
	}
	for _, y := range p.shown().offered() {
		if !p.shown().layer(y.id) {
			continue
		}
		name, _, none := u.layerWords(y.id)
		rows = append(rows, layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout,
			u.layerTitle(y, name))
		if l.folded[y.id] {
			continue
		}
		asked, having := p.layerAnswers(y.id)
		switch {
		case asked == 0 && l.stop == nil:
			rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, c.Muted, tr.T("native.map.layersNever")).Wrapped(3).Layout)
		case asked > 0 && having == 0:
			rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, c.Muted, none).Wrapped(4).Layout)
		}
		if at := l.read[layerOf{p.shown().ID, y.id}]; !at.IsZero() {
			rows = append(rows, layout.Spacer{Height: 2}.Layout,
				th.Label(12, c.Muted, tr.T("native.operations.readAt", "time", at.Format("15:04:05"))).Layout)
		}
		if having > 0 {
			rows = append(rows, u.layerRows(y.id)...)
		}
	}
	return rows
}

// layerBox switches a layer, and says what it draws when the pointer rests on it.
func (u *ui) layerBox(y mapLayer, name, hint string) layout.Widget {
	l := &u.network.topo.layers
	th := u.th
	box := func(gtx C) D {
		return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Checkbox(l.on[y.id], name).Layout),
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, y.icon, 16, th.C.Muted) }))
		})
	}
	return func(gtx C) D { return th.Tip(l.tips[y.id], hint).Layout(gtx, box) }
}

// layerTitle is over what a layer found, which it folds.
func (u *ui) layerTitle(y mapLayer, name string) layout.Widget {
	l := &u.network.topo.layers
	th := u.th
	fold := clickOf(l.folds, y.id)
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, y.icon, 16, th.C.Accent) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(14, th.C.Text, name).Bold().Layout),
			layout.Rigid(func(gtx C) D {
				way := "chevron-down"
				if l.folded[y.id] {
					way = "chevron-right"
				}
				return th.Button(fold, kit.Tertiary, "").WithIcon(way).Smaller().Layout(gtx)
			}))
	}
}

// eyeMark says beside a thing of a layer that it is the one shown.
func (u *ui) eyeMark(on bool) func(gtx C) D {
	return func(gtx C) D {
		if !on {
			return D{Size: image.Pt(gtx.Dp(14), gtx.Dp(14))}
		}
		return icon.Layout(gtx, "eye", 14, u.th.C.Accent)
	}
}

// layerAnswers is how many devices of the map were asked for a layer, and how
// many had something to say.
func (p *topoPage) layerAnswers(id string) (asked, having int) {
	if id == layerNets {
		return len(p.all.Nodes), len(p.nets)
	}
	for i := range p.all.Nodes {
		said, has := false, false
		for _, address := range p.asked[p.all.Nodes[i].ID] {
			if k := p.seen[address]; k != nil && k.Has(id) {
				said, has = true, has || !k.Nothing(id)
			}
		}
		if said {
			asked++
		}
		if has {
			having++
		}
	}
	return asked, having
}

// silentLayers are the devices that did not answer for the layers of the map
// shown, though they answered the map.
func (p *topoPage) silentLayers() []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(p.layers.wrong)), func(d string) bool {
		return p.answers[d] != "" || !slices.ContainsFunc(p.all.Nodes, func(n topology.Node) bool { return slices.Contains(p.asked[n.ID], d) })
	})
}
