//go:build !js

package dnscheck

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"SnmpLens/pkg/moment/momenttest"
	"SnmpLens/pkg/testport"
)

func rr(t *testing.T, s string) dns.RR {
	t.Helper()
	r, err := dns.NewRR(s)
	if err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return r
}

func TestEveryRecordTypeIsAskedAndRead(t *testing.T) {
	w := newWorld(t)
	want := map[string]string{
		"A": "192.0.2.7", "AAAA": "2001:db8::7", "CNAME": "web.example.", "MX": "10 mail.example.", "NS": "ns1.example.",
		"TXT": `"v=spf1 ip4:192.0.2.0/24 " "-all\027[31m \"caf\195\169\""`, "SOA": "ns1.example. root.example. 7 1 2 3 4", "SRV": "1 2 5060 sip.example.",
		"PTR": "core.example.", "CAA": `0 issue "ca.example"`, "HTTPS": `1 . alpn="h2,h3"`, "SVCB": `1 www.example. port="8053"`,
		"DS": "4711 13 2 " + strings.Repeat("AB", 32), "DNSKEY": "257 3 13 " + strings.Repeat("QUFB", 21) + "QQ==",
		"TLSA": "3 1 1 " + strings.Repeat("ab", 32), "SSHFP": "4 2 " + strings.Repeat("AB", 32), "NAPTR": `10 20 "u" "E2U+sip" "!^.*$!sip:info@example!" .`,
	}
	s := w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {
		if q.IsEdns0() == nil || !q.RecursionDesired || !q.AuthenticatedData {
			t.Error("the question carries no EDNS, wants no recursion, or does not ask whether it was checked")
		}
		m, _ := replying(q)
		typ := dns.TypeToString[q.Question[0].Qtype]
		m.Answer = []dns.RR{rr(t, "www.example. 300 IN "+typ+" "+want[typ])}
		write(out, q, m)
	})
	for _, typ := range Types() {
		want := want[typ]
		switch typ {
		case "TXT":
			want = "v=spf1 ip4:192.0.2.0/24 -all�[31m \"café\""
		case "DNSKEY":
			want += " (11318)"
		}
		r := w.check(Request{Name: "www.example", Type: typ, Servers: []string{s.address}})
		a := r.Main(typ)
		if a == nil || a.Code != "NOERROR" || len(a.Records) != 1 || a.Over != OverUDP || a.Took <= 0 || a.Server != s.address || a.Address != s.address || r.Asked != "www.example." || r.Sent != 1 {
			t.Errorf("%s: %+v", typ, r)
			continue
		}
		got := a.Records[0]
		if !strings.EqualFold(got.Value, want) || got.TTL != 300 || got.Name != "www.example." || got.Type != typ {
			t.Errorf("%s: %+v, not %q", typ, got, want)
		}
	}
	r := w.check(Request{Name: "www.example", Type: AllTypes, Servers: []string{s.address}})
	if len(r.Answers) != len(usual) || r.Sent != len(usual) || !slices.Equal(r.Types, usual) || codes(r) != "found" {
		t.Errorf("all of them: %+v", r)
	}
}

