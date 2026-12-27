package native

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/dnscheck"
)

// CheckDNS answers as a resolver does: two records, a name that does not exist, or nothing
// until it is stopped. Asked for more, it gives a report that has everything in it.
func (f fakeTools) CheckDNS(ctx context.Context, q dnscheck.Request, said func(dnscheck.Report)) (dnscheck.Report, error) {
	about := []string{"dns", q.Name, q.Type, strings.Join(q.Servers, ",")}
	for _, more := range []struct {
		word string
		on   bool
	}{{"compare", q.Compare}, {"walk", q.Walk}, {"secure", q.Secure}, {"examine " + q.Zone, q.Examine}} {
		if more.on {
			about = append(about, more.word)
		}
	}
	f.note(strings.Join(about, " "))
	if f.netErr != nil {
		return dnscheck.Report{}, f.netErr
	}
	r := dnscheck.Report{Asked: strings.TrimSuffix(q.Name, ".") + ".", Types: []string{q.Type}, At: time.Now(), Sent: 1}
	a := dnscheck.Answer{Server: "192.0.2.53", Address: "192.0.2.53:53", Origin: dnscheck.System, Over: dnscheck.OverUDP, Type: q.Type, Code: "NOERROR", Recursive: true, Took: 12 * time.Millisecond}
	switch q.Name {
	case "silent.example":
		a.Code, a.Why = "", dnscheck.Silent
		r.Answers = []dnscheck.Answer{a}
		r.Findings = []dnscheck.Finding{{Grade: dnscheck.Bad, Code: dnscheck.Silent, Args: []any{"server", a.Server}}}
		said(r)
		<-ctx.Done()
		return r, nil
	case "nobody.example":
		a.Code, a.Authoritative = "NXDOMAIN", true
		a.Authority = []dnscheck.Record{{Name: "example.", Type: "SOA", TTL: 60, Value: "ns1.example. root.example. 1 2 3 4 5"}}
		r.Answers = []dnscheck.Answer{a}
		r.Findings = []dnscheck.Finding{{Grade: dnscheck.Warn, Code: "noName", Args: []any{"name", q.Name, "server", a.Server}}}
		return r, nil
	}
	a.Records = []dnscheck.Record{{Name: q.Name + ".", Type: "CNAME", TTL: 3600, Value: "web.example."}, {Name: "web.example.", Type: "A", TTL: 95, Value: "192.0.2.7"}}
	r.Answers = []dnscheck.Answer{a}
	r.Findings = []dnscheck.Finding{{Grade: dnscheck.Good, Code: "found", Args: []any{"count", 1.0, "name", q.Name, "types", "A"}}}
	r.Done = true
	if !q.Compare {
		return r, nil
	}
	until := time.Date(2027, 1, 9, 12, 0, 0, 0, time.Local)
	signed := &dnscheck.Signature{Tag: 4711, Algorithm: "ECDSAP256SHA256", From: until.Add(-240 * time.Hour), Until: until}
	other := a
	other.Server, other.Address, other.Origin, other.Authoritative = "ns2.example", "198.51.100.2:53", dnscheck.Zone, true
	other.Records = []dnscheck.Record{{Name: q.Name + ".", Type: "A", TTL: 60, Value: "192.0.2.8"}}
	r.Answers, r.Zone = append(r.Answers, other), "example."
	r.Secured = []dnscheck.Secured{{Server: "tls://192.0.2.53", Took: 3 * time.Millisecond, Version: "TLS 1.3", Refused: dnscheck.CertAuthority,
		Certificate: &dnscheck.Certificate{Subject: "CN=dns.example", Issuer: "CN=Example CA", Until: until}}}
	r.Groups = []dnscheck.Group{{Type: "A", Code: "NOERROR", Values: []string{"192.0.2.7"}, Servers: []string{"192.0.2.53"}}, {Type: "A", Code: "NOERROR", Values: []string{"192.0.2.8"}, Servers: []string{"ns2.example"}, Own: true}}
	r.Serials = []dnscheck.Serial{{Server: "ns1.example", Address: "198.51.100.1:53", Serial: 2026122701}, {Server: "ns2.example", Address: "198.51.100.2:53", Serial: 2026122601, Late: true}, {Server: "ns3.example", Why: dnscheck.Silent}}
	r.Steps = []dnscheck.Step{{Name: r.Asked, Zone: ".", Asked: []dnscheck.Hop{{Server: "a.root-servers.net", Address: "198.41.0.4:53", Took: 20 * time.Millisecond, Code: "NOERROR"}}, Result: dnscheck.Referral, Next: "example."},
		{Name: r.Asked, Zone: "example.", Asked: []dnscheck.Hop{{Server: "ns3.example", Address: "198.51.100.3:53", Why: dnscheck.Silent}, {Server: "ns2.example", Address: "198.51.100.2:53", Code: "REFUSED", Lame: true}, {Server: "ns1.example", Address: "198.51.100.1:53", Code: "NOERROR"}}, Result: dnscheck.Found}}
	r.Trust = &dnscheck.Trust{Through: "192.0.2.53", State: dnscheck.Broken,
		Links: []dnscheck.Link{{Zone: ".", State: dnscheck.Secure, Digests: []dnscheck.Digest{{Tag: 20326, Kind: "SHA256", Match: true}}, Keys: []dnscheck.Key{{Tag: 20326, Algorithm: "RSASHA256", Bits: 2048, Entry: true, Trusted: true}}, Signature: signed}, {Zone: "example.", State: dnscheck.Broken, Why: dnscheck.NoKey}},
		Seals: []dnscheck.Seal{{Name: r.Asked, Type: "A", Zone: "example.", State: dnscheck.Secure, Signature: signed, Wildcard: true}}}
	r.Exams = []dnscheck.Exam{{Server: "192.0.2.53", EDNS: true, Size: 1232, TCP: dnscheck.Yes, Resolves: dnscheck.Yes, Zone: "example.", Transfer: dnscheck.Yes, Records: 10_002, More: true}, {Server: "ns3.example", Why: dnscheck.Silent, Zone: "example."}}
	r.Findings = append([]dnscheck.Finding{{Grade: dnscheck.Bad, Code: "noKey", Args: []any{"zone", "example"}},
		{Grade: dnscheck.Warn, Code: "late", Args: []any{"server", "ns2.example", "serial", 2026122601.0, "newest", 2026122701.0}},
		{Grade: dnscheck.Warn, Code: "onlyAbove", Args: []any{"zone", "example", "servers", "ns4.example, ns5.example"}}}, r.Findings...)
	return r, nil
}

