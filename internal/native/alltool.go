package native

import (
	"context"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/tlscheck"
)

// Everything about one address (design/network-list.md): what each tool that applies to it
// says at once, a line a tool, each leading to its tool with what was found, so that nothing
// is asked twice. It is no tool of its own beside them: it asks theirs, with what needs
// nothing from the person, and never sends identifiers to an address that is no target.
type allTool struct {
	init   bool
	target widget.Editor
	ask    toolRun[allReport]
	lines  map[string]*widget.Clickable
}

// allReport is what each said, by whoever asked: an agent asks the same (internal/app).
type allReport = app.AddressReport

// allPart is one line: what it is about, the tool it leads to, and what is said of it. When
// nothing there answers to it, which is no fault, says gives no sentence.
type allPart struct {
	id   string
	view int
	name message
	says func(u *ui, r *allReport) (kit.State, string)
	// open gives the tool what was found; it has the address already.
	open func(u *ui, r *allReport)
}

var allParts = []allPart{
	{"name", netDNS, message{key: "native.all.name"}, (*ui).allName, func(u *ui, r *allReport) {
		// The form asks what the report answers, whatever it held.
		d := &u.network.pages.dns
		d.typ.Selected = slices.Index(dnsTypes, dnscheck.AllTypes)
		d.servers.SetText("")
		d.examine.Value = false
		found(&d.ask, r.Name)
	}},
	{"ping", netPing, message{key: "network.ping"}, (*ui).allPing, func(*ui, *allReport) {}},
	{"path", netTraceroute, message{key: "network.traceroute"}, (*ui).allPath, func(u *ui, r *allReport) {
		p := &u.network.trace
		p.chosen, p.chartSt = 0, chartState{}
		found(&p.ask, r.Path)
	}},
	{"ports", netIPScan, message{key: "native.all.ports"}, (*ui).allPortsSaid, func(*ui, *allReport) {}},
	{"tls", netTLS, message{key: "native.all.tls"}, (*ui).allTLS, func(u *ui, r *allReport) {
		// The certificate alone was read: the tool looks at the rest.
		if at, _ := worstTLS(r); at != nil {
			t := &u.network.pages.tls
			t.take(u, net.JoinHostPort(r.Target, strconv.Itoa(at.Port)))
			t.check(u)
		}
	}},
	{"snmp", netSNMP, message{key: "native.all.snmp"}, (*ui).allSNMP, func(u *ui, r *allReport) {
		if r.SNMP != nil {
			u.network.pages.snmp.device.SetText(r.SNMP.Target) // which may name a port
		}
		found(&u.network.pages.snmp.ask, r.SNMP)
	}},
	{"time", netTime, message{key: "native.all.time"}, (*ui).allTime, func(u *ui, r *allReport) {
		if r.Time != nil {
			found(&u.network.tools.time.ask, &timeReport{Time: r.Time})
		}
	}},
	{"dns", netDNS, message{key: "native.all.dns"}, (*ui).allDNS, func(u *ui, r *allReport) {
		d := &u.network.pages.dns
		d.name.SetText(".")
		d.typ.Selected = slices.Index(dnsTypes, "NS")
		d.servers.SetText(r.Target)
		d.examine.Value = true
		found(&d.ask, r.DNS)
	}},
}

// found gives a tool the report another page had made, as if it had asked.
func found[R any](r *toolRun[R], rep *R) {
	if rep == nil {
		return
	}
	if r.cancel != nil {
		r.cancel()
	}
	r.gen++
	r.version++
	r.cancel, r.report, r.failed = nil, rep, ""
}

func (t *allTool) ensure() {
	if t.init {
		return
	}
	t.init = true
	t.target.SingleLine, t.target.Submit = true, true
	t.lines = map[string]*widget.Clickable{}
	for _, p := range allParts {
		t.lines[p.id] = new(widget.Clickable)
	}
}

func (t *allTool) update(u *ui, gtx C) {
	t.ensure()
	if t.ask.wants(gtx, &t.target) {
		t.look(u)
	}
	toolExports(u, gtx, &t.ask, t.sections(u), "address")
	for _, p := range allParts {
		if r := t.ask.report; t.lines[p.id].Clicked(gtx) && r != nil {
			from := t.ask.from
			u.takeTo(p.view, r.Target)
			if u.leaves() == from {
				p.open(u, r)
			}
		}
	}
}

