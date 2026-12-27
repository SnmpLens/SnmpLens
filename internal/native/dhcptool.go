package native

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/dhcp"
	"SnmpLens/pkg/finding"
)

// The DHCP servers there are (design/advanced-tools.md).
type dhcpTool struct {
	init bool
	as   kit.Select
	wait widget.Editor
	run  toolRun[dhcp.Report]
	// ours are the buttons that say of a server that it is one of ours, and judged those the
	// report was last held to.
	ours   map[netip.Addr]*widget.Clickable
	judged []netip.Addr
}

func (t *dhcpTool) ensure() {
	if t.init {
		return
	}
	t.init, t.ours = true, map[netip.Addr]*widget.Clickable{}
	t.wait.SingleLine, t.wait.Submit = true, true
	t.wait.SetText(strconv.Itoa(int(dhcp.Default / time.Second)))
}

func (t *dhcpTool) running() bool { return t.run.cancel != nil }

// take has nothing to take: it is broadcast.
func (t *dhcpTool) take(*ui, string) { t.ensure() }

func (t *dhcpTool) update(u *ui, gtx C) {
	t.ensure()
	t.as.Update(gtx, 2)
	if t.run.wants(gtx, &t.wait) {
		t.find(u)
	}
	for server, click := range t.ours {
		if click.Clicked(gtx) {
			t.keep(u, server)
		}
	}
	if known := u.network.refs.DHCPServers(); t.run.report != nil && t.run.cancel == nil && !slices.Equal(known, t.judged) {
		t.judged = known
		r := *t.run.report
		r.Judge(known)
		t.run.report = &r
		t.run.version++
	}
	toolExports(u, gtx, &t.run, t.sections(u), "dhcp")
}

