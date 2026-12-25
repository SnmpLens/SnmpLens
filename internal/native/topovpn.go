package native

import (
	"cmp"
	"fmt"
	"html"
	"image"
	"image/color"
	"slices"
	"strings"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
	"SnmpLens/pkg/vpn"
)

// The VPN layer: a tunnel is a tube from one device to the other, or to the
// gateway it is with when that is no device of the map.

const (
	// tubeWide is how wide a tunnel is drawn, in units, and tubeRail each of the
	// two lines along it.
	tubeWide, tubeRail = 6.0, 1.1
	// tunnelsListed is how many tunnels, or lines of one, are listed.
	tunnelsListed = 40
	// tunnelNetworks is how many of the networks of a line are written.
	tunnelNetworks = 6
)

// vpnColour is the tunnels' own: neither a state's nor how full a link is.
func vpnColour(c kit.Colours) color.NRGBA {
	if c.Dark {
		return kit.RGB(0xc77dff)
	}
	return kit.RGB(0x8e24aa)
}

// tunnelStyle is a tunnel's colour, and its dash and gap when nothing goes
// through it, or nobody says that anything does.
func tunnelStyle(l *topology.Link, c kit.Colours) (col color.NRGBA, dash, gap float32) {
	switch {
	case l.Lost:
		return linkStyle(topology.Link{Lost: true}, c)
	case l.Tunnel.Health == vpn.Works:
		return vpnColour(c), 0, 0
	case l.Tunnel.Health == vpn.Partly:
		return c.Warn, 0, 0
	case l.Tunnel.Health == vpn.Stopped:
		return c.Bad, 7, 5
	case l.Tunnel.Health == vpn.Unlisted:
		return c.Muted, 7, 5
	}
	return kit.Mix(vpnColour(c), c.Muted, 0.5), 2.5, 3.5
}

// tube draws a tunnel: two lines along it, and what is between them when it
// carries something.
func tube(lines *topoLines, l *topology.Link, c kit.Colours, a, b f32.Point, unit, thick float32, there float64) {
	d := b.Sub(a)
	whole := length(d)
	if whole == 0 {
		return
	}
	col, dash, gap := tunnelStyle(l, c)
	rail := max(tubeRail*thick, 1)
	side := f32.Pt(-d.Y, d.X).Mul((tubeWide*thick - rail) / 2 / whole)
	if dash == 0 {
		lines.add(a, b, tubeWide*thick, faded(kit.Mix(col, c.Bg, 0.22), there), 0, 0)
	}
	for _, s := range []f32.Point{side, side.Mul(-1)} {
		lines.add(a.Add(s), b.Add(s), rail, faded(col, there), dash*max(unit, thick), gap*max(unit, thick))
	}
}

// tunnelRate is what goes through a tunnel, counted by the end that counts it.
func (p *topoPage) tunnelRate(l *topology.Link) linkRate {
	var out linkRate
	at := func(id string, lines []vpn.Line) (rate vpn.Rate, known bool) {
		for _, address := range p.asked[id] {
			rates := p.layers.rates[address]
			for i := range lines {
				if r, ok := rates[lines[i].Key()]; ok {
					rate.In, rate.Out, known = rate.In+r.In, rate.Out+r.Out, true
				}
			}
			if known {
				return rate, true
			}
		}
		return rate, false
	}
	r, known := at(l.A, l.Tunnel.AtA)
	if !known {
		if r, known = at(l.B, l.Tunnel.AtB); !known {
			return out
		}
		r.In, r.Out = r.Out, r.In
	}
	out.known, out.there, out.back = true, traffic.Flow{Bits: &r.Out}, traffic.Flow{Bits: &r.In}
	return out
}

// farEnd says that a node is what a tunnel leads to, and no device of the map.
func farEnd(kind string) bool {
	return kind == topology.KindGateway || kind == topology.KindClients || kind == topology.KindGateways
}

// nameFar is the name of a node several are drawn as.
func (u *ui) nameFar(n *topology.Node) string {
	switch n.Kind {
	case topology.KindClients:
		return u.tr.T("native.map.vpnClients", "count", n.Many)
	case topology.KindGateways:
		return u.tr.T("native.map.vpnGateways", "count", n.Many)
	}
	return n.Name
}

// vpnState is how a tunnel is, in words, and its colour.
func (u *ui) vpnState(h vpn.Health) (string, kit.State) {
	switch h {
	case vpn.Works:
		return u.tr.T("native.map.vpnWorks"), kit.StateGood
	case vpn.Partly:
		return u.tr.T("native.map.vpnPartly"), kit.StateWarn
	case vpn.Stopped:
		return u.tr.T("native.map.vpnStopped"), kit.StateBad
	case vpn.Unlisted:
		return u.tr.T("native.map.vpnUnlisted"), kit.StateUnknown
	}
	return u.tr.T("native.map.vpnUntold"), kit.StateUnknown
}

