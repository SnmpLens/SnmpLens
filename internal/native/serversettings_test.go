package native

import (
	"errors"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/updater"
)

// openServer opens the settings on the Server section.
func (s *shell) openServer() *serverForm {
	s.t.Helper()
	s.size.Y = 1300 // tall enough for the whole of a page: what is out of view is not laid out
	s.u.openSection("server")
	s.frame()
	return &s.u.settings.server
}

// Coming to a server: nothing without an address, a name and a password; a certificate
// nobody vouched for is compared by a person first; and SnmpLens starts again.
func TestComingToAServer(t *testing.T) {
	s := newShell(t, 1400)
	s.app.last = app.ServerLogin{Address: "nms.example", User: "ana"}
	f := &s.openServer().join
	s.wants("Work on a server", "Make a server", "snmplens server", "listens on port 7161")
	if f.address.Text() != "nms.example" || f.name.Text() != "ana" || f.keep.Value {
		t.Errorf("filled with %q, %q, %v", f.address.Text(), f.name.Text(), f.keep.Value)
	}
	s.push(&f.connect)
	if got := s.app.teamAsked(); len(got) != 0 {
		t.Fatalf("asked %q without a password", got)
	}
	f.password.SetText("correct horse battery")
	s.tick(&f.keep)
	s.app.joinErr = func(l app.ServerLogin) error {
		if !l.Trusted {
			return &team.Untrusted{Shown: []byte("the first")}
		}
		return team.Refused
	}
	s.push(&f.connect)
	s.settle("the certificate to compare", func() bool { return f.untrusted != nil })
	s.frame()
	s.wants("Is it the right server?", "No authority vouches for this server", foldedFingerprint(team.Fingerprint([]byte("the first"))))
	s.push(&f.trust)
	s.settle("the refusal", func() bool { return f.failed != "" })
	s.frame()
	s.wants("The name or the password is wrong.")

	// What was compared is not asked about again, at that address and no other.
	f.address.SetText("other.example")
	s.push(&f.connect)
	s.settle("the other's certificate to compare", func() bool { return f.untrusted != nil })
	s.frame()
	s.press(key.NameEscape, 0)
	s.frame()
	f.address.SetText("nms.example")
	s.app.joinErr = nil
	s.push(&f.connect)
	s.settle("the restart", func() bool { _, _, n := s.app.fakeInterface.state(); return n == 1 })
	want := []string{
		`join nms.example ana correct horse battery true "" false`,
		`join nms.example ana correct horse battery true "the first" true`,
		`join other.example ana correct horse battery true "" false`,
		`join nms.example ana correct horse battery true "the first" true`,
	}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked\n%q, not\n%q", got, want)
	}
}

// oneMore is what a server asks for after the password, refused being what was wrong with the
// last answer.
func oneMore(ask team.Ask, refused *team.Refusal) error {
	return &team.Held{Refusal: refused, More: team.More{Ask: &ask}}
}

// Somebody who was given a password chooses another on the way in, and is not told what is
// wrong with it before they have tried.
func TestComingToAServerWithAPasswordTheyWereGiven(t *testing.T) {
	s := newShell(t, 1400)
	f := &s.openServer().join
	f.address.SetText("nms.example")
	f.name.SetText("ana")
	f.password.SetText("given by the server")
	asks := team.Ask{Ticket: "one", For: team.AsksPassword, Why: accounts.DueGiven, Least: 15}
	s.app.joinErr = func(l app.ServerLogin) error {
		if l.Answer.Ticket != "" {
			asks.Ticket = "two"
			return oneMore(asks, &team.Refusal{Code: accounts.WasUsed, Text: "said by the server"})
		}
		return oneMore(asks, team.OneMore)
	}
	s.push(&f.connect)
	s.settle("another password", func() bool { return f.asked.ask != nil })
	s.frame()
	s.wants("Choose your password", "Somebody else chose the password you just used", "15 characters or more. A few words")
	if strings.Contains(s.drawn(), "A password has") {
		t.Error("it is wrong before anything was typed")
	}
	s.frame()
	if !s.gtx.Focused(&f.asked.is) {
		t.Error("what is asked does not have the keyboard")
	}
	f.asked.is.SetText("short")
	f.asked.again.SetText("short")
	s.press(key.NameReturn, 0)
	s.frame()
	s.wants("A password has 15 characters or more")
	f.asked.is.SetText("le chat dort sur le toit")
	s.push(&f.asked.send)
	s.wants("The two do not say the same")
	f.asked.again.SetText("le chat dort sur le toit")
	s.push(&f.asked.send)
	s.settle("the refusal", func() bool { return f.asked.ask != nil && f.asked.ask.Ticket == "two" })
	s.frame()
	s.wants("You had this password not long ago. Choose another.")
	if f.asked.is.Len() == 0 {
		t.Error("what was typed is gone")
	}
	s.app.joinErr = nil
	s.push(&f.asked.send)
	s.settle("the restart", func() bool { _, _, n := s.app.fakeInterface.state(); return n == 1 })
	want := []string{
		`join nms.example ana given by the server true "" false`,
		`join nms.example ana  true "" false ticket=one new=le chat dort sur le toit`,
		`join nms.example ana  true "" false ticket=two new=le chat dort sur le toit`,
	}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked\n%q, not\n%q", got, want)
	}
}

