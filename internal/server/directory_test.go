package server

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/directory/directorytest"
)

// gives has an administrator tell the server of a directory, whose groups give this.
func (r *served) gives(root *caller, b *directorytest.Bench, rights map[string]accounts.Rights) accounts.Directory {
	r.t.Helper()
	is := accounts.Directory{On: true, Config: b.Config}
	var groups team.DirectoryGroups
	if err := root.ask("DirectoryGroups", []any{changed(r.t, accounts.Directory{}, is), b.Password, ""}, &groups); err != nil {
		r.t.Fatal(err)
	}
	for _, g := range groups.List {
		if may, ok := rights[g.Name]; ok {
			is.Gives = append(is.Gives, accounts.Gift{Group: g.ID, Name: g.Name, DN: g.DN, Rights: may})
		}
	}
	if len(is.Gives) != len(rights) {
		r.t.Fatalf("%d groups of %v", len(is.Gives), groups.List)
	}
	r.directory(root, func(d *accounts.Directory) { *d = is }, b.Password)
	return is
}

// directory changes what is kept of it, as an administrator does.
func (r *served) directory(root *caller, change func(*accounts.Directory), password string) {
	r.t.Helper()
	if err := r.changes(root, change, password); err != nil {
		r.t.Fatal(err)
	}
}

func (r *served) changes(root *caller, change func(*accounts.Directory), password string) error {
	r.t.Helper()
	var was team.DirectoryNow
	if err := root.ask("Directory", nil, &was); err != nil {
		r.t.Fatal(err)
	}
	is := was.Directory
	change(&is)
	return root.ask("SetDirectory", []any{changed(r.t, was.Directory, is), password})
}

// as is somebody who comes with the password the directory has of them.
func (r *served) as(name, password string) team.Server {
	s := r.at(name)
	s.Password, s.Computer = password, newComputer(r.t)
	return s
}

var ofGroups = map[string]accounts.Rights{
	directorytest.Admins:    {Role: admin},
	directorytest.Operators: {Role: operator, Writes: true},
	directorytest.Readers:   {Role: reader, Groups: []string{"paris"}},
}

func (r *served) turnedAway(who string) []Done {
	r.t.Helper()
	return written(r.t, r.record, func(d Done) bool { return d.Who == who && d.Error != "" })
}

func (r *served) done(what string) []Done {
	r.t.Helper()
	return written(r.t, r.record, func(d Done) bool { return d.What == what })
}

func TestComingInByTheDirectory(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
		if err := r.refused(r.as(directorytest.Jane, directorytest.Right)); !errors.Is(err, team.Refused) {
			t.Fatalf("before there is a directory: %v", err)
		}
		root := r.come("root")
		r.gives(root, b, ofGroups)

		jane := r.comeAs(r.as("CORP\\JDoe", directorytest.Right))
		if jane.Welcome.Name != "jdoe" || jane.Role != admin {
			t.Errorf("%+v", jane.Welcome)
		}
		bob := r.comeAs(r.as(directorytest.Bob, directorytest.Right))
		if bob.Role != operator || !bob.Writes || len(bob.Groups) != 0 {
			// He is in the readers by the operators, who are held to paris; an operator is not.
			t.Errorf("%+v", bob.Welcome)
		}
		zoe := r.comeAs(r.as(directorytest.Zoe, directorytest.Right))
		if zoe.Role != reader || !slices.Equal(zoe.Groups, []string{"paris"}) {
			t.Errorf("%+v", zoe.Welcome)
		}
		odd := r.comeAs(r.as(directorytest.Odd, directorytest.Right))
		if odd.Welcome.Name != directorytest.Odd {
			t.Errorf("%+v", odd.Welcome)
		}
		for _, c := range []struct {
			name, password string
			want           error
		}{
			{directorytest.Jane, "Correct-horse-8", team.Refused},
			{directorytest.Jane, "", team.Refused},
			{directorytest.Jane, password, team.Refused},
			{directorytest.NoGroup, directorytest.Right, team.NoGroup},
			{directorytest.NoGroup, "wrong", team.Refused},
			{directorytest.Stale, directorytest.Right, team.PasswordThere},
			{"nobody", directorytest.Right, team.Refused},
			{"*", directorytest.Right, team.Refused},
			{"root", directorytest.Right, team.Refused},
		} {
			r.Server.guard = newGuard() // which would have them wait
			if err := r.refused(r.as(c.name, c.password)); !errors.Is(err, c.want) {
				t.Errorf("%s by %q: %v", c.name, c.password, err)
			}
		}
		if err := r.refused(r.as(directorytest.Gone, directorytest.Right)); err == nil {
			t.Error("one who is switched off there comes in")
		}
		// The token of one brings them back without the directory.
		again := r.as("jdoe", "")
		again.Token = jane.Token
		if err := r.refused(again); !errors.Is(err, team.SignedOut) {
			t.Errorf("a token on another computer: %v", err)
		}
		if made := r.done(didArrive); len(made) != 4 {
			t.Errorf("%+v", made)
		}
		var list []accounts.Account
		if err := root.ask("Accounts", nil, &list); err != nil || len(list) != 5 {
			t.Errorf("%+v, %v", list, err)
		}
		// Nothing of it is changed here.
		if err := zoe.ask("OwnPassword", []any{directorytest.Right, chosen}); !errors.Is(err, team.Elsewhere) {
			t.Error(err)
		}
		if err := root.ask("AccountSetPassword", []any{directorytest.Zoe, chosen}); !errors.Is(err, team.Elsewhere) {
			t.Error(err)
		}
		if err := root.ask("AccountSetRights", []any{directorytest.Zoe, changed(t, accounts.Rights{Role: reader}, accounts.Rights{Role: admin})}); !errors.Is(err, team.Elsewhere) {
			t.Error(err)
		}
	})
}

