//go:build !js

package network

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// dnsServer answers over UDP and TCP on one port of loopback: answer is given
// the question, the transport and whether EDNS came with it, and returns the
// messages to send back, none to stay silent.
type dnsServer struct {
	address string
	asked   atomic.Int32
}

func serveDNS(t *testing.T, answer func(q dnsmessage.Message, transport string, edns bool) []dnsmessage.Message) *dnsServer {
	t.Helper()
	s := &dnsServer{}
	var (
		pc  net.PacketConn
		l   net.Listener
		err error
	)
	// The port UDP was given may be taken for TCP: another is asked for.
	for range 20 {
		if pc, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		if l, err = net.Listen("tcp", pc.LocalAddr().String()); err == nil {
			break
		}
		pc.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	s.address = pc.LocalAddr().String()
	t.Cleanup(func() { pc.Close(); l.Close() })
	reply := func(msg []byte, transport string) [][]byte {
		s.asked.Add(1)
		var q dnsmessage.Message
		if err := q.Unpack(msg); err != nil {
			t.Errorf("a question the server cannot read: %v", err)
			return nil
		}
		edns := slices.ContainsFunc(q.Additionals, func(r dnsmessage.Resource) bool { return r.Header.Type == dnsmessage.TypeOPT })
		var out [][]byte
		for _, m := range answer(q, transport, edns) {
			b, err := m.Pack()
			if err != nil {
				t.Errorf("packing an answer: %v", err)
				continue
			}
			out = append(out, b)
		}
		return out
	}
	go func() {
		buf := make([]byte, 65535)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			for _, b := range reply(buf[:n], "udp") {
				pc.WriteTo(b, from)
			}
		}
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			var size [2]byte
			if _, err := io.ReadFull(c, size[:]); err == nil {
				msg := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(c, msg); err == nil {
					for _, b := range reply(msg, "tcp") {
						c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...))
					}
				}
			}
			c.Close()
		}
	}()
	return s
}

func answered(q dnsmessage.Message, records ...dnsmessage.ResourceBody) dnsmessage.Message {
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: q.ID, Response: true}, Questions: q.Questions}
	for _, r := range records {
		typ := q.Questions[0].Type
		if _, ok := r.(*dnsmessage.CNAMEResource); ok {
			typ = dnsmessage.TypeCNAME
		}
		m.Answers = append(m.Answers, dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: q.Questions[0].Name, Type: typ, Class: dnsmessage.ClassINET, TTL: 300}, Body: r,
		})
	}
	return m
}

func ask(t *testing.T, q DNSQuery) (DNSAnswer, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return LookupDNS(ctx, q)
}

func TestEveryRecordTypeIsAskedAndRead(t *testing.T) {
	name := dnsmessage.MustNewName
	bodies := map[dnsmessage.Type][]dnsmessage.ResourceBody{
		dnsmessage.TypeA:     {&dnsmessage.CNAMEResource{CNAME: name("web.example.")}, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 7}}},
		dnsmessage.TypeAAAA:  {&dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("2001:db8::7").As16()}},
		dnsmessage.TypeCNAME: {&dnsmessage.CNAMEResource{CNAME: name("web.example.")}},
		dnsmessage.TypeMX:    {&dnsmessage.MXResource{Pref: 10, MX: name("mail.example.")}},
		dnsmessage.TypeNS:    {&dnsmessage.NSResource{NS: name("ns1.example.")}},
		dnsmessage.TypeTXT:   {&dnsmessage.TXTResource{TXT: []string{"v=spf1 ip4:192.0.2.0/24 ", "-all\x1b[31m"}}},
		dnsmessage.TypeSOA:   {&dnsmessage.SOAResource{NS: name("ns1.example."), MBox: name("root.example."), Serial: 7, Refresh: 1, Retry: 2, Expire: 3, MinTTL: 4}},
		dnsmessage.TypeSRV:   {&dnsmessage.SRVResource{Priority: 1, Weight: 2, Port: 5060, Target: name("sip.example.")}},
		dnsmessage.TypePTR:   {&dnsmessage.PTRResource{PTR: name("core.example.")}},
	}
	s := serveDNS(t, func(q dnsmessage.Message, _ string, edns bool) []dnsmessage.Message {
		if !edns || !q.RecursionDesired {
			t.Error("the question carries no EDNS, or wants no recursion")
		}
		return []dnsmessage.Message{answered(q, bodies[q.Questions[0].Type]...)}
	})
	want := map[string][]string{
		"A": {"web.example.", "192.0.2.7"}, "AAAA": {"2001:db8::7"}, "CNAME": {"web.example."}, "MX": {"10 mail.example."},
		"NS": {"ns1.example."}, "TXT": {"v=spf1 ip4:192.0.2.0/24 -all�[31m"}, "SOA": {"ns1.example. root.example. 7 1 2 3 4"},
		"SRV": {"1 2 5060 sip.example."}, "PTR": {"core.example."},
	}
	for _, typ := range DNSTypes() {
		a, err := ask(t, DNSQuery{Name: "www.example", Type: typ, Server: s.address})
		if err != nil {
			t.Errorf("%s: %v", typ, err)
			continue
		}
		var got []string
		for _, r := range a.Records {
			got = append(got, r.Value)
			if r.TTL != 300 || r.Name != "www.example." {
				t.Errorf("%s: %+v", typ, r)
			}
		}
		if !slices.Equal(got, want[typ]) || a.Code != "NOERROR" || a.Type != typ || a.Question != "www.example." || a.Server != s.address || a.TCP || a.Took <= 0 {
			t.Errorf("%s: %+v", typ, a)
		}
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
		{"[2001:db8::1]", "TXT", "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa.", "PTR"},
	} {
		q, typ, err := dnsQuestion(DNSQuery{Name: c.name, Type: c.typ})
		if err != nil || q.Name.String() != c.asked || typ != c.askedType {
			t.Errorf("%q %s: %s %s (%v)", c.name, c.typ, q.Name, typ, err)
		}
	}
	for _, c := range [][2]string{{"", "A"}, {"a..b", "A"}, {strings.Repeat("a", 64) + ".example", "A"}, {strings.Repeat("abc.", 70), "A"}, {"example.com", "AXFR"}} {
		if q, _, err := dnsQuestion(DNSQuery{Name: c[0], Type: c[1]}); err == nil {
			t.Errorf("%q %s was asked as %s", c[0], c[1], q.Name)
		}
	}
}

