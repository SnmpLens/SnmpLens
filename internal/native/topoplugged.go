package native

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"image"
	"image/color"
	"maps"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/oui"
	"SnmpLens/pkg/topology"
)

// The layer of everything that is plugged in: over each switch how many machines
// are on its ports, and, around the one that is chosen, those machines, whether
// they answer SNMP or not. A map with all of them would be one of computers.

const (
	// machineRing is how far from a device's edge its first machines are drawn,
	// machineStep how far they are from each other and one ring from the next, and
	// machineSize their radius, in units.
	machineRing, machineStep, machineSize = 24.0, 11.0, 3.6
	// machineGap is the part of a ring left for the name under the device.
	machineGap = 0.3
	// machinesSeen is the least size they are drawn at, in dp a unit.
	machinesSeen = 0.8
	// machinesDrawn is how many are drawn around a device, and machinesListed how
	// many are listed.
	machinesDrawn, machinesListed = 200, 80
	// namesAtOnce is how many names are asked of the DNS at a time.
	namesAtOnce = 1000
)

// machines is what the layer keeps.
type machines struct {
	found *topology.Machines
	// on are those of each device: on its ports, or behind it.
	on map[string][]*topology.Machine
	// names are those the DNS gave, "" for an address it has none for, and named
	// the machines they were asked for.
	names  map[netip.Addr]string
	named  *topology.Machines
	naming bool
	// tried is how each address answered when the person asked, nil for one that
	// did not, and trying the device whose machines are being asked.
	tried  map[netip.Addr]*ipscan.Host
	trying string
	stop   context.CancelFunc
	// try is the button that has them asked, of the device tryOn.
	try   widget.Clickable
	tip   kit.Tip
	tryOn string
	// dots are those drawn on the canvas, and over where the pointer is among
	// them.
	dots []machineDot
	over *f32.Point
}

// machineDot is one drawn at a place of the canvas, around the device on.
type machineDot struct {
	at f32.Point
	r  float32
	on string
	m  *topology.Machine
}

// dotAt is the one at a place of the canvas.
func (k *machines) dotAt(pos f32.Point) *machineDot {
	for i := range k.dots {
		if d := &k.dots[i]; length(pos.Sub(d.at)) <= 1.5*d.r {
			return d
		}
	}
	return nil
}

// drawMachines finds them, from what the devices of a map said. What is learnt on
// a port that leads to another switch is let go of: it is that one's to say, and
// there is far more of it than of the rest.
func (p *topoPage) drawMachines(g *topology.Graph, devices, at []string) {
	k := &p.plugged
	k.found = topology.MachinesOf(g, saidOf(p, devices, at, func(k *mapSeen) (*layers.Machines, int) {
		if k.Machines == nil {
			return nil, 0
		}
		return k.Machines, 1 + len(k.Machines.Ports)
	}))
	k.on = map[string][]*topology.Machine{}
	for i := range k.found.All {
		m := &k.found.All[i]
		k.on[m.Switch] = append(k.on[m.Switch], m)
		if m.Node != m.Switch {
			k.on[m.Node] = append(k.on[m.Node], m)
		}
	}
	for i, id := range at {
		ports, s := k.found.Onwards[id], p.seen[devices[i]]
		if len(ports) == 0 || s == nil || s.Machines == nil {
			continue
		}
		less, dropped := *s.Machines, false
		less.Ports = slices.Clone(less.Ports)
		for j := range less.Ports {
			if q := &less.Ports[j]; len(q.Learnt) > 0 && slices.Contains(ports, q.Index) {
				q.Count, q.Learnt, dropped = len(q.Learnt), nil, true
			}
		}
		if dropped {
			now := *s
			now.Machines = &less
			p.seen[devices[i]], p.seenDirty = &now, true
		}
	}
}

// nameMachines asks the DNS for the names of those that are not known yet.
func (u *ui) nameMachines() {
	k := &u.network.topo.plugged
	if k.found == nil || k.naming || k.named == k.found {
		return
	}
	k.named = k.found
	var ask []netip.Addr
	for i := range k.found.All {
		if list := k.found.All[i].Addresses; len(list) > 0 && len(ask) < namesAtOnce {
			if _, known := k.names[list[0]]; !known {
				ask = append(ask, list[0])
			}
		}
	}
	if len(ask) == 0 {
		return
	}
	k.naming = true
	src := u.app
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		got := src.NameMachines(ctx, ask)
		u.m.post(func() {
			k.naming = false
			if k.names == nil {
				k.names = map[netip.Addr]string{}
			}
			maps.Copy(k.names, got)
			if len(got) == namesAtOnce {
				k.named = nil // the others
			}
		})
	}()
}

