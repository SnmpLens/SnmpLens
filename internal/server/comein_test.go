package server

import (
	"errors"
	"slices"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
)

// chosen is what somebody takes in place of the password they were given.
const chosen = "le chat dort sur le toit"

// refused is why somebody does not come in.
func (r *served) refused(s team.Server) error {
	r.t.Helper()
	c, _, err := s.Come(r.t.Context(), "v2.0.0", nil, nil)
	if err == nil {
		c.Close()
	}
	return err
}

// What brings a window back is worth nothing on another computer, which is written down.
func TestATokenIsWorthNothingElsewhere(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}})
	alice := r.come("alice")
	by := r.at("alice")
	by.Password, by.Token, by.Computer = "", alice.Token, newComputer(t)
	if err := r.refused(by); !errors.Is(err, team.SignedOut) {
		t.Errorf("shown by another computer: %v", err)
	}
	select {
	case <-alice.Done():
	case <-time.After(30 * time.Second):
		t.Error("what was copied still lets her in")
	}
	if list := written(t, r.record, func(d Done) bool { return d.Error == accounts.ErrCopied.Error() }); len(list) != 1 || list[0].Who != "alice" {
		t.Errorf("what is written of it: %+v", list)
	}
	by.Computer = ""
	if err := r.refused(by); !errors.Is(err, team.SignedOut) {
		t.Errorf("and by one that has no key: %v", err)
	}
}

// Wrong passwords lock an account for whoever gave them, which is said with until when, and
// never for whoever comes from a computer of theirs.
func TestAnAccountIsLockedForWhoeverGuesses(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "root": {Role: admin}})
	r.come("alice")
	if err := r.book.SetRules(func(is accounts.Rules) (accounts.Rules, error) { is.Tries = 4; return is, nil }); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second) // which the server reads within
	for _, name := range []string{"alice", "nobody"} {
		guess := r.at(name)
		guess.Computer, guess.Password = newComputer(t), "not the one at all"
		for i := range 4 {
			r.Server.guard.passed("127.0.0.1", name) // as from as many addresses
			if err := r.refused(guess); !errors.Is(err, team.Refused) {
				t.Fatalf("%s, guess %d: %v", name, i+1, err)
			}
		}
		r.Server.guard.passed("127.0.0.1", name)
		guess.Password = password
		var held *team.Held
		if err := r.refused(guess); !errors.Is(err, team.Locked) || !errors.As(err, &held) || time.Until(held.More.Until) < 14*time.Minute || time.Until(held.More.Until) > 15*time.Minute {
			t.Errorf("%s, with the right one: %v, %+v", name, err, held)
		}
	}
	r.come("alice")
	if list := written(t, r.record, func(d Done) bool { return d.What == didLock }); len(list) != 2 {
		t.Errorf("what is written of it: %+v", list)
	}
	// From her own computer it is counted apart.
	guess := r.at("alice")
	guess.Password = "not the one at all"
	for range 4 {
		if err := r.refused(guess); !errors.Is(err, team.Refused) {
			t.Fatal(err)
		}
	}
	if err := r.refused(r.at("alice")); !errors.Is(err, team.Locked) {
		t.Errorf("guessed at from there: %v", err)
	}
	if err := r.book.Unlock("alice"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	r.come("alice")
}

// Whoever is here sees where they are signed in, and has one of those computers forgotten;
// the rules are an administrator's, and what they change is written down.
func TestWhereSomebodyIsSignedIn(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: reader}, "root": {Role: admin}})
	alice, root := r.come("alice"), r.come("root")
	other := r.at("alice")
	other.Computer, other.From = newComputer(t), "a computer she lost"
	lost := r.comeAs(other)
	var own accounts.Account
	if err := alice.ask("Own", nil, &own); err != nil || len(own.Computers) != 2 || len(own.Tokens) != 2 {
		t.Fatalf("%+v, %v", own, err)
	}
	i := slices.IndexFunc(own.Computers, func(c accounts.Computer) bool { return c.Name == other.From })
	if err := alice.ask("OwnForget", []any{own.Computers[i].Key}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lost.Done():
	case <-time.After(30 * time.Second):
		t.Error("it stays signed in")
	}
	if list := written(t, r.record, func(d Done) bool { return d.What == didForgetComputer }); len(list) != 1 || list[0].About != other.From+" "+accounts.ShortKey(own.Computers[i].Key) {
		t.Errorf("what is written of it: %+v", list)
	}
	was := accounts.FirstRules
	is := was
	is.Tries, is.Second = 5, accounts.OfAdmins
	if err := alice.ask("SetSignInRules", []any{changed(t, was, is)}); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader sets them: %v", err)
	}
	if err := root.ask("SetSignInRules", []any{changed(t, was, is)}); err != nil {
		t.Fatal(err)
	}
	if err := alice.ask("SignInRules", nil, &was); err != nil || was != is {
		t.Errorf("%+v, %v", was, err)
	}
	if list := written(t, r.record, func(d Done) bool { return d.What == "server.signIn" && d.Error == "" }); len(list) != 1 || list[0].About != "second admins, tries 5" {
		t.Errorf("what is written of the rules: %+v", list)
	}
}

// asked is what the server asks of somebody before they come in.
func (r *served) asked(s team.Server) (*team.Ask, string) {
	r.t.Helper()
	err := r.refused(s)
	ask := team.AskOf(err)
	if ask == nil {
		r.t.Fatalf("nothing is asked: %v", err)
	}
	var c interface{ ErrorCode() string }
	errors.As(err, &c)
	return ask, c.ErrorCode()
}

