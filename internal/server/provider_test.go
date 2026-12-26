package server

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/openid"
	"SnmpLens/pkg/openid/openidtest"
)

// provider changes what is kept of it, as an administrator does.
func (r *served) provides(root *caller, change func(*accounts.Provider), secret *string) error {
	r.t.Helper()
	var was team.ProviderNow
	if err := root.ask("Provider", nil, &was); err != nil {
		r.t.Fatal(err)
	}
	is := was.Provider
	is.Gives = slices.Clone(is.Gives)
	change(&is)
	return root.ask("SetProvider", []any{changed(r.t, was.Provider, is), secret})
}

var ofClaims = []accounts.Claimed{
	{Claim: "groups", Value: openidtest.Admins, Rights: accounts.Rights{Role: admin}},
	{Claim: "groups", Value: openidtest.Operators, Rights: accounts.Rights{Role: operator, Writes: true}},
	{Claim: "groups", Value: openidtest.Readers, Rights: accounts.Rights{Role: reader, Groups: []string{"paris"}}},
}

// signsInBy has people sign in at b, whose groups give this.
func (r *served) signsInBy(root *caller, b *openidtest.Bench) {
	r.t.Helper()
	if err := r.provides(root, func(p *accounts.Provider) {
		*p = accounts.Provider{On: true, Config: b.Config, Label: "Corp", Gives: ofClaims}
	}, &b.Secret); err != nil {
		r.t.Fatal(err)
	}
}

// byBrowser is a computer where somebody comes in by their browser.
func (r *served) byBrowser() team.Server {
	s := r.at("")
	s.Password, s.Browser, s.Computer = "", true, newComputer(r.t)
	return s
}

// goes has somebody answer what their browser is sent to.
func (r *served) goes(s team.Server, who *openidtest.Person, name string) team.Server {
	r.t.Helper()
	ask, code := r.asked(s)
	if ask.For != team.AsksBrowser || code != team.OneMore.Code || !strings.HasPrefix(ask.Browser, "https://") || ask.Ticket == "" {
		r.t.Fatalf("%q, %+v", code, ask)
	}
	return r.back(s, ask, who, name)
}

func (r *served) back(s team.Server, ask *team.Ask, who *openidtest.Person, name string) team.Server {
	r.t.Helper()
	b := who.Answers(r.t, ask.Browser, name)
	s.Browser, s.Answer = false, team.Answer{Ticket: ask.Ticket, Back: &b}
	return s
}

func TestComingInByABrowser(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		r := serve(t, map[string]accounts.Rights{"root": {Role: admin}, "zoe": {Role: reader}})
		if err := r.refused(r.byBrowser()); !errors.Is(err, team.NoProvider) {
			t.Fatalf("before there is a provider: %v", err)
		}
		root := r.come("root")
		if root.Provider != "" {
			t.Errorf("%+v", root.Welcome)
		}
		r.signsInBy(root, b)
		if again := r.come("root"); again.Provider != "Corp" {
			t.Errorf("%+v", again.Welcome)
		}

		s := r.goes(r.byBrowser(), b.Somebody(t), openidtest.Jane)
		jane := r.comeAs(s)
		if jane.Welcome.Name != "jdoe" || jane.Role != admin || jane.Token == "" {
			t.Errorf("%+v", jane.Welcome)
		}
		if err := r.refused(s); !errors.Is(err, team.TooLate) {
			t.Errorf("an answer is good twice: %v", err)
		}
		bob := r.comeAs(r.goes(r.byBrowser(), b.Somebody(t), openidtest.Bob))
		if bob.Role != operator || !bob.Writes || len(bob.Groups) != 0 {
			t.Errorf("%+v", bob.Welcome)
		}
		// The token of one brings them back without their browser, from there.
		s.Answer, s.Token = team.Answer{}, jane.Token
		if back := r.comeAs(s); back.Welcome.Name != "jdoe" {
			t.Errorf("%+v", back.Welcome)
		}
		for who, want := range map[string]error{
			openidtest.NoGroup: team.NoClaim,
			openidtest.Zoe:     team.NameTaken, // who has an account of this server
		} {
			if err := r.refused(r.goes(r.byBrowser(), b.Somebody(t), who)); !errors.Is(err, want) {
				t.Errorf("%s: %v", who, err)
			}
			if list := r.turnedAway(who); len(list) != 1 {
				t.Errorf("%s: %+v", who, list)
			}
		}
		// By another computer, what a browser came back with is worth nothing.
		s = r.goes(r.byBrowser(), b.Somebody(t), openidtest.Bob)
		s.Computer = newComputer(t)
		if err := r.refused(s); !errors.Is(err, team.TooLate) {
			t.Error(err)
		}
		if made := r.done(didArrive); len(made) != 2 {
			t.Errorf("%+v", made)
		}
		// They have no password here.
		for _, word := range []string{"", password, openidtest.Right} {
			if err := r.refused(r.as("jdoe", word)); !errors.Is(err, team.Refused) && !errors.Is(err, team.SignedOut) {
				t.Errorf("by %q: %v", word, err)
			}
		}
		if err := bob.ask("OwnPassword", []any{"", chosen}); !errors.Is(err, team.Elsewhere) {
			t.Error(err)
		}
		if err := root.ask("AccountSetPassword", []any{"bob", chosen}); !errors.Is(err, team.Elsewhere) {
			t.Error(err)
		}
	})
}