// A name and Enter, and the answer is there: who gave it, and for how long it holds.
func TestANameIsLookedUp(t *testing.T) {
	s := openNetwork(t, netDNS)
	d := &s.u.network.pages.dns
	d.name.SetText(" www.example ")
	d.typ.Selected = slices.Index(dnsTypes, "AAAA")
	d.servers.SetText("192.0.2.53, tls://dns.example")
	s.frame()
	s.gtx.Execute(key.FocusCmd{Tag: &d.name})
	s.frame()
	s.press(key.NameReturn, 0)
	s.settle("the answer", func() bool { return d.ask.report != nil && !d.running() })
	if got := s.app.netCalls(); !slices.Equal(got, []string{"dns www.example AAAA 192.0.2.53,tls://dns.example"}) {
		t.Errorf("asked %q", got)
	}
	drawnWith(t, s, "1 record found", "NOERROR", "www.example, AAAA", "12.000 ms", "CNAME", "1h", "web.example.", "1m35s", "192.0.2.7")

	d.name.SetText("nobody.example")
	d.typ.Selected = slices.Index(dnsTypes, "A")
	d.servers.SetText("")
	s.push(&d.ask.run)
	s.settle("the name's absence", func() bool { return d.ask.report != nil && !d.running() })
	drawnWith(t, s, "nobody.example does not exist, says 192.0.2.53", "holds the zone", "ns1.example.", "What the server names instead")

	// Stopped, it stays with what it had.
	d.name.SetText("silent.example")
	s.push(&d.ask.run)
	s.settle("the first silence", func() bool { return d.ask.report != nil })
	drawnWith(t, s, "Asking…", "no answer", "192.0.2.53 does not answer")
	s.push(&d.ask.stop)
	s.settle("stopped", func() bool { return !d.running() })
	if d.ask.failed != "" || d.ask.report == nil {
		t.Errorf("stopped: %q %+v", d.ask.failed, d.ask.report)
	}

	s.app.netErr = errors.New("this system has no DNS server set")
	s.push(&d.ask.run)
	s.settle("the failure", func() bool { return d.ask.failed != "" })
	drawnWith(t, s, "It failed: this system has no DNS server set")

	calls := len(s.app.netCalls())
	d.name.SetText(" ")
	s.push(&d.ask.run)
	if len(s.app.netCalls()) != calls {
		t.Error("nothing is looked up")
	}
}

