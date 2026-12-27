//go:build !js

package dnscheck

import (
	"context"
	"crypto"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// world is a small Internet in this process: a root, a zone below it and others below that,
// each on a server that is somewhere else on loopback than its address says.
type world struct {
	t     *testing.T
	mu    sync.Mutex // one answers at a time, of zones a test changes between two checks
	where map[netip.Addr]netip.AddrPort
	zones map[string]*zoneFile
	now   time.Time
}

func newWorld(t *testing.T) *world {
	return &world{t: t, where: map[netip.Addr]netip.AddrPort{}, zones: map[string]*zoneFile{}, now: time.Now()}
}

// root is what a check of this world begins at, the system's servers being those given.
func (w *world) root(system ...string) Root {
	r := Root{
		Servers: []netip.Addr{netip.MustParseAddr("192.0.2.10")},
		at: func(a netip.Addr) netip.AddrPort {
			if p, ok := w.where[a]; ok {
				return p
			}
			return netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), 1)
		},
		system: func(context.Context) []string { return system },
	}
	if z := w.zones["."]; z != nil && z.key != nil {
		r.Keys = []string{z.key.ToDS(dns.SHA256).String()}
	}
	return r
}

type heard struct {
	address string
	asked   atomic.Int32
}

// serve answers over UDP and TCP on one port of loopback, as what stands at an address.
func (w *world) serve(address string, answer dns.HandlerFunc) *heard {
	w.t.Helper()
	var (
		pc  net.PacketConn
		l   net.Listener
		err error
	)
	// TCP's first: Windows keeps ranges of its ports for itself, a hundred in a row, and
	// gives those of UDP one after the other, so many in turn may be refused to TCP.
	for range 20 {
		if l, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			w.t.Fatal(err)
		}
		if pc, err = net.ListenPacket("udp", l.Addr().String()); err == nil {
			break
		}
		l.Close()
	}
	if err != nil {
		w.t.Fatal(err)
	}
	h := &heard{address: pc.LocalAddr().String()}
	count := dns.HandlerFunc(func(out dns.ResponseWriter, m *dns.Msg) {
		w.mu.Lock()
		defer w.mu.Unlock()
		h.asked.Add(1)
		answer(out, m)
	})
	for _, s := range []*dns.Server{{PacketConn: pc, Handler: count}, {Listener: l, Handler: count}} {
		ready := make(chan struct{})
		s.NotifyStartedFunc = func() { close(ready) }
		go func() { _ = s.ActivateAndServe() }()
		<-ready
		w.t.Cleanup(func() { _ = s.Shutdown() })
	}
	if address != "" {
		w.where[netip.MustParseAddr(address)] = netip.MustParseAddrPort(h.address)
	}
	return h
}

func overTCP(out dns.ResponseWriter) bool { return out.LocalAddr().Network() == "tcp" }

// zoneFile is a zone, signed on the spot when it has a key.
type zoneFile struct {
	name    string
	records []dns.RR
	key     *dns.DNSKEY
	private crypto.Signer
	from    time.Duration // of its signatures, from now
	until   time.Duration
	hashed  bool // NSEC3 rather than NSEC
	rounds  uint16
	optOut  bool
	spoiled string // a name whose records are changed once they are signed
	broken  bool   // a server that checks refuses it
}

func (w *world) zone(name string, records ...string) *zoneFile {
	w.t.Helper()
	z := &zoneFile{name: name, from: -time.Hour, until: 20 * 24 * time.Hour}
	head := "ns1." + strings.TrimPrefix(name, ".")
	for _, s := range append([]string{name + " 300 IN SOA " + head + " root." + strings.TrimPrefix(name, ".") + " 7 1 1 1 60"}, records...) {
		rr, err := dns.NewRR(s)
		if err != nil {
			w.t.Fatalf("%s: %v", s, err)
		}
		z.records = append(z.records, rr)
	}
	w.zones[name] = z
	return z
}

