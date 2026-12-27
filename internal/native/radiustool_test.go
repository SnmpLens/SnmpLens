package native

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/radius"
)

// radiusAsked are the requests the fake tools were given, which a test alone may read: they
// have what must be written nowhere.
var radiusAsked struct {
	sync.Mutex
	all []radius.Request
}

func lastRADIUS() radius.Request {
	radiusAsked.Lock()
	defer radiusAsked.Unlock()
	if len(radiusAsked.all) == 0 {
		return radius.Request{}
	}
	return radiusAsked.all[len(radiusAsked.all)-1]
}

const shownPrint = "AB:CD:EF"

// The answers of the fake tools: a server that lets in, one whose certificate nobody vouches
// for, one that asks for a code, and one that says nothing until it is stopped.
func (f fakeTools) TryRADIUS(ctx context.Context, q radius.Request, said func(radius.Report)) (radius.Report, error) {
	f.note("radius " + q.Server + " " + q.Method)
	radiusAsked.Lock()
	radiusAsked.all = append(radiusAsked.all, q)
	radiusAsked.Unlock()
	if f.netErr != nil {
		return radius.Report{}, f.netErr
	}
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	r := radius.Report{Server: q.Server, Address: "192.0.2.18", Port: 1812, Method: q.Method, User: q.User, Outer: q.Outer, At: at, Took: 40 * time.Millisecond, Done: true,
		Sent: []radius.Attribute{{Name: "NAS-IP-Address", Value: "192.0.2.77"}, {Name: "Calling-Station-Id", Value: "66-77-88-99-AA-BB"}}}
	shown := &radius.Shown{Version: "TLS 1.3", Cipher: "TLS_AES_128_GCM_SHA256", Certificates: []certificate.Certificate{
		{Subject: "CN=radius.example", Issuer: "CN=Example CA", Names: []string{"radius.example"}, From: at, Until: at.AddDate(1, 0, 0), Key: "RSA 2048", Signature: "SHA256-RSA", SHA256: shownPrint},
		{Subject: "CN=Example CA", Issuer: "CN=Example CA", From: at, Until: at.AddDate(9, 0, 0), Key: "ECDSA P-256", Signature: "ECDSA-SHA256", SHA256: "1234"}}}
	round := radius.Round{Sent: "Access-Request", Said: "PEAP", Octets: 441, Tries: 1, Answer: "Access-Accept", Back: "EAP-Success", Received: 251, Took: 3 * time.Millisecond}
	switch {
	case q.Server == "silent.example":
		r.Done, r.Outcome = false, ""
		said(r)
		<-ctx.Done()
		r.Outcome, r.Rounds = radius.Silent, []radius.Round{{Sent: "Access-Request", Octets: 69, Tries: 2, Why: radius.Silent}}
		return r, nil
	case q.Server == "cert.example" && !slices.Contains(q.Accepted, shownPrint):
		r.Outcome, r.Tunnel = radius.Distrusted, shown
		shown.Refused = []string{radius.CertAuthority}
		r.Findings = []radius.Finding{{Grade: radius.Bad, Code: "distrusted"}, {Grade: radius.Bad, Code: "cert.authority", Args: []any{"issuer", "CN=Example CA", "link", false}}}
		return r, nil
	case q.Server == "otp.example" && q.State == nil:
		r.Outcome, r.State, r.Message = radius.Challenged, []byte{1, 2, 3}, "Enter the code of your telephone"
		r.Findings = []radius.Finding{{Grade: radius.Note, Code: "challenged"}}
		return r, nil
	}
	r.Outcome, r.VLAN, r.Whole, r.Message, r.Rounds = radius.Accepted, "42", true, "Hello "+q.User, []radius.Round{round}
	r.Attributes = []radius.Attribute{{Name: "Tunnel-Private-Group-Id", Value: "42", Tag: 1}, {Name: "Session-Timeout", Value: "3600"},
		{Name: "Reply-Message", Value: "Hello " + q.User}, {Name: "MS-MPPE-Send-Key", Hidden: 50}, {Name: "Class", Value: "0x616c696365 (alice)"}}
	if radius.InTunnel(q.Method) {
		r.Tunnel = shown
	}
	r.Findings = []radius.Finding{{Grade: radius.Good, Code: "accepted", Args: []any{"user", q.User, "ms", 40.25}}, {Grade: radius.Good, Code: "vlan", Args: []any{"vlan", "42"}},
		{Grade: radius.Warn, Code: "cert.soon", Args: []any{"days", 3.0, "link", true}}}
	return r, nil
}