func TestWhatIsAskedForAName(t *testing.T) {
	for _, c := range []struct{ name, typ, asked, askedType string }{
		{"example.com", "a", "example.com.", "A"},
		{" example.com. ", "MX", "example.com.", "MX"},
		{"_sip._tcp.example.com", "SRV", "_sip._tcp.example.com.", "SRV"},
		{"Bücher.example", "A", "xn--bcher-kva.example.", "A"},
		{".", "NS", ".", "NS"},
		{"192.0.2.10", "A", "10.2.0.192.in-addr.arpa.", "PTR"},
		{"192.0.2.10", AllTypes, "10.2.0.192.in-addr.arpa.", "PTR"},
		{"[2001:db8::1]", "TXT", "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa.", "PTR"},
		{"fe80::1%eth0", "A", "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.e.f.ip6.arpa.", "PTR"},
	} {
		q := Request{Name: c.name, Type: c.typ}
		if name, types, err := q.question(); err != nil || name != c.asked || !slices.Equal(types, []string{c.askedType}) {
			t.Errorf("%q %s: %s %v (%v)", c.name, c.typ, name, types, err)
		}
	}
	for _, c := range [][2]string{{"", "A"}, {"a..b", "A"}, {strings.Repeat("a", 64) + ".example", "A"}, {strings.Repeat("abc.", 70), "A"}, {"two words.example", "A"}, {"example.com", "AXFR"}, {"example.com", ""}} {
		q := Request{Name: c[0], Type: c[1]}
		if name, _, err := q.question(); err == nil {
			t.Errorf("%q %s was asked as %s", c[0], c[1], name)
		}
	}
	if got := readable("xn--bcher-kva.example."); got != "bücher.example" {
		t.Errorf("read as %q", got)
	}
}

func TestHowAServerIsWritten(t *testing.T) {
	for text, want := range map[string]Server{
		"1.1.1.1":                       {OverUDP, "1.1.1.1", 53, ""},
		"10.0.0.53:5353":                {OverUDP, "10.0.0.53", 5353, ""},
		"2001:db8::53":                  {OverUDP, "2001:db8::53", 53, ""},
		"[2001:db8::53]:54":             {OverUDP, "2001:db8::53", 54, ""},
		"tcp://dns.example":             {OverTCP, "dns.example", 53, ""},
		"tls://1.1.1.1":                 {OverTLS, "1.1.1.1", 853, ""},
		"TLS://[2001:db8::53]":          {OverTLS, "2001:db8::53", 853, ""},
		"tls://dns.example:8853/":       {OverTLS, "dns.example", 8853, ""},
		"https://dns.example":           {OverHTTPS, "dns.example", 443, "/dns-query"},
		"https://dns.example/q{?dns}":   {OverHTTPS, "dns.example", 443, "/q"},
		"https://[2001:db8::53]:8443/q": {OverHTTPS, "2001:db8::53", 8443, "/q"},
	} {
		got, err := ParseServer(text)
		if err != nil || got != want {
			t.Errorf("%s: %+v (%v)", text, got, err)
		}
		if again, err := ParseServer(got.String()); err != nil || again != got {
			t.Errorf("%s, written %s, reads %+v (%v)", text, got, again, err)
		}
	}
	for _, text := range []string{"", "ftp://x", "-h", "a b", "https://user:pw@dns.example", "https://dns.example/#x", "tls://", "1.1.1.1/24"} {
		if got, err := ParseServer(text); err == nil {
			t.Errorf("%q: %+v", text, got)
		}
	}
	// What is refused is said, and on a server written down: never with a password in it.
	for _, text := range []string{"https://user:secret@dns.example/q", "https://user:secret@dns .example", "https://user:sec%ret@dns.example", "tls://user:secret@dns.example", "user:secret@dns.example"} {
		if _, err := ParseServer(text); err == nil || strings.Contains(err.Error(), "sec") {
			t.Errorf("%q: %v", text, err)
		}
	}
	if got := SplitServers(" 1.1.1.1, 9.9.9.9;\n tls://dns.example "); !slices.Equal(got, []string{"1.1.1.1", "9.9.9.9", "tls://dns.example"}) {
		t.Errorf("%q", got)
	}
}

// A name that does not exist is an answer: the server was heard, and says so.
func TestANameThatDoesNotExistIsAnAnswer(t *testing.T) {
	w := newWorld(t)
	w.zone("example.", "www.example. 300 IN A 192.0.2.1")
	s := w.holds("", "example.")
	r := w.check(Request{Name: "nobody.example", Type: AllTypes, Servers: []string{s.address}})
	if a := r.Main("A"); a.Code != "NXDOMAIN" || !a.Authoritative || len(a.Records) != 0 || len(a.Authority) != 1 || a.Authority[0].Type != "SOA" || codes(r) != "noName" {
		t.Errorf("%+v", r)
	}
	if r := w.check(Request{Name: "www.example", Type: "MX", Servers: []string{s.address}}); codes(r) != "noData" {
		t.Errorf("%+v", r)
	}
	if r := w.check(Request{Name: "www.elsewhere", Type: "MX", Servers: []string{s.address}}); codes(r) != "refused" || r.Findings[0].Grade != Bad {
		t.Errorf("%+v", r)
	}
}

