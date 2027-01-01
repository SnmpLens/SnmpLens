package native

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
)

// "Ask the assistant" about the map: a device, a link, a group, the way to an
// address, or all of it. What is attached is what the map knows, in the names the
// person gave, with what the agent's own map says better: it asks the devices again,
// and only those it was granted.

// askedMost bounds, in devices or links, what is said of a list.
const askedMost = 40

// realNames names a device as it is and not as Anonymous Mode shows it: what is sent
// is not masked, as nothing that leaves the window is.
var realNames anonymizer

func (p *topoPage) realName(id string) string {
	n := p.node(id)
	if n == nil {
		return id
	}
	name := p.nameOf(n, &realNames)
	if n.Address != "" && n.Address != name {
		name += " (" + n.Address + ")"
	}
	return name
}

var mapStateWords = map[mapState]string{
	mapAnswers: "answers", mapAlerted: "answers, with alerts nobody acknowledged", mapSilent: "does not answer",
	mapUnasked: "not asked yet", mapHeard: "only named by a neighbour, or not a target: never asked",
}

// askEntry is the menu's last line, about what the menu is about.
func (u *ui) askEntry(about chosen) {
	if !u.m.assist.found {
		return
	}
	m := &u.network.topo.menu
	m.rule()
	m.add("message-square", u.tr.T("native.assistant.ask"), func(C) { u.askAboutMap(about) })
}

// askChip is the same as a button, for what is described beside the map.
func (u *ui) askChip() []func(C) D {
	if !u.m.assist.found {
		return nil
	}
	return []func(C) D{u.th.Button(&u.network.topo.ask, kit.Tertiary, u.tr.T("native.assistant.ask")).WithIcon("message-square").Smaller().Layout}
}

func (u *ui) askChipUpdate(gtx C) {
	p := &u.network.topo
	if p.askMap.Clicked(gtx) {
		p.bar.pop.Close()
		u.askAboutMap(chosen{})
	}
	if !p.ask.Clicked(gtx) {
		return
	}
	switch {
	case p.byID[p.selected] != nil:
		u.askAboutMap(chosen{node: p.selected})
	case p.linkNamed():
		u.askAboutMap(chosen{link: p.link})
	case p.trace.path != nil:
		u.askAboutPath()
	default:
		u.askAboutMap(chosen{})
	}
}

// askAboutMap attaches what the map knows of one of its parts, or of all of it.
func (u *ui) askAboutMap(about chosen) {
	p := &u.network.topo
	if p.planned() {
		label := u.mapName(p.shown())
		if n := p.byID[about.node]; n != nil {
			label = p.nameOf(n, &u.anon)
		}
		u.askWith(label, u.planAsked(about, askedMost), u.tr.T("native.assistant.reviewMap"))
		return
	}
	head := "from SnmpLens's network map, as last read"
	if at := p.readAt(); !at.IsZero() {
		head += " at " + at.Format(time.RFC3339)
	}
	head += "; the topology tool reads it again, with more"
	switch {
	case p.byID[about.node] != nil:
		u.askAbout(p.nameOf(p.byID[about.node], &u.anon), append([]string{head}, u.deviceAsked(about.node)...))
	case about.net != "" && p.groupAt[about.net] != nil:
		u.askAbout(u.groupTitle(about.net), append([]string{head}, u.groupAsked(about.net)...))
	case about.link != "":
		if i, ok := p.linkAt[about.link]; ok {
			l := p.graph.Links[i]
			u.askAbout(p.label(l.A, &u.anon)+" — "+p.label(l.B, &u.anon), append([]string{head, "a link:"}, u.linkAsked(&l, true)...))
		}
	default:
		u.askWith(u.mapName(p.shown()), append([]string{head}, u.wholeAsked()...), u.tr.T("native.assistant.reviewMap"))
	}
}

// readAt is when the devices of the map last answered.
func (p *topoPage) readAt() time.Time {
	var at time.Time
	for _, id := range p.everyID() {
		for _, address := range p.asked[id] {
			if k := p.seen[address]; k != nil && k.At.After(at) {
				at = k.At
			}
		}
	}
	return at
}