func openRADIUS(t *testing.T) (*shell, *radiusTool) {
	t.Helper()
	s := openNetwork(t, netRADIUS)
	s.frame()
	return s, &s.u.network.pages.radius
}

func (p *radiusTool) settled(s *shell, what string) {
	s.settle(what, func() bool { return p.ask.report != nil && p.ask.cancel == nil })
	s.frame()
}

// What is typed to try an account is given to the tools and is nowhere else: not in the
// report, in what is copied or saved, nor in what an agent is told.
func TestAnAccountIsTriedOnce(t *testing.T) {
	s, p := openRADIUS(t)
	drawnWith(t, s, "Tries one account, once")
	s.said = nil
	s.push(&p.ask.run)
	p.server.SetText(" radius.example ")
	s.push(&p.ask.run)
	p.secret.SetText("shared words")
	s.push(&p.ask.run)
	s.settle("what is missing", func() bool { return len(s.said) == 3 })
	s.saysAll("what is missing", strings.Join(s.said, "\n"), "Name the RADIUS server", "Type the secret", "Type the name of the account")
	if got := s.app.netCalls(); len(got) != 0 {
		t.Fatalf("asked %q", got)
	}

	p.user.SetText("alice")
	p.password.SetText("wonderland")
	p.method.Selected = slices.Index(radius.Methods, radius.PEAP)
	p.name.SetText("radius.example")
	p.more.open = true
	p.outer.SetText("anonymous")
	p.portType.Selected = 2
	p.calling.SetText("66-77-88-99-AA-BB")
	s.frame()
	s.push(&p.ask.run)
	p.settled(s, "the report")
	if got := s.app.netCalls(); !slices.Equal(got, []string{"radius radius.example peap"}) {
		t.Errorf("asked %q", got)
	}
	q := lastRADIUS()
	want := radius.Request{Server: "radius.example", Method: radius.PEAP, Secret: "shared words", User: "alice", Password: "wonderland", Outer: "anonymous", Name: "radius.example",
		PortType: 15, Calling: "66-77-88-99-AA-BB", MTU: radius.UsualMTU, Timeout: radius.UsualWait}
	if a, b := marshalled(t, q), marshalled(t, want); a != b {
		t.Errorf("asked with\n%s\nand not\n%s", a, b)
	}

	drawnWith(t, s, "The server lets alice in, in 40.250 ms.", "put in VLAN 42", "RadSec: The certificate ends in 3 days.", "Hello alice")
	text := sectionsText(s.u.radiusSections())
	s.saysAll("the report", text, "[ok] The server lets alice in", "[!] ", "Tunnel-Private-Group-Id:1\t42", "Session-Timeout\t3600 (1h 0m 0s)", "MS-MPPE-Send-Key\t50 octets, not shown",
		"SHA-256 fingerprint: "+shownPrint, "Certificates sent with it", "1\tAccess-Request · PEAP\tAccess-Accept · EAP-Success\t441 → 251\t1\t3.000 ms", "NAS-IP-Address: 192.0.2.77", "PEAP (MS-CHAPv2)")
	s.u.files = &fakeDialogs{path: filepath.Join(t.TempDir(), "r.json")}
	s.push(&p.ask.save)
	var saved []byte
	var back radius.Report
	s.settle("the file", func() bool {
		saved, _ = os.ReadFile(s.u.files.(*fakeDialogs).path)
		return json.Unmarshal(saved, &back) == nil && back.VLAN == "42"
	})
	var said screenSaid
	s.u.networkSaid(&said, true)
	told := strings.Join(said.lines, "\n")
	s.saysAll("the screen", told, "RADIUS test", "about: radius.example", "one account was tried by peap", "put in VLAN 42")
	for where, text := range map[string]string{"report": text, "file": string(saved), "agent": told, "page": s.drawn()} {
		for _, secret := range []string{"wonderland", "shared words"} {
			if strings.Contains(text, secret) {
				t.Errorf("%q is in the %s", secret, where)
			}
		}
	}

	// Who comes in is masked as the addresses are, wherever the server repeats it.
	s.u.anon.on = true
	if text := sectionsText(s.u.radiusSections()); strings.Contains(text, "alice") || strings.Contains(text, "616c696365") || strings.Contains(text, "192.0.2.") || strings.Contains(text, "radius.example") || strings.Contains(text, "66-77") {
		t.Errorf("not masked:\n%s", text)
	}
	if s.frame(); p.user.Mask == 0 {
		t.Error("the name typed is drawn")
	}
	s.u.anon.on = false

	// One that says nothing is stopped with what is known of it.
	p.server.SetText("silent.example")
	s.push(&p.ask.run)
	s.settle("the first silence", func() bool { return p.ask.report != nil })
	if !p.running() {
		t.Error("it does not go on")
	}
	s.push(&p.ask.stop)
	p.settled(s, "the end")
	drawnWith(t, s, "no answer")
}