// forget has the addresses the DNS had no name for asked again.
func (k *machines) forget() {
	for a, name := range k.names {
		if name == "" {
			delete(k.names, a)
		}
	}
	k.named = nil
}

// tryMachines asks each machine of a device whether it is there.
func (u *ui) tryMachines(id string) {
	k := &u.network.topo.plugged
	if k.stop != nil {
		was := k.trying
		k.stop()
		if k.stop, k.trying = nil, ""; was == id {
			return
		}
	}
	var ask []netip.Addr
	for _, m := range k.on[id] {
		if len(m.Addresses) > 0 {
			ask = append(ask, m.Addresses[0])
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	k.stop, k.trying = cancel, id
	if k.tried == nil {
		k.tried = map[netip.Addr]*ipscan.Host{}
	}
	for _, a := range ask {
		delete(k.tried, a)
	}
	src := u.app
	go func() {
		err := src.TryMachines(ctx, ask, func(h ipscan.Host) {
			u.m.post(func() { k.tried[h.Addr] = &h })
		})
		stopped := ctx.Err() != nil
		cancel()
		u.m.post(func() {
			if stopped {
				return // and something else may be asked by now
			}
			k.stop, k.trying = nil, ""
			if err != nil {
				u.failed(err)
				return
			}
			for _, a := range ask {
				if _, answered := k.tried[a]; !answered {
					k.tried[a] = nil
				}
			}
		})
	}()
}

// hostOf is how a machine answered, and whether it was asked.
func (k *machines) hostOf(m *topology.Machine) (host *ipscan.Host, asked bool) {
	if len(m.Addresses) == 0 {
		return nil, false
	}
	host, asked = k.tried[m.Addresses[0]]
	return host, asked
}

// machineName is what a machine is called: its name, or else its address, or what
// its card says.
func (u *ui) machineName(m *topology.Machine) string {
	if len(m.Addresses) == 0 {
		return u.anon.shownMac(m.MAC)
	}
	if name := u.network.topo.plugged.names[m.Addresses[0]]; name != "" {
		return u.anon.shownHost(name)
	}
	return u.anon.shownAddr(m.Addresses[0].String())
}

// makerWords says who made its card.
func (u *ui) makerWords(m *topology.Machine) string {
	if oui.Made(m.MAC) {
		return u.tr.T("native.map.machineMade")
	}
	return u.anon.shownVendor(oui.Maker(m.MAC))
}

// machineMatches says whether a machine is the one looked for, by its name, its
// addresses, that of its card however it is written, or its maker.
func (u *ui) machineMatches(m *topology.Machine, text string) bool {
	if text == "" {
		return false
	}
	has := func(s string) bool { return s != "" && strings.Contains(strings.ToLower(s), text) }
	if u.anon.on {
		return has(u.machineName(m))
	}
	bare := strings.NewReplacer(":", "", "-", "", ".", "")
	if card := bare.Replace(text); len(card) >= 4 && strings.Contains(bare.Replace(m.MAC), card) {
		return true
	}
	return has(oui.Maker(m.MAC)) || slices.ContainsFunc(m.Addresses, func(a netip.Addr) bool {
		return has(a.String()) || has(u.network.topo.plugged.names[a])
	})
}

// findText is what is typed to find something on the map.
func (p *topoPage) findText() string { return strings.ToLower(strings.TrimSpace(p.find.Text())) }

// holdsMachine says whether one of those plugged into a device is the one looked
// for.
func (u *ui) holdsMachine(id, text string) bool {
	return slices.ContainsFunc(u.network.topo.plugged.on[id], func(m *topology.Machine) bool { return m.Switch == id && u.machineMatches(m, text) })
}

// drawnMachines are those to draw, around the device each is on: of the switch
// that is lit, or of the device chosen.
func (p *topoPage) drawnMachines() map[string][]*topology.Machine {
	id := ""
	switch {
	case p.plugged.found == nil:
	case p.layers.spot.layer == layers.Plugged:
		id = p.layers.spot.id
	case p.lit == nil:
		id = p.selected
	}
	if id == "" || len(p.plugged.on[id]) == 0 {
		return nil
	}
	out := map[string][]*topology.Machine{}
	for _, m := range p.plugged.on[id] {
		if at := p.drawnAs(m.Node); at != "" && !isFold(at) {
			out[at] = append(out[at], m)
		}
	}
	return out
}

func (p *topoPage) spotMachines(id string) *spotted {
	if len(p.plugged.on[id]) == 0 {
		return nil
	}
	on := &spotted{nodes: map[string]bool{id: true}, links: map[string]bool{}}
	for _, m := range p.plugged.on[id] {
		on.nodes[m.Node] = true
	}
	return on
}

func (u *ui) machineSpotWords() string {
	p := &u.network.topo
	id := p.layers.spot.id
	return u.tr.T("native.map.machinesShown", "device", p.label(id, &u.anon), "count", len(p.plugged.on[id]))
}

// machinePlaces is where n machines are around a device of radius r: on rings
// that leave its name in view, each from the top and as much on one side as on the
// other.
func machinePlaces(n int, r float64) (rings [][]topoPoint) {
	for at := r + machineRing; n > 0; at += machineStep {
		on := min(n, max(int(2*math.Pi*(1-machineGap)*at/machineStep), 1))
		step := machineStep / at
		ring := make([]topoPoint, on)
		for i := range ring {
			sin, cos := math.Sincos(-math.Pi/2 + step*(float64(i)-float64(on-1)/2))
			ring[i] = topoPoint{X: at * cos, Y: at * sin}
		}
		rings, n = append(rings, ring), n-on
	}
	return rings
}

// machineColour is a machine's: whether it answered, or its VLAN when those are
// shown.
func (u *ui) machineColour(m *topology.Machine) color.NRGBA {
	p := &u.network.topo
	c := u.th.C
	host, asked := p.plugged.hostOf(m)
	switch {
	case host != nil:
		return c.Good
	case asked:
		return c.Muted
	case p.shown().layer(layers.Vlans) && m.VLAN > 0 && len(p.vlans) > 0:
		return p.vlanColour(m.VLAN, c)
	}
	return c.TextLight
}

// drawPlugged draws the machines around the devices they are on, over the rest and
// large enough to be told apart however far the map is seen from. taken is where
// something is written.
func (u *ui) drawPlugged(gtx C, at func(topoPoint) f32.Point, unit float32, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	text := p.findText()
	none := len(p.plugged.dots) == 0
	p.plugged.dots = p.plugged.dots[:0]
	for id, list := range p.drawnMachines() {
		o := at(p.motion.at(id, gtx.Now))
		r := p.drawnRadius(id, unit)
		unit := max(unit, machinesSeen*p.dp)
		place := func(q topoPoint) f32.Point { return f32.Pt(o.X+float32(q.X)*unit, o.Y+float32(q.Y)*unit) }
		disc := func(q f32.Point, r float32, col color.NRGBA) {
			paint.FillShape(gtx.Ops, col, clip.Ellipse{Min: q.Sub(f32.Pt(r, r)).Round(), Max: q.Add(f32.Pt(r, r)).Round()}.Op(gtx.Ops))
		}
		rings := machinePlaces(min(len(list), machinesDrawn), float64(r/unit))
		// What they are on hides the rest of the map: first all of its edge.
		for _, back := range []struct {
			wider float32
			col   color.NRGBA
		}{{2 * p.dp, c.Border}, {0, c.Card}} {
			for _, ring := range rings {
				width := (machineStep+1)*unit + back.wider
				if len(ring) == 1 {
					disc(place(ring[0]), width/2, back.col)
					continue
				}
				var path clip.Path
				path.Begin(gtx.Ops)
				path.MoveTo(place(ring[0]))
				for _, q := range ring[1:] {
					path.LineTo(place(q))
				}
				paint.FillShape(gtx.Ops, back.col, clip.Stroke{Path: path.End(), Width: width}.Op())
			}
		}
		i := 0
		for _, ring := range rings {
			for _, q := range ring {
				o, m := place(q), list[i]
				col := u.machineColour(m)
				if u.machineMatches(m, text) {
					disc(o, 1.5*machineSize*unit, c.Fill)
					col = c.OnFill
				}
				disc(o, machineSize*unit, col)
				p.plugged.dots = append(p.plugged.dots, machineDot{at: o, r: machineSize * unit, on: id, m: m})
				i++
			}
		}
		edge := r + (machineRing+machineStep*float32(len(rings)))*unit
		taken = append(taken, image.Rectangle{Min: o.Sub(f32.Pt(edge, edge)).Round(), Max: f32.Pt(o.X+edge, o.Y+r).Round()})
	}
	if none && len(p.plugged.dots) > 0 {
		gtx.Execute(op.InvalidateCmd{}) // for the pointer to be followed from now
	}
	return taken
}

// drawPointed says which machine the pointer is on.
func (u *ui) drawPointed(gtx C, size image.Point) {
	p := &u.network.topo
	th, c := u.th, u.th.C
	if p.plugged.over == nil || p.drag != nil {
		return
	}
	d := p.plugged.dotAt(*p.plugged.over)
	if d == nil {
		return
	}
	lines := []layout.FlexChild{layout.Rigid(th.Label(13, c.Text, u.machineName(d.m)).Bold().Layout)}
	about := d.m.Port
	if d.m.VLAN > 0 {
		about += " · VLAN " + strconv.Itoa(d.m.VLAN)
	}
	lines = append(lines, layout.Rigid(th.Label(12, c.TextLight, about).Layout))
	if maker := u.makerWords(d.m); maker != "" {
		lines = append(lines, layout.Rigid(th.Label(12, c.Muted, maker).Layout))
	}
	m := op.Record(gtx.Ops)
	gtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(mapDetails), size.Y)}
	dims := layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...) })
	call := m.Stop()
	// Over it, or under where there is no room.
	x := min(max(int(d.at.X)-dims.Size.X/2, 0), max(size.X-dims.Size.X, 0))
	y := int(d.at.Y-3*d.r) - dims.Size.Y
	if y < 0 {
		y = int(d.at.Y + 3*d.r)
	}
	box := image.Rectangle{Max: dims.Size}.Add(image.Pt(x, y))
	kit.Fill(gtx, c.Card, box, gtx.Dp(6))
	kit.Outline(gtx, c.BorderHover, box, gtx.Dp(6), gtx.Dp(1))
	defer op.Offset(box.Min).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// svgPlugged is the same in an SVG file.
