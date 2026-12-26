package server

import (
	"errors"
	"slices"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
)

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
	case <-time.After(5 * time.Second):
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
	case <-time.After(5 * time.Second):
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
