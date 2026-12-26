package accounts

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWhatAPasswordIsHeldTo(t *testing.T) {
	weak := func(password string) string {
		var w *WeakError
		if err := FirstRules.CheckPassword(password, "margaret"); err != nil && !errors.As(err, &w) {
			t.Fatal(err)
		} else if err == nil {
			return ""
		}
		return w.Code
	}
	for password, want := range map[string]string{
		"":                         TooShort,
		"xK9#mQ2$vL7!pR":           TooShort,
		"xK9#mQ2$vL7!pR4":          "",
		strings.Repeat("é", 129):   TooLong,
		"correct horse battery":    "",
		"le chat dort sur le toit": "",
		"tempête sur la côte":      "",
		"我的密码是一个很长的句子没有人会猜到它": "",
		"aaaaaaaaaaaaaaaaaaaa":          TooEasy,
		"12345678901234567890":          TooEasy,
		"qwertyuiopasdfghjkl":           TooEasy,
		"azertyuiopqsdfghjklm":          TooEasy,
		"1q2w3e4r5t6y7u8i":              TooEasy,
		"Password2024Password2024":      TooEasy,
		"P@ssw0rd!P@ssw0rd!":            TooEasy,
		"Sunshine123456!":               TooEasy,
		"Summer2024!!!!!":               TooEasy,
		"Bonjour123456789":              TooEasy,
		"motdepassemotdepasse":          TooEasy,
		"Margaret.margaret.1":           TooEasy,
		"snmplens-margaret-SnmpLens-42": TooEasy,
	} {
		if got := weak(password); got != want {
			t.Errorf("%q: %q, and not %q", password, got, want)
		}
	}
	// Whose it is counts for nothing in it, and only theirs.
	if err := FirstRules.CheckPassword("wasabules has a red bike", "wasabules"); err != nil {
		t.Error(err)
	}
	short := FirstRules
	short.Length = 24
	var w *WeakError
	if err := short.CheckPassword("correct horse battery", ""); !errors.As(err, &w) || w.Least != 24 {
		t.Errorf("shorter than an administrator allows: %v", err)
	}
}

// The same signs typed on another system are the same password.
func TestAnAccentIsOneHoweverItIsTyped(t *testing.T) {
	if !is("tempe\u0302te sur la co\u0302te", keep("tempête sur la côte")) {
		t.Error("typed on a Mac, it is another one")
	}
}

// A password somebody else chose is changed on coming in, and none of the last ones is taken
// again.
func TestAPasswordIsTheirs(t *testing.T) {
	b := book(t, "root")
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	given := RandomPassword()
	if err := b.Give("alice", given, Rights{Role: Reader}); err != nil {
		t.Fatal(err)
	}
	rules := FirstRules
	due := func(password string) string {
		t.Helper()
		a, err := b.Enter("alice", password)
		if err != nil {
			t.Fatal(err)
		}
		return a.Due(password, rules, now)
	}
	if why := due(given); why != DueGiven {
		t.Errorf("one she was given is %q", why)
	}
	chosen := []string{given}
	for _, p := range []string{"le chat dort sur le toit", "mon vélo est vert et rouge", "la pluie tombe depuis lundi", "un train passe à huit heures", "trois oiseaux sur un fil"} {
		alice, err := b.Enter("alice", chosen[len(chosen)-1])
		if err != nil {
			t.Fatal(err)
		}
		for _, was := range chosen[max(0, len(chosen)-passwordsKept):] {
			var w *WeakError
			if _, err := b.ChangePassword(alice, was); !errors.As(err, &w) || w.Code != WasUsed {
				t.Errorf("%q again: %v", was, err)
			}
		}
		now = now.Add(time.Minute)
		if alice, err = b.ChangePassword(alice, p); err != nil || alice.Given {
			t.Fatalf("%+v, %v", alice, err)
		}
		if why := due(p); why != "" {
			t.Errorf("one she chose is %q", why)
		}
		chosen = append(chosen, p)
	}
	last := chosen[len(chosen)-1]
	alice, err := b.Enter("alice", last)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ChangePassword(alice, given); err != nil {
		t.Errorf("one of long ago: %v", err)
	}
	// Changed by somebody else, it is to be changed again.
	if err := b.GivePassword("alice", last); err != nil {
		t.Fatal(err)
	}
	if why := due(last); why != DueGiven {
		t.Errorf("given another, it is %q", why)
	}
	if err := b.SetPassword("alice", last); err != nil {
		t.Fatal(err)
	}
	// It is good for ever, unless an administrator says otherwise, and then for whom.
	now = now.Add(366 * 24 * time.Hour)
	for of, want := range map[Who]string{OfNobody: "", OfAdmins: "", OfAll: DueOld} {
		if rules.Of = of; due(last) != want {
			t.Errorf("a year later, for %q: %q", of, due(last))
		}
	}
	rules = FirstRules
	if rules.Length = 40; due(last) != DueWeak {
		t.Errorf("shorter than the rules now say: %q", due(last))
	}
}