func (u *ui) svgPlugged(b *strings.Builder) {
	p := &u.network.topo
	c := u.th.C
	hex := func(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	for id, list := range p.drawnMachines() {
		o := p.pos[id]
		rings := machinePlaces(min(len(list), machinesDrawn), p.radiusOf(id))
		for _, back := range []struct {
			width float64
			col   color.NRGBA
		}{{machineStep + 3, c.Border}, {machineStep + 1, c.Card}} {
			for _, ring := range rings {
				var line strings.Builder
				for _, q := range ring {
					fmt.Fprintf(&line, "%.2f,%.2f ", o.X+q.X, o.Y+q.Y)
				}
				if len(ring) == 1 { // which has a length, or it would have no end to round
					fmt.Fprintf(&line, "%.2f,%.2f", o.X+ring[0].X+0.01, o.Y+ring[0].Y)
				}
				fmt.Fprintf(b, `<polyline points="%s" fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round"/>`+"\n",
					strings.TrimSpace(line.String()), hex(back.col), back.width)
			}
		}
		i := 0
		for _, ring := range rings {
			for _, q := range ring {
				m := list[i]
				fmt.Fprintf(b, `<circle cx="%.2f" cy="%.2f" r="%.1f" fill="%s"><title>%s</title></circle>`+"\n",
					o.X+q.X, o.Y+q.Y, machineSize, hex(u.machineColour(m)), html.EscapeString(u.machineName(m)+" · "+m.Port))
				i++
			}
		}
	}
}

// machineBadges is how many are on a switch, or behind what passes several on.
func (u *ui) machineBadges(n *topology.Node) []mapBadge {
	p := &u.network.topo
	k := &p.plugged
	if k.found == nil {
		return nil
	}
	many := len(k.on[n.ID])
	if slices.ContainsFunc(k.dots, func(d machineDot) bool { return d.on == n.ID }) {
		return nil // they are there
	}
	if many == 0 || n.Kind != "switch" && many < 2 || p.layers.spot.layer != "" && p.layers.spot.layer != layers.Plugged {
		return nil
	}
	col := u.th.C.TextLight
	if slices.ContainsFunc(k.found.Crowds, func(w topology.Crowd) bool { return w.Switch == n.ID }) {
		col = u.th.C.Warn
	}
	return []mapBadge{{u.tr.T("native.map.machines", "count", many), col}}
}

// machineLayerRows is what the layer found: the ports with a crowd, then the
// switches with the most.
func (u *ui) machineLayerRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	k := &p.plugged
	if k.found == nil {
		return nil
	}
	var rows []layout.Widget
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	var order []string
	for i := range p.all.Nodes {
		if id := p.all.Nodes[i].ID; slices.ContainsFunc(k.on[id], func(m *topology.Machine) bool { return m.Switch == id }) {
			order = append(order, id)
		}
	}
	add(6, th.Label(13, c.Text, tr.T("native.map.machinesOn", "count", len(k.found.All), "switches", len(order))).Bold().Wrapped(2).Layout)
	add(2, th.Label(12, c.Muted, tr.T("native.map.machinesFind")).Wrapped(4).Layout)
	add(4, layout.Spacer{}.Layout)
	if n := len(k.found.Crowds); n > 0 {
		add(4, func(gtx C) D { return th.Stated(gtx, kit.StateWarn, tr.T("native.map.machinesCrowds", "count", n), 13) })
		add(2, th.Label(12, c.TextLight, tr.T("native.map.machinesCrowdWhy")).Wrapped(5).Layout)
		for i := range k.found.Crowds[:min(n, rowsListed)] {
			w := &k.found.Crowds[i]
			name := p.label(w.Switch, &u.anon) + " · " + w.Port
			if !w.Listed {
				// More than are kept: the switch has nothing to show of them.
				add(4, th.Label(13, c.Text, name).Wrapped(2).Layout)
				add(0, th.Label(12, c.Muted, tr.T("native.map.machines", "count", w.Count)).Layout)
				continue
			}
			add(0, func(gtx C) D {
				return u.spotLine(gtx, layers.Plugged, w.Switch, nil, name, "", kit.StateUnknown, w.Count)
			})
		}
		add(8, layout.Spacer{}.Layout)
	}
	slices.SortStableFunc(order, func(a, b string) int { return cmp.Compare(len(k.on[b]), len(k.on[a])) })
	for _, id := range order[:min(len(order), rowsListed)] {
		add(0, func(gtx C) D {
			return u.spotLine(gtx, layers.Plugged, id, nil, p.label(id, &u.anon), "", kit.StateUnknown, len(k.on[id]))
		})
	}
	if more := len(order) - rowsListed; more > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// machineLegend says what the points around a device are.
func (u *ui) machineLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	c, tr := u.th.C, u.tr
	drawn := p.drawnMachines()
	if len(drawn) == 0 {
		return nil
	}
	dot := func(col color.NRGBA) func(gtx C) D { return func(gtx C) D { return u.th.Mark(gtx, col, 8) } }
	answered, mute, other := false, false, false
	for _, list := range drawn {
		for _, m := range list {
			host, asked := p.plugged.hostOf(m)
			answered, mute, other = answered || host != nil, mute || asked && host == nil, other || !asked
		}
	}
	var out []func(C) D
	if other {
		out = append(out, legend(dot(c.TextLight), tr.T("native.map.machineOne")))
	}
	if answered {
		out = append(out, legend(dot(c.Good), tr.T("native.map.machineAnswers")))
	}
	if mute {
		out = append(out, legend(dot(c.Muted), tr.T("native.map.machineMute")))
	}
	return out
}

