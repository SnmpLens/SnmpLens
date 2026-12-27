package server

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
)

// phone says codes as the application on one does.
type phone struct {
	t      *testing.T
	secret string
	// ahead is how many codes it said already: each is good once, and the next one is taken
	// half a minute before its time.
	ahead int64
}

func (p *phone) says() string {
	p.t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(p.secret)
	if err != nil {
		p.t.Fatal(err)
	}
	m := hmac.New(sha1.New, raw)
	_ = binary.Write(m, binary.BigEndian, time.Now().Unix()/30-1+p.ahead)
	p.ahead++
	sum := m.Sum(nil)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[sum[len(sum)-1]&0xf:])&0x7fffffff%1_000_000)
}

// rule changes what coming in takes, and waits until the server says so.
func (r *served) rule(change func(*accounts.Rules)) {
	r.t.Helper()
	var want accounts.Rules
	if err := r.book.SetRules(func(is accounts.Rules) (accounts.Rules, error) { change(&is); want = is; return is, nil }); err != nil {
		r.t.Fatal(err)
	}
	eventually(r.t, "the server has read the rules", func() bool { is, err := r.Server.book.Rules(); return err == nil && is == want })
}

// Somebody the rules ask for a second factor adds one on the way in, and is asked for it from
// then on: a password alone lets nobody in as them.
func TestASecondFactorIsAddedOnTheWayIn(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}, "ana": {Role: reader}})
	r.rule(func(is *accounts.Rules) { is.Second = accounts.OfAdmins })
	r.come("ana")
	root := r.at("root")
	ask, _ := r.asked(root)
	if ask.For != team.AsksFactor || ask.Secret == "" || ask.Address == "" {
		t.Fatalf("%+v", ask)
	}
	hers := &phone{t: t, secret: ask.Secret}
	root.Password = ""
	answers := func(a team.Answer) { a.Ticket, root.Answer = ask.Ticket, a; root.Answer.Ticket = ask.Ticket }
	answers(team.Answer{Code: "000000"})
	secret, code := ask.Secret, ""
	if ask, code = r.asked(root); code != team.WrongCode.Code || ask.Secret != secret {
		t.Fatalf("a wrong code: %q, %+v", code, ask)
	}
	answers(team.Answer{Code: hers.says(), Name: "her phone"})
	if ask, code = r.asked(root); code != team.OneMore.Code || ask.For != team.AsksKept || len(ask.Codes) != 10 {
		t.Fatalf("%q, %+v", code, ask)
	}
	written1 := ask.Codes
	answers(team.Answer{})
	r.comeAs(root)

	// With the password, then a code of now, or one she wrote down.
	for _, says := range []string{hers.says(), written1[7]} {
		root = r.at("root")
		if ask, _ = r.asked(root); ask.For != team.AsksCode || !slices.Equal(ask.With, []string{accounts.ByCode}) || ask.Secret != "" || ask.Codes != nil {
			t.Fatalf("%+v", ask)
		}
		root.Password = ""
		answers(team.Answer{Code: "123456"})
		if ask, code = r.asked(root); code != team.WrongCode.Code {
			t.Errorf("a wrong code: %q", code)
		}
		answers(team.Answer{Code: says})
		r.comeAs(root)
	}
	did := func(what string) (n int) {
		list, err := r.record.Newest(team.RecordQuestion{Most: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range list {
			if d.What == what && d.Who == "root" && d.Error == "" {
				n++
			}
		}
		return n
	}
	if did(didAddFactor) != 1 || did(didRecover) != 1 || did(didSignIn) != 3 {
		t.Errorf("what is written: %d, %d, %d", did(didAddFactor), did(didRecover), did(didSignIn))
	}
}

// Wrong codes lock an account as wrong passwords do, and a right password in between takes
// none of them back.
func TestWrongCodesLockAnAccount(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	secret := accounts.NewCodeSecret()
	hers := &phone{t: t, secret: secret}
	if _, err := r.Server.book.AddCode("root", secret, hers.says(), ""); err != nil {
		t.Fatal(err)
	}
	r.rule(func(is *accounts.Rules) { is.Tries = 4 })
	for i := range 4 {
		root := r.at("root")
		ask, _ := r.asked(root)
		root.Password, root.Answer = "", team.Answer{Ticket: ask.Ticket, Code: "000000"}
		if _, code := r.asked(root); code != team.WrongCode.Code {
			t.Fatalf("code %d: %q", i+1, code)
		}
	}
	if err := r.refused(r.at("root")); !errors.Is(err, team.Locked) {
		t.Errorf("after four: %v", err)
	}
}

// A window that is locked, or left alone for as long as the rules say, shows nothing more
// until its person says who they are, and stays signed in all the while.
func TestAWindowIsLocked(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"ana": {Role: reader}})
	r.rule(func(is *accounts.Rules) { is.IdleMinutes = 5 })
	ana := r.come("ana")
	var idle int
	if err := ana.ask("Touched", nil, &idle); err != nil || idle != 5 {
		t.Fatalf("%d, %v", idle, err)
	}
	back := r.at("ana")
	back.Password, back.Token, back.Locked = "", ana.Token, true
	ask, _ := r.asked(back)
	if ask.For != team.AsksAgain || len(ask.With) != 0 {
		t.Fatalf("%+v", ask)
	}
	back.Answer = team.Answer{Ticket: ask.Ticket, Again: "not the one at all"}
	ask, code := r.asked(back)
	if code != team.Refused.Code {
		t.Fatalf("a wrong password: %q", code)
	}
	back.Answer = team.Answer{Ticket: ask.Ticket, Again: password}
	open := r.comeAs(back)
	if open.Welcome.Token != "" || open.Welcome.Name != "ana" {
		t.Errorf("%+v", open.Welcome)
	}
	if err := open.ask("EventsCounts", nil); err != nil {
		t.Error(err)
	}
	back.Answer, back.Locked = team.Answer{}, false
	again := r.comeAs(back) // the network went, and it is where it was
	if err := again.ask("EventsCounts", nil); err != nil {
		t.Error(err)
	}

	// Left alone, which a window that is closed does not get round.
	a, err := r.Server.book.Get("ana")
	if err != nil || len(a.Tokens) != 1 {
		t.Fatalf("%+v, %v", a, err)
	}
	p, err := r.presenceOf(a.Tokens[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.touched = time.Now().Add(-5 * time.Minute)
	p.mu.Unlock()
	select {
	case <-open.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("left alone, it stays connected")
	}
	if ask, _ = r.asked(back); ask.For != team.AsksAgain {
		t.Errorf("%+v", ask)
	}
	// Nor does the server that starts again know how long it was.
	r.Server.presences.keep(nil, time.Now())
	if ask, _ = r.asked(back); ask.For != team.AsksAgain {
		t.Errorf("%+v", ask)
	}
	if list := written(t, r.record, func(d Done) bool { return d.What == didOpen && d.Error == "" }); len(list) != 1 {
		t.Errorf("what is written: %+v", list)
	}
}

// What matters is asked for again once it has been a while, all that proves who they are.
func TestWhoTheyAreIsAskedAgainBeforeWhatMatters(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	root := r.come("root")
	add := func(name string) error {
		return root.ask("AccountAdd", []any{name, password, accounts.Rights{Role: reader}})
	}
	if err := add("ana"); err != nil {
		t.Fatalf("just after the password: %v", err)
	}
	// A second factor of her own, which nobody asks for.
	var ask team.Ask
	if err := root.ask("OwnFactor", nil, &ask); err != nil || ask.For != team.AsksFactor {
		t.Fatalf("%+v, %v", ask, err)
	}
	hers := &phone{t: t, secret: ask.Secret}
	var codes []string
	if err := root.ask("OwnFactorAdd", []any{ask.Secret, team.Answer{Code: "000000"}}, &codes); !errors.Is(err, team.WrongCode) {
		t.Errorf("a wrong code: %v", err)
	}
	if err := root.ask("OwnFactorAdd", []any{ask.Secret, team.Answer{Code: hers.says(), Name: "phone"}}, &codes); err != nil || len(codes) != 10 {
		t.Fatalf("%q, %v", codes, err)
	}
	later := func() {
		a, _ := r.Server.book.Get("root")
		p, err := r.presenceOf(a.Tokens[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		p.mu.Lock()
		p.proved = time.Now().Add(-sureFor)
		p.mu.Unlock()
	}
	later()
	err := add("bob")
	if a := team.AskOf(err); !errors.Is(err, team.SayAgain) || a == nil || a.For != team.AsksAgain || !slices.Equal(a.With, []string{accounts.ByCode}) {
		t.Fatalf("a while later: %v, %+v", err, a)
	}
	if err := root.ask("EventsCounts", nil); err != nil {
		t.Errorf("what does not matter as much: %v", err)
	}
	for _, wrong := range []team.Answer{{Again: "not it at all"}, {Again: password}, {Again: password, Code: "000000"}} {
		if err := root.ask("Prove", []any{wrong}); !errors.Is(err, team.Refused) && !errors.Is(err, team.WrongCode) {
			t.Errorf("%+v: %v", wrong, err)
		}
	}
	if err := add("bob"); !errors.Is(err, team.SayAgain) {
		t.Errorf("proved by nothing: %v", err)
	}
	if err := root.ask("Prove", []any{team.Answer{Again: password, Code: hers.says()}}); err != nil {
		t.Fatal(err)
	}
	if err := add("bob"); err != nil {
		t.Error(err)
	}
	if list := written(t, r.record, func(d Done) bool { return d.What == "account.add" }); len(list) != 2 {
		t.Errorf("what is written: %+v", list)
	}
}

// Where only the computers that are known come in, a password is worth nothing from another
// one, and nobody is told whether there is somebody of this name.
func TestOnlyTheComputersThatWereLetIn(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}, "ana": {Role: reader}})
	root := r.come("root")
	r.rule(func(is *accounts.Rules) { is.Known = true })
	r.come("root")
	for _, name := range []string{"ana", "nobody"} {
		if err := r.refused(r.at(name)); !errors.Is(err, team.NotKnown) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var invite team.Invite
	if err := root.ask("AccountInvite", []any{"ana"}, &invite); err != nil || invite.Code == "" {
		t.Fatalf("%+v, %v", invite, err)
	}
	ana := r.at("ana")
	ana.Invite = "abcd-abcd-abcd-abcd"
	if err := r.refused(ana); !errors.Is(err, team.BadInvite) {
		t.Errorf("a code that is none: %v", err)
	}
	ana.Invite, ana.Password = invite.Code, "not the one at all"
	if err := r.refused(ana); !errors.Is(err, team.Refused) {
		t.Errorf("her code, and not her password: %v", err)
	}
	ana.Password = password
	r.comeAs(ana)
	r.come("ana") // which is known now
	ana.Computer = newComputer(t)
	if err := r.refused(ana); !errors.Is(err, team.BadInvite) {
		t.Errorf("the same code from a third: %v", err)
	}
}

// A window that is locked shows nothing more before the server was told who is there, by the
// person whose window it is, and goes on where it was.
func TestAWindowLocksItself(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"ana": {Role: reader}})
	w := r.window("ana", nil)
	if minutes, err := w.Touched(); err != nil || minutes != 0 {
		t.Errorf("%d, %v", minutes, err)
	}
	if err := w.OwnPassword(password, chosen); err != nil {
		t.Fatal(err)
	}
	w.LockServer()
	if !w.Team().Locked {
		t.Error("it is not locked at once")
	}
	asked := func() *team.Ask { return team.AskOf(w.Team().Err) }
	eventually(t, "it is asked who is there", func() bool { return asked() != nil })
	if s := w.Team(); s.Connected || !s.Locked || !s.Blocked() || asked().For != team.AsksAgain {
		t.Errorf("%+v", s)
	}
	w.AnswerServer(team.Answer{Ticket: asked().Ticket, Again: password})
	eventually(t, "the wrong one is said", func() bool { return errors.Is(w.Team().Err, team.Refused) })
	if s := w.Team(); !s.Locked {
		t.Errorf("%+v", s)
	}
	w.AnswerServer(team.Answer{Ticket: asked().Ticket, Again: chosen})
	eventually(t, "it is open", func() bool { return w.Team().Connected })
	if s := w.Team(); s.Locked || s.Name != "ana" {
		t.Errorf("%+v", s)
	}
	if _, err := w.EventsCounts(); err != nil {
		t.Error(err)
	}
}