// Nothing is given to a server whose certificate nobody vouches for, until the person has
// seen it: then with that one alone, and with no other server.
func TestACertificateIsGoneOnWith(t *testing.T) {
	s, p := openRADIUS(t)
	p.server.SetText("cert.example")
	p.secret.SetText("x")
	p.method.Selected = slices.Index(radius.Methods, radius.EAPTLS)
	s.push(&p.ask.run)
	if len(s.app.netCalls()) != 0 {
		t.Fatal("it is tried without a certificate")
	}
	p.person.certificate.SetText("the certificate\n")
	p.person.key.SetText("the private key")
	p.other.Value = true
	p.ca.SetText("the authority")
	s.push(&p.ask.run)
	p.settled(s, "the certificate")
	drawnWith(t, s, "is not trusted, so the try stopped there", "Example CA", shownPrint, "Go on with this certificate")
	if strings.Contains(s.drawn(), "the private key") {
		t.Error("the key is drawn")
	}
	if q := lastRADIUS(); len(q.Accepted) != 0 || q.UserCertificate != "the certificate" || q.UserKey != "the private key" || q.CA != "the authority" || q.User != "" || q.Password != "" {
		t.Errorf("%+v", q)
	}
	p.server.SetText("radius.example") // typed meanwhile: what is gone on with is what was shown
	s.push(&p.goOn)
	s.settle("what it comes to", func() bool { return p.ask.report != nil && p.ask.report.Outcome == radius.Accepted })
	if q := lastRADIUS(); !slices.Equal(q.Accepted, []string{shownPrint}) || q.Server != "cert.example" {
		t.Errorf("%+v", q)
	}
	p.server.SetText("radius.example")
	s.push(&p.ask.run)
	p.settled(s, "another server")
	if q := lastRADIUS(); len(q.Accepted) != 0 {
		t.Errorf("another server may show it: %+v", q)
	}
}

// What a server asks for is given in another try, with what goes with it, and is kept no
// longer than the password is.
func TestACodeIsAnswered(t *testing.T) {
	s, p := openRADIUS(t)
	p.server.SetText("otp.example")
	p.secret.SetText("x")
	p.user.SetText("alice")
	p.password.SetText("wonderland")
	s.push(&p.ask.run)
	p.settled(s, "the question")
	drawnWith(t, s, "asks for something more", "Enter the code of your telephone", "Your answer:")
	s.push(&p.answer)
	if n := len(s.app.netCalls()); n != 1 {
		t.Errorf("nothing is an answer: %d", n)
	}
	p.code.SetText(" 123456 ")
	p.server.SetText("radius.example") // who asked for the code is who is told it
	p.port.SetText("1645")
	s.push(&p.answer)
	s.settle("the answer", func() bool { return p.ask.report != nil && p.ask.report.Outcome == radius.Accepted })
	if q := lastRADIUS(); q.Answer != "123456" || q.Server != "otp.example" || q.Port != 0 || string(q.State) != "\x01\x02\x03" || q.User != "alice" {
		t.Errorf("%+v", q)
	}
	if p.code.Text() != "" {
		t.Error("the code stays")
	}
}