func (t *allTool) look(u *ui) {
	typed := pasted(t.target.Text())
	host, _ := netaddr.SplitTarget(typed, 0)
	if host == "" || netaddr.ValidTarget(host) != nil {
		u.m.tell(message{key: "native.all.missing"}, kit.StateBad)
		return
	}
	if why := u.notFromServer(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	// Identifiers are sent to a target and to nobody else.
	device, listed := u.targetTyped(typed)
	reason := func(err error) string { return u.reason(u.snmpRefused(err)) }
	begin(u, &t.ask, func(ctx context.Context, tools app.NetTools, said func(allReport)) (allReport, error) {
		q := app.AddressTest{Host: host, Names: true, Reason: reason}
		if listed {
			q.Device = device.Address
		}
		return app.AskAddress(ctx, tools, q, said), nil
	})
}

// testAll opens the page on an address found elsewhere, and asks.
func (u *ui) testAll(address string) { u.takeTo(netAll, address) }

// worstOf is the finding that matters the most, the first of its grade: nil when all is well.
func worstOf(list []finding.Finding) *finding.Finding {
	var at *finding.Finding
	for i := range list {
		if f := &list[i]; f.Grade >= finding.Warn && (at == nil || f.Grade > at.Grade) {
			at = f
		}
	}
	return at
}

func (u *ui) allName(r *allReport) (kit.State, string) {
	var values []string
	more := 0
	for _, typ := range r.Name.Types {
		a := r.Name.Main(typ)
		if a == nil {
			continue
		}
		for _, rec := range a.Records {
			if rec.Type != "A" && rec.Type != "AAAA" && rec.Type != "PTR" {
				continue
			}
			if text := u.dnsText(strings.TrimSuffix(rec.Value, ".")); !slices.Contains(values, text) {
				if len(values) == 4 {
					more++
					continue
				}
				values = append(values, text)
			}
		}
	}
	text := strings.Join(values, ", ")
	if more > 0 {
		text += " +" + strconv.Itoa(more)
	}
	if f := worstOf(r.Name.Findings); f != nil && text == "" {
		if netaddr.IsIPLiteral(r.Target) && (f.Code == "noName" || f.Code == "noData") {
			return kit.StateValue, u.tr.T("native.all.noName")
		}
		return gradeOf(f.Grade), u.dnsFound(*f)
	}
	if text == "" {
		return kit.StateValue, u.tr.T("native.all.noName")
	}
	return kit.StateGood, text
}

func (u *ui) allPing(r *allReport) (kit.State, string) {
	p := r.Ping
	switch {
	case p.Received == 0 && r.Up():
		return kit.StateValue, u.tr.T("native.all.noEcho")
	case p.Received == 0:
		return kit.StateWarn, u.tr.T("native.all.silent")
	}
	state := kit.StateGood
	if p.Received < p.Sent {
		state = kit.StateWarn
	}
	return state, u.tr.T("native.all.echoes", "back", p.Received, "sent", p.Sent, "time", lengthText(time.Duration(p.AvgMs*float64(time.Millisecond))))
}

func (u *ui) allPath(r *allReport) (kit.State, string) {
	if len(r.Path.Found) == 0 {
		return kit.StateValue, ""
	}
	f := &r.Path.Found[0]
	if w := worstOf(r.Path.Found); w != nil {
		f = w
	}
	state := gradeOf(f.Grade)
	if r.Path.Reached == 0 && r.Up() {
		state = kit.StateValue // it drops what the way is followed with, as the ping says
	}
	return state, u.pathWords(r.Path, *f)
}

// worstTLS is the certificate that matters the most, and what is said of it.
func worstTLS(r *allReport) (at *tlscheck.Report, what *finding.Finding) {
	for i := range r.TLS {
		one := &r.TLS[i]
		f := worstOf(one.Certificate.Findings)
		if at == nil || f != nil && (what == nil || f.Grade > what.Grade) {
			at, what = one, f
		}
	}
	return at, what
}

func (u *ui) allTLS(r *allReport) (kit.State, string) {
	at, f := worstTLS(r)
	if at == nil {
		return kit.StateValue, ""
	}
	state := kit.StateGood
	if f != nil {
		switch state = gradeOf(f.Grade); f.Code {
		case "cert.self":
			return kit.StateWarn, strconv.Itoa(at.Port) + ": " + u.tr.T("native.all.selfSigned")
		case "cert.authority", "cert.unsent":
			state = kit.StateWarn // a company's own, which this computer was not given
		}
	} else if i := slices.IndexFunc(at.Certificate.Findings, func(f finding.Finding) bool { return f.Code == "cert.good" }); i >= 0 {
		f = &at.Certificate.Findings[i]
	} else {
		return kit.StateValue, ""
	}
	ports := []string{strconv.Itoa(at.Port)}
	if state == kit.StateGood {
		for _, one := range r.TLS[1:] {
			ports = append(ports, strconv.Itoa(one.Port))
		}
	}
	return state, strings.Join(ports, ", ") + ": " + u.certificateFound(*f)
}

func (u *ui) allPortsSaid(r *allReport) (kit.State, string) {
	if len(r.Ports.Hosts) == 0 || len(r.Ports.Hosts[0].Ports) == 0 {
		return kit.StateValue, u.tr.T("native.all.noPort", "count", len(strings.Split(app.AddressPorts, ",")))
	}
	h := r.Ports.Hosts[0]
	list := make([]string, len(h.Ports))
	for i, port := range h.Ports {
		list[i] = strconv.Itoa(port)
		for _, s := range h.Services {
			if s.Port == port && s.Is() != "" {
				list[i] += " " + u.anon.shownText(s.Is())
			}
		}
	}
	return kit.StateGood, strings.Join(list, ", ")
}

func (u *ui) allSNMP(r *allReport) (kit.State, string) {
	if r.SNMP == nil {
		return kit.StateValue, u.tr.T("native.all.noTarget")
	}
	if f := worstOf(r.SNMP.Findings); f != nil {
		return gradeOf(f.Grade), u.snmpFindingText(*f)
	}
	for _, f := range r.SNMP.Findings {
		if f.Code == "answers" {
			return kit.StateGood, u.snmpFindingText(f)
		}
	}
	return kit.StateValue, ""
}

func (u *ui) allTime(r *allReport) (kit.State, string) {
	best := r.Time.Best()
	if best == nil {
		for _, e := range r.Time.Versions {
			if e.Answer != nil {
				if f := worstOf(r.Time.Findings); f != nil {
					return gradeOf(f.Grade), u.findingText(*f)
				}
			}
		}
		return kit.StateValue, ""
	}
	if f := worstOf(r.Time.Findings); f != nil {
		return gradeOf(f.Grade), u.findingText(*f)
	}
	return kit.StateGood, u.tr.T("native.all.clock", "offset", u.offsetWords(best.Offset), "stratum", int(best.Answer.Stratum))
}

func (u *ui) allDNS(r *allReport) (kit.State, string) {
	answered := false
	for _, a := range r.DNS.Answers {
		answered = answered || a.Code != ""
	}
	if !answered {
		return kit.StateValue, ""
	}
	if f := worstOf(r.DNS.Findings); f != nil {
		return gradeOf(f.Grade), u.dnsFound(*f)
	}
	for _, f := range r.DNS.Findings {
		if f.Code == "resolves" || f.Code == "ownOnly" {
			return kit.StateGood, u.dnsFound(f)
		}
	}
	return kit.StateGood, u.tr.T("native.all.answersDNS")
}

// allLine is a line as it is drawn: asking says that its tool has not ended.
type allLine struct {
	part   *allPart
	state  kit.State
	text   string
	asking bool
}

// allLines are the lines there are to show, and what nothing there answers to.
func (u *ui) allLines(r *allReport, asking bool) (lines []allLine, absent []string) {
	for i := range allParts {
		p := &allParts[i]
		line := allLine{part: p}
		switch went := r.Ended(p.id); {
		case went == nil && !asking:
			continue // stopped before it ended
		case went == nil:
			line.asking, line.text = true, u.tr.T("native.tool.asking")
		case went.Error == app.ErrNoAddress.Error():
			continue // the name says it
		case went.Error != "":
			line.state, line.text = kit.StateWarn, went.Error
		default:
			if line.state, line.text = p.says(u, r); line.text == "" {
				absent = append(absent, u.say(p.name))
				continue
			}
		}
		lines = append(lines, line)
	}
	return lines, absent
}

// sections are the same as a text, to be copied.
func (t *allTool) sections(u *ui) []toolSection {
	return t.ask.shown.kept(u, t.ask.version, func() []toolSection {
		r := t.ask.report
		if r == nil {
			return []toolSection{}
		}
		lines, absent := u.allLines(r, false)
		s := toolSection{title: u.dnsText(r.Target)}
		for _, l := range lines {
			s.found = append(s.found, toolFound{l.state, u.say(l.part.name) + ": " + l.text})
		}
		if len(absent) > 0 {
			s.found = append(s.found, toolFound{kit.StateValue, u.tr.T("native.all.absent", "names", strings.Join(absent, ", "))})
		}
		return []toolSection{s}
	})
}

func (t *allTool) view(u *ui, gtx C) D {
	th, tr := u.th, u.tr
	form := u.toolForm(u.withFrom(
		u.toolFieldWide(tr.T("native.all.target"), &t.target, "192.168.1.10", 260),
		toolRunButton(u, &t.ask, u.notFromServer(), tr.T("native.all.run"), "search"),
	))
	r := t.ask.report
	if r == nil {
		return u.toolCard(gtx, form, gapped(12, u.toolState(tr.T("native.all.hint"), t.running(), t.ask.failed)))
	}
	lines, absent := u.allLines(r, t.running())
	rows := make([]layout.Widget, 0, len(lines)+1)
	for _, l := range lines {
		rows = append(rows, func(gtx C) D { return t.entry(u, gtx, l) })
	}
	if len(absent) > 0 {
		rows = append(rows, u.sub(tr.T("native.all.absent", "names", strings.Join(absent, ", "))))
	}
	t.ask.list.Axis = layout.Vertical
	return u.toolCard(gtx, form, gapped(10, u.toolBar(t.ask.from, t.running(), toolSaves(u, &t.ask, false)...)),
		layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Flexed(1, func(gtx C) D {
			return material.List(th.Material(), &t.ask.list).Layout(gtx, 1, func(gtx C, _ int) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(allWidth))
				return th.Card(gtx, 8, func(gtx C) D { return u.rows(gtx, 2, rows...) })
			})
		}))
}

