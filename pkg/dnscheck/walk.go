//go:build !js

package dnscheck

import (
	"context"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"github.com/miekg/dns"

	"SnmpLens/pkg/moment"
)

const (
	maxNamed   = 13 // servers of a zone that are kept
	maxBeside  = 8  // and those that are asked beside each other
	maxTried   = 3  // of a zone that is only gone through
	maxAliases = 8
	maxLabels  = 40
	maxSought  = 60 // servers whose address is looked for, and those needed to find another
	maxDeep    = 6
)

// host is a server of a zone, and where it is.
type host struct {
	name      string
	addresses []netip.Addr
}

// walker goes down from the root, asking the zones' own servers, and remembers those it met.
type walker struct {
	c     *check
	left  int  // questions it may still ask
	spent bool // it wanted to go on, and might not
	zones map[string][]host
	// looking is the servers being looked for: one that is needed to find itself is a circle.
	looking map[string]bool
	sought  int
	circle  bool
	mute    map[netip.Addr]bool
}

func newWalker(c *check) *walker {
	w := &walker{c: c, left: maxWalk, zones: map[string][]host{}, looking: map[string]bool{}, mute: map[netip.Addr]bool{}}
	for _, a := range c.Root.Servers {
		w.zones["."] = append(w.zones["."], host{name: a.String(), addresses: []netip.Addr{a}})
	}
	return w
}

// known is the servers of the closest zone above a name that was met, or of the name itself.
func (w *walker) known(name string, itself bool) (string, []host) {
	if !itself && name != "." {
		name = parent(name)
	}
	for name = strings.ToLower(name); ; name = parent(name) {
		if hosts := w.zones[name]; len(hosts) > 0 || name == "." {
			return name, hosts
		}
	}
}

// follow looks for a name from the closest zone that is known, and gives the answer of the
// zone that has it, its name, and why there is none. each is given every step of the way:
// with it, every server of the zones on the way is asked, but for the root's and those right
// below, which are everybody's and many.
func (w *walker) follow(ctx context.Context, q asking, each func(*Step)) (*reply, string, string) {
	q.alone = true
	// What is kept of a zone above its cut is asked of the zone above.
	zone, hosts := w.known(q.name, q.typ != dns.TypeDS)
	if each != nil {
		zone, hosts = ".", w.zones["."]
	}
	for range maxLabels {
		step := &Step{Name: q.name, Zone: zone, Result: Stuck}
		whole := each != nil && dns.CountLabel(zone) > 1
		for _, h := range hosts {
			if zone != "." {
				step.Above = append(step.Above, bare(h.name))
			}
		}
		w.locate(ctx, zone, hosts, whole, step)
		best := w.askZone(ctx, zone, hosts, q, whole, step)
		if ctx.Err() != nil {
			return nil, zone, Silent
		}
		why := Silent
		var next string
		var below []host
		if best != nil {
			step.Result, why = result(best.msg, q, zone), ""
			if step.Result == Referral {
				next, below = referral(best.msg, zone, q.name)
				step.Next = next
			}
			if whole && step.Result != Stuck {
				w.own(ctx, zone, step)
			}
		}
		if step.Result == Alias {
			step.Next = alias(best.msg, q.name)
		}
		if each != nil {
			each(step)
		}
		if step.Result != Referral {
			return best, zone, why
		}
		for i := range below {
			below[i].addresses = addressesIn(best.msg.Extra, below[i].name)
		}
		zone, hosts = strings.ToLower(next), below
		w.zones[zone] = below
	}
	return nil, zone, TooMuch
}

// result is what an answer does to the search.
func result(m *dns.Msg, q asking, zone string) string {
	if m.Rcode == dns.RcodeNameError {
		return NoName
	}
	for _, rr := range m.Answer {
		if strings.EqualFold(rr.Header().Name, q.name) && (rr.Header().Rrtype == q.typ || q.typ == dns.TypeANY) {
			return Found
		}
	}
	if alias(m, q.name) != "" {
		return Alias
	}
	if next, _ := referral(m, zone, q.name); next != "" {
		return Referral
	}
	return NoData
}

// alias is what a name is another name of, at the end of those the answer has.
func alias(m *dns.Msg, name string) string {
	last := ""
	for range maxAliases {
		i := slices.IndexFunc(m.Answer, func(rr dns.RR) bool {
			return rr.Header().Rrtype == dns.TypeCNAME && strings.EqualFold(rr.Header().Name, name)
		})
		if i < 0 {
			break
		}
		name = m.Answer[i].(*dns.CNAME).Target
		last = name
	}
	return last
}

