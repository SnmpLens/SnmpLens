package native

import (
	"cmp"
	"fmt"
	"html"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// The routing layer: an arc from a router to each one it exchanges routes with, in
// the colour of the protocol they speak, and on those that share an address which
// of them answers for it.

const (
	// arcWide is how wide a session is drawn, in units.
	arcWide = 2.2
	// arcParts is how many straight lines an arc is drawn as.
	arcParts = 14
)

// protocolColour is a routing protocol's own.
func protocolColour(protocol string, c kit.Colours) color.NRGBA {
	dark, light := uint32(0x2ec4b6), uint32(0x00796b)
	switch protocol {
	case layers.BGP:
		dark, light = 0xff7ab8, 0xc2185b
	case layers.EIGRP:
		dark, light = 0xd4a373, 0x8d5524
	}
	if c.Dark {
		return kit.RGB(dark)
	}
	return kit.RGB(light)
}

// sessionStyle is a session's colour, and its dash and gap when it exchanges
// nothing.
func sessionStyle(l *topology.Link, c kit.Colours) (col color.NRGBA, dash, gap float32) {
	if l.Lost {
		return linkStyle(topology.Link{Lost: true}, c)
	}
	switch l.Session.Is {
	case layers.SessionUp, layers.SessionAside:
		return protocolColour(l.Session.Protocol, c), 0, 0
	case layers.SessionForming:
		return c.Warn, 7, 5
	case layers.SessionOff:
		return c.Muted, 7, 5
	}
	return c.Bad, 7, 5
}

// bends puts the sessions between two devices on arcs, one on each side of the
// line between them and then further out: how far out each is, 1 being the nearest.
func bends(links []topology.Link, out []float64) {
	at := map[[2]string]int{}
	for i := range links {
		if links[i].Session == nil {
			continue
		}
		k := [2]string{links[i].A, links[i].B}
		n := at[k]
		at[k]++
		if out[i] = 1 + float64(n/2)*0.7; n%2 == 1 {
			out[i] = -out[i]
		}
	}
}

// bowed is an arc between two places, bend saying how far out and on which side.
func bowed(a, b topoPoint, bend float64) []topoPoint {
	dx, dy := b.X-a.X, b.Y-a.Y
	d := math.Hypot(dx, dy)
	if d == 0 {
		return []topoPoint{a, b}
	}
	high := min(max(0.13*d, 9), 42) * bend
	line := make([]topoPoint, arcParts+1)
	for i := range line {
		t := float64(i) / arcParts
		up := 4 * t * (1 - t) * high
		line[i] = topoPoint{a.X + dx*t - dy/d*up, a.Y + dy*t + dx/d*up}
	}
	return line
}

// lineOf is where a link is drawn between two places: straight in its lane, or on
// its arc.
func (p *topoPage) lineOf(i int, a, b topoPoint) []topoPoint {
	if p.graph.Links[i].Session != nil {
		return bowed(a, b, p.lanes[i])
	}
	a, b = beside(a, b, p.lanes[i])
	return []topoPoint{a, b}
}

// onCanvas is a line of the drawing where it is on the canvas.
func onCanvas(line []topoPoint, at func(topoPoint) f32.Point) []f32.Point {
	out := make([]f32.Point, len(line))
	for i, q := range line {
		out[i] = at(q)
	}
	return out
}

// arc draws a session along its line on the canvas.
func arc(lines *topoLines, l *topology.Link, c kit.Colours, line []f32.Point, unit, thick, wider float32, tiny bool, there float64) {
	col, dash, gap := sessionStyle(l, c)
	if tiny && dash > 0 {
		dash, there = 0, there*0.55
	}
	lines.along(line, (arcWide+wider)*thick, faded(col, math.Round(there*16)/16), dash*max(unit, thick), gap*max(unit, thick))
}

// sessionState is how a session is, in words, and its colour.
func (u *ui) sessionState(e *topology.Session) (string, kit.State) {
	tr := u.tr
	if e.Disagree {
		return tr.T("native.map.sessionDisagree"), kit.StateWarn
	}
	for _, s := range slices.Concat(e.AtA, e.AtB) {
		if s.Is == e.Is {
			return u.sessionWord(&s, time.Now())
		}
	}
	return tr.T("native.map.sessionUp"), kit.StateGood
}

// sessionWord is how one end says it is.
func (u *ui) sessionWord(s *layers.Session, now time.Time) (string, kit.State) {
	tr := u.tr
	switch s.Is {
	case layers.SessionUp, layers.SessionAside:
		return tr.T("native.map.sessionUp"), kit.StateGood
	case layers.SessionForming:
		return tr.T("native.map.sessionForming", "state", s.State), kit.StateWarn
	case layers.SessionOff:
		return tr.T("native.map.sessionOff"), kit.StateUnknown
	}
	if !s.Gone.IsZero() {
		return tr.T("native.map.sessionGone", "when", whenShort(s.Gone.Format(time.RFC3339), now)), kit.StateBad
	}
	if s.State == "" {
		return tr.T("native.map.sessionDown"), kit.StateBad
	}
	return tr.T("native.map.sessionDownAt", "state", s.State), kit.StateBad
}

// speakers are the devices that exchange routes in one area, or with one
// autonomous system.
type speakers struct {
	id, protocol, of string
	nodes            map[string]bool
	links            map[string]bool
	worst            layers.Standing
	wrong            int
}

// speakersOf sorts the sessions of a map: OSPF's by area, the others by the
// autonomous system.
func speakersOf(g *topology.Graph) []speakers {
	at := map[string]int{}
	var out []speakers
	for i := range g.Links {
		l := &g.Links[i]
		if l.Session == nil {
			continue
		}
		var seen []string
		for _, s := range slices.Concat(l.Session.AtA, l.Session.AtB) {
			of := s.Area
			if s.Protocol != layers.OSPF {
				of = ""
				if s.AS != 0 {
					of = "AS " + strconv.Itoa(s.AS)
				}
			}
			id := s.Protocol + " " + of
			if slices.Contains(seen, id) {
				continue
			}
			seen = append(seen, id)
			j, ok := at[id]
			if !ok {
				j = len(out)
				at[id] = j
				out = append(out, speakers{id: id, protocol: s.Protocol, of: of, nodes: map[string]bool{}, links: map[string]bool{}})
			}
			k := &out[j]
			k.nodes[l.A], k.nodes[l.B], k.links[linkKey(*l)] = true, true, true
			if is := l.Session.Is; is == layers.SessionForming || is == layers.SessionDown {
				k.wrong++
				k.worst = max(k.worst, is)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b speakers) int {
		return cmp.Or(-cmp.Compare(a.protocol, b.protocol), -cmp.Compare(len(a.nodes), len(b.nodes)), cmp.Compare(a.of, b.of))
	})
	return out
}

func (u *ui) speakersName(k *speakers) string {
	name := strings.ToUpper(k.protocol)
	switch {
	case k.of == "":
		return name
	case k.protocol == layers.OSPF:
		return u.tr.T("native.map.routingArea", "protocol", name, "area", areaName(k.of))
	}
	return name + " · " + k.of
}

// areaName is an area as it is written in a configuration: 0, not 0.0.0.0.
func areaName(area string) string {
	var n uint32
	for _, part := range strings.Split(area, ".") {
		o, err := strconv.ParseUint(part, 10, 8)
		if err != nil {
			return area
		}
		n = n<<8 | uint32(o)
	}
	if n > 0xffff {
		return area // it was given as an address
	}
	return strconv.FormatUint(uint64(n), 10)
}

// sharedKey is what tells an address that routers share from the same one at
// another site.
func sharedKey(w *topology.Gateway) string {
	least := w.Members[0].Node // whoever answers for it now
	for _, m := range w.Members {
		least = min(least, m.Node)
	}
	return "= " + w.Address.String() + " " + least
}

func (p *topoPage) spotRouting(id string) *spotted {
	on := &spotted{nodes: map[string]bool{}, links: map[string]bool{}}
	for i := range p.shared {
		if w := &p.shared[i]; sharedKey(w) == id {
			for _, m := range w.Members {
				on.nodes[m.Node] = true
			}
			return on
		}
	}
	for i := range p.speak {
		if k := &p.speak[i]; k.id == id {
			for n := range k.nodes {
				on.nodes[n] = true
			}
			for l := range k.links {
				on.links[l] = true
			}
			return on
		}
	}
	return nil
}

func (u *ui) routingSpotWords() string {
	p := &u.network.topo
	id := p.layers.spot.id
	for i := range p.shared {
		if w := &p.shared[i]; sharedKey(w) == id {
			return u.tr.T("native.map.routingShown", "name", u.anon.shownAddr(w.Address.String()), "count", len(w.Members))
		}
	}
	for i := range p.speak {
		if k := &p.speak[i]; k.id == id {
			return u.tr.T("native.map.routingShown", "name", u.speakersName(k), "count", len(k.nodes))
		}
	}
	return ""
}

// sharedFault is what is wrong with an address several routers have, nil when one
// answers for it and another would.
func (u *ui) sharedFault(w *topology.Gateway) *linkFault {
	tr := u.tr
	switch n := w.Active(); {
	case n > 1:
		return &linkFault{tr.T("native.map.sharedTwo"), tr.T("native.map.sharedTwoWhy"), harmMost}
	case n == 0 && len(w.Members) > 1:
		return &linkFault{tr.T("native.map.sharedNobody"), tr.T("native.map.sharedNobodyWhy"), harmMost}
	case w.Alone():
		return &linkFault{tr.T("native.map.sharedAlone"), tr.T("native.map.sharedAloneWhy"), harmSome}
	}
	return nil
}

func (u *ui) sharedState(w *topology.Gateway) (string, kit.State) {
	if f := u.sharedFault(w); f != nil {
		if f.harm == harmMost {
			return f.word, kit.StateBad
		}
		return f.word, kit.StateWarn
	}
	if w.Active() == 0 {
		// One router of the two is on the map.
		return strings.ToUpper(w.Protocol), kit.StateUnknown
	}
	return u.tr.T("native.map.sharedBy", "protocol", strings.ToUpper(w.Protocol), "name", u.network.topo.label(w.Members[0].Node, &u.anon)), kit.StateGood
}

// routingLayerRows is what the layer found: who speaks to whom, the addresses that
// are shared, then the sessions, those that need looking at first.
func (u *ui) routingLayerRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.Widget
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	add(2, layout.Spacer{}.Layout)
	for i := range p.speak[:min(len(p.speak), rowsListed)] {
		k := &p.speak[i]
		rows = append(rows, func(gtx C) D {
			word, state := "", kit.StateUnknown
			if k.wrong > 0 {
				if word, state = tr.T("native.map.sessionsWrong", "count", k.wrong), kit.StateWarn; k.worst == layers.SessionDown {
					state = kit.StateBad
				}
			}
			mark := func(gtx C) D { return arcMark(gtx, protocolColour(k.protocol, c), 0, 0) }
			return u.spotLine(gtx, layers.Routes, k.id, mark, u.speakersName(k), word, state, len(k.nodes))
		})
	}
	if len(p.shared) > 0 {
		add(8, th.Label(12, c.Muted, tr.T("native.map.sharedList")).Wrapped(3).Layout)
		list := slices.Clone(p.shared)
		harm := func(w *topology.Gateway) int {
			if f := u.sharedFault(w); f != nil {
				return -int(f.harm)
			}
			return 0
		}
		slices.SortStableFunc(list, func(a, b topology.Gateway) int { return harm(&a) - harm(&b) })
		for i := range list[:min(len(list), rowsListed)] {
			w := &list[i]
			rows = append(rows, func(gtx C) D {
				word, state := u.sharedState(w)
				return u.spotLine(gtx, layers.Routes, sharedKey(w), nil, u.anon.shownAddr(w.Address.String()), word, state, len(w.Members))
			})
		}
		if more := len(list) - rowsListed; more > 0 {
			add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
		}
	}
	found := sessionsOf(p.all)
	if len(found) > 0 {
		add(8, th.Label(12, c.Muted, tr.T("native.map.sessionList")).Layout)
	}
	for _, i := range found[:min(len(found), rowsListed)] {
		l := &p.all.Links[i]
		word, state := u.sessionState(l.Session)
		if l.Lost {
			word, state = tr.T("native.map.lost"), kit.StateBad
		}
		add(2, u.linkRow(l, strings.ToUpper(l.Session.Protocol)+" · "+word, state))
	}
	if more := len(found) - rowsListed; more > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// sessionsOf are the places of the sessions among the links, those that need
// looking at first.
func sessionsOf(g *topology.Graph) []int {
	var out []int
	for i := range g.Links {
		if g.Links[i].Session != nil {
			out = append(out, i)
		}
	}
	rank := func(l *topology.Link) int {
		switch e := l.Session; {
		case e.Is == layers.SessionDown:
			return 0
		case e.Is == layers.SessionForming:
			return 1
		case e.Disagree, l.Lost:
			return 2
		case e.Is == layers.SessionOff:
			return 3
		}
		return 4
	}
	slices.SortStableFunc(out, func(i, j int) int { return rank(&g.Links[i]) - rank(&g.Links[j]) })
	return out
}

// arcMark is a session in the legend and in the lists.
func arcMark(gtx C, col color.NRGBA, dash, gap float32) D {
	w, h, k := gtx.Dp(24), gtx.Dp(16), float32(gtx.Dp(1))
	lines := topoLines{seen: f32.Pt(float32(w), float32(h))}
	var line []f32.Point
	for i := range 9 {
		t := float32(i) / 8
		line = append(line, f32.Pt(k+t*(float32(w)-2*k), float32(h)*0.75-4*t*(1-t)*float32(h)*0.5))
	}
	lines.along(line, 2*k, col, dash*k*0.7, gap*k*0.7)
	lines.draw(gtx)
	return D{Size: image.Pt(w, h)}
}

// routingLegend is the colour of each protocol, and what is dashed.
func (u *ui) routingLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	tr, c := u.tr, u.th.C
	if !p.shown().layer(layers.Routes) {
		return nil
	}
	up, wrong := map[string]int{}, map[layers.Standing]int{}
	for i := range p.all.Links {
		if e := p.all.Links[i].Session; e == nil {
			continue
		} else if e.Is == layers.SessionUp {
			up[e.Protocol]++
		} else {
			wrong[e.Is]++
		}
	}
	var out []func(C) D
	for _, protocol := range []string{layers.OSPF, layers.BGP, layers.EIGRP} {
		if n := up[protocol]; n > 0 {
			out = append(out, legend(func(gtx C) D { return arcMark(gtx, protocolColour(protocol, c), 0, 0) },
				tr.T("native.map.sessionCount", "protocol", strings.ToUpper(protocol), "count", n)))
		}
	}
	if n := wrong[layers.SessionForming]; n > 0 {
		out = append(out, legend(func(gtx C) D { return arcMark(gtx, c.Warn, 5, 4) }, tr.T("native.map.sessionFormingCount", "count", n)))
	}
	if n := wrong[layers.SessionDown]; n > 0 {
		out = append(out, legend(func(gtx C) D { return arcMark(gtx, c.Bad, 5, 4) }, tr.T("native.map.sessionDownCount", "count", n)))
	}
	return out
}

// routingBadges says what a device does for the addresses it shares.
func (u *ui) routingBadges(n *topology.Node) []mapBadge {
	p := &u.network.topo
	if len(p.shared) == 0 || p.routing[n.ID] == nil {
		return nil
	}
	c := u.th.C
	of, active := map[string]int{}, map[string]int{}
	var order []string
	for _, s := range p.routing[n.ID].Shared {
		if of[s.Protocol] == 0 {
			order = append(order, s.Protocol)
		}
		of[s.Protocol]++
		if s.Role == layers.RoleActive {
			active[s.Protocol]++
		}
	}
	var out []mapBadge
	for _, protocol := range order {
		name := strings.ToUpper(protocol)
		switch active[protocol] {
		case 0:
			out = append(out, mapBadge{u.tr.T("native.map.sharedStandby", "protocol", name), c.Muted})
		case of[protocol]:
			out = append(out, mapBadge{u.tr.T("native.map.sharedActive", "protocol", name), c.Good})
		default:
			out = append(out, mapBadge{u.tr.T("native.map.sharedActive", "protocol", name) + fmt.Sprintf(" %d/%d", active[protocol], of[protocol]), c.Good})
		}
	}
	return out
}

// sessionDetails is a session: its ends, how it is, and what each of them says.
func (u *ui) sessionDetails(l topology.Link) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c, e := th.C, l.Session
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "route", 16, protocolColour(e.Protocol, c)) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(14, c.Text, tr.T("native.map.session", "protocol", strings.ToUpper(e.Protocol))).Bold().Layout))
	}, layout.Spacer{Height: 6}.Layout}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	for _, id := range []string{l.A, l.B} {
		add(0, u.mapDeviceRow(id))
	}
	word, state := u.sessionState(e)
	add(8, func(gtx C) D { return th.Stated(gtx, state, word, 13) })
	if l.Lost {
		add(4, th.Label(12, c.Bad, tr.T("native.map.lost")).Layout)
	} else if e.Disagree {
		add(4, th.Label(12, c.Muted, tr.T("native.map.sessionDisagreeWhy")).Wrapped(5).Layout)
	}
	if why := u.sessionHint(e); why != "" {
		add(4, th.Label(12, c.Muted, why).Wrapped(6).Layout)
	}
	add(10, func(gtx C) D {
		return kit.Flow(gtx, 8,
			th.Button(&p.layers.vpnGo, kit.Tertiary, tr.T("native.map.centre")).WithIcon("target").Smaller().Layout,
			th.Button(&p.layers.vpnAlone, kit.Tertiary, tr.T("native.map.isolate")).WithIcon("eye").Smaller().Layout,
			th.Button(&p.layers.vpnBoard, kit.Tertiary, tr.T("native.map.layers")).WithIcon("layers").Smaller().Layout)
	})
	for i, list := range [][]layers.Session{e.AtA, e.AtB} {
		if len(list) == 0 {
			continue
		}
		id := []string{l.A, l.B}[i]
		add(10, func(gtx C) D { return th.Rule(gtx) })
		add(8, th.Label(12, c.Muted, tr.T("native.vpn.saidBy", "device", p.label(id, &u.anon))).Wrapped(2).Layout)
		rows = append(rows, u.sessionRows(list)...)
	}
	return rows
}

