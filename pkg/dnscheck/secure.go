//go:build !js

package dnscheck

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// The most work a chain is worth: a zone may hold keys and signatures without end that all
// have to be tried against each other (CVE-2023-50387).
const (
	maxTries  = 200
	maxKeys   = 32
	maxSigned = 16 // signatures of one set, and records of one proof
	maxHashed = 500
)

// source answers a question with its signatures, whatever it thinks of them; nil when there
// is no answer.
type source func(ctx context.Context, name string, typ uint16) *dns.Msg

// chain goes from the keys of the root to the answer, checking each link.
type chain struct {
	ask   source
	now   time.Time
	roots []dns.RR // the digests of the root's keys
	keys  map[string][]*dns.DNSKEY
	cuts  map[string]string // what was found of a name: a zone, or not
	tries int
	trust *Trust
	say   func()
}

// What a name is in the chain, beside Secure for a zone whose keys hold.
const (
	within = "within" // no zone begins there
	absent = "absent" // there is no such name
)

// secure checks DNSSEC through the server that was asked, which has to be told to give what
// it would refuse, or by asking the zones' own when that one gives no signature.
func (c *check) secure(ctx context.Context) {
	t := &Trust{}
	c.report.Trust = t
	h := &chain{now: c.report.At, keys: map[string][]*dns.DNSKEY{}, cuts: map[string]string{}, tries: maxTries, trust: t, say: func() { c.say() }}
	for _, s := range c.Keys {
		if rr, err := dns.NewRR(s); err == nil {
			h.roots = append(h.roots, rr)
		}
	}
	if c.asker != nil {
		l := c.open(ctx, c.asker.Server)
		defer l.close()
		left := maxChain
		through := remembered(func(ctx context.Context, name string, typ uint16) *dns.Msg {
			if left--; left < 0 {
				return nil
			}
			return l.ask(ctx, asking{name: name, typ: typ, signed: true, trusting: true}).msg
		})
		if m := through(ctx, ".", dns.TypeDNSKEY); m != nil && len(signatures(m.Answer, ".", dns.TypeDNSKEY)) > 0 {
			h.ask, t.Through = through, c.asker.label
		} else if ctx.Err() == nil {
			t.Bare = c.asker.label
		}
	}
	if h.ask == nil {
		c.way.left, c.way.sought = maxChain, 0
		h.ask = remembered(func(ctx context.Context, name string, typ uint16) *dns.Msg {
			if r, _, _ := c.way.follow(ctx, asking{name: name, typ: typ, signed: true}, nil); r != nil {
				return r.msg
			}
			return nil
		})
	}
	typ := dns.StringToType[c.report.Types[0]]
	state := h.prove(ctx, c.name, typ, 0)
	if ctx.Err() != nil {
		return
	}
	t.State = state
	if c.asker != nil {
		t.Through = c.asker.label
		t.Checks = checks(&c.report, c.asker.label, state)
	}
	c.say()
}

// checks says whether a server makes anything of the signatures, by what it answered before
// it was told not to.
func checks(r *Report, server, state string) string {
	i := slices.IndexFunc(r.Answers, func(a Answer) bool { return a.Server == server && a.Type == r.Types[0] })
	if i < 0 || r.Answers[i].Code == "" {
		return ""
	}
	a := r.Answers[i]
	switch {
	case state == Secure && a.Checked, state == Broken && a.Code == "SERVFAIL":
		return Yes
	case state == Secure && a.Code != "SERVFAIL", state == Broken && (a.Code == "NOERROR" || a.Code == "NXDOMAIN"):
		return No
	}
	return ""
}

// remembered asks nothing twice, and takes for an answer only what is one.
func remembered(ask source) source {
	type key struct {
		name string
		typ  uint16
	}
	had := map[key]*dns.Msg{}
	return func(ctx context.Context, name string, typ uint16) *dns.Msg {
		k := key{strings.ToLower(name), typ}
		m, ok := had[k]
		if !ok && ctx.Err() == nil {
			if m = ask(ctx, name, typ); m != nil && m.Rcode != dns.RcodeSuccess && m.Rcode != dns.RcodeNameError {
				m = nil
			}
			had[k] = m
		}
		return m
	}
}

func (h *chain) link(l Link) string {
	h.trust.Links = append(h.trust.Links, l)
	h.say()
	return l.State
}

func (h *chain) seal(s Seal) string {
	h.trust.Seals = append(h.trust.Seals, s)
	h.say()
	return s.State
}