func TestTheDirectoryIsTried(t *testing.T) {
	directorytest.Each(t, func(t *testing.T, b *directorytest.Bench) {
		r := serve(t, map[string]accounts.Rights{"root": {Role: admin}, "ana": {Role: operator}, directorytest.Bob: {Role: reader}})
		root, ana := r.come("root"), r.come("ana")
		is := accounts.Directory{Config: b.Config}
		try := func(is accounts.Directory, password, name string) (trial team.DirectoryTrial, err error) {
			t.Helper()
			err = root.ask("TryDirectory", []any{changed(t, accounts.Directory{}, is), password, name}, &trial)
			return trial, err
		}
		trial, err := try(is, b.Password, "")
		if err != nil || trial.By == "" || trial.Is.Locks != 5 || !strings.EqualFold(trial.Is.Base, directorytest.Base) || trial.Is.Kind == "" || trial.Somebody != nil {
			t.Fatalf("%+v, %v", trial, err)
		}
		if _, err := try(is, "nothing", ""); !errors.Is(err, team.NoReader) {
			t.Error(err)
		}
		if _, err := try(is, "", ""); !errors.Is(err, team.TypeAgain) {
			t.Error(err)
		}
		if _, err := try(is, b.Password, "nobody"); !errors.Is(err, team.NobodyThere) {
			t.Error(err)
		}
		away := is
		away.Addresses = []string{"127.0.0.1:1"}
		if _, err := try(away, b.Password, ""); !errors.Is(err, team.NoAnswer) {
			t.Error(err)
		}
		nowhere := is
		nowhere.Base = "OU=Nowhere," + directorytest.Base
		if _, err := try(nowhere, b.Password, ""); !errors.Is(err, team.NowhereThere) {
			t.Error(err)
		}
		unknown := is
		unknown.Authorities = ""
		if trial, err = try(unknown, b.Password, ""); err != nil || trial.Certificate == nil {
			t.Fatalf("%+v, %v", trial, err)
		}
		if c := trial.Certificate; len(c.Fingerprint) != 95 || c.Subject == "" || !c.Until.After(time.Now()) {
			t.Errorf("%+v", c)
		}
		unknown.Authorities = trial.Certificate.PEM
		if _, err = try(unknown, b.Password, ""); err != nil {
			t.Errorf("once it is trusted: %v", err)
		}
		if err := ana.ask("TryDirectory", []any{[]team.Edit{}, "", ""}); !errors.Is(err, team.NotYours) {
			t.Error(err)
		}

		// Nothing that would let nobody in is kept.
		if err := r.changes(root, func(d *accounts.Directory) { *d = is; d.On = true }, b.Password); !errors.Is(err, team.NoGifts) {
			t.Error(err)
		}
		if err := r.changes(root, func(d *accounts.Directory) { *d = is; d.On = true }, "nothing"); !errors.Is(err, team.NoReader) {
			t.Error(err)
		}
		r.gives(root, b, ofGroups)
		var now team.DirectoryNow
		if err := root.ask("Directory", nil, &now); err != nil || !now.On || !now.Password || now.Kind == "" || now.Base == "" {
			t.Errorf("%+v, %v", now, err)
		}
		for name, want := range map[string]team.Somebody{
			directorytest.Jane:    {Groups: []string{directorytest.Admins}, Rights: accounts.Rights{Role: admin}},
			directorytest.NoGroup: {},
			directorytest.Bob:     {Ours: true, Groups: []string{directorytest.Operators, directorytest.Readers}, Rights: accounts.Rights{Role: operator, Writes: true}},
		} {
			trial = team.DirectoryTrial{}
			if err := root.ask("TryDirectory", []any{[]team.Edit{}, "", name}, &trial); err != nil || trial.Somebody == nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			is := trial.Somebody
			if slices.Sort(is.Groups); !slices.Equal(is.Groups, want.Groups) || is.Ours != want.Ours || is.Rights.Role != want.Rights.Role || is.Rights.Writes != want.Rights.Writes ||
				is.ComesIn() != (name == directorytest.Jane) {
				t.Errorf("%s: %+v", name, is)
			}
		}
		// What is written says what was changed, and none of it.
		for _, d := range append(r.done("directory.change"), r.done("directory.try")...) {
			if strings.Contains(d.About, "BEGIN") || strings.Contains(d.About, b.Password) || strings.Contains(d.Error, b.Password) {
				t.Errorf("%+v", d)
			}
		}
		// Whoever has the window of an administrator does not send the password to a server of theirs.
		if err := root.ask("TryDirectory", []any{changed(t, now.Directory, func() accounts.Directory { d := now.Directory; d.Addresses = []string{"127.0.0.1:1"}; return d }()), "", ""}); !errors.Is(err, team.TypeAgain) {
			t.Error(err)
		}
	})
}

