package native

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/syslog"
)

func (t *syslogTool) view(u *ui, gtx C) D {
	th, tr := u.th, u.tr
	fields := u.withFrom(u.offered(&t.offer, u.toolFieldWide(tr.T("native.syslog.to"), &t.to, "logs.example.com", 230), t.collectors),
		u.toolSelect("", &t.way, 80, "UDP", "TCP", "TLS"),
		u.toolSelect(tr.T("native.syslog.format"), &t.how, 110, "RFC 5424", "RFC 3164"),
		toolRunButton(u, &t.run, u.notFromServer(), tr.T("native.syslog.send"), "arrow-up"),
		th.Button(&t.openHear, kit.Secondary, tr.T("native.syslog.hearOpen")).WithIcon("radio").Layout,
		t.more.button(u))
	under := t.more.line(t.options(u)...)
	if t.more.open && t.way.Selected == 2 && t.other.Value {
		under = append(under, u.pemField(&t.ca))
	}
	if t.hearing {
		under = append(under, th.Rule, func(gtx C) D { return t.hearForm(u, gtx) })
	}
	hint := tr.T("native.syslog.hint")
	if !t.hearing {
		return toolView(u, gtx, &t.run, toolPage{fields: fields, under: under, hint: hint, sections: t.sections(u)})
	}
	form := u.toolForm(fields, under...)
	heard := layout.Flexed(1, func(gtx C) D { return t.hearBody(u, gtx) })
	switch r := &t.run; {
	case r.report == nil && r.cancel == nil && r.failed == "":
		return u.toolCard(gtx, form, layout.Rigid(layout.Spacer{Height: 10}.Layout), heard)
	case r.report == nil:
		return u.toolCard(gtx, form, gapped(12, u.toolState(hint, r.cancel != nil, r.failed)), layout.Rigid(layout.Spacer{Height: 10}.Layout), heard)
	default:
		return u.toolCard(gtx, form, gapped(10, u.toolBar(r.from, r.cancel != nil, toolSaves(u, r, false)...)),
			layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Flexed(0.8, u.toolList(&r.list, t.sections(u))),
			layout.Rigid(layout.Spacer{Height: 10}.Layout), heard)
	}
}

// options are what is seldom changed.
func (t *syslogTool) options(u *ui) []func(C) D {
	tr := u.tr
	out := []func(C) D{u.toolSelect(tr.T("native.syslog.facility"), &t.facility, 100, syslog.Facilities[:]...),
		u.toolSelect(tr.T("native.syslog.level"), &t.level, 100, syslog.Severities[:]...),
		u.toolFieldWide(tr.T("native.syslog.howMany"), &t.lines, "1", 60),
		u.toolFieldWide(tr.T("native.syslog.howLong"), &t.octets, tr.T("native.syslog.shortest"), 90),
		u.toolFieldWide(tr.T("native.syslog.host"), &t.host, tr.T("native.syslog.thisOne"), 150)}
	if t.way.Selected == 2 {
		out = append(out, u.toolFieldWide(tr.T("native.syslog.certName"), &t.name, "logs.example.com", 170),
			u.th.Checkbox(&t.other, tr.T("native.time.otherAuthority")).Layout)
	}
	return out
}

func (t *syslogTool) hearForm(u *ui, gtx C) D {
	th, tr := u.th, u.tr
	action := th.Button(&t.hear, kit.Primary, tr.T("native.syslog.hear")).WithIcon("radio").Layout
	state := tr.T("native.syslog.hearHint")
	if t.on != 0 {
		action = th.Button(&t.mute, kit.Secondary, tr.T("common.stop")).WithIcon("square").Layout
		state = tr.T("native.syslog.hears", "port", t.on)
	}
	return u.rows(gtx, 8, func(gtx C) D {
		return kit.Flow(gtx, 12, u.toolFieldWide(tr.T("native.syslog.hearPort"), &t.port, strconv.Itoa(syslogPort), 70), action)
	}, u.sub(state))
}