// tunnelsOf are the places of the tunnels among the links, those that need
// looking at first.
func tunnelsOf(g *topology.Graph) []int {
	var out []int
	for i := range g.Links {
		if g.Links[i].Tunnel != nil {
			out = append(out, i)
		}
	}
	rank := []int{vpn.Stopped: 0, vpn.Partly: 1, vpn.Unlisted: 2, vpn.Untold: 3, vpn.Works: 4}
	slices.SortStableFunc(out, func(i, j int) int {
		a, b := &g.Links[i], &g.Links[j]
		return cmp.Or(rank[a.Tunnel.Health]-rank[b.Tunnel.Health], cmp.Compare(a.A, b.A), cmp.Compare(a.B, b.B))
	})
	return out
}

// vpnLegend is what each tube means, of those there are.
func (u *ui) vpnLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	tr, c := u.tr, u.th.C
	counts := map[vpn.Health]int{}
	for i := range p.all.Links {
		if t := p.all.Links[i].Tunnel; t != nil {
			counts[t.Health]++
		}
	}
	mark := func(h vpn.Health) func(gtx C) D {
		return func(gtx C) D {
			w, h2, k := gtx.Dp(24), gtx.Dp(16), float32(gtx.Dp(1))
			lines := topoLines{seen: f32.Pt(float32(w), float32(h2))}
			l := topology.Link{Tunnel: &topology.Tunnel{Health: h}}
			tube(&lines, &l, c, f32.Pt(k, float32(h2)/2), f32.Pt(float32(w)-k, float32(h2)/2), 0.8*k, 1.1*k, 1)
			lines.draw(gtx)
			return D{Size: image.Pt(w, h2)}
		}
	}
	var out []func(C) D
	for _, s := range []struct {
		h    vpn.Health
		word string
	}{{vpn.Works, tr.T("native.map.vpnCountUp", "count", counts[vpn.Works])}, {vpn.Partly, tr.T("native.map.vpnCountPartly", "count", counts[vpn.Partly])},
		{vpn.Stopped, tr.T("native.map.vpnCountDown", "count", counts[vpn.Stopped])}, {vpn.Unlisted, tr.T("native.map.vpnCountUnlisted", "count", counts[vpn.Unlisted])},
		{vpn.Untold, tr.T("native.map.vpnCountUntold", "count", counts[vpn.Untold])}} {
		if counts[s.h] > 0 {
			out = append(out, legend(mark(s.h), s.word))
		}
	}
	return out
}

// vpnLayerRows is what the layer found: how many devices have tunnels, and the
// tunnels.
func (u *ui) vpnLayerRows() []layout.Widget {
	p := &u.network.topo
	l := &p.layers
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.Widget
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	having, asked := 0, 0
	for i := range p.all.Nodes {
		said := false
		for _, address := range p.asked[p.all.Nodes[i].ID] {
			if k := p.seen[address]; k != nil && k.VPN != nil {
				if said = true; k.VPN.Family != "" {
					having++
					break
				}
			}
		}
		if said {
			asked++
		}
	}
	found := tunnelsOf(p.all)
	switch {
	case asked == 0 && l.stop == nil:
		add(8, th.Label(12, c.Muted, tr.T("native.map.layersNever")).Wrapped(3).Layout)
	case asked > 0 && having == 0:
		add(8, th.Label(12, c.Muted, tr.T("native.map.vpnNobody")).Wrapped(4).Layout)
	case asked > 0 && len(found) == 0:
		add(8, th.Label(12, c.Muted, tr.T("native.map.vpnNone", "count", having)).Wrapped(4).Layout)
	}
	if at := l.read[p.shown().ID]; !at.IsZero() && l.stop == nil {
		add(6, th.Label(12, c.Muted, tr.T("native.operations.readAt", "time", at.Format("15:04:05"))).Layout)
	}
	if quiet := p.silentLayers(); len(quiet) > 0 {
		add(6, th.Label(12, c.Warn, tr.T("native.map.layersUnread", "count", len(quiet), "device", u.anon.shownTarget(p.labels, quiet[0]),
			"why", u.anon.shownText(l.wrong[quiet[0]]))).Wrapped(4).Layout)
	}
	if len(found) == 0 {
		return rows
	}
	add(10, func(gtx C) D { return th.Rule(gtx) })
	for _, i := range found[:min(len(found), tunnelsListed)] {
		add(2, u.tunnelRow(&p.all.Links[i]))
	}
	if more := len(found) - tunnelsListed; more > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// tunnelRow is a tunnel in a list: between whom, and how it is.
func (u *ui) tunnelRow(l *topology.Link) layout.Widget {
	p := &u.network.topo
	th := u.th
	c := th.C
	key := linkKey(*l)
	click := clickOf(p.layers.vpnRows, key)
	word, state := u.vpnState(l.Tunnel.Health)
	if l.Lost {
		word, state = u.tr.T("native.map.lost"), kit.StateBad
	}
	return func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			return u.mapRow(gtx, click, chosen{link: key}, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, c.Text, p.label(l.A, &u.anon)+" — "+p.label(l.B, &u.anon)).Wrapped(2).Layout),
					layout.Rigid(func(gtx C) D { return th.Stated(gtx, state, word, 12) }))
			})
		})
	}
}

