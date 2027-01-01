package native

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
)

// What is on screen goes with every question put to the Assistant, so that "here",
// "this one" or "these alerts" is understood. It is said above the question, can be
// read as it is sent, and can be left out. Something attached (assistantask.go) is
// what a question is about; this is only where the person is.

// maxScreen is how much of it is sent, in bytes: it goes with each question, where what
// is attached goes with one.
const maxScreen = 6 << 10

// screenListed is how many of a list on screen are said.
const screenListed = 8

// screenSeen is the state of the line that says it.
type screenSeen struct {
	// off is that the person does not want it sent.
	off               bool
	read, leave, back widget.Clickable
	leaveTip, readTip kit.Tip
	// open shows the text, worked out again now and then.
	open bool
	text string
	at   time.Time
	list widget.List
}

// screenNamed is what the tabs and the views are called for the agent.
var screenNamed = map[tabID]string{
	tabOperations: "Operations (GET, SET, WALK)", tabTraps: "Traps", tabHistory: "History", tabMonitor: "Monitor",
	tabDashboard: "Dashboard", tabNetwork: "Network", tabEvents: "Events (the journal)", tabMIB: "MIB",
}

var netNamed = [...]string{netDiscovery: "discovery", netIPScan: "IP scanner", netPorts: "port map", netTraffic: "traffic of the ports",
	netRoutes: "routing tables", netVPN: "VPN", netClocks: "clocks of the devices", netTopology: "network map", netPing: "ping", netTraceroute: "traceroute",
	netDNS: "DNS lookup", netTime: "time servers", netSubnet: "subnet calculator", netWake: "Wake-on-LAN",
	netSNMP: "SNMP diagnostic", netTLS: "TLS and certificates", netRADIUS: "RADIUS test", netDHCP: "DHCP servers", netSyslog: "syslog test", netAll: "everything about one address"}

// screenSaid is a page as it is said to the agent, and what of it is named above the
// question, in the person's words.
type screenSaid struct {
	named []string
	lines []string
}

func (s *screenSaid) name(words ...string) {
	for _, w := range words {
		if w != "" {
			s.named = append(s.named, w)
		}
	}
}

func (s *screenSaid) say(format string, args ...any) {
	s.lines = append(s.lines, fmt.Sprintf(format, args...))
}

// some says the first of a list, and how many more there are.
func some[T any](s *screenSaid, list []T, line func(T) string) {
	for i, v := range list {
		if i == screenListed {
			s.say("  and %d more", len(list)-i)
			return
		}
		s.say("  %s", line(v))
	}
}

// screenLabel is where the person is, for the line above the question.
func (u *ui) screenLabel() string {
	s := u.screenNow(false)
	return strings.Join(s.named, " · ")
}

// screenText is what is sent of it.
func (u *ui) screenText() string {
	s := u.screenNow(true)
	return clippedAt(s.lines, maxScreen)
}

// withScreen is a question with what was on screen when it was asked. What a device
// wrote cannot end the block it is in.
func withScreen(question, screen string) string {
	if screen == "" {
		return question
	}
	return "<screen>\n" + strings.ReplaceAll(screen, "</screen", "</ screen") + "\n</screen>\n\n" + question
}

// screenNow describes the page. Without its lines it is cheap, and asked at every frame.
func (u *ui) screenNow(whole bool) screenSaid {
	var s screenSaid
	at := tabs[u.tab.Selected]
	s.name(u.tr.T(at.key))
	s.say("asked at %s, with this on screen in SnmpLens: %s", time.Now().Format(time.RFC3339), screenNamed[at.id])
	switch at.id {
	case tabOperations:
		u.operationsSaid(&s, whole)
	case tabTraps:
		u.trapsSaid(&s, whole)
	case tabHistory:
		u.historySaid(&s, whole)
	case tabMonitor, tabDashboard:
		u.sessionsSaid(&s, whole, at.id)
	case tabNetwork:
		u.networkSaid(&s, whole)
	case tabEvents:
		u.eventsSaid(&s, whole)
	case tabMIB:
		u.mibSaid(&s, whole)
	}
	if u.isolated.on() {
		s.name(u.isolatedNames())
		s.say("isolated, so the only targets asked by hand: %s", strings.Join(u.isolated.list[:min(len(u.isolated.list), screenListed)], ", "))
	}
	if u.aside.open {
		s.name(u.tr.T("network.topology"))
		s.say("in a window beside it: the network map")
		u.mapSaid(&s, whole)
	}
	if n := u.mib.sel; n != nil && n.MibType != moduleKind {
		s.say("chosen in the MIB tree: %s, %s", n.Name, n.Oid)
	}
	return s
}