// What a directory says of those who are here is what they may do, and whether they stay.
func TestWhoeverIsHereByTheDirectoryIsLookedUpAgain(t *testing.T) {
	for _, kind := range []directory.Kind{directory.ActiveDirectory, directory.Other} {
		t.Run(string(kind), func(t *testing.T) {
			b := directorytest.New(t, kind)
			r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
			root := r.come("root")
			r.gives(root, b, ofGroups)
			looks := func() {
				t.Helper()
				if err := r.follow(); err != nil {
					t.Fatal(err)
				}
			}
			gone := func(c *caller, what string) {
				t.Helper()
				eventually(t, what, func() bool { return c.ask("Own", nil) != nil })
			}
			comes := func(name string) (*caller, team.Server) {
				t.Helper()
				s := r.as(name, directorytest.Right)
				c := r.comeAs(s)
				s.Password, s.Token = "", c.Token
				return c, s
			}
			jane, _ := comes(directorytest.Jane)
			bob, bobs := comes(directorytest.Bob)
			zoe, zoes := comes(directorytest.Zoe)
			odd, odds := comes(directorytest.Odd)
			looks()
			for _, c := range []*caller{jane, bob, zoe, odd} {
				if err := c.ask("Own", nil); err != nil {
					t.Errorf("%s: %v", c.Welcome.Name, err)
				}
			}

			b.Server.Leaves(directorytest.Bob, directorytest.Paris)
			b.Server.Close(directorytest.Zoe, directory.Disabled)
			b.Server.Password(directorytest.Odd, "Another-horse-9")
			b.Server.Joins(directorytest.Jane, directorytest.Readers)
			b.Server.Leaves(directorytest.Jane, directorytest.Admins)
			looks()
			gone(bob, "bob is in no group")
			gone(zoe, "zoe is switched off")
			gone(odd, "the password of josé is another")
			gone(jane, "jane is a reader")
			for _, s := range []team.Server{bobs, zoes, odds} {
				if err := r.refused(s); !errors.Is(err, team.SignedOut) {
					t.Errorf("%s: %v", s.User, err)
				}
			}
			a, err := r.Server.book.Get(directorytest.Jane)
			if err != nil || a.Role != reader || len(a.Tokens) != 1 {
				t.Errorf("%+v, %v", a, err)
			}
			if left := r.done(didLeave); len(left) != 2 || !slices.ContainsFunc(left, func(d Done) bool { return d.Code == team.NoGroup.Code }) ||
				!slices.ContainsFunc(left, func(d Done) bool { return d.Code == team.ClosedThere.Code }) {
				t.Errorf("%+v", left)
			}
			if changed := r.done(didFollow); len(changed) != 1 || changed[0].About != "jdoe: reader, 1 groups" && !strings.Contains(changed[0].About, "reader") {
				t.Errorf("%+v", changed)
			}

			// They are let in again as they are now, and one who is called something else stays.
			b.Server.Joins(directorytest.Bob, directorytest.Paris)
			bob, bobs = comes(directorytest.Bob)
			b.Server.Rename(directorytest.Bob, "robert")
			looks()
			gone(bob, "bob is robert")
			if as := r.comeAs(bobs); as.Welcome.Name != "robert" {
				t.Errorf("%+v", as.Welcome)
			}

			// While it does not answer they stay, for a day.
			b.Server.Down()
			looks()
			if as := r.comeAs(bobs); as.Welcome.Name != "robert" {
				t.Errorf("%+v", as.Welcome)
			}
			if err := r.refused(r.as("robert", directorytest.Right)); !errors.Is(err, team.DirectoryAway) {
				t.Error(err)
			}
			r.come("root")
			var now team.DirectoryNow
			if err := root.ask("Directory", nil, &now); err != nil || now.Why == "" || now.Failed.IsZero() {
				t.Errorf("%+v, %v", now, err)
			}
			if _, err := r.beside.Exec(`UPDATE accounts SET confirmed_at = ? WHERE source <> ''`, database.Stamp(time.Now().Add(-withoutIt-time.Minute))); err != nil {
				t.Fatal(err)
			}
			eventually(t, "it is read again", func() bool {
				a, err := r.Server.book.Get("robert")
				return err == nil && time.Since(a.Confirmed) > withoutIt
			})
			looks()
			if err := r.refused(bobs); !errors.Is(err, team.SignedOut) {
				t.Error(err)
			}
			b.Server.Up()
			r.comeAs(r.as("robert", directorytest.Right))

			// Switched off, it lets in nobody of its own, and those who are here go.
			robert := r.as("robert", directorytest.Right)
			c := r.comeAs(robert)
			r.directory(root, func(d *accounts.Directory) { d.On = false }, "")
			gone(c, "the directory is switched off")
			if err := r.refused(robert); !errors.Is(err, team.Refused) {
				t.Error(err)
			}
		})
	}
}