// A name that does not exist is an answer: the server was heard, and says so.
func TestANameThatDoesNotExistIsAnAnswer(t *testing.T) {
	s := serveDNS(t, func(q dnsmessage.Message, _ string, _ bool) []dnsmessage.Message {
		m := answered(q)
		m.RCode, m.Authoritative = dnsmessage.RCodeNameError, true
		m.Authorities = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("example."), Type: dnsmessage.TypeNS, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.NSResource{NS: dnsmessage.MustNewName("ns1.example.")},
		}}
		return []dnsmessage.Message{m}
	})
	a, err := ask(t, DNSQuery{Name: "nobody.example", Type: "A", Server: s.address})
	if err != nil || a.Code != "NXDOMAIN" || !a.Authoritative || len(a.Records) != 0 || len(a.Authority) != 1 || a.Authority[0].Value != "ns1.example." {
		t.Errorf("%+v (%v)", a, err)
	}
}

func TestACutAnswerIsAskedAgainOverTCP(t *testing.T) {
	s := serveDNS(t, func(q dnsmessage.Message, transport string, _ bool) []dnsmessage.Message {
		m := answered(q, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}})
		if m.Truncated = transport == "udp"; !m.Truncated {
			m = answered(q, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}}, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 2}})
		}
		return []dnsmessage.Message{m}
	})
	a, err := ask(t, DNSQuery{Name: "many.example", Type: "A", Server: s.address})
	if err != nil || !a.TCP || a.Truncated || len(a.Records) != 2 {
		t.Errorf("%+v (%v)", a, err)
	}
}

func TestAServerWithoutEDNSIsAskedWithoutIt(t *testing.T) {
	s := serveDNS(t, func(q dnsmessage.Message, _ string, edns bool) []dnsmessage.Message {
		m := answered(q, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}})
		if edns {
			m = answered(q)
			m.RCode, m.Questions = dnsmessage.RCodeFormatError, nil
		}
		return []dnsmessage.Message{m}
	})
	if a, err := ask(t, DNSQuery{Name: "old.example", Type: "A", Server: s.address}); err != nil || a.Code != "NOERROR" || len(a.Records) != 1 {
		t.Errorf("%+v (%v)", a, err)
	}
}

// Whatever does not answer the question asked is passed over: another ID, a
// question of its own, another name.
func TestAForgedAnswerIsPassedOver(t *testing.T) {
	s := serveDNS(t, func(q dnsmessage.Message, _ string, _ bool) []dnsmessage.Message {
		forged := &dnsmessage.AResource{A: [4]byte{203, 0, 113, 66}}
		id, question, name := answered(q, forged), answered(q, forged), answered(q, forged)
		id.ID++
		question.Response = false
		name.Questions = []dnsmessage.Question{{Name: dnsmessage.MustNewName("other.example."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}
		return []dnsmessage.Message{id, question, name, answered(q, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}})}
	})
	if a, err := ask(t, DNSQuery{Name: "www.example", Type: "A", Server: s.address}); err != nil || len(a.Records) != 1 || a.Records[0].Value != "192.0.2.1" {
		t.Errorf("%+v (%v)", a, err)
	}
}

