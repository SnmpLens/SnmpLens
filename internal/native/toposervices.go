package native

import (
	"cmp"
	"fmt"
	"html"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/theme"
	"SnmpLens/pkg/topology"
)

// The services layer: over each server what it gives, and, for the one service or
// the one device that is chosen, a line from each that asks to the one it asks.
// Drawn for all of them, those lines would be all there is to see.

const (
	// askFrom and askTo are how wide such a line is where it leaves the one that
	// asks and where it gets to the server, in units.
	askFrom, askTo = 1.0, 2.8
	// badgeKinds is how many services are written over a server.
	badgeKinds = 3
)

// serviceColour is a service's own.
func serviceColour(kind string, c kit.Colours) color.NRGBA {
	list := lightVLANs
	if c.Dark {
		list = darkVLANs
	}
	if kind == layers.Tickets {
		kind = layers.Directory // the two of one server, nearly always
	}
	i := max(slices.Index(layers.ServiceKinds, kind), 0)
	if i > slices.Index(layers.ServiceKinds, layers.Tickets) {
		i--
	}
	return c.Reads(list[i%len(list)], theme.GraphicRatio)
}

// serviceName is what a service is called, which is the same in every language but
// for the notifications.
func (u *ui) serviceName(kind string) string {
	switch kind {
	case layers.Time:
		return "NTP"
	case layers.Names:
		return "DNS"
	case layers.Radius:
		return "RADIUS"
	case layers.Tacacs:
		return "TACACS+"
	case layers.Directory:
		return "LDAP"
	case layers.Tickets:
		return "Kerberos"
	case layers.Logs:
		return "Syslog"
	case layers.Zabbix:
		return "Zabbix"
	}
	return u.tr.T("native.map.serviceTraps")
}

// serviceKey is a service in the list of them.
func serviceKey(v *topology.Service) string { return v.Kind + " " + cmp.Or(v.Node, v.Address) }

// serverName is what the server of a service is called.
func (u *ui) serverName(v *topology.Service) string {
	if v.Node != "" {
		return u.network.topo.label(v.Node, &u.anon)
	}
	return u.anon.shownHost(cmp.Or(v.Name, v.Address))
}

// users is how many ask a service.
func users(v *topology.Service) int { return len(v.Clients) + v.Others }

// serviceState is how a service is for those that ask it, "" when there is nothing
// to say of it.
func (u *ui) serviceState(v *topology.Service) (string, kit.State) {
	tr := u.tr
	switch wrong := v.Wrong(); {
	case wrong > 0 && wrong == users(v):
		return tr.T("native.map.serviceNobody"), kit.StateBad
	case wrong > 0:
		return tr.T("native.map.serviceSome", "count", wrong), kit.StateWarn
	case users(v) == 0:
		return tr.T("native.map.serviceUnasked"), kit.StateUnknown
	case !slices.ContainsFunc(v.Clients, func(k topology.Client) bool { return !k.Seen }):
		return tr.T("native.map.serviceSeen"), kit.StateUnknown
	}
	return "", kit.StateUnknown
}

// dead says that a server gives none of those that ask it what they ask, which is
// then said once, over the server. When one device alone asks, it is as likely to
// be asking the wrong one.
func (p *topoPage) dead(v *topology.Service) bool {
	n := p.byID[v.Node]
	return n != nil && v.Wrong() == users(v) && (users(v) > 1 || n.Kind == topology.KindServer)
}

// askState is how a service is for one that asks it.
func (u *ui) askState(k *topology.Client) (string, kit.State) {
	tr := u.tr
	switch {
	case k.Is == layers.AnswerNo:
		return tr.T("native.map.askNo"), kit.StateBad
	case k.Deaf:
		return tr.T("native.map.askDeaf", "port", strconv.Itoa(k.Port)), kit.StateWarn
	case k.Used:
		return tr.T("native.map.askFollowed"), kit.StateGood
	case k.Is == layers.AnswerYes:
		return tr.T("native.map.askYes"), kit.StateGood
	case k.Seen:
		return tr.T("native.map.serviceSeen"), kit.StateUnknown
	}
	return tr.T("native.map.askUntold"), kit.StateUnknown
}

