package native

import (
	"context"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/netaddr"
)

// The DNS lookup (design/advanced-tools.md): a name typed and Enter, and the answer. What
// looks further is a box to tick, on the same page. What was found is worded in dnsreport.go.
type dnsTool struct {
	init                bool
	name, servers, zone widget.Editor
	typ, offer          kit.Select

	compare, walk, secure, examine widget.Bool

	ask toolRun[dnscheck.Report]
}

// dnsTypes are the types offered: all the usual ones first, then each.
var dnsTypes = append([]string{dnscheck.AllTypes}, dnscheck.Types()...)

func (t *dnsTool) ensure() {
	if t.init {
		return
	}
	t.init = true
	for _, ed := range []*widget.Editor{&t.name, &t.servers, &t.zone} {
		ed.SingleLine, ed.Submit = true, true
	}
	t.typ.Selected = slices.Index(dnsTypes, "A")
}

func (t *dnsTool) update(u *ui, gtx C) {
	t.ensure()
	t.typ.Update(gtx, len(dnsTypes))
	refs := u.network.refs.DNSServers()
	if t.offer.Update(gtx, len(refs)+1) && t.offer.Selected > 0 {
		// Beside those that are there: several are compared.
		if there := dnscheck.SplitServers(t.servers.Text()); !slices.Contains(there, refs[t.offer.Selected-1]) {
			t.servers.SetText(strings.Join(append(there, refs[t.offer.Selected-1]), ", "))
		}
	}
	t.offer.Selected = 0
	if t.ask.wants(gtx, &t.name, &t.servers, &t.zone) {
		t.look(u)
	}
	toolExports(u, gtx, &t.ask, t.sections(u), "dns")
}

// typed is what the form asks.
func (t *dnsTool) typed() dnscheck.Request {
	name := pasted(t.name.Text())
	if host, port := netaddr.SplitTarget(name, 0); port != 0 {
		name = host
	}
	q := dnscheck.Request{
		Name: name, Type: dnsTypes[t.typ.Selected], Servers: dnscheck.SplitServers(t.servers.Text()),
		Compare: t.compare.Value, Walk: t.walk.Value, Secure: t.secure.Value, Examine: t.examine.Value,
	}
	if q.Examine {
		q.Zone = strings.TrimSpace(t.zone.Text())
	}
	return q
}

func (t *dnsTool) look(u *ui) {
	q := t.typed()
	if q.Name == "" {
		u.m.tell(message{key: "netTools.nameMissing"}, kit.StateBad)
		return
	}
	if why := u.notFromServer(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	begin(u, &t.ask, func(ctx context.Context, tools app.NetTools, said func(dnscheck.Report)) (dnscheck.Report, error) {
		return tools.CheckDNS(ctx, q, said)
	})
}

func (t *dnsTool) view(u *ui, gtx C) D {
	th, tr := u.th, u.tr
	types := slices.Clone(dnsTypes)
	types[0] = tr.T("native.dns.all")
	fields := u.withFrom(
		u.toolFieldWide(tr.T("netTools.name"), &t.name, "www.example.com", 250),
		u.toolSelect(tr.T("netTools.recordType"), &t.typ, 170, types...),
		u.offered(&t.offer, u.toolFieldWide(tr.T("native.dns.servers"), &t.servers, tr.T("netTools.serverSystem"), 230), u.network.refs.DNSServers()),
		toolRunButton(u, &t.ask, u.notFromServer(), tr.T("netTools.lookUp"), "search"),
	)
	further := []func(C) D{
		th.Checkbox(&t.compare, tr.T("native.dns.compare")).Layout,
		th.Checkbox(&t.walk, tr.T("native.dns.walk")).Layout,
		th.Checkbox(&t.secure, tr.T("native.dns.secure")).Layout,
		th.Checkbox(&t.examine, tr.T("native.dns.examine")).Layout,
	}
	if t.examine.Value {
		further = append(further, u.toolFieldWide(tr.T("native.dns.zoneLabel"), &t.zone, tr.T("native.dns.zonePlaceholder"), 180))
	}
	under := func(gtx C) D { return kit.Flow(gtx, 16, further...) }
	return toolView(u, gtx, &t.ask, toolPage{fields: fields, under: []layout.Widget{under}, hint: tr.T("native.dns.hint") + "\n" + tr.T("native.dns.costs"), sections: t.sections(u)})
}

func (t *dnsTool) running() bool { return t.ask.cancel != nil }

func (t *dnsTool) take(_ *ui, typed string) {
	t.ensure()
	t.name.SetText(typed)
}

func (t *dnsTool) said(u *ui, s *screenSaid, about func(string), whole bool) {
	r := t.ask.report
	if r == nil {
		about(strings.TrimSpace(t.name.Text()))
		return
	}
	about(r.Asked)
	if !whole {
		return
	}
	some(s, r.Findings, u.dnsFound)
	for _, typ := range r.Types {
		if a := r.Main(typ); a != nil {
			some(s, a.Records, func(rec dnscheck.Record) string { return rec.Name + " " + rec.Type + " " + rec.Value })
		}
	}
}
