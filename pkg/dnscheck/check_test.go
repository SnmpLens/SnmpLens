//go:build !js

package dnscheck

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"SnmpLens/pkg/moment/momenttest"
)

// small is a root, example. below it and a few zones below that, all well.
func small(t *testing.T, sign bool) *world {
	w := newWorld(t)
	root := w.zone(".", "example. 300 IN NS ns1.example.", "ns1.example. 300 IN A 192.0.2.11")
	top := w.zone("example.", "example. 300 IN NS ns1.example.", "ns1.example. 300 IN A 192.0.2.11",
		"good.example. 300 IN NS ns1.good.example.", "good.example. 300 IN NS ns2.good.example.",
		"ns1.good.example. 300 IN A 192.0.2.12", "ns2.good.example. 300 IN A 192.0.2.13",
		"plain.example. 300 IN NS ns1.plain.example.", "ns1.plain.example. 300 IN A 192.0.2.12")
	good := w.zone("good.example.", "good.example. 300 IN NS ns1.good.example.", "good.example. 300 IN NS ns2.good.example.",
		"ns1.good.example. 300 IN A 192.0.2.12", "ns2.good.example. 300 IN A 192.0.2.13",
		"www.good.example. 300 IN A 192.0.2.7", "alias.good.example. 300 IN CNAME www.good.example.", "away.good.example. 300 IN CNAME www.plain.example.",
		"*.wild.good.example. 300 IN A 192.0.2.99", "deep.er.good.example. 300 IN TXT here",
		"gone.good.example. 300 IN CNAME nobody.good.example.",
		"one.good.example. 300 IN CNAME two.good.example.", "two.good.example. 300 IN CNAME one.good.example.")
	w.zone("plain.example.", "plain.example. 300 IN NS ns1.plain.example.", "ns1.plain.example. 300 IN A 192.0.2.12", "www.plain.example. 300 IN A 192.0.2.8")
	if sign {
		for _, z := range []*zoneFile{root, top, good} {
			w.sign(z, dns.ECDSAP256SHA256, 256)
		}
		w.digest(top, good)
		w.digest(root, top)
	}
	w.holds("192.0.2.10", ".")
	w.holds("192.0.2.11", "example.")
	w.holds("192.0.2.12", "good.example.", "plain.example.")
	w.holds("192.0.2.13", "good.example.")
	return w
}