func (u *ui) deviceAsked(id string) []string {
	p := &u.network.topo
	n := p.byID[id]
	lines := []string{"device: " + p.realName(id), "state: " + mapStateWords[p.stateOf(n)]}
	for _, f := range [][2]string{
		{"called by itself", n.Name}, {"kind", n.Kind}, {"vendor", n.Vendor}, {"description", n.Descr}, {"says it is at", n.Location},
		{"networks", strings.Join(p.onNets[id], ", ")}, {"gathered on the map in", p.groupReal(p.groupOf[id])},
	} {
		if f[1] != "" {
			lines = append(lines, f[0]+": "+f[1])
		}
	}
	for _, address := range p.asked[id] {
		if w, ok := p.book.places[address]; ok {
			lines = append(lines, "the person wrote that it is at: "+strings.Join(slices.DeleteFunc([]string{w.Site, w.Building, w.Floor, w.Room, w.Rack, w.Unit}, func(s string) bool { return s == "" }), " / "))
		}
		if why := p.answers[address]; why != "" {
			lines = append(lines, "asked at "+address+": "+why)
		}
	}
	if a := p.alerts[id]; a.Total > 0 {
		lines = append(lines, fmt.Sprintf("alerts nobody acknowledged: %d", a.Total))
		for _, e := range a.Newest {
			lines = append(lines, fmt.Sprintf("  %s, %s, %d times: %s", e.Event.Ts, e.Event.Severity, e.Count, e.Event.Summary))
		}
	}
	if n, cut := p.stops(id); len(cut) > 0 {
		for i := range cut {
			cut[i] = p.here(n, cut[i])
		}
		lines = append(lines, fmt.Sprintf("when it stops, %d others are cut off from the rest of the network: %s", len(cut), p.namesOf(cut)))
	}
	lines = append(lines, "its links:")
	for i := range p.all.Links {
		if l := &p.all.Links[i]; l.A == id || l.B == id {
			lines = append(lines, u.linkAsked(l, false)...)
		}
	}
	return lines
}

// namesOf are the first of some devices.
func (p *topoPage) namesOf(ids []string) string {
	var out []string
	for _, id := range ids[:min(len(ids), askedMost)] {
		out = append(out, p.realName(id))
	}
	if n := len(ids) - askedMost; n > 0 {
		out = append(out, fmt.Sprintf("and %d more", n))
	}
	return strings.Join(out, ", ")
}

// groupReal is a group as it is called, "" for none.
func (p *topoPage) groupReal(key string) string {
	if key == "" {
		return ""
	}
	name := key
	if by, id := cutKey(key); by == bySwitch {
		name = "what is plugged into " + p.realName(id)
	} else if by != byNetwork {
		name = by + " " + id
	}
	if own := p.doc.Names[key]; own != "" {
		name += " (" + own + ")"
	}
	return name
}

// linkAsked is a link: between which ports, then all the layers read of it say.
func (u *ui) linkAsked(l *topology.Link, whole bool) []string {
	p := &u.network.topo
	end := func(id, port string) string {
		if port == "" {
			return p.realName(id)
		}
		return p.realName(id) + " port " + port
	}
	line := "  " + end(l.A, l.APort) + " <-> " + end(l.B, l.BPort)
	var said []string
	add := func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	switch {
	case l.Tunnel != nil:
		word, _ := u.vpnState(l.Tunnel.Health)
		add("VPN tunnel: %s", word)
		if l.Tunnel.Disagree {
			add("up for one end alone")
		}
	case l.Session != nil:
		word, _ := u.sessionState(l.Session)
		add("%s session: %s", strings.ToUpper(l.Session.Protocol), word)
	case l.Supposed:
		add("supposed from the MAC addresses the switches have learnt")
	default:
		add("named by %s", strings.ToUpper(l.Protocol))
		if !l.Both {
			add("one end alone names it")
		}
	}
	if l.Lost {
		add("reported only by a device that no longer answers")
	}
	if b := l.Cable; b != nil && b.Mbps > 0 {
		add("%s %s", speedText(b.Mbps), string(b.Medium))
		if b.Bundle != nil {
			add("one of an aggregate, %d of %d links up", b.Bundle.Up, b.Bundle.Ports)
		}
	}
	s := p.cableSaid(*l)
	if s.Type != "" {
		add("the cable is %s by what the person wrote", s.Type)
	}
	if s.ID != "" {
		add("cable ID %s", s.ID)
	}
	if v := l.VLANs; v != nil {
		kind := "VLAN"
		if v.Trunk {
			kind = "trunk, VLANs"
		}
		add("%s %s", kind, idsOf(v.IDs))
	}
	if b := l.Branch; b != nil && (b.ClosedAtA || b.ClosedAtB) {
		of := b.VLANs.String()
		if of != "" {
			of = " for the VLANs " + of
		}
		add("held closed by the spanning tree%s, a second way kept ready, as it should be", of)
	}
	if r, ok := p.rateOf(*l); ok && r.known {
		add("carries %s one way, %s the other", flowAsked(r.there), flowAsked(r.back))
	}
	lines := []string{line + ": " + strings.Join(said, "; ")}
	for _, f := range u.faultsOf(l) {
		if f.harm > harmless {
			lines = append(lines, "    wrong: "+f.word)
			if whole && f.why != "" {
				lines = append(lines, "      "+f.why)
			}
		}
	}
	return lines
}

func flowAsked(f traffic.Flow) string {
	if f.Bits == nil {
		return "an unknown rate"
	}
	out := bitsText(*f.Bits)
	if f.Use != nil {
		out += fmt.Sprintf(" (%.1f %%)", *f.Use)
	}
	if f.Dropped != nil && *f.Dropped >= dropsFrom {
		out += fmt.Sprintf(", %.0f packets a second dropped", *f.Dropped)
	}
	return out
}

