package accounts

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// What a computer stays signed in by is worth nothing on another one, and nothing at all once
// another one has shown it.
func TestATokenIsOfOneComputer(t *testing.T) {
	b := book(t, "root", "alice")
	alice, err := b.Get("alice")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := b.SignIn(alice, laptop, true)
	if err != nil {
		t.Fatal(err)
	}
	if a, _, err := b.Resume(token, "another key"); !errors.Is(err, ErrCopied) || a.Name != "alice" {
		t.Errorf("shown by another: %+v, %v", a, err)
	}
	if _, _, err := b.Resume(token, laptop.Key); !errors.Is(err, ErrSignedOut) {
		t.Errorf("by hers, afterwards: %v", err)
	}
	// A computer that is forgotten is signed out, and is a stranger.
	if token, _, err = b.SignIn(alice, laptop, true); err != nil {
		t.Fatal(err)
	}
	if err := b.ForgetComputer("alice", laptop.Key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Resume(token, laptop.Key); !errors.Is(err, ErrSignedOut) {
		t.Errorf("by one that was forgotten: %v", err)
	}
	if a, err := b.Get("alice"); err != nil || a.Knows(laptop.Key) {
		t.Errorf("it is known still: %+v, %v", a.Computers, err)
	}
}

// Those of a person that were seen the longest ago leave room for the others.
func TestSoManyComputersAreRemembered(t *testing.T) {
	b := book(t, "root")
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	root, err := b.Get("root")
	if err != nil {
		t.Fatal(err)
	}
	key := func(i int) string { return time.Duration(i).String() }
	for i := range maxComputers + 2 {
		now = now.Add(time.Minute)
		if _, _, err := b.SignIn(root, Computer{Key: key(i)}, true); err != nil {
			t.Fatal(err)
		}
	}
	a, err := b.Get("root")
	if err != nil || len(a.Computers) != maxComputers || a.Knows(key(1)) || !a.Knows(key(2)) || a.Computers[0].Key != key(maxComputers+1) {
		t.Errorf("%d, %v", len(a.Computers), err)
	}
}

// tried is one wrong try, and why it was not looked at when it was not.
func tried(b *Book, name, key string) error {
	_, err := b.Try(name, key)
	return err
}

// Ten wrong ones in a row lock an account for whoever made them, twice as long each time, and
// for nobody else.
func TestWrongTriesLock(t *testing.T) {
	b := book(t, "root", "alice")
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	alice, err := b.Get("alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.SignIn(alice, laptop, true); err != nil {
		t.Fatal(err)
	}
	// A name nobody has is held to the same, or being locked would say that somebody has it.
	for _, name := range []string{"alice", "nobody"} {
		start := now
		for _, wait := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 16 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
			for i := range 10 {
				try, err := b.Try(name, "a stranger's")
				if err != nil {
					t.Fatalf("%s, before %v, try %d: %v", name, wait, i+1, err)
				}
				if try.Locks != (i == 9) {
					t.Errorf("%s, try %d: locks %v", name, i+1, try.Locks)
				}
			}
			var locked *LockedError
			if now = now.Add(wait - time.Second); !errors.As(tried(b, name, ""), &locked) || !locked.Until.Equal(now.Add(time.Second)) {
				t.Errorf("%s, before the end of %v: %+v", name, wait, locked)
			}
			now = now.Add(time.Second)
		}
		// A hundred in a row are for somebody to look at.
		for range 10 {
			if err := tried(b, name, ""); err != nil {
				t.Fatal(err)
			}
		}
		now = now.Add(1000 * time.Hour)
		var locked *LockedError
		if !errors.As(tried(b, name, ""), &locked) || !locked.Until.IsZero() {
			t.Errorf("%s, after a hundred: %+v", name, locked)
		}
		now = start
	}
	now = now.Add(2000 * time.Hour)
	// Where she comes from, nothing of it is held against her.
	try, err := b.Try("alice", laptop.Key)
	if err != nil {
		t.Fatalf("alice is kept out by strangers: %v", err)
	}
	if err := try.Undone(); err != nil {
		t.Fatal(err)
	}
	if alice, err = b.Get("alice"); err != nil {
		t.Fatal(err)
	}
	if err := b.Proved(alice, laptop.Key); err != nil {
		t.Fatal(err)
	}
	if tried(b, "alice", "") == nil {
		t.Error("alice coming in has the others begin again")
	}
	rules, err := b.Rules()
	if err != nil {
		t.Fatal(err)
	}
	if alice, err = b.Get("alice"); err != nil || len(alice.Locked(rules, now)) != 1 || !alice.Locks[0].Until(rules).IsZero() {
		t.Errorf("she is not said to be locked: %+v, %v", alice.Locks, err)
	}
	if err := b.Unlock("alice"); err != nil {
		t.Fatal(err)
	}
	if err := tried(b, "alice", ""); err != nil {
		t.Errorf("opened: %v", err)
	}
}