// prove says how far the answer to a question can be believed.
func (h *chain) prove(ctx context.Context, name string, typ uint16, aliases int) string {
	s := Seal{Name: name, Type: typeName(typ)}
	m := h.ask(ctx, name, typ)
	if ctx.Err() != nil {
		return Unknown
	}
	if m == nil {
		// Whatever is wrong above it may be why: that is looked at all the same.
		if _, state := h.down(ctx, name, ""); state != Secure {
			return state
		}
		s.State, s.Why = Unknown, NoAnswer
		return h.seal(s)
	}
	zone, state := h.down(ctx, name, signer(m, name, typ))
	if state != Secure || ctx.Err() != nil {
		return state
	}
	s.Zone = zone
	set, alias := rrset(m.Answer, name, typ), ""
	if len(set) == 0 && typ != dns.TypeCNAME {
		if set = rrset(m.Answer, name, dns.TypeCNAME); len(set) > 0 {
			alias = set[0].(*dns.CNAME).Target
			// A name under one that is moved whole is made up on the spot, and what is signed
			// is the move (RFC 6672, 5.3.1).
			if len(signatures(m.Answer, name, dns.TypeCNAME)) == 0 {
				if i := slices.IndexFunc(m.Answer, func(rr dns.RR) bool {
					return rr.Header().Rrtype == dns.TypeDNAME && dns.IsSubDomain(rr.Header().Name, name) && moved(name, rr.(*dns.DNAME), alias)
				}); i >= 0 {
					set = rrset(m.Answer, m.Answer[i].Header().Name, dns.TypeDNAME)
				}
			}
		}
	}
	if len(set) == 0 {
		d := h.deny(m, name, typ, zone)
		s.Signature, s.Why, s.State, s.Absent = d.signature, d.why, Secure, d.what
		switch {
		case d.why == TooMuch || d.why == Untold:
			s.State = Unknown
		case d.why != "":
			s.State = Broken
		case d.what == optOut || d.what == unsignedCut:
			s.State, s.Absent = Insecure, NoName
		}
		return h.seal(s)
	}
	head := set[0].Header()
	s.Name, s.Type = head.Name, typeName(head.Rrtype)
	sig, why := h.verify(set, m.Answer, zone, h.keys[strings.ToLower(zone)])
	if s.Signature = h.describe(sig); why == "" && int(sig.Labels) < dns.CountLabel(head.Name) {
		// Written for any name: something has to say that this one is not there itself.
		if s.Wildcard = true; !h.wild(m, head.Name, int(sig.Labels), zone) {
			why = NoProof
		}
	}
	if s.Why, s.State = why, Secure; why != "" {
		s.State = Broken
		if why == TooMuch || why == Untold {
			s.State = Unknown
		}
	}
	state = h.seal(s)
	if alias == "" || state != Secure || aliases >= maxAliases {
		return state
	}
	return h.prove(ctx, alias, typ, aliases+1)
}

// moved says that an alias is what a name becomes under a DNAME.
func moved(name string, d *dns.DNAME, alias string) bool {
	head := name[:len(name)-len(d.Hdr.Name)]
	return strings.EqualFold(head+strings.TrimPrefix(d.Target, "."), alias)
}

// signer is the zone that signed an answer, the records or the proof that there is none.
func signer(m *dns.Msg, name string, typ uint16) string {
	for _, list := range [][]dns.RR{m.Answer, m.Ns} {
		for _, rr := range list {
			if s, ok := rr.(*dns.RRSIG); ok && dns.IsSubDomain(s.SignerName, name) {
				return s.SignerName
			}
		}
	}
	return ""
}

// down follows the keys from the root towards a name, to the zone that has it: that is the
// one that signed the answer, and nobody below is asked for then.
func (h *chain) down(ctx context.Context, name, signer string) (string, string) {
	if _, ok := h.keys["."]; !ok {
		if h.cuts["."] != "" {
			return ".", h.cuts["."]
		}
		h.cuts["."] = h.zone(ctx, ".", h.roots)
		if h.cuts["."] != Secure {
			return ".", h.cuts["."]
		}
	}
	zone, starts := ".", dns.Split(name)
	for i := len(starts) - 1; i >= 0; i-- {
		child := name[starts[i]:]
		if signer != "" && dns.CountLabel(child) > dns.CountLabel(signer) {
			break
		}
		key := strings.ToLower(child)
		if h.cuts[key] == "" {
			h.cuts[key] = h.cut(ctx, zone, child)
		}
		switch state := h.cuts[key]; state {
		case Secure:
			zone = child
		case within:
		case absent:
			return zone, Secure
		default:
			return child, state
		}
		if ctx.Err() != nil {
			return child, Unknown
		}
	}
	return zone, Secure
}

