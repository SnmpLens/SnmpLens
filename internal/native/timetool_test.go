package native

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/ntp"
)

// The answers of the fake tools: a server at stratum 2 that takes any key, one that never
// answers, and one that is refused.
func (f fakeTools) AskTime(ctx context.Context, q ntp.Request, said func(ntp.Report)) (ntp.Report, error) {
	about := "time " + q.Server + " " + strconv.Itoa(q.Readings)
	if q.Key != nil {
		about += " " + q.Key.Kind + " " + strconv.Itoa(int(q.Key.ID))
	}
	f.note(about)
	if f.netErr != nil {
		return ntp.Report{}, f.netErr
	}
	r := ntp.Report{Server: q.Server, Address: "192.0.2.123", Port: 123, At: time.Now()}
	if q.Server == "silent.example" {
		r.Versions = []ntp.Exchange{{Version: 4, Sent: r.At, Asked: 48, Why: ntp.Silent}}
		said(r)
		<-ctx.Done()
		return r, nil
	}
	a := &ntp.Packet{Version: 4, Mode: ntp.ModeServer, Stratum: 2, Poll: 6, Precision: -23, RootDelay: 3 * time.Millisecond, RootDispersion: time.Millisecond,
		Reference: [4]byte{198, 51, 100, 7}, Updated: ntp.Stamp(r.At.Add(-90 * time.Second)), Receive: ntp.Stamp(r.At.Add(20 * time.Millisecond)), Transmit: ntp.Stamp(r.At.Add(20 * time.Millisecond))}
	good := ntp.Exchange{Version: 4, Sent: r.At, Asked: 48, Octets: 48, Answer: a, Offset: 15 * time.Millisecond, Delay: 10 * time.Millisecond}
	switch q.Server {
	case "behind.example":
		good.Offset = -252 * time.Second
	case "lost.example":
		a.Leap = ntp.NotSynchronised
	}
	r.Readings = []ntp.Exchange{good}
	r.Versions = []ntp.Exchange{good, {Version: 3, Sent: r.At, Asked: 48, Why: ntp.Silent}}
	r.Told = &ntp.Told{Asked: 12, Octets: 480, Vars: []ntp.Var{{Name: "system", Value: "Linux"}}, Peers: []ntp.Peer{{Selected: 6, Vars: []ntp.Var{{Name: "srcadr", Value: "198.51.100.7"}, {Name: "offset", Value: "0.25"}}}}}
	r.Findings = []ntp.Finding{{Grade: ntp.Warn, Code: "control", Args: []any{"octets", 480.0, "asked", 12.0}}, {Grade: ntp.Good, Code: "set", Args: []any{"stratum", 2}}}
	if q.Key != nil {
		r.Key = &ntp.Keyed{ID: q.Key.ID, Kind: q.Key.Kind, With: good, Signed: true, Tried: true}
	}
	r.Done = true
	return r, nil
}

func (f fakeTools) CheckNTS(_ context.Context, q ntp.NTSRequest, _ func(ntp.NTSReport)) (ntp.NTSReport, error) {
	f.note("nts " + q.Server + " " + strconv.FormatBool(q.Anyway) + " " + strconv.Itoa(len(q.CA)))
	at := time.Now()
	a := &ntp.Packet{Version: 4, Mode: ntp.ModeServer, Stratum: 1, Reference: [4]byte{'G', 'P', 'S'}}
	return ntp.NTSReport{Server: q.Server, Address: "192.0.2.123", Port: ntp.KEPort, At: at,
		Secured:    &ntp.Secured{Version: "TLS 1.3", Cipher: "TLS_AES_128_GCM_SHA256", Certificates: []ntp.Certificate{{Subject: "CN=ntp.example", Issuer: "CN=Example CA", Names: []string{"ntp.example"}, From: at, Until: at.Add(time.Hour), Key: "ECDSA P-256"}}},
		Agreed:     &ntp.Agreed{Algorithm: ntp.SIV256, Cookies: 8, Length: 104},
		Offers:     []ntp.Offer{{ID: ntp.SIV256, Name: "AES-SIV-CMAC-256", Taken: true}},
		TimeServer: "192.0.2.123:123", Readings: []ntp.SealedReading{{Exchange: ntp.Exchange{Version: 4, Sent: at, Answer: a, Asked: 228, Octets: 228}, Sealed: true, Cookies: 1}},
		Damaged:  &ntp.Exchange{Version: 4, Why: ntp.Silent},
		Findings: []ntp.Finding{{Grade: ntp.Note, Code: "nts.noNak"}, {Grade: ntp.Good, Code: "nts.sealed", Args: []any{"count", 1}}}, Done: true}, nil
}

