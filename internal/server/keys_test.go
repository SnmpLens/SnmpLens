package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/fido"
	"SnmpLens/pkg/fido/fidotest"
)

// touches is what a window has a key do with what it was asked.
func touches(t *testing.T, k *fidotest.Key, ask team.Ask, shown []byte) *fido.Answer {
	t.Helper()
	if len(ask.Question) != 32 || len(shown) == 0 {
		t.Fatalf("there is nothing to sign: %+v", ask)
	}
	if ask.For == team.AsksFactor {
		a := k.Make(fido.Request{ClientData: fido.ClientData(fido.Making, ask.Question, shown), Known: ask.Keys, User: ask.User})
		return &a
	}
	a, err := k.Sign(fido.Request{ClientData: fido.ClientData(fido.Signing, ask.Question, shown), Known: ask.Keys})
	if err != nil {
		t.Fatal(err)
	}
	return &a
}

// Somebody the rules ask for a second factor adds a security key on the way in, and touches
// it from then on. What it signs is good once, on the connection it was asked on.
func TestASecurityKeyIsAddedOnTheWayInAndAskedFor(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}, "ana": {Role: reader}})
	r.rule(func(is *accounts.Rules) { is.Second = accounts.OfAll })
	hers := &fidotest.Key{}
	ana := r.at("ana")
	ask, _ := r.asked(ana)
	if ask.For != team.AsksFactor || len(ask.User) == 0 || strings.Contains(string(ask.User), "ana") || !bytes.Equal(ask.Shown, r.shown.kept.Certificate[0]) {
		t.Fatalf("%+v", ask)
	}
	ana.Password = ""
	code := ""
	ana.Answer = team.Answer{Ticket: ask.Ticket, Key: &fido.Answer{Data: []byte("nothing of the kind")}}
	if ask, code = r.asked(ana); code != team.WrongKey.Code || ask.For != team.AsksFactor {
		t.Fatalf("what no key made: %q, %+v", code, ask)
	}
	made := touches(t, hers, *ask, ask.Shown)
	ana.Answer = team.Answer{Ticket: ask.Ticket, Key: made, Name: "her key"}
	if ask, code = r.asked(ana); code != team.OneMore.Code || ask.For != team.AsksKept || len(ask.Codes) != 10 {
		t.Fatalf("%q, %+v", code, ask)
	}
	ana.Answer = team.Answer{Ticket: ask.Ticket}
	r.comeAs(ana)

	// Somebody else brings the same one.
	root := r.at("root")
	ask, _ = r.asked(root)
	root.Password, root.Answer = "", team.Answer{Ticket: ask.Ticket, Key: made}
	if ask, code = r.asked(root); code != team.SameKey.Code || ask.For != team.AsksFactor {
		t.Errorf("her key, for root: %q, %+v", code, ask)
	}

	ana = r.at("ana")
	ask, _ = r.asked(ana)
	if ask.For != team.AsksCode || !slices.Equal(ask.With, []string{accounts.ByKey}) || len(ask.Keys) != 1 || ask.User != nil {
		t.Fatalf("%+v", ask)
	}
	ana.Password = ""
	// Somebody who stands between shows their own certificate, which is what the window has
	// signed.
	ana.Answer = team.Answer{Ticket: ask.Ticket, Key: touches(t, hers, *ask, []byte("another certificate"))}
	before := ask.Question
	if ask, code = r.asked(ana); code != team.WrongKey.Code || bytes.Equal(ask.Question, before) {
		t.Fatalf("signed for another server: %q, %+v", code, ask)
	}
	signed := touches(t, hers, *ask, ask.Shown)
	ana.Answer = team.Answer{Ticket: ask.Ticket, Key: signed}
	r.comeAs(ana)

	ana = r.at("ana")
	ask, _ = r.asked(ana)
	ana.Password, ana.Answer = "", team.Answer{Ticket: ask.Ticket, Key: signed}
	if _, code = r.asked(ana); code != team.WrongKey.Code {
		t.Errorf("what it signed the last time: %q", code)
	}
	if list := written(t, r.record, func(d Done) bool { return d.What == didAddFactor && d.Who == "ana" && d.About == "her key" }); len(list) != 1 {
		t.Errorf("what is written: %+v", list)
	}
}