// A window, whole: it joins by a browser, comes back without one, is locked and opened again by
// it, and signs in by another; an administrator's tries the provider and changes it.
func TestAWindowComesInByABrowser(t *testing.T) {
	b := openidtest.New(t)
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	r.signsInBy(r.come("root"), b)
	login := app.ServerLogin{Address: r.Addr().String(), Browser: true, Keep: true, Trust: r.shown.kept.Certificate[0]}
	dir := t.TempDir()
	alone := open(t, dir, nil)
	ask := team.AskOf(alone.JoinServer(t.Context(), login, nil))
	if ask == nil || ask.For != team.AsksBrowser {
		t.Fatalf("%+v", ask)
	}
	jane := b.Somebody(t)
	back := jane.Answers(t, ask.Browser, openidtest.Jane)
	login.Answer = team.Answer{Ticket: ask.Ticket, Back: &back}
	if err := alone.JoinServer(t.Context(), login, nil); err != nil {
		t.Fatal(err)
	}
	if last, ok := alone.LastServer(); !ok || !last.Browser || last.Provider != "Corp" || last.User != "jdoe" {
		t.Errorf("what is kept: %+v", last)
	}
	alone.Stop()

	w := open(t, dir, nil)
	t.Cleanup(w.end)
	in := func(name string) {
		t.Helper()
		eventually(t, name+" is in", func() bool { s := w.Team(); return s.Connected && s.Name == name })
	}
	asked := func() *team.Ask {
		t.Helper()
		var a *team.Ask
		eventually(t, "their browser is asked for", func() bool { a = team.AskOf(w.Team().Err); return a != nil && a.For == team.AsksBrowser })
		return a
	}
	in("jdoe")
	w.LockServer()
	ask = asked()
	back = jane.Answers(t, ask.Browser, openidtest.Jane)
	w.AnswerServer(team.Answer{Ticket: ask.Ticket, Back: &back})
	in("jdoe")

	now, err := w.TeamProvider()
	if err != nil || !now.On || !now.Secret || now.Issuer != b.Issuer {
		t.Fatalf("%+v, %v", now, err)
	}
	if got, err := w.TryTeamProvider(now.Provider, now.Provider, nil); err != nil || got.Host == "" {
		t.Errorf("%+v, %v", got, err)
	}
	sees, err := w.SignInAtProvider(now.Provider, now.Provider, nil)
	if err != nil {
		t.Fatal(err)
	}
	if says, err := w.ProviderSaysOf(b.Somebody(t).Answers(t, sees.Browser, openidtest.Bob)); err != nil || says.Name != openidtest.Bob || says.Rights.Role != operator || says.No != "" {
		t.Errorf("%+v, %v", says, err)
	}
	is := now.Provider
	is.Label = "The company"
	if err := w.SetTeamProvider(now.Provider, is, nil); err != nil {
		t.Fatal(err)
	}
	if again, err := w.TeamProvider(); err != nil || again.Label != "The company" || !again.Secret {
		t.Errorf("%+v, %v", again, err)
	}

	// Somebody else sits down at it, once it is locked.
	w.LockServer()
	first := asked()
	w.SignInByBrowser(true, "", false)
	eventually(t, "another question is asked", func() bool { a := team.AskOf(w.Team().Err); return a != nil && a.Ticket != first.Ticket })
	ask = asked()
	back = b.Somebody(t).Answers(t, ask.Browser, openidtest.Bob)
	w.AnswerServer(team.Answer{Ticket: ask.Ticket, Back: &back})
	in(openidtest.Bob)
}