// serviceAt is the service a line of the list is about.
func (p *topoPage) serviceAt(id string) *topology.Service {
	for i := range p.services {
		if v := &p.services[i]; serviceKey(v) == id {
			return v
		}
	}
	return nil
}

func (p *topoPage) spotService(id string) *spotted {
	v := p.serviceAt(id)
	if v == nil {
		return nil
	}
	on := &spotted{nodes: map[string]bool{}, links: map[string]bool{}}
	if v.Node != "" {
		on.nodes[v.Node] = true
	}
	for i := range v.Clients {
		on.nodes[v.Clients[i].Node] = true
	}
	return on
}

func (u *ui) serviceSpotWords() string {
	v := u.network.topo.serviceAt(u.network.topo.layers.spot.id)
	if v == nil {
		return ""
	}
	text := u.tr.T("native.map.serviceShown", "service", u.serviceName(v.Kind), "server", u.serverName(v), "count", users(v))
	if word, state := u.serviceState(v); state != kit.StateUnknown {
		text += " · " + word
	}
	return text
}

// askedLine is a line to draw: who asks what of whom.
type askedLine struct {
	from, to, kind string
	wrong          bool
}

// askedLines are those of the service that is lit, or of the device chosen.
func (p *topoPage) askedLines() []askedLine {
	if len(p.services) == 0 {
		return nil
	}
	var out []askedLine
	at := map[askedLine]bool{}
	add := func(v *topology.Service, k *topology.Client) {
		l := askedLine{p.drawnAs(k.Node), p.drawnAs(v.Node), v.Kind, k.Wrong()}
		if v.Node != "" && l.from != l.to && p.pos[l.from] != nil && p.pos[l.to] != nil && !at[l] {
			at[l] = true
			out = append(out, l)
		}
	}
	if p.layers.spot.layer == layers.Served {
		if v := p.serviceAt(p.layers.spot.id); v != nil {
			for i := range v.Clients {
				add(v, &v.Clients[i])
			}
		}
		return out
	}
	if p.selected == "" || p.lit != nil {
		return nil
	}
	for i := range p.services {
		v := &p.services[i]
		for j := range v.Clients {
			if v.Node == p.selected || v.Clients[j].Node == p.selected {
				add(v, &v.Clients[j])
			}
		}
	}
	return out
}

// askedBend has the lines of several services between the same two devices beside
// each other.
func askedBend(kind string) float64 {
	return 0.7 + 0.28*float64(max(slices.Index(layers.ServiceKinds, kind), 0))
}

func askedStyle(l *askedLine, c kit.Colours) (col color.NRGBA, dash, gap float32) {
	if l.wrong {
		return c.Bad, 7, 5
	}
	return serviceColour(l.kind, c), 0, 0
}

// drawAsked draws them over the links.
func (u *ui) drawAsked(gtx C, at func(topoPoint) f32.Point, unit, thick float32) {
	p := &u.network.topo
	list := p.askedLines()
	if len(list) == 0 {
		return
	}
	lines := p.lines(gtx)
	for i := range list {
		l := &list[i]
		col, dash, gap := askedStyle(l, u.th.C)
		line := onCanvas(bowed(p.motion.at(l.from, gtx.Now), p.motion.at(l.to, gtx.Now), askedBend(l.kind)), at)
		lines.narrows(line, askFrom*thick, askTo*thick, faded(col, 0.85), dash*max(unit, thick), gap*max(unit, thick))
	}
	lines.draw(gtx)
}

// svgAsked is the same in an SVG file.
func (u *ui) svgAsked(b *strings.Builder) {
	p := &u.network.topo
	list := p.askedLines()
	for i := range list {
		l := &list[i]
		col, dash, gap := askedStyle(l, u.th.C)
		dashes := ""
		if dash > 0 {
			dashes = fmt.Sprintf(` stroke-dasharray="%g %g"`, dash, gap)
		}
		var points strings.Builder
		for _, q := range bowed(*p.pos[l.from], *p.pos[l.to], askedBend(l.kind)) {
			fmt.Fprintf(&points, "%.2f,%.2f ", q.X, q.Y)
		}
		fmt.Fprintf(b, `<polyline points="%s" fill="none" stroke="#%02x%02x%02x" stroke-width="%.1f"%s><title>%s</title></polyline>`+"\n",
			strings.TrimSpace(points.String()), col.R, col.G, col.B, (askFrom+askTo)/2, dashes,
			html.EscapeString(p.label(l.from, &u.anon)+" → "+p.label(l.to, &u.anon)+" ("+u.serviceName(l.kind)+")"))
	}
}

