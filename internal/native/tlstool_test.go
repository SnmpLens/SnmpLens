package native

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/tlscheck"
)

// aCertificate is one of a server, and the one of who signed it.
func aCertificate(at time.Time) *certificate.Chain {
	return &certificate.Chain{Name: "web.example", Trusted: "CN=Example Root",
		Certificates: []certificate.Certificate{
			{Subject: "CN=web.example", Issuer: "CN=Example CA", Names: []string{"web.example", "10.0.0.5"}, More: 3, From: at.Add(-time.Hour), Until: at.Add(400 * time.Hour), Key: "ECDSA P-256",
				Signature: "ECDSA-SHA256", Serial: "01:02", SHA256: "AA:BB", PEM: "-----BEGIN CERTIFICATE-----\nweb\n-----END CERTIFICATE-----\n"},
			{Subject: "CN=Example CA", Issuer: "CN=Example Root", From: at, Until: at.Add(4000 * time.Hour), Key: "RSA 4096", Authority: true, PEM: "-----BEGIN CERTIFICATE-----\nca\n-----END CERTIFICATE-----\n"}},
		Findings: []finding.Finding{{Grade: finding.Warn, Code: "cert.soon", Args: []any{"days", 16}}}}
}

// CheckTLS is a server of today that takes old versions too, or one that waits after its
// certificate.
func (f fakeTools) CheckTLS(ctx context.Context, q tlscheck.Request, said func(tlscheck.Report)) (tlscheck.Report, error) {
	host, port, protocol := q.Target()
	f.note("tls " + host + " " + strconv.Itoa(port) + " " + protocol + " " + q.Name + " " + strconv.Itoa(len(q.CA)))
	if f.netErr != nil {
		return tlscheck.Report{}, f.netErr
	}
	at := time.Now()
	r := tlscheck.Report{Server: q.Server, Name: cmpOr(q.Name, host), Address: "192.0.2.80", Addresses: []string{"192.0.2.80", "192.0.2.81"}, Port: port, Protocol: protocol, At: at,
		Certificate: aCertificate(at), Asked: 1}
	r.Findings = r.Certificate.Findings
	if host == "slow.example" {
		r.Versions = []tlscheck.Version{{Name: "TLS 1.3"}}
		said(r)
		<-ctx.Done()
		return r, nil
	}
	gcm := tlscheck.Suite{ID: 0xC02F, Name: "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}
	rsa := tlscheck.Suite{ID: 0x0005, Name: "TLS_RSA_WITH_RC4_128_SHA", Grade: finding.Bad, Why: tlscheck.RC4}
	cbc := tlscheck.Suite{ID: 0xC013, Name: "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA", Grade: finding.Note, Why: tlscheck.CBC}
	r.Versions = []tlscheck.Version{{Name: "TLS 1.3", State: tlscheck.Accepted, Suites: []tlscheck.Suite{{ID: 0x1301, Name: "TLS_AES_128_GCM_SHA256"}}, Order: tlscheck.ByClient},
		{Name: "TLS 1.2", State: tlscheck.Accepted, Suites: []tlscheck.Suite{gcm, cbc, rsa}, Order: tlscheck.ByServer},
		{Name: "TLS 1.1", State: tlscheck.Accepted, Suites: []tlscheck.Suite{cbc}, Order: tlscheck.ByServer}, {Name: "TLS 1.0", State: tlscheck.Accepted, Suites: []tlscheck.Suite{cbc}, Order: tlscheck.ByServer},
		{Name: "SSL 3", State: tlscheck.Refused}}
	r.Connection = &tlscheck.Connection{Version: "TLS 1.3", Suite: "TLS_AES_128_GCM_SHA256", Group: "X25519", Took: 12 * time.Millisecond, ALPN: []string{"h2"}}
	r.Groups, r.Prime = []tlscheck.Group{{Name: "X25519"}, {Name: "P-256"}}, 2048
	r.Staple = &tlscheck.Staple{Status: "good", Until: at.Add(time.Hour)}
	r.Client = &tlscheck.Client{Authorities: []string{"CN=People"}}
	r.Web, r.Renegotiation = &tlscheck.Web{Status: 200}, "safe"
	r.Findings = append(r.Findings, finding.Finding{Grade: finding.Bad, Code: "tls.suite.rc4"}, finding.Finding{Grade: finding.Good, Code: "tls.has13"})
	r.Asked, r.Done = 42, true
	return r, nil
}

func openTLS(t *testing.T) (*shell, *tlsTool) {
	t.Helper()
	s := openNetwork(t, netTLS)
	return s, &s.u.network.pages.tls
}

func TestAServerIsLookedAtInTLS(t *testing.T) {
	s, p := openTLS(t)
	drawnWith(t, s, "By the port (TLS)", "every version from SSL 3")
	lacks := func(want string) {
		t.Helper()
		s.push(&p.run.run)
		if said := s.settle(want, func() bool { return len(s.said) > 0 }); !strings.Contains(strings.Join(said, "\n"), want) {
			t.Errorf("said %q", said)
		}
	}
	lacks("which server")
	p.server.SetText(" web.example ")
	p.named.Value = true
	lacks("which name")
	p.name.SetText("other.example")
	p.other.Value = true
	lacks("in PEM")
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("asked %q", got)
	}
	p.ca.SetText("pem")
	p.run.port.SetText("25")
	drawnWith(t, s, "By the port (SMTP)")
	s.push(&p.run.run)
	s.settle("the report", func() bool { return p.run.report != nil && !p.running() })
	p.protocol.Selected = 1 + slices.IndexFunc(tlscheck.Protocols, func(x struct {
		Name string
		Port int
	}) bool {
		return x.Name == tlscheck.IMAP
	})
	p.run.port.SetText("")
	p.named.Value, p.other.Value = false, false
	drawnWith(t, s, "143")
	s.push(&p.run.run)
	s.settle("the other report", func() bool { return p.run.report != nil && !p.running() })
	if got := s.app.netCalls(); !slices.Equal(got, []string{"tls web.example 25 smtp other.example 3", "tls web.example 143 imap  0"}) {
		t.Errorf("asked %q", got)
	}
	drawnWith(t, s, "ends in 16 days", "RC4 is accepted", "web.example, 10.0.0.5 and 3 more", "CN=Example Root")
	text := sectionsText(s.u.tlsSections(p.run.report))
	for _, w := range []string{"[!]  The certificate ends in 16 days", "[X]  RC4", "[ok] The server has TLS 1.3.", "TLS 1.2\tyes\t3\tthe server", "SSL 3\tno\t-\t-", "Ciphers of TLS 1.1, TLS 1.0", "TLS_RSA_WITH_RC4_128_SHA\tbroken (RC4)",
		"older mode (CBC)", "X25519, P-256", "2048 bits", "192.0.2.80:143, IMAP", "asked, not required, signed by CN=People", "not revoked, said until", "HTTP 200", "Connections made: 42"} {
		if !strings.Contains(text, w) {
			t.Errorf("%q is not in the report:\n%s", w, text)
		}
	}

	// Saved whole, and the certificates alone.
	dir := t.TempDir()
	saved := func(name string, read func([]byte) bool) {
		s.settle(name, func() bool {
			b, err := os.ReadFile(filepath.Join(dir, name))
			return err == nil && read(b)
		})
	}
	s.u.files = &fakeDialogs{path: filepath.Join(dir, "r.json")}
	s.push(&p.run.save)
	saved("r.json", func(b []byte) bool {
		var back tlscheck.Report
		return json.Unmarshal(b, &back) == nil && back.Asked == 42
	})
	s.u.files = &fakeDialogs{path: filepath.Join(dir, "c.pem")}
	s.push(&p.pem)
	saved("c.pem", func(b []byte) bool { return string(b) == p.run.report.PEM() && strings.Count(string(b), "BEGIN") == 2 })

	var said screenSaid
	s.u.networkSaid(&said, true)
	s.saysAll("the screen", strings.Join(said.lines, "\n"), "TLS and certificates", "about: web.example", "asked on port 143, over IMAP", "ends in 16 days")

	// Nothing of whose server it is stays in Anonymous Mode.
	s.u.anon.on = true
	s.frame()
	masked := sectionsText(s.u.tlsSections(p.run.report)) + s.drawn()
	for _, w := range []string{"web.example", "Example CA", "People", "192.0.2.80", "10.0.0.5", "AA:BB", "01:02"} {
		if strings.Contains(strings.ReplaceAll(masked, " web.example ", ""), w) {
			t.Errorf("%q is shown in Anonymous Mode:\n%s", w, masked)
		}
	}
}

