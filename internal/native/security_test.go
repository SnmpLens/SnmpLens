package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
)

// lockedAt is a window that shows nothing until the person whose it is said who they are.
func lockedAt(ask team.Ask, refused *team.Refusal) func(*app.TeamState) {
	return func(s *app.TeamState) {
		lostWith(oneMore(ask, refused))(s)
		s.Locked = true
	}
}

// Whoever comes in from a computer the server does not know gives the code an administrator
// made, then what their telephone says, or adds one, and is shown once what to write down.
func TestWhatElseIsAskedAtTheDoor(t *testing.T) {
	s := newShell(t, 1200)
	s.size.Y = 1100
	s.app.last = app.ServerLogin{Address: "nms.example", User: "ana", Keep: true}
	d := &s.u.team.door
	s.app.isAt(atServer(accounts.Reader, lostWith(team.SignedOut)))
	s.frame()
	if strings.Contains(s.drawn(), "Code of an administrator") {
		t.Error("a code is asked for by a server that asks for none")
	}
	s.app.isAt(atServer(accounts.Reader, lostWith(team.NotKnown)))
	s.frame()
	s.frame()
	s.wants("This server lets in only the computers it knows", "Code of an administrator")
	d.password.SetText("correct horse")
	d.invite.SetText(" abcd-efgh ")
	s.frame()
	s.push(&d.enter)

	s.app.isAt(atServer(accounts.Reader, lostWith(oneMore(team.Ask{Ticket: "1", For: team.AsksCode, With: []string{accounts.ByCode}}, team.OneMore))))
	s.frame()
	s.frame()
	s.wants("Your second factor", "The six digits your application shows now")
	if !s.gtx.Focused(&d.asked.code) {
		t.Error("the code does not have the keyboard")
	}
	d.asked.code.SetText("000000")
	s.frame()
	s.press(key.NameReturn, 0)
	s.app.isAt(atServer(accounts.Reader, lostWith(oneMore(team.Ask{Ticket: "2", For: team.AsksCode, With: []string{accounts.ByCode}}, team.WrongCode))))
	s.frame()
	s.frame()
	s.wants("This code is wrong, or was used already.")
	if d.asked.code.Len() != 0 {
		t.Error("a code that is worth nothing any more stays")
	}

	s.app.isAt(atServer(accounts.Reader, lostWith(oneMore(team.Ask{Ticket: "3", For: team.AsksFactor, Secret: "ABCDEFGH234567AB", Address: "otpauth://totp/Paris:ana?secret=ABCDEFGH234567AB"}, team.OneMore))))
	s.frame()
	s.frame()
	s.wants("Add a second factor", "ABCD EFGH 2345 67AB", "Without a camera")
	if d.asked.qr.side == 0 {
		t.Error("there is nothing for a telephone to read")
	}
	d.asked.code.SetText(" 123456")
	d.asked.called.SetText("telephone")
	s.frame()
	s.push(&d.asked.send)

	s.app.isAt(atServer(accounts.Reader, lostWith(oneMore(team.Ask{Ticket: "4", For: team.AsksKept, Codes: []string{"aaaa-bbbb", "cccc-dddd"}}, team.OneMore))))
	s.frame()
	s.frame()
	s.wants("Write these codes down", "aaaa-bbbb\ncccc-dddd")
	s.push(&d.asked.send)
	if last := s.app.teamAsked(); strings.Contains(last[len(last)-1], "ticket=4") {
		t.Error("gone on before they said that the codes are kept")
	}
	s.tick(&d.asked.kept)
	s.push(&d.asked.send)
	want := []string{"sign in ana correct horse by abcd-efgh true", "answer ticket=1 code=000000", "answer ticket=3 code=123456 called=telephone", "answer ticket=4"}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A window that is locked shows nothing of what it had, neither under a dialog nor in the
// map's own window, and is as it was once its password was given.
func TestALockedWindowShowsNothing(t *testing.T) {
	s := newMember(t, 1200, accounts.Operator)
	s.u.tab.Selected = indexOf(tabEvents)
	s.frame()
	s.wants("Operations")
	s.press("L", key.ModShortcut)
	s.frame()
	s.wants("This window is locked", "This is ana’s window.")
	for _, hidden := range []string{"Operations", "Targets", "The connection to"} {
		if strings.Contains(s.drawn(), hidden) {
			t.Errorf("%q is drawn", hidden)
		}
	}
	s.press(key.NameEscape, 0)
	s.press("1", key.ModShortcut)
	s.frame()
	s.wants("This window is locked")
	d := &s.u.team.door
	s.app.isAt(atServer(accounts.Operator, lockedAt(team.Ask{Ticket: "5", For: team.AsksAgain}, team.Refused)))
	s.frame()
	s.wants("The name or the password is wrong.")
	d.asked.now.SetText("it is me")
	s.frame()
	s.push(&d.asked.send)

	// While the server is away as well.
	s.app.isAt(atServer(accounts.Operator, func(st *app.TeamState) { lostWith(team.Away)(st); st.Locked = true }))
	s.frame()
	s.wants("Paris does not answer")
	if strings.Contains(s.drawn(), "Operations") {
		t.Error("the tabs are drawn")
	}

	// Somebody else sits down at it.
	s.app.isAt(atServer(accounts.Operator, lockedAt(team.Ask{Ticket: "6", For: team.AsksAgain}, team.OneMore)))
	s.frame()
	s.push(&d.somebody)
	s.frame()
	s.wants("Sign in to Paris", "User name")
	d.name.SetText("bob")
	d.password.SetText("his own")
	s.frame()
	s.push(&d.enter)

	s.app.isAt(atServer(accounts.Operator, nil))
	s.frame()
	s.wants("Operations")
	if s.u.tab.Selected != indexOf(tabEvents) || d.other {
		t.Errorf("not as it was left: tab %d", s.u.tab.Selected)
	}
	want := []string{"lock", "answer ticket=5 again=it is me", "sign in bob his own false"}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked %q, not %q", got, want)
	}
}