func TestServersAreHeldToEachOther(t *testing.T) {
	w := small(t, false)
	late := newWorld(t)
	late.zone("good.example.", "www.good.example. 300 IN A 192.0.2.66", "same.good.example. 300 IN A 192.0.2.5", "same.good.example. 300 IN A 192.0.2.4")
	late.zones["good.example."].records[0].(*dns.SOA).Serial = 4294967290 // before 7, since they go round
	w.zones["good.example."].records = append(w.zones["good.example."].records, rr(t, "same.good.example. 60 IN A 192.0.2.4"), rr(t, "same.good.example. 60 IN A 192.0.2.5"))
	old := late.holds("192.0.2.13", "good.example.")
	for a, p := range late.where {
		w.where[a] = p
	}
	system, blind := w.resolver(true, false), w.resolver(true, true)

	r := w.check(Request{Name: "www.good.example", Type: "A", Compare: true, Servers: []string{blind.address}}, system.address)
	if codes(r) != "ownDiffer late found" || r.Zone != "good.example." || len(r.Answers) != 4 || len(r.Groups) != 2 {
		t.Fatalf("%s: %+v", codes(r), r)
	}
	if g := r.Groups[1]; !slices.Equal(g.Servers, []string{"ns2.good.example"}) || !slices.Equal(g.Values, []string{"192.0.2.66"}) || !g.Own || len(r.Groups[0].Servers) != 3 {
		t.Errorf("%+v", r.Groups)
	}
	if s := r.Serials; len(s) != 2 || s[0].Late || s[0].Serial != 7 || !s[1].Late || s[1].Server != "ns2.good.example" || s[1].Address != old.address {
		t.Errorf("%+v", s)
	}
	// Nor is the old version right because more repeat it.
	if r := w.check(Request{Name: "www.good.example", Type: "A", Compare: true, Servers: []string{old.address, "tcp://" + old.address}}, system.address); len(r.Groups) != 2 || slices.Contains(r.Groups[0].Values, "192.0.2.66") || len(r.Groups[1].Servers) != 3 {
		t.Errorf("%+v", r.Groups)
	}
	// Between two SOA, the serial says which is the old one, whoever is typed first.
	if r := w.check(Request{Name: "good.example", Type: "SOA", Servers: []string{old.address, system.address}}); codes(r) != "differ found" || !slices.Equal(r.Groups[1].Servers, []string{old.address}) {
		t.Errorf("%s: %+v", codes(r), r.Groups)
	}
	// The way from the root meets both, and does not blame whoever repeats one of them.
	if r := w.check(Request{Name: "www.good.example", Type: "A", Walk: true}, system.address); codes(r) != "ownDiffer found way" {
		t.Errorf("%s: %+v", codes(r), r)
	}
	kept := w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {
		m, _ := replying(q)
		m.RecursionAvailable, m.Answer = true, []dns.RR{rr(t, "same.good.example. 9 IN A 192.0.2.99")}
		write(out, q, m)
	})
	if r := w.check(Request{Name: "same.good.example", Type: "A", Walk: true}, kept.address); codes(r) != "wayDiffers found way" {
		t.Errorf("%s: %+v", codes(r), r)
	}
	// The order of the records and how long they hold are no difference.
	if r := w.check(Request{Name: "same.good.example", Type: "A", Compare: true}, system.address); !strings.Contains(codes(r), "same") || strings.Contains(codes(r), "iffer") {
		t.Errorf("%s: %+v", codes(r), r.Groups)
	}
	// Nor is an alias that leads elsewhere, of which the zone has no more to say.
	if r := w.check(Request{Name: "away.good.example", Type: "A", Servers: []string{system.address, w.where[w.root().Servers[0].Next().Next()].String()}}); codes(r) != "found same" {
		t.Errorf("%s: %+v", codes(r), r.Groups)
	}
	// With nobody who asks others, the zone is found from the root.
	first := w.where[w.root().Servers[0].Next().Next()].String()
	if r := w.check(Request{Name: "www.good.example", Type: "A", Servers: []string{first}, Compare: true}); r.Zone != "good.example." || len(r.Serials) != 2 {
		t.Errorf("%+v", r)
	}
}

