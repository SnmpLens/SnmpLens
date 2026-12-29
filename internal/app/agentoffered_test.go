package app

import (
	"errors"
	"testing"
)

// The list is held to a size, and a proposal somebody has still to answer never leaves it.
func TestAProposalThatWaitsIsKept(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	w, l := WindowAnswers{a}, &Lifecycle{a: a}
	if _, err := w.Offer("mib_propose", "claude", "{}"); !errors.Is(err, ErrOffersOff) {
		t.Fatalf("before it is allowed: %v", err)
	}
	if err := l.AllowAgent(true); err != nil {
		t.Fatal(err)
	}
	if err := l.AllowProposals(true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Offer("mib_propose", "claude", "{}"); !errors.Is(err, errClassicOffers) {
		t.Fatalf("to the classic window: %v", err)
	}
	var from string
	l.TakeOffers(func(o Offered) error { from = o.Client; return nil })
	first, err := w.Offer("mib_propose", "claude\n code", "{}")
	if err != nil || from != "claude code" {
		t.Fatalf("%v, from %q", err, from)
	}
	for range maxOffersKept + 10 {
		id, err := w.Offer("mib_propose", "claude", "{}")
		if err != nil {
			t.Fatal(err)
		}
		l.OfferBecame(id, OfferDeclined, "")
	}
	l.OfferBecame(first, OfferDone, "as asked")
	list := w.Offers()
	if last := list[len(list)-1]; len(list) != maxOffersKept || last.ID != first || last.State != OfferDone {
		t.Errorf("%d kept, the oldest of them %+v", len(list), last)
	}
	for range maxOffersWaiting {
		if _, err := w.Offer("mib_propose", "claude", "{}"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Offer("mib_propose", "claude", "{}"); !errors.Is(err, errOffersFull) {
		t.Errorf("one more than can wait: %v", err)
	}
}