// sections are what came of a test.
func (t *syslogTool) sections(u *ui) []toolSection {
	r := t.run.report
	if r == nil {
		return nil
	}
	return t.run.shown.kept(u, t.run.version, func() []toolSection {
		tr := u.tr
		about := toolSection{title: u.anon.shownAt(r.Collector), facts: []fact{{tr.T("native.syslog.mark"), r.Mark}}}
		add := func(name, value string) {
			if value != "" {
				about.facts = append(about.facts, fact{name, value})
			}
		}
		if len(r.Addresses) > 0 {
			shown := make([]string, len(r.Addresses))
			for i, a := range r.Addresses {
				shown[i] = u.anon.shownAddr(a)
			}
			add(tr.T("native.syslog.addresses"), strings.Join(shown, ", "))
		}
		if r.From != "" {
			add(tr.T("native.syslog.ends"), u.anon.shownText(r.From)+" → "+u.anon.shownText(r.To))
		}
		if c := r.TLS; c != nil {
			names := make([]string, len(c.Names))
			for i, n := range c.Names {
				names[i] = u.dnsText(n)
			}
			add("TLS", c.Version+", "+c.Cipher)
			add(tr.T("native.syslog.certificate"), strings.Join(names, ", "))
			add(tr.T("native.syslog.issuer"), u.dnsText(c.Issuer))
			add(tr.T("native.syslog.until"), c.Until.Local().Format("2006-01-02"))
		}
		out := []toolSection{u.verdict(r.Findings, u.syslogText), about}
		if len(r.Sent) > 0 {
			s := toolSection{title: tr.T("native.syslog.sent"), head: []string{tr.T("native.syslog.framing"), tr.T("native.syslog.lines"), tr.T("native.syslog.octets"), tr.T("native.syslog.became"), tr.T("native.syslog.first")},
				weights: []float32{1.2, 0.5, 0.6, 1.6, 5}}
			for _, x := range r.Sent {
				became := tr.T("native.syslog.nothingSaid")
				if x.Closed {
					became = tr.T("native.syslog.closed")
				}
				if x.Error != "" && x.Error != "EOF" {
					became = u.anon.shownSaid(x.Error)
				}
				s.rows = append(s.rows, []string{u.framingText(x.Framing), strconv.Itoa(x.Lines), strconv.Itoa(x.Octets), became, u.sentLine(x.Line, r.At)})
			}
			out = append(out, s)
		}
		return out
	})
}

// sentLine is a line as it left, but for the name of the machine in it in Anonymous Mode: it is
// this computer's when none was typed.
func (u *ui) sentLine(line string, at time.Time) string {
	if host := syslog.Read([]byte(line), at).Host; u.anon.on && host != "" {
		line = strings.Replace(line, " "+host+" ", " "+u.anon.host(host)+" ", 1)
	}
	return u.anon.shownText(line)
}

func (u *ui) framingText(framing string) string {
	switch framing {
	case syslog.Counted:
		return u.tr.T("native.syslog.framingCount")
	case syslog.Ended:
		return u.tr.T("native.syslog.framingEnd")
	}
	return u.tr.T("native.syslog.framingNone")
}