func TestTheWayFromTheRoot(t *testing.T) {
	w := small(t, false)
	top := w.zones["example."]
	add := func(records ...string) {
		for _, s := range records {
			top.records = append(top.records, rr(t, s))
		}
	}
	// One that does not know the zone, one that is gone, and one that the zone names alone.
	add("lame.example. 300 IN NS ns1.lame.example.", "lame.example. 300 IN NS ns2.lame.example.", "lame.example. 300 IN NS ns3.lame.example.",
		"ns1.lame.example. 300 IN A 192.0.2.14", "ns2.lame.example. 300 IN A 192.0.2.11", "ns3.lame.example. 300 IN A 192.0.2.15")
	w.zone("lame.example.", "lame.example. 300 IN NS ns1.lame.example.", "lame.example. 300 IN NS NS4.lame.example.", "www.lame.example. 300 IN A 192.0.2.9")
	w.holds("192.0.2.14", "lame.example.")
	w.serve("192.0.2.15", func(dns.ResponseWriter, *dns.Msg) {})
	// Two zones that only know each other.
	add("a.example. 300 IN NS ns.b.example.", "b.example. 300 IN NS ns.a.example.")
	// A server whose address the zone above forgot, beside one of another zone.
	add("bare.example. 300 IN NS ns1.bare.example.", "bare.example. 300 IN NS ns1.good.example.")
	w.zone("bare.example.", "bare.example. 300 IN NS ns1.bare.example.", "bare.example. 300 IN NS ns1.good.example.", "ns1.bare.example. 300 IN A 192.0.2.12", "www.bare.example. 300 IN A 192.0.2.6")
	w.holds("192.0.2.12", "good.example.", "plain.example.", "bare.example.")
	// One that is nowhere, and one that listens no more.
	add("nowhere.example. 300 IN NS none.good.example.", "dead.example. 300 IN NS ns1.dead.example.", "ns1.dead.example. 300 IN A 192.0.2.15")

	system := w.resolver(true, true)
	for name, want := range map[string]string{
		"www.good.example":    "found way",
		"nobody.good.example": "noName way",
		"alias.good.example":  "found way",
		"gone.good.example":   "aliasNoName way",
		"away.good.example":   "found way",
		"one.good.example":    "aliasCircle noData",
		"www.lame.example":    "lame waySilent onlyAbove onlyOwn found way",
		"www.bare.example":    "noGlue found way",
		"www.a.example":       "circle noData",
		"www.nowhere.example": "stuck nowhere noData",
		"www.dead.example":    "stuck noData",
	} {
		var r Report
		momenttest.Patiently(100*time.Millisecond, func(wait time.Duration) bool {
			r = w.check(Request{Name: name, Type: "A", Walk: true, Timeout: wait}, system.address)
			return codes(r) == want
		})
		if codes(r) != want {
			t.Errorf("%s: %s, not %s\n%+v", name, codes(r), want, r.Steps)
		}
	}
	r := w.check(Request{Name: "away.good.example", Type: "A", Walk: true}, system.address)
	var way []string
	for _, s := range r.Steps {
		way = append(way, s.Zone+" "+s.Result)
	}
	if want := []string{". referral", "example. referral", "good.example. alias", ". referral", "example. referral", "plain.example. answer"}; !slices.Equal(way, want) {
		t.Errorf("%q", way)
	}
	if r.Reached == nil || len(r.Reached.Records) != 1 || r.Reached.Records[0].Value != "192.0.2.8" || len(r.Steps[2].Asked) != 2 || !slices.Equal(r.Steps[2].Above, []string{"ns1.good.example", "ns2.good.example"}) {
		t.Errorf("%+v", r)
	}
	// No root to be reached: this network lets nothing out.
	r2 := w.root(system.address)
	delete(w.where, r2.Servers[0])
	momenttest.Patiently(100*time.Millisecond, func(wait time.Duration) bool {
		r = w.checkFrom(r2, Request{Name: "www.good.example", Type: "A", Walk: true, Timeout: wait})
		return codes(r) == "noRoot found"
	})
	if codes(r) != "noRoot found" {
		t.Errorf("%s", codes(r))
	}
}

// Zones that lead to more zones, for ever, are left.
func TestAWayWithoutEndIsLeft(t *testing.T) {
	w := newWorld(t)
	var met atomic.Int32
	h := func(out dns.ResponseWriter, q *dns.Msg) {
		m, _ := replying(q)
		name := q.Question[0].Name
		n := int(met.Add(1))
		// Each zone is served by thirteen servers of zones nobody met.
		cut := name[dns.Split(name)[max(len(dns.Split(name))-1-n%4, 0)]:]
		for i := range 13 {
			m.Ns = append(m.Ns, rr(t, cut+" 300 IN NS ns"+string(rune('a'+i))+".x"+string(rune('a'+n%26))+".z"+string(rune('a'+n/26%26))+".example."))
		}
		write(out, q, m)
	}
	w.serve("192.0.2.10", h)
	var r Report
	momenttest.Patiently(200*time.Millisecond, func(wait time.Duration) bool {
		r = w.check(Request{Name: "a.b.c.d.example", Type: "A", Walk: true, Servers: []string{w.where[w.root().Servers[0]].String()}, Timeout: wait})
		return strings.Contains(codes(r), "bounded")
	})
	if r.Sent > maxWalk+4 || !strings.Contains(codes(r), "bounded") {
		t.Errorf("%d questions: %s", r.Sent, codes(r))
	}
}

