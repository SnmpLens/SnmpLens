//go:build !js

package dnscheck

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func FuzzParseServer(f *testing.F) {
	for _, s := range []string{"1.1.1.1", "tls://dns.example:8853/", "https://[2001:db8::53]:8443/q{?dns}", "[fe80::1%eth0]:53", "tcp://a:0"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := ParseServer(s)
		if err != nil {
			return
		}
		if again, err := ParseServer(got.String()); err != nil || again != got {
			t.Errorf("%q is %+v, written %q and read %+v (%v)", s, got, got.String(), again, err)
		}
	})
}

// Whatever a server sends is read, shown and judged without a panic, and what is shown of it
// stays on its line.
func FuzzAnAnswer(f *testing.F) {
	now := time.Unix(1_800_000_000, 0)
	var keys []*dns.DNSKEY
	for _, hashed := range []bool{false, true} {
		w := &world{t: new(testing.T), zones: map[string]*zoneFile{}, now: now}
		z := w.sign(w.zone("example.", "example. 60 IN NS ns1.example.", "ns1.example. 60 IN A 192.0.2.1", "www.example. 60 IN CNAME ns1.example.",
			"*.any.example. 60 IN TXT \"a\\007b\" \"c\"", "sub.example. 60 IN NS ns1.sub.example.", "ns1.sub.example. 60 IN AAAA 2001:db8::1", "example. 60 IN MX 5 xn--bcher-kva.example.",
			"old.example. 60 IN DNAME example.", "example. 60 IN HTTPS 1 . alpn=h2 ipv4hint=192.0.2.1", "example. 60 IN TYPE4242 \\# 3 010203"), dns.ED25519, 256)
		z.hashed, keys = hashed, append(keys, z.key)
		for _, q := range []struct {
			name string
			typ  uint16
		}{{"example.", dns.TypeMX}, {"www.example.", dns.TypeA}, {"nobody.example.", dns.TypeA}, {"x.any.example.", dns.TypeTXT}, {"www.sub.example.", dns.TypeA}, {"sub.example.", dns.TypeDS},
			{"example.", dns.TypeDNSKEY}, {"example.", dns.TypeHTTPS}, {"example.", 4242}, {"example.", dns.TypeAAAA}} {
			m := new(dns.Msg)
			m.SetQuestion(q.name, q.typ)
			m.SetEdns0(datagram, true)
			m.IsEdns0().Option = append(m.IsEdns0().Option, &dns.EDNS0_EDE{InfoCode: 7, ExtraText: "x"})
			w.answer(m, []string{"example."}, m.Question[0], true)
			b, err := m.Pack()
			if err != nil {
				f.Fatal(err)
			}
			f.Add(b, q.name, q.typ)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte, name string, typ uint16) {
		if _, ok := dns.IsDomainName(name); !ok {
			return
		}
		name = dns.Fqdn(name)
		m := new(dns.Msg)
		if m.Unpack(b) != nil {
			return
		}
		shown := append(records(m.Answer), records(m.Ns)...)
		for _, r := range shown {
			if s := r.Name + r.Value + r.Unicode; strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f || r == 0x202e }) || len(r.Value) > maxValue+4 {
				t.Errorf("%+v", r)
			}
		}
		for _, s := range reasons(m) {
			if strings.ContainsAny(s, "\n\r\x1b") {
				t.Errorf("%q", s)
			}
		}
		q := asking{name: name, typ: typ}
		_, _, _, _ = says(m, name, typ), result(m, q, "example."), knows(m, q, "example."), addressesIn(m.Extra, "")
		h := &chain{now: now, tries: maxTries, trust: &Trust{}, say: func() {}, cuts: map[string]string{".": Secure, "example.": Secure},
			keys: map[string][]*dns.DNSKEY{".": keys, "example.": keys}, ask: func(context.Context, string, uint16) *dns.Msg { return m }}
		h.prove(context.Background(), name, typ, 0)
		// Without the signatures, which nothing that was changed would pass.
		var one []*dns.NSEC
		var three []*dns.NSEC3
		for _, rr := range slices.Concat(m.Answer, m.Ns, m.Extra) {
			switch r := rr.(type) {
			case *dns.NSEC:
				one = append(one, r)
			case *dns.NSEC3:
				if r.Iterations < 5 {
					three = append(three, r)
				}
			case *dns.DNSKEY:
				describeKey(r)
			}
		}
		nsec(one, name, typ)
		if len(three) > 0 {
			newHashed(three).deny(name, typ, "example.")
		}
		_ = dns.IsSubDomain("example.", name) && h.wild(m, name, 1, "example.")
	})
}

// The order of names is one: nothing else holds the proofs together.
func FuzzTheOrderOfNames(f *testing.F) {
	f.Add("a.example.", "Z.a.example.", `\001.z.example.`)
	f.Add("yljkjljk.a.example.", "*.z.example.", `\200.z.example.`)
	f.Fuzz(func(t *testing.T, a, b, c string) {
		for _, n := range []string{a, b, c} {
			if _, ok := dns.IsDomainName(n); !ok {
				return
			}
		}
		if x, y := compareNames(a, b), compareNames(b, a); (x < 0) != (y > 0) || (x == 0) != (y == 0) {
			t.Errorf("%q %q: %d %d", a, b, x, y)
		}
		if compareNames(a, b) < 0 && compareNames(b, c) < 0 && compareNames(a, c) >= 0 {
			t.Errorf("%q < %q < %q", a, b, c)
		}
	})
}

// The order RFC 4034 gives as its example (6.1).
func TestNamesAreInTheOrderOfAZone(t *testing.T) {
	want := []string{"example.", "a.example.", "yljkjljk.a.example.", "Z.a.example.", "zABC.a.EXAMPLE.", "z.example.", `\001.z.example.`, "*.z.example.", `\200.z.example.`}
	got := slices.Clone(want)
	slices.Reverse(got)
	if slices.SortFunc(got, compareNames); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