func TestGuessingAtTheDirectory(t *testing.T) {
	b := directorytest.New(t, directory.ActiveDirectory)
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	root := r.come("root")
	r.gives(root, b, ofGroups)
	r.rule(func(is *accounts.Rules) { is.Tries = 4 })
	for i := range 8 {
		r.Server.guard = newGuard()
		want := team.Refused
		if i >= 4 {
			want = team.Locked
		}
		if err := r.refused(r.as(directorytest.Jane, "wrong")); !errors.Is(err, want) {
			t.Errorf("%d: %v", i, err)
		}
	}
	if n := b.Server.Tried(directorytest.Jane); n != 4 {
		t.Errorf("the directory was asked %d times, and locks after 5", n)
	}
	if err := r.refused(r.as(directorytest.Jane, directorytest.Right)); !errors.Is(err, team.Locked) {
		t.Error(err)
	}
	// Locked there, it says so whether the password is right or not: it is told as a wrong one.
	b.Server.Close(directorytest.Bob, directory.Locked)
	r.Server.guard = newGuard()
	if err := r.refused(r.as(directorytest.Bob, directorytest.Right)); !errors.Is(err, team.Refused) {
		t.Error(err)
	}
	if list := r.turnedAway(directorytest.Bob); len(list) != 1 || !strings.Contains(list[0].Error, "locked in the directory") {
		t.Errorf("%+v", list)
	}
	// One address that tries many names waits, whoever they are of.
	r.Server.guard = newGuard()
	for i := range addressTries {
		if err := r.refused(r.as([]string{"a", "b", "c", "d", "e"}[i], "wrong")); !errors.Is(err, team.Refused) {
			t.Error(err)
		}
	}
	if err := r.refused(r.as(directorytest.Zoe, directorytest.Right)); !errors.Is(err, team.TooMany) {
		t.Error(err)
	}
}