func (t *dhcpTool) find(u *ui) {
	if why := u.notFromServer(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	wait, ok := u.numberTyped(&t.wait, int(dhcp.Default/time.Second), 1, int(dhcp.Longest/time.Second))
	if !ok {
		return
	}
	t.judged = u.network.refs.DHCPServers()
	q := dhcp.Find{Known: t.judged, Newcomer: t.as.Selected == 1, For: time.Duration(wait) * time.Second}
	begin(u, &t.run, func(ctx context.Context, tools app.NetTools, said func(dhcp.Report)) (dhcp.Report, error) {
		return tools.FindDHCP(ctx, q, said)
	})
}

// keep says in the settings that a server is ours.
func (t *dhcpTool) keep(u *ui, server netip.Addr) {
	src := u.app
	go func() {
		was := src.GeneralSettings()
		is := was
		is.References.DHCP = strings.Trim(was.References.DHCP+", "+server.String(), ", ")
		if err := src.SaveGeneralSettings(was, is); err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		u.m.refreshHead()
	}()
}

// strangers are the servers found that nobody said are ours.
func (t *dhcpTool) strangers(u *ui) []netip.Addr {
	var out []netip.Addr
	if t.run.report == nil || t.run.cancel != nil {
		return nil
	}
	known := u.network.refs.DHCPServers()
	for _, o := range t.run.report.Offers {
		if !slices.Contains(known, o.Server) && !slices.Contains(known, o.From) && !slices.Contains(out, o.Server) {
			out = append(out, o.Server)
		}
	}
	return out
}

func (t *dhcpTool) view(u *ui, gtx C) D {
	th, tr := u.th, u.tr
	why := u.notFromServer()
	fields := u.withFrom(u.toolSelect(tr.T("native.dhcp.as"), &t.as, 210, tr.T("native.dhcp.asThis"), tr.T("native.dhcp.asNew")),
		u.toolFieldWide(tr.T("native.dhcp.wait"), &t.wait, strconv.Itoa(int(dhcp.Default/time.Second)), 60),
		toolRunButton(u, &t.run, why, tr.T("native.dhcp.find"), "search"))
	page := toolPage{fields: fields, hint: tr.T("native.dhcp.hint"), sections: t.sections(u)}
	if t.as.Selected == 1 {
		page.under = append(page.under, u.sub(tr.T("native.dhcp.asNewHint")))
	}
	var own []func(C) D
	for _, s := range t.strangers(u) {
		if t.ours[s] == nil {
			t.ours[s] = new(widget.Clickable)
		}
		own = append(own, u.forRole(t.ours[s], accounts.Admin, th.Button(t.ours[s], kit.Tertiary, tr.T("native.dhcp.isOurs", "server", u.anon.shownAddr(s.String()))).WithIcon("check").Smaller()))
	}
	if len(own) > 0 {
		page.under = append(page.under, func(gtx C) D { return kit.Flow(gtx, 10, own...) })
	}
	return toolView(u, gtx, &t.run, page)
}

func (t *dhcpTool) sections(u *ui) []toolSection {
	r := t.run.report
	if r == nil {
		return nil
	}
	return t.run.shown.kept(u, t.run.version, func() []toolSection {
		tr := u.tr
		out := []toolSection{u.verdict(r.Findings, u.dhcpText)}
		for i := range r.Offers {
			out = append(out, t.offer(u, &r.Offers[i]))
		}
		cards := toolSection{title: tr.T("native.dhcp.cards"), head: []string{tr.T("native.dhcp.card"), tr.T("native.dhcp.itsAddress"), tr.T("native.dhcp.givenBy"), tr.T("native.dhcp.until"), tr.T("native.dhcp.heard")},
			weights: []float32{1.2, 1.4, 1.2, 1.2, 2.4}}
		for _, c := range r.Cards {
			cards.rows = append(cards.rows, t.card(u, r, c))
		}
		return append(out, cards)
	})
}

func (t *dhcpTool) card(u *ui, r *dhcp.Report, c dhcp.Card) []string {
	tr := u.tr
	by, until := "", ""
	for _, g := range r.Given {
		if g.Card == c.Name && g.Server.IsValid() {
			by = u.anon.shownAddr(g.Server.String())
			if !g.Until.IsZero() {
				until = g.Until.Local().Format("2006-01-02 15:04")
			}
		}
	}
	address := ""
	if c.Address.IsValid() {
		address = u.anon.shownText(c.Address.String())
	}
	n := 0
	for _, o := range r.Offers {
		if o.Card == c.Name {
			n++
		}
	}
	heard := tr.T("native.dhcp.nobody")
	switch {
	case c.Denied:
		heard = tr.T("native.dhcp.denied")
	case c.Error != "":
		heard = u.anon.shownSaid(c.Error)
	case n > 0:
		heard = tr.T("native.dhcp.servers", "count", n)
	case t.run.cancel != nil:
		heard = "…"
	}
	return []string{u.anon.shownCard(c.Name), dashed(address), dashed(by), dashed(until), heard}
}

// offer is what one server says.
func (t *dhcpTool) offer(u *ui, o *dhcp.Offer) toolSection {
	tr := u.tr
	s := toolSection{title: u.anon.shownAddr(o.Server.String())}
	add := func(name, value string) {
		if value != "" {
			s.facts = append(s.facts, fact{name, value})
		}
	}
	addrs := func(list []netip.Addr) string {
		shown := make([]string, len(list))
		for i, a := range list {
			shown[i] = u.anon.shownAddr(a.String())
		}
		return strings.Join(shown, ", ")
	}
	if o.BootOnly {
		s.note = tr.T("native.dhcp.bootOnly")
	}
	if o.From != o.Server && o.From.IsValid() {
		add(tr.T("native.dhcp.from"), u.anon.shownAddr(o.From.String()))
	}
	if o.Relay.IsValid() {
		add(tr.T("native.dhcp.relay"), u.anon.shownAddr(o.Relay.String()))
	}
	mac := u.anon.shownMac(o.MAC)
	if maker := u.cardMaker(o.MAC); maker != "" && maker != "-" {
		mac += " (" + maker + ")"
	}
	add("MAC", mac)
	add(tr.T("native.dhcp.card"), u.anon.shownCard(o.Card))
	add(tr.T("native.dhcp.after"), lengthText(o.After))
	if o.Address.IsValid() {
		address := u.anon.shownAddr(o.Address.String())
		if o.Bits > 0 {
			address += "/" + strconv.Itoa(o.Bits)
		}
		add(tr.T("native.dhcp.address"), address)
		add(tr.T("native.dhcp.gateway"), dashed(addrs(o.Routers)))
		add("DNS", dashed(addrs(o.DNS)))
		add(tr.T("native.dhcp.domain"), u.dnsText(o.Domain))
	}
	if len(o.Search) > 0 {
		names := make([]string, len(o.Search))
		for i, n := range o.Search {
			names[i] = u.dnsText(n)
		}
		add(tr.T("native.dhcp.searched"), strings.Join(names, ", "))
	}
	add("NTP", addrs(o.NTP))
	add(tr.T("native.dhcp.lease"), u.leaseText(o.Lease))
	if o.MTU > 0 {
		add("MTU", strconv.Itoa(o.MTU))
	}
	var routes []string
	for _, r := range o.Routes {
		routes = append(routes, u.anon.shownText(r.To.String())+" → "+u.anon.shownAddr(r.Via.String()))
	}
	add(tr.T("native.dhcp.routes"), strings.Join(routes, ", "))
	add(tr.T("native.dhcp.proxy"), u.anon.shownText(o.Proxy))
	add(tr.T("native.dhcp.bootServer"), u.anon.shownText(o.BootServer))
	add(tr.T("native.dhcp.bootFile"), o.BootFile)
	return s
}

func (u *ui) leaseText(d time.Duration) string {
	switch d {
	case 0:
		return ""
	case dhcp.Forever:
		return u.tr.T("native.dhcp.forever")
	}
	return lengthText(d)
}

// dhcpText is a finding in the window's language. Every code pkg/dhcp has is here
// (dhcptool_test.go).
func (u *ui) dhcpText(f finding.Finding) string {
	tr, args := u.tr, u.findingArgs(f)
	for i := 1; i < len(args); i += 2 {
		if s, ok := args[i].(string); ok && args[i-1] == "card" {
			args[i] = u.anon.shownCard(s)
		} else if ok && args[i-1] != "file" {
			args[i] = u.anon.shownText(s)
		}
	}
	switch f.Code {
	case "noRight":
		return tr.T("native.dhcp.found.noRight")
	case "noCard":
		return tr.T("native.dhcp.found.noCard")
	case "none":
		return tr.T("native.dhcp.found.none", args...)
	case "whose":
		return tr.T("native.dhcp.found.whose", args...)
	case "yours":
		return tr.T("native.dhcp.found.yours", args...)
	case "stranger":
		return tr.T("native.dhcp.found.stranger", args...)
	case "silent":
		return tr.T("native.dhcp.found.silent", args...)
	case "boot":
		return tr.T("native.dhcp.found.boot", args...)
	case "givenByStranger":
		return tr.T("native.dhcp.found.givenByStranger", args...)
	case "given":
		return tr.T("native.dhcp.found.given", args...)
	case "noAddress":
		return tr.T("native.dhcp.found.noAddress", args...)
	case "noMask":
		return tr.T("native.dhcp.found.noMask", args...)
	case "noGateway":
		return tr.T("native.dhcp.found.noGateway", args...)
	case "gatewayOut":
		return tr.T("native.dhcp.found.gatewayOut", args...)
	case "noDNS":
		return tr.T("native.dhcp.found.noDNS", args...)
	case "otherNetwork":
		return tr.T("native.dhcp.found.otherNetwork", args...)
	case "noLease":
		return tr.T("native.dhcp.found.noLease", args...)
	case "brief":
		return tr.T("native.dhcp.found.brief", args...)
	case "renewLate":
		return tr.T("native.dhcp.found.renewLate", args...)
	case "diverts":
		return tr.T("native.dhcp.found.diverts", args...)
	case "proxy":
		return tr.T("native.dhcp.found.proxy", args...)
	case "networksDiffer":
		return tr.T("native.dhcp.found.networksDiffer", args...)
	case "gatewaysDiffer":
		return tr.T("native.dhcp.found.gatewaysDiffer", args...)
	case "dnsDiffer":
		return tr.T("native.dhcp.found.dnsDiffer", args...)
	case "domainsDiffer":
		return tr.T("native.dhcp.found.domainsDiffer", args...)
	}
	return f.Code
}

func (t *dhcpTool) said(u *ui, s *screenSaid, about func(string), whole bool) {
	r := t.run.report
	if r == nil {
		return
	}
	s.say("%d DHCP servers found", len(r.Offers))
	if whole {
		some(s, r.Findings, u.dhcpText)
	}
}
