package directory_test

import (
	"context"
	"encoding/pem"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/authority"
	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/directory/directorytest"
)

func open(t *testing.T, b *directorytest.Bench) *directory.Session {
	t.Helper()
	s, err := reach(t, b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func reach(t *testing.T, b *directorytest.Bench) (*directory.Session, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	s, err := b.Directory().Open(ctx)
	if err == nil {
		t.Cleanup(s.Close)
	}
	return s, err
}

func find(t *testing.T, s *directory.Session, name string) *directory.Person {
	t.Helper()
	p, err := s.Find(name)
	if err != nil || p == nil {
		t.Fatalf("%s: %v, %v", name, p, err)
	}
	return p
}

// groups are the IDs of those of these names.
func groups(t *testing.T, s *directory.Session, names ...string) (ids []string) {
	t.Helper()
	list, _, err := s.Groups("", 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		i := slices.IndexFunc(list, func(g directory.Group) bool { return g.Name == name })
		if i < 0 {
			t.Fatalf("no group %s among %v", name, list)
		}
		ids = append(ids, list[i].ID)
	}
	return ids
}

func TestADirectorySaysWhatItIs(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		s := open(t, b)
		r, err := s.Root()
		if err != nil || !strings.EqualFold(r.Base, directorytest.Base) || s.Base != r.Base || s.Kind != r.Kind {
			t.Fatalf("%+v, %v", r, err)
		}
		if want := strings.HasPrefix(b.Reader, "CN="); want != (r.Kind == directory.ActiveDirectory) {
			t.Fatalf("%+v", r)
		}
		if n := s.Locks(); n != 5 {
			t.Errorf("it locks after %d", n)
		}
	})
}

func TestSomebodyIsFoundByTheNameTheyComeInBy(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		s := open(t, b)
		jane := find(t, s, directorytest.Jane)
		if jane.Name != "jdoe" || jane.Called != "Jane Doe" || jane.Closed != "" || jane.Stamp == "" {
			t.Errorf("%+v", jane)
		}
		for _, typed := range []string{" JDoe ", `CORP\jdoe`} {
			if p := find(t, s, typed); p.ID != jane.ID {
				t.Errorf("%q is %+v", typed, p)
			}
		}
		if s.Kind == directory.ActiveDirectory {
			for _, typed := range []string{"jdoe@corp.example", directorytest.JaneMail, "Jane.Doe@Example.com"} {
				if p := find(t, s, typed); p.ID != jane.ID || p.Name != "jdoe" {
					t.Errorf("%s is %+v", typed, p)
				}
			}
		}
		odd := find(t, s, "JOSÉ.o'neil")
		if odd.Name != directorytest.Odd || odd.Called != "José O'Neil (x*)" {
			t.Errorf("%+v", odd)
		}
		// Whatever is typed is a name, and nothing that is asked.
		for _, typed := range []string{"", "nobody", "*", "j*", "jdoe)(objectClass=*", "(uid=jdoe)", `\2a`, "jdoe\x00", "svc)(|(uid=*"} {
			if p, err := s.Find(typed); err != nil || p != nil {
				t.Errorf("%q is %+v, %v", typed, p, err)
			}
		}
		again, err := s.Again(jane.ID)
		if err != nil || again == nil || again.DN != jane.DN {
			t.Errorf("%+v, %v", again, err)
		}
		for _, id := range []string{"", "objectGUID:", "cn:" + strings.Repeat("00", 4), "entryUUID:zz", jane.ID + "00"} {
			if p, err := s.Again(id); err != nil || p != nil {
				t.Errorf("%q is %+v, %v", id, p, err)
			}
		}
	})
}