// Coming in for good forgets what was got wrong there, and a hundred at once are a hundred.
func TestTriesAreCountedBeforeTheyAreLookedAt(t *testing.T) {
	b := book(t, "root")
	var all sync.WaitGroup
	var mu sync.Mutex
	heard := []*Try{}
	for range 40 {
		all.Go(func() {
			if try, err := b.Try("root", ""); err == nil {
				mu.Lock()
				defer mu.Unlock()
				heard = append(heard, try)
			} else if !errors.Is(err, ErrLocked) {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if len(heard) != FirstRules.Tries {
		t.Fatalf("%d are heard at once", len(heard))
	}
	// One of them was the right one.
	if err := heard[3].Undone(); err != nil {
		t.Fatal(err)
	}
	root, err := b.Get("root")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Proved(root, laptop.Key); err != nil {
		t.Fatal(err)
	}
	if root, err = b.Get("root"); err != nil || len(root.Locks) != 0 {
		t.Errorf("%+v, %v", root.Locks, err)
	}
}

// The rules are held to bounds, one change at a time, and those of now are what counts.
func TestTheRulesOfComingIn(t *testing.T) {
	b := book(t, "root")
	if r, err := b.Rules(); err != nil || r != FirstRules {
		t.Errorf("a new server's: %+v, %v", r, err)
	}
	set := func(change func(*Rules)) error {
		return b.SetRules(func(r Rules) (Rules, error) { change(&r); return r, nil })
	}
	for _, bad := range []func(*Rules){
		func(r *Rules) { r.Length = MinPassword - 1 }, func(r *Rules) { r.Tries = 0 }, func(r *Rules) { r.Tries = mostFailed + 1 },
		func(r *Rules) { r.LockMinutes = -1 }, func(r *Rules) { r.StayDays = 0 }, func(r *Rules) { r.Second = "some" }, func(r *Rules) { r.Expires = 1 },
	} {
		if set(bad) == nil {
			t.Error("a rule that cannot be is one")
		}
	}
	root, err := b.Get("root")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.SignIn(root, laptop, true); err != nil {
		t.Fatal(err)
	}
	if err := set(func(r *Rules) { r.StayDays, r.Tries, r.LockMinutes = 2, 3, 0 }); err != nil {
		t.Fatal(err)
	}
	if root, err = b.Get("root"); err != nil || !root.Tokens[0].Until.Equal(root.Tokens[0].Made.Add(48*time.Hour)) {
		t.Errorf("a computer stays signed in as before: %+v, %v", root.Tokens, err)
	}
	for range 3 {
		if err := tried(b, "root", ""); err != nil {
			t.Fatal(err)
		}
	}
	var locked *LockedError
	if !errors.As(tried(b, "root", ""), &locked) || !locked.Until.IsZero() {
		t.Errorf("until somebody opens it: %+v", locked)
	}
	// What cannot be read is no less than at first.
	if err := b.db.ItsValues().Set(rulesName, `{"tries":0}`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(fresh)
	if r, err := b.Rules(); err != nil || r != FirstRules {
		t.Errorf("rules that cannot be: %+v, %v", r, err)
	}
}