func TestASilentServerIsGivenUp(t *testing.T) {
	silent := serveDNS(t, func(dnsmessage.Message, string, bool) []dnsmessage.Message { return nil })
	_, err := ask(t, DNSQuery{Name: "www.example", Type: "A", Server: silent.address, Timeout: 50 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), silent.address) {
		t.Errorf("a silent server: %v", err)
	}
	if n := silent.asked.Load(); n != 2 {
		t.Errorf("asked %d times", n)
	}

	// The next of the system's servers is asked, and the answer names it.
	other := serveDNS(t, func(q dnsmessage.Message, _ string, _ bool) []dnsmessage.Message {
		return []dnsmessage.Message{answered(q, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}})}
	})
	system := func(context.Context) []string { return []string{silent.address, other.address} }
	if a, err := lookupDNS(context.Background(), DNSQuery{Name: "www.example", Type: "A", Timeout: 50 * time.Millisecond}, system); err != nil || a.Server != other.address {
		t.Errorf("%+v (%v)", a, err)
	}
	if _, err := lookupDNS(context.Background(), DNSQuery{Name: "www.example", Type: "A"}, func(context.Context) []string { return nil }); !errors.Is(err, ErrNoDNSServer) {
		t.Errorf("no server: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	start := time.Now()
	if _, err := LookupDNS(ctx, DNSQuery{Name: "www.example", Type: "A", Server: silent.address, Timeout: 10 * time.Second}); !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second {
		t.Errorf("stopped after %s with %v", time.Since(start), err)
	}
}

// Go hands its resolver's Dial the servers it read: what this relies on.
func TestTheSystemsServersAreReadWithoutAskingThem(t *testing.T) {
	for _, s := range systemDNSServers(context.Background()) {
		if _, err := netip.ParseAddrPort(s); err != nil {
			t.Errorf("%q is not a server's address", s)
		}
	}
	if len(systemDNSServers(context.Background())) == 0 {
		t.Error("no server was read: Go falls back to this machine when none is set")
	}
}

func TestTheMagicPacketReachesItsAddress(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	sent, err := Wake("00-11-22-AA-bb-CC", pc.LocalAddr().String())
	if err != nil || !slices.Equal(sent, []string{"127.0.0.1"}) {
		t.Fatalf("sent to %v (%v)", sent, err)
	}
	pc.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 1500)
	n, _, err := pc.ReadFrom(buf)
	if err != nil || n != 102 {
		t.Fatalf("%d octets (%v)", n, err)
	}
	mac := []byte{0x00, 0x11, 0x22, 0xaa, 0xbb, 0xcc}
	if !slices.Equal(buf[:6], []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}) {
		t.Errorf("starts with % x", buf[:6])
	}
	for i := range 16 {
		if !slices.Equal(buf[6+6*i:12+6*i], mac) {
			t.Fatalf("copy %d is % x", i, buf[6+6*i:12+6*i])
		}
	}
}

func TestWhereAMagicPacketGoes(t *testing.T) {
	nets := []netip.Prefix{
		netip.MustParsePrefix("192.168.1.20/24"), netip.MustParsePrefix("10.4.2.1/20"), netip.MustParsePrefix("192.168.1.21/24"),
		netip.MustParsePrefix("10.9.9.9/32"), netip.MustParsePrefix("fd20::1/64"),
	}
	for _, c := range []struct {
		to   string
		nets []netip.Prefix
		want []string
	}{
		{"", nets, []string{"192.168.1.255:9", "10.4.15.255:9"}},
		{"", nil, []string{"255.255.255.255:9"}},
		{"10.20.0.255", nets, []string{"10.20.0.255:9"}},
		{" 10.20.0.255:7 ", nets, []string{"10.20.0.255:7"}},
		{"relay.example", nets, []string{"relay.example:9"}},
	} {
		if got, err := wakeAddresses(c.to, c.nets); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%q: %v (%v)", c.to, got, err)
		}
	}
	if got, err := wakeAddresses("not a host", nets); err == nil {
		t.Errorf("sent to %v", got)
	}
	for _, s := range []string{"00:11:22:33:44:55", "00-11-22-33-44-55", "0011.2233.4455", "001122334455", " 00:11:22:33:44:55 "} {
		if m, err := ParseMAC(s); err != nil || m.String() != "00:11:22:33:44:55" {
			t.Errorf("%q: %v (%v)", s, m, err)
		}
	}
	for _, s := range []string{"", "00:11:22:33:44", "00:11:22:33:44:55:66:77", "switch-01", "ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01", "00:00:00:00:00:00"} {
		if m, err := ParseMAC(s); !errors.Is(err, ErrNotAMAC) {
			t.Errorf("%q was read as %v (%v)", s, m, err)
		}
	}
}
