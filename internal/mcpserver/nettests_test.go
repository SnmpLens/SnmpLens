package mcpserver

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/snmpdiag"
	"SnmpLens/pkg/tlscheck"
)

func (b *bench) list(on bool, places string) {
	b.t.Helper()
	if err := b.lists(on, places); err != nil {
		b.t.Fatal(err)
	}
}

// names is a DNS server of this computer alone, and how much it was asked.
func names(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	at, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	s := &dns.Server{PacketConn: at, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		asked.Add(1)
		m := new(dns.Msg)
		m.SetReply(q)
		switch name := q.Question[0].Name; {
		case !strings.HasSuffix(name, "corp.example."):
			m.Rcode = dns.RcodeNameError
		case q.Question[0].Qtype == dns.TypeA:
			a, _ := dns.NewRR(name + " 300 IN A 198.51.100.7")
			m.Answer = append(m.Answer, a)
		case q.Question[0].Qtype == dns.TypeMX:
			mx, _ := dns.NewRR(name + " 300 IN MX 10 mail.elsewhere.example.")
			m.Answer = append(m.Answer, mx)
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = s.ActivateAndServe() }()
	t.Cleanup(func() { _ = s.Shutdown() })
	return at.LocalAddr().String(), &asked
}

// What a network test may reach is the person's to say, and is said before anything is sent.
func TestANetworkTestIsHeldToTheList(t *testing.T) { onBoth(t, testANetworkTestIsHeldToTheList) }

func testANetworkTestIsHeldToTheList(t *testing.T, b *bench) {
	server, asked := names(t)
	every := func(target string) map[string]map[string]any {
		return map[string]map[string]any{
			"test_address": {"target": target}, "ping": {"target": target}, "trace_path": {"target": target}, "tls_check": {"server": target},
			"time_check": {"server": target}, "ip_scan": {"addresses": target}, "dns_lookup": {"name": target, "servers": []string{server}},
		}
	}
	// Off, and then on with nothing listed but what was granted, which is at this address.
	for name, args := range every("127.0.0.1") {
		if msg := b.call(name, args, nil); !strings.Contains(msg, "switched off") || !strings.Contains(msg, "Settings > Agent") {
			t.Errorf("%s while the tests are off: %q", name, msg)
		}
	}
	b.list(true, "192.0.2.0/28, corp.example")
	for _, target := range []string{"192.0.2.77", "2001:db8::1", "secret-of-the-core.attacker.example", "CORP.example.attacker.example", "evilcorp.example", "localhost"} {
		for name, args := range every(target) {
			msg := b.call(name, args, nil)
			if name == "ip_scan" && net.ParseIP(target) == nil {
				if msg == "" {
					t.Errorf("ip_scan takes a name: %s", target)
				}
				continue
			}
			if !strings.Contains(msg, "corp.example") || !strings.Contains(msg, "192.0.2.0/28") || !strings.Contains(msg, "Settings > Agent") {
				t.Errorf("%s of %s: %q", name, target, msg)
			}
		}
	}
	// A range is refused whole for one address, and a server that is not listed as a name is.
	if msg := b.call("ip_scan", map[string]any{"addresses": "192.0.2.10-20"}, nil); !strings.Contains(msg, "192.0.2.16") {
		t.Errorf("a range that goes past the list: %q", msg)
	}
	if msg := b.call("dns_lookup", map[string]any{"name": "www.corp.example", "servers": []string{"203.0.113.53"}}, nil); !strings.Contains(msg, "203.0.113.53") {
		t.Errorf("a server that is not listed: %q", msg)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("a server was asked %d things of what is refused", n)
	}
	for _, args := range []map[string]any{{"addresses": "192.0.2.0/28", "ports": "1-101"}, {"addresses": "192.0.0.0/20"}} {
		if msg := b.call("ip_scan", args, nil); !strings.Contains(msg, "at most") {
			t.Errorf("%v: %q", args, msg)
		}
	}
	// What was refused is written down as refused.
	calls, err := agent.Recent(b.readers.Now().Dir(), 200)
	if err != nil || !slices.ContainsFunc(calls, func(c agent.Call) bool {
		return c.Tool == "ping" && c.Target == "evilcorp.example" && c.Outcome == agent.Refused
	}) {
		t.Errorf("%v, %+v", err, calls)
	}
	// What was pasted around a name is written down nowhere, nor said again.
	for name, args := range every("https://admin:hunter2xyz@nas.example/login") {
		if msg := b.call(name, args, nil); msg == "" || strings.Contains(msg, "hunter2xyz") {
			t.Errorf("%s of a page: %q", name, msg)
		}
	}
	b.call("dns_lookup", map[string]any{"name": "corp.example", "servers": []string{"https://admin:hunter2xyz@dns.example"}}, nil)
	if kept, err := os.ReadFile(filepath.Join(b.readers.Now().Dir(), agent.LogName)); err != nil || strings.Contains(string(kept), "hunter2xyz") || !strings.Contains(string(kept), "nas.example") {
		t.Errorf("what is written down of it: %v", err)
	}
	// And switched off again, at the next question.
	b.list(false, "corp.example")
	if msg := b.call("dns_lookup", map[string]any{"name": "corp.example", "servers": []string{server}}, nil); !strings.Contains(msg, "switched off") {
		t.Errorf("%q", msg)
	}
}

// A name that was listed may lead anywhere, and what is found there is said and not followed.
func TestANameIsLookedUp(t *testing.T) { onBoth(t, testANameIsLookedUp) }

func testANameIsLookedUp(t *testing.T, b *bench) {
	server, asked := names(t)
	b.list(true, "corp.example")
	var out lookOut
	b.must("dns_lookup", map[string]any{"name": "WWW.Corp.Example", "type": "a", "servers": []string{server}}, &out)
	if len(out.Answers) != 1 || out.Answers[0].Code != "NOERROR" || len(out.Answers[0].Records) != 1 || out.Answers[0].Records[0].Value != "198.51.100.7" || out.Answers[0].Server != server {
		t.Errorf("an address: %+v", out)
	}
	before := asked.Load()
	b.must("dns_lookup", map[string]any{"name": "corp.example", "type": "MX", "servers": []string{server}}, &out)
	if len(out.Answers) != 1 || out.Answers[0].Records[0].Value != "10 mail.elsewhere.example." || asked.Load() != before+1 {
		t.Errorf("a mail server that was not listed: %+v, after %d questions", out, asked.Load()-before)
	}
	if msg := b.call("dns_lookup", map[string]any{"name": "mail.elsewhere.example", "servers": []string{server}}, nil); !strings.Contains(msg, "Settings > Agent") {
		t.Errorf("where that answer leads: %q", msg)
	}
	// By an address: whose name it has.
	b.must("dns_lookup", map[string]any{"name": "127.0.0.1", "servers": []string{server}}, &out)
	if len(out.Answers) != 1 || out.Answers[0].Type != "PTR" || out.Answers[0].Code != "NXDOMAIN" || len(out.Findings) == 0 || !strings.Contains(out.Findings[0].Says, " ") {
		t.Errorf("the name of an address: %+v", out)
	}
}

func TestAHostIsTested(t *testing.T) { onBoth(t, testAHostIsTested) }

func testAHostIsTested(t *testing.T, b *bench) {
	b.list(true, "")
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	plain := httptest.NewServer(http.RedirectHandler(other.URL+"/somewhere", http.StatusFound))
	defer plain.Close()
	sealed := httptest.NewTLSServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer sealed.Close()
	portOf := func(s *httptest.Server) int { return s.Listener.Addr().(*net.TCPAddr).Port }

	// A target granted by its label, at its own address.
	var p pingOut
	b.must("ping", map[string]any{"target": "Core switch", "port": portOf(plain), "count": 3, "everyMs": 200}, &p)
	if p.Target != "127.0.0.1" || p.Sent != 3 || p.Answered != 3 || p.Lost != 0 || len(p.Replies) != 3 || p.Over != "tcp "+strconv.Itoa(portOf(plain)) || p.Refused != 0 {
		t.Errorf("connections: %+v", p)
	}
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	shut := closed.Addr().(*net.TCPAddr).Port
	closed.Close()
	b.must("ping", map[string]any{"target": "127.0.0.1", "port": shut, "count": 2, "everyMs": 200}, &p)
	if p.Answered != 2 || p.Refused != 2 {
		t.Errorf("a closed port, of a host that is there: %+v", p)
	}

	// Its certificate, which nobody vouches for.
	var s tlsOut
	b.settle("tls_check", map[string]any{"server": "127.0.0.1:" + strconv.Itoa(portOf(sealed))}, &s)
	if s.Port != portOf(sealed) || len(s.Certificate) != 1 || s.Certificate[0].DaysLeft == 0 || s.Version != "TLS 1.3" || len(s.Versions) == 0 || s.Trusted != "" || len(s.Findings) == 0 || s.Findings[0].Severity != "bad" {
		t.Errorf("TLS: %+v", s)
	}
	for _, f := range s.Findings {
		if !strings.Contains(f.Says, " ") {
			t.Errorf("%s is said %q", f.Code, f.Says)
		}
	}
	if msg := b.call("tls_check", map[string]any{"server": "127.0.0.1", "protocol": "gopher"}, nil); !strings.Contains(msg, "postgresql") {
		t.Errorf("a protocol that is none: %q", msg)
	}

	// What is there. Two targets are at this address, and it is neither's alone.
	var found scanOut
	b.settle("ip_scan", map[string]any{"addresses": "127.0.0.1", "ports": strconv.Itoa(portOf(plain)) + "," + strconv.Itoa(shut)}, &found)
	if found.Asked != 1 || found.Total != 1 || len(found.Machines) != 1 || !slices.Equal(found.Machines[0].Ports, []int{portOf(plain)}) || found.Machines[0].Label != "" {
		t.Errorf("a scan: %+v", found)
	}
	// Where its pages send is nobody's the person listed.
	if n := elsewhere.Load(); n != 0 {
		t.Errorf("where the page sends was asked %d times", n)
	}

	// A time server of this computer, ten seconds ahead.
	clock, err := ntp.Serve(t.Context(), ntp.Serving{Ahead: 10 * time.Second, Stratum: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer clock.Close()
	var at timeOut
	b.settle("time_check", map[string]any{"server": clock.Addr().String(), "readings": 2}, &at)
	if at.AheadMs == nil || *at.AheadMs < 9900 || *at.AheadMs > 10100 || at.Stratum != 3 || at.Port != int(clock.Addr().Port()) || len(at.Versions) == 0 || at.NTS != nil || len(at.Findings) == 0 {
		t.Errorf("the time: %+v", at)
	}
}

func TestTheWayToAHost(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("elsewhere it runs the system's traceroute")
	}
	b := newBench(t)
	b.list(true, "")
	var out traceOut
	b.settle("trace_path", map[string]any{"target": "Core switch", "rounds": 2}, &out)
	if out.Address != "127.0.0.1" || out.Reached != 2 || out.Rounds != 2 || len(out.Steps) != 1 || out.Steps[0].Lost != 0 || !slices.Equal(out.Steps[0].Who, []string{"127.0.0.1"}) || out.Steps[0].Label != "" || len(out.Findings) == 0 {
		t.Errorf("%+v", out)
	}
	if msg := b.call("trace_path", map[string]any{"target": "Core switch", "over": "smoke"}, nil); !strings.Contains(msg, "icmp") {
		t.Errorf("%q", msg)
	}
}

// Everything about an address is each tool's own answer, and what it is not is said.
func TestEverythingAboutAnAddress(t *testing.T) {
	b := newBench(t)
	tool := tools{b.readers.Now(), wordsOf(os.DirFS("../../frontend/src/i18n")), nil}
	now := time.Now()
	went := func(parts ...string) (out []app.AddressWent) {
		for _, p := range parts {
			out = append(out, app.AddressWent{Part: p})
		}
		return out
	}
	r := app.AddressReport{
		Target: "192.0.2.7", Address: "192.0.2.7", At: now, Went: append(went("name", "ping", "ports", "tls", "snmp", "time", "dns"), app.AddressWent{Part: "path", Error: "no socket"}),
		Name:  &dnscheck.Report{Asked: "7.2.0.192.in-addr.arpa.", At: now, Answers: []dnscheck.Answer{{Server: "192.0.2.53", Type: "PTR", Code: "NXDOMAIN"}}},
		Ping:  &network.PingResult{Sent: 4, Received: 4, AvgMs: 1.25},
		Ports: &ipscan.Report{Hosts: []ipscan.Host{{IP: "192.0.2.7", Ports: []int{443}, Services: []ipscan.Service{{Port: 443, Kind: "http", To: "https://login.elsewhere.example/", TLS: true}}}}, Scanned: 1, Total: 1},
		TLS: []tlscheck.Report{{Server: "192.0.2.7", Port: 443, At: now, Certificate: &certificate.Chain{
			Certificates: []certificate.Certificate{{Subject: "nas", Until: now.Add(-48 * time.Hour)}}, Findings: []finding.Finding{{Grade: finding.Bad, Code: "cert.self"}},
		}}},
		Time: &ntp.Report{Server: "192.0.2.7", Versions: []ntp.Exchange{{Version: 4, Why: "silent"}}},
		DNS:  &dnscheck.Report{Asked: ".", Answers: []dnscheck.Answer{{Server: "192.0.2.7", Type: "NS", Why: "silent"}}},
	}
	out := tool.everything(&r, now)
	if out.Ping.AvgMs != 1.25 || out.Name.Answers[0].Code != "NXDOMAIN" || !slices.Equal(out.Machine.Ports, []int{443}) || out.Machine.Says[0].SendTo != "https://login.elsewhere.example/" || len(out.TLS) != 1 || out.TLS[0].Findings[0].Severity != "bad" || out.TLS[0].Certificate[0].DaysLeft != -2 {
		t.Errorf("%+v", out)
	}
	if out.Time != nil || out.DNS != nil || out.SNMP != nil || out.Path != nil || len(out.Silent) != 3 || len(out.Failed) != 1 || out.Failed[0].Section != "path" {
		t.Errorf("what it is not: %+v", out)
	}
	r.SNMP, r.Ports.Hosts = &snmpdiag.Report{Target: "192.0.2.7", At: now, Findings: []finding.Finding{{Grade: finding.Bad, Code: "silent"}}}, nil
	if out = tool.everything(&r, now); out.SNMP == nil || out.SNMP.Answers || out.Machine != nil || !strings.Contains(strings.Join(out.Silent, ";"), "no open port") {
		t.Errorf("a target: %+v", out)
	}
}

// One address of this very computer, whole: the switch the bench simulates.
func TestAGrantedTargetIsTestedWhole(t *testing.T) { onBoth(t, testAGrantedTargetIsTestedWhole) }

func testAGrantedTargetIsTestedWhole(t *testing.T, b *bench) {
	b.list(true, "")
	var out addressOut
	b.settle("test_address", map[string]any{"target": b.linux.Target()}, &out)
	if out.Target != "127.0.0.1" || out.Name == nil && len(out.Failed) == 0 || out.At == "" {
		t.Errorf("%+v", out)
	}
	if out.SNMP == nil && !slices.ContainsFunc(out.Failed, func(f notRead) bool { return f.Section == "snmp" }) {
		t.Errorf("a target is asked over SNMP: %+v", out)
	}
}
