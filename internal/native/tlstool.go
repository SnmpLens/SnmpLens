package native

import (
	"context"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/tlscheck"
)

// What a server's TLS and its certificate are (design/advanced-tools.md).
type tlsTool struct {
	init   bool
	server widget.Editor
	// protocol is what is spoken before TLS: the port's own at first, then each there is.
	protocol kit.Select
	named    widget.Bool
	name     widget.Editor
	other    widget.Bool
	ca       widget.Editor
	pem      widget.Clickable
	run      toolRun[tlscheck.Report]
}

var pemFilter = app.FileFilter{DisplayName: "PEM", Pattern: "*.pem"}

func (t *tlsTool) ensure() {
	if t.init {
		return
	}
	t.init = true
	for _, ed := range []*widget.Editor{&t.server, &t.name, &t.run.port} {
		ed.SingleLine, ed.Submit = true, true
	}
}

func (t *tlsTool) update(u *ui, gtx C) {
	t.ensure()
	t.protocol.Update(gtx, len(tlscheck.Protocols)+1)
	if t.run.wants(gtx, &t.server, &t.run.port, &t.name) {
		t.check(u)
	}
	toolExports(u, gtx, &t.run, t.sections(u), "tls")
	if t.pem.Clicked(gtx) && t.run.report != nil {
		if pem := t.run.report.PEM(); pem != "" {
			u.saveExport(export{name: "snmplens-certificates-" + fileStamp(gtx.Now) + ".pem", filter: pemFilter, data: []byte(pem)})
		}
	}
}

// asked is what the form asks for, without what is not filled in rightly.
func (t *tlsTool) asked() tlscheck.Request {
	q := tlscheck.Request{Server: strings.TrimSpace(t.server.Text())}
	q.Port, _ = strconv.Atoi(strings.TrimSpace(t.run.port.Text()))
	if t.protocol.Selected > 0 {
		q.Protocol = tlscheck.Protocols[t.protocol.Selected-1].Name
	}
	if t.named.Value {
		q.Name = strings.TrimSpace(t.name.Text())
	}
	if t.other.Value {
		q.CA = strings.TrimSpace(t.ca.Text())
	}
	return q
}

func (t *tlsTool) check(u *ui) {
	q := t.asked()
	missing := func(key string) { u.m.tell(message{key: key}, kit.StateBad) }
	switch why := u.notFromServer(); {
	case why != "":
		u.m.tell(message{text: why}, kit.StateBad)
		return
	case q.Server == "":
		missing("native.tls.serverMissing")
		return
	case t.named.Value && q.Name == "":
		missing("native.tls.nameMissing")
		return
	case t.other.Value && q.CA == "":
		missing("native.tls.authorityMissing")
		return
	}
	if _, ok := u.numberTyped(&t.run.port, 0, 1, 65535); !ok {
		return
	}
	begin(u, &t.run, func(ctx context.Context, tools app.NetTools, said func(tlscheck.Report)) (tlscheck.Report, error) {
		return tools.CheckTLS(ctx, q, said)
	})
}

func (t *tlsTool) view(u *ui, gtx C) D {
	tr, th := u.tr, u.th
	_, port, _ := t.asked().Target()
	usual := t.asked()
	usual.Protocol = ""
	_, _, byPort := usual.Target()
	protocols := []string{tr.T("native.tls.byPort", "protocol", protocolText(byPort))}
	for _, p := range tlscheck.Protocols {
		protocols = append(protocols, protocolText(p.Name))
	}
	fields := u.withFrom(u.toolFieldWide(tr.T("native.tls.server"), &t.server, "www.example.com", 230),
		u.toolFieldWide(tr.T("native.tool.portLabel"), &t.run.port, strconv.Itoa(port), 70),
		u.toolSelect(tr.T("native.tls.protocol"), &t.protocol, 190, protocols...),
		th.Checkbox(&t.named, tr.T("native.tls.otherName")).Layout)
	if t.named.Value {
		fields = append(fields, u.toolFieldWide(tr.T("native.tls.nameLabel"), &t.name, "www.example.com", 200))
	}
	fields = append(fields, th.Checkbox(&t.other, tr.T("native.tls.otherAuthority")).Layout,
		toolRunButton(u, &t.run, u.notFromServer(), tr.T("native.tls.check"), "shield-check"))
	page := toolPage{fields: fields, hint: tr.T("native.tls.hint"), sections: t.sections(u)}
	if t.other.Value {
		page.under = []layout.Widget{u.pemField(&t.ca)}
	}
	if r := t.run.report; r != nil && r.Certificate != nil {
		page.more = []func(C) D{th.Button(&t.pem, kit.Tertiary, "PEM").WithIcon("download").Smaller().Layout}
	}
	return toolView(u, gtx, &t.run, page)
}

func (t *tlsTool) running() bool { return t.run.cancel != nil }

// take is given a host, an address, or either with its port, as the IP scanner has them. What
// was chosen for another server goes, or port 993 would be spoken to in its words. An
// authority stays: it is a company's, and not a server's.
func (t *tlsTool) take(_ *ui, typed string) {
	t.ensure()
	t.server.SetText(typed)
	t.run.port.SetText("")
	t.name.SetText("")
	t.protocol.Selected, t.named.Value = 0, false
}

func (t *tlsTool) said(u *ui, s *screenSaid, about func(string), whole bool) {
	r := t.run.report
	if r == nil {
		return
	}
	about(r.Server)
	if !whole {
		return
	}
	s.say("asked on port %d, over %s, for the name %s", r.Port, protocolText(r.Protocol), r.Name)
	some(s, r.Findings, func(f finding.Finding) string { return u.tlsFound(f, r) })
}