// referral is the zone below that an answer leads to, and its servers. One that leads
// anywhere but down is none.
func referral(m *dns.Msg, zone, name string) (string, []host) {
	if m.Rcode != dns.RcodeSuccess || m.Authoritative && len(m.Answer) > 0 {
		return "", nil
	}
	below, hosts := "", []host(nil)
	for _, rr := range m.Ns {
		ns, ok := rr.(*dns.NS)
		if !ok || !dns.IsSubDomain(zone, ns.Hdr.Name) || strings.EqualFold(zone, ns.Hdr.Name) || !dns.IsSubDomain(ns.Hdr.Name, name) {
			continue
		}
		if below == "" {
			below = ns.Hdr.Name
		}
		if strings.EqualFold(below, ns.Hdr.Name) && len(hosts) < maxNamed && !slices.ContainsFunc(hosts, func(h host) bool { return strings.EqualFold(h.name, ns.Ns) }) {
			hosts = append(hosts, host{name: ns.Ns})
		}
	}
	return below, hosts
}

// locate finds the addresses of the servers of a zone that the zone above did not give: all
// of them when all are to be asked, else until one is known.
func (w *walker) locate(ctx context.Context, zone string, hosts []host, whole bool, step *Step) {
	known := slices.ContainsFunc(hosts, func(h host) bool { return len(h.addresses) > 0 })
	for i := range hosts[:min(len(hosts), maxBeside)] {
		h := &hosts[i]
		if len(h.addresses) > 0 {
			continue
		}
		if dns.IsSubDomain(zone, h.name) {
			// Only the zone itself knows where that is, and it cannot be asked without it.
			step.NoGlue = append(step.NoGlue, h.name)
		}
		if known && !whole || ctx.Err() != nil {
			continue
		}
		circle := w.circle
		w.circle = false
		var sure bool
		h.addresses, sure = w.find(ctx, h.name)
		if len(h.addresses) > 0 {
			known = true
		} else if w.circle {
			step.Circle = true
		} else if sure {
			step.Nowhere = append(step.Nowhere, h.name)
		}
		w.circle = w.circle || circle
	}
	if known {
		step.Circle = false
	}
}

// find is where a server is, from the root as well, and whether the zone it is in was heard.
func (w *walker) find(ctx context.Context, name string) ([]netip.Addr, bool) {
	key := strings.ToLower(name)
	if w.looking[key] {
		w.circle = true
		return nil, false
	}
	// Zones without glue whose servers are in others of the kind lead to one another by more
	// ways than can be tried, and none of them asks anything.
	if len(w.looking) == maxDeep || w.sought == maxSought {
		w.spent = true
		return nil, false
	}
	w.looking[key] = true
	w.sought++
	defer delete(w.looking, key)
	sure := false
	for _, typ := range []uint16{dns.TypeA, dns.TypeAAAA} {
		if r, _, _ := w.follow(ctx, asking{name: name, typ: typ}, nil); r != nil {
			sure = true
			if found := addressesIn(r.msg.Answer, ""); len(found) > 0 {
				return found, true
			}
		} else {
			return nil, false
		}
	}
	return nil, sure
}

// askZone asks the servers of a zone, all of them or until one knows it, and gives the first
// answer that is one.
func (w *walker) askZone(ctx context.Context, zone string, hosts []host, q asking, whole bool, step *Step) *reply {
	var reached []host
	for _, h := range hosts {
		if len(h.addresses) > 0 {
			reached = append(reached, h)
		}
	}
	if zone == "." && len(reached) > 1 {
		rand.Shuffle(min(len(reached), maxNamed), func(i, j int) { reached[i], reached[j] = reached[j], reached[i] })
	}
	// One that was silent already is asked last.
	slices.SortStableFunc(reached, func(a, b host) int { return bit(w.mute[a.addresses[0]]) - bit(w.mute[b.addresses[0]]) })
	limit := maxTried
	if whole {
		limit = maxBeside
	}
	limit = min(limit, len(reached), max(w.left, 0))
	if len(reached) > 0 && limit == 0 {
		w.spent = true
	}
	hops, replies := make([]Hop, limit), make([]*reply, limit)
	ask := func(i int) bool {
		h := reached[i]
		at := w.c.at(h.addresses[0])
		r := w.c.ask(ctx, at, q)
		hops[i] = Hop{Server: bare(h.name), Address: at.String(), Took: r.took, Code: r.code(), Why: r.why}
		if r.msg != nil {
			if knows(r.msg, q, zone) {
				replies[i], hops[i].said = &r, says(r.msg, q.name, q.typ)
			} else {
				// Another code says that it has the zone and cannot read it.
				c := r.msg.Rcode
				hops[i].Lame = c == dns.RcodeSuccess || c == dns.RcodeNameError || c == dns.RcodeRefused || c == dns.RcodeNotAuth
			}
		}
		return replies[i] != nil
	}
	w.left -= limit
	n := 0
	if whole {
		var working sync.WaitGroup
		for i := range limit {
			working.Go(func() { ask(i) })
		}
		working.Wait()
		n = limit
	} else {
		for n < limit && ctx.Err() == nil {
			if n++; ask(n - 1) {
				break
			}
		}
		w.left += limit - n
	}
	step.Asked = hops[:n]
	for i, h := range hops[:n] {
		if h.Why != "" {
			w.mute[reached[i].addresses[0]] = true
		}
	}
	if i := slices.IndexFunc(replies, func(r *reply) bool { return r != nil }); i >= 0 {
		return replies[i]
	}
	return nil
}

