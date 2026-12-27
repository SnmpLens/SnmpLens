//go:build !js

package dnscheck

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

// Check asks what a request says, of the Internet's names. said is given the report each time
// there is more in it. One that is stopped ends with what it has and no error.
func Check(ctx context.Context, q Request, said func(Report)) (Report, error) {
	return Internet.Check(ctx, q, said)
}

// check is one under way.
type check struct {
	Root
	Request
	name    string
	servers []Server
	mine    []Server // the system's
	// asker is one that asks others for whoever asks it, and answered.
	asker  *asked
	report Report
	tell   func(Report)
	sent   atomic.Int64
	way    *walker
}

// Check asks what a request says, of names that begin at this root.
func (r Root) Check(ctx context.Context, q Request, said func(Report)) (Report, error) {
	servers, err := q.parse()
	if err != nil {
		return Report{}, err
	}
	name, types, err := q.question()
	if err != nil {
		return Report{}, err
	}
	if q.Zone != "" {
		if q.Zone, err = wire(q.Zone); err != nil {
			return Report{}, err
		}
	}
	if r.at == nil {
		r.at = func(a netip.Addr) netip.AddrPort { return netip.AddrPortFrom(a, 53) }
	}
	if r.system == nil {
		r.system = systemServers
	}
	if r.now == nil {
		r.now = time.Now
	}
	c := &check{Root: r, Request: q, name: name, servers: servers, tell: said,
		report: Report{Asked: name, Unicode: readable(name), Types: types, At: r.now()}}
	c.way = newWalker(c)
	if len(servers) == 0 || q.Compare {
		for _, at := range r.system(ctx) {
			if s, err := ParseServer(at); err == nil && !slices.Contains(c.mine, s) {
				c.mine = append(c.mine, s)
			}
		}
		if len(c.mine) == 0 && len(servers) == 0 {
			return Report{}, ErrNoServer
		}
	}
	c.run(ctx)
	c.report.Done = ctx.Err() == nil
	return c.say(), nil
}

// say gives the report as it is. What is in it is added to and never written again, so its
// lists are copied and not what they hold.
func (c *check) say() Report {
	r := c.report
	r.Sent = int(c.sent.Load())
	r.Answers, r.Secured, r.Groups = slices.Clone(r.Answers), slices.Clone(r.Secured), slices.Clone(r.Groups)
	r.Serials, r.Steps, r.Exams = slices.Clone(r.Serials), slices.Clone(r.Steps), slices.Clone(r.Exams)
	if r.Trust != nil {
		t := *r.Trust
		t.Links, t.Seals = slices.Clone(t.Links), slices.Clone(t.Seals)
		r.Trust = &t
	}
	r.Findings = r.judge(&c.Request)
	if c.tell != nil {
		c.tell(r)
	}
	return r
}

func (c *check) run(ctx context.Context) {
	c.first(ctx)
	if c.Compare && ctx.Err() == nil {
		c.compare(ctx)
	}
	if c.Walk && ctx.Err() == nil {
		c.walk(ctx)
	}
	if c.Secure && ctx.Err() == nil {
		c.secure(ctx)
	}
	if c.Examine && ctx.Err() == nil {
		c.examine(ctx)
	}
}

// asked is a server that is asked, and what it goes by.
type asked struct {
	Server
	label, origin string
}

func as(origin string, servers ...Server) []asked {
	var out []asked
	for _, s := range servers {
		out = append(out, asked{s, s.String(), origin})
	}
	return out
}

// first asks those that were typed, all at once, or the system's as the system does: in their
// order, until one answers.
func (c *check) first(ctx context.Context) {
	if len(c.servers) > 0 {
		c.askAll(ctx, as(Typed, c.servers...))
		return
	}
	for _, s := range as(System, c.mine...) {
		c.askAll(ctx, []asked{s})
		if c.asker != nil || ctx.Err() != nil || c.answered() {
			return
		}
	}
}

func (c *check) answered() bool {
	return slices.ContainsFunc(c.report.Answers, func(a Answer) bool { return a.Code != "" })
}