// allWidth is as wide as a line is read at a glance.
const allWidth = unit.Dp(900)

func (t *allTool) entry(u *ui, gtx C, l allLine) D {
	glyph := map[kit.State]string{kit.StateGood: "circle-check", kit.StateWarn: "triangle-alert", kit.StateBad: "circle-x"}[l.state]
	tint := u.gradeColour(l.state)
	if l.asking {
		glyph, tint = toolOf(l.part.view).icon, u.th.C.Muted
	}
	return u.th.Entry(t.lines[l.part.id], cmpOr(glyph, "circle-alert"), u.say(l.part.name)).Tinted(tint).Saying(l.text).Off(l.asking).
		Ending(func(gtx C) D { return icon.Layout(gtx, "chevron-right", 15, u.th.C.Muted) }).Layout(gtx)
}

func (t *allTool) running() bool { return t.ask.cancel != nil }

// take asks at once: whoever chose this for an address has said all there is to say.
func (t *allTool) take(u *ui, typed string) {
	t.ensure()
	t.target.SetText(typed)
	t.look(u)
}

func (t *allTool) said(u *ui, s *screenSaid, about func(string), whole bool) {
	r := t.ask.report
	if r == nil {
		about(strings.TrimSpace(t.target.Text()))
		return
	}
	about(r.Target)
	if !whole {
		return
	}
	lines, absent := u.allLines(r, t.running())
	some(s, lines, func(l allLine) string { return u.say(l.part.name) + ": " + l.text })
	some(s, absent, func(name string) string { return u.tr.T("native.all.absent", "names", name) })
}
