package native

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/snmpdiag"
)

// DiagnoseSNMP answers for a switch behind a firewall that drops fragments; for one that
// never answers, until it is stopped; and for a user the device does not know.
func (f fakeTools) DiagnoseSNMP(ctx context.Context, q app.SNMPDiagnosis, said func(snmpdiag.Report)) (snmpdiag.Report, error) {
	f.note(strings.Join([]string{"snmp", q.Target, q.Whose, q.Profile, q.Version, q.Community, q.V3.User, q.V3.SecLevel, q.V3.AuthPass, q.V3.PrivPass}, " "))
	r := snmpdiag.Report{Target: q.Target, Address: q.Target, Port: 161, At: time.Now(), From: "192.0.2.10", WaitMs: 2000, Walk: 50,
		As: snmpdiag.As{Whose: q.Whose, Version: "v2c"}}
	if q.Whose == snmpdiag.WhoseProfile {
		r.As.Name = "Edge"
	}
	switch {
	case f.netErr != nil:
		return r, f.netErr
	case q.Target == "10.0.0.5":
		said(r)
		<-ctx.Done()
		return r, nil
	case q.Version == "v3":
		r.As = snmpdiag.As{Whose: q.Whose, Version: "v3", Level: "AuthPriv", Auth: "SHA", Priv: "AES"}
		r.Engine = &snmpdiag.Engine{State: snmpdiag.Answered, TookMs: 0.4, ID: "80000009030011223344aa", Vendor: "ciscoSystems", Holds: "00:11:22:33:44:aa", Boots: 1234, UpSec: 90061, Takes: 1500}
		r.Versions = []snmpdiag.Try{{Version: "v3", Level: "AuthPriv", State: snmpdiag.Denied, Why: snmpdiag.WhyUser, TookMs: 0.51}}
		r.Findings = []snmpdiag.Finding{{Grade: snmpdiag.Bad, Code: "unknownUser"}}
		r.Asked, r.Done = 2, true
		return r, nil
	}
	r.Echo = &snmpdiag.Echo{Sent: 3, Back: 3, AvgMs: 0.42}
	r.Engine = &snmpdiag.Engine{State: snmpdiag.Silent}
	r.Versions = []snmpdiag.Try{{Version: "v2c", State: snmpdiag.Answered, TookMs: 12.345}, {Version: "v1", State: snmpdiag.Silent}}
	said(r)
	r.Device = &snmpdiag.Device{Name: "core-sw-01", Text: "a switch of the lab", OID: "1.3.6.1.4.1.9.1.1", Vendor: "ciscoSystems", UpSec: 90061}
	r.Opens = []snmpdiag.Subtree{{Name: snmpdiag.SeesSystem, OID: "1.3.6.1.2.1.1", State: snmpdiag.Answered}, {Name: snmpdiag.SeesHost, OID: "1.3.6.1.2.1.25", State: snmpdiag.Nothing}}
	r.Speed = &snmpdiag.Speed{Sent: 10, Lost: 1, TimesMs: []float64{11, 12, 40}, LeastMs: 11, HalfMs: 12, MostMs: 40}
	r.Size = &snmpdiag.Size{Held: 1469, Broke: 1520, Values: 20, Tries: []snmpdiag.SizeTry{{Asked: 10, Values: 10, Octets: 400, State: snmpdiag.Answered, TookMs: 13},
		{Asked: 60, About: 1520, State: snmpdiag.Silent}, {Asked: 38, Values: 38, Octets: 1469, State: snmpdiag.Answered, TookMs: 14}}}
	r.Findings = []snmpdiag.Finding{{Grade: snmpdiag.Bad, Code: "piecesLost", Args: []any{"held", 1469, "values", 20}},
		{Grade: snmpdiag.Warn, Code: "slow", Args: []any{"took", 1200.25, "wait", 2}},
		{Grade: snmpdiag.Good, Code: "answers", Args: []any{"version", "v2c", "took", 12.345}}}
	r.Asked, r.Done = 57, true
	return r, nil
}

func openSNMP(t *testing.T) (*shell, *snmpTool) {
	t.Helper()
	s := openNetwork(t, netSNMP)
	return s, &s.u.network.pages.snmp
}

// diagnosed asks and waits for the end of it.
func (s *shell) diagnosed() {
	s.t.Helper()
	p := &s.u.network.pages.snmp
	s.frame()
	s.push(&p.ask.run)
	s.settle("the end of it", func() bool { return p.ask.cancel == nil && (p.ask.report != nil || p.ask.failed != "") })
	s.frame()
}