// machineServices are what the ports a machine is tried on are for.
var machineServices = map[int]string{22: "SSH", 80: "HTTP", 443: "HTTPS", 445: "SMB", 554: "RTSP", 3389: "RDP", 5060: "SIP", 9100: "JetDirect"}

// machineRow is one of them in the details of the device it is on.
func (u *ui) machineRow(m *topology.Machine, found bool) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		name := u.machineName(m)
		title := th.Label(13, c.Text, name).Wrapped(2)
		if found {
			title = th.Label(13, c.Accent, name).Bold().Wrapped(2)
		}
		lines := []layout.FlexChild{layout.Rigid(title.Layout)}
		for _, a := range m.Addresses[:min(len(m.Addresses), 2)] {
			if shown := u.anon.shownAddr(a.String()); shown != name {
				lines = append(lines, layout.Rigid(th.Code(12, c.TextLight, shown).Layout))
			}
		}
		if mac := u.anon.shownMac(m.MAC); mac != name {
			lines = append(lines, layout.Rigid(th.Code(12, c.TextLight, mac).Layout))
		}
		if maker := u.makerWords(m); maker != "" {
			lines = append(lines, layout.Rigid(th.Label(12, c.Muted, maker).Wrapped(2).Layout))
		}
		where := []layout.FlexChild{layout.Rigid(th.Code(12, c.TextLight, m.Port).Layout)}
		if m.VLAN > 0 {
			where = append(where, layout.Rigid(th.Label(12, c.Muted, "VLAN "+strconv.Itoa(m.VLAN)).Layout))
		}
		if host, asked := p.plugged.hostOf(m); host != nil {
			said := []string{tr.T("native.map.machineAnswers")}
			for _, port := range host.Ports {
				said = append(said, cmp.Or(machineServices[port], strconv.Itoa(port)))
			}
			lines = append(lines, layout.Rigid(func(gtx C) D { return th.Stated(gtx, kit.StateGood, strings.Join(said, " · "), 12) }))
		} else if asked {
			lines = append(lines, layout.Rigid(th.Label(12, c.Muted, tr.T("native.map.machineMute")).Layout))
		}
		return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 5, Right: 8}.Layout(gtx, func(gtx C) D { return th.Mark(gtx, u.machineColour(m), 7) })
				}),
				layout.Flexed(1, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx C) D { return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx, where...) }))
		})
	}
}