func TestTheKeysAreFollowed(t *testing.T) {
	w := small(t, true)
	top := w.zones["example."]
	below := func(name string, algorithm uint8, bits int) *zoneFile {
		z := w.zone(name, name+" 300 IN NS ns1."+name, "ns1."+name+" 300 IN A 192.0.2.16", "www."+name+" 300 IN A 192.0.2.9", "*.any."+name+" 300 IN A 192.0.2.98")
		top.records = append(top.records, rr(t, name+" 300 IN NS ns1."+name), rr(t, "ns1."+name+" 300 IN A 192.0.2.16"))
		if algorithm > 0 {
			w.sign(z, algorithm, bits)
			w.digest(top, z)
		}
		return z
	}
	hashed := below("hashed.example.", dns.ED25519, 256)
	hashed.hashed = true
	slow := below("slow.example.", dns.ECDSAP384SHA384, 384)
	slow.hashed, slow.rounds = true, 150
	endless := below("endless.example.", dns.ECDSAP256SHA256, 256)
	endless.hashed, endless.rounds = true, maxHashed+1
	old := below("old.example.", dns.ECDSAP256SHA256, 256)
	old.from, old.until, old.broken = -30*24*time.Hour, -time.Hour, true
	early := below("early.example.", dns.ECDSAP256SHA256, 256)
	early.from, early.broken = time.Hour, true
	soon := below("soon.example.", dns.ECDSAP256SHA256, 256)
	soon.from, soon.until = -30*24*time.Hour, 5*time.Hour
	forged := below("forged.example.", dns.RSASHA256, 2048)
	forged.spoiled, forged.broken = "www.forged.example.", true
	short := below("short.example.", dns.RSASHA256, 1024)
	_ = short
	weak := below("weak.example.", dns.RSASHA1, 1024)
	top.records[len(top.records)-1] = weak.key.ToDS(dns.SHA1)
	// A key the zone above does not know, and a zone that is not signed under one that says it is.
	other := below("other.example.", dns.ECDSAP256SHA256, 256)
	other.records = slices.DeleteFunc(other.records, func(r dns.RR) bool { return r == dns.RR(other.key) })
	w.sign(other, dns.ECDSAP256SHA256, 256)
	other.broken = true
	naked := below("naked.example.", dns.ECDSAP256SHA256, 256)
	naked.key, naked.broken = nil, true
	naked.records = slices.DeleteFunc(naked.records, func(r dns.RR) bool { return r.Header().Rrtype == dns.TypeDNSKEY })
	strange := below("strange.example.", dns.ECDSAP256SHA256, 256)
	top.records[len(top.records)-1].(*dns.DS).Algorithm = 200
	strange.broken = false
	w.holds("192.0.2.16", "hashed.example.", "slow.example.", "endless.example.", "old.example.", "early.example.", "soon.example.", "forged.example.", "short.example.", "weak.example.", "other.example.", "naked.example.", "strange.example.")

	through, stripped, blind := w.resolver(false, false), w.resolver(true, false), w.resolver(false, true)
	for _, c := range []struct{ name, typ, state, want string }{
		{"www.good.example", "A", Secure, "secure"},
		{"www.good.example", "MX", Secure, "secure"},
		{"nobody.good.example", "A", Secure, "secure"},
		{"er.good.example", "A", Secure, "secure"},
		{"a.b.wild.good.example", "A", Secure, "secure"},
		{"a.wild.good.example", "MX", Secure, "secure"},
		{"alias.good.example", "A", Secure, "secure"},
		{"good.example", "DS", Secure, "secure"},
		{"good.example", "DNSKEY", Secure, "secure"},
		{".", "SOA", Secure, "secure"},
		{"www.hashed.example", "A", Secure, "secure"},
		{"nobody.at.hashed.example", "A", Secure, "secure"},
		{"www.hashed.example", "TXT", Secure, "secure"},
		{"x.any.hashed.example", "A", Secure, "secure"},
		{"nobody.slow.example", "A", Secure, "rounds secure"},
		{"nobody.endless.example", "A", Unknown, "rounds tooMuch"},
		{"www.plain.example", "A", Insecure, "insecure"},
		{"away.good.example", "A", Insecure, "insecure"},
		{"www.old.example", "A", Broken, "expired"},
		{"www.early.example", "A", Broken, "early"},
		{"www.soon.example", "A", Secure, "soon secure"},
		{"www.forged.example", "A", Broken, "forged"},
		{"www.short.example", "A", Secure, "shortKey secure"},
		{"www.weak.example", "A", Secure, "weakAlgorithm weakDigest secure"},
		{"www.other.example", "A", Broken, "noKey"},
		{"www.naked.example", "A", Broken, "unsigned"},
		{"www.strange.example", "A", Unknown, "untold"},
	} {
		only := func(r Report) string {
			return strings.Join(slices.DeleteFunc(strings.Fields(codes(r)), func(s string) bool {
				return slices.Contains([]string{"found", "noData", "noName", "servfailSeen", "reason", "bare", "checks", "unchecked", "believes"}, s)
			}), " ")
		}
		for how, s := range map[string]*heard{"through": through, "directly": stripped, "blind": blind} {
			r := w.check(Request{Name: c.name, Type: c.typ, Secure: true, Servers: []string{s.address}})
			if r.Trust.State != c.state || only(r) != c.want {
				t.Errorf("%s, %s %s: %s %s, not %s %s\n%+v", how, c.name, c.typ, r.Trust.State, only(r), c.state, c.want, r.Trust)
			}
			if bare := strings.Contains(codes(r), "bare"); bare != (how == "directly") {
				t.Errorf("%s, %s: %s", how, c.name, codes(r))
			}
			wants := map[string]string{Secure: "checks", Broken: "checks"}[c.state]
			if how == "blind" && wants != "" {
				wants = map[string]string{Secure: "unchecked", Broken: "believes"}[c.state]
			}
			if wants != "" && !strings.Contains(" "+codes(r)+" ", " "+wants+" ") {
				t.Errorf("%s, %s: %s, without %s", how, c.name, codes(r), wants)
			}
		}
	}
	// The chain is told link by link.
	r := w.check(Request{Name: "www.good.example", Type: "A", Secure: true, Servers: []string{through.address}})
	var links []string
	for _, l := range r.Trust.Links {
		links = append(links, l.Zone+l.State)
		if len(l.Digests) != 1 || !l.Digests[0].Match || len(l.Keys) != 1 || !l.Keys[0].Trusted || !l.Keys[0].Entry || l.Keys[0].Bits != 256 || l.Signature == nil || l.Signature.Tag != l.Keys[0].Tag || l.Signature.Until.Before(w.now) {
			t.Errorf("%+v", l)
		}
	}
	if !slices.Equal(links, []string{".secure", "example.secure", "good.example.secure"}) || len(r.Trust.Seals) != 1 || r.Trust.Seals[0].Zone != "good.example." {
		t.Errorf("%v %+v", links, r.Trust.Seals)
	}
	if a := w.check(Request{Name: "www.old.example", Type: "A", Servers: []string{through.address}}); codes(a) != "servfail reason" || !slices.Equal(a.Answers[0].Reasons, []string{"Signature Expired: too� old"}) {
		t.Errorf("%s: %+v", codes(a), a)
	}
	// A root with other keys than those known here is not the one everybody has.
	root := w.root(through.address)
	root.Keys = Internet.Keys
	if r := w.checkFrom(root, Request{Name: "www.good.example", Type: "A", Secure: true}); r.Trust.State != Broken || !strings.Contains(codes(r), "otherRoot") {
		t.Errorf("%s: %+v", codes(r), r.Trust)
	}
}

