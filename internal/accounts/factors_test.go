package accounts

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/secrets"
)

// The codes are those every application says: RFC 6238, appendix B, of which the last six
// digits are shown.
func TestCodesAreThoseOfTheStandard(t *testing.T) {
	secret := []byte("12345678901234567890")
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got := codeAt(secret, at/30); got != want {
			t.Errorf("at %d it is %s, and not %s", at, got, want)
		}
	}
	address, err := url.Parse(CodeAddress("ABCD", "Site de Paris", "ana"))
	if err != nil || address.Path != "/SnmpLens Site de Paris:ana" || address.Query().Get("issuer") != "SnmpLens Site de Paris" || address.Query().Get("secret") != "ABCD" ||
		strings.Contains(address.RawQuery, "+") {
		t.Errorf("an application reads %+v, %v", address, err)
	}
}

// sealedBook is a book of a server, which keeps what the codes are worked out by, at a time a
// test says.
func sealedBook(t *testing.T, names ...string) (*Book, *time.Time) {
	t.Helper()
	b := book(t, names...)
	store, err := secrets.OpenIn(b.db, secrets.NewKey(), "a test")
	if err != nil {
		t.Fatal(err)
	}
	b.KeepsIn(store)
	now := time.Date(2026, 12, 26, 9, 0, 5, 0, time.UTC)
	b.now = func() time.Time { return now }
	return b, &now
}

func says(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	raw, err := base32Plain.DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	return codeAt(raw, at.Unix()/30)
}

func TestACodeIsGoodOnceAndNow(t *testing.T) {
	b, now := sealedBook(t, "root", "ana", "bob")
	secret := NewCodeSecret()
	if _, err := b.AddCode("ana", secret, "000000", "phone"); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("added without saying a code: %v", err)
	}
	written, err := b.AddCode("ana", secret, says(t, secret, *now), "her phone")
	if err != nil || len(written) != recoveryCodes {
		t.Fatalf("%q, %v", written, err)
	}
	ana, err := b.Get("ana")
	if err != nil || len(ana.Factors) != 1 || ana.Factors[0].Name != "her phone" || !ana.Has(ByCode) || ana.Recovery != recoveryCodes {
		t.Fatalf("%+v, %v", ana, err)
	}
	proves := func(code string) error { _, err := b.ProveCode("ana", code); return err }
	if err := proves(says(t, secret, *now)); !errors.Is(err, ErrWrongCode) {
		t.Errorf("the one it was added by is taken again: %v", err)
	}
	*now = now.Add(time.Minute)
	for _, wrong := range []string{"", "12345", "abcdef", says(t, secret, now.Add(-time.Minute)), says(t, secret, now.Add(time.Minute)), says(t, NewCodeSecret(), *now)} {
		if err := proves(wrong); !errors.Is(err, ErrWrongCode) {
			t.Errorf("%q: %v", wrong, err)
		}
	}
	if err := proves(says(t, secret, *now)[:3] + " " + says(t, secret, *now)[3:]); err != nil {
		t.Errorf("the one of now: %v", err)
	}
	if err := proves(says(t, secret, *now)); !errors.Is(err, ErrWrongCode) {
		t.Errorf("a second time: %v", err)
	}
	// The next one, by a clock that is ahead, and then none of before.
	if err := proves(says(t, secret, now.Add(30*time.Second))); err != nil {
		t.Errorf("half a minute ahead: %v", err)
	}
	if err := proves(says(t, secret, *now)); !errors.Is(err, ErrWrongCode) {
		t.Errorf("one of before: %v", err)
	}
	if _, err := b.ProveCode("bob", says(t, secret, now.Add(time.Minute))); !errors.Is(err, ErrWrongCode) {
		t.Errorf("hers lets bob in: %v", err)
	}

	// What she wrote down, each once, however it is typed.
	if spent, err := b.ProveCode("ana", " "+strings.ToUpper(strings.ReplaceAll(written[3], "-", " "))); err != nil || !spent {
		t.Errorf("one she wrote down: %v, %v", spent, err)
	}
	if err := proves(written[3]); !errors.Is(err, ErrWrongCode) {
		t.Errorf("the same again: %v", err)
	}
	if ana, _ = b.Get("ana"); ana.Recovery != recoveryCodes-1 {
		t.Errorf("%d are left", ana.Recovery)
	}
	others, err := b.NewRecovery("ana")
	if err != nil || len(others) != recoveryCodes || slices.Contains(others, written[4]) {
		t.Fatalf("%q, %v", others, err)
	}
	if err := proves(written[4]); !errors.Is(err, ErrWrongCode) {
		t.Errorf("one of before the others were made: %v", err)
	}
	if err := proves(others[4]); err != nil {
		t.Errorf("one of the others: %v", err)
	}
	if _, err := b.NewRecovery("bob"); !errors.Is(err, ErrNoFactor) {
		t.Errorf("codes for somebody who has no factor: %v", err)
	}
}