// syslogText is a finding of a test or of a line heard, in the window's language. Every code
// pkg/syslog has is here (syslogtool_test.go).
func (u *ui) syslogText(f finding.Finding) string {
	tr, args := u.tr, u.findingArgs(f)
	for i := 1; i < len(args); i += 2 {
		if s, ok := args[i].(string); ok {
			switch args[i-1] {
			case "at":
				args[i] = u.anon.shownAt(s)
			case "said", "from", "error":
				args[i] = u.anon.shownSaid(s)
			case "name":
				args[i] = u.dnsText(s)
			}
		}
	}
	ahead := len(f.Args) > 3 && f.Args[3] == "yes"
	switch f.Code {
	case "name":
		return tr.T("native.syslog.found.name", args...)
	case "given":
		return tr.T("native.syslog.found.given", args...)
	case "notTLS":
		return tr.T("native.syslog.found.notTLS")
	case "handshake":
		return tr.T("native.syslog.found.handshake", args...)
	case "refused":
		return tr.T("native.syslog.found.refused", args...)
	case "silent":
		return tr.T("native.syslog.found.silent", args...)
	case "unreached":
		return tr.T("native.syslog.found.unreached", args...)
	case "closedUDP":
		return tr.T("native.syslog.found.closedUDP", args...)
	case "sentUDP":
		return tr.T("native.syslog.found.sentUDP", args...)
	case "pieces":
		return tr.T("native.syslog.found.pieces", args...)
	case "taken":
		return tr.T("native.syslog.found.taken", args...)
	case "framings":
		return tr.T("native.syslog.found.framings", args...)
	case "wantsOurs":
		return tr.T("native.syslog.found.wantsOurs")
	case "endedTLS":
		return tr.T("native.syslog.found.endedTLS", args...)
	case "ended":
		return tr.T("native.syslog.found.ended", args...)
	case "counted":
		return tr.T("native.syslog.found.counted", args...)
	case "newline":
		return tr.T("native.syslog.found.newline", args...)
	case "longOld":
		return tr.T("native.syslog.found.longOld", args...)
	case "longNew":
		return tr.T("native.syslog.found.longNew", args...)
	case "clear":
		return tr.T("native.syslog.found.clear")
	case "untrusted":
		return tr.T("native.syslog.found.untrusted", args...)
	case "ends":
		return tr.T("native.syslog.found.ends", args...)
	case "noPriority":
		return tr.T("native.syslog.found.noPriority")
	case "priority":
		return tr.T("native.syslog.found.priority", args...)
	case "noHeader":
		return tr.T("native.syslog.found.noHeader")
	case "notText":
		return tr.T("native.syslog.found.notText")
	case "control":
		return tr.T("native.syslog.found.control", args...)
	case "long":
		return tr.T("native.syslog.found.long", args...)
	case "noDate":
		return tr.T("native.syslog.found.noDate")
	case "clockUnset":
		return tr.T("native.syslog.found.clockUnset")
	case "clockLost":
		return tr.T("native.syslog.found.clockLost")
	case "noZone":
		return tr.T("native.syslog.found.noZone")
	case "zone":
		if ahead {
			return tr.T("native.syslog.found.zoneAhead", args...)
		}
		return tr.T("native.syslog.found.zoneBehind", args...)
	case "clock":
		if ahead {
			return tr.T("native.syslog.found.clockAhead", args...)
		}
		return tr.T("native.syslog.found.clockBehind", args...)
	case "noHost":
		return tr.T("native.syslog.found.noHost")
	case "otherAddress":
		return tr.T("native.syslog.found.otherAddress", args...)
	case "localhost":
		return tr.T("native.syslog.found.localhost", args...)
	case "refusedOurs":
		return tr.T("native.syslog.found.refusedOurs", args...)
	case "endless":
		return tr.T("native.syslog.found.endless", args...)
	case "cut":
		return tr.T("native.syslog.found.cut")
	}
	return f.Code
}

// --- What is heard ---

func (t *syslogTool) hearBody(u *ui, gtx C) D {
	th, tr := u.th, u.tr
	if len(t.heard) == 0 {
		return D{Size: gtx.Constraints.Max}
	}
	items := []func(C) D{th.Label(13, th.C.Text, tr.T("native.syslog.heard", "count", len(t.heard))).Layout}
	if t.lost > 0 {
		items = append(items, th.Label(13, th.C.Warn, tr.T("native.syslog.lost", "count", t.lost)).Layout)
	}
	items = append(items, th.Checkbox(&t.wrongOnly, tr.T("native.syslog.wrongOnly", "count", t.wrong)).Layout,
		th.Button(&t.clear, kit.Tertiary, tr.T("common.clear")).WithIcon("trash-2").Smaller().Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 14, items...) }),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Flexed(1, func(gtx C) D {
			table := func(gtx C) D { return t.heardTable(u, gtx) }
			h := t.opened()
			if h == nil {
				return table(gtx)
			}
			return u.withPane(gtx, &t.side, table, func(gtx C) D { return t.heardDetails(u, gtx, h) })
		}))
}

// The table's columns.
const (
	heardTime = iota
	heardFrom
	heardLevel
	heardHost
	heardApp
	heardText
	heardWrong
)

func levelText(l *syslog.Line) string {
	if l.Severity() < 0 {
		return "-"
	}
	return syslog.Facilities[l.Facility()] + "." + syslog.Severities[l.Severity()]
}

// gravest is what is worst about a line, "" when nothing is wrong.
func (u *ui) gravest(list []finding.Finding) (string, finding.Grade) {
	if worst(list) < finding.Warn {
		return "", finding.Good
	}
	f := slices.MaxFunc(list, func(a, b finding.Finding) int { return cmp.Compare(a.Grade, b.Grade) })
	return u.syslogText(f), f.Grade
}