// The certificate is there while the rest is looked for, and what was found stays when that
// is stopped.
func TestTheCertificateComesFirst(t *testing.T) {
	s, p := openTLS(t)
	p.take(s.u, "slow.example")
	s.push(&p.run.run)
	s.settle("the certificate", func() bool { return p.run.report != nil })
	drawnWith(t, s, "ends in 16 days", "…")
	if !p.running() || s.u.netRunning(netTLS) == "" {
		t.Error("it is not said to go on")
	}
	s.push(&p.run.stop)
	s.settle("the end", func() bool { return !p.running() })
	drawnWith(t, s, "ends in 16 days")
}

// The IP scanner opens the page on an address with its port, whatever was looked at before.
func TestAServerFoundElsewhereIsLookedAt(t *testing.T) {
	s, p := openTLS(t)
	for typed, want := range map[string]string{"192.0.2.9:993": "tls 192.0.2.9 993 tls  0", "[2001:db8::9]:25": "tls 2001:db8::9 25 smtp  0", "2001:db8::9": "tls 2001:db8::9 443 tls  0",
		"mail.example:143": "tls mail.example 143 imap  0", "https://web.example:8443/a?b": "tls web.example 8443 tls  0"} {
		p.server.SetText("other.example")
		p.run.port.SetText("5432")
		p.protocol.Selected, p.named.Value = 3, true
		p.name.SetText("other.example")
		p.take(s.u, typed)
		s.frame()
		s.push(&p.run.run)
		s.settle(typed, func() bool { return p.run.report != nil && !p.running() && p.run.report.Server == typed })
		if got := s.app.netCalls(); got[len(got)-1] != want {
			t.Errorf("%s: asked %q", typed, got[len(got)-1])
		}
	}
}