func TestWhatABrowserComesBackWithIsLookedAt(t *testing.T) {
	b := openidtest.New(t)
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	root := r.come("root")
	r.signsInBy(root, b)
	for what, change := range map[string]func(*openid.Back){
		"another state": func(b *openid.Back) { b.State = "x" },
		"another code":  func(b *openid.Back) { b.Code = "x" },
		"nothing":       func(b *openid.Back) { *b = openid.Back{} },
	} {
		r.Server.guard = newGuard()
		s := r.goes(r.byBrowser(), b.Somebody(t), openidtest.Jane)
		change(s.Answer.Back)
		if err := r.refused(s); !errors.Is(err, team.NoAnswerOfIt) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// What the provider says is said, and whoever cancels comes in by nothing.
	r.Server.guard = newGuard()
	var held *team.Held
	if err := r.refused(r.goes(r.byBrowser(), b.Somebody(t), "")); !errors.Is(err, team.ProviderSaidNo) || !errors.As(err, &held) || held.More.Said != "They pressed cancel." {
		t.Errorf("%v, %+v", err, held)
	}
	s := r.goes(r.byBrowser(), b.Somebody(t), openidtest.Jane)
	s.Answer.Back = nil
	if err := r.refused(s); !errors.Is(err, team.TooLate) {
		t.Error(err)
	}
	// Whoever makes them up waits, as whoever guesses passwords does.
	r.Server.guard = newGuard()
	for i := 0; ; i++ {
		s := r.byBrowser()
		err := r.refused(s)
		if errors.Is(err, team.TooMany) {
			if i < addressTries {
				t.Errorf("after %d", i)
			}
			break
		}
		if i > 2*addressTries {
			t.Fatal("nobody is ever held up")
		}
		s.Browser, s.Answer = false, team.Answer{Ticket: team.AskOf(err).Ticket, Back: &openid.Back{At: "http://localhost:1", State: "x", Code: "x"}}
		r.refused(s)
	}

	b.Server.Change(func(s *openidtest.Server) { s.Away = true })
	r.Server.guard = newGuard()
	r.Server.signer.at = nil // which knows where people sign in, and would send them there
	if err := r.refused(r.byBrowser()); !errors.Is(err, team.ProviderAway) {
		t.Error(err)
	}
	var now team.ProviderNow
	if err := root.ask("Provider", nil, &now); err != nil || now.Why == "" || now.Failed.IsZero() || !now.Secret {
		t.Errorf("%+v, %v", now, err)
	}
}

func TestNobodyIsPushedOutByThoseAtTheirBrowsers(t *testing.T) {
	s := newSteps()
	at := func(place, key, name string) string {
		return s.wait(s.begin(&entering{account: accounts.Account{Name: name}, computer: accounts.Computer{Place: place, Key: key}}))
	}
	ana, first := at("10.0.0.1", "ana", "ana"), at("10.0.0.2", "first", "")
	for i := range maxBrowsingFrom + 50 {
		at("10.0.0.3", "k"+string(rune('a'+i)), "")
	}
	if len(s.strangers) != maxBrowsingFrom+1 {
		t.Errorf("%d are kept", len(s.strangers))
	}
	for ticket, key := range map[string]string{ana: "ana", first: "first"} {
		if _, err := s.back(ticket, key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
	one := at("10.0.0.2", "first", "")
	if at("10.0.0.2", "first", ""); s.strangers[one] != nil {
		t.Error("one who began again has two")
	}
}

// Those a provider answered for are looked up again, for as long as they are signed in.
func TestWhoeverIsHereByAProviderIsRenewed(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
		root := r.come("root")
		r.signsInBy(root, b)
		looks := func() {
			t.Helper()
			if err := r.followThere(); err != nil {
				t.Fatal(err)
			}
		}
		comes := func(name string) (*caller, team.Server) {
			t.Helper()
			s := r.goes(r.byBrowser(), b.Somebody(t), name)
			c := r.comeAs(s)
			s.Answer, s.Token = team.Answer{}, c.Token
			return c, s
		}
		gone := func(c *caller, what string) {
			t.Helper()
			eventually(t, what, func() bool { return c.ask("Own", nil) != nil })
		}
		jane, janes := comes(openidtest.Jane)
		bob, bobs := comes(openidtest.Bob)
		zoe, zoes := comes(openidtest.Zoe)
		looks()
		looks() // by what the first time gave
		for _, c := range []*caller{jane, bob, zoe} {
			if err := c.ask("Own", nil); err != nil {
				t.Errorf("%s: %v", c.Welcome.Name, err)
			}
		}
		b.Put(t, openidtest.Jane, false, openidtest.Readers)
		b.Put(t, openidtest.Bob, false)
		b.Put(t, openidtest.Zoe, true, openidtest.Readers)
		looks()
		gone(jane, "jane is a reader")
		gone(bob, "bob is in no group")
		gone(zoe, "zoe is switched off")
		if as := r.comeAs(janes); as.Role != reader || !slices.Equal(as.Groups, []string{"paris"}) {
			t.Errorf("%+v", as.Welcome)
		}
		for _, s := range []team.Server{bobs, zoes} {
			if err := r.refused(s); !errors.Is(err, team.SignedOut) {
				t.Error(err)
			}
		}
		left := r.done(didLeave)
		for who, code := range map[string]string{openidtest.Bob: team.NoClaim.Code, openidtest.Zoe: team.NotRenewed.Code} {
			if !slices.ContainsFunc(left, func(d Done) bool { return d.Who == who && d.Code == code }) {
				t.Errorf("%s: %+v", who, left)
			}
		}
		if n := len(r.done(didFollow)); n != 1 {
			t.Errorf("%d are written to have changed", n)
		}

		// Switched off, it lets in nobody of its own, and those who are here go.
		jane = r.comeAs(janes)
		if err := r.provides(root, func(p *accounts.Provider) { p.On = false }, nil); err != nil {
			t.Fatal(err)
		}
		gone(jane, "the provider is switched off")
		if err := r.refused(r.byBrowser()); !errors.Is(err, team.NoProvider) {
			t.Error(err)
		}
	})
}

func TestAProviderThatIsAwaySignsNobodyOutForADay(t *testing.T) {
	b := openidtest.New(t)
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	r.signsInBy(r.come("root"), b)
	s := r.goes(r.byBrowser(), b.Somebody(t), openidtest.Jane)
	jane := r.comeAs(s)
	s.Answer, s.Token = team.Answer{}, jane.Token
	looks := func() {
		t.Helper()
		if err := r.followThere(); err != nil {
			t.Fatal(err)
		}
	}
	ago := func(d time.Duration) {
		t.Helper()
		if _, err := r.beside.Exec(`UPDATE accounts SET confirmed_at = ? WHERE source <> ''`, database.Stamp(time.Now().Add(-d))); err != nil {
			t.Fatal(err)
		}
		eventually(t, "it is read again", func() bool {
			a, err := r.Server.book.Get("jdoe")
			return err == nil && time.Since(a.Confirmed).Round(time.Minute) == d.Round(time.Minute)
		})
	}
	b.Server.Change(func(s *openidtest.Server) { s.Away = true })
	ago(withoutIt - time.Hour)
	looks()
	r.comeAs(s)
	b.Server.Change(func(s *openidtest.Server) { s.Away = false })
	looks()
	if a, err := r.Server.book.Get("jdoe"); err != nil || time.Since(a.Confirmed) > time.Minute {
		t.Errorf("%v, %v", a.Confirmed, err)
	}
	b.Server.Change(func(s *openidtest.Server) { s.Away = true })
	ago(withoutIt + time.Hour)
	looks()
	if err := r.refused(s); !errors.Is(err, team.SignedOut) {
		t.Error(err)
	}
	if left := r.done(didLeave); len(left) != 1 || left[0].Code != team.LongAgo.Code {
		t.Errorf("%+v", left)
	}

	// One that gives nothing to renew by has them sign in again after a day.
	b.Server.Change(func(s *openidtest.Server) { s.Away = false })
	if err := r.provides(r.come("root"), func(p *accounts.Provider) { p.Scopes = []string{"openid", "profile"} }, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.beside.Exec(`DELETE FROM secrets WHERE ref LIKE 'account/renewal/%'`); err != nil {
		t.Fatal(err)
	}
	s = r.goes(r.byBrowser(), b.Somebody(t), openidtest.Jane)
	jane = r.comeAs(s)
	s.Answer, s.Token = team.Answer{}, jane.Token
	looks()
	r.comeAs(s)
	ago(withoutIt + time.Hour)
	looks()
	if err := r.refused(s); !errors.Is(err, team.SignedOut) {
		t.Error(err)
	}
}

func TestSomebodyOfAProviderIsAskedAgain(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
		r.signsInBy(r.come("root"), b)
		hers := b.Somebody(t)
		s := r.goes(r.byBrowser(), hers, openidtest.Jane)
		jane := r.comeAs(s)
		s.Browser, s.Answer, s.Token = false, team.Answer{}, jane.Token

		// Before what matters.
		change := func() error { return jane.ask("AccountInvite", []any{"root"}) }
		if err := change(); err != nil {
			t.Fatal(err)
		}
		late := func(c *caller) {
			t.Helper()
			for _, v := range r.here() {
				if v.person().Name == c.Welcome.Name {
					p := v.presence()
					p.mu.Lock()
					p.proved = time.Now().Add(-sureFor)
					p.mu.Unlock()
				}
			}
		}
		late(jane)
		time.Sleep(1100 * time.Millisecond) // the provider counts in seconds
		err := change()
		ask := team.AskOf(err)
		if !errors.Is(err, team.SayAgain) || ask == nil || ask.For != team.AsksBrowser || ask.Browser == "" {
			t.Fatalf("%v, %+v", err, ask)
		}
		// Somebody else, at the window she left open.
		back := b.Somebody(t).Answers(t, ask.Browser, openidtest.Bob)
		err = jane.ask("Prove", []any{team.Answer{Back: &back}})
		if ask = team.AskOf(err); !errors.Is(err, team.SomebodyElse) || ask == nil || ask.Browser == "" {
			t.Fatalf("%v", err)
		}
		if err := change(); !errors.Is(err, team.SayAgain) {
			t.Error(err)
		}
		ask = team.AskOf(change())
		back = hers.Answers(t, ask.Browser, openidtest.Jane)
		if err := jane.ask("Prove", []any{team.Answer{Back: &back}}); err != nil {
			t.Fatal(err)
		}
		if err := change(); err != nil {
			t.Error(err)
		}

		// And at a window that was locked.
		s.Locked = true
		locked, _ := r.asked(s)
		if locked.For != team.AsksBrowser || locked.Browser == "" {
			t.Fatalf("%+v", locked)
		}
		time.Sleep(1100 * time.Millisecond)
		other := r.back(s, locked, b.Somebody(t), openidtest.Bob)
		locked, code := r.asked(other)
		if code != team.SomebodyElse.Code || locked.For != team.AsksBrowser {
			t.Fatalf("%q, %+v", code, locked)
		}
		open := r.back(s, locked, hers, openidtest.Jane)
		if as := r.comeAs(open); as.Welcome.Name != "jdoe" {
			t.Errorf("%+v", as.Welcome)
		}
	})
}