func (w *world) sign(z *zoneFile, algorithm uint8, bits int) *zoneFile {
	w.t.Helper()
	z.key = &dns.DNSKEY{Hdr: dns.RR_Header{Name: z.name, Rrtype: dns.TypeDNSKEY, Class: dns.ClassINET, Ttl: 300}, Flags: 257, Protocol: 3, Algorithm: algorithm}
	k, err := z.key.Generate(bits)
	if err != nil {
		w.t.Fatal(err)
	}
	z.private = k.(crypto.Signer)
	z.records = append(z.records, z.key)
	return z
}

// digest puts what a zone's key comes to in the zone above.
func (w *world) digest(above, below *zoneFile) {
	above.records = append(above.records, below.key.ToDS(dns.SHA256))
}

// sealed is records with their signature, when the zone has a key and it is wanted.
func (w *world) sealed(z *zoneFile, set []dns.RR, want bool) []dns.RR {
	if z.key == nil || !want || len(set) == 0 {
		return set
	}
	s := &dns.RRSIG{Hdr: dns.RR_Header{Ttl: 300}, Algorithm: z.key.Algorithm, KeyTag: z.key.KeyTag(), SignerName: z.name,
		Inception: uint32(w.now.Add(z.from).Unix()), Expiration: uint32(w.now.Add(z.until).Unix())}
	if err := s.Sign(z.private, set); err != nil {
		w.t.Errorf("signing %v: %v", set, err)
	}
	if strings.EqualFold(set[0].Header().Name, z.spoiled) {
		set = slices.Clone(set)
		if a, ok := dns.Copy(set[0]).(*dns.A); ok {
			a.A = net.IPv4(203, 0, 113, 66)
			set[0] = a
		}
	}
	return append(slices.Clone(set), s)
}

func (z *zoneFile) has(name string) []uint16 {
	var out []uint16
	for _, rr := range z.records {
		if strings.EqualFold(rr.Header().Name, name) && !slices.Contains(out, rr.Header().Rrtype) {
			out = append(out, rr.Header().Rrtype)
		}
	}
	return out
}

// below is where the zone is left on the way to a name, empty when it is not.
func (z *zoneFile) below(name string) string {
	for n := name; !strings.EqualFold(n, z.name); n = parent(n) {
		if slices.Contains(z.has(n), dns.TypeNS) {
			return n
		}
	}
	return ""
}

// proof is what says that a name, or a type of it, is not there.
func (w *world) proof(z *zoneFile, name string) []dns.RR {
	if z.key == nil {
		return nil
	}
	there := map[string][]uint16{}
	for _, rr := range z.records {
		for n := rr.Header().Name; ; n = parent(n) {
			if n = strings.ToLower(n); there[n] == nil {
				there[n] = z.has(n)
			}
			if strings.EqualFold(n, z.name) {
				break
			}
		}
	}
	if z.optOut {
		for n, kinds := range there {
			if n != strings.ToLower(z.name) && slices.Contains(kinds, dns.TypeNS) && !slices.Contains(kinds, dns.TypeDS) {
				delete(there, n)
			}
		}
	}
	above := name
	for there[strings.ToLower(above)] == nil {
		above = parent(above)
	}
	next := name
	for dns.CountLabel(next) > dns.CountLabel(above)+1 {
		next = parent(next)
	}
	var out []dns.RR
	add := func(rr dns.RR) {
		if !slices.ContainsFunc(out, func(o dns.RR) bool {
			return o.Header().Name == rr.Header().Name && o.Header().Rrtype == rr.Header().Rrtype
		}) {
			out = append(out, w.sealed(z, []dns.RR{rr}, true)...)
		}
	}
	if !z.hashed {
		var names []string
		for n, kinds := range there {
			if len(kinds) > 0 {
				names = append(names, n)
			}
		}
		slices.SortFunc(names, compareNames)
		for _, n := range []string{name, star(above)} {
			i := len(names) - 1
			for i > 0 && compareNames(names[i], n) > 0 {
				i--
			}
			kinds := append(slices.Clone(there[names[i]]), dns.TypeRRSIG, dns.TypeNSEC)
			slices.Sort(kinds)
			add(&dns.NSEC{Hdr: dns.RR_Header{Name: names[i], Rrtype: dns.TypeNSEC, Class: dns.ClassINET, Ttl: 60}, NextDomain: names[(i+1)%len(names)], TypeBitMap: kinds})
			if there[strings.ToLower(name)] != nil {
				break
			}
		}
		return out
	}
	hash := func(n string) string { return dns.HashName(n, dns.SHA1, z.rounds, "ABCD") }
	byHash := map[string][]uint16{}
	for n, kinds := range there {
		byHash[hash(n)] = kinds
	}
	hashes := slices.Sorted(func(yield func(string) bool) {
		for h := range byHash {
			if !yield(h) {
				return
			}
		}
	})
	for _, n := range []string{above, next, star(above)} {
		i := len(hashes) - 1
		for i > 0 && hashes[i] > hash(n) {
			i--
		}
		if hashes[i] > hash(n) {
			i = len(hashes) - 1
		}
		kinds := slices.Clone(byHash[hashes[i]])
		slices.Sort(kinds)
		flags := uint8(0)
		if z.optOut {
			flags = 1
		}
		add(&dns.NSEC3{Hdr: dns.RR_Header{Name: strings.ToLower(hashes[i]) + "." + strings.TrimPrefix(z.name, "."), Rrtype: dns.TypeNSEC3, Class: dns.ClassINET, Ttl: 60},
			Hash: dns.SHA1, Flags: flags, Iterations: z.rounds, SaltLength: 2, Salt: "ABCD", HashLength: 20, NextDomain: hashes[(i+1)%len(hashes)], TypeBitMap: kinds})
		if len(there[strings.ToLower(name)]) > 0 || there[strings.ToLower(name)] != nil {
			break
		}
	}
	return out
}