// What can be chosen follows what the device is, and what is typed is given to whoever asks
// and shown nowhere.
func TestADeviceIsAskedAsItsTargetIs(t *testing.T) {
	s, p := openSNMP(t)
	said := s.said
	s.push(&p.ask.run)
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("nothing is asked %q", got)
	}
	s.settle("what is missing", func() bool { return len(s.said) > len(said) })

	// Of an address that is no target there is nothing of its own.
	if got := p.offers; len(got) != 3 || got[0].whose != snmpdiag.WhoseDefaults || got[1] != (snmpAs{snmpdiag.WhoseProfile, "p-edge"}) || got[2].whose != snmpdiag.WhoseTyped {
		t.Errorf("offered %+v", got)
	}
	// A target is found by its name, and asked as it is asked.
	p.device.SetText("Core")
	s.frame()
	drawnWith(t, s, "This target’s: Default · v2c")
	s.diagnosed()
	p.picked = snmpAs{snmpdiag.WhoseProfile, "p-edge"}
	s.frame()
	drawnWith(t, s, "Profile: Edge · v2c")
	s.diagnosed()
	p.picked = snmpAs{whose: snmpdiag.WhoseTyped}
	p.community.SetText("wonderland")
	s.frame()
	drawnWith(t, s, "Community:")
	s.diagnosed()
	p.version.Selected = indexIn(versions, "v3")
	p.user.user.SetText("alice")
	p.user.authPass.SetText("looking glass")
	p.user.privPass.SetText("mad hatter")
	s.frame()
	drawnWith(t, s, "Security Level:", "Privacy Password:")
	s.diagnosed()
	if got, want := s.app.netCalls(), []string{"snmp 10.0.0.1 own       ", "snmp 10.0.0.1 profile p-edge      ",
		"snmp 10.0.0.1 typed  v2c wonderland    ", "snmp 10.0.0.1 typed  v3  alice AuthPriv looking glass mad hatter"}; !slices.Equal(got, want) {
		t.Errorf("asked %q\nand not %q", got, want)
	}
	drawnWith(t, s, "The device does not know this user.", "SNMPv3, AuthPriv", "refused: unknown user", "1,234", "1d 1h 1m", "1,500 octets", "those typed · SNMPv3, AuthPriv · SHA · AES-128")

	var told screenSaid
	s.u.networkSaid(&told, true)
	everything := s.drawn() + sectionsText(s.u.snmpSections()) + strings.Join(told.lines, "\n") + strings.Join(s.said, "\n")
	for _, secret := range []string{"wonderland", "looking glass", "mad hatter"} {
		if strings.Contains(everything, secret) {
			t.Errorf("%q is written", secret)
		}
	}
	s.saysAll("the screen", strings.Join(told.lines, "\n"), "about: 10.0.0.1", "asked at 10.0.0.1, UDP port 161, from 192.0.2.10, with those typed", "The device does not know this user.")

	// A level that signs nothing has no password to type.
	p.user.level.Selected = indexIn(app.SecLevels, "NoAuthNoPriv")
	if s.frame(); strings.Contains(s.drawn(), "Auth Password:") {
		t.Error("a password is asked for that nothing uses")
	}
}

// The targets that are what is being typed are offered under the field, and one is taken.
func TestATargetIsOfferedWhileItIsTyped(t *testing.T) {
	s, p := openSNMP(t)
	s.gtx.Execute(key.FocusCmd{Tag: &p.device})
	s.frame()
	drawnWith(t, s, "core · 10.0.0.1", "10.0.0.5")
	p.device.SetText("co")
	if s.frame(); strings.Contains(s.drawn(), "10.0.0.5") {
		t.Error("one that is not what is typed is offered")
	}
	s.push(p.targets["10.0.0.1"])
	s.frame()
	if p.device.Text() != "10.0.0.1" || strings.Contains(s.drawn(), "core · 10.0.0.1") {
		t.Errorf("%q is taken", p.device.Text())
	}
}