// Versions that do not go together are said with what to install, and Escape steps back
// to the form.
func TestComingToAServerOfAnotherVersion(t *testing.T) {
	s := newShell(t, 1400)
	urls := s.opened()
	f := &s.openServer().join
	f.address.SetText("nms.example")
	f.name.SetText("ana")
	f.password.SetText("correct horse battery")
	s.app.joinErr = func(app.ServerLogin) error {
		return &team.VersionError{Server: "v1.18.0", Window: "v1.17.0", Newer: true}
	}
	s.push(&f.connect)
	s.settle("the versions", func() bool { return f.version != nil })
	s.frame()
	s.wants("The versions do not go together", "too old for it")
	// There is nothing to press until it is known whether there is an update.
	s.settle("whether there is an update", func() bool { return !s.u.upd.looking })
	s.push(&f.get)
	if want := []string{releasePage("v1.18.0")}; !slices.Equal(*urls, want) {
		t.Errorf("opened %q", *urls)
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if !s.u.settings.open || f.version != nil {
		t.Error("Escape did not step back to the form")
	}
	s.wants("Address of the server")
	if got := s.app.looked(); !slices.Equal(got, []string{"find of v1.18.0 online=true", "let go of v1.18.0"}) {
		t.Errorf("asked %q", got)
	}

	// Its server may give it the version it wants, by the connection it refused.
	s.app.finds(func() {
		s.app.other = updater.UpdateInfo{Available: true, From: updater.FromServer, CanSelfApply: true, CurrentVersion: "1.17.0", LatestVersion: "1.18.0"}
		s.app.applyErr = errors.New("the signature does not verify")
	})
	s.push(&f.connect)
	s.settle("the update", func() bool { return f.version != nil && s.u.upd.updateable() })
	s.frame()
	s.wants("too old for it", "Install & restart")
	if strings.Contains(s.drawn(), "Your server runs") {
		t.Error("it is said twice")
	}
	s.push(&s.u.upd.install)
	s.settle("the install", func() bool { return s.u.upd.failed != "" && !s.u.upd.downloading })
	s.frame()
	s.wants("the signature does not verify.")
	s.press(key.NameEscape, 0)
	s.frame()
	if b := &s.u.upd; b.shown || b.info.Available || b.failed != "" {
		t.Errorf("what was of that server stays: %+v", b.info)
	}
}

// A coming in under way is given up when the section is left: SnmpLens does not start
// again under somebody who went elsewhere.
func TestComingToAServerIsGivenUp(t *testing.T) {
	s := newShell(t, 1400)
	f := &s.openServer().join
	f.address.SetText("nms.example")
	f.name.SetText("ana")
	f.password.SetText("correct horse battery")
	held, given := make(chan struct{}), make(chan struct{})
	s.app.joinErr = func(app.ServerLogin) error { close(held); <-given; return nil }
	s.push(&f.connect)
	<-held
	s.press(key.NameEscape, 0)
	s.frame()
	close(given)
	s.settle("the server left again", func() bool { return slices.Contains(s.app.teamAsked(), "leave") })
	if _, _, n := s.app.fakeInterface.state(); n != 0 {
		t.Error("SnmpLens starts again all the same")
	}
}

// What is an administrator's, and what is of this computer alone, is not offered to
// whoever has no use for it.
func TestTheSettingsOfAServer(t *testing.T) {
	offered := func(s *shell) string {
		s.u.openSettings()
		s.frame()
		var ids []string
		for _, x := range s.u.settings.offered {
			ids = append(ids, x.id)
		}
		return strings.Join(ids, " ")
	}
	if got := offered(newShell(t, 1400)); got != "general mibs presets snmp notify server service agent backup diagnostic" {
		t.Errorf("a window of its own is offered %s", got)
	}
	s := newMember(t, 1400, accounts.Admin)
	s.size.Y = 1300
	if got := offered(s); got != "general mibs presets snmp notify server service agent diagnostic" {
		t.Errorf("an administrator is offered %s", got)
	}
	s.wants("The same for everybody on this server.", "Cleanup Now")
	s.u.settings.choose("notify")
	s.frame()

	// Their role is taken back while they look at it.
	s.app.isAt(atServer(accounts.Reader, nil))
	s.frame()
	s.frame()
	if got := s.u.settings.offered[s.u.settings.nav.Selected].id; got != "general" {
		t.Errorf("a reader is left on %s", got)
	}
	s.wants("its administrators decide of them", "Desktop notifications for incoming traps")
	drawn := s.drawn()
	for _, not := range []string{"Cleanup Now", "Auto-resume polling", "SNMP Debug", "Reset"} {
		if strings.Contains(drawn, not) {
			t.Errorf("%q is drawn for a reader", not)
		}
	}
	// What is theirs is written as anywhere.
	g := &s.u.settings.general
	s.tick(&g.trapNotify)
	s.clickSave()
	if len(s.app.saved) != 1 || s.app.saved[0].TrapNotifications == g.loaded.TrapNotifications || s.app.saved[0].Port != g.loaded.Port {
		t.Errorf("saved %+v", s.app.saved)
	}
}

// The connection's page: which server, as whom, one's own password, what the
// administrators decide of the server, and the way out, asked first.
func TestTheServerThisWindowWorksOn(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	s.app.isAt(atServer(accounts.Admin, func(st *app.TeamState) {
		st.Version, st.Writes = "v1.17.0", true
	}))
	s.app.fakeTeam.settings = app.ServerSettings{Name: "Paris"}
	s.app.finds(func() {
		s.app.packages = team.Update{Version: "v1.17.0", Files: []team.UpdateFile{{Name: updater.ListFile, Size: 1000}, {Name: "SnmpLens-linux-amd64.deb", Size: 30 << 20}, {Name: "SnmpLens-windows-amd64-setup.exe", Size: 20 << 20}}}
	})
	f := s.openServer()
	s.settle("what it gives the windows", func() bool { return f.gives != nil })
	s.frame()
	s.wants("It runs SnmpLens 1.17.0 and has 2 packages for the windows (50.0 MiB).", "sudo snmplens server update", "SnmpLens-offline.tar.gz")
	s.wants("Paris", "connected since", "nms.example:7161   SnmpLens v1.17.0", "Fingerprint of its certificate", "AA\nBB",
		"Signed in as ana, administrator", "May write to the devices (SET).")

	o := &f.own
	s.push(&o.ask)
	s.frame()
	o.was.SetText("what it was")
	o.is.SetText("short")
	o.again.SetText("short")
	s.push(&o.save)
	s.frame()
	s.wants("A password has 15 characters or more")
	o.is.SetText("a much longer one")
	s.push(&o.save)
	s.frame()
	s.wants("The two do not say the same")
	if got := s.app.teamAsked(); len(got) != 0 {
		t.Fatalf("asked %q", got)
	}
	o.again.SetText("a much longer one")
	s.app.answers(team.Refused)
	s.push(&o.save)
	s.settle("the refusal", func() bool { return o.failed != "" })
	s.frame()
	s.wants("This is not the password you have now.")
	s.app.answers(nil)
	s.push(&o.save)
	s.settle("the password", func() bool { return !o.open })
	if last := s.app.teamAsked(); last[len(last)-1] != "own password what it was a much longer one" {
		t.Errorf("asked %q", last)
	}

	f.name.SetText("  Paris, 3rd floor ")
	s.frame()
	s.push(&f.saveName)
	s.settle("the name", func() bool { return f.loaded.Name == "Paris, 3rd floor" })
	s.tick(&f.follow)
	s.settle("the neighbours", func() bool { return f.loaded.Follow })
	// One that is refused is shown as it is.
	s.app.answers(team.NotYours)
	s.tick(&f.follow)
	s.settle("the box as it was", func() bool { return !f.saving && f.follow.Value })
	s.app.answers(nil)

	s.push(&f.leave)
	s.frame()
	s.wants("Leave Paris?")
	s.press(key.NameEscape, 0)
	s.frame()
	if f.asking || !s.u.settings.open {
		t.Error("Escape did not answer the question alone")
	}
	s.push(&f.leave)
	s.frame()
	s.push(&f.leaveYes)
	s.settle("the restart", func() bool { _, _, n := s.app.fakeInterface.state(); return n == 1 })
	if last := s.app.teamAsked(); last[len(last)-1] != "leave" {
		t.Errorf("asked %q", last)
	}
}

// An administrator's page of the accounts: who may come and what they may do, one more,
// one changed, one taken away once asked, and what the server refuses said as it is.
func TestAnAdministratorManagesTheAccounts(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	s.bench()
	since := time.Date(2026, 12, 26, 8, 30, 0, 0, time.Local)
	s.app.people = []accounts.Account{
		{Name: "ana", Role: accounts.Admin, Writes: true},
		{Name: "bob", Role: accounts.Operator, Groups: []string{"grp-1", "gone"}},
		{Name: "eve", Role: accounts.Reader, Disabled: true, Tokens: []accounts.Token{{Until: time.Now().Add(time.Hour), Seen: since}}},
	}
	s.app.here = []team.Here{{Name: "ana", From: "10.0.0.7", What: "desk-ana", Since: since}}
	f := s.openServer()
	p := &f.people
	f.view.Selected = serverPeople
	s.settle("the accounts", func() bool { return p.read })
	s.frame()
	s.wants("ana", "administrator", "SET", "Connected from desk-ana (10.0.0.7) since 26/12 08:30", "Sees these groups of targets: Lab, gone", "Signed in nowhere",
		"switched off", "Signed in on 1 computer, last seen on 26/12/2026 08:30")

	// One more.
	s.push(&p.add)
	s.frame()
	e := p.edit
	e.name.SetText("Zoé")
	e.some.Selected = 1
	s.push(&e.save)
	s.frame()
	s.wants("Small letters, digits", "A password has 15 characters or more", "Choose one group at least", "Sees everything and asks the devices")
	e.name.SetText("zoe")
	s.push(&e.makeUp)
	made := e.password.Text()
	if accounts.FirstRules.CheckPassword(made, "") != nil || e.password.Mask != 0 {
		t.Errorf("made up %q, masked %v", made, e.password.Mask != 0)
	}
	s.tick(e.ticked["grp-1"])
	s.tick(&e.agent)
	s.app.answers(team.Taken)
	s.push(&e.save)
	s.settle("the refusal", func() bool { return e.failed != "" })
	s.frame()
	s.wants("There is already an account of this name.")
	s.app.answers(nil)
	s.push(&e.save)
	s.settle("the account", func() bool { return p.edit == nil })

	// One changed: what they may do, then another password.
	s.push(&p.rows["bob"].edit)
	s.frame()
	e = p.edit
	s.wants("Account of bob", "Lab", "gone")
	s.tick(&e.mibs)
	e.role.Selected = 2
	s.frame()
	if s.tick(&e.mibs); !e.mibs.Value {
		t.Error("an administrator may be kept from changing the MIBs")
	}
	s.tick(&e.writes)
	s.push(&e.another)
	s.frame()
	e.password.SetText("another long password")
	s.push(&e.save)
	s.settle("bob", func() bool { return p.edit == nil })

	// One taken away, once asked.
	s.push(&p.rows["eve"].remove)
	s.frame()
	s.wants("Delete the account of eve?")
	s.push(&p.removeYes)
	s.settle("eve gone", func() bool { return p.removing == "" })

	want := []string{
		"add zoe " + made + " {Role:reader Writes:false Mibs:false Agent:true Groups:[grp-1] Disabled:false}",
		"add zoe " + made + " {Role:reader Writes:false Mibs:false Agent:true Groups:[grp-1] Disabled:false}",
		"rights bob {Role:admin Writes:true Mibs:true Agent:false Groups:[] Disabled:false}",
		"password bob another long password",
		"remove eve",
	}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// What was done is listed with who did it, in the window's words, and searched a moment
// after the last key.
func TestWhatWasDoneOnTheServerIsListed(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	at := time.Now().Truncate(time.Second)
	s.app.fakeTeam.record = []team.Done{
		{At: at, Who: "bob", From: "10.0.0.8", What: "events.ack", About: "3 events"},
		{At: at, Who: "mallory", From: "10.0.0.9", What: "signIn", Error: "said by the server", Code: team.Refused.Code},
		{At: at, Who: "ana", From: "10.0.0.7", What: "something.newer"},
	}
	f := s.openServer()
	f.view.Selected = serverActivity
	a := &f.activity
	s.settle("the activity", func() bool { return len(a.list) == 3 })
	s.frame()
	s.wants(at.Format("02/01 15:04:05"), "bob", "Acknowledged events", "3 events", "mallory", "Signed in", "The name or the password is wrong", "something.newer")
	a.search.SetText("signed IN")
	a.typedAt = s.gtx.Now.Add(-searchPause)
	s.settle("the search", func() bool { return a.searched == "signed IN" && !a.reading })
	s.push(&a.again)
	s.settle("it again", func() bool { return !a.reading })

	// What the AI agents asked is apart.
	s.app.fakeTeam.record = []team.Done{{At: at, Who: "bob", From: "10.0.0.8", What: "agent.ask", About: "Claude Code 2.1: snmp_get 10.0.0.1 sysDescr.0"}}
	a.search.SetText("")
	a.typedAt = s.gtx.Now.Add(-searchPause)
	a.of.Selected = 1
	a.asked, a.list = false, nil
	s.settle("the agents", func() bool { return len(a.list) == 1 && !a.reading })
	s.frame()
	s.wants("What AI agents asked", "Claude Code 2.1: snmp_get 10.0.0.1 sysDescr.0")

	// And so is what the server says of itself, with how it is sent on.
	s.app.fakeTeam.log = team.LogNow{Lines: []logs.Line{
		{Seq: 2, At: at, Level: slog.LevelWarn, Text: "signIn", With: "record=7 who=mallory"}, {Seq: 1, At: at, Text: "server: started"},
	}, Forward: &team.Forwarding{To: "tls://logs.example:6514"}}
	a.of.Selected = ofLog
	a.asked, a.list = false, nil
	s.settle("the log", func() bool { return len(a.said.Lines) == 2 && !a.reading })
	s.frame()
	s.wants("The server’s log", "WARN", "signIn record=7 who=mallory", "server: started", "are sent to tls://logs.example:6514")
	s.app.fakeTeam.log.Forward = &team.Forwarding{To: "tls://logs.example:6514", Error: "connection refused", Since: at, Waiting: 2}
	a.wrong.Value, a.asked = true, false
	s.settle("what went wrong", func() bool { return a.said.Forward != nil && a.said.Forward.Error != "" && !a.reading })
	s.frame()
	s.wants("Nothing can be sent to tls://logs.example:6514", "connection refused", "2 lines of the record wait")

	// A line is as wide as its column, and is written whole once it is pressed.
	s.wants("Press a line to read it whole.")
	line := s.textAt("signIn record=7 who=mallory").Min
	s.click(line.X+5, line.Y+5)
	s.frame()
	if strings.Contains(s.drawn(), "Press a line to read it whole.") {
		t.Error("a line is pressed, and it is asked to press one")
	}
	s.wants("WARN  signIn record=7 who=mallory")
	want := []string{`activity 500 "" []`, `activity 500 "signed IN" ["signIn"]`, `activity 500 "signed IN" ["signIn"]`, `agents 500 "" []`,
		`log 500 "" DEBUG`, `log 500 "" WARN`}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked %q, not %q", got, want)
	}
}

// What was changed in a document is said as what it is, not by the way to it.
func TestWhatWasChangedIsSaidInWords(t *testing.T) {
	s := newShell(t, 1400)
	for about, want := range map[string]string{
		"settings: targetLocations/10.0.0.1/site, targetLocations/10.0.0.1/room":                  "Places: 10.0.0.1",
		"settings: targets/10.0.0.1, targets/[2001:db8::5]:1161, targetGroupAssignments/10.0.0.1": "Targets: 10.0.0.1, [2001:db8::5]:1161, Groups: 10.0.0.1",
		"settings: targetAssets/10.0.0.1":                                                         "Asset IDs: 10.0.0.1",
		"settings: targetGroups/grp-1/name":                                                       "Groups",
		"settings: credentialProfiles/p1, retentionDays":                                          "Identifiers, Settings",
		"settings: targets/10.0.0.1 and 41 more":                                                  "Targets: 10.0.0.1, …",
		"snmplens_native_maps: maps/1/spots/d:10.0.0.1":                                           "Maps",
		"a document of a newer server: something/of/its own":                                      "Settings",
	} {
		if got := s.u.doneAbout(team.Done{What: "change", About: about}); got != want {
			t.Errorf("%s\n is said %q, not %q", about, got, want)
		}
	}
	if got := s.u.doneAbout(team.Done{What: "device.set", About: "10.0.0.1 1.3.6: 1"}); got != "10.0.0.1 1.3.6: 1" {
		t.Errorf("another kind is said %q", got)
	}
	for from, want := range map[string]string{"": "The server itself", team.CommandLine: "The server itself", "10.0.0.9": "10.0.0.9"} {
		if got := s.u.doneFrom(team.Done{From: from}); got != want {
			t.Errorf("from %q is said %q", from, got)
		}
	}
}

// Everything the server writes down has words here.
func TestWhatAServerWritesDownHasWords(t *testing.T) {
	src, err := os.ReadFile("../server/rights.go")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`did(?:: |[A-Z]\w+ += )"([^"]+)"`).FindAllSubmatch(src, -1)
	if len(found) < 40 {
		t.Fatalf("%d found", len(found))
	}
	written := map[string]bool{}
	for _, m := range found {
		written[string(m[1])] = true
		if doneWords[string(m[1])].key == "" {
			t.Errorf("%s has no words", m[1])
		}
	}
	for what := range doneWords {
		if !written[what] {
			t.Errorf("%s is written by nothing", what)
		}
	}
}