func (u *ui) operationsSaid(s *screenSaid, whole bool) {
	o := &u.ops
	kinds := [...]string{opGet: app.OpGet, opSet: app.OpSet, opGetNext: app.OpGetNext, opGetBulk: app.OpGetBulk, opWalk: app.OpWalk}
	k := o.tab.Selected
	oid := strings.TrimSpace(o.oid[k].Text())
	s.name(kinds[k])
	s.say("the form: %s of %s", kinds[k], cmpOr(oid, "nothing yet"))
	if o.shown == nil || !whole {
		return
	}
	s.say("results shown, of a %s of %s:", o.shown.op.Kind, cmpOr(o.shown.op.OID, o.shown.file))
	some(s, o.shown.cards, func(c *resultCard) string {
		out := cmpOr(c.label, c.res.Target)
		if c.res.Target != out {
			out += " (" + c.res.Target + ")"
		}
		switch {
		case c.res.Error != "":
			return out + ": error: " + c.res.Error
		case c.walk:
			return fmt.Sprintf("%s: %d objects", out, len(c.walked))
		}
		return out + ": " + c.name + " = " + c.value
	})
	u.lookedAtSaid(s, o.shown)
}

// lookedAtSaid is what of the results is on screen.
func (u *ui) lookedAtSaid(s *screenSaid, r *opShown) {
	c := r.card()
	switch {
	case c == nil, r.across == acrossEach:
		return
	case r.across == acrossPicked:
		u.comparedOnScreen(s, r)
		return
	case r.across != acrossOne:
		s.say("on screen: the devices compared")
		return
	case len(r.cards) > 1:
		s.say("on screen: what %s answered", c.res.Target)
	}
	if r.table == nil || c.res.Error != "" {
		return
	}
	if r.alone && r.view != viewRaw {
		s.say("on screen: the values that are in no table")
		return
	}
	s.say("on screen: the table %s", r.table.info.Name)
	if r.view != viewInstance {
		return
	}
	if at, ok := c.inst.chosen(); ok {
		s.say("on screen: its instance %s, %s", at.instance, at.name)
	}
}

// comparedOnScreen is which devices of a walk are compared, over what, and what differs of
// the thing chosen.
func (u *ui) comparedOnScreen(s *screenSaid, r *opShown) {
	d := &u.ops.compared
	d.make(u, r)
	var who []string
	for _, c := range d.cards[:min(len(d.cards), screenListed)] {
		who = append(who, c.res.Target)
	}
	s.say("on screen: %d devices compared: %s", len(d.cards), strings.Join(who, ", "))
	if r.table == nil || r.alone {
		return
	}
	s.say("on screen: the table %s of each", r.table.info.Name)
	if at, ok := d.chosen(); ok && r.view == viewInstance && len(d.cards) <= sideMost {
		s.say("on screen: its row %s, with %d objects that differ, and which %d of these devices have not", at.name, at.apart, at.missing)
	}
}

func (u *ui) trapsSaid(s *screenSaid, whole bool) {
	p := &u.traps
	search := strings.TrimSpace(p.search.Text())
	s.name(search)
	if !whole {
		return
	}
	listening := "stopped"
	if u.snapshot().head.listening {
		listening = "running"
	}
	list := p.filtered(time.Now())
	s.say("the trap listener is %s; %d notifications listed of %d received since SnmpLens started", listening, len(list), len(p.list))
	if search != "" {
		s.say("searched for: %s", search)
	}
	some(s, list, func(t *trapItem) string {
		return t.at.Format(time.RFC3339) + " from " + t.source + ": " + u.trapMessage(t)
	})
}

func (u *ui) historySaid(s *screenSaid, whole bool) {
	p := &u.history
	search := strings.TrimSpace(p.search.Text())
	s.name(search)
	if !whole {
		return
	}
	s.say("%d operations kept", len(p.entries))
	if search != "" {
		s.say("searched for: %s", search)
	}
	for _, e := range p.entries {
		if e.open {
			s.say("open: %s of %s at %s on %s", e.op, e.oid, e.ts, strings.Join(e.targets[:min(len(e.targets), screenListed)], ", "))
		}
	}
}