// askAll asks several servers every type, at once. What each says is told when it comes, in
// the order they were given all the same.
func (c *check) askAll(ctx context.Context, servers []asked) {
	type got struct {
		server, typ int
		answer      *Answer
		secured     *Secured
	}
	came, before, secured := make(chan got), c.report.Answers, c.report.Secured
	var working sync.WaitGroup
	for i, s := range servers {
		working.Go(func() {
			l := c.open(ctx, s.Server)
			defer l.close()
			if l.secured != nil {
				came <- got{server: i, secured: l.secured}
			}
			ask := func(t int) bool {
				r := l.ask(ctx, asking{name: c.name, typ: dns.StringToType[c.report.Types[t]], alone: s.origin == Zone})
				if ctx.Err() == nil {
					a := c.answer(s, l, c.report.Types[t], r)
					came <- got{server: i, typ: t, answer: &a}
				}
				return r.msg != nil && ctx.Err() == nil
			}
			if !ask(0) {
				return // the others would wait as long for nothing
			}
			var rest sync.WaitGroup
			for t := 1; t < len(c.report.Types); t++ {
				if s.Over == OverUDP {
					rest.Go(func() { ask(t) })
				} else if !ask(t) {
					break
				}
			}
			rest.Wait()
		})
	}
	go func() { working.Wait(); close(came) }()
	all := make([][]*Answer, len(servers))
	tls := make([]*Secured, len(servers))
	for g := range came {
		if g.secured != nil {
			tls[g.server] = g.secured
		} else {
			if all[g.server] == nil {
				all[g.server] = make([]*Answer, len(c.report.Types))
			}
			all[g.server][g.typ] = g.answer
		}
		c.report.Answers, c.report.Secured = slices.Clone(before), slices.Clone(secured)
		for i, list := range all {
			for _, a := range list {
				if a != nil {
					c.report.Answers = append(c.report.Answers, *a)
				}
			}
			if tls[i] != nil {
				c.report.Secured = append(c.report.Secured, *tls[i])
			}
		}
		c.report.Groups = nil
		if len(servers) > 1 || len(before) > 0 {
			c.report.Groups = group(c.report.Answers, c.report.Types, nil)
		}
		c.say()
	}
	for i, list := range all {
		if c.asker == nil && slices.ContainsFunc(list, func(a *Answer) bool { return a != nil && a.Recursive && a.Code != "REFUSED" }) {
			c.asker = &servers[i]
		}
	}
}

func (c *check) answer(s asked, l *line, typ string, r reply) Answer {
	a := Answer{Server: s.label, Origin: s.origin, Over: r.over, Type: typ, Why: r.why, Detail: r.detail, Took: r.took, Octets: r.octets}
	if l.at.IsValid() {
		a.Address = l.at.String()
	}
	if r.msg == nil {
		return a
	}
	m := r.msg
	a.Code, a.Authoritative, a.Recursive, a.Checked, a.Cut = r.code(), m.Authoritative, m.RecursionAvailable, m.AuthenticatedData, m.Truncated
	a.Records, a.Authority, a.Reasons = records(m.Answer), records(m.Ns), reasons(m)
	a.said = says(m, c.name, dns.StringToType[typ])
	return a
}