// cut says whether a zone begins at a name, by what the zone above says of its keys.
func (h *chain) cut(ctx context.Context, zone, child string) string {
	m := h.ask(ctx, child, dns.TypeDS)
	if m == nil {
		if ctx.Err() != nil {
			return Unknown
		}
		return h.link(Link{Zone: child, State: Unknown, Why: NoAnswer})
	}
	if set := rrset(m.Answer, child, dns.TypeDS); len(set) > 0 {
		if _, why := h.verify(set, m.Answer, zone, h.keys[strings.ToLower(zone)]); why != "" {
			return h.link(Link{Zone: child, State: broken(why), Why: why, Digests: digests(set)})
		}
		return h.zone(ctx, child, set)
	}
	if len(rrset(m.Answer, child, dns.TypeCNAME)) > 0 {
		return within
	}
	d := h.deny(m, child, dns.TypeDS, zone)
	switch d.what {
	case NoData:
		return within
	case NoName:
		return absent
	case unsignedCut, optOut:
		proof := d.by
		if d.what == optOut {
			proof = "NSEC3 opt-out"
		}
		return h.link(Link{Zone: child, State: Insecure, Proof: proof, Signature: d.signature})
	}
	return h.link(Link{Zone: child, State: broken(d.why), Why: d.why})
}

func broken(why string) string {
	if why == TooMuch || why == Untold {
		return Unknown
	}
	return Broken
}

func digests(set []dns.RR) []Digest {
	var out []Digest
	for _, rr := range set[:min(len(set), maxSigned)] {
		if d, ok := rr.(*dns.DS); ok {
			out = append(out, Digest{Tag: d.KeyTag, Algorithm: algorithm(d.Algorithm), Kind: hashName(d.DigestType)})
		}
	}
	return out
}

func algorithm(a uint8) string {
	if n, ok := dns.AlgorithmToString[a]; ok {
		return n
	}
	return "ALGORITHM" + strconv.Itoa(int(a))
}

func hashName(h uint8) string {
	if n, ok := dns.HashToString[h]; ok {
		return n
	}
	return "DIGEST" + strconv.Itoa(int(h))
}

// zone checks the keys of a zone against the digests of the zone above.
func (h *chain) zone(ctx context.Context, zone string, ds []dns.RR) string {
	l := Link{Zone: zone, Digests: digests(ds)}
	m := h.ask(ctx, zone, dns.TypeDNSKEY)
	if m == nil {
		if ctx.Err() != nil {
			return Unknown
		}
		l.State, l.Why = Unknown, NoAnswer
		return h.link(l)
	}
	set := rrset(m.Answer, zone, dns.TypeDNSKEY)
	var all, trusted []*dns.DNSKEY
	for _, rr := range set[:min(len(set), maxKeys)] {
		k := rr.(*dns.DNSKEY)
		if k.Flags&dns.ZONE == 0 || k.Protocol != 3 || k.Flags&dns.REVOKE != 0 {
			continue
		}
		d := describeKey(k)
		for i, rr := range ds[:min(len(ds), maxSigned)] {
			given, ok := rr.(*dns.DS)
			if !ok || given.KeyTag != d.Tag || given.Algorithm != k.Algorithm {
				continue
			}
			if ours := k.ToDS(given.DigestType); ours != nil && strings.EqualFold(ours.Digest, given.Digest) {
				l.Digests[i].Match, d.Trusted = true, true
			}
		}
		if all = append(all, k); d.Trusted {
			trusted = append(trusted, k)
		}
		l.Keys = append(l.Keys, d)
	}
	why, sig := "", (*dns.RRSIG)(nil)
	switch known := func(rr dns.RR) bool {
		d, ok := rr.(*dns.DS)
		return ok && checkable(d.Algorithm) && (d.DigestType == dns.SHA1 || d.DigestType == dns.SHA256 || d.DigestType == dns.SHA384)
	}; {
	case !slices.ContainsFunc(ds, known):
		why = Untold
	case len(set) == 0:
		why = Unsigned
	case len(trusted) == 0 && zone == ".":
		why = Alternative
	case len(trusted) == 0:
		why = NoKey
	default:
		sig, why = h.verify(set, m.Answer, zone, trusted)
	}
	l.Signature = h.describe(sig)
	if l.State, l.Why = Secure, why; why != "" {
		l.State = broken(why)
		return h.link(l)
	}
	h.keys[strings.ToLower(zone)] = all
	return h.link(l)
}