func (u *ui) sessionsSaid(s *screenSaid, whole bool, at tabID) {
	f := u.snapshot()
	list := f.monitor
	if at == tabDashboard {
		list = f.board.sessions
		if len(list) == 0 || list[0].Preset == nil {
			return
		}
		s.name(list[0].Preset.Name)
		s.say("the dashboard: %s", list[0].Preset.Name)
		if whole {
			for _, w := range f.board.widgets() {
				if w.Title != "" {
					s.say("  widget: %s (%s)", w.Title, w.Kind)
				}
			}
		}
	}
	if at == tabMonitor {
		u.watchedSaid(s, whole)
	}
	if !whole {
		return
	}
	s.say("monitoring sessions (session_data reads what one of them read):")
	some(s, list, func(x storage.Session) string {
		state := "stopped"
		if f.running[x.ID] {
			state = "polling every " + cadence(x.IntervalMs)
		}
		if _, late := f.overrun[x.ID]; late {
			state += ", unable to keep up"
		}
		return fmt.Sprintf("%s, id %s, %s: %s", cmpOr(x.Name, "no name"), x.ID, state, strings.Join(x.Targets, ", "))
	})
}

// watchedSaid is where the person is on the page of the Monitor: the models, or a device.
func (u *ui) watchedSaid(s *screenSaid, whole bool) {
	p := &u.watching
	if m := p.library; m != nil {
		if whole {
			s.say("the page of the models, a model being a preset: what is watched on a kind of device, and its limits")
		}
		if info := m.info(m.open); info != nil {
			s.name(info.Name)
			s.say("the model open: %s (%s)", info.Name, info.File)
		}
		return
	}
	if p.pane != nil {
		s.name(u.deviceName(p.pane.address))
		s.say("the device open: %s", p.pane.address)
	}
	if whole && p.searched != "" {
		s.say("the devices listed are those found by: %s", p.searched)
	}
	if a := &p.avail; whole && p.overPeriod() {
		last := "24 hours"
		if span := availSpans[a.span]; span > 24*time.Hour {
			last = fmt.Sprintf("%d days", int(span/(24*time.Hour)))
		}
		s.say("the list is of how much of the last %s each device answered (the tool availability), against a goal of %s", last, percentText(a.goal.Share))
		if a.all.known {
			s.say("%d of them, %d under the goal, %d with an outage, %d too little measured to tell", a.counts[availAll], a.counts[availBelow], a.counts[availCut], a.counts[availLittle])
		}
	}
}

func (u *ui) eventsSaid(s *screenSaid, whole bool) {
	p := &u.events
	search := strings.TrimSpace(p.search.Text())
	s.name(search)
	if q := u.incidents.pane; q != nil && q.known {
		s.name(numbered(q.number))
	}
	if !whole {
		return
	}
	u.incidentsSaid(s)
	for _, r := range u.maint.page.Now {
		s.say("maintenance %d in progress: %s", r.Window, u.maintenanceReason(r.Reason))
	}
	if u.incidents.all != nil || u.maint.all != nil {
		return // in the place of the journal
	}
	s.say("%d events listed, %d in all that nobody acknowledged", p.total, p.counts.Unacked)
	var by []string
	if len(p.filter.Categories) > 0 {
		by = append(by, "categories "+strings.Join(p.filter.Categories, ", "))
	}
	if p.filter.MinSeverity != "" {
		by = append(by, "at least "+p.filter.MinSeverity)
	}
	if p.filter.UnackedOnly {
		by = append(by, "not acknowledged")
	}
	if search != "" {
		by = append(by, "searched for "+search)
	}
	if len(by) > 0 {
		s.say("filtered: %s", strings.Join(by, "; "))
	}
	some(s, p.items, func(e events.Event) string {
		line := fmt.Sprintf("%s, %s, %s: %s", e.Ts, e.Severity, e.Source, e.Summary)
		if e.Acked {
			line += " (acknowledged)"
		}
		return line
	})
}

