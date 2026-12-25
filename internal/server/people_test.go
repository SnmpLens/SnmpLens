package server

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
)

// An administrator gives somebody an account from a window, changes what they may do
// while they are there, and reads what was done.
func TestAccountsAreGivenFromAWindow(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}})
	alice := r.window("alice", nil)
	if err := alice.AccountAdd("bob", "short", accounts.Rights{Role: reader}); err == nil {
		t.Error("a password of five letters is taken")
	}
	if err := alice.AccountAdd("bob", password, accounts.Rights{Role: reader}); err != nil {
		t.Fatal(err)
	}
	list, err := alice.Accounts()
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v, %v", list, err)
	}
	for _, a := range list {
		if a.Hash != nil || a.Salt != nil || slices.ContainsFunc(a.Tokens, func(t accounts.Token) bool { return t.Hash != nil }) {
			t.Errorf("what proves who %s is comes to a window: %+v", a.Name, a)
		}
	}
	bob := r.window("bob", nil)
	if s := bob.Team(); s.May(operator) || s.MayWrite() || s.User != "bob" {
		t.Errorf("bob is told %+v", s)
	}
	if _, err := bob.Accounts(); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader reads the accounts: %v", err)
	}
	here, err := alice.AccountsHere()
	if err != nil || len(here) != 2 || here[0].Name == here[1].Name || here[0].From != "127.0.0.1" {
		t.Errorf("%+v, %v", here, err)
	}

	// His window comes back as what he is now, with nothing asked of him.
	if err := alice.AccountSetRights("bob", accounts.Rights{Role: operator, Writes: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bob is told what he may do now", func() bool { s := bob.Team(); return s.Connected && s.May(operator) && s.MayWrite() })

	// He changes his password, and goes on.
	if err := bob.OwnPassword("not it at all", "another long password"); !errors.Is(err, team.Refused) {
		t.Errorf("with a password that is not his: %v", err)
	}
	if err := bob.OwnPassword(password, "another long password"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * checkEvery)
	if !bob.Team().Connected {
		t.Errorf("his own window is sent away by his new password: %+v", bob.Team())
	}
	bob.RetryServer()
	if _, err := bob.EventsCounts(); err != nil {
		t.Error(err)
	}

	if err := alice.AccountRemove("alice"); err == nil {
		t.Error("the last administrator is taken away")
	}
	if err := alice.AccountRemove("bob"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bob is out", func() bool { s := bob.Team(); return !s.Connected && s.Blocked() && errors.Is(s.Err, team.SignedOut) })

	done, err := alice.ServerRecord(team.RecordQuestion{Most: 50, Text: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	var what []string
	for _, d := range slices.Backward(done) {
		what = append(what, d.Who+" "+d.What)
	}
	for _, want := range []string{"alice account.add", "bob signIn", "alice account.rights", "bob account.ownPassword", "alice account.remove"} {
		if !slices.Contains(what, want) {
			t.Errorf("%q is not written: %q", want, what)
		}
	}
	alone := open(t, t.TempDir(), nil)
	defer alone.Stop()
	if _, err := alone.Accounts(); !errors.Is(err, app.ErrNoServer) {
		t.Errorf("a window of its own: %v", err)
	}
}

// What was changed just before the window is gone reaches the server, and a window
// that left comes back without the certificate being compared again.
func TestLeavingAndComingBack(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}})
	r.targets("public", "127.0.0.2")
	alice := r.window("alice", nil)
	if err := alice.ChangeTargets(func(b *app.TargetBook) error { b.List[0].Label = "said at the last moment"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := alice.LeaveServer(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.life.Targets().List[0].Label; got != "said at the last moment" {
		t.Errorf("the server has %q", got)
	}
	alice.end()
	eventually(t, "her token is worth nothing", func() bool {
		list, err := r.book.List()
		return err == nil && len(list) == 1 && len(list[0].Tokens) == 0
	})

	alone := open(t, alice.dir, nil)
	if alone.Team().Joined {
		t.Error("the next start works on the server")
	}
	last, ok := alone.LastServer()
	if !ok || last.Address != r.Addr().String() || last.User != "alice" || last.Trust == nil || last.Password != "" {
		t.Errorf("what there is to come back with: %+v, %v", last, ok)
	}
	last.Password = password
	if err := alone.JoinServer(t.Context(), last, nil); err != nil {
		t.Error(err)
	}
	alone.Stop()
	again := open(t, alice.dir, nil)
	defer again.Stop()
	eventually(t, "she is back", func() bool { return again.Team().Connected })
}