// A refusal without words would reach whoever is told in the server's English.
func TestEveryRefusalHasWords(t *testing.T) {
	src, err := os.ReadFile("../team/team.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"directory.go", "provider.go"} {
		more, err := os.ReadFile("../team/" + name)
		if err != nil {
			t.Fatal(err)
		}
		src = append(src, more...)
	}
	found := regexp.MustCompile(`&Refusal\{"([^"]+)"`).FindAllSubmatch(src, -1)
	if len(found) < 15 {
		t.Fatalf("%d found", len(found))
	}
	for _, m := range found {
		if refusals[string(m[1])].key == "" {
			t.Errorf("%s has no words", m[1])
		}
	}
}

// What a tool of the network was about is a name or a MAC as often as an address, and all
// are masked.
func TestWhatAToolWasAboutIsMasked(t *testing.T) {
	s := newShell(t, 1200)
	s.u.anon.on = true
	for _, c := range []struct{ what, about string }{
		{"tool.ping", "nas.corp.example, TCP 443"},
		{"tool.scan", "10.0.0.0/24, TCP 22,80"},
		{"tool.wake", "00:11:22:33:44:55 → 10.0.0.255"},
		{"tool.lookUp", "intranet.corp A @10.0.0.53"},
		{"device.set", "10.0.0.1"},
	} {
		got := s.u.maskedAbout(c.what, c.about)
		for _, leaked := range []string{"corp", "10.0.0", "44:55"} {
			if strings.Contains(got, leaked) {
				t.Errorf("%s %q is drawn as %q", c.what, c.about, got)
			}
		}
	}
	if got := s.u.maskedAbout("tool.ping", "nas.corp.example, TCP 443"); !strings.HasSuffix(got, "TCP 443") {
		t.Errorf("what is no one's is masked too: %q", got)
	}
	s.u.anon.on = false
	if got := s.u.maskedAbout("tool.wake", "00:11:22:33:44:55"); got != "00:11:22:33:44:55" {
		t.Errorf("%q", got)
	}
}