func TestASecondFactorBesideAProvider(t *testing.T) {
	b := openidtest.New(t)
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	r.signsInBy(r.come("root"), b)
	r.rule(func(is *accounts.Rules) { is.Second, is.SecondToo = accounts.OfAll, true })
	hers := b.Somebody(t)
	s := r.goes(r.byBrowser(), hers, openidtest.Jane)
	ask, _ := r.asked(s)
	if ask.For != team.AsksFactor {
		t.Fatalf("%+v", ask)
	}
	app := &phone{t: t, secret: ask.Secret}
	s.Answer = team.Answer{Ticket: ask.Ticket, Code: app.says()}
	if ask, _ = r.asked(s); ask.For != team.AsksKept {
		t.Fatalf("%+v", ask)
	}
	kept := ask.Codes
	s.Answer = team.Answer{Ticket: ask.Ticket}
	r.comeAs(s)

	// It is asked after the provider, at the door and before what matters.
	s = r.goes(r.byBrowser(), hers, openidtest.Jane)
	if ask, _ = r.asked(s); ask.For != team.AsksCode || !slices.Equal(ask.With, []string{accounts.ByCode}) {
		t.Fatalf("%+v", ask)
	}
	s.Answer = team.Answer{Ticket: ask.Ticket, Code: app.says()}
	jane := r.comeAs(s)
	err := jane.ask("Prove", []any{team.Answer{Code: kept[0]}})
	if ask = team.AskOf(err); ask == nil || ask.For != team.AsksBrowser {
		t.Fatalf("by a code alone: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	back := hers.Answers(t, ask.Browser, openidtest.Jane)
	err = jane.ask("Prove", []any{team.Answer{Back: &back}})
	if ask = team.AskOf(err); ask == nil || ask.For != team.AsksCode || !errors.Is(err, team.OneMore) {
		t.Fatalf("%v", err)
	}
	if err = jane.ask("Prove", []any{team.Answer{Code: "000000"}}); !errors.Is(err, team.WrongCode) || team.AskOf(err) == nil || team.AskOf(err).For != team.AsksCode {
		t.Fatalf("%v", err)
	}
	if err = jane.ask("Prove", []any{team.Answer{Code: kept[0]}}); err != nil {
		t.Error(err)
	}
	// Which is good once.
	if err = jane.ask("Prove", []any{team.Answer{Code: kept[1]}}); team.AskOf(err) == nil || team.AskOf(err).For != team.AsksBrowser {
		t.Errorf("%v", err)
	}
}

// Where only computers that are known come in, somebody new is known by name once they tried,
// and is invited.
func TestSomebodyOfAProviderIsInvited(t *testing.T) {
	b := openidtest.New(t)
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	root := r.come("root")
	r.signsInBy(root, b)
	r.rule(func(is *accounts.Rules) { is.Known = true })
	where := r.byBrowser()
	if err := r.refused(r.goes(where, b.Somebody(t), openidtest.Jane)); !errors.Is(err, team.NotKnown) {
		t.Fatal(err)
	}
	var code team.Invite
	if err := root.ask("AccountInvite", []any{"jdoe"}, &code); err != nil {
		t.Fatal(err)
	}
	wrong := where
	wrong.Invite = "WRONG"
	if err := r.refused(r.goes(wrong, b.Somebody(t), openidtest.Jane)); !errors.Is(err, team.BadInvite) {
		t.Error(err)
	}
	invited := where
	invited.Invite = code.Code
	r.comeAs(r.goes(invited, b.Somebody(t), openidtest.Jane))
	r.comeAs(r.goes(where, b.Somebody(t), openidtest.Jane))
}

func TestAProviderIsTried(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		r := serve(t, map[string]accounts.Rights{"root": {Role: admin}, "ana": {Role: operator}, openidtest.Bob: {Role: reader}})
		root, ana := r.come("root"), r.come("ana")
		is := accounts.Provider{Config: b.Config}
		try := func(is accounts.Provider, secret *string) (trial team.ProviderTrial, err error) {
			t.Helper()
			err = root.ask("TryProvider", []any{changed(t, accounts.Provider{}, is), secret}, &trial)
			return trial, err
		}
		trial, err := try(is, &b.Secret)
		if err != nil || trial.Host == "" || !trial.Renews {
			t.Fatalf("%+v, %v", trial, err)
		}
		if err := ana.ask("TryProvider", []any{[]team.Edit{}, nil}); !errors.Is(err, team.NotYours) {
			t.Error(err)
		}
		wrong, none := "nothing", ""
		for what, c := range map[string]struct {
			change func(*accounts.Provider)
			secret *string
			want   error
		}{
			"another secret": {func(*accounts.Provider) {}, &wrong, team.NotItsClient},
			"no secret":      {func(*accounts.Provider) {}, &none, team.NotItsClient},
			"nobody there":   {func(p *accounts.Provider) { p.Issuer = "https://127.0.0.1:1" }, &b.Secret, team.ProviderSilent},
			"nothing there":  {func(p *accounts.Provider) { p.Issuer += "/none" }, &b.Secret, team.NoneThere},
			"another one":    {func(p *accounts.Provider) { p.Issuer += "/" }, &b.Secret, team.OtherIssuer},
		} {
			as := is
			if c.change(&as); true {
				if _, err := try(as, c.secret); !errors.Is(err, c.want) {
					t.Errorf("%s: %v", what, err)
				}
			}
		}
		unknown := is
		unknown.Authorities = ""
		if trial, err = try(unknown, &b.Secret); err != nil || trial.Certificate == nil || len(trial.Certificate.Fingerprint) != 95 {
			t.Fatalf("%+v, %v", trial, err)
		}
		unknown.Authorities = trial.Certificate.PEM
		if _, err = try(unknown, &b.Secret); err != nil {
			t.Errorf("once it is trusted: %v", err)
		}
		if err := r.provides(root, func(p *accounts.Provider) { *p = is; p.On = true }, &b.Secret); !errors.Is(err, team.NoClaims) {
			t.Error(err)
		}

		// Somebody signs in at it, which has nobody come in.
		says := func(is accounts.Provider, name string) (says team.ProviderSays) {
			t.Helper()
			var ask team.Ask
			if err := root.ask("SignInAtProvider", []any{changed(t, accounts.Provider{}, is), b.Secret}, &ask); err != nil {
				t.Fatal(err)
			}
			back := b.Somebody(t).Answers(t, ask.Browser, name)
			if err := root.ask("ProviderSaysOf", []any{back}, &says); err != nil {
				t.Fatal(err)
			}
			if err := root.ask("ProviderSaysOf", []any{back}, &says); !errors.Is(err, team.TooLate) {
				t.Errorf("twice: %v", err)
			}
			return says
		}
		jane := says(is, openidtest.Jane)
		if jane.Name != "jdoe" || jane.Called != "Jane Doe" || jane.No != team.NoClaim.Code || !jane.Renewed || !jane.When ||
			!slices.Contains(jane.Says, openid.Said{Claim: "groups", Value: openidtest.Admins, Gives: true}) {
			t.Errorf("%+v", jane)
		}
		is.Gives = ofClaims
		if jane = says(is, openidtest.Jane); jane.No != "" || jane.Rights.Role != admin || len(jane.By) != 1 {
			t.Errorf("%+v", jane)
		}
		if bob := says(is, openidtest.Bob); bob.No != team.NameTaken.Code {
			t.Errorf("%+v", bob)
		}
		if _, err := r.Server.book.Get("jdoe"); !errors.Is(err, accounts.ErrNobody) {
			t.Errorf("an account was made of it: %v", err)
		}
		r.signsInBy(root, b)
		for _, d := range append(r.done("provider.change"), r.done("provider.try")...) {
			if strings.Contains(d.About, "BEGIN") || strings.Contains(d.About, b.Secret) || strings.Contains(d.Error, b.Secret) {
				t.Errorf("%+v", d)
			}
		}
		// Whoever has the window of an administrator does not send the secret to a provider of theirs.
		if err := root.ask("TryProvider", []any{[]team.Edit{{Path: []team.Step{{Field: "issuer"}}, Value: []byte(`"https://127.0.0.1:1"`)}}, nil}); !errors.Is(err, team.SecretAgain) {
			t.Error(err)
		}
	})
}