// Somebody who was given a password chooses another before anything is shown to them.
func TestAPasswordTheyWereGivenIsChanged(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	root := r.come("root")
	if err := root.ask("AccountAdd", []any{"alice", password, accounts.Rights{Role: reader}}); err != nil {
		t.Fatal(err)
	}
	alice := r.at("alice")
	ask, code := r.asked(alice)
	if code != team.OneMore.Code || ask.For != team.AsksPassword || ask.Why != accounts.DueGiven || ask.Least != accounts.FirstRules.Length || ask.Ticket == "" {
		t.Fatalf("%q, %+v", code, ask)
	}
	alice.Password = ""
	answers := func(is string) { alice.Answer = team.Answer{Ticket: ask.Ticket, New: is} }
	for _, wrong := range []struct{ is, code string }{{"short", accounts.TooShort}, {password, accounts.WasUsed}, {"alicealicealice1", accounts.TooEasy}} {
		answers(wrong.is)
		was := ask.Ticket
		if ask, code = r.asked(alice); code != wrong.code || ask.Ticket == was {
			t.Errorf("%q: %q, %+v", wrong.is, code, ask)
		}
	}
	elsewhere := alice
	elsewhere.Computer, elsewhere.Answer = newComputer(t), team.Answer{Ticket: ask.Ticket, New: chosen}
	if err := r.refused(elsewhere); !errors.Is(err, team.TooLate) {
		t.Errorf("answered from another computer: %v", err)
	}
	answers(chosen)
	c := r.comeAs(alice)
	if c.Welcome.Name != "alice" || c.Welcome.Token == "" {
		t.Errorf("%+v", c.Welcome)
	}
	if err := r.refused(alice); !errors.Is(err, team.TooLate) {
		t.Errorf("the same answer again: %v", err)
	}
	if err := r.refused(r.at("alice")); !errors.Is(err, team.Refused) {
		t.Errorf("the one she was given: %v", err)
	}
	with := r.at("alice")
	with.Password = chosen
	r.comeAs(with)
	if list := written(t, r.record, func(d Done) bool { return d.Who == "alice" && d.Error == "" }); len(list) != 3 || list[2].What != didOwnPassword && list[1].What != didOwnPassword {
		t.Errorf("what is written: %+v", list)
	}
	// Rules that ask for more are asked of whoever comes in from then on.
	was, is := accounts.FirstRules, accounts.FirstRules
	is.Length = 30
	if err := root.ask("SetSignInRules", []any{changed(t, was, is)}); err != nil {
		t.Fatal(err)
	}
	if ask, _ = r.asked(with); ask.Why != accounts.DueWeak || ask.Least != 30 {
		t.Errorf("%+v", ask)
	}
	r.Server.steps.now = func() time.Time { return time.Now().Add(stepsLast + time.Second) }
	with.Password = ""
	with.Answer = team.Answer{Ticket: ask.Ticket, New: "le chat dort sur le toit de la maison"}
	if err := r.refused(with); !errors.Is(err, team.TooLate) {
		t.Errorf("answered too late: %v", err)
	}
}

// Whoever signs in between the list of the accounts and what is forgotten by it is kept: they
// were asked who they are again, a second after they said it.
func TestWhoeverComesInMeanwhileIsKept(t *testing.T) {
	p := &presences{of: map[string]*presence{}}
	read := time.Now()
	came := read.Add(time.Millisecond)
	p.begins("new", came)
	if p.keep(nil, read); !p.at("new", accounts.Rules{}, came).sure(came) {
		t.Error("they are forgotten as they come in")
	}
	p.keep([]accounts.Account{{Tokens: []accounts.Token{{ID: "new"}}}}, came.Add(time.Second))
	if len(p.of) != 1 {
		t.Error("somebody who is signed in is forgotten")
	}
	if p.keep(nil, came.Add(time.Second)); len(p.of) != 0 {
		t.Error("a token that is no more is remembered")
	}
}

// Nobody fills the server with passwords that are right and answers that never come.
func TestThoseWhoAreEnteringAreBounded(t *testing.T) {
	s := newSteps()
	now := time.Now()
	s.now = func() time.Time { return now }
	first := s.wait(s.begin(&entering{account: accounts.Account{Name: "first"}, computer: accounts.Computer{Key: "k"}}))
	for i := range maxEntering + 10 {
		now = now.Add(time.Millisecond)
		s.wait(s.begin(&entering{account: accounts.Account{Name: "a"}, computer: accounts.Computer{Key: string(rune('a' + i))}}))
	}
	if len(s.of) != maxEntering {
		t.Errorf("%d are waited for", len(s.of))
	}
	if _, err := s.back(first, "k"); !errors.Is(err, team.TooLate) {
		t.Errorf("the oldest is still waited for: %v", err)
	}
	again := s.wait(s.begin(&entering{account: accounts.Account{Name: "a"}, computer: accounts.Computer{Key: "z"}}))
	last := s.wait(s.begin(&entering{account: accounts.Account{Name: "a"}, computer: accounts.Computer{Key: "z"}}))
	if _, err := s.back(again, "z"); !errors.Is(err, team.TooLate) {
		t.Errorf("one who began again: %v", err)
	}
	for range mostAnswers {
		e, err := s.back(last, "z")
		if err != nil {
			t.Fatal(err)
		}
		last = s.wait(e)
	}
	if _, err := s.back(last, "z"); !errors.Is(err, team.TooLate) {
		t.Errorf("one more answer than there may be: %v", err)
	}
}
