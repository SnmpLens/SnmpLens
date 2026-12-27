package native

import (
	"cmp"
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/snmpdiag"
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

// allReport is what each said, nil for what was not asked or has not answered yet.
type allReport struct {
	Target string `json:"target"`
	// Address is where a name was found, for what asks an address alone.
	Address string    `json:"address,omitempty"`
	At      time.Time `json:"at"`

	Name  *dnscheck.Report    `json:"name,omitempty"`
	Ping  *network.PingResult `json:"ping,omitempty"`
	Path  *network.PathReport `json:"path,omitempty"`
	Ports *ipscan.Report      `json:"ports,omitempty"`
	// TLS is the certificate of each port that has one, and no more of them than that.
	TLS  []tlscheck.Report `json:"tls,omitempty"`
	SNMP *snmpdiag.Report  `json:"snmp,omitempty"`
	Time *ntp.Report       `json:"time,omitempty"`
	DNS  *dnscheck.Report  `json:"dns,omitempty"`
	// Went are those that ended, and why one could not be asked.
	Went []allWent `json:"went,omitempty"`
}

type allWent struct {
	Part  string `json:"part"`
	Error string `json:"error,omitempty"`
}

func (r *allReport) went(part string) *allWent {
	for i := range r.Went {
		if r.Went[i].Part == part {
			return &r.Went[i]
		}
	}
	return nil
}

// up says that something answered there, whatever it was.
func (r *allReport) up() bool {
	return r.Ping != nil && r.Ping.Received > 0 || r.Ports != nil && len(r.Ports.Hosts) > 0
}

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

// allPorts are those that say what a machine is: what the scanner asks first, the
// directories, the mail, the databases, and those of the other tools.
const allPorts = "21,22,23,25,53,80,110,135,139,143,389,443,445,465,515,587,631,636,853,993,995,1433,3306,3389,5060,5432,5900,8080,8443,9100"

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
		if !listed {
			return askAll(ctx, tools, host, "", reason, said), nil
		}
		return askAll(ctx, tools, host, device.Address, reason, said), nil
	})
}

// testAll opens the page on an address found elsewhere, and asks.
func (u *ui) testAll(address string) { u.takeTo(netAll, address) }

// askAll has each tool ask, beside each other: device is the target it is, "" when it is none.
// Whoever is given a report may keep it: what is in it is not written again.
func askAll(ctx context.Context, tools app.NetTools, host, device string, reason func(error) string, said func(allReport)) allReport {
	r := allReport{Target: host, At: time.Now()}
	var mu sync.Mutex
	var all sync.WaitGroup
	// where is the address of the host: what finds it first says so.
	where, once := make(chan string, 1), sync.Once{}
	at := func(address string) {
		if address, _ = netaddr.SplitTarget(address, 0); netaddr.IsIPLiteral(address) {
			once.Do(func() {
				mu.Lock()
				r.Address = address
				mu.Unlock()
				where <- address
			})
		}
	}
	at(host)
	each := func(part string, ask func() (func(), error)) {
		all.Go(func() {
			took, err := ask()
			mu.Lock()
			defer mu.Unlock()
			if ctx.Err() != nil {
				return // cut short, it would say that nothing answers where it had not ended asking
			}
			went := allWent{Part: part}
			if err != nil {
				went.Error = reason(err)
			} else {
				took()
			}
			r.Went = append(slices.Clone(r.Went), went)
			said(r)
		})
	}
	var finders sync.WaitGroup
	finders.Add(2)
	each("name", func() (func(), error) {
		defer finders.Done()
		rep, err := tools.CheckDNS(ctx, dnscheck.Request{Name: host, Type: dnscheck.AllTypes}, func(dnscheck.Report) {})
		for _, typ := range []string{"A", "AAAA"} {
			for _, a := range rep.Answers {
				for _, rec := range a.Records {
					if rec.Type == typ {
						at(rec.Value)
					}
				}
			}
		}
		return func() { r.Name = &rep }, err
	})
	each("ping", func() (func(), error) {
		defer finders.Done()
		var tally network.PingTally
		var one sync.Mutex
		var failed string
		err := tools.Ping(ctx, network.PingOptions{Target: host, Count: 4, Interval: network.MinPingInterval, Timeout: 2 * time.Second, Size: network.DefaultPingSize}, func(p network.PingReply) {
			one.Lock()
			defer one.Unlock()
			if p.Status == network.PingFailed {
				failed = p.Err
				return
			}
			tally.Add(p)
			at(p.From)
		})
		one.Lock()
		defer one.Unlock()
		res := tally.Result(host)
		if err == nil && res.Sent == 0 && failed != "" {
			err = errors.New(failed)
		}
		return func() { r.Ping = &res }, err
	})
	each("path", func() (func(), error) {
		from, err := tools.From(ctx)
		if err != nil {
			return nil, err
		}
		if len(from.Path.Over) == 0 || from.Path.Over[0] == network.PathTCP {
			return nil, errNowhere
		}
		q := network.PathRequest{Target: host, Over: from.Path.Over[0], Rounds: allRounds, Every: time.Second, Names: true}
		tally := network.NewPathTally(q)
		var one sync.Mutex
		err = tools.Path(ctx, q, func(n network.PathNews) {
			one.Lock()
			defer one.Unlock()
			tally.Take(n)
		})
		one.Lock()
		defer one.Unlock()
		rep := tally.Report()
		return func() { r.Path = &rep }, err
	})
	nowhere := make(chan struct{})
	go func() { finders.Wait(); close(nowhere) }()
	open := make(chan ipscan.Host, 1)
	each("ports", func() (func(), error) {
		defer close(open)
		var address string
		select {
		case address = <-where:
		case <-nowhere:
			select {
			case address = <-where:
			default:
				return nil, errNowhere
			}
		}
		rep, err := tools.ScanIPs(ctx, app.IPScanRequest{Addresses: address, Ports: allPorts, Timeout: time.Second, Names: true, Services: true}, func(ipscan.Host) {}, func(int, int) {})
		if err == nil && len(rep.Hosts) > 0 {
			open <- rep.Hosts[0]
		}
		return func() { r.Ports = &rep }, err
	})
	each("tls", func() (func(), error) {
		list, err := certificates(ctx, tools, host, <-open)
		return func() { r.TLS = list }, err
	})
	each("snmp", func() (func(), error) {
		if device == "" {
			return func() {}, nil
		}
		rep, err := tools.DiagnoseSNMP(ctx, app.SNMPDiagnosis{Target: device, Whose: snmpdiag.WhoseOwn}, func(snmpdiag.Report) {})
		return func() { r.SNMP = &rep }, err
	})
	each("time", func() (func(), error) {
		rep, err := tools.AskTime(ctx, ntp.Request{Server: host, Readings: 2, Quick: true}, func(ntp.Report) {})
		return func() { r.Time = &rep }, err
	})
	each("dns", func() (func(), error) {
		rep, err := tools.CheckDNS(ctx, dnscheck.Request{Name: ".", Type: "NS", Servers: []string{host}, Examine: true}, func(dnscheck.Report) {})
		return func() { r.DNS = &rep }, err
	})
	all.Wait()
	return r
}

