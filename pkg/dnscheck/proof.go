//go:build !js

package dnscheck

import (
	"bytes"
	"slices"
	"strings"

	"github.com/miekg/dns"
)

// What a proof that something is not there says, beside NoData and NoName.
const (
	unsignedCut = "unsignedCut" // a zone begins there, and the one above has no key for it
	optOut      = "optOut"      // there may be one, which the zone above does not say
)

// denial is a proof, and who signed it.
type denial struct {
	what      string // empty when nothing is proven, and why says so
	why       string
	by        string // NSEC or NSEC3
	signature *Signature
}

// deny reads what a zone says of a name or a type that is not there: two names between which
// there is none, themselves (NSEC, RFC 4035, 5.4) or their hashes (NSEC3, RFC 5155, 8).
func (h *chain) deny(m *dns.Msg, name string, typ uint16, zone string) denial {
	d := denial{why: NoProof}
	list, three := h.proofs(m, zone, &d)
	if len(list) > 0 {
		if d.what = nsec(list, name, typ); d.what != "" {
			d.by, d.why = "NSEC", ""
			return d
		}
	}
	if len(three) > 0 {
		rounds := int(three[0].Iterations)
		d.by = "NSEC3"
		for i := range h.trust.Links {
			if l := &h.trust.Links[i]; strings.EqualFold(l.Zone, zone) {
				l.Rounds = max(l.Rounds, rounds)
			}
		}
		if rounds > maxHashed {
			d.why = TooMuch
		} else if d.what = newHashed(three).deny(name, typ, zone); d.what != "" {
			d.why = ""
		}
	}
	return d
}

// proofs is those of an answer that the zone signed. When there are some and none holds, d
// says why.
func (h *chain) proofs(m *dns.Msg, zone string, d *denial) ([]*dns.NSEC, []*dns.NSEC3) {
	var (
		one   []*dns.NSEC
		three []*dns.NSEC3
		seen  int
	)
	for _, rr := range m.Ns {
		t := rr.Header().Rrtype
		if t != dns.TypeNSEC && t != dns.TypeNSEC3 || seen == maxSigned {
			continue
		}
		seen++
		sig, why := h.verify([]dns.RR{rr}, m.Ns, zone, h.keys[strings.ToLower(zone)])
		if d.signature == nil || why != "" {
			d.signature = h.describe(sig)
		}
		if why != "" {
			d.why = why
			return nil, nil // the others are signed at the same time
		}
		switch r := rr.(type) {
		case *dns.NSEC:
			one = append(one, r)
		case *dns.NSEC3:
			if r.Hash == dns.SHA1 && (len(three) == 0 || three[0].Salt == r.Salt && three[0].Iterations == r.Iterations) {
				three = append(three, r)
			}
		}
	}
	return one, three
}

// kinds reads the types a name has, for one that is there: what that proves of the type asked.
func kinds(has []uint16, typ uint16, name string) string {
	is := func(t uint16) bool { return slices.Contains(has, t) }
	switch {
	case is(typ), is(dns.TypeCNAME) && typ != dns.TypeCNAME:
		return ""
	case typ == dns.TypeDS && is(dns.TypeSOA) && name != ".":
		return "" // the zone's own side of the cut, which knows nothing of it
	case typ == dns.TypeDS && is(dns.TypeNS):
		return unsignedCut
	case typ != dns.TypeDS && is(dns.TypeNS) && !is(dns.TypeSOA):
		return "" // the side above, which knows nothing of the other types
	}
	return NoData
}

// leaves says that the names below one are not its zone's: a zone begins there, or they are
// moved elsewhere. Nothing it proves is of them (RFC 6840, 4.1).
func leaves(has []uint16) bool {
	return slices.Contains(has, dns.TypeNS) && !slices.Contains(has, dns.TypeSOA) || slices.Contains(has, dns.TypeDNAME)
}

func nsec(list []*dns.NSEC, name string, typ uint16) string {
	at := func(name string) *dns.NSEC {
		for _, n := range list {
			if compareNames(n.Hdr.Name, name) == 0 {
				return n
			}
		}
		return nil
	}
	over := func(name string) *dns.NSEC {
		for _, n := range list {
			after, before := compareNames(n.Hdr.Name, name) < 0, compareNames(name, n.NextDomain) < 0
			last := compareNames(n.NextDomain, n.Hdr.Name) <= 0 // the last leads back to the first
			if (after && before || last && (after || before)) && !(dns.IsSubDomain(n.Hdr.Name, name) && leaves(n.TypeBitMap)) {
				return n
			}
		}
		return nil
	}
	if n := at(name); n != nil {
		return kinds(n.TypeBitMap, typ, name)
	}
	n := over(name)
	if n == nil {
		return ""
	}
	if dns.IsSubDomain(name, n.NextDomain) {
		return NoData // nothing there, and something below
	}
	above := common(name, n.Hdr.Name)
	if other := common(name, n.NextDomain); dns.CountLabel(other) > dns.CountLabel(above) {
		above = other
	}
	any := star(above)
	if n := at(any); n != nil {
		return kinds(n.TypeBitMap, typ, any)
	}
	if over(any) != nil {
		return NoName
	}
	return ""
}