// closest is the zone of a list that a question belongs to.
func (w *world) closest(zones []string, q dns.Question) *zoneFile {
	var z *zoneFile
	for _, n := range zones {
		if dns.IsSubDomain(n, q.Name) && (q.Qtype != dns.TypeDS || n == "." || !strings.EqualFold(n, q.Name)) && (z == nil || dns.CountLabel(n) > dns.CountLabel(z.name)) {
			z = w.zones[n]
		}
	}
	return z
}

// answer is what the holder of some zones says, given in m; and the zone.
func (w *world) answer(m *dns.Msg, zones []string, q dns.Question, signed bool) *zoneFile {
	z := w.closest(zones, q)
	if z == nil {
		m.Rcode = dns.RcodeRefused
		return nil
	}
	if cut := z.below(q.Name); cut != "" && !(q.Qtype == dns.TypeDS && strings.EqualFold(cut, q.Name)) {
		m.Ns = rrset(z.records, cut, dns.TypeNS)
		if ds := rrset(z.records, cut, dns.TypeDS); signed && len(ds) > 0 {
			m.Ns = append(m.Ns, w.sealed(z, ds, true)...)
		} else if signed {
			m.Ns = append(m.Ns, w.proof(z, cut)...)
		}
		for _, rr := range rrset(z.records, cut, dns.TypeNS) {
			for _, typ := range []uint16{dns.TypeA, dns.TypeAAAA} {
				m.Extra = append(m.Extra, rrset(z.records, rr.(*dns.NS).Ns, typ)...)
			}
		}
		return z
	}
	m.Authoritative = true
	name := q.Name
	for range 9 {
		if set := rrset(z.records, name, q.Qtype); len(set) > 0 {
			m.Answer = append(m.Answer, w.sealed(z, set, signed)...)
			return z
		}
		alias := rrset(z.records, name, dns.TypeCNAME)
		if len(alias) == 0 {
			break
		}
		m.Answer = append(m.Answer, w.sealed(z, alias, signed)...)
		if name = alias[0].(*dns.CNAME).Target; !dns.IsSubDomain(z.name, name) || z.below(name) != "" {
			return z
		}
	}
	there := slices.ContainsFunc(z.records, func(rr dns.RR) bool { return dns.IsSubDomain(name, rr.Header().Name) })
	if !there {
		above := parent(name)
		for !slices.ContainsFunc(z.records, func(rr dns.RR) bool { return dns.IsSubDomain(above, rr.Header().Name) }) {
			above = parent(above)
		}
		if any := rrset(z.records, star(above), q.Qtype); len(any) > 0 {
			// Signed under the name with a star, and given under the one asked.
			for _, rr := range w.sealed(z, any, signed) {
				rr = dns.Copy(rr)
				rr.Header().Name = name
				m.Answer = append(m.Answer, rr)
			}
			if signed {
				m.Ns = w.proof(z, name)
			}
			return z
		}
		m.Rcode = dns.RcodeNameError
	}
	m.Ns = w.sealed(z, rrset(z.records, z.name, dns.TypeSOA), signed)
	if signed {
		m.Ns = append(m.Ns, w.proof(z, name)...)
	}
	return z
}