// A zone that leaves those that are not signed out of its proofs says nothing of them.
func TestWhatAZoneLeavesOut(t *testing.T) {
	w := newWorld(t)
	root := w.sign(w.zone(".", "example. 300 IN NS ns1.example.", "ns1.example. 300 IN A 192.0.2.11"), dns.ECDSAP256SHA256, 256)
	top := w.sign(w.zone("example.", "example. 300 IN NS ns1.example.", "ns1.example. 300 IN A 192.0.2.11", "plain.example. 300 IN NS ns1.example.", "www.example. 300 IN A 192.0.2.1"), dns.ECDSAP256SHA256, 256)
	top.hashed, top.optOut = true, true
	w.zone("plain.example.", "www.plain.example. 300 IN A 192.0.2.8")
	w.digest(root, top)
	s := w.resolver(false, false)
	for name, want := range map[string]string{"www.plain.example": "insecure found", "nobody.example": "noName optOut", "www.example": "found secure checks"} {
		r := w.check(Request{Name: name, Type: "A", Secure: true, Servers: []string{s.address}})
		if codes(r) != want {
			t.Errorf("%s: %s, not %s: %+v", name, codes(r), want, r.Trust)
		}
	}
}

func TestWhatAServerGivesToWhoeverAsks(t *testing.T) {
	w := small(t, false)
	open := w.resolver(true, true)
	closed := w.where[w.root().Servers[0].Next().Next()].String()
	w.zone("example.com.", "example.com. 300 IN A 192.0.2.200")

	r := w.check(Request{Name: "www.good.example", Type: "A", Servers: []string{open.address, closed}, Examine: true})
	if codes(r) != "found same tcp resolves tcp ownOnly" || r.Exams[0].Public || !r.Exams[0].EDNS || r.Exams[0].Size != datagram || r.Exams[0].Transfer != "" {
		t.Errorf("%s: %+v", codes(r), r.Exams)
	}
	give := 0 // records; none refuses, and -1 is without end
	old := w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {
		if q.Question[0].Qtype == dns.TypeAXFR {
			m := new(dns.Msg)
			m.SetReply(q)
			if give == 0 {
				m.Rcode = dns.RcodeRefused
				_ = out.WriteMsg(m)
				return
			}
			soa := rr(t, "good.example. 300 IN SOA ns1.good.example. root.good.example. 7 1 1 1 60")
			m.Answer = []dns.RR{soa}
			for i := 0; i < give || give < 0; i++ {
				if m.Answer = append(m.Answer, rr(t, "x.good.example. 300 IN A 192.0.2.1")); len(m.Answer) == 500 {
					if out.WriteMsg(m) != nil {
						return
					}
					m.Answer = nil
				}
			}
			m.Answer = append(m.Answer, soa)
			_ = out.WriteMsg(m)
			return
		}
		if overTCP(out) {
			out.Close()
			return
		}
		m := new(dns.Msg)
		m.SetReply(q)
		w.answer(m, []string{"good.example."}, q.Question[0], false)
		_ = out.WriteMsg(m)
	})
	for n, want := range map[int]string{0: "noTCP noEDNS found ownOnly noTransfer", 1200: "noTCP transfer noEDNS found ownOnly", -1: "noTCP transferMore noEDNS found ownOnly"} {
		give = n
		r := w.check(Request{Name: "www.good.example", Type: "A", Servers: []string{old.address}, Examine: true, Zone: "good.example"})
		e := r.Exams[0]
		if codes(r) != want || n > 0 && e.Records != n+1 || n < 0 && (e.Records < MaxTransfer || e.Records > MaxTransfer+500 || !e.More) {
			t.Errorf("%d: %s, not %s: %+v", n, codes(r), want, e)
		}
	}
}