// A window nobody touched for as long as the server lets it be locks itself, before it draws
// anything more; one that is used says so to the server, and not at every frame.
func TestAWindowThatIsLeftAloneLocksItself(t *testing.T) {
	s := newMember(t, 1200, accounts.Reader)
	s.app.fakeTeam.rules = accounts.Rules{IdleMinutes: 10}
	begins := s.gtx.Now
	s.u.team.idle = idleWatch{}
	s.frame()
	s.settle("the rule", func() bool { return s.u.team.idle.minutes == 10 })
	told := func() int {
		s.app.teamMu.Lock()
		defer s.app.teamMu.Unlock()
		return s.app.touched
	}
	first := told()
	for i := range 20 {
		s.u.th.Use(begins.Add(time.Duration(i) * time.Second))
		s.frameAt(begins.Add(time.Duration(i) * time.Second))
	}
	if n := told(); n != first {
		t.Errorf("told %d times in twenty seconds", n-first)
	}
	used := begins.Add(5 * time.Minute)
	s.u.th.Use(used)
	s.frameAt(used)
	s.settle("that it is used", func() bool { return told() == first+1 })
	s.frameAt(used.Add(10*time.Minute - time.Second))
	s.wants("Operations")
	s.frameAt(used.Add(10 * time.Minute))
	s.wants("This window is locked")
	if got := s.app.teamAsked(); !slices.Equal(got, []string{"lock"}) {
		t.Errorf("asked %q", got)
	}
}