// vpnLayerUpdate reads the list of the tunnels, and what is asked of the one
// described.
func (u *ui) vpnLayerUpdate(gtx C) {
	p := &u.network.topo
	l := &p.layers
	for key, click := range l.vpnRows {
		if click.Clicked(gtx) {
			if _, drawn := p.linkAt[key]; drawn {
				p.choose(chosen{link: key})
				p.flyToLink(gtx.Now, key)
			}
		}
	}
	link, _, ok := p.linkNow()
	if !ok || link.Tunnel == nil {
		return
	}
	if l.vpnGo.Clicked(gtx) {
		p.flyToLink(gtx.Now, p.link)
	}
	if l.vpnAlone.Clicked(gtx) {
		p.isolate(isolation{kind: aloneLink, id: p.link})
	}
	if l.vpnView.Clicked(gtx) {
		u.showVPNOf(link)
	}
	if l.vpnBoard.Clicked(gtx) {
		p.openBoard(boardLayers)
	}
}

// showVPNOf goes to the VPN view, on the devices at the ends of a tunnel.
func (u *ui) showVPNOf(l topology.Link) {
	p := &u.network.topo
	var devices []string
	for _, id := range []string{l.A, l.B} {
		if asked := p.asked[id]; len(asked) > 0 && slices.Contains(p.targets, asked[0]) {
			devices = append(devices, asked[0])
		}
	}
	if len(devices) == 0 {
		return
	}
	u.readVPNOf(devices)
}

// tunnelDetails is a tunnel: its ends, how it is, and what each of them says.
func (u *ui) tunnelDetails(l topology.Link) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c, t := th.C, l.Tunnel
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "shield", 16, vpnColour(c)) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(14, c.Text, tr.T("native.map.vpnTunnel")).Bold().Layout))
	}, layout.Spacer{Height: 6}.Layout}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	for _, id := range []string{l.A, l.B} {
		add(0, u.mapDeviceRow(id))
	}
	word, state := u.vpnState(t.Health)
	add(8, func(gtx C) D { return th.Stated(gtx, state, word, 13) })
	switch {
	case l.Lost:
		add(4, th.Label(12, c.Bad, tr.T("native.map.lost")).Layout)
	case t.Disagree:
		add(4, th.Label(12, c.Warn, tr.T("native.map.vpnDisagree")).Wrapped(4).Layout)
	}
	if l.Over {
		add(4, th.Label(12, c.Muted, tr.T("native.map.vpnOver")).Wrapped(3).Layout)
	}
	add(10, func(gtx C) D {
		return kit.Flow(gtx, 8,
			th.Button(&p.layers.vpnGo, kit.Tertiary, tr.T("native.map.centre")).WithIcon("target").Smaller().Layout,
			th.Button(&p.layers.vpnAlone, kit.Tertiary, tr.T("native.map.isolate")).WithIcon("eye").Smaller().Layout,
			th.Button(&p.layers.vpnView, kit.Tertiary, tr.T("native.map.vpnOpen")).WithIcon("shield").Smaller().Layout)
	})
	if r, ok := p.rateOf(l); ok {
		add(8, u.rateLine(r, false))
	}
	for i, lines := range [][]vpn.Line{t.AtA, t.AtB} {
		id := []string{l.A, l.B}[i]
		if n := p.byID[id]; len(lines) == 0 && (n == nil || !n.Managed) {
			continue
		}
		add(10, func(gtx C) D { return th.Rule(gtx) })
		add(8, th.Label(12, c.Muted, tr.T("native.vpn.saidBy", "device", p.label(id, &u.anon))).Wrapped(2).Layout)
		if len(lines) == 0 {
			add(4, th.Label(12, c.TextLight, tr.T("native.map.vpnSilentEnd")).Wrapped(4).Layout)
		}
		rows = append(rows, u.lineRows(lines)...)
	}
	return rows
}