func (u *ui) groupAsked(key string) []string {
	p := &u.network.topo
	ids := p.nodesOf(key)
	lines := []string{"a group of the map: " + p.groupReal(key), fmt.Sprintf("%d devices:", len(ids))}
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
		n := p.byID[id]
		if n == nil {
			continue
		}
		lines = append(lines, "  "+strings.Join(slices.DeleteFunc([]string{p.realName(id), n.Kind, n.Vendor, mapStateWords[p.stateOf(n)]}, func(s string) bool { return s == "" }), ", "))
	}
	lines = append(lines, "links of the group to the others:")
	for i := range p.all.Links {
		if l := &p.all.Links[i]; in[l.A] != in[l.B] {
			lines = append(lines, u.linkAsked(l, false)...)
		}
	}
	return lines
}

// wholeAsked is the map in a few lines: how much there is, how it is, what is wrong
// and what the rest depends on. The agent reads the rest of it itself.
func (u *ui) wholeAsked() []string {
	p := &u.network.topo
	lines := append([]string{"the map: " + u.mapName(p.shown())}, u.countsAsked(askedMost)...)
	if m := p.shown(); len(m.Followed) > 0 || m.Depth > 0 {
		lines = append(lines, "it has neighbours nobody listed as targets, which the agent is not granted")
	}
	var wrong []string
	for i := range p.all.Links {
		if l := &p.all.Links[i]; harmOf(u.faultsOf(l)) > harmless || l.Tunnel != nil && !l.Passable() || l.Session != nil && !l.Passable() {
			wrong = append(wrong, u.linkAsked(l, false)...)
		}
	}
	if len(wrong) > 0 {
		lines = append(append(lines, "links with a problem, as far as the layers read say:"), wrong...)
	}
	weak := p.weakPoints()
	if len(weak) > 0 {
		lines = append(lines, "devices that cut others off when they stop:")
	}
	for _, w := range weak[:min(len(weak), 10)] {
		lines = append(lines, "  "+p.realName(w.ID)+": "+strconv.Itoa(w.Cut))
	}
	return lines
}

// countsAsked is how many devices there are, in each state, and the first of those with
// a problem.
func (u *ui) countsAsked(most int) []string {
	p := &u.network.topo
	lines := []string{fmt.Sprintf("%d devices, %d links", len(p.all.Nodes), len(p.all.Links))}
	states := p.countOf(p.everyID())
	for state, word := range mapStateWords {
		if n := states[state]; n > 0 {
			lines = append(lines, fmt.Sprintf("  %d: %s", n, word))
		}
	}
	slices.Sort(lines[1:])
	list := u.mapProblems()
	if len(list) > 0 {
		lines = append(lines, fmt.Sprintf("%d devices with a problem:", len(list)))
	}
	for i, m := range list {
		if i == most {
			return append(lines, fmt.Sprintf("  and %d more", len(list)-i))
		}
		lines = append(lines, "  "+p.realName(m.id)+": "+mapStateWords[m.state])
	}
	return lines
}

// askAboutPath attaches the way to an address, as it was followed.
func (u *ui) askAboutPath() {
	p := &u.network.topo
	t := &p.trace
	real := func(device string) string {
		if id := t.at[device]; p.byID[id] != nil {
			return p.realName(id)
		}
		return device
	}
	shown := func(device string) string {
		if id := t.at[device]; p.byID[id] != nil {
			return p.label(id, &u.anon)
		}
		return u.anon.shownAddr(device)
	}
	lines := []string{"the way to an address, followed by SnmpLens from one device to the next by their routing tables; network_path follows it again",
		"from: " + real(t.path.From), "to: " + t.path.To.String()}
	if t.goal != "" {
		lines = append(lines, "which is: "+real(t.goal))
	}
	for _, h := range t.path.Hops {
		lines = append(lines, "on "+real(h.Device)+":")
		for _, w := range h.Ways {
			line := "  "
			if r := w.Route; r != nil {
				line += "route " + r.Dest.String()
				if w.Gateway.IsValid() {
					line += " by " + w.Gateway.String()
				}
				if r.Port != "" {
					line += " out of " + r.Port
				}
				line += ": "
			}
			line += endAsked[w.End]
			if w.Next != "" {
				line += " " + real(w.Next)
			}
			if w.Tunnel != "" {
				line += ", through the VPN tunnel " + w.Tunnel
			}
			if w.Why != "" {
				line += " (" + w.Why + ")"
			}
			lines = append(lines, line)
		}
	}
	u.askAbout(shown(t.path.From)+" → "+u.anon.shownAddr(t.path.To.String()), lines)
}

// namedDevice is the device of the map an address, a label or a name is of, "" when
// there is none or several.
func (p *topoPage) namedDevice(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || p.all == nil {
		return ""
	}
	var found []string
	for i := range p.all.Nodes {
		n := &p.all.Nodes[i]
		host, _ := netaddr.SplitTarget(n.Address, 0)
		if n.Address == name || host == name || slices.Contains(p.asked[n.ID], name) || slices.Contains(p.addresses[n.ID], name) {
			return n.ID
		}
		if strings.EqualFold(n.Name, name) || strings.EqualFold(p.nameOf(n, &realNames), name) {
			found = append(found, n.ID)
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}