func checkable(a uint8) bool {
	switch a {
	case dns.RSASHA1, dns.RSASHA1NSEC3SHA1, dns.RSASHA256, dns.RSASHA512, dns.ECDSAP256SHA256, dns.ECDSAP384SHA384, dns.ED25519:
		return true
	}
	return false
}

func describeKey(k *dns.DNSKEY) Key {
	d := Key{Tag: k.KeyTag(), Algorithm: algorithm(k.Algorithm), Entry: k.Flags&dns.SEP != 0}
	switch k.Algorithm {
	case dns.RSAMD5, dns.DSA, dns.RSASHA1, dns.DSANSEC3SHA1, dns.RSASHA1NSEC3SHA1, dns.ECCGOST:
		d.Weak = true // RFC 8624, 3.1
	}
	switch k.Algorithm {
	case dns.RSAMD5, dns.RSASHA1, dns.RSASHA1NSEC3SHA1, dns.RSASHA256, dns.RSASHA512:
		d.Bits = bitsRSA(k.PublicKey)
	case dns.ECDSAP256SHA256, dns.ED25519:
		d.Bits = 256
	case dns.ECDSAP384SHA384:
		d.Bits = 384
	}
	return d
}

// bitsRSA is how long the modulus of a key is (RFC 3110, 2).
func bitsRSA(key string) int {
	b, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(b) < 3 {
		return 0
	}
	n, at := int(b[0]), 1
	if n == 0 {
		n, at = int(b[1])<<8|int(b[2]), 3
	}
	if at+n >= len(b) {
		return 0
	}
	b = b[at+n:]
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	return 8 * len(b)
}

// rrset is the records of one name and type.
func rrset(list []dns.RR, name string, typ uint16) []dns.RR {
	var out []dns.RR
	for _, rr := range list {
		if h := rr.Header(); h.Rrtype == typ && strings.EqualFold(h.Name, name) {
			out = append(out, rr)
		}
	}
	return out
}

// signatures is those of the records of one name and type.
func signatures(list []dns.RR, name string, typ uint16) []*dns.RRSIG {
	var out []*dns.RRSIG
	for _, rr := range list {
		if s, ok := rr.(*dns.RRSIG); ok && s.TypeCovered == typ && strings.EqualFold(s.Hdr.Name, name) {
			out = append(out, s)
		}
	}
	return out
}

// verify looks for a signature of a set of records that one of the keys made and that is of
// today, and says what is wrong with the best there is when none is.
func (h *chain) verify(set, among []dns.RR, zone string, keys []*dns.DNSKEY) (*dns.RRSIG, string) {
	sigs := signatures(among, set[0].Header().Name, set[0].Header().Rrtype)
	if len(sigs) == 0 {
		return nil, Unsigned
	}
	order := []string{NoKey, Untold, Forged, Early, Expired}
	var best *dns.RRSIG
	why := NoKey
	worse := func(s *dns.RRSIG, w string) {
		if best == nil || slices.Index(order, w) > slices.Index(order, why) {
			best, why = s, w
		}
	}
	for _, s := range sigs[:min(len(sigs), maxSigned)] {
		worse(s, NoKey)
		if !strings.EqualFold(s.SignerName, zone) {
			continue
		}
		for _, k := range keys {
			if k.Algorithm != s.Algorithm || k.KeyTag() != s.KeyTag {
				continue
			}
			if h.tries--; h.tries < 0 {
				return s, TooMuch
			}
			err := s.Verify(k, set)
			switch now := uint32(h.now.Unix()); {
			case errors.Is(err, dns.ErrAlg), errors.Is(err, dns.ErrKey), err != nil && describeKey(k).Bits < 1024 && strings.HasPrefix(algorithm(k.Algorithm), "RSA"):
				worse(s, Untold) // Go refuses an RSA key that short
			case err != nil:
				worse(s, Forged)
			case int32(s.Expiration-now) < 0:
				worse(s, Expired)
			case int32(now-s.Inception) < 0:
				worse(s, Early)
			default:
				return s, ""
			}
		}
	}
	return best, why
}

// describe says of when a signature is: its dates go round every 136 years (RFC 4034, 3.1.5).
func (h *chain) describe(s *dns.RRSIG) *Signature {
	if s == nil {
		return nil
	}
	now := uint32(h.now.Unix())
	at := func(t uint32) time.Time { return time.Unix(h.now.Unix()+int64(int32(t-now)), 0).UTC() }
	return &Signature{Tag: s.KeyTag, Algorithm: algorithm(s.Algorithm), From: at(s.Inception), Until: at(s.Expiration)}
}