func TestAPasswordIsTheDirectorysToSay(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		s := open(t, b)
		for _, c := range []struct {
			name, password string
			want           error
			why            directory.Why
		}{
			{name: directorytest.Jane, password: directorytest.Right},
			{name: directorytest.Odd, password: directorytest.Right},
			{name: directorytest.Jane, password: "Correct-horse-8", want: directory.ErrRefused},
			{name: directorytest.Jane, password: "", want: directory.ErrRefused},
			{name: directorytest.Stale, password: directorytest.Right, why: directory.Password},
			{name: directorytest.Stale, password: "Correct-horse-8", want: directory.ErrRefused},
			{name: directorytest.Gone, password: "Correct-horse-8", want: directory.ErrRefused},
		} {
			err := s.Proves(find(t, s, c.name), c.password)
			var closed *directory.ClosedError
			if c.why != "" {
				if !errors.As(err, &closed) || closed.Why != c.why {
					t.Errorf("%s by %q: %v", c.name, c.password, err)
				}
			} else if !errors.Is(err, c.want) {
				t.Errorf("%s by %q: %v", c.name, c.password, err)
			}
		}
		// Whatever a password proves, the directory is asked by its reader again.
		if err := s.ProvesNobody(directorytest.Right); !errors.Is(err, directory.ErrRefused) {
			t.Error(err)
		}
		gone := find(t, s, directorytest.Gone)
		if gone.Closed != directory.Disabled {
			t.Errorf("%+v", gone)
		}
		if err := s.Proves(gone, directorytest.Right); err == nil {
			t.Error("an account that is switched off comes in")
		}
	})
}

func TestSomebodyIsInTheGroupsOfTheirGroups(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		s := open(t, b)
		all := []string{directorytest.Admins, directorytest.Operators, directorytest.Readers, directorytest.Paris, directorytest.Everybody}
		want := map[string][]string{
			directorytest.Jane: {directorytest.Admins},
			directorytest.Bob:  {directorytest.Operators, directorytest.Readers, directorytest.Paris},
			directorytest.Zoe:  {directorytest.Readers},
			directorytest.Odd:  {directorytest.Readers},
		}
		if s.Kind == directory.ActiveDirectory {
			all = append(all, directorytest.Guests)
			for name := range want {
				want[name] = append(want[name], directorytest.Guests) // by the main group of everybody
			}
			want[directorytest.NoGroup] = []string{directorytest.Guests}
			want[directorytest.Primary] = []string{directorytest.Everybody}
			if b.Server == nil {
				// Samba keeps them in the group that was their main one.
				want[directorytest.Primary] = append(want[directorytest.Primary], directorytest.Guests)
			}
		} else {
			want[directorytest.NoGroup] = []string{directorytest.Everybody} // by its name
		}
		ids := groups(t, s, all...)
		for range 2 { // the second time from what the first left
			for name, in := range want {
				got, err := s.In(find(t, s, name), ids)
				if err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, id := range got {
					names = append(names, all[slices.Index(ids, id)])
				}
				slices.Sort(names)
				slices.Sort(in)
				if !slices.Equal(names, in) {
					t.Errorf("%s is in %v, and not in %v", name, names, in)
				}
			}
		}
		if in, err := s.In(find(t, s, directorytest.Jane), []string{"objectGUID:00", "nothing", ""}); err != nil || len(in) != 0 {
			t.Error(in, err)
		}
		if list, more, err := s.Groups("TEAM", 10); err != nil || more || len(list) != 2 || list[0].Name != directorytest.Lyon || list[1].Name != directorytest.Paris {
			t.Errorf("%v, %v, %v", list, more, err)
		}
		if list, more, err := s.Groups("", 3); err != nil || !more || len(list) != 3 {
			t.Errorf("%v, %v, %v", list, more, err)
		}
		if list, _, err := s.Groups("*)(cn=*", 3); err != nil || len(list) != 0 {
			t.Errorf("%v, %v", list, err)
		}
	})
}

func TestOnlySomeOfThePeople(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		b.Only = "(!(cn=Bob Martin))"
		s := open(t, b)
		if p, err := s.Find(directorytest.Bob); p != nil || err != nil {
			t.Errorf("%+v, %v", p, err)
		}
		find(t, s, directorytest.Jane)
		b.Only, b.Login = "", "cn"
		if p := find(t, open(t, b), "jane doe"); p.Name != "jane doe" {
			t.Errorf("%+v", p)
		}
		b.Base = "OU=Nowhere," + directorytest.Base
		if _, err := open(t, b).Find("jane doe"); !errors.Is(err, directory.ErrNowhere) {
			t.Error(err)
		}
	})
}

func TestADirectoryIsOnlySpokenToOverTLS(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		trusted := b.Authorities
		b.Authorities = ""
		_, err := reach(t, b)
		var unknown *authority.Unknown
		if !errors.As(err, &unknown) || unknown.Shown == nil {
			t.Fatalf("a certificate nobody signed is taken: %v", err)
		}
		// What it shows is what may be trusted, once somebody has compared it.
		b.Authorities = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: unknown.Shown.Raw}))
		open(t, b)

		b.Authorities = trusted
		if b.Server != nil {
			return
		}
		b.StartTLS, b.Addresses = true, []string{strings.Replace(b.Addresses[0], "636", "389", 1)}
		find(t, open(t, b), directorytest.Jane)
		b.StartTLS = false
		if _, err := reach(t, b); err == nil {
			t.Error("the port of what is in clear is spoken to without StartTLS")
		}
	})
}