// What matters is asked for first, of whoever is there, and then done; it is not when they
// would rather not say.
func TestWhoTheyAreIsAskedBeforeWhatMatters(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	s.app.people = []accounts.Account{{Name: "ana", Role: accounts.Admin}, {Name: "eve", Role: accounts.Reader}}
	s.app.unsure, s.app.with = true, []string{accounts.ByCode}
	f := s.openServer()
	p := &f.people
	f.view.Selected = serverPeople
	s.settle("the accounts", func() bool { return p.read })
	s.push(&p.rows["eve"].edit)
	s.frame()
	e := p.edit
	s.wants("No second factor: their password alone lets them in.")
	e.was.Factors = []accounts.Factor{{ID: "f1", Kind: accounts.ByCode, Name: "old phone"}}
	s.frame()
	ask := &s.u.sure
	s.push(&e.security.unfactor)
	s.settle("the question", func() bool { return ask.open })
	s.frame()
	s.frame()
	s.wants("Say again who you are", "It does not ask again for ten minutes.")
	s.press(key.NameEscape, 0)
	if ask.open || p.edit != e {
		t.Fatal("Escape closed more than the question, or not the question")
	}
	s.frame()
	s.wants("Not done: the server asks who you are first.")

	s.push(&e.security.unfactor)
	s.settle("the question", func() bool { return ask.open })
	s.frame()
	ask.asked.now.SetText("it is not")
	ask.asked.code.SetText("111111")
	s.frame()
	s.push(&ask.asked.send)
	s.settle("the refusal", func() bool { return !ask.busy })
	s.frame()
	s.wants("The name or the password is wrong.")
	ask.asked.now.SetText("it is me")
	ask.asked.code.SetText("222222")
	s.frame()
	s.push(&ask.asked.send)
	s.settle("that it is done", func() bool { return !ask.open && len(e.was.Factors) == 0 })
	if got := s.app.teamAsked(); !slices.Equal(got, []string{"prove 222222", "unfactor eve"}) {
		t.Errorf("asked %q", got)
	}
}

// What proves who they are is each person's to add and to take away, in the page of the
// connection.
func TestTheirOwnSecondFactors(t *testing.T) {
	s := newMember(t, 1400, accounts.Reader)
	at := time.Date(2026, 12, 26, 8, 30, 0, 0, time.Local)
	s.app.people = []accounts.Account{{Name: "ana", Role: accounts.Reader, Recovery: 2,
		Factors:   []accounts.Factor{{ID: "f1", Kind: accounts.ByCode, Name: "telephone", Made: at, Seen: at}},
		Computers: []accounts.Computer{{Name: "desk-ana", Place: "10.0.0.7", Key: "k1", Made: at, Seen: at}, {Name: "old-laptop", Key: "k2", Made: at, Seen: at}}}}
	s.app.isAt(atServer(accounts.Reader, func(st *app.TeamState) { st.Computer = "k1" }))
	f := s.openServer()
	s.size.Y = 2200
	o := &f.mine
	s.settle("what is theirs", func() bool { return o.read })
	s.frame()
	s.wants("Second factor", "telephone", "since 26/12/2026, last used on 26/12/2026 08:30", "2 of the codes you wrote down are left", "desk-ana · this one", "old-laptop", "Lock now")

	s.push(&o.add)
	s.settle("what an application is given", func() bool { return o.asked.ask != nil })
	s.frame()
	s.wants("Add a second factor", "ABCD EFGH 2345 67AB")
	o.asked.code.SetText("999999")
	s.frame()
	s.push(&o.asked.send)
	s.settle("the refusal", func() bool { return o.refused != nil && !o.busy })
	s.frame()
	s.wants("This code is wrong, or was used already.")
	o.asked.code.SetText("123456")
	o.asked.called.SetText("tablet")
	s.frame()
	s.push(&o.asked.send)
	s.settle("the codes to write down", func() bool { return o.asked.ask != nil && o.asked.ask.For == team.AsksKept && !o.busy })
	s.frame()
	s.wants("Write these codes down", "aaaa-bbbb-cccc\ndddd-eeee-ffff")
	if s.press(key.NameEscape, 0); o.asked.ask == nil || !s.u.settings.open {
		t.Error("Escape takes away what is shown once")
	}
	s.tick(&o.asked.kept)
	s.push(&o.asked.send)
	s.frame()
	s.push(&o.codes)
	s.settle("the other codes", func() bool { return o.asked.ask != nil && !o.busy })
	s.frame()
	s.tick(&o.asked.kept)
	s.push(&o.asked.send)
	s.frame()
	s.push(o.removes["f1"])
	s.settle("the factor", func() bool { return !o.busy })
	s.frame()
	s.push(o.forgets["k2"])
	s.settle("the computer", func() bool { return !o.busy })
	s.frame()
	s.push(&o.lock)
	s.frame()
	s.wants("This window is locked")
	want := []string{"a code", "add code ABCDEFGH234567AB tablet", "other codes", "remove factor f1", "forget mine k2", "lock"}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked %q, not %q", got, want)
	}
}