// incidentsSaid is the open incidents over the journal, and all that is known of the one
// beside it.
func (u *ui) incidentsSaid(s *screenSaid) {
	p := &u.incidents
	if !p.ever() {
		return
	}
	line := func(i incidents.Incident) string {
		on := ""
		if i.Assignee != "" {
			on = ", assigned to " + i.Assignee
		}
		return fmt.Sprintf("incident #%d, %s, %s, %s: %s (%d events, the last at %s%s)", i.Number, i.Status, i.Severity, cmpOr(i.Device, "no device"), i.Title, i.Events, cmpOr(i.LastAt, i.OpenedAt), on)
	}
	if l := p.all; l != nil {
		s.say("the list of the incidents, a person's own files on a few events: %d open, %d resolved, %d closed", l.page.Counts[incidents.Open], l.page.Counts[incidents.Resolved], l.page.Counts[incidents.Closed])
		some(s, l.page.Items, line)
	} else if len(p.open.Items) > 0 {
		s.say("%d open incidents, a person's own files on a few events", len(p.open.Items))
		some(s, p.severe(), line)
	}
	q := p.pane
	if q == nil || !q.known {
		return
	}
	s.say("beside it, the incident #%d and what happened in it, the last first:", q.number)
	some(s, q.story, func(h *happening) string {
		at := h.at.UTC().Format(time.RFC3339)
		if e := h.entry; e != nil {
			said := strings.TrimSpace(strings.Join([]string{e.Did, e.Was, e.Is, e.Text}, " "))
			if e.By != "" {
				said += " (by " + e.By + ")"
			}
			return at + ", " + said
		}
		line := fmt.Sprintf("%s, event %s of %s: %s", at, h.first.Event.OID, h.first.Event.Source, h.first.Event.Summary)
		if h.over {
			line += ", over at " + h.last.Event.Ts
		}
		return line
	})
}

func (u *ui) mibSaid(s *screenSaid, whole bool) {
	l, e := &u.lib, &u.editor
	if !l.editor {
		s.name(l.current)
		s.say("the MIB Library, searched for %q: %d modules", strings.TrimSpace(l.text.Text()), l.total)
		if l.current != "" {
			s.say("chosen: %s", l.current)
		}
		return
	}
	if e.src == nil {
		s.say("the MIB editor, with no file open")
		return
	}
	s.name(e.src.Name)
	s.say("the MIB editor, open on %s, with %d findings; mib_source reads it as it is written now", e.src.Name, len(e.an.Diagnostics))
	if whole {
		some(s, e.an.Diagnostics, func(d mib.Diagnostic) string {
			return fmt.Sprintf("line %d, %s: %s", d.Line, d.Severity, d.Message)
		})
	}
}

func (u *ui) networkSaid(s *screenSaid, whole bool) {
	p := &u.network
	view := p.view
	s.name(u.say(toolOf(view).name))
	s.say("the view: %s", netNamed[view])
	about := func(device string) {
		if device != "" {
			s.name(device)
			s.say("about: %s", device)
		}
	}
	switch view {
	case netDiscovery:
		about(strings.TrimSpace(p.cidr.Text()))
		answered := 0
		for _, r := range p.results {
			if r.Reachable {
				answered++
			}
		}
		if p.scanned {
			s.say("%d devices answered", answered)
		}
	case netIPScan:
		about(strings.TrimSpace(p.ips.addresses.Text()))
		s.say("%d addresses answered", len(p.ips.hosts))
		if len(p.ips.earlier) > 0 {
			n := p.ips.counts
			s.say("compared with an earlier scan: %d new, %d changed, %d that answer no more", n[scanCame], n[scanChanged], n[scanGone])
		}
		if h := p.ips.opened(); h != nil {
			s.name(h.IP)
			s.say("the machine chosen: %s %s, ports %s", h.IP, h.Name, portList(h.Ports, ", "))
		}
	case netPorts:
		about(p.ports.mapped)
		if q := strings.TrimSpace(p.ports.query.Text()); q != "" {
			s.say("searched for: %s", q)
		}
	case netTraffic:
		about(p.traffic.of)
	case netRoutes:
		about(readOnes(&p.routes.reads))
		if q := strings.TrimSpace(p.routes.find.Text()); q != "" {
			s.say("the address looked for: %s", q)
		}
	case netVPN:
		about(readOnes(&p.vpn.reads))
		if q := strings.TrimSpace(p.vpn.find.Text()); q != "" {
			s.say("the address looked for: %s", q)
		}
	case netClocks:
		about(readOnes(&p.clocks.reads))
	case netSubnet:
		about(strings.TrimSpace(p.tools.subnet.in.Text()))
	case netTime:
		u.timeSaid(s, about, whole)
	case netTopology:
		if !u.aside.open {
			u.mapSaid(s, whole)
		}
	case netPing:
		about(strings.TrimSpace(p.ping.target.Text()))
		if n := len(p.ping.replies); n > 0 {
			answered := 0
			for _, r := range p.ping.replies {
				if r.Answered() {
					answered++
				}
			}
			s.say("of the last %d echoes, %d answered", n, answered)
		}
	case netTraceroute:
		about(strings.TrimSpace(p.trace.target.Text()))
		if whole {
			u.pathSaid(s)
		}
	default:
		if page := u.pageOf(p.view); page != nil {
			page.said(u, s, about, whole)
		}
	}
}