func star(name string) string {
	if name == "." {
		return "*."
	}
	return "*." + name
}

// common is the closest name above two.
func common(a, b string) string {
	n := dns.CompareDomainName(a, b)
	starts := dns.Split(a)
	if n == 0 || n > len(starts) {
		return "."
	}
	return a[starts[len(starts)-n]:]
}

// compareNames puts two names in the order of a zone (RFC 4034, 6.1): by their labels from the
// last, as octets, whatever their case.
func compareNames(a, b string) int {
	x, y := labels(a), labels(b)
	for i := 1; i <= len(x) && i <= len(y); i++ {
		if n := bytes.Compare(x[len(x)-i], y[len(y)-i]); n != 0 {
			return n
		}
	}
	return len(x) - len(y)
}

// labels is a name in octets: one is written as text with what is not printed escaped.
func labels(name string) [][]byte {
	b := make([]byte, 255)
	n, err := dns.PackDomainName(strings.ToLower(dns.Fqdn(name)), b, 0, nil, false)
	if err != nil {
		return nil
	}
	var out [][]byte
	for b = b[:n]; len(b) > 0 && b[0] > 0 && int(b[0]) < len(b); b = b[1+b[0]:] {
		out = append(out, b[1:1+b[0]])
	}
	return out
}

// hashed is the names of a zone that keeps them hashed.
type hashed struct {
	list []*dns.NSEC3
	had  map[string]string
}

func newHashed(list []*dns.NSEC3) *hashed { return &hashed{list, map[string]string{}} }

func (h *hashed) hash(name string) string {
	s, ok := h.had[name]
	if !ok {
		s = dns.HashName(name, dns.SHA1, h.list[0].Iterations, h.list[0].Salt)
		h.had[name] = s
	}
	return s
}

func (h *hashed) at(name string) *dns.NSEC3 {
	s := h.hash(name)
	for _, n := range h.list {
		if own, _, _ := strings.Cut(n.Hdr.Name, "."); s != "" && strings.EqualFold(own, s) {
			return n
		}
	}
	return nil
}

func (h *hashed) over(name string) *dns.NSEC3 {
	s := h.hash(name)
	for _, n := range h.list {
		own, _, _ := strings.Cut(strings.ToUpper(n.Hdr.Name), ".")
		next := strings.ToUpper(n.NextDomain)
		after, before := own < s, s < next
		if s != "" && (after && before || next <= own && (after || before)) {
			return n
		}
	}
	return nil
}

func (h *hashed) deny(name string, typ uint16, zone string) string {
	if n := h.at(name); n != nil {
		return kinds(n.TypeBitMap, typ, name)
	}
	above, next := h.above(name, zone)
	if above == "" {
		return ""
	}
	n := h.over(next)
	if n == nil {
		return ""
	}
	if n.Flags&1 != 0 {
		return optOut
	}
	any := star(above)
	if n := h.at(any); n != nil {
		return kinds(n.TypeBitMap, typ, any)
	}
	if h.over(any) != nil {
		return NoName
	}
	return ""
}

// above is the closest name above one that is there, and the name right below that on the way.
func (h *hashed) above(name, zone string) (string, string) {
	for next := name; !strings.EqualFold(next, zone) && next != "."; {
		up := parent(next)
		if n := h.at(up); n != nil {
			if leaves(n.TypeBitMap) {
				return "", ""
			}
			return up, next
		}
		next = up
	}
	return "", ""
}

// wild says that a name answered by what is written for any is not there itself, as many
// labels of it being those of the one it was written under.
func (h *chain) wild(m *dns.Msg, name string, under int, zone string) bool {
	starts := dns.Split(name)
	if under >= len(starts) {
		return false
	}
	next := name[starts[len(starts)-under-1]:]
	list, three := h.proofs(m, zone, new(denial))
	for _, n := range list {
		after, before := compareNames(n.Hdr.Name, name) < 0, compareNames(name, n.NextDomain) < 0
		if after && before || compareNames(n.NextDomain, n.Hdr.Name) <= 0 && (after || before) {
			return true
		}
	}
	return len(three) > 0 && int(three[0].Iterations) <= maxHashed && newHashed(three).over(next) != nil
}
