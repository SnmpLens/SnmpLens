package accounts

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
)

// laptop is where they come from.
var laptop = Computer{Name: "her laptop", Place: "10.0.0.5", Key: "a key"}

const good = "correct horse battery"

// opened are the accounts of the database at address, as a program does.
func opened(t *testing.T, address string) *Book {
	t.Helper()
	db, err := database.Open(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	b, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func book(t *testing.T, names ...string) *Book {
	t.Helper()
	b := opened(t, dbtest.Address(t))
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
	b := book(t)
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
	var kept string
	if err := b.db.QueryRow(`SELECT password FROM accounts`).Scan(&kept); err != nil || !strings.HasPrefix(kept, strings.TrimSuffix(written(ours, nil, nil), "$")) || strings.Contains(kept, "horse") {
		t.Errorf("the password is kept as %q: %v", kept, err)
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
	kept, k, err := b.SignIn(alice, laptop, true)
	if err != nil {
		t.Fatal(err)
	}
	brief, _, err := b.SignIn(alice, Computer{}, false)
	if err != nil {
		t.Fatal(err)
	}
	// The secret may hold an underscore of its own.
	secret, err := base64.RawURLEncoding.DecodeString(strings.SplitN(kept, "_", 3)[2])
	if err != nil {
		t.Fatal(err)
	}
	if a, err := b.Get("alice"); err != nil || len(a.Tokens) != 2 || a.Tokens[0].From+a.Tokens[1].From != "her laptop" ||
		slices.ContainsFunc(a.Tokens, func(t Token) bool { return bytes.Contains(t.hash, secret) }) {
		t.Errorf("signed in as %+v, %v", a.Tokens, err)
	}
	now = now.Add(13 * time.Hour)
	if a, _, err := b.Resume(kept, laptop.Key); a.Name != "alice" || err != nil {
		t.Errorf("the one kept: %v %v", a, err)
	}
	if _, _, err := b.Resume(brief, ""); !errors.Is(err, ErrSignedOut) {
		t.Errorf("the window's, the day after: %v", err)
	}
	// Used every week, it goes on until a month after the password.
	for range 4 {
		now = now.Add(7 * 24 * time.Hour)
		if k, err = b.Used(k, "10.0.0.6"); err != nil {
			t.Fatal(err)
		}
	}
	if _, is, err := b.Resume(kept, laptop.Key); err != nil || is.Place != "10.0.0.6" || !is.Seen.Equal(k.Seen) || !is.Until.Equal(k.Until) || !is.Until.Equal(is.Made.Add(30*24*time.Hour)) {
		t.Errorf("after four weeks of use: %+v, %v", is, err)
	}
	if a, err := b.Get("alice"); err != nil || len(a.Computers) != 1 || a.Computers[0].Place != "10.0.0.6" || !a.Knows(laptop.Key) || a.Knows("") {
		t.Errorf("the computers she comes from: %+v, %v", a.Computers, err)
	}
	for _, bad := range []string{"", "snmplens", "snmplens_" + k.ID + "_", "snmplens_" + k.ID + "_AAAA", kept + "x", strings.Replace(kept, k.ID, "000000000000", 1)} {
		if _, _, err := b.Resume(bad, laptop.Key); !errors.Is(err, ErrSignedOut) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	last := now.Add(3 * 24 * time.Hour)
	now, last = last, now
	if _, _, err := b.Resume(kept, laptop.Key); !errors.Is(err, ErrSignedOut) {
		t.Errorf("a month after: %v", err)
	}
	now = last
	if err := b.SignOut(k.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Resume(kept, laptop.Key); !errors.Is(err, ErrSignedOut) {
		t.Errorf("taken back: %v", err)
	}
	if _, err := b.Used(k, ""); !errors.Is(err, ErrSignedOut) {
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
		{"another computer", func() error { _, _, err := b.SignIn(alice, Computer{}, true); return err }, true, true},
		{"the right to write", func() error { return b.SetRights("alice", Rights{Role: Operator, Writes: true}) }, false, true},
		{"the MIBs", func() error { return b.SetRights("alice", Rights{Role: Operator, Writes: true, Mibs: true}) }, false, true},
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
		_, tok, err := b.SignIn(alice, Computer{}, true)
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
	if _, _, err := b.SignIn(entered, Computer{}, true); !errors.Is(err, ErrRefused) {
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
	if _, _, err := b.SignIn(now, Computer{}, true); err != nil {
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
	at := dbtest.Address(t)
	server, command := opened(t, at), opened(t, at)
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
				if _, _, err := b.SignIn(root, Computer{Name: string(rune('a' + 10*i + j))}, true); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	// What the other did is seen soon after.
	for _, b := range []*Book{server, command} {
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if a, err := b.Get("root"); err != nil || len(a.Tokens) == 20 || time.Now().After(end) {
				if err != nil || len(a.Tokens) != 20 {
					t.Errorf("%d computers of 20 are signed in, %v", len(a.Tokens), err)
				}
				break
			}
		}
	}
	list, err := server.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v, %v", list, err)
	}
	raw, err := json.Marshal(list)
	if err != nil || strings.Contains(string(raw), "argon2id") || strings.Contains(string(raw), "ash") {
		t.Errorf("the list gives what proves who they are: %s, %v", raw, err)
	}
}

// The oldest gives its place when somebody signs in on one computer too many.
func TestOnlySoManyComputersStaySignedIn(t *testing.T) {
	b := book(t, "root")
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	root, err := b.Get("root")
	if err != nil {
		t.Fatal(err)
	}
	var first string
	for i := range maxTokens + 1 {
		now = now.Add(time.Minute)
		token, _, err := b.SignIn(root, Computer{}, true)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = token
		}
	}
	if _, _, err := b.Resume(first, ""); !errors.Is(err, ErrSignedOut) {
		t.Errorf("the oldest: %v", err)
	}
	if a, err := b.Get("root"); err != nil || len(a.Tokens) != maxTokens {
		t.Errorf("%d are signed in, %v", len(a.Tokens), err)
	}
}

// Those who are here go on while the database is restarted, and nobody is let in by a
// password that could not be read.
func TestTheAccountsOfADatabaseThatIsAway(t *testing.T) {
	at, wire := dbtest.Wired(t)
	b := opened(t, at)
	if err := b.Add("root", good, Rights{Role: Admin}); err != nil {
		t.Fatal(err)
	}
	root, err := b.Get("root")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := b.SignIn(root, Computer{}, true)
	if err != nil {
		t.Fatal(err)
	}
	wire.Cut()
	time.Sleep(fresh)
	if a, _, err := b.Resume(token, ""); err != nil || a.Name != "root" {
		t.Errorf("who has a token: %+v, %v", a, err)
	}
	if err := b.SetRights("root", Rights{Role: Admin, Writes: true}); !errors.Is(err, database.ErrAway) {
		t.Errorf("a change: %v", err)
	}
}

func TestAPasswordIsKeptWithWhatItWasWorkedOutBy(t *testing.T) {
	salt := []byte("sixteen octets!!")
	light := work{memory: 8 * 1024, times: 1, lanes: 1}
	was := written(light, salt, light.of(good, salt))
	if !is(good, was) || is(good+"!", was) {
		t.Errorf("one worked out otherwise is not read: %s", was)
	}
	if one, another := keep(good), keep(good); !is(good, one) || one == another {
		t.Error("one kept now is not itself, or two are the same")
	}
	for _, bad := range []string{"", "$argon2id$v=19$m=65536,t=3,p=4$$", nobodys, strings.Replace(was, "m=8192", "m=99999999", 1),
		strings.Replace(was, "t=1", "t=0", 1), strings.Replace(was, "p=1", "p=0", 1), strings.Replace(was, "v=19", "v=16", 1), strings.TrimSuffix(was, was[len(was)-5:])} {
		if is(good, bad) {
			t.Errorf("%q lets in", bad)
		}
	}
}

func TestARandomPasswordIsOne(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		p := RandomPassword()
		if FirstRules.CheckPassword(p, "") != nil || len(p) != 23 || seen[p] {
			t.Fatalf("%q", p)
		}
		seen[p] = true
	}
}

// What an AI agent comes in with goes with the right to have one, and by itself: nothing else
// of the account does with it.
func TestAnAgentComesInApart(t *testing.T) {
	b := book(t, "root", "alice")
	if err := b.SetRights("alice", Rights{Role: Reader, Agent: true}); err != nil {
		t.Fatal(err)
	}
	alice, err := b.Get("alice")
	if err != nil {
		t.Fatal(err)
	}
	window, _, err := b.SignIn(alice, laptop, true)
	if err != nil {
		t.Fatal(err)
	}
	comes := func(token string) (bool, bool) {
		t.Helper()
		_, is, err := b.Resume(token, laptop.Key)
		if err != nil && !errors.Is(err, ErrSignedOut) {
			t.Fatal(err)
		}
		return err == nil, is.Agent
	}
	agent := func() string {
		t.Helper()
		token, is, err := b.SignInAgent(alice, laptop, Token{Kept: true, Made: b.now()})
		if err != nil || !is.Agent || !is.Kept {
			t.Fatalf("%+v, %v", is, err)
		}
		return token
	}
	first := agent()
	if in, is := comes(first); !in || !is {
		t.Error("the agent does not come in as one")
	}
	if in, is := comes(window); !in || is {
		t.Error("the window comes in as an agent")
	}
	// Nobody else takes it back, and no window's goes that way.
	for name, token := range map[string]string{"root": first, "alice": window} {
		if err := b.SignOutAgent(name, token); err != nil {
			t.Fatal(err)
		}
		if in, _ := comes(token); !in {
			t.Errorf("%s took back what is not their agent's", name)
		}
	}
	if err := b.SignOutAgent("alice", first); err != nil {
		t.Fatal(err)
	}
	if in, _ := comes(first); in {
		t.Error("it comes in once taken back")
	}
	// The right that goes takes it along, and gives nothing back when it returns.
	second := agent()
	for _, may := range []bool{false, true} {
		if err := b.SetRights("alice", Rights{Role: Reader, Agent: may}); err != nil {
			t.Fatal(err)
		}
		if in, _ := comes(second); in {
			t.Errorf("the right is %v, and it comes in", may)
		}
		if in, _ := comes(window); !in {
			t.Error("her window was signed out with it")
		}
	}
}