// timeSaid is what was found of a time server: never its key.
func (u *ui) timeSaid(s *screenSaid, about func(string), whole bool) {
	t := &u.network.tools.time
	var found []ntp.Finding
	if r := t.ask.report; r != nil && r.Time != nil {
		about(r.Time.Server)
		found = r.Time.Findings
		if b := r.Time.Best(); whole && b != nil {
			s.say("stratum %d, offset %s, delay %s, by the computer that asked", b.Answer.Stratum, b.Offset, b.Delay)
		}
	}
	if r := t.ask.report; r != nil && r.NTS != nil {
		s.say("its NTS was tested too")
		found = append(slices.Clone(found), r.NTS.Findings...)
	}
	if r := t.load.report; r != nil {
		about(r.Server)
		s.say("a load test was made")
		found = append(slices.Clone(found), r.Findings...)
	}
	if whole {
		some(s, found, func(f ntp.Finding) string { return u.findingText(f) })
	}
}

// readOnes are the devices a view of the network shows the tables of.
func readOnes[T any](r *reads[T]) string {
	if r.only != "" {
		return r.only
	}
	var out []string
	for _, d := range r.devices {
		out = append(out, d.device)
	}
	if n := len(out) - screenListed; n > 0 {
		out = append(out[:screenListed], fmt.Sprintf("and %d more", n))
	}
	return strings.Join(out, ", ")
}

// mapSaid is the map: which, what of it is chosen or alone, how it is drawn, and in a
// few lines how the network is.
func (u *ui) mapSaid(s *screenSaid, whole bool) {
	p := &u.network.topo
	if len(p.doc.Maps) == 0 {
		return
	}
	m := p.shown()
	if len(p.doc.Maps) > 1 || m.Name != "" {
		s.name(u.mapName(m))
	}
	switch {
	case p.byID[p.selected] != nil:
		s.name(p.label(p.selected, &u.anon))
	case p.net != "" && p.groupAt[p.net] != nil:
		s.name(u.groupTitle(p.net))
	case p.linkNamed():
		if i, ok := p.linkAt[p.link]; ok {
			s.name(p.label(p.graph.Links[i].A, &u.anon) + " — " + p.label(p.graph.Links[i].B, &u.anon))
		}
	case p.only != nil:
		s.name(u.aloneName())
	}
	if !whole || p.all == nil {
		return
	}
	if p.planned() {
		s.lines = append(s.lines, u.planAsked(p.chosenNow(), screenListed)...)
		return
	}
	s.say("the map: %s", u.mapName(m))
	if at := p.readAt(); !at.IsZero() {
		s.say("last read at %s", at.Format(time.RFC3339))
	}
	s.say("drawn: %s", strings.Join(p.drawnSaid(), "; "))
	if q := strings.TrimSpace(p.find.Text()); q != "" {
		_, found := u.lookedFor()
		s.say("devices searched for %q: %d found", q, len(found))
	}
	s.lines = append(s.lines, u.countsAsked(screenListed)...)
	chosen := []string{}
	switch {
	case p.byID[p.selected] != nil:
		chosen = append([]string{"chosen on the map:"}, u.deviceAsked(p.selected)...)
	case p.net != "" && p.groupAt[p.net] != nil:
		chosen = append([]string{"chosen on the map:"}, u.groupAsked(p.net)...)
	case p.linkNamed():
		if i, ok := p.linkAt[p.link]; ok {
			chosen = append([]string{"chosen on the map, a link:"}, u.linkAsked(&p.graph.Links[i], true)...)
		}
	}
	s.lines = append(s.lines, chosen...)
}