// machinesOfDevice are those on a switch's ports, or behind a device that passes
// them on: the ones looked for first.
func (u *ui) machinesOfDevice(n *topology.Node) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	k := &p.plugged
	list := slices.Clone(k.on[n.ID])
	if k.found == nil || len(list) == 0 {
		return nil
	}
	text := p.findText()
	slices.SortStableFunc(list, func(a, b *topology.Machine) int {
		return cmp.Or(-compareBool(u.machineMatches(a, text), u.machineMatches(b, text)), cmp.Compare(a.Index, b.Index))
	})
	title := tr.T("native.map.machinesHere", "count", len(list))
	if n.Kind != "switch" {
		title = tr.T("native.map.machinesBehind", "count", len(list))
	}
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout,
		th.Label(12, c.Muted, title).Layout}
	if slices.ContainsFunc(list, func(m *topology.Machine) bool { return len(m.Addresses) > 0 }) {
		p.plugged.tryOn = n.ID
		word, glyph := tr.T("native.map.machinesTry"), "activity"
		if k.trying == n.ID {
			word, glyph = tr.T("native.map.machinesTrying"), "x"
		}
		rows = append(rows, layout.Spacer{Height: 6}.Layout, func(gtx C) D {
			b := th.Button(&k.try, kit.Secondary, word).WithIcon(glyph).Smaller()
			if !u.operatesAll() {
				return u.forWhole(&k.try, b)(gtx)
			}
			return th.Tip(&k.tip, tr.T("native.map.machinesTryHint")).Layout(gtx, b.Layout)
		}, layout.Spacer{Height: 4}.Layout)
	}
	for _, m := range list[:min(len(list), machinesListed)] {
		rows = append(rows, u.machineRow(m, u.machineMatches(m, text)))
	}
	if more := len(list) - machinesListed; more > 0 {
		rows = append(rows, layout.Spacer{Height: 4}.Layout, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// machinesUpdate asks for the names, and reads the button of the details.
func (u *ui) machinesUpdate(gtx C) {
	p := &u.network.topo
	k := &p.plugged
	if !p.shown().layer(layers.Plugged) {
		return
	}
	u.nameMachines()
	if k.try.Clicked(gtx) && k.tryOn != "" {
		u.tryMachines(k.tryOn)
	}
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}