func (f fakeTools) LoadTime(_ context.Context, l ntp.Load, _ func(ntp.LoadReport)) (ntp.LoadReport, error) {
	f.note("load " + l.Server + " " + l.What + " " + strconv.Itoa(l.Rate) + " " + strconv.Itoa(l.Seconds) + " " + strconv.FormatBool(l.Climb))
	return ntp.LoadReport{Server: l.Server, Address: "10.0.0.5", Port: 123, At: time.Now(), Held: 800, Broke: 1000,
		Seconds: []ntp.Second{{At: 0, Rate: 800, Sent: 800, Answered: 800, Half: time.Millisecond, Most95: 2 * time.Millisecond, Most99: 3 * time.Millisecond, Longest: 4 * time.Millisecond},
			{At: 1, Rate: 1000, Sent: 1000, Answered: 700, Half: 5 * time.Millisecond, Most95: 6 * time.Millisecond, Most99: 7 * time.Millisecond, Longest: 8 * time.Millisecond}},
		Findings: []ntp.Finding{{Grade: ntp.Note, Code: "load.held", Args: []any{"held", 800, "broke", 1000}}}, Done: true}, nil
}

func openTime(t *testing.T) *shell {
	t.Helper()
	s := openNetwork(t, netTime)
	s.frame()
	return s
}

func drawnWith(t *testing.T, s *shell, want ...string) {
	t.Helper()
	s.frame()
	drawn := s.drawn()
	for _, w := range want {
		if !strings.Contains(drawn, w) {
			t.Errorf("%q is not drawn:\n%s", w, drawn)
		}
	}
}

func TestATimeServerIsAnalysed(t *testing.T) {
	s := openTime(t)
	p := &s.u.network.tools.time
	s.push(&p.ask.run)
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("a server that has no name is asked: %q", got)
	}
	p.server.SetText(" ntp.example ")
	p.key.kind.Selected = 1 + slices.Index(ntp.KeyKinds, "SHA256")
	p.key.id.SetText("12")
	p.key.secret.SetText("not to be drawn")
	s.frame()
	s.push(&p.ask.run)
	s.settle("the report", func() bool { return p.ask.report != nil && p.ask.cancel == nil })
	if got := s.app.netCalls(); !slices.Equal(got, []string{"time ntp.example 4 SHA256 12"}) {
		t.Errorf("asked %q", got)
	}
	drawnWith(t, s, "at stratum 2", "480 octets for 12", "15.000 ms ahead of", "192.0.2.123:123", "0xC6336407")
	text := sectionsText(s.u.timeSections())
	for _, w := range []string{"[ok] The server has the time, at stratum 2.", "[!]", "-23 (119", "6 (1m 4s)", "NTPv3\tno answer", "SHA256, 12", "system: Linux", "198.51.100.7\tfollowed\t-\t0.25 ms"} {
		if !strings.Contains(text, w) {
			t.Errorf("%q is not in the report:\n%s", w, text)
		}
	}
	if strings.Contains(text, "not to be drawn") || strings.Contains(s.drawn(), "not to be drawn") {
		t.Error("the key is written")
	}

	// As JSON, whole and without the key.
	s.u.files = &fakeDialogs{path: filepath.Join(t.TempDir(), "r.json")}
	s.push(&p.ask.save)
	var back timeReport
	s.settle("the file", func() bool {
		b, err := os.ReadFile(s.u.files.(*fakeDialogs).path)
		return err == nil && json.Unmarshal(b, &back) == nil && back.Time != nil
	})
	if back.Time.Best() == nil || back.Time.Key == nil || back.Time.Key.ID != 12 || back.NTS != nil {
		t.Errorf("%+v", back)
	}

	// An agent asked about it knows what was found.
	var said screenSaid
	s.u.networkSaid(&said, true)
	s.saysAll("the screen", strings.Join(said.lines, "\n"), "time servers", "about: ntp.example", "stratum 2, offset 15ms", "at stratum 2.")
	if strings.Contains(strings.Join(said.lines, "\n"), "not to be drawn") {
		t.Error("the key is given to the agent")
	}

	// Its names and addresses are masked, in what is copied too.
	s.u.anon.on = true
	if text := sectionsText(s.u.timeSections()); strings.Contains(text, "192.0.2.123") || strings.Contains(text, "ntp.example") || strings.Contains(text, "198.51.100.7") || strings.Contains(text, "0xC6336407") {
		t.Errorf("not masked:\n%s", text)
	}
	s.u.anon.on = false

	// One that never answers says so meanwhile, and is stopped with what it has.
	p.server.SetText("silent.example")
	p.key.kind.Selected = 0
	s.push(&p.ask.run)
	s.settle("the first silence", func() bool { return p.ask.report != nil })
	drawnWith(t, s, "Asking…", "no answer")
	s.push(&p.ask.stop)
	s.settle("the end", func() bool { return p.ask.cancel == nil })
	if p.ask.report == nil || p.ask.failed != "" {
		t.Errorf("stopped: %+v", p.ask)
	}

	s.app.netErr = errors.New("no such host")
	s.push(&p.ask.run)
	s.settle("the failure", func() bool { return p.ask.failed != "" })
	drawnWith(t, s, "It failed: no such host")
}

