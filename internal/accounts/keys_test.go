package accounts

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"SnmpLens/pkg/fido"
	"SnmpLens/pkg/fido/fidotest"
)

// A security key proves who somebody is by signing what it is asked, once, and a copy of it
// is found out.
func TestASecurityKeyProvesWhoSomebodyIs(t *testing.T) {
	b, _ := sealedBook(t, "root", "ana", "bob")
	hers := &fidotest.Key{}
	made := func(of *fidotest.Key) fido.Key {
		t.Helper()
		k, err := fido.Made(of.Make(fido.Request{}))
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	k := made(hers)
	written, err := b.AddKey("ana", k, "YubiKey")
	if err != nil || len(written) != recoveryCodes {
		t.Fatalf("%q, %v", written, err)
	}
	ana, err := b.Get("ana")
	if err != nil || !ana.Has(ByKey) || ana.Has(ByCode) || ana.Lacks(Rules{Second: OfAll}) || ana.Factors[0].Name != "YubiKey" || len(ana.Keys()) != 1 || !bytes.Equal(ana.Keys()[0], k.ID) {
		t.Fatalf("%+v, %v", ana, err)
	}
	if _, err := b.AddKey("bob", k, ""); !errors.Is(err, ErrSameKey) {
		t.Errorf("the same key for two people: %v", err)
	}
	if bob, _ := b.Get("bob"); len(bob.Factors)+bob.Recovery != 0 {
		t.Errorf("%+v", bob)
	}
	if codes, err := b.AddKey("ana", made(&fidotest.Key{}), "the other one"); err != nil || codes != nil {
		t.Errorf("a second one: %q, %v", codes, err)
	}

	copied := hers.Copy()
	signs := func(with *fidotest.Key, what string) fido.Answer {
		t.Helper()
		a, err := with.Sign(fido.Request{ClientData: []byte(what), Known: ana.Keys()})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	first := signs(hers, "one")
	if err := b.ProveKey("ana", []byte("two"), first); !errors.Is(err, ErrWrongKey) {
		t.Errorf("what it signed for something else: %v", err)
	}
	if err := b.ProveKey("bob", []byte("one"), first); !errors.Is(err, ErrWrongKey) {
		t.Errorf("hers, for bob: %v", err)
	}
	if err := b.ProveKey("ana", []byte("one"), first); err != nil {
		t.Errorf("what it was asked: %v", err)
	}
	if err := b.ProveKey("ana", []byte("one"), first); !errors.Is(err, ErrWrongKey) {
		t.Errorf("the same again: %v", err)
	}
	if err := b.ProveKey("ana", []byte("three"), signs(copied, "three")); !errors.Is(err, ErrWrongKey) {
		t.Errorf("a copy, which has signed no more than the original: %v", err)
	}
	if err := b.ProveKey("ana", []byte("four"), signs(hers, "four")); err != nil {
		t.Errorf("the original: %v", err)
	}
	// It is no code of an application, whose secrets may be lost while it stays.
	if err := ForgetSealed(b.db); err != nil {
		t.Fatal(err)
	}
	b.read = time.Time{}
	if ana, _ = b.Get("ana"); len(ana.Factors) != 2 || ana.Recovery != recoveryCodes {
		t.Errorf("%+v", ana)
	}
}