func TestACutAnswerIsAskedAgainOverTCP(t *testing.T) {
	w := newWorld(t)
	tcp := true
	s := w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {
		m, _ := replying(q)
		m.Answer = []dns.RR{rr(t, "many.example. 300 IN A 192.0.2.1")}
		if m.Truncated = !overTCP(out); overTCP(out) {
			if !tcp {
				out.Close()
				return
			}
			m.Answer = append(m.Answer, rr(t, "many.example. 300 IN A 192.0.2.2"))
		}
		_ = out.WriteMsg(m)
	})
	q := Request{Name: "many.example", Type: "A", Servers: []string{s.address}}
	if r := w.check(q); r.Main("A").Over != OverTCP || r.Main("A").Cut || len(r.Main("A").Records) != 2 || r.Sent != 2 || codes(r) != "found" {
		t.Errorf("%+v", r)
	}
	tcp = false
	if r := w.check(q); r.Main("A").Over != OverUDP || !r.Main("A").Cut || len(r.Main("A").Records) != 1 || codes(r) != "cut found" {
		t.Errorf("TCP refused: %+v", r)
	}
}

func TestAServerWithoutEDNSIsAskedWithoutIt(t *testing.T) {
	w := newWorld(t)
	s := w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(q)
		m.Answer = []dns.RR{rr(t, "old.example. 300 IN A 192.0.2.1")}
		if q.IsEdns0() != nil {
			m = &dns.Msg{MsgHdr: dns.MsgHdr{Id: q.Id, Response: true, Rcode: dns.RcodeFormatError}}
		}
		_ = out.WriteMsg(m)
	})
	if r := w.check(Request{Name: "old.example", Type: "A", Servers: []string{s.address}}); codes(r) != "found" {
		t.Errorf("%+v", r)
	}
}

// Whatever does not answer the question asked is passed over: another ID, a question of its
// own, another name.
func TestAForgedAnswerIsPassedOver(t *testing.T) {
	w := newWorld(t)
	s := w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {
		for i := range 5 {
			m, _ := replying(q)
			m.Answer = []dns.RR{rr(t, "www.example. 300 IN A 203.0.113.66")}
			switch i {
			case 0:
				m.Id++
			case 1:
				m.Response = false
			case 2:
				m.Question[0].Name = "other.example."
			case 3:
				_, _ = out.Write([]byte("nothing"))
				continue
			case 4:
				m.Answer = []dns.RR{rr(t, "www.example. 300 IN A 192.0.2.1")}
			}
			_ = out.WriteMsg(m)
		}
	})
	if r := w.check(Request{Name: "www.example", Type: "A", Servers: []string{s.address}}); r.Main("A") == nil || len(r.Main("A").Records) != 1 || r.Main("A").Records[0].Value != "192.0.2.1" {
		t.Errorf("%+v", r)
	}
}