// boardNamed is the list open beside the map.
var boardNamed = map[mapBoard]string{boardWeak: "the weak points", boardLoad: "the hot spots", boardLayers: "what the layers found", boardProblems: "the problems", boardBeside: "the plan beside what was read of the network"}

// drawnSaid is how the map is drawn: a view of it, said as the tool that proposes one
// names things.
func (p *topoPage) drawnSaid() []string {
	m := p.shown()
	out := []string{"grouped by " + cmpOr(m.Group, "network"), "shape " + cmpOr(m.Shape, "organic")}
	if m.Core {
		out = append(out, "the infrastructure alone, without what is plugged into it")
	}
	if m.Joined {
		out = append(out, "links joined between two groups")
	}
	if len(m.Layers) > 0 {
		out = append(out, "layers "+strings.Join(m.Layers, ", "))
	}
	if m.Traffic {
		out = append(out, "with the traffic of the links")
	}
	if n := len(p.folds); n > 0 {
		out = append(out, fmt.Sprintf("%d groups folded", n))
	}
	if o := p.only; o != nil {
		var ids []string
		for i := range p.graph.Nodes {
			if id := p.graph.Nodes[i].ID; !topology.FarEnd(p.graph.Nodes[i].Kind) {
				ids = append(ids, id)
			}
		}
		out = append(out, fmt.Sprintf("only %d devices are shown, the others hidden: %s", len(ids), p.namesOf(ids[:min(len(ids), screenListed)])))
	}
	if b := boardNamed[p.board]; b != "" {
		out = append(out, "beside it, the list of "+strings.TrimPrefix(b, "the "))
	}
	if p.trace.open && p.trace.path != nil {
		out = append(out, "with the way to "+p.trace.path.To.String())
	}
	return out
}

func (u *ui) screenUpdate(gtx C) {
	p := &u.m.assist.screen
	if p.leave.Clicked(gtx) {
		p.off, p.open = true, false
	}
	if p.back.Clicked(gtx) {
		p.off = false
	}
	if p.read.Clicked(gtx) {
		p.open = !p.open
		p.at = time.Time{}
	}
	if u.anon.on {
		p.open = false // it is sent as it is, and would be drawn so
	}
}

// screenView is the line above the question that says what goes with it.
func (u *ui) screenView(gtx C) D {
	a, th, tr := u.m.assist, u.th, u.tr
	c, p := th.C, &a.screen
	if a.accessRead && !a.access.Enabled {
		return D{}
	}
	line := func(glyph, text string, open bool) layout.Widget {
		return func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			col := c.Muted
			if open || p.read.Hovered() || gtx.Focused(&p.read) {
				col = c.TextLight
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, col) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Flexed(1, th.Label(12, col, text).Layout))
		}
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
		if p.off {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, line("eye-off", tr.T("native.assistant.screenOff"), false)),
				layout.Rigid(th.Button(&p.back, kit.Tertiary, tr.T("native.assistant.screenBack")).Smaller().Layout))
		}
		row := func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					said := line("eye", tr.T("native.assistant.screen", "what", u.anon.shownText(u.screenLabel())), p.open)
					if u.anon.on {
						return said(gtx)
					}
					return th.Tip(&p.readTip, tr.T("native.assistant.screenRead")).Layout(gtx, func(gtx C) D { return p.read.Layout(gtx, said) })
				}),
				layout.Rigid(func(gtx C) D {
					return th.Tip(&p.leaveTip, tr.T("native.assistant.screenLeave")).Layout(gtx, th.IconButton(&p.leave, "x").Smaller().Layout)
				}))
		}
		if !p.open {
			return row(gtx)
		}
		if gtx.Now.Sub(p.at) > time.Second {
			p.text, p.at = u.screenText(), gtx.Now
		}
		p.list.Axis = layout.Vertical
		lines := strings.Split(p.text, "\n")
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(180))
				return th.Card(gtx, 8, func(gtx C) D {
					return material.List(th.Material(), &p.list).Layout(gtx, len(lines), func(gtx C, i int) D {
						return th.Code(11, c.Muted, lines[i]).Wrapped(0).Layout(gtx)
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(row))
	})
}

// screenSent is what goes with the question being asked, and its name in the
// conversation: nothing when the person left it out.
func (u *ui) screenSent() (text, label string) {
	if u.m.assist.screen.off {
		return "", ""
	}
	return u.screenText(), u.screenLabel()
}