// What coming in takes is an administrator's to set, all of it at once; somebody whose
// computers have to be let in is given a code with their password.
func TestAnAdministratorSetsWhatComingInTakes(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	s.app.fakeTeam.rules = accounts.FirstRules
	s.app.fakeTeam.rules.Tries = 7 // what a command set, which the window has no name for
	f := s.openServer()
	s.size.Y = 2000
	f.view.Selected = serverRules
	r := &f.signIn
	s.settle("the rules", func() bool { return r.of != nil })
	s.frame()
	s.wants("Second factor", "Only the computers that were let in", "15 characters", "365 days", "7 wrong tries", "30 days", "Never")
	if got := r.rules(); got != s.app.fakeTeam.rules {
		t.Errorf("as they are read: %+v", got)
	}
	s.push(&r.save)
	if got := s.app.teamAsked(); len(got) != 0 {
		t.Errorf("asked %q with nothing changed", got)
	}
	r.second.Selected, r.lock.Selected, r.idle.Selected = 2, 5, 2
	s.tick(&r.known)
	s.frame()
	s.wants("are signed out at once", "Until an administrator opens it", "10 minutes")
	s.push(&r.save)
	s.settle("that they are kept", func() bool { return !r.saving && r.of.Known })
	want := accounts.Rules{Length: 15, Expires: 365, Tries: 7, Second: accounts.OfAll, Known: true, StayDays: 30, IdleMinutes: 10}
	if s.app.fakeTeam.rules != want {
		t.Errorf("set %+v, not %+v", s.app.fakeTeam.rules, want)
	}

	f.view.Selected = serverPeople
	p := &f.people
	s.settle("the accounts", func() bool { return p.read })
	s.push(&p.add)
	s.frame()
	p.edit.name.SetText("zoe")
	s.push(&p.edit.makeUp)
	s.push(&p.edit.save)
	s.settle("the code", func() bool { return p.edit != nil && p.edit.security.code != "" })
	s.frame()
	s.wants("Account of zoe", "let-me-in", "Good once, until 02/01/2027 09:00.")
	asked := s.app.teamAsked()
	if last := asked[len(asked)-1]; last != "invite zoe" {
		t.Errorf("asked %q", asked)
	}
}

// An account that is locked, and one with a second factor, are seen in the list, and what an
// administrator does about them is done at once.
func TestAnAdministratorSeesWhoIsLockedOut(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	now := time.Now()
	s.app.people = []accounts.Account{{Name: "ana", Role: accounts.Admin}, {Name: "bob", Role: accounts.Reader, Recovery: 10,
		Factors:   []accounts.Factor{{ID: "f1", Kind: accounts.ByCode}},
		Computers: []accounts.Computer{{Name: "desk-bob", Key: "k9", Made: now, Seen: now}},
		Locks:     []accounts.Lock{{Failed: accounts.FirstRules.Tries, Last: now}}}}
	f := s.openServer()
	s.size.Y = 1800
	p := &f.people
	f.view.Selected = serverPeople
	s.settle("the accounts", func() bool { return p.read })
	s.frame()
	s.wants("locked", "second factor")
	s.push(&p.rows["bob"].edit)
	s.frame()
	e := p.edit
	s.wants("Too many wrong tries: this account is locked.", "Second factor: Application that makes codes. 10 codes written down are left.", "desk-bob")
	s.push(&e.security.unlock)
	s.settle("it is open", func() bool { return len(e.was.Locks) == 0 && !e.security.busy })
	s.push(e.security.forgets["k9"])
	s.settle("the computer", func() bool { return len(e.was.Computers) == 0 && !e.security.busy })
	if got := s.app.teamAsked(); !slices.Equal(got, []string{"unlock bob", "forget bob k9"}) {
		t.Errorf("asked %q", got)
	}
}