func TestWhatADiagnosisFoundIsSaid(t *testing.T) {
	s, p := openSNMP(t)
	p.device.SetText("10.0.0.1")
	s.diagnosed()
	drawnWith(t, s, "Answers larger than 1,469 octets do not arrive", "An answer took 1200 ms, more than half of the 2 s", "It answers in SNMPv2c, in 12 ms.", "57 questions were sent")
	text := sectionsText(s.u.snmpSections())
	for _, w := range []string{"[X]  Answers larger", "[ok] It answers", "Asked at: 10.0.0.1, UDP port 161", "Asked from: 192.0.2.10", "Echo: 3 of 3 came back, 0.420 ms", "Asked as: the target’s own · SNMPv2c",
		"SNMPv3, no identifiers\tno answer\t-", "SNMPv2c\tanswered\t12 ms", "SNMPv1\tno answer", "Name: core-sw-01", "What the device is\t1.3.6.1.2.1.1\tshown", "Processors, memory, disks\t1.3.6.1.2.1.25\tnothing there",
		"Answered: 9 of 10", "Slowest: 40 ms", "10\t10\t400\tanswered\t13 ms\n  38\t38\t1,469\tanswered\t14 ms\n  60\t-\tabout 1,520\tno answer\t-"} {
		if !strings.Contains(text, w) {
			t.Errorf("%q is not in the report:\n%s", w, text)
		}
	}

	// Its walks are given the number its answers bear, once.
	s.push(&p.setWalk)
	said := s.settle("that it is done", func() bool { return len(s.said) > 0 })
	if !s.app.book.Access("10.0.0.1").Own || !slices.Contains(s.said, "Walks of core now ask for 20 values at once.") {
		t.Errorf("the walks of the target are not changed: %q", said)
	}
	if s.u.walkOffered() != 0 {
		t.Error("it is offered again")
	}

	s.u.files = &fakeDialogs{path: filepath.Join(t.TempDir(), "r.json")}
	s.push(&p.ask.save)
	var back snmpdiag.Report
	s.settle("the file", func() bool {
		b, err := os.ReadFile(s.u.files.(*fakeDialogs).path)
		return err == nil && json.Unmarshal(b, &back) == nil && back.Done
	})
	if back.Size == nil || back.Size.Values != 20 {
		t.Errorf("%+v", back)
	}

	s.u.anon.on = true
	s.frame()
	if text := sectionsText(s.u.snmpSections()) + s.drawn(); strings.Contains(text, "192.0.2.10") || strings.Contains(text, "core-sw-01") || strings.Contains(text, "a switch of the lab") || strings.Contains(text, "ciscoSystems") {
		t.Errorf("not masked:\n%s", text)
	}
	if text := sectionsText(s.u.snmpSections()); strings.Contains(text, "10.0.0.1") {
		t.Errorf("the address is not masked:\n%s", text)
	}
	s.u.anon.on = false

	// One that is stopped keeps what it has, and an address that is no target has no walks
	// to change.
	p.device.SetText("10.0.0.5")
	s.frame()
	s.push(&p.ask.run)
	s.settle("what there is so far", func() bool { return p.ask.report != nil })
	if !p.running() {
		t.Error("it is over")
	}
	s.push(&p.ask.stop)
	s.settle("the end", func() bool { return !p.running() })
	if p.ask.report == nil || p.ask.failed != "" {
		t.Errorf("stopped: %+v", p.ask)
	}
	p.device.SetText("192.0.2.77")
	s.diagnosed()
	if s.u.walkOffered() != 0 {
		t.Error("walks of an address that is no target are offered to be changed")
	}
	for err, want := range map[error]string{app.ErrNoSuchTarget: "This address is not in the list", app.ErrNoSuchProfile: "This profile is gone", app.ErrKeptThere: "The server keeps the identifiers", snmpdiag.ErrBrowser: "A web page reaches no device"} {
		s.app.netErr = err
		s.diagnosed()
		drawnWith(t, s, want)
	}
}

// In a team the identifiers of a target stay on the server: an operator diagnoses a target
// with them, an administrator anything, and from here they are typed.
func TestWhoDiagnosesFromTheServer(t *testing.T) {
	open := func(role accounts.Role) (*shell, *snmpTool) {
		s := newMember(t, 1400, role)
		s.app.book = &app.TargetBook{List: []app.Target{{Address: "10.0.0.1", Label: "core", Enabled: true}}, Profiles: []app.ProfileRef{{ID: "p-edge", Name: "Edge", Version: "v2c"}}}
		s.u.tab.Selected = indexOf(tabNetwork)
		s.u.network.view, s.u.network.bookAt = netSNMP, time.Time{}
		s.frame()
		s.frame()
		return s, &s.u.network.pages.snmp
	}
	s, p := open(accounts.Operator)
	p.device.SetText("192.0.2.77")
	s.frame()
	s.u.diagnoseSNMP()
	if got := s.app.netCalls(); len(got) != 0 || len(p.offers) != 1 {
		t.Errorf("an operator asks an address that is no target: %q as %+v", got, p.offers)
	}
	p.device.SetText("core")
	s.diagnosed()
	if got := s.app.netCalls(); !slices.Equal(got, []string{"server: snmp 10.0.0.1 own       "}) {
		t.Errorf("asked %q", got)
	}
	s.push(&p.setWalk)
	if s.app.book.Access("10.0.0.1").Own {
		t.Error("an operator changes how a target is asked")
	}
	s.u.network.from.pick.Selected = fromHere
	s.frame()
	drawnWith(t, s, "The server keeps the identifiers of its targets", "Community:")
	if !slices.Equal(p.offers, []snmpAs{{whose: snmpdiag.WhoseTyped}}) {
		t.Errorf("from here: %+v", p.offers)
	}

	s, p = open(accounts.Reader)
	p.device.SetText("core")
	s.frame()
	s.u.diagnoseSNMP()
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("a reader has the server ask: %q", got)
	}

	s, p = open(accounts.Admin)
	p.device.SetText("192.0.2.77")
	s.frame()
	if len(p.offers) != 3 {
		t.Errorf("an administrator: %+v", p.offers)
	}
	s.diagnosed()
	if got := s.app.netCalls(); !slices.Equal(got, []string{"server: snmp 192.0.2.77 defaults       "}) {
		t.Errorf("asked %q", got)
	}
}