func TestAServerThatDoesNotAnswerIsGivenUp(t *testing.T) {
	w := newWorld(t)
	silent := w.serve("", func(dns.ResponseWriter, *dns.Msg) {})
	q := Request{Name: "www.example", Type: AllTypes, Servers: []string{silent.address}, Timeout: 60 * time.Millisecond}
	if r := w.check(q); codes(r) != "silent" || r.Findings[0].Grade != Bad || len(r.Answers) != 1 || silent.asked.Load() != 2 {
		t.Errorf("asked %d times: %+v", silent.asked.Load(), r)
	}
	// The next of the system's servers is asked, and the answer names it.
	w.zone("example.", "www.example. 300 IN A 192.0.2.1")
	other := w.holds("", "example.")
	q.Servers, q.Type = nil, "A"
	var r Report
	momenttest.Patiently(q.Timeout, func(wait time.Duration) bool {
		q.Timeout = wait
		r = w.check(q, silent.address, other.address)
		return codes(r) == "silent found"
	})
	if r.Main("A").Server != other.address || codes(r) != "silent found" || r.Findings[0].Grade != Warn {
		t.Errorf("%+v", r)
	}
	_, err := w.root().Check(context.Background(), q, nil)
	if !errors.Is(err, ErrNoServer) {
		t.Errorf("no server: %v", err)
	}

	// Stopped, it ends at once, with no error and saying that it is not whole.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	start := time.Now()
	r, err = w.root().Check(ctx, Request{Name: "www.example", Type: "A", Servers: []string{silent.address}, Timeout: 10 * time.Second}, nil)
	if err != nil || r.Done || time.Since(start) > 9*time.Second {
		t.Errorf("stopped after %s with %+v (%v)", time.Since(start), r, err)
	}
}

func TestWhyNothingCame(t *testing.T) {
	w := newWorld(t)
	gone := testport.Closed(t, "udp")
	dropping := w.serve("", func(out dns.ResponseWriter, _ *dns.Msg) { out.Close() })
	odd := w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {
		m, _ := replying(q)
		b, _ := m.Pack()
		binary.BigEndian.PutUint16(b[6:], 40) // forty records, and none there
		_, _ = out.Write(b)
	})
	for server, want := range map[string]string{gone: "closed", "tcp://" + gone: "closed", "tcp://" + dropping.address: "dropped", odd.address: "unreadable",
		"tls://" + gone: "closed", "nowhere.invalid": "noAddress"} {
		if r := w.check(Request{Name: "www.example", Type: "A", Servers: []string{server}}); codes(r) != want {
			t.Errorf("%s: %s, not %s: %+v", server, codes(r), want, r.Answers)
		}
	}
	plain := w.serve("", func(out dns.ResponseWriter, q *dns.Msg) {})
	if r := w.check(Request{Name: "www.example", Type: "A", Servers: []string{"tls://" + plain.address}, Timeout: 200 * time.Millisecond}); codes(r) != "noTLS" {
		t.Errorf("no TLS there: %s", codes(r))
	}
}

// Go hands its resolver's Dial the servers it read: what this relies on.
func TestTheSystemsServersAreReadWithoutAskingThem(t *testing.T) {
	list := systemServers(context.Background())
	for _, s := range list {
		if _, err := netip.ParseAddrPort(s); err != nil {
			t.Errorf("%q is not a server's address", s)
		}
	}
	if len(list) == 0 {
		t.Error("no server was read: Go falls back to this machine when none is set")
	}
}

// authority signs certificates for the tests.
type authority struct {
	t    *testing.T
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
}

func newAuthority(t *testing.T) *authority {
	a := &authority{t: t, pool: x509.NewCertPool()}
	c := a.sign("An authority", nil, time.Hour)
	a.cert, a.key = c.Leaf, c.PrivateKey.(*ecdsa.PrivateKey)
	a.pool.AddCert(a.cert)
	return a
}

func (a *authority) sign(name string, at net.IP, last time.Duration) tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		a.t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(last)}
	above, with := a.cert, a.key
	if above == nil {
		above, with, c.IsCA, c.BasicConstraintsValid, c.KeyUsage = c, key, true, true, x509.KeyUsageCertSign
	}
	if at != nil {
		c.IPAddresses = []net.IP{at}
	}
	b, err := x509.CreateCertificate(rand.Reader, c, above, &key.PublicKey, with)
	if err != nil {
		a.t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(b)
	return tls.Certificate{Certificate: [][]byte{b}, PrivateKey: key, Leaf: leaf}
}