// allRounds is how many times the way is followed: enough for its steps, and for no share of
// what is lost.
const allRounds = 3

// allTLSPorts is how many ports have their certificate read, at the most, and allTLSAtOnce how
// many of them at once: a server refuses more than eight things at once of one person, and six
// others may be under way.
const (
	allTLSPorts  = 4
	allTLSAtOnce = 2
)

// certificates reads the certificate of each open port that has one, without the rest of what
// the tool asks. One that offers no TLS, on a port where it may, is not among them; the error
// is that of one that could not be asked, when none was read.
func certificates(ctx context.Context, tools app.NetTools, host string, h ipscan.Host) ([]tlscheck.Report, error) {
	var ports []tlscheck.Request
	add := func(port int, name string) {
		if len(ports) < allTLSPorts {
			ports = append(ports, tlscheck.Request{Server: host, Port: port, Name: name})
		}
	}
	for _, s := range h.Services {
		if !s.TLS {
			continue
		}
		// An address has the certificate of a name: it is that one's, and not said to be
		// another's.
		name := ""
		if len(s.Names) > 0 && netaddr.IsIPLiteral(host) {
			if name = strings.Replace(s.Names[0], "*", "www", 1); netaddr.ValidTarget(name) != nil {
				name = ""
			}
		}
		add(s.Port, name)
	}
	for _, port := range h.Ports {
		if p := tlscheck.ByPort(port); p != tlscheck.Direct && !slices.ContainsFunc(ports, func(q tlscheck.Request) bool { return q.Port == port }) {
			add(port, "")
		}
	}
	found := make([]*tlscheck.Report, len(ports))
	failed := make([]error, len(ports))
	turn := make(chan struct{}, allTLSAtOnce)
	var all sync.WaitGroup
	for i, q := range ports {
		all.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			ctx, enough := context.WithTimeout(ctx, 10*time.Second)
			defer enough()
			var one sync.Mutex
			keep := func(r tlscheck.Report) {
				one.Lock()
				defer one.Unlock()
				if r.Certificate != nil && found[i] == nil {
					found[i] = &r
					enough()
				}
			}
			r, err := tools.CheckTLS(ctx, q, keep)
			if err == nil {
				keep(r)
			} else if ctx.Err() == nil {
				failed[i] = err
			}
		})
	}
	all.Wait()
	var out []tlscheck.Report
	for _, r := range found {
		if r != nil {
			out = append(out, *r)
		}
	}
	if len(out) == 0 {
		return nil, cmp.Or(failed...)
	}
	return out, nil
}

// errNowhere is a name that nobody has an address for, and a way that cannot be followed.
var errNowhere = errors.New("this name has no address")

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
	case p.Received == 0 && r.up():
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
	if r.Path.Reached == 0 && r.up() {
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
		return kit.StateValue, u.tr.T("native.all.noPort", "count", len(strings.Split(allPorts, ",")))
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
		switch went := r.went(p.id); {
		case went == nil && !asking:
			continue // stopped before it ended
		case went == nil:
			line.asking, line.text = true, u.tr.T("native.tool.asking")
		case went.Error == errNowhere.Error():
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