// secretsKept is how many secrets there are.
func secretsKept(t *testing.T, b *Book) int {
	t.Helper()
	n, err := secrets.Sealed(b.db)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAFactorIsTakenAway(t *testing.T) {
	b, now := sealedBook(t, "root", "ana")
	add := func(called string) string {
		t.Helper()
		secret := NewCodeSecret()
		if _, err := b.AddCode("ana", secret, says(t, secret, *now), called); err != nil {
			t.Fatal(err)
		}
		return secret
	}
	add("phone")
	tablet := add("tablet")
	ana, _ := b.Get("ana")
	if err := b.RemoveFactor("root", ana.Factors[0].ID); !errors.Is(err, ErrNoFactor) {
		t.Errorf("hers is taken away as root's: %v", err)
	}
	phone := slices.IndexFunc(ana.Factors, func(f Factor) bool { return f.Name == "phone" })
	if err := b.RemoveFactor("ana", ana.Factors[phone].ID); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	if _, err := b.ProveCode("ana", says(t, tablet, *now)); err != nil {
		t.Errorf("the other: %v", err)
	}
	if ana, _ = b.Get("ana"); len(ana.Factors) != 1 || ana.Recovery != recoveryCodes || secretsKept(t, b) != 1 {
		t.Errorf("%+v, %d secrets", ana, secretsKept(t, b))
	}
	// Not the last one while the rules ask for one.
	if err := b.SetRules(func(r Rules) (Rules, error) { r.Second = OfAll; return r, nil }); err != nil {
		t.Fatal(err)
	}
	if err := b.RemoveFactor("ana", ana.Factors[0].ID); !errors.Is(err, ErrNeeded) {
		t.Errorf("the last one: %v", err)
	}
	// By an administrator, whatever they ask for: she lost them.
	if _, _, err := b.SignIn(ana, laptop, true); err != nil {
		t.Fatal(err)
	}
	if err := b.RemoveFactors("ana"); err != nil {
		t.Fatal(err)
	}
	if ana, _ = b.Get("ana"); len(ana.Factors)+ana.Recovery+len(ana.Tokens) != 0 || !ana.Lacks(Rules{Second: OfAll}) || secretsKept(t, b) != 0 {
		t.Errorf("%+v, %d secrets", ana, secretsKept(t, b))
	}
	// And those nothing opens any more.
	add("another")
	if err := ForgetSealed(b.db); err != nil {
		t.Fatal(err)
	}
	b.read = time.Time{}
	if ana, _ = b.Get("ana"); len(ana.Factors)+ana.Recovery != 0 || secretsKept(t, b) != 0 {
		t.Errorf("%+v", ana)
	}
}

// Asking for a second factor signs out whoever has none, and nobody else.
func TestAskingForASecondFactorSignsOutWhoeverHasNone(t *testing.T) {
	b, now := sealedBook(t, "root", "boss", "ana")
	if err := b.SetRights("boss", Rights{Role: Admin}); err != nil {
		t.Fatal(err)
	}
	secret := NewCodeSecret()
	if _, err := b.AddCode("root", secret, says(t, secret, *now), ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"root", "boss", "ana"} {
		a, _ := b.Get(name)
		if _, _, err := b.SignIn(a, laptop, true); err != nil {
			t.Fatal(err)
		}
	}
	// In this order: once everybody is asked, only root stays.
	for _, c := range []struct {
		of   Who
		stay string
	}{{OfAdmins, "root ana"}, {OfAll, "root"}} {
		if err := b.SetRules(func(r Rules) (Rules, error) { r.Second = c.of; return r, nil }); err != nil {
			t.Fatal(err)
		}
		var still []string
		for _, name := range []string{"root", "boss", "ana"} {
			if a, _ := b.Get(name); len(a.Tokens) > 0 {
				still = append(still, name)
			}
		}
		if got := strings.Join(still, " "); got != c.stay {
			t.Errorf("asked of %q, %q stay signed in and not %q", c.of, got, c.stay)
		}
	}
}

// On a server that lets in only the computers it knows, one more comes with a code.
func TestAComputerIsLetInByACode(t *testing.T) {
	b, now := sealedBook(t, "root", "ana")
	ana, _ := b.Get("ana")
	if _, _, err := b.SignIn(ana, laptop, true); err != nil {
		t.Fatal(err)
	}
	if err := b.LetsIn("ana", "another", ""); err != nil {
		t.Errorf("on a server that knows no computer: %v", err)
	}
	if err := b.SetRules(func(r Rules) (Rules, error) { r.Known = true; return r, nil }); err != nil {
		t.Fatal(err)
	}
	if err := b.LetsIn("ana", laptop.Key, ""); err != nil {
		t.Errorf("one she came from: %v", err)
	}
	for _, who := range []string{"ana", "nobody", "root"} {
		if err := b.LetsIn(who, "another", ""); !errors.Is(err, ErrNotKnown) {
			t.Errorf("%s, from another: %v", who, err)
		}
		if err := b.LetsIn(who, "another", "abcd-abcd-abcd-abcd"); !errors.Is(err, ErrBadInvite) {
			t.Errorf("%s, with a code that is none: %v", who, err)
		}
	}
	if err := b.LetsIn("ana", "", ""); !errors.Is(err, ErrNotKnown) {
		t.Errorf("one without a key: %v", err)
	}
	other := Computer{Name: "her tablet", Key: "another"}
	if _, _, err := b.SignIn(ana, other, true); !errors.Is(err, ErrNotKnown) {
		t.Errorf("signed in all the same: %v", err)
	}
	code, until, err := b.Invite("ana")
	if err != nil || !until.Equal(now.Add(inviteLasts).Truncate(time.Millisecond)) {
		t.Fatalf("%v, %v", until, err)
	}
	if err := b.LetsIn("root", "another", code); !errors.Is(err, ErrBadInvite) {
		t.Errorf("made for her, it lets root in: %v", err)
	}
	if err := b.LetsIn("ana", "another", strings.ToUpper(code)); err != nil {
		t.Errorf("her code: %v", err)
	}
	if _, _, err := b.SignInBy(code, ana, other, true); err != nil {
		t.Fatal(err)
	}
	if err := b.LetsIn("ana", "another", ""); err != nil {
		t.Errorf("now that it is known: %v", err)
	}
	if _, _, err := b.SignInBy(code, ana, Computer{Key: "a third"}, true); !errors.Is(err, ErrBadInvite) {
		t.Errorf("the same code for a third: %v", err)
	}
	if code, _, err = b.Invite("ana"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(inviteLasts)
	if err := b.LetsIn("ana", "a third", code); !errors.Is(err, ErrBadInvite) {
		t.Errorf("a week later: %v", err)
	}
	for range maxInvites + 3 {
		if _, _, err := b.Invite("ana"); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM account_invites`).Scan(&n); err != nil || n != maxInvites {
		t.Errorf("%d codes, %v", n, err)
	}
	if _, _, err := b.Invite("nobody"); !errors.Is(err, ErrNobody) {
		t.Errorf("for nobody: %v", err)
	}
}