func TestStartTLS(t *testing.T) {
	for _, kind := range []directory.Kind{directory.ActiveDirectory, directory.Other} {
		b := directorytest.NewStartTLS(t, kind)
		s := open(t, b)
		if err := s.Proves(find(t, s, directorytest.Jane), directorytest.Right); err != nil {
			t.Error(err)
		}
	}
	b := directorytest.New(t, directory.Other)
	b.StartTLS = true
	if _, err := reach(t, b); err == nil {
		t.Error("it came to something")
	}
}

func TestTheReaderIsRefused(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		right := b.Password
		for _, password := range []string{"nothing of the sort", ""} {
			// The next server is not asked: it would refuse it as well, and lock it.
			b.Password, b.Addresses = password, []string{b.Addresses[0], b.Addresses[0]}
			if _, err := reach(t, b); !errors.Is(err, directory.ErrReader) {
				t.Errorf("%q: %v", password, err)
			}
		}
		b.Password = right
		open(t, b)
		if b.Server != nil && b.Server.Tried(map[bool]string{true: "svc-snmplens", false: "svc"}[strings.HasPrefix(b.Reader, "CN=")]) != 2 {
			t.Error("a password that is refused was tried again")
		}
	})
}

func TestTheNextServerIsAsked(t *testing.T) {
	b := directorytest.New(t, directory.ActiveDirectory)
	d := b.Directory()
	d.Addresses = []string{"127.0.0.1:1", b.Addresses[0]}
	for range 2 {
		s, err := d.Open(t.Context())
		if err != nil || s.Address != b.Addresses[0] {
			t.Fatal(err)
		}
		s.Close()
	}
	s, err := d.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b.Server.Down()
	if _, err := s.Find(directorytest.Jane); !errors.Is(err, directory.ErrAway) {
		t.Error(err)
	}
	if err := s.Proves(&directory.Person{DN: "CN=x"}, "y"); !errors.Is(err, directory.ErrAway) {
		t.Errorf("a directory that is away says that a password is wrong: %v", err)
	}
	if _, err := d.Open(t.Context()); !errors.Is(err, directory.ErrAway) {
		t.Error(err)
	}
	b.Server.Up()
	if s, err = d.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestAServerThatSaysNothing(t *testing.T) {
	// It takes the connection, and that is all.
	b := directorytest.Silent(t)
	at := time.Now()
	if _, err := reach(t, b); !errors.Is(err, directory.ErrAway) {
		t.Error(err)
	}
	if took := time.Since(at); took > 8*time.Second {
		t.Errorf("it was waited for %v", took)
	}
}

func TestAConfigIsChecked(t *testing.T) {
	good := directory.Config{Addresses: []string{"dc1.corp.example", "10.0.0.2:3269", "[2001:db8::5]", "[2001:db8::5]:636"}, Reader: "svc", Base: directorytest.Base, Only: "(department=Network)"}
	if err := good.Check(); err != nil {
		t.Error(err)
	}
	for name, change := range map[string]func(*directory.Config){
		"none":        func(c *directory.Config) { c.Addresses = nil },
		"a URL":       func(c *directory.Config) { c.Addresses = []string{"ldap://dc1.corp.example"} },
		"an option":   func(c *directory.Config) { c.Addresses = []string{"-x"} },
		"a base":      func(c *directory.Config) { c.Base = "corp.example" },
		"a filter":    func(c *directory.Config) { c.Only = "department=Network)" },
		"an open one": func(c *directory.Config) { c.Only = "(department=Network" },
		"two filters": func(c *directory.Config) { c.Only = "(a=b))(|(a=*)" },
		"a login":     func(c *directory.Config) { c.Login = "uid=*)(cn" },
		"a kind":      func(c *directory.Config) { c.Kind = "novell" },
		"a paper":     func(c *directory.Config) { c.Authorities = "hello" },
	} {
		c := good
		if change(&c); c.Check() == nil {
			t.Errorf("%s is taken: %+v", name, c)
		}
	}
}