// sessionHint is why a session usually stays where this one is.
func (u *ui) sessionHint(e *topology.Session) string {
	for _, s := range slices.Concat(e.AtA, e.AtB) {
		if e.Protocol != layers.OSPF || s.Is != layers.SessionForming {
			continue
		}
		switch s.State {
		case "ExStart", "Exchange":
			return u.tr.T("native.map.sessionStuckMTU")
		case "Init":
			return u.tr.T("native.map.sessionStuckInit")
		}
	}
	return ""
}

// sessionRows are the sessions one end tells of.
func (u *ui) sessionRows(list []layers.Session) []layout.Widget {
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.Widget
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	for i := range list[:min(len(list), tunnelsListed)] {
		s := &list[i]
		add(8, th.Code(13, c.Text, "→ "+u.anon.shownAddr(s.With.String())).Layout)
		add(2, func(gtx C) D {
			word, state := u.sessionWord(s, gtx.Now)
			return th.Stated(gtx, state, word, 12)
		})
		var said []string
		if s.Router != "" && s.Router != s.With.String() {
			said = append(said, tr.T("native.map.routerID", "id", u.anon.shownAddr(s.Router)))
		}
		if s.AS != 0 {
			said = append(said, "AS "+strconv.Itoa(s.AS))
		}
		if s.Area != "" {
			said = append(said, tr.T("native.map.area", "area", areaName(s.Area)))
		}
		if len(said) > 0 {
			add(2, th.Label(12, c.TextLight, strings.Join(said, " · ")).Wrapped(2).Layout)
		}
		if !s.Since.IsZero() && s.Gone.IsZero() {
			add(2, func(gtx C) D {
				return th.Label(12, c.Muted, tr.T("native.map.sessionSince", "when", whenShort(s.Since.Format(time.RFC3339), gtx.Now))).Layout(gtx)
			})
		}
		if s.Why != "" && s.Is != layers.SessionUp {
			add(2, th.Label(12, c.Muted, tr.T("native.map.sessionWhy", "why", s.Why)).Wrapped(2).Layout)
		}
	}
	if more := len(list) - tunnelsListed; more > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// routingOfDevice is what a router says of itself: its sessions are among its
// links.
func (u *ui) routingOfDevice(id string) []layout.Widget {
	p := &u.network.topo
	r := p.routing[id]
	if r == nil || len(r.Sessions)+len(r.Shared) == 0 {
		return nil
	}
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout,
		th.Label(12, c.Muted, tr.T("native.map.routing")).Layout}
	say := func(s string) {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, th.Label(12, c.Text, s).Wrapped(3).Layout)
	}
	var is []string
	if r.Router != "" {
		is = append(is, tr.T("native.map.routerID", "id", u.anon.shownAddr(r.Router)))
	}
	if r.AS != 0 {
		is = append(is, "AS "+strconv.Itoa(r.AS))
	}
	if len(is) > 0 {
		say(strings.Join(is, " · "))
	}
	aside := 0
	for i := range r.Sessions {
		if r.Sessions[i].Is == layers.SessionAside {
			aside++
		}
	}
	if aside > 0 {
		say(tr.T("native.map.sessionsAside", "count", aside))
	}
	for i := range r.Shared[:min(len(r.Shared), tunnelNetworks)] {
		s := &r.Shared[i]
		address, protocol := u.anon.shownAddr(s.Address.String()), strings.ToUpper(s.Protocol)
		switch s.Role {
		case layers.RoleActive:
			say(tr.T("native.map.roleActive", "address", address, "protocol", protocol, "group", s.Group))
		case layers.RoleStandby:
			say(tr.T("native.map.roleStandby", "address", address, "protocol", protocol, "group", s.Group))
		case layers.RoleOff:
			say(tr.T("native.map.roleOff", "address", address, "protocol", protocol, "group", s.Group))
		default:
			say(tr.T("native.map.roleListening", "address", address, "protocol", protocol, "group", s.Group))
		}
	}
	if more := len(r.Shared) - tunnelNetworks; more > 0 {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	for i := range p.shared {
		if w := &p.shared[i]; slices.ContainsFunc(w.Members, func(m topology.Member) bool { return m.Node == id }) {
			if f := u.sharedFault(w); f != nil {
				rows = append(rows, u.faultWords([]linkFault{*f})...)
				break
			}
		}
	}
	return rows
}

// svgArc is a session in an SVG file.
func svgArc(b *strings.Builder, l *topology.Link, line []topoPoint, c kit.Colours, faint, title string) {
	col, dash, gap := sessionStyle(l, c)
	dashes := ""
	if dash > 0 {
		dashes = fmt.Sprintf(` stroke-dasharray="%g %g"`, dash, gap)
	}
	var points strings.Builder
	for _, q := range line {
		fmt.Fprintf(&points, "%.2f,%.2f ", q.X, q.Y)
	}
	fmt.Fprintf(b, `<polyline points="%s" fill="none" stroke="#%02x%02x%02x" stroke-width="%.1f"%s%s><title>%s</title></polyline>`+"\n",
		strings.TrimSpace(points.String()), col.R, col.G, col.B, arcWide, dashes, faint, html.EscapeString(title))
}