// Whoever is given a report while a check goes on keeps it as it was.
func TestAReportGivenOutIsNotWrittenAgain(t *testing.T) {
	w := small(t, true)
	s := w.resolver(false, false)
	var given []Report
	var were []string
	if _, err := w.root(s.address).Check(context.Background(), Request{Name: "www.good.example", Type: AllTypes, Compare: true, Walk: true, Secure: true, Examine: true, Zone: "good.example"}, func(r Report) {
		b, _ := json.Marshal(r)
		given, were = append(given, r), append(were, string(b))
	}); err != nil {
		t.Fatal(err)
	}
	if len(given) < 15 {
		t.Errorf("told %d times", len(given))
	}
	for i, r := range given {
		if b, _ := json.Marshal(r); string(b) != were[i] {
			t.Errorf("the report %d was written again:\n%s\n%s", i, were[i], b)
		}
	}
}

// Every code this package gives is one its window has words for: the list is what is read
// there as well.
func TestTheCodesAreLiterals(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	literal, any := regexp.MustCompile(`f\.say\((?:Good|Note|Warn|Bad|grade), "`), regexp.MustCompile(`f\.say\(`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if a, l := len(any.FindAll(b, -1)), len(literal.FindAll(b, -1)); a != l && !strings.HasSuffix(f, "_test.go") {
			t.Errorf("%s: %d of %d findings are given by a literal code", f, l, a)
		}
	}
}