// A target that does not answer leads to why.
func TestASilentTargetLeadsToWhy(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.row("10.9.0.2", false)
	if s.shows(&d.one.why) {
		t.Error("why is asked before anything went wrong")
	}
	s.push(&d.testAll)
	s.settle("the tests", func() bool { return s.u.stateOf(s.target("10.9.0.2")) == targetSilent && s.u.tests.total == 0 })
	s.push(&d.one.why)
	p := &s.u.network.pages.snmp
	s.settle("the diagnosis", func() bool { return p.ask.report != nil && !p.running() })
	if d.open || s.u.network.view != netSNMP || tabs[s.u.tab.Selected].id != tabNetwork {
		t.Error("the page is not shown")
	}
	if got := s.app.netCalls(); !slices.Equal(got, []string{"snmp 10.9.0.2 own       "}) {
		t.Errorf("asked %q", got)
	}
}

// Every finding pkg/snmpdiag has is said in words, with all that it needs.
func TestEverySNMPFindingIsSaid(t *testing.T) {
	s, _ := openSNMP(t)
	b, err := os.ReadFile("../../pkg/snmpdiag/judge.go")
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string][]any{}
	for _, m := range regexp.MustCompile(`say\((?:Good|Note|Warn|Bad), "([A-Za-z0-9]+)"((?:, "[a-z]+", [^,\n]+)*)\)`).FindAllStringSubmatch(string(b), -1) {
		args := []any{}
		for _, a := range regexp.MustCompile(`, "([a-z]+)", `).FindAllStringSubmatch(m[2], -1) {
			args = append(args, a[1], "x")
		}
		codes[m[1]] = args
	}
	if n := strings.Count(string(b), "say(Good, ") + strings.Count(string(b), "say(Note, ") + strings.Count(string(b), "say(Warn, ") + strings.Count(string(b), "say(Bad, "); len(codes) < 45 || n < len(codes) {
		t.Errorf("only %d were found", len(codes))
	}
	for c, args := range codes {
		if text := s.u.snmpFindingText(snmpdiag.Finding{Code: c, Args: args}); text == c || !strings.Contains(text, " ") || strings.ContainsAny(text, "{}") {
			t.Errorf("%s is said as %q", c, text)
		}
	}
	for c, args := range codes {
		for _, v := range [][]any{{"v2c", "AES256C", 3.0}, {"", "MD5", 412}} {
			f := snmpdiag.Finding{Code: c}
			for i := 0; i < len(args); i += 2 {
				var is any = v[0]
				switch args[i] {
				case "protocol":
					is = v[1]
				case "took", "lost", "of", "held", "values", "octets", "wait":
					is = v[2]
				}
				f.Args = append(f.Args, args[i], is)
			}
			if said, want := agentWords(t).SNMP(f), s.u.snmpFindingText(f); said != want {
				t.Errorf("an agent is told %q where the window says %q", said, want)
			}
		}
	}
	for _, name := range []string{"system", "interfaces", "counters64", "ip", "host", "bridge", "entity", "lldp", "vendor"} {
		if s.u.snmpPartText(name) == name {
			t.Errorf("%s has no words", name)
		}
	}
	for _, why := range []string{"level", "window", "user", "engine", "digest", "crypt", "context", "access", "forged", "malformed"} {
		if text := s.u.snmpDeniedText(why, ""); strings.Contains(text, "refused: "+why) && !strings.Contains(text, " "+why+" ") {
			t.Errorf("%s is said as %q", why, text)
		}
	}
}