// A key that proves nothing counts for a try, as a wrong password does.
func TestWrongKeysLockAnAccount(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	hers := &fidotest.Key{}
	k, err := fido.Made(hers.Make(fido.Request{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Server.book.AddKey("root", k, ""); err != nil {
		t.Fatal(err)
	}
	r.rule(func(is *accounts.Rules) { is.Tries = 3 })
	for i := range 3 {
		root := r.at("root")
		ask, _ := r.asked(root)
		root.Password, root.Answer = "", team.Answer{Ticket: ask.Ticket, Key: touches(t, hers, *ask, []byte("another"))}
		if _, code := r.asked(root); code != team.WrongKey.Code {
			t.Fatalf("key %d: %q", i+1, code)
		}
	}
	if err := r.refused(r.at("root")); !errors.Is(err, team.Locked) {
		t.Errorf("after three: %v", err)
	}
}

// In a window that is open a key is added, and touched again before what matters: each time
// for a question of its own.
func TestASecurityKeyIsAskedAgainBeforeWhatMatters(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	root := r.come("root")
	shown := root.Welcome.Shown
	hers := &fidotest.Key{}
	var ask team.Ask
	if err := root.ask("OwnFactor", nil, &ask); err != nil || ask.For != team.AsksFactor || ask.Secret == "" {
		t.Fatalf("%+v, %v", ask, err)
	}
	var codes []string
	if err := root.ask("OwnFactorAdd", []any{ask.Secret, team.Answer{Key: touches(t, hers, ask, shown), Name: "key"}}, &codes); err != nil || len(codes) != 10 {
		t.Fatalf("%q, %v", codes, err)
	}
	if err := root.ask("OwnFactor", nil, &ask); err != nil || len(ask.Keys) != 1 {
		t.Errorf("the next one is not told which there is already: %+v, %v", ask, err)
	}
	a, _ := r.Server.book.Get("root")
	p, err := r.presenceOf(a.Tokens[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.proved = time.Now().Add(-sureFor)
	p.mu.Unlock()
	add := func() error {
		return root.ask("AccountAdd", []any{"ana", password, accounts.Rights{Role: reader}})
	}
	again := team.AskOf(add())
	if again == nil || again.For != team.AsksAgain || !slices.Equal(again.With, []string{accounts.ByKey}) || !bytes.Equal(again.Shown, shown) {
		t.Fatalf("%+v", again)
	}
	good := touches(t, hers, *again, shown)
	err = root.ask("Prove", []any{team.Answer{Again: "not it at all", Key: good}})
	next := team.AskOf(err)
	if !errors.Is(err, team.Refused) || next == nil || bytes.Equal(next.Question, again.Question) {
		t.Fatalf("%v, %+v", err, next)
	}
	// The question it was for is gone with the answer.
	err = root.ask("Prove", []any{team.Answer{Again: password, Key: good}})
	if next = team.AskOf(err); !errors.Is(err, team.WrongKey) || next == nil {
		t.Fatalf("%v, %+v", err, next)
	}
	if err := add(); !errors.Is(err, team.SayAgain) {
		t.Errorf("proved by nothing: %v", err)
	} else {
		next = team.AskOf(err)
	}
	if err := root.ask("Prove", []any{team.Answer{Again: password, Key: touches(t, hers, *next, shown)}}); err != nil {
		t.Fatal(err)
	}
	if err := add(); err != nil {
		t.Error(err)
	}
}

// The longest that a key may answer goes through the door, whose first words are bounded.
func TestTheLongestAnswerOfAKeyComesIn(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	id := bytes.Repeat([]byte{0xff}, 1023)
	for name, a := range map[string]fido.Answer{
		"one that signs":   {ID: id, Data: make([]byte, 37), Signature: make([]byte, 512)},
		"one that is made": {Data: make([]byte, 37+18+1023+600)},
	} {
		root := r.at("root")
		root.Password, root.Answer = "", team.Answer{Ticket: strings.Repeat("A", 26), Again: strings.Repeat("é", 128), Name: strings.Repeat("é", 64), Key: &a}
		if err := r.refused(root); !errors.Is(err, team.TooLate) {
			raw, _ := json.Marshal(root.Answer)
			t.Errorf("%s, of %d bytes: %v", name, len(raw), err)
		}
	}
}