func (t *syslogTool) heardTable(u *ui, gtx C) D {
	th, tr := u.th, u.tr
	c := th.C
	rows := t.rows
	text := func(i, col int) string {
		h := &rows[i]
		switch col {
		case heardTime:
			return heardAt(h.Received)
		case heardFrom:
			return u.anon.shownAddr(h.From.Addr().String()) + " " + strings.ToUpper(h.Protocol)
		case heardLevel:
			return levelText(&h.Line)
		case heardHost:
			return dashed(u.anon.shownHost(h.Host))
		case heardApp:
			return dashed(h.App)
		case heardText:
			return u.anon.shownText(h.Text)
		}
		said, _ := u.gravest(h.Findings)
		return said
	}
	return th.Table(&t.table, kit.TableModel{
		Columns: []kit.TableColumn{
			heardTime:  {ID: "time", Title: tr.T("native.syslog.received"), Width: 102, Mono: true},
			heardFrom:  {ID: "from", Title: tr.T("native.syslog.from"), Width: 140, Mono: true},
			heardLevel: {ID: "level", Title: tr.T("native.syslog.level2"), Width: 115, Mono: true},
			heardHost:  {ID: "host", Title: tr.T("native.syslog.hostCol"), Width: 110},
			heardApp:   {ID: "app", Title: tr.T("native.syslog.app"), Width: 100},
			heardText:  {ID: "text", Title: tr.T("native.syslog.text"), Width: 190, Grow: 3},
			heardWrong: {ID: "wrong", Title: tr.T("native.syslog.wrong"), Width: 200, Grow: 2},
		},
		Rows:    len(rows),
		Version: t.version,
		Key:     func(i int) any { return rows[i].n },
		Text:    text,
		SortKey: func(i, col int) string {
			switch col {
			case heardTime:
				return rows[i].Received.UTC().Format(time.RFC3339Nano)
			case heardLevel:
				return strconv.Itoa(rows[i].Severity())
			}
			return text(i, col)
		},
		Cell: func(gtx C, i, col int) D {
			said, fg := text(i, col), c.Text
			sev := rows[i].Severity()
			_, grade := u.gravest(rows[i].Findings)
			switch {
			case col == heardWrong:
				fg = u.gradeColour(gradeOf(grade))
			case col == heardLevel && sev >= 0 && sev <= 3:
				fg = c.Bad
			case col == heardLevel && sev == 4:
				fg = c.Warn
			case said == "-", col == heardLevel:
				fg = c.TextLight
			}
			if col <= heardLevel {
				return th.Code(12, fg, said).Layout(gtx)
			}
			return th.Label(13, fg, said).Layout(gtx)
		},
	}).Layout(gtx)
}

// heardDetails is a line whole, with all that is wrong with it.
func (t *syslogTool) heardDetails(u *ui, gtx C, h *syslogHeard) D {
	th, tr := u.th, u.tr
	var parts []layout.Widget
	for _, f := range h.Findings {
		parts = append(parts, func(gtx C) D { return u.foundLine(gtx, toolFound{gradeOf(f.Grade), u.syslogText(f)}) })
	}
	var facts []fact
	add := func(name, value string) {
		if value != "" {
			facts = append(facts, fact{name, value})
		}
	}
	way := strings.ToUpper(h.Protocol)
	if h.Framing != "" {
		way += ", " + u.framingText(h.Framing)
	}
	add(tr.T("native.syslog.received"), heardAt(h.Received))
	add(tr.T("native.syslog.from"), u.anon.shownText(h.From.String()))
	add(tr.T("native.syslog.by"), way)
	add(tr.T("native.syslog.written"), map[string]string{syslog.RFC5424: "RFC 5424", syslog.RFC3164: "RFC 3164"}[h.Format])
	if h.Priority >= 0 {
		add(tr.T("native.syslog.level2"), levelText(&h.Line)+" <"+strconv.Itoa(h.Priority)+">")
	}
	if !h.At.IsZero() {
		add(tr.T("native.syslog.date"), h.At.Format("2006-01-02 15:04:05.999 -07:00"))
	}
	add(tr.T("native.syslog.hostCol"), u.anon.shownHost(h.Host))
	add(tr.T("native.syslog.app"), h.App)
	add("PROCID", h.Proc)
	add("MSGID", h.ID)
	add(tr.T("native.syslog.data"), u.anon.shownText(h.Data))
	add(tr.T("native.syslog.octets"), strconv.Itoa(h.Octets))
	parts = append(parts, func(gtx C) D { return u.factLines(gtx, facts) })
	if h.Text != "" {
		parts = append(parts, th.Label(13, th.C.Text, tr.T("native.syslog.text")).Bold().Layout, th.Code(12, th.C.Text, u.anon.shownText(h.Text)).Wrapped(40).Layout)
	}
	return u.paneCard(gtx, tr.T("native.syslog.line"), &t.close, &t.pane, parts)
}