// knows says that a server has the zone it is named for: it answers as the one who holds it,
// or leads to a zone below.
func knows(m *dns.Msg, q asking, zone string) bool {
	if m.Rcode != dns.RcodeSuccess && m.Rcode != dns.RcodeNameError {
		return false
	}
	if m.Authoritative {
		return true
	}
	next, _ := referral(m, zone, q.name)
	return next != "" && len(m.Answer) == 0
}

// own asks a zone which servers it names itself.
func (w *walker) own(ctx context.Context, zone string, step *Step) {
	i := slices.IndexFunc(step.Asked, func(h Hop) bool { return h.Why == "" && !h.Lame && (h.Code == "NOERROR" || h.Code == "NXDOMAIN") })
	if i < 0 || w.left <= 0 {
		return
	}
	at, err := netip.ParseAddrPort(step.Asked[i].Address)
	if err != nil {
		return
	}
	w.left--
	r := w.c.ask(ctx, at, asking{name: zone, typ: dns.TypeNS, alone: true})
	if r.msg == nil {
		return
	}
	for _, rr := range r.msg.Answer {
		if ns, ok := rr.(*dns.NS); ok && len(step.Own) < 2*maxNamed {
			step.Own = append(step.Own, bare(ns.Ns))
		}
	}
	slices.Sort(step.Own)
}

// zoneOf is the zone a name is in, and servers those of a zone.
func (w *walker) zoneOf(ctx context.Context, name string) string {
	r, zone, _ := w.follow(ctx, asking{name: name, typ: dns.TypeSOA}, nil)
	if r == nil {
		return zone
	}
	// A server that has a zone and the one above it answers for the one below at once.
	for _, rr := range append(r.msg.Answer[:len(r.msg.Answer):len(r.msg.Answer)], r.msg.Ns...) {
		if soa, ok := rr.(*dns.SOA); ok && dns.IsSubDomain(zone, soa.Hdr.Name) && dns.IsSubDomain(soa.Hdr.Name, name) {
			return soa.Hdr.Name
		}
	}
	return zone
}

func (w *walker) servers(ctx context.Context, zone string) []host {
	if zone == "." {
		return nil // everybody's
	}
	hosts := w.zones[strings.ToLower(zone)]
	if len(hosts) == 0 {
		r, _, _ := w.follow(ctx, asking{name: zone, typ: dns.TypeNS}, nil)
		if r == nil {
			return nil
		}
		for _, rr := range r.msg.Answer {
			if ns, ok := rr.(*dns.NS); ok && len(hosts) < maxNamed {
				hosts = append(hosts, host{ns.Ns, addressesIn(r.msg.Extra, ns.Ns)})
			}
		}
	}
	w.locate(ctx, zone, hosts, true, &Step{})
	return hosts
}

// walk is the way down to the name that was asked, and to what it is an alias of.
func (c *check) walk(ctx context.Context) {
	w := c.way
	w.left, w.sought, w.spent = maxWalk, 0, false
	typ := dns.StringToType[c.report.Types[0]]
	seen, name := map[string]bool{}, c.name
	whole := saying{}
	for range maxAliases {
		if seen[strings.ToLower(name)] || ctx.Err() != nil {
			return
		}
		seen[strings.ToLower(name)] = true
		start := moment.Now()
		r, _, _ := w.follow(ctx, asking{name: name, typ: typ}, func(s *Step) {
			if c.report.Bounded = w.spent && s.Result == Stuck; c.report.Bounded {
				s.Circle = false // of those that were tried
			}
			c.report.Steps = append(c.report.Steps, *s)
			c.say()
		})
		if r == nil || ctx.Err() != nil {
			return
		}
		said := says(r.msg, name, typ)
		if whole.alias == "" {
			whole.alias = said.alias
		}
		whole.code, whole.values = said.code, said.values
		// What the name leads to may be another zone's to say, and is asked there.
		if last := c.report.Steps[len(c.report.Steps)-1]; last.Result == Alias && len(said.values) == 0 && r.msg.Rcode == dns.RcodeSuccess {
			name = last.Next
			continue
		}
		a := Answer{Type: c.report.Types[0], Over: r.over, Origin: Zone, Code: r.code(), Authoritative: r.msg.Authoritative,
			Records: records(r.msg.Answer), Authority: records(r.msg.Ns), Took: moment.Since(start), Octets: r.octets, said: whole}
		c.report.Reached = &a
		c.say()
		return
	}
}