// lineRows are the tunnels one end tells of.
func (u *ui) lineRows(lines []vpn.Line) []layout.Widget {
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.Widget
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	for i := range lines[:min(len(lines), tunnelsListed)] {
		l := &lines[i]
		far := cmp.Or(l.RemoteName, "")
		if l.Remote.IsValid() {
			far = l.Remote.String()
		}
		name := l.Name
		if name == "" {
			name, far = far, ""
		}
		word, state := u.vpnState(l.Health())
		if l.Dialup {
			word = tr.T("native.vpn.connected")
		} else if l.Tunnels > 1 {
			word += " · " + tr.T("native.map.vpnOf", "up", l.Up, "count", l.Tunnels)
		}
		add(8, th.Label(13, c.Text, u.anon.shownHost(name)).Bold().Wrapped(2).Layout)
		if far != "" {
			add(2, th.Code(12, c.TextLight, "→ "+u.anon.shownHost(far)).Layout)
		}
		add(2, func(gtx C) D { return th.Stated(gtx, state, word, 12) })
		if !l.Gone.IsZero() {
			when := localDate(tr.Locale(), l.Gone.Local()) + " " + l.Gone.Local().Format("15:04")
			add(2, th.Label(12, c.Muted, tr.T("native.map.vpnGone", "time", when)).Wrapped(5).Layout)
		}
		var said []string
		if l.Active >= 0 && l.Up > 0 {
			said = append(said, tr.T("native.vpn.since")+" "+duration(float64(l.Active)*100))
		}
		if l.In != nil && l.Out != nil {
			said = append(said, tr.T("native.vpn.in")+" "+carried(l.In), tr.T("native.vpn.out")+" "+carried(l.Out))
		}
		if len(said) > 0 {
			parts := make([]func(C) D, len(said))
			for i, s := range said {
				parts[i] = th.Label(12, c.Muted, s).Layout
			}
			add(2, func(gtx C) D { return kit.Flow(gtx, 10, parts...) })
		}
		for _, s := range l.Selectors[:min(len(l.Selectors), tunnelNetworks)] {
			add(1, th.Code(12, c.Muted, selectorText(s, u.shownRange)).Wrapped(2).Layout)
		}
		if more := len(l.Selectors) - tunnelNetworks; more > 0 {
			add(1, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
		}
	}
	if more := len(lines) - tunnelsListed; more > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// farDetails is what a tunnel leads to: who has tunnels with it, and what they
// say of them.
func (u *ui) farDetails(n *topology.Node) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{th.Label(12, c.Muted, map[string]string{
		topology.KindGateway:  tr.T("native.map.vpnFar"),
		topology.KindGateways: tr.T("native.map.vpnFars"),
		topology.KindClients:  tr.T("native.map.vpnPeople"),
	}[n.Kind]).Wrapped(5).Layout}
	for i := range p.all.Links {
		l := &p.all.Links[i]
		if l.Tunnel == nil || l.A != n.ID && l.B != n.ID {
			continue
		}
		other, lines := l.A, l.Tunnel.AtA
		if l.A == n.ID {
			other, lines = l.B, l.Tunnel.AtB
		}
		rows = append(rows, layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout,
			u.mapDeviceRow(other))
		rows = append(rows, u.lineRows(lines)...)
	}
	return rows
}

// tunnelName is what the first end that names it calls a tunnel.
func tunnelName(t *topology.Tunnel) string {
	for _, l := range slices.Concat(t.AtA, t.AtB) {
		if l.Name != "" {
			return l.Name
		}
	}
	return ""
}

// svgTube is a tunnel in an SVG file: its colour, and over it the lighter part
// between its two lines.
func svgTube(b *strings.Builder, l *topology.Link, a, z topoPoint, c kit.Colours, faint, title string) {
	col, dash, gap := tunnelStyle(l, c)
	hex := func(col color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B) }
	fmt.Fprintf(b, `<g stroke-linecap="butt"%s><title>%s</title>`, faint, html.EscapeString(title))
	dashes := ""
	if dash > 0 {
		dashes = fmt.Sprintf(` stroke-dasharray="%g %g"`, dash, gap)
	}
	for _, s := range []struct {
		col   color.NRGBA
		width float64
		dash  string
	}{{col, tubeWide, dashes}, {kit.Mix(col, c.Bg, 0.22), tubeWide - 2*tubeRail, ""}} {
		if dash > 0 && s.dash == "" {
			s.col = c.Bg // empty between the two lines
		}
		fmt.Fprintf(b, `<line x1="%.2f" y1="%.2f" x2="%.2f" y2="%.2f" stroke="%s" stroke-width="%g"%s/>`, a.X, a.Y, z.X, z.Y, hex(s.col), s.width, s.dash)
	}
	b.WriteString("</g>\n")
}