// reasons is what a server says of why, in its own words (RFC 8914).
func reasons(m *dns.Msg) []string {
	var out []string
	if o := m.IsEdns0(); o != nil {
		for _, opt := range o.Option {
			if e, ok := opt.(*dns.EDNS0_EDE); ok && len(out) < 4 {
				s := dns.ExtendedErrorCodeToString[e.InfoCode]
				if e.ExtraText != "" {
					s = strings.TrimPrefix(s+": "+printable(strings.ToValidUTF8(e.ExtraText[:min(len(e.ExtraText), 300)], "")), ": ")
				}
				if s != "" {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// compare asks the system's servers and the zone's own, and says which version of the zone
// each of those has.
func (c *check) compare(ctx context.Context) {
	var more []asked
	for _, s := range as(System, c.mine...) {
		if !slices.ContainsFunc(c.report.Answers, func(a Answer) bool { return a.Server == s.label }) {
			more = append(more, s)
		}
	}
	zone, own := c.zone(ctx)
	if ctx.Err() != nil {
		return
	}
	c.report.Zone = zone
	for _, h := range own {
		if len(h.addresses) == 0 {
			continue
		}
		at := c.at(h.addresses[0])
		more = append(more, asked{Server{Over: OverUDP, Host: at.Addr().String(), Port: int(at.Port())}, bare(h.name), Zone})
	}
	c.askAll(ctx, more[:min(len(more), maxServers)])
	if ctx.Err() != nil || len(own) == 0 {
		return
	}
	serials := make([]Serial, len(own))
	var working sync.WaitGroup
	for i, h := range own {
		working.Go(func() {
			s := Serial{Server: bare(h.name), Why: NoAddress}
			if len(h.addresses) > 0 {
				at := c.at(h.addresses[0])
				r := c.ask(ctx, at, asking{name: zone, typ: dns.TypeSOA, alone: true})
				s.Address, s.Why = at.String(), r.why
				if r.msg != nil {
					s.Why = r.code()
					for _, rr := range r.msg.Answer {
						if soa, ok := rr.(*dns.SOA); ok && r.msg.Authoritative {
							s.Serial, s.Why = soa.Serial, ""
						}
					}
				}
			}
			serials[i] = s
		})
	}
	working.Wait()
	if ctx.Err() != nil {
		return
	}
	last := newest(serials)
	for i := range serials {
		serials[i].Late = serials[i].Why == "" && newer(last, serials[i].Serial)
	}
	c.report.Serials, c.report.Groups = serials, group(c.report.Answers, c.report.Types, serials)
	c.say()
}

// zone finds the zone the name is in, and its servers: by whoever asks others for this
// computer, who knows the names of the company as well, or down from the root.
func (c *check) zone(ctx context.Context) (string, []host) {
	if c.asker == nil {
		zone := c.way.zoneOf(ctx, c.name)
		return zone, c.way.servers(ctx, zone)
	}
	l := c.open(ctx, c.asker.Server)
	defer l.close()
	zone := ""
	for name := c.name; zone == "" && ctx.Err() == nil; name = parent(name) {
		r := l.ask(ctx, asking{name: name, typ: dns.TypeSOA})
		if r.msg == nil {
			return "", nil
		}
		alias := false
		for _, rr := range append(r.msg.Answer[:len(r.msg.Answer):len(r.msg.Answer)], r.msg.Ns...) {
			// The SOA that comes with an alias is that of where it leads.
			alias = alias || rr.Header().Rrtype == dns.TypeCNAME
			if soa, ok := rr.(*dns.SOA); ok && !alias && dns.IsSubDomain(soa.Hdr.Name, name) {
				zone = soa.Hdr.Name
			}
		}
		if name == "." {
			break
		}
	}
	if zone == "" {
		return "", nil
	}
	r := l.ask(ctx, asking{name: zone, typ: dns.TypeNS})
	if r.msg == nil {
		return zone, nil
	}
	var own []host
	for _, rr := range r.msg.Answer {
		if ns, ok := rr.(*dns.NS); ok && len(own) < maxNamed {
			own = append(own, host{name: ns.Ns})
		}
	}
	slices.SortFunc(own, func(a, b host) int { return strings.Compare(a.name, b.name) })
	for i := range own {
		for _, typ := range []uint16{dns.TypeA, dns.TypeAAAA} {
			if r := l.ask(ctx, asking{name: own[i].name, typ: typ}); r.msg != nil {
				if own[i].addresses = addressesIn(r.msg.Answer, ""); len(own[i].addresses) > 0 {
					break
				}
			}
		}
	}
	return zone, own
}

// parent is the name above one, the root above itself.
func parent(name string) string {
	if i, end := dns.NextLabel(name, 0); !end {
		return name[i:]
	}
	return "."
}

// addressesIn is the addresses among records, of one name when it is given.
func addressesIn(rrs []dns.RR, name string) []netip.Addr {
	var four, six []netip.Addr
	for _, rr := range rrs {
		if name != "" && !strings.EqualFold(rr.Header().Name, name) {
			continue
		}
		switch r := rr.(type) {
		case *dns.A:
			if a, ok := netip.AddrFromSlice(r.A); ok {
				four = append(four, a.Unmap())
			}
		case *dns.AAAA:
			if a, ok := netip.AddrFromSlice(r.AAAA); ok {
				six = append(six, a)
			}
		}
	}
	return append(four, six...)
}

var errServersOnly = errors.New("only the servers' addresses were wanted")

// systemServers is the system's DNS servers as Go reads them, resolv.conf or Windows'
// adapters, found by letting its resolver dial them: it is handed each address, and nothing
// is sent.
func systemServers(ctx context.Context) []string {
	var (
		mu      sync.Mutex
		servers []string
	)
	r := &net.Resolver{PreferGo: true, Dial: func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		if !slices.Contains(servers, address) {
			servers = append(servers, address)
		}
		return nil, errServersOnly
	}}
	_, _ = r.LookupNS(ctx, "snmplens.invalid.")
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(servers)
}