// serviceBadges are what a server gives, and what a device does not get from one
// that others do get it from.
func (u *ui) serviceBadges(n *topology.Node) []mapBadge {
	p := &u.network.topo
	if len(p.services) == 0 && len(p.served) == 0 {
		return nil
	}
	c, tr := u.th.C, u.tr
	lit := ""
	if p.layers.spot.layer == layers.Served {
		lit = p.layers.spot.id
	}
	var out []mapBadge
	var names []string
	col := c.Accent
	for i := range p.services {
		v := &p.services[i]
		if v.Node != n.ID || users(v) == 0 || lit != "" && serviceKey(v) != lit {
			continue
		}
		name := u.serviceName(v.Kind)
		if p.dead(v) {
			out = append(out, mapBadge{tr.T("native.map.serviceDead", "service", name), c.Bad})
			continue
		}
		if v.Wrong() == users(v) {
			continue // the one that asks it says so
		}
		if lit != "" {
			name, col = name+" · "+strconv.Itoa(users(v)), serviceColour(v.Kind, c)
		}
		names = append(names, name)
	}
	if more := len(names) - badgeKinds; more > 1 {
		names = append(names[:badgeKinds:badgeKinds], "+"+strconv.Itoa(more))
	}
	if len(names) > 0 {
		out = append(out, mapBadge{strings.Join(names, " · "), col})
	}
	adrift := lit == "" && p.served[n.ID] != nil && p.served[n.ID].Clock == layers.ClockAdrift
	if adrift {
		out = append(out, mapBadge{tr.T("native.map.clockAdrift"), c.Warn})
	}
	for i := range p.services {
		v := &p.services[i]
		if adrift && v.Kind == layers.Time || lit != "" && serviceKey(v) != lit {
			continue
		}
		if p.dead(v) {
			continue // said over the server
		}
		for j := range v.Clients {
			if k := &v.Clients[j]; k.Node == n.ID && k.Wrong() {
				out = append(out, mapBadge{tr.T("native.map.serviceMissing", "service", u.serviceName(v.Kind)), c.Bad})
			}
		}
	}
	return out
}

// serviceLine is a service in the lists.
func (u *ui) serviceLine(v *topology.Service, name string) layout.Widget {
	return func(gtx C) D {
		word, state := u.serviceState(v)
		return u.spotLine(gtx, layers.Served, serviceKey(v),
			func(gtx C) D { return arcMark(gtx, serviceColour(v.Kind, u.th.C), 0, 0) }, name, word, state, users(v))
	}
}

// serviceLayerRows is what the layer found: the clocks nobody sets, the services
// that some do not get, then all of them.
func (u *ui) serviceLayerRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.Widget
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	add(2, layout.Spacer{}.Layout)
	var adrift []string
	for i := range p.all.Nodes {
		if s := p.served[p.all.Nodes[i].ID]; s != nil && s.Clock == layers.ClockAdrift {
			adrift = append(adrift, p.all.Nodes[i].ID)
		}
	}
	if len(adrift) > 0 {
		add(4, func(gtx C) D {
			return th.Stated(gtx, kit.StateWarn, tr.T("native.map.clocksAdrift", "count", len(adrift)), 13)
		})
		add(2, th.Label(12, c.TextLight, tr.T("native.map.clockAdriftWhy")).Wrapped(5).Layout)
		for _, id := range adrift[:min(len(adrift), rowsListed)] {
			add(0, u.mapDeviceRow(id))
		}
		if more := len(adrift) - rowsListed; more > 0 {
			add(4, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
		}
		add(6, layout.Spacer{}.Layout)
	}
	list := make([]*topology.Service, len(p.services))
	for i := range p.services {
		list[i] = &p.services[i]
	}
	rank := func(v *topology.Service) int {
		switch _, state := u.serviceState(v); {
		case state == kit.StateBad:
			return 0
		case state == kit.StateWarn:
			return 1
		case users(v) == 0:
			return 3
		}
		return 2
	}
	slices.SortStableFunc(list, func(a, b *topology.Service) int { return rank(a) - rank(b) })
	for _, v := range list[:min(len(list), rowsListed)] {
		add(0, u.serviceLine(v, u.serviceName(v.Kind)+" · "+u.serverName(v)))
	}
	if more := len(list) - rowsListed; more > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// unserved is how many devices are without a service they ask.
func (p *topoPage) unserved() int {
	missing := map[string]bool{}
	for i := range p.services {
		for j := range p.services[i].Clients {
			if k := &p.services[i].Clients[j]; k.Wrong() {
				missing[k.Node] = true
			}
		}
	}
	return len(missing)
}

// serviceLegend is the colour of the lines that are drawn, and how many devices
// do not get what they ask for.
func (u *ui) serviceLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	c := u.th.C
	if !p.shown().layer(layers.Served) {
		return nil
	}
	var out []func(C) D
	drawn := map[string]bool{}
	for _, l := range p.askedLines() {
		drawn[l.kind] = drawn[l.kind] || !l.wrong
	}
	for _, kind := range layers.ServiceKinds {
		if drawn[kind] {
			out = append(out, legend(func(gtx C) D { return arcMark(gtx, serviceColour(kind, c), 0, 0) }, u.serviceName(kind)))
		}
	}
	if n := p.unserved(); n > 0 {
		out = append(out, legend(func(gtx C) D { return arcMark(gtx, c.Bad, 5, 4) }, u.tr.T("native.map.servicesMissing", "count", n)))
	}
	return out
}

