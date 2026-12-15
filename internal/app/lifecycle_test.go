package app

import (
	"errors"
	"testing"
)

// One window per account, whichever kind: the second is told, and the first
// closing lets the next one in.
func TestASecondWindowIsRefusedUntilTheFirstCloses(t *testing.T) {
	dir := t.TempDir()
	first := &Lifecycle{a: &App{configDir: dir}}
	second := &Lifecycle{a: &App{configDir: dir}}

	release, err := first.Claim()
	if err != nil {
		t.Fatalf("the first window could not claim: %v", err)
	}
	if _, err := second.Claim(); !errors.Is(err, ErrOtherWindow) {
		t.Fatalf("a second window claimed with the first open: %v", err)
	}
	release()
	again, err := second.Claim()
	if err != nil {
		t.Fatalf("the first window closed and the next could not claim: %v", err)
	}
	again()
}