// A try that was stopped has no verdict, and no card with nothing in it.
func TestATryThatWasStoppedHasNoVerdict(t *testing.T) {
	s, p := openRADIUS(t)
	p.ask.report, p.ask.version = &radius.Report{Server: "radius.example", Address: "10.0.0.7", At: time.Now()}, p.ask.version+1
	s.frame()
	if drawn := s.drawn(); strings.Contains(drawn, "Verdict") || !strings.Contains(drawn, "What was asked") {
		t.Errorf("drawn:\n%s", drawn)
	}
}

// Over RadSec there is another port, a secret of its own, and this side may have a
// certificate; Status-Server has no account.
func TestTheFormAsksForWhatIsNeeded(t *testing.T) {
	s, p := openRADIUS(t)
	drawn := func(want bool, words ...string) {
		t.Helper()
		s.frame()
		text := s.drawn()
		for _, w := range words {
			if strings.Contains(text, w) != want {
				t.Errorf("%q drawn: %t", w, !want)
			}
		}
	}
	drawn(true, "User:", "Password:")
	drawn(false, "Name in its certificate:", "NAS-Identifier", "Outer name:")
	p.method.Selected = slices.Index(radius.Methods, radius.Status)
	drawn(false, "User:", "Password:")
	p.over.Selected = 1
	p.certified.Value = true
	p.more.open = true
	drawn(true, "Name in its certificate:", "Certificate of this client", "Its private key", "2083", "NAS-Identifier", "TLS 1.2 at most")
	drawn(false, "Calling-Station-Id")
	p.server.SetText("radius.example")
	p.client.certificate.SetText("mine")
	p.client.key.SetText("my key")
	p.user.SetText("alice")
	p.password.SetText("wonderland")
	p.port.SetText("2084")
	p.wait.SetText("3")
	p.oldTLS.Value = true
	s.push(&p.ask.run)
	p.settled(s, "the report")
	want := radius.Request{Server: "radius.example", Port: 2084, Method: radius.Status, TLS: true, Certificate: "mine", Key: "my key", OldTLS: true, MTU: radius.UsualMTU, Timeout: 3 * time.Second}
	if a, b := marshalled(t, lastRADIUS()), marshalled(t, want); a != b {
		t.Errorf("asked with\n%s\nand not\n%s", a, b)
	}
	p.wait.SetText("0")
	s.push(&p.ask.run)
	if n := len(s.app.netCalls()); n != 1 {
		t.Errorf("asked %d times", n)
	}
}

// What is typed in the list of the tools comes whole, and the port of another server goes.
func TestAServerIsTakenWithItsPort(t *testing.T) {
	s, p := openRADIUS(t)
	p.port.SetText("9")
	for _, typed := range []string{"[2001:db8::5]:1645", "192.0.2.5:1645", "radius.example"} {
		p.take(s.u, " "+typed+" ")
		if p.server.Text() != typed || p.port.Text() != "" {
			t.Errorf("%q is taken as %q and %q", typed, p.server.Text(), p.port.Text())
		}
	}
}

func TestAnAccountIsTriedFromTheServerByAnOperator(t *testing.T) {
	s, p := openRADIUS(t)
	p.server.SetText("radius.example")
	p.secret.SetText("x")
	p.user.SetText("alice")
	s.as(accounts.Reader)
	s.frame()
	if s.shows(&p.ask.run) {
		t.Error("a reader tries accounts from the server")
	}
	s.u.tryRADIUS(nil, "")
	s.as(accounts.Operator)
	s.frame()
	s.push(&p.ask.run)
	p.settled(s, "the report")
	if got := s.app.netCalls(); !slices.Equal(got, []string{"server: radius radius.example pap"}) {
		t.Errorf("asked %q", got)
	}
}

// Every finding pkg/radius has is said in words, with all it was given.
func TestEveryRADIUSFindingIsSaid(t *testing.T) {
	s, _ := openRADIUS(t)
	b, err := os.ReadFile("../../pkg/radius/report.go")
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?:(?:say|also)\((?:Good|Note|Warn|Bad), |alert :?= )"([A-Za-z.]+)"`).FindAllStringSubmatch(string(b), -1) {
		codes[m[1]] = true
	}
	if len(codes) < 60 {
		t.Errorf("only %d were found", len(codes))
	}
	for c := range codes {
		if text := s.u.radiusFinding(radius.Finding{Code: c}); text == c || !strings.Contains(text, " ") {
			t.Errorf("%s is said as %q", c, text)
		}
	}
}