// What looks further is asked for by the boxes, and all of it is on the page, in the text
// copied and in the file.
func TestAnAnswerIsLookedInto(t *testing.T) {
	s := openNetwork(t, netDNS)
	d := &s.u.network.pages.dns
	d.name.SetText("www.example")
	d.zone.SetText("example")
	s.frame()
	d.compare.Value, d.walk.Value, d.secure.Value = true, true, true
	s.push(&d.ask.run)
	s.settle("the report", func() bool { return d.ask.report != nil && !d.running() })
	d.examine.Value = true
	s.frame()
	s.push(&d.ask.run)
	s.settle("the report again", func() bool { return d.ask.report != nil && !d.running() })
	if got := s.app.netCalls(); !slices.Equal(got, []string{"dns www.example A  compare walk secure", "dns www.example A  compare walk secure examine example"}) {
		t.Errorf("asked %q", got)
	}
	text := sectionsText(d.sections(s.u))
	for _, w := range []string{
		"[X]  The zone above names a key that example does not have",
		"[!]  ns2.example has an old version of the zone, 2026122601 instead of 2026122701",
		"For example, the zone above names ns4.example, ns5.example",
		"Answer of 192.0.2.53\n",
		"192.0.2.53\tNOERROR\t2\t12.000 ms\tthe system’s",
		"ns2.example (198.51.100.2)\tNOERROR\t1\t12.000 ms\tthe zone’s own · holds the zone",
		"A\t192.0.2.8\tns2.example",
		"The zone example on its servers\n", "ns1.example (198.51.100.1)\t2026122701\tup to date", "ns2.example (198.51.100.2)\t2026122601\tlate", "ns3.example\t-\tno answer",
		"root\ta.root-servers.net (198.41.0.4)\t20.000 ms\tleads to example", "example\tns2.example (198.51.100.2)\t0 ns\tdoes not hold the zone", "ns1.example (198.51.100.1)\t0 ns\tanswers",
		"root\tgood\t20326 SHA256 =\t20326* RSASHA256 2048\t2027-01-09 12:00", "example\tkey missing\t-\t-\t-",
		"www.example\tA\texample, 4711 ECDSAP256SHA256\tgood, by a record written for any name\t2027-01-09 12:00",
		"tls://192.0.2.53\tTLS 1.3, 3.000 ms\tCN=dns.example\tCN=Example CA\t2027-01-09 12:00\tsigned by nobody trusted",
		"TCP\tyes\tno answer", "Largest datagram\t1,232 octets\t-", "Looks up other names\tyes\t-", "Gives the zone example\tyes: more than 10,002 records\t-",
	} {
		if !strings.Contains(text, w) {
			t.Errorf("%q is not in the report:\n%s", w, text)
		}
	}

	s.u.files = &fakeDialogs{path: filepath.Join(t.TempDir(), "r.json")}
	s.push(&d.ask.save)
	var back dnscheck.Report
	s.settle("the file", func() bool {
		b, err := os.ReadFile(s.u.files.(*fakeDialogs).path)
		return err == nil && json.Unmarshal(b, &back) == nil && back.Trust != nil
	})
	if len(back.Steps) != 2 || back.Trust.Links[0].Keys[0].Tag != 20326 {
		t.Errorf("%+v", back)
	}

	var said screenSaid
	s.u.networkSaid(&said, true)
	s.saysAll("the screen", strings.Join(said.lines, "\n"), "DNS lookup", "about: www.example", "names a key that example does not have", "web.example. A 192.0.2.7")

	s.u.setAnonymous(true)
	d.name.SetText("")
	d.zone.SetText("")
	s.frame()
	for where, text := range map[string]string{"the page": s.drawn(), "the text copied": sectionsText(d.sections(s.u))} {
		for _, leaked := range []string{"www.example\n", "www.example,", "web.example", "ns2.example", "dns.example", "192.0.2.", "198.51.100.", "198.41.0.4"} {
			if strings.Contains(text, leaked) {
				t.Errorf("%q is in %s:\n%s", leaked, where, text)
			}
		}
	}
	drawnWith(t, s, "NOERROR", "CNAME")
	if a, b := s.u.dnsText("www.example."), s.u.dnsText("www.example"); a != b {
		t.Errorf("one host is %s and %s", a, b)
	}
}

