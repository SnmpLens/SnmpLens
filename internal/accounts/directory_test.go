package accounts

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/secrets"
)

func gift(id string, r Rights) Gift { return Gift{Group: id, Name: id, Rights: r} }

// withDirectory gives a book one, of which these groups give something.
func withDirectory(t *testing.T, b *Book, gives ...Gift) Directory {
	t.Helper()
	d := Directory{On: true, Gives: gives, Config: directory.Config{Addresses: []string{"dc1.corp.example"}, Reader: "CN=svc", Kind: directory.ActiveDirectory, Base: "DC=corp,DC=example"}}
	if err := b.SetDirectory(func(Directory) (Directory, error) { return d, nil }, "Service-pass-7"); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestWhatGroupsGive(t *testing.T) {
	d := Directory{Gives: []Gift{
		gift("read", Rights{Role: Reader, Groups: []string{"paris"}}),
		gift("night", Rights{Role: Operator, Groups: []string{"lyon", "paris"}, Writes: true}),
		gift("mibs", Rights{Role: Reader, Mibs: true, Agent: true, Groups: []string{"paris"}}),
		gift("all", Rights{Role: Reader}),
	}}
	for _, c := range []struct {
		in   []string
		want Rights
		ok   bool
	}{
		{in: nil},
		{in: []string{"other"}},
		{in: []string{"read"}, ok: true, want: Rights{Role: Reader, Groups: []string{"paris"}}},
		{in: []string{"read", "night"}, ok: true, want: Rights{Role: Operator, Writes: true, Groups: []string{"lyon", "paris"}}},
		{in: []string{"night", "read", "mibs"}, ok: true, want: Rights{Role: Operator, Writes: true, Mibs: true, Agent: true, Groups: []string{"lyon", "paris"}}},
		{in: []string{"night", "all"}, ok: true, want: Rights{Role: Operator, Writes: true}},
	} {
		if is, ok := d.RightsOf(c.in); ok != c.ok || !is.sameBut(c.want) {
			t.Errorf("%v: %+v, %v", c.in, is, ok)
		}
	}
	if d.Gives[0].Rights.Groups = nil; len(d.Gives[1].Rights.Groups) != 2 {
		t.Error("what a group gives was changed")
	}
}

func TestSomebodyOfTheDirectory(t *testing.T) {
	b, now := sealedBook(t, "root", "ana")
	withDirectory(t, b, gift("ops", Rights{Role: Operator}))
	jane := directory.Person{ID: "objectGUID:01", Name: "jane", Called: "Jane Doe", Stamp: "1"}
	may := Rights{Role: Operator, Groups: []string{"paris"}}
	arrives := func(p directory.Person, r Rights) (Account, Arrived) {
		t.Helper()
		a, is, err := b.Arrives(p, r)
		if err != nil {
			t.Fatal(err)
		}
		return a, is
	}
	signsIn := func(a Account) string {
		t.Helper()
		token, _, err := b.SignIn(a, laptop, true)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	in := func(token string) bool {
		t.Helper()
		_, _, err := b.Resume(token, laptop.Key)
		if err != nil && !errors.Is(err, ErrSignedOut) {
			t.Fatal(err)
		}
		return err == nil
	}

	a, is := arrives(jane, may)
	if is != (Arrived{Made: true}) || a.Source != FromDirectory || a.Called != "Jane Doe" || a.Outside() != jane.ID || !a.Rights().sameBut(may) || !a.Confirmed.Equal(*now) {
		t.Fatalf("%+v, %+v", a, is)
	}
	token := signsIn(a)
	if _, is := arrives(jane, may); is != (Arrived{}) || !in(token) {
		t.Errorf("%+v", is)
	}

	// Nothing of it is changed here, but whether it is switched off.
	for what, err := range map[string]error{
		"a password":     b.SetPassword("jane", good),
		"a given one":    b.GivePassword("jane", good),
		"rights":         b.SetRights("jane", Rights{Role: Admin}),
		"their password": func() error { _, err := b.ChangePassword(a, good); return err }(),
	} {
		if !errors.Is(err, ErrElsewhere) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, password := range []string{"", good} {
		if _, err := b.Enter("jane", password); !errors.Is(err, ErrRefused) {
			t.Errorf("by %q, without the directory: %v", password, err)
		}
	}
	if due := a.Due("x", FirstRules, now.Add(1000*24*time.Hour)); due != "" {
		t.Errorf("another password is asked for: %s", due)
	}

	// What it says now is what they may do.
	may.Role, may.Writes = Reader, true
	if a, is = arrives(jane, may); is != (Arrived{Changed: true}) || !a.Rights().sameBut(may) || !in(token) {
		t.Errorf("%+v, %+v", a, is)
	}
	// Another password there, and whoever had the first is out.
	jane.Stamp = "2"
	if _, is = arrives(jane, may); is != (Arrived{Out: true}) || in(token) {
		t.Errorf("%+v", is)
	}
	jane.Stamp = "" // which is not to say that it changed
	token = signsIn(a)
	if _, is = arrives(jane, may); is != (Arrived{}) || !in(token) {
		t.Errorf("%+v", is)
	}

	// Switched off here, they stay so whatever the directory says.
	off := may
	off.Disabled = true
	if err := b.SetRights("jane", off); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Arrives(jane, may); !errors.Is(err, ErrDisabled) || in(token) {
		t.Error(err)
	}
	if err := b.SetRights("jane", may); err != nil {
		t.Fatal(err)
	}
	token = signsIn(a)
	if err := b.Leaves("jane"); err != nil || in(token) {
		t.Error(err)
	}
	// Whoever goes on after it was switched off does not come in.
	a, _ = arrives(jane, may)
	if err := b.SetDirectory(func(d Directory) (Directory, error) { d.On = false; return d, nil }, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.SignIn(a, laptop, true); !errors.Is(err, ErrRefused) {
		t.Error(err)
	}
}

func TestANameChangesHands(t *testing.T) {
	b, now := sealedBook(t, "root", "ana")
	withDirectory(t, b, gift("ops", Rights{Role: Operator}))
	may := Rights{Role: Operator, Groups: []string{"paris"}}
	jane := directory.Person{ID: "objectGUID:01", Name: "jane", Stamp: "1"}
	if _, _, err := b.Arrives(directory.Person{ID: "objectGUID:09", Name: "Ana"}, may); err == nil {
		t.Error("a name in capitals")
	}
	if _, _, err := b.Arrives(directory.Person{ID: "objectGUID:09", Name: "ana"}, may); !errors.Is(err, ErrOurs) {
		t.Errorf("the account of this server that is called so was taken over: %v", err)
	}
	a, _, err := b.Arrives(jane, may)
	if err != nil {
		t.Fatal(err)
	}
	secret := NewCodeSecret()
	codes, err := b.AddCode("jane", secret, says(t, secret, *now), "phone")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := b.SignIn(a, laptop, true)
	if err != nil {
		t.Fatal(err)
	}

	// She is called something else: all of hers comes with her.
	jane.Name = "jane.o'neil müller"
	a, is, err := b.Arrives(jane, may)
	if err != nil || is != (Arrived{Was: "jane"}) || len(a.Factors) != 1 || a.Recovery != len(codes) || !a.Knows(laptop.Key) || !slices.Equal(a.Groups, may.Groups) || a.Outside() != jane.ID {
		t.Fatalf("%+v, %+v, %v", a, is, err)
	}
	if _, err := b.Get("jane"); !errors.Is(err, ErrNobody) {
		t.Error(err)
	}
	if as, _, err := b.Resume(token, laptop.Key); err != nil || as.Name != jane.Name {
		t.Errorf("%+v, %v", as, err)
	}
	if _, err := b.ProveCode(jane.Name, codes[0]); err != nil {
		t.Error(err)
	}
	// And somebody else is given that name: nothing of hers is theirs.
	other := directory.Person{ID: "objectGUID:02", Name: jane.Name}
	a, is, err = b.Arrives(other, may)
	if err != nil || !is.Made || len(a.Factors)+a.Recovery+len(a.Computers)+len(a.Tokens) != 0 {
		t.Fatalf("%+v, %+v, %v", a, is, err)
	}
	if _, _, err := b.Resume(token, laptop.Key); !errors.Is(err, ErrSignedOut) {
		t.Error(err)
	}
	var left int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM secrets WHERE ref LIKE 'account/factor/%'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d secrets of nobody are left, %v", left, err)
	}
	for _, name := range []string{"", " x", "x ", "a\nb", "a/b", strings.Repeat("x", 129), "*"} {
		if _, _, err := b.Arrives(directory.Person{ID: "objectGUID:03", Name: name}, may); err == nil {
			t.Errorf("%q is a name", name)
		}
	}
}

func TestAnAdministratorOfThisServerStays(t *testing.T) {
	b, _ := sealedBook(t, "root")
	withDirectory(t, b, gift("admins", Rights{Role: Admin}))
	if _, _, err := b.Arrives(directory.Person{ID: "objectGUID:01", Name: "jane"}, Rights{Role: Admin}); err != nil {
		t.Fatal(err)
	}
	if err := b.Remove("root"); !errors.Is(err, ErrLastAdmin) {
		t.Error(err)
	}
	if err := b.SetRights("root", Rights{Role: Reader}); !errors.Is(err, ErrLastAdmin) {
		t.Error(err)
	}
	// And one of the directory comes and goes.
	if err := b.Remove("jane"); err != nil {
		t.Error(err)
	}
}

func TestWhoeverIsMadeAnAdministratorIsAskedForASecondFactor(t *testing.T) {
	b, _ := sealedBook(t, "root", "ana")
	withDirectory(t, b, gift("ops", Rights{Role: Operator}))
	if err := b.SetRules(func(r Rules) (Rules, error) { r.Second = OfAdmins; return r, nil }); err != nil {
		t.Fatal(err)
	}
	jane := directory.Person{ID: "objectGUID:01", Name: "jane"}
	here, _, err := b.Arrives(jane, Rights{Role: Operator})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := b.Get("ana")
	for _, a := range []Account{here, ana} {
		if _, _, err := b.SignIn(a, laptop, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := b.Arrives(jane, Rights{Role: Admin}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetRights("ana", Rights{Role: Admin}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"jane", "ana"} {
		if a, err := b.Get(name); err != nil || a.Role != Admin || len(a.Tokens) != 0 {
			t.Errorf("%+v, %v", a, err)
		}
	}
}

func TestTheDirectoryThatIsKept(t *testing.T) {
	b, _ := sealedBook(t, "root")
	if d, err := b.Directory(); err != nil || d.On || d.Addresses != nil {
		t.Fatalf("%+v, %v", d, err)
	}
	set := func(change func(*Directory), password string) error {
		return b.SetDirectory(func(d Directory) (Directory, error) { change(&d); return d, nil }, password)
	}
	d := withDirectory(t, b, gift("ops", Rights{Role: Operator, Groups: []string{"paris"}}))
	other, err := Open(b.db) // as the command line does
	if err != nil {
		t.Fatal(err)
	}
	other.KeepsIn(b.sealed)
	if is, err := other.Directory(); err != nil || !is.On || is.Way() != d.Way() || len(is.Gives) != 1 || is.Gives[0].Rights.Groups[0] != "paris" {
		t.Errorf("%+v, %v", is, err)
	}
	if password, err := other.PasswordFor(d.Config, ""); err != nil || password != "Service-pass-7" {
		t.Error(password, err)
	}
	var text string
	if err := b.db.QueryRow(`SELECT value FROM kept_values WHERE name = 'directory'`).Scan(&text); err != nil || strings.Contains(text, "Service-pass") {
		t.Errorf("the password is with the rest: %s, %v", text, err)
	}

	// It goes nowhere else than where it was given to go.
	for name, change := range map[string]func(*Directory){
		"other servers":  func(d *Directory) { d.Addresses = append(d.Addresses, "evil.example") },
		"without TLS":    func(d *Directory) { d.StartTLS = true },
		"other account":  func(d *Directory) { d.Reader = "CN=other" },
		"other machines": func(d *Directory) { d.Addresses = []string{"dc2.corp.example"} },
	} {
		if err := set(change, ""); !errors.Is(err, ErrPasswordAgain) {
			t.Errorf("%s: %v", name, err)
		}
		elsewhere := d
		elsewhere.Addresses = slices.Clone(d.Addresses)
		if change(&elsewhere); true {
			if password, err := b.PasswordFor(elsewhere.Config, ""); !errors.Is(err, ErrPasswordAgain) || password != "" {
				t.Errorf("%s: it is given: %q, %v", name, password, err)
			}
		}
	}
	// Nor by way of one that is off, which is not looked at as one that is on.
	if err := set(func(d *Directory) { d.On, d.Addresses = false, []string{"evil.example"} }, ""); err != nil {
		t.Fatal(err)
	}
	if err := set(func(d *Directory) { d.On = true }, ""); !errors.Is(err, ErrPasswordAgain) {
		t.Errorf("%v", err)
	}
	if err := set(func(d *Directory) { d.On = true }, "Another-7"); err != nil {
		t.Error(err)
	}
	for name, change := range map[string]func(*Directory){
		"no group":       func(d *Directory) { d.Gives = nil },
		"no place":       func(d *Directory) { d.Base = "" },
		"no address":     func(d *Directory) { d.Addresses = nil },
		"a group twice":  func(d *Directory) { d.Gives = append(d.Gives, d.Gives[0]) },
		"no such role":   func(d *Directory) { d.Gives = []Gift{gift("x", Rights{Role: "king"})} },
		"a group of off": func(d *Directory) { d.Gives = []Gift{gift("x", Rights{Role: Reader, Disabled: true})} },
	} {
		if err := set(change, "x"); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	// Two administrators at once.
	if err := b.SetDirectory(func(d Directory) (Directory, error) {
		if err := other.SetDirectory(func(d Directory) (Directory, error) { d.Only = "(a=b)"; return d, nil }, ""); err != nil {
			t.Error(err)
		}
		d.Only = "(c=d)"
		return d, nil
	}, ""); !errors.Is(err, ErrMeanwhile) {
		t.Error(err)
	}
	if is, _ := other.Directory(); is.Only != "(a=b)" {
		t.Errorf("%+v", is)
	}
	if err := b.sealed.Delete(secrets.DirectoryRef()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PasswordFor(d.Config, ""); !errors.Is(err, ErrPasswordAgain) {
		t.Error(err)
	}
}
