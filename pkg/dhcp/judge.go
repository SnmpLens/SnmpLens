package dhcp

import (
	"net/netip"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/finding"
)

// brief is a lease so short that the server is asked all day.
const brief = 10 * time.Minute

// Judge says it again, once the servers that are theirs have changed.
func (r *Report) Judge(known []netip.Addr) { r.judge(known, true) }

// judge says what is to be known of what was heard. Only once it is over does it say that
// nobody answered.
func (r *Report) judge(known []netip.Addr, over bool) {
	r.Findings = nil
	add := func(g finding.Grade, code string, args ...any) {
		r.Findings = append(r.Findings, finding.Finding{Grade: g, Code: code, Args: args})
	}
	theirs := func(o *Offer) bool { return slices.Contains(known, o.Server) || slices.Contains(known, o.From) }

	asked := slices.ContainsFunc(r.Cards, func(c Card) bool { return c.Asked > 0 })
	switch {
	case !asked && slices.ContainsFunc(r.Cards, func(c Card) bool { return c.Denied }):
		add(finding.Warn, "noRight")
	case len(r.Cards) == 0 && over:
		add(finding.Warn, "noCard")
	}
	if len(r.Offers) == 0 && over && asked {
		add(finding.Warn, "none", "seconds", int(r.Took.Round(time.Second)/time.Second))
	}
	var strangers, mine []string
	for i := range r.Offers {
		o := &r.Offers[i]
		name := o.Server.String()
		into := &strangers
		if theirs(o) {
			into = &mine
		}
		if !slices.Contains(*into, name) {
			*into = append(*into, name)
		}
	}
	switch {
	case len(r.Offers) == 0:
	case len(known) == 0:
		add(finding.Note, "whose", "n", len(strangers), "servers", strings.Join(strangers, ", "))
	case len(strangers) == 0:
		add(finding.Good, "yours", "n", len(mine), "servers", strings.Join(mine, ", "))
	}
	if len(known) > 0 {
		for _, s := range strangers {
			add(finding.Bad, "stranger", "server", s)
		}
		if over && len(r.Offers) > 0 {
			for _, k := range known {
				if !slices.ContainsFunc(r.Offers, func(o Offer) bool { return o.Server == k || o.From == k }) {
					add(finding.Note, "silent", "server", k.String())
				}
			}
		}
	}

	first := map[string]*Offer{} // on each card, whose word the others' is compared with
	for i := range r.Offers {
		o := &r.Offers[i]
		if o.BootOnly {
			continue
		}
		server := o.Server.String()
		r.alone(o, server, add)
		had := first[o.Card]
		if had == nil {
			first[o.Card] = o
			continue
		}
		differ(had, o, add)
	}
	for i := range r.Offers {
		if o := &r.Offers[i]; o.BootServer+o.BootFile != "" {
			add(finding.Note, "boot", "server", o.Server.String(), "from", o.BootServer, "file", o.BootFile)
		}
	}
	for _, g := range r.Given {
		switch {
		case !g.Server.IsValid():
		case len(known) > 0 && !slices.Contains(known, g.Server):
			add(finding.Bad, "givenByStranger", "address", g.Address.Addr().String(), "server", g.Server.String(), "card", g.Card)
		default:
			add(finding.Note, "given", "address", g.Address.Addr().String(), "server", g.Server.String(), "card", g.Card)
		}
	}
	slices.SortStableFunc(r.Findings, func(a, b finding.Finding) int { return rank(b.Grade) - rank(a.Grade) })
}

// rank puts what is wrong first, then what is well, then the rest.
func rank(g finding.Grade) int {
	return map[finding.Grade]int{finding.Bad: 3, finding.Warn: 2, finding.Good: 1}[g]
}

// alone looks at what one server says.
func (r *Report) alone(o *Offer, server string, add func(finding.Grade, string, ...any)) {
	net := o.Network()
	if !o.Address.IsValid() {
		add(finding.Warn, "noAddress", "server", server)
		return
	}
	if !net.IsValid() {
		add(finding.Warn, "noMask", "server", server)
	}
	if len(o.Routers) == 0 {
		add(finding.Note, "noGateway", "server", server)
	}
	if net.IsValid() && net.Bits() < 31 { // with no network around it, a gateway is always out
		for _, g := range o.Routers {
			if !net.Contains(g) {
				add(finding.Bad, "gatewayOut", "server", server, "gateway", g.String(), "network", net.String())
			}
		}
	}
	if len(o.DNS) == 0 {
		add(finding.Warn, "noDNS", "server", server)
	}
	for _, c := range r.Cards {
		if c.Name != o.Card || len(c.Networks) == 0 || !net.IsValid() {
			continue
		}
		if !slices.ContainsFunc(c.Networks, func(p netip.Prefix) bool { return p.Contains(o.Address) }) {
			add(finding.Warn, "otherNetwork", "server", server, "network", net.String(), "own", c.Networks[0].String())
		}
	}
	switch {
	case o.Lease == 0:
		add(finding.Warn, "noLease", "server", server)
	case o.Lease < brief:
		add(finding.Note, "brief", "server", server, "seconds", int(o.Lease/time.Second))
	}
	if o.Lease > 0 && (o.Renew > o.Lease || o.Rebind > o.Lease || o.Rebind > 0 && o.Renew > o.Rebind) {
		add(finding.Warn, "renewLate", "server", server)
	}
	for _, t := range o.Routes {
		if t.To.Bits() > 0 && t.To.Bits() <= 8 && !t.To.Addr().IsPrivate() {
			// Narrower than the way out, so that it goes before a VPN's.
			add(finding.Warn, "diverts", "server", server, "to", t.To.String(), "via", t.Via.String())
			break
		}
	}
	if o.Proxy != "" {
		add(finding.Note, "proxy", "server", server, "proxy", o.Proxy)
	}
}

// differ says what two servers of one network do not say alike: which computer has what is
// then whoever answered first.
func differ(a, b *Offer, add func(finding.Grade, string, ...any)) {
	one, two := a.Server.String(), b.Server.String()
	if x, y := a.Network(), b.Network(); x != y {
		if x.IsValid() && y.IsValid() {
			add(finding.Warn, "networksDiffer", "a", one, "b", two, "x", x.String(), "y", y.String())
		}
		return // the rest cannot be the same
	}
	for _, d := range []struct{ code, x, y string }{
		{"gatewaysDiffer", listed(a.Routers), listed(b.Routers)},
		{"dnsDiffer", listed(a.DNS), listed(b.DNS)},
		{"domainsDiffer", strings.ToLower(a.Domain), strings.ToLower(b.Domain)},
	} {
		if d.x != d.y {
			add(finding.Warn, d.code, "a", one, "b", two, "x", orNone(d.x), "y", orNone(d.y))
		}
	}
}

// listed is a list whatever its order.
func listed(l []netip.Addr) string {
	l = slices.Clone(l)
	slices.SortFunc(l, netip.Addr.Compare)
	out := make([]string, len(l))
	for i, a := range l {
		out[i] = a.String()
	}
	return strings.Join(out, ", ")
}

func orNone(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