// servicesOfDevice is what a device gives, and what it asks of others.
func (u *ui) servicesOfDevice(n *topology.Node) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	var gives, asks []layout.Widget
	for i := range p.services {
		v := &p.services[i]
		if v.Node == n.ID {
			gives = append(gives, u.serviceLine(v, u.serviceName(v.Kind)))
			if len(v.Clients) <= tunnelNetworks || v.Wrong() > 0 {
				for j := range v.Clients {
					if k := &v.Clients[j]; k.Wrong() && len(gives) < rowsListed {
						word, state := u.askState(k)
						gives = append(gives, u.mapDeviceRow(k.Node), func(gtx C) D { return th.Stated(gtx, state, word, 12) })
					}
				}
			}
			continue
		}
		for j := range v.Clients {
			k := &v.Clients[j]
			if k.Node != n.ID {
				continue
			}
			asks = append(asks, func(gtx C) D {
				word, state := u.askState(k)
				return u.spotLine(gtx, layers.Served, serviceKey(v),
					func(gtx C) D { return arcMark(gtx, serviceColour(v.Kind, c), 0, 0) }, u.serviceName(v.Kind)+" → "+u.serverName(v), word, state, users(v))
			})
			if k.Is == layers.AnswerNo || k.Deaf {
				why := tr.T("native.map.askNoWhy")
				if k.Is != layers.AnswerNo {
					why = tr.T("native.map.askDeafWhy")
				}
				asks = append(asks, th.Label(12, c.TextLight, why).Wrapped(6).Layout)
			}
		}
	}
	s := p.served[n.ID]
	clock := ""
	if s != nil && s.Clock != layers.ClockUntold {
		clock = tr.T("native.map.clockSet")
		if s.Stratum > 0 {
			clock = tr.T("native.map.clockSetAt", "stratum", s.Stratum)
		}
	}
	if len(gives)+len(asks) == 0 && clock == "" {
		return nil
	}
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout}
	if len(gives) > 0 {
		rows = append(append(rows, th.Label(12, c.Muted, tr.T("native.map.servicesGiven")).Layout), gives...)
	}
	if len(asks) > 0 || clock != "" {
		if len(gives) > 0 {
			rows = append(rows, layout.Spacer{Height: 8}.Layout)
		}
		rows = append(append(rows, th.Label(12, c.Muted, tr.T("native.map.servicesAsked")).Layout), asks...)
	}
	switch {
	case clock == "":
	case s.Clock == layers.ClockAdrift:
		rows = append(rows, u.faultWords([]linkFault{{tr.T("native.map.clockAdrift"), tr.T("native.map.clockAdriftWhy"), harmMuch}})...)
	default:
		rows = append(rows, layout.Spacer{Height: 4}.Layout, th.Label(12, c.Muted, clock).Wrapped(3).Layout)
	}
	return rows
}
