package native

import (
	"context"
	"maps"
	"slices"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/vpn"
)

// The layers of a map (design/map-layers.md): what is drawn over the links, each
// asked of the devices for as long as it is on, and only then. topovpn.go is the
// first of them.

// The layers, as a map keeps them.
const layerVPN = "vpn"

var mapLayerIDs = []string{layerVPN}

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

	stop  context.CancelFunc
	round int
	// done and total are how far the reading under way is.
	done, total int
	// now is a map whose layers are asked for by the person: every device is,
	// those that had nothing to say too.
	now string
	// read is when each map's were last read.
	read map[string]time.Time
	// counts has the last reading of each device, rates what went through each
	// of its tunnels since the one before, and wrong why it did not answer.
	counts map[string]app.LayerReading
	rates  map[string]map[string]vpn.Rate
	wrong  map[string]string
	// first says that something was counted for the first time: what goes
	// through it comes with the next reading.
	first bool

	vpnRows           map[string]*widget.Clickable
	vpnGo, vpnAlone   widget.Clickable
	vpnView, vpnBoard widget.Clickable
}

// layer says whether a map shows one.
func (m *netMap) layer(id string) bool { return slices.Contains(m.Layers, id) }

func (l *mapLayers) ensure() {
	if l.on != nil {
		return
	}
	l.on, l.read = map[string]*widget.Bool{}, map[string]time.Time{}
	for _, id := range mapLayerIDs {
		l.on[id] = new(widget.Bool)
	}
	l.counts, l.rates, l.wrong = map[string]app.LayerReading{}, map[string]map[string]vpn.Rate{}, map[string]string{}
	l.vpnRows = map[string]*widget.Clickable{}
}

// giveUp ends the reading under way.
func (l *mapLayers) giveUp() {
	if l.stop != nil {
		l.stop()
		l.stop = nil
	}
	l.round++
	l.done, l.total = 0, 0
}

// setLayer shows a layer, or does not any more.
func (p *topoPage) setLayer(id string, on bool) {
	m := p.shown()
	if m.layer(id) == on {
		return
	}
	p.layers.giveUp()
	if m.Layers = slices.DeleteFunc(m.Layers, func(o string) bool { return o == id }); on {
		m.Layers = append(m.Layers, id)
		p.layers.now = m.ID
		if p.reading == nil && !slices.ContainsFunc(p.devicesOf(m), func(d string) bool { return p.seen[d] != nil }) {
			p.askNow = m.ID // nothing is known of the devices a layer is drawn on
		}
	}
	p.stale, p.flow.stale = true, true
	p.touch(0)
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
	for _, id := range mapLayerIDs {
		if b := l.on[id]; b.Update(gtx) {
			p.setLayer(id, b.Value)
		} else {
			b.Value = m.layer(id)
		}
	}
	u.vpnLayerUpdate(gtx)
	if len(m.Layers) == 0 || p.graph == nil || !p.adopted || p.reading != nil || p.askNow == m.ID || l.stop != nil {
		return
	}
	last, asked, counted := l.read[m.ID], l.now == m.ID, false
	due := last.Add(layersEvery)
	switch {
	case asked:
		due = time.Time{}
	case p.ended[m.ID].After(last):
	case m.Traffic:
		if counted = !last.IsZero(); counted {
			if due = last.Add(countsEvery); l.first {
				due = last.Add(trafficFirst)
			}
		}
	default:
		return
	}
	if gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	devices := p.layerDevices(m, asked, counted)
	if asked {
		l.now = ""
	}
	if len(devices) == 0 {
		if l.read[m.ID] = gtx.Now; counted {
			// Nothing counts what it carries: the map's rounds are enough.
			l.read[m.ID] = gtx.Now.Add(layersEvery)
		}
		return
	}
	u.readLayers(m, devices)
}

// layerDevices are the devices to ask for the layers of a map: not those that
// did not answer the map, nor, unless the person asks, those that have nothing
// to say. counted leaves those that count what they carry.
func (p *topoPage) layerDevices(m *netMap, all, counted bool) []string {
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
		if k == nil || k.VPN == nil {
			return counted
		}
		if counted {
			return !countsTunnels(k.VPN)
		}
		return !all && k.VPN.Family == ""
	})
}

// countsTunnels says that a device counts what its tunnels carry.
func countsTunnels(s *vpn.Summary) bool {
	return slices.ContainsFunc(s.Lines, func(l vpn.Line) bool { return l.In != nil && l.Out != nil && l.Gone.IsZero() })
}

func (u *ui) readLayers(m *netMap, devices []string) {
	p := &u.network.topo
	l := &p.layers
	l.giveUp()
	ctx, cancel := context.WithCancel(context.Background())
	l.stop, l.total = cancel, len(devices)
	round, id, src := l.round, m.ID, u.app
	ask := app.LayerRound{Devices: devices, VPN: m.layer(layerVPN)}
	go func() {
		got, err := src.ReadLayers(ctx, ask, func(done, _ int) {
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
			l.stop, l.done, l.total = nil, 0, 0
			l.read[id] = time.Now()
			if err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
				return
			}
			p.layersRead(got)
		})
	}()
}

// layersRead is what the devices said for the layers.
func (p *topoPage) layersRead(got map[string]app.LayerReading) {
	l := &p.layers
	l.first = false
	for device, r := range got {
		if r.VPN == nil {
			l.wrong[device] = r.Wrong
			continue
		}
		delete(l.wrong, device)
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
		if k := p.seen[device]; k != nil {
			r.VPN.Since(k.VPN, r.At)
			p.seen[device] = &mapSeen{k.Sighting, k.At, r.VPN}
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
	if m.layer(layerVPN) {
		said := map[string]*vpn.Summary{}
		for i, id := range at {
			// A device asked at two addresses says it twice.
			if k := p.seen[devices[i]]; k != nil && k.VPN != nil && (said[id] == nil || len(k.VPN.Lines) > len(said[id].Lines)) {
				said[id] = k.VPN
			}
		}
		topology.AddTunnels(g, said, p.addresses, !m.HideHeard)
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
		th.Label(12, c.Muted, tr.T("native.map.layersHint")).Wrapped(6).Layout,
		layout.Spacer{Height: 12}.Layout,
		th.Checkbox(l.on[layerVPN], tr.T("native.map.vpn")).Layout,
		layout.Spacer{Height: 4}.Layout,
		th.Label(12, c.Muted, tr.T("native.map.vpnHint")).Wrapped(8).Layout,
	}
	if l.stop != nil {
		rows = append(rows, layout.Spacer{Height: 8}.Layout,
			th.Label(12, c.TextLight, tr.T("native.map.layersReading", "done", l.done, "total", l.total)).Layout)
	}
	if p.shown().layer(layerVPN) {
		rows = append(rows, u.vpnLayerRows()...)
	}
	return rows
}

// silentLayers are the devices that did not answer for the layers of the map
// shown, though they answered the map.
func (p *topoPage) silentLayers() []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(p.layers.wrong)), func(d string) bool {
		return p.answers[d] != "" || !slices.ContainsFunc(p.all.Nodes, func(n topology.Node) bool { return slices.Contains(p.asked[n.ID], d) })
	})
}