// With its box ticked, the same press tests the server's NTS beside its time.
func TestNTSIsTested(t *testing.T) {
	s := openTime(t)
	p := &s.u.network.tools.time
	p.server.SetText("nts.example")
	p.nts.Value, p.other.Value, p.anyway.Value = true, true, true
	s.push(&p.more.click)
	drawnWith(t, s, "NTS port:", "Trust another authority")
	p.ca.SetText("NO CERTIFICATE")
	s.push(&p.ask.run)
	if got := s.app.netCalls(); len(got) > 0 || p.ask.gen > 0 {
		t.Errorf("asked %q with an authority that is none", got)
	}
	web := httptest.NewTLSServer(nil)
	defer web.Close()
	authority := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw}))
	p.ca.SetText(authority)
	s.push(&p.ask.run)
	s.settle("the report", func() bool { return p.ask.report != nil && p.ask.cancel == nil })
	got := s.app.netCalls()
	slices.Sort(got)
	if !slices.Equal(got, []string{fmt.Sprintf("nts nts.example true %d", len(strings.TrimSpace(authority))), "time nts.example 4"}) {
		t.Errorf("asked %q", got)
	}
	drawnWith(t, s, "sealed with the keys", "at stratum 2")
	text := sectionsText(s.u.timeSections())
	for _, w := range []string{"NTS · Connection", "TLS 1.3, TLS_AES_128_GCM_SHA256", "CN=Example CA", "8, of 104 octets", "Damaged cookie: no answer", "AES-SIV-CMAC-256: accepted", "480 octets for 12"} {
		if !strings.Contains(text, w) {
			t.Errorf("%q is not in the report:\n%s", w, text)
		}
	}
	if n := strings.Count(text, "Verdict"); n != 1 {
		t.Errorf("%d verdicts", n)
	}
}

// The servers the settings refer to are offered, and the first is asked when none is typed.
func TestTheReferencesAreOffered(t *testing.T) {
	s := openTime(t)
	p := &s.u.network.tools.time
	s.u.m.head.refs = app.References{Time: "ntp1.example, ntp2.example"}
	drawnWith(t, s, "References", "ntp1.example")
	s.u.askTime()
	s.settle("the report", func() bool { return p.ask.report != nil && p.ask.cancel == nil })
	if got := s.app.netCalls(); !slices.Equal(got, []string{"time ntp1.example 4"}) || p.server.Text() != "ntp1.example" {
		t.Errorf("asked %q", got)
	}
}

// Nothing leaves before what is about to is said and confirmed.
func TestALoadIsConfirmed(t *testing.T) {
	s := openTime(t)
	p := &s.u.network.tools.time
	p.server.SetText("ntp.lab")
	s.push(&p.openLoad)
	p.rate.SetText("200000")
	s.push(&p.load.run)
	if p.asking != nil {
		t.Error("a rate past the bound is taken")
	}
	p.rate.SetText("2000")
	p.seconds.SetText("5")
	s.push(&p.load.run)
	drawnWith(t, s, "2,000 requests a second for 5 s to ntp.lab: 10,000 in all", "Only load a server that is yours")
	s.push(&p.abort)
	if p.asking != nil || len(s.app.netCalls()) != 0 {
		t.Errorf("given up: %v", s.app.netCalls())
	}
	p.climb.Value = true
	s.push(&p.load.run)
	drawnWith(t, s, "up to 2,000 a second, until it loses some")
	s.push(&p.confirm)
	s.settle("the load", func() bool { return p.load.report != nil })
	if got := s.app.netCalls(); !slices.Equal(got, []string{"load ntp.lab time 2000 5 true"}) {
		t.Errorf("sent %q", got)
	}
	drawnWith(t, s, "follows up to 800 requests a second, and loses some at 1,000", "Requests a second")
	if r := p.whole(); r == nil || r.Load == nil || r.Time != nil {
		t.Errorf("saved: %+v", r)
	}
	// A second nothing answered has no time, and least of all the best there is.
	none := *p.load.report
	none.Seconds = []ntp.Second{{Rate: 100, Sent: 100}}
	for _, sec := range s.u.stressSections(&none) {
		if text := fmt.Sprint(sec.facts, sec.rows); strings.Contains(text, "0 ns") {
			t.Errorf("a time is given: %s", text)
		}
	}
	if got := string(loadCSV(p.load.report)); !strings.Contains(got, "\n1,1000,1000,700,300,0,5.000,6.000,7.000,8.000\n") {
		t.Errorf("%s", got)
	}
}