func TestATLSCheckLeavesFromTheServer(t *testing.T) {
	s := newMember(t, 1400, accounts.Operator)
	s.u.tab.Selected = indexOf(tabNetwork)
	s.u.network.view = netTLS
	s.frame()
	p := &s.u.network.pages.tls
	p.take(s.u, "web.example")
	s.push(&p.run.run)
	s.settle("the report", func() bool { return p.run.report != nil })
	if got := s.app.netCalls(); len(got) == 0 || got[len(got)-1] != "server: tls web.example 443 tls  0" {
		t.Errorf("asked %q", got)
	}
}

// Every code the packages have is said in words, and every reason a cipher has.
func TestEveryTLSFindingIsSaid(t *testing.T) {
	s, _ := openTLS(t)
	codes := map[string]bool{}
	for dir, prefix := range map[string]string{"tlscheck": "tls.", "certificate": "cert."} {
		files, _ := filepath.Glob("../../pkg/" + dir + "/*.go")
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range regexp.MustCompile(`(?:say\((?:finding\.[A-Z][a-z]+|grade), |return |code, said :?= |code = )"([a-z][A-Za-z0-9]+)"[,)\n]`).FindAllStringSubmatch(string(b), -1) {
				codes[prefix+m[1]] = true
			}
		}
	}
	reasons := []string{tlscheck.Null, tlscheck.Export, tlscheck.Anonymous, tlscheck.DES, tlscheck.RC2, tlscheck.RC4, tlscheck.TripleDES, tlscheck.IDEA, tlscheck.Static, tlscheck.CBC, tlscheck.ShortTag}
	for _, w := range reasons {
		if w != tlscheck.CBC && w != tlscheck.ShortTag { // these are only a remark in the list
			codes["tls.suite."+w] = true
		}
		if text := s.u.suiteWorth(tlscheck.Suite{Why: w}); text == w {
			t.Errorf("%s is said as %q", w, text)
		}
	}
	if len(codes) < 55 {
		t.Errorf("only %d were found: %v", len(codes), codes)
	}
	for c := range codes {
		if text := s.u.tlsFound(finding.Finding{Code: c}, &tlscheck.Report{}); text == c || !strings.Contains(text, " ") {
			t.Errorf("%s is said as %q", c, text)
		}
	}
	for c := range codes {
		f := finding.Finding{Code: c, Args: []any{"days", 3.0, "names", "b, c", "name", "a.test", "issuer", "R11", "subject", "CN=x", "text", "x", "address", "http://ca.example/r11.crt",
			"hash", "SHA-1", "bits", 1024, "count", 2, "most", 398, "versions", "TLS 1.0", "said", "go away", "error", "no"}}
		for _, protocol := range []string{"", tlscheck.PostgreSQL, "smtp"} {
			if said, want := agentWords(t).TLS(f, protocol), s.u.tlsFound(f, &tlscheck.Report{Protocol: protocol}); said != want {
				t.Errorf("an agent is told %q where the window says %q", said, want)
			}
		}
	}
	for want, f := range map[string]finding.Finding{
		"sends 2 certificates":        {Code: "cert.extra", Args: []any{"count", 2}},
		"after 41 connections, as":    {Code: "tls.cut", Args: []any{"count", 41.0}}, // as JSON has it
		"ended 1 day ago":             {Code: "cert.expired", Args: []any{"days", 1.0}},
		"ends today":                  {Code: "cert.soon", Args: []any{"days", 0}},
		"for a.test: it is for b, c.": {Code: "cert.name", Args: []any{"name", "a.test", "names", "b, c"}},
		"prime of 1024 bits":          {Code: "tls.prime", Args: []any{"bits", 1024.0}},
	} {
		if text := s.u.tlsFound(f, &tlscheck.Report{}); !strings.Contains(text, want) {
			t.Errorf("%s is said as %q", f.Code, text)
		}
	}
	missing := finding.Finding{Code: "cert.incomplete", Args: []any{"issuer", "R11", "address", "http://ca.example/r11.crt"}}
	if text := s.u.certificateFound(missing); !strings.HasSuffix(text, "It is at http://ca.example/r11.crt") {
		t.Errorf("said %q", text)
	}
	if text := s.u.tlsFound(finding.Finding{Code: "tls.wrongWords", Args: []any{"said", "SSH-2.0"}}, &tlscheck.Report{Protocol: tlscheck.SMTP}); !strings.Contains(text, "speak SMTP") || !strings.HasSuffix(text, "SSH-2.0") {
		t.Errorf("said %q", text)
	}
}