func TestASecondFactorOfSomebodyOfTheDirectory(t *testing.T) {
	b := directorytest.New(t, directory.ActiveDirectory)
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	root := r.come("root")
	r.gives(root, b, ofGroups)
	r.rule(func(is *accounts.Rules) { is.Second = accounts.OfAll })
	jane := r.as(directorytest.Jane, directorytest.Right)
	ask, _ := r.asked(jane)
	if ask.For != team.AsksFactor {
		t.Fatalf("%+v", ask)
	}
	app := &phone{t: t, secret: ask.Secret}
	jane.Answer = team.Answer{Ticket: ask.Ticket, Code: app.says()}
	if ask, _ = r.asked(jane); ask.For != team.AsksKept {
		t.Fatalf("%+v", ask)
	}
	jane.Answer = team.Answer{Ticket: ask.Ticket}
	c := r.comeAs(jane)

	// Before what matters, all of it is asked again, of the directory as well.
	c.ask("Prove", []any{team.Answer{Again: "wrong", Code: app.says()}})
	jane.Answer, jane.Password, jane.Token = team.Answer{}, "", c.Token
	jane.Locked = true
	ask, _ = r.asked(jane)
	b.Server.Down()
	jane.Token, jane.Answer = "", team.Answer{Ticket: ask.Ticket, Again: directorytest.Right}
	var code string
	if ask, code = r.asked(jane); code != team.DirectoryAway.Code || ask.For != team.AsksAgain {
		t.Errorf("%q, %+v", code, ask)
	}
	b.Server.Up()
	jane.Answer = team.Answer{Ticket: ask.Ticket, Again: "wrong"}
	if ask, code = r.asked(jane); code != team.Refused.Code || ask.For != team.AsksAgain {
		t.Errorf("%q, %+v", code, ask)
	}
	jane.Answer = team.Answer{Ticket: ask.Ticket, Again: directorytest.Right}
	if back := r.comeAs(jane); back.Welcome.Name != directorytest.Jane {
		t.Errorf("%+v", back.Welcome)
	}
}

func TestSomebodyOfTheDirectoryIsInvited(t *testing.T) {
	b := directorytest.New(t, directory.Other)
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}})
	root := r.come("root")
	r.gives(root, b, ofGroups)
	r.rule(func(is *accounts.Rules) { is.Known = true })
	jane := r.as(directorytest.Jane, directorytest.Right)
	if err := r.refused(jane); !errors.Is(err, team.NotKnown) {
		t.Error(err)
	}
	if n := b.Server.Tried(directorytest.Jane); n != 0 {
		t.Error("the password was looked at")
	}
	for name, want := range map[string]error{"nobody": team.NobodyThere, directorytest.NoGroup: team.NoGroup, "root": team.NobodyThere} {
		if err := root.ask("AccountFrom", []any{name}); !errors.Is(err, want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var a accounts.Account
	var code team.Invite
	if err := root.ask("AccountFrom", []any{"JDOE"}, &a); err != nil || a.Name != directorytest.Jane || a.Role != admin {
		t.Fatalf("%+v, %v", a, err)
	}
	if made := r.done("account.from"); len(made) != 3+1 || len(r.done(didArrive)) != 0 {
		t.Errorf("%+v", made)
	}
	if err := root.ask("AccountInvite", []any{a.Name}, &code); err != nil {
		t.Fatal(err)
	}
	jane.Invite = "WRONG-CODE"
	if err := r.refused(jane); !errors.Is(err, team.BadInvite) {
		t.Error(err)
	}
	if n := b.Server.Tried(directorytest.Jane); n != 0 {
		t.Error("the password was looked at")
	}
	jane.Invite = code.Code
	r.comeAs(jane)
	jane.Invite = ""
	r.comeAs(jane)
	// It is hers, and nobody else comes in from her computer by it.
	bob := jane
	bob.User = directorytest.Bob
	if err := r.refused(bob); !errors.Is(err, team.NotKnown) {
		t.Error(err)
	}
}