// In a team a load that leaves from the server is an administrator's.
func TestALoadFromTheServerIsAnAdministrators(t *testing.T) {
	s := newMember(t, 1400, accounts.Operator)
	s.u.tab.Selected = indexOf(tabNetwork)
	s.u.network.view = netTime
	s.frame()
	p := &s.u.network.tools.time
	p.server.SetText("ntp.lab")
	s.frame()
	s.u.askLoad()
	if p.asking != nil {
		t.Error("an operator loads a server from the team's")
	}
	s.u.network.from.pick.Selected = fromHere
	s.u.askLoad()
	if p.asking == nil {
		t.Error("nor from their own computer")
	}
}

// This computer answers for real, to whoever asks on it, from the simulator, and stops when
// it is told to.
func TestThisComputerAnswersTheTime(t *testing.T) {
	s := newShell(t, 1400)
	s.u.openSimulator()
	s.settle("the simulator", func() bool { return s.u.sim.read })
	l := &s.u.timeServe
	busy, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(busy.LocalAddr().String())
	l.port.SetText(port)
	s.u.serveTime()
	if l.service != nil || l.failed == "" {
		t.Error("it answers on a port that is taken")
	}
	drawnWith(t, s, "This computer cannot answer")
	busy.Close()
	s.u.sim.list.Position.BeforeEnd = true
	s.u.sim.list.Position.First = 99
	s.frame()
	s.push(&l.start)
	if l.service == nil {
		t.Fatal(l.failed)
	}
	defer s.u.stopServingTime()
	at := l.service.Addr().String()
	ask := func() ntp.Report {
		r, err := ntp.Analyse(t.Context(), ntp.Request{Server: at, Readings: 1, Every: 100 * time.Millisecond}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := ask(); r.Best() == nil {
		t.Errorf("%+v", r)
	}
	l.read = time.Time{}
	s.frame()
	drawnWith(t, s, "answers as a time server on "+at, "clients: 1", "127.0.0.1")

	// It answers otherwise at once, and goes on once the simulator is closed.
	l.as.Selected = serveDeny
	w, ok := s.u.serving()
	if err := l.service.Change(w); !ok || err != nil {
		t.Fatal(err)
	}
	if r := ask(); r.Best() != nil {
		t.Errorf("it does not refuse: %+v", r)
	}
	s.u.sim.open = false
	s.frame()
	if r := ask(); len(r.Versions) == 0 || r.Versions[0].Answer == nil {
		t.Errorf("it stopped with the simulator: %+v", r)
	}
	s.u.openSimulator()
	s.settle("the simulator again", func() bool { return s.u.sim.read })
	s.push(&l.stop)
	if l.service != nil {
		t.Error("it goes on")
	}
	drawnWith(t, s, "No longer answering")
}

// Every finding pkg/ntp has is said in words, and none is said as its code.
func TestEveryFindingIsSaid(t *testing.T) {
	s := openTime(t)
	files, _ := filepath.Glob("../../pkg/ntp/*.go")
	codes := map[string]bool{ntp.Silent: true, ntp.Refused: true, ntp.Unreachable: true}
	for _, w := range []string{ntp.WrongOrigin, ntp.WrongMode, ntp.WrongOrder, ntp.WrongRead} {
		codes["wrong."+w] = true
	}
	for _, w := range []string{ntp.CertExpired, ntp.CertName, ntp.CertAuthority, ntp.CertOther} {
		codes["nts.cert."+w] = true
	}
	said := regexp.MustCompile(`(?:say\((?:Good|Note|Warn|Bad), |Failed[^=\n]* = )"([A-Za-z.]+[A-Za-z])"([,) \n])`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range said.FindAllStringSubmatch(string(b), -1) {
			codes[m[1]] = true
		}
	}
	if len(codes) < 50 {
		t.Errorf("only %d were found", len(codes))
	}
	for c := range codes {
		text := s.u.findingText(ntp.Finding{Code: c})
		if text == c || !strings.Contains(text, " ") {
			t.Errorf("%s is said as %q", c, text)
		}
		f := ntp.Finding{Code: c, Args: []any{"ms", 90000.0, "seconds", 59, "code", "RATE", "stratum", 2, "lost", 1200, "of", 4000.0, "count", 3, "id", 7, "kind", "MD5",
			"octets", 4096, "asked", 48, "days", 1, "held", 1000, "broke", 2000, "second", 61, "server", "time.example"}}
		if said, want := agentWords(t).Time(f), s.u.findingText(f); said != want {
			t.Errorf("an agent is told %q where the window says %q", said, want)
		}
	}
}
