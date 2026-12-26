package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const good = "correct horse battery"

func book(t *testing.T, names ...string) *Book {
	t.Helper()
	b := Open(t.TempDir())
	for i, name := range names {
		role := Operator
		if i == 0 {
			role = Admin
		}
		if err := b.Add(name, good, Rights{Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func TestAnAccountLetsInWithItsPasswordAlone(t *testing.T) {
	b := Open(t.TempDir())
	if empty, err := b.Empty(); !empty || err != nil {
		t.Fatalf("a new server: %v %v", empty, err)
	}
	if err := b.Add("Alice", good, Rights{Role: Operator}); err != nil {
		t.Fatal(err)
	}
	if a, err := b.Enter("ALICE", good); a.Name != "alice" || a.Role != Operator || err != nil {
		t.Errorf("alice: %v %v", a, err)
	}
	for _, c := range [][2]string{{"alice", "correct horse"}, {"bob", good}, {"", ""}, {"alice", strings.Repeat("x", 1<<20)}} {
		if a, err := b.Enter(c[0], c[1]); a.Name != "" || !errors.Is(err, ErrRefused) {
			t.Errorf("%q: %v %v", c[0], a, err)
		}
	}
	raw, err := os.ReadFile(b.path)
	if err != nil || strings.Contains(string(raw), "horse") {
		t.Errorf("the file holds the password, or cannot be read: %v", err)
	}
	for _, bad := range []error{b.Add("al ice", good, Rights{Role: Reader}), b.Add("bob", good, Rights{Role: "root"}), b.Add("bob", "short", Rights{Role: Reader}), b.Add("alice", good, Rights{Role: Reader}),
		b.SetPassword("bob", good), b.SetPassword("alice", "short"), b.SetRights("alice", Rights{Role: "root"})} {
		if bad == nil {
			t.Error("an account that cannot be was made")
		}
	}
}

func TestARoleCoversThoseBelowIt(t *testing.T) {
	if !Admin.Covers(Operator) || !Operator.Covers(Reader) || Reader.Covers(Operator) || Role("").Covers(Reader) || Role("root").Covers(Reader) {
		t.Error("the roles are not in order")
	}
}

// A computer comes back with its token and no password, for as long as it is
// used, and no longer than somebody lets it.
func TestAComputerStaysSignedIn(t *testing.T) {
	b := book(t, "root", "alice")
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	alice, err := b.Get("alice")
	if err != nil {
		t.Fatal(err)
	}
	kept, k, err := b.SignIn(alice, "her laptop", true)
	if err != nil {
		t.Fatal(err)
	}
	brief, _, err := b.SignIn(alice, "", false)
	if err != nil {
		t.Fatal(err)
	}
	// The secret may hold an underscore of its own.
	if raw, _ := os.ReadFile(b.path); strings.Contains(string(raw), strings.SplitN(kept, "_", 3)[2]) {
		t.Error("the file holds the token")
	}
	now = now.Add(13 * time.Hour)
	if a, _, err := b.Resume(kept); a.Name != "alice" || err != nil {
		t.Errorf("the one kept: %v %v", a, err)
	}
	if _, _, err := b.Resume(brief); !errors.Is(err, ErrSignedOut) {
		t.Errorf("the window's, the day after: %v", err)
	}
	// Used every week, it goes on.
	for range 8 {
		now = now.Add(7 * 24 * time.Hour)
		if err := b.Renew("alice", k.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := b.Resume(kept); err != nil {
		t.Errorf("after two months of use: %v", err)
	}
	for _, bad := range []string{"", "snmplens", "snmplens_" + k.ID + "_", "snmplens_" + k.ID + "_AAAA", kept + "x", strings.Replace(kept, k.ID, "000000000000", 1)} {
		if _, _, err := b.Resume(bad); !errors.Is(err, ErrSignedOut) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := b.SignOut("alice", k.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Resume(kept); !errors.Is(err, ErrSignedOut) {
		t.Errorf("taken back: %v", err)
	}
	if err := b.Renew("alice", k.ID); !errors.Is(err, ErrSignedOut) {
		t.Errorf("one taken back is renewed: %v", err)
	}
}

// What changes for an account is known to the connections it has.
func TestAChangeOfRightsIsSeen(t *testing.T) {
	b := book(t, "root", "alice")
	var alice Account
	for _, c := range []struct {
		what   string
		change func() error
		same   bool
		holds  bool
	}{
		{"nothing", func() error { return nil }, true, true},
		{"another computer", func() error { _, _, err := b.SignIn(alice, "", true); return err }, true, true},
		{"the right to write", func() error { return b.SetRights("alice", Rights{Role: Operator, Writes: true}) }, false, true},
		{"a role", func() error { return b.SetRights("alice", Rights{Role: Reader}) }, false, true},
		{"a group", func() error { return b.SetRights("alice", Rights{Role: Reader, Groups: []string{"g-1"}}) }, false, true},
		{"switched off", func() error { return b.SetRights("alice", Rights{Role: Reader, Disabled: true}) }, false, false},
		{"a password", func() error {
			if err := b.SetRights("alice", Rights{Role: Reader}); err != nil {
				return err
			}
			return b.SetPassword("alice", good+"!")
		}, false, false},
	} {
		if err := b.SetRights("alice", Rights{Role: Operator}); err != nil {
			t.Fatal(err)
		}
		if alice, _ = b.Get("alice"); alice.Name == "" {
			t.Fatal("alice is gone")
		}
		_, tok, err := b.SignIn(alice, "", true)
		if err != nil {
			t.Fatal(err)
		}
		was, err := b.Get("alice")
		if err != nil {
			t.Fatal(err)
		}
		if err := c.change(); err != nil {
			t.Fatal(err)
		}
		is, err := b.Get("alice")
		if err != nil {
			t.Fatal(err)
		}
		if got := was.SameRights(is); got != c.same {
			t.Errorf("%s: the same rights: %v", c.what, got)
		}
		if got := is.Holds(tok.ID, time.Now()); got != c.holds {
			t.Errorf("%s: still signed in: %v", c.what, got)
		}
	}
	if err := b.SetRights("alice", Rights{Role: Reader, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Enter("alice", good+"!"); !errors.Is(err, ErrDisabled) {
		t.Errorf("switched off, with the right password: %v", err)
	}
	if _, err := b.Enter("alice", good); !errors.Is(err, ErrRefused) {
		t.Errorf("switched off, with a wrong one: %v", err)
	}
}

// Working a password out takes a moment, in which it may be changed: the one before lets
// nobody in, and changes nothing.
func TestAPasswordChangedMeanwhile(t *testing.T) {
	b := book(t, "root", "alice")
	entered, err := b.Enter("alice", good)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SetPassword("alice", "given by an administrator"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.SignIn(entered, "", true); !errors.Is(err, ErrRefused) {
		t.Errorf("the one before signs a computer in: %v", err)
	}
	if _, err := b.ChangePassword(entered, "chosen by who knew it"); !errors.Is(err, ErrRefused) {
		t.Errorf("the one before gives another: %v", err)
	}
	if entered, err = b.Enter("alice", "given by an administrator"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ChangePassword(entered, "short"); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("a password that is too short: %v", err)
	}
	now, err := b.ChangePassword(entered, "her own at last")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.SignIn(now, "", true); err != nil {
		t.Errorf("with the one it has now: %v", err)
	}
}

// Somebody is always left who can let the others in.
func TestTheLastAdministratorStays(t *testing.T) {
	b := book(t, "root", "alice")
	for _, err := range []error{b.Remove("root"), b.SetRights("root", Rights{Role: Reader}), b.SetRights("root", Rights{Role: Admin, Disabled: true})} {
		if !errors.Is(err, ErrLastAdmin) {
			t.Errorf("the last one: %v", err)
		}
	}
	if err := b.SetRights("alice", Rights{Role: Admin}); err != nil {
		t.Fatal(err)
	}
	if err := b.Remove("root"); err != nil {
		t.Errorf("one of two: %v", err)
	}
	if err := b.Remove("nobody"); !errors.Is(err, ErrNobody) {
		t.Errorf("nobody: %v", err)
	}
}

// Two programs change the accounts at once: the server and its command line.
func TestTwoProgramsKeepTheAccounts(t *testing.T) {
	dir := t.TempDir()
	server, command := Open(dir), Open(dir)
	if err := server.Add("root", good, Rights{Role: Admin}); err != nil {
		t.Fatal(err)
	}
	root, err := server.Get("root")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i, b := range []*Book{server, command} {
		wg.Go(func() {
			for j := range 10 {
				if _, _, err := b.SignIn(root, string(rune('a'+10*i+j)), true); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	for _, b := range []*Book{server, command} {
		if a, err := b.Get("root"); err != nil || len(a.Tokens) != 20 {
			t.Errorf("%d computers of 20 are signed in, %v", len(a.Tokens), err)
		}
	}
	list, err := server.List()
	if err != nil || len(list) != 1 || list[0].Hash != nil || list[0].Salt != nil || list[0].Tokens[0].Hash != nil {
		t.Errorf("the list gives what proves who they are: %+v, %v", list, err)
	}
	if a, _ := server.Get("root"); a.Hash == nil || a.Tokens[0].Hash == nil {
		t.Error("the list took it out of the accounts")
	}
	if err := os.WriteFile(filepath.Join(dir, "accounts.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Enter("root", good); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("a file that cannot be read: %v", err)
	}
	if err := server.Add("bob", good, Rights{Role: Reader}); err == nil {
		t.Error("a file that cannot be read was written over")
	}
}

func TestARandomPasswordIsOne(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		p := RandomPassword()
		if CheckPassword(p) != nil || len(p) != 23 || seen[p] {
			t.Fatalf("%q", p)
		}
		seen[p] = true
	}
}