func replying(q *dns.Msg) (*dns.Msg, bool) {
	m := new(dns.Msg)
	m.SetReply(q)
	m.RecursionDesired = q.RecursionDesired
	signed := false
	if o := q.IsEdns0(); o != nil {
		signed = o.Do()
		m.SetEdns0(datagram, signed)
	}
	return m, signed
}

func write(out dns.ResponseWriter, q, m *dns.Msg) {
	if o := q.IsEdns0(); !overTCP(out) && o != nil {
		m.Truncate(int(o.UDPSize()))
	}
	_ = out.WriteMsg(m)
}

// holds serves some zones at an address, as the one who holds them.
func (w *world) holds(address string, zones ...string) *heard {
	return w.serve(address, func(out dns.ResponseWriter, q *dns.Msg) {
		m, signed := replying(q)
		w.answer(m, zones, q.Question[0], signed)
		write(out, q, m)
	})
}

// resolver answers of every zone there is, as one that asks for others; bare leaves the
// signatures out, and blind does not look at them.
func (w *world) resolver(bareOf, blind bool) *heard {
	return w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {
		m, signed := replying(q)
		ask, broken, sealed := q.Question[0], false, true
		m.RecursionAvailable = true
		for range 9 {
			one := new(dns.Msg)
			z := w.closest(slices.Collect(func(yield func(string) bool) {
				for n := range w.zones {
					if !yield(n) {
						return
					}
				}
			}), ask)
			z = w.answer(one, []string{z.name}, ask, signed && !bareOf)
			broken, sealed = broken || z.broken, sealed && z.key != nil
			m.Rcode = one.Rcode
			m.Answer, m.Ns = append(m.Answer, one.Answer...), one.Ns
			next := alias(one, ask.Name)
			if next == "" || len(rrset(one.Answer, next, ask.Qtype)) > 0 || ask.Qtype == dns.TypeCNAME {
				break
			}
			ask.Name = next
		}
		if broken && !blind && !q.CheckingDisabled {
			m.Answer, m.Ns, m.Rcode = nil, nil, dns.RcodeServerFailure
			m.IsEdns0().Option = append(m.IsEdns0().Option, &dns.EDNS0_EDE{InfoCode: dns.ExtendedErrorCodeSignatureExpired, ExtraText: "too\x1b old"})
		}
		m.AuthenticatedData = sealed && !broken && !blind
		write(out, q, m)
	})
}

func (w *world) check(q Request, system ...string) Report {
	w.t.Helper()
	return w.checkFrom(w.root(system...), q)
}

func (w *world) checkFrom(r Root, q Request) Report {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if q.Timeout == 0 {
		q.Timeout = 2 * time.Second
	}
	w.mu.Lock()
	//lint:ignore SA2001 what the test changed is for those who answer to see
	w.mu.Unlock()
	rep, err := r.Check(ctx, q, nil)
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.t.Fatalf("%+v: %v", q, err)
	}
	if !rep.Done {
		w.t.Fatalf("%+v did not end", q)
	}
	return rep
}

// codes is what was found, in one line.
func codes(r Report) string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, f.Code)
	}
	return strings.Join(out, " ")
}