func TestAnAnswerOverTLSAndHTTPS(t *testing.T) {
	w := newWorld(t)
	w.zone("example.", "www.example. 300 IN A 192.0.2.1", "www.example. 300 IN MX 5 mail.example.")
	here := net.IPv4(127, 0, 0, 1)
	good, other := newAuthority(t), newAuthority(t)
	var connections atomic.Int32
	over := func(c tls.Certificate) string {
		l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{c}, NextProtos: []string{"dot"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				connections.Add(1)
				go func() {
					defer conn.Close()
					for {
						b, err := receive(conn, OverTLS)
						q := new(dns.Msg)
						if err != nil || q.Unpack(b) != nil {
							return
						}
						m, signed := replying(q)
						w.mu.Lock()
						w.answer(m, []string{"example."}, q.Question[0], signed)
						w.mu.Unlock()
						b, _ = m.Pack()
						_, _ = conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...))
					}
				}()
			}
		}()
		return "tls://" + l.Addr().String()
	}
	page := func(c tls.Certificate, h http.HandlerFunc) string {
		s := httptest.NewUnstartedServer(h)
		s.TLS = &tls.Config{Certificates: []tls.Certificate{c}}
		s.EnableHTTP2 = true
		s.Config.ErrorLog = log.New(io.Discard, "", 0)
		s.StartTLS()
		t.Cleanup(s.Close)
		return s.URL
	}
	answers := func(out http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		q := new(dns.Msg)
		if r.Method != http.MethodPost || r.URL.Path != "/dns-query" || r.Header.Get("Content-Type") != "application/dns-message" || r.UserAgent() != "" || q.Unpack(b) != nil || q.Id != 0 {
			t.Errorf("asked by %s %s %v", r.Method, r.URL, r.Header)
			return
		}
		m, signed := replying(q)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.answer(m, []string{"example."}, q.Question[0], signed)
		b, _ = m.Pack()
		out.Header().Set("Content-Type", "application/dns-message")
		_, _ = out.Write(b)
	}
	root := w.root()
	root.signed = good.pool
	for _, c := range []struct {
		server, want, http string
	}{
		{over(good.sign("ours", here, time.Hour)), "found", ""},
		{over(other.sign("theirs", here, time.Hour)), "certAuthority found", ""},
		{over(good.sign("elsewhere", net.IPv4(192, 0, 2, 1), time.Hour)), "certName found", ""},
		{over(good.sign("old", here, -time.Hour)), "certExpired found", ""},
		{page(good.sign("ours", here, time.Hour), answers), "found", "HTTP/2"},
		{page(other.sign("theirs", here, time.Hour), answers), "certAuthority found", "HTTP/2"},
		{page(good.sign("ours", here, time.Hour), http.NotFound), "noPage", "HTTP/2"},
		{page(good.sign("ours", here, time.Hour), func(out http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(out, "<html>") }), "noPage", "HTTP/2"},
		{page(good.sign("ours", here, time.Hour), func(out http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/dns-query" {
				http.Redirect(out, r, "/elsewhere", http.StatusFound)
				return
			}
			t.Error("a redirection was followed")
		}), "noPage", "HTTP/2"},
	} {
		r := w.checkFrom(root, Request{Name: "www.example", Type: AllTypes, Servers: []string{c.server}})
		if codes(r) != c.want || len(r.Secured) != 1 {
			t.Errorf("%s: %s, not %s: %+v", c.server, codes(r), c.want, r)
			continue
		}
		s := r.Secured[0]
		if s.Took <= 0 || s.Version != "TLS 1.3" || s.HTTP != c.http || s.Certificate == nil || !strings.HasPrefix(s.Certificate.Subject, "CN=") || s.Certificate.Issuer != "CN=An authority" || (s.Refused != "") != strings.HasPrefix(c.want, "cert") {
			t.Errorf("%s: %+v %+v", c.server, s, s.Certificate)
		}
	}
	if n := connections.Load(); n != 4+3 { // one each, and one more where the first was refused
		t.Errorf("%d connections", n)
	}
}