// Every finding pkg/dnscheck has is said in words, with every value it is given.
func TestEveryDNSFindingIsSaid(t *testing.T) {
	s := openNetwork(t, netDNS)
	b, err := os.ReadFile("../../pkg/dnscheck/judge.go")
	if err != nil {
		t.Fatal(err)
	}
	judge := strings.ReplaceAll(string(b), "\r\n", "\n") // as Git gives it on Windows
	said := regexp.MustCompile(`f\.say\([A-Za-z]+, "([A-Za-z]+)"((?:, "[a-z]+", [^\n]*)?)\)\n`).FindAllStringSubmatch(judge, -1)
	names := regexp.MustCompile(`, "([a-z]+)", `)
	if want := strings.Count(judge, "f.say("); len(said) != want {
		t.Errorf("%d of the %d findings were read", len(said), want)
	}
	for _, m := range said {
		f := dnscheck.Finding{Code: m[1]}
		var values []string
		for _, n := range names.FindAllStringSubmatch(m[2], -1) {
			var value any = "<" + n[1] + ">"
			switch n[1] {
			case "count", "octets", "serial", "newest", "bits":
				value = int64(len(values) + 21)
			case "seconds":
				value = int64(30)
			}
			f.Args = append(f.Args, n[1], value)
			if text, ok := value.(string); ok {
				values = append(values, text)
			} else {
				values = append(values, n[1]+"=")
			}
		}
		text := s.u.dnsFound(f)
		if said := agentWords(t).DNS(f); said != text {
			t.Errorf("an agent is told %q where the window says %q", said, text)
		}
		if text == m[1] || !strings.Contains(text, " ") || strings.Contains(text, "{") {
			t.Errorf("%s is said as %q", m[1], text)
		}
		for _, v := range values {
			if strings.HasPrefix(v, "<") && !strings.Contains(text, v) && m[1] != "elsewhere" {
				t.Errorf("%s does not say its %s: %q", m[1], v, text)
			}
		}
	}
}

// Those the network refers to are put beside the ones that are there, to be compared.
func TestTheReferenceServersAreAdded(t *testing.T) {
	s := openNetwork(t, netDNS)
	d := &s.u.network.pages.dns
	s.u.m.head.refs = app.References{DNS: "10.0.0.53, 10.0.0.54"}
	drawnWith(t, s, "References")
	for _, i := range []int{2, 1, 2} {
		d.offer.Choose(i)
		s.frame()
	}
	if got := d.servers.Text(); got != "10.0.0.54, 10.0.0.53" {
		t.Errorf("%q", got)
	}
}
