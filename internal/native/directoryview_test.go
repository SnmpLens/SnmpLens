package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/directory"
)

// openDirectory opens the page of the directory, as an administrator.
func openDirectory(t *testing.T, is team.DirectoryNow) (*shell, *directoryForm) {
	t.Helper()
	s := newMember(t, 1400, accounts.Admin)
	s.app.fakeTeam.directory = is
	f := s.openServer()
	s.size.Y = 2200
	f.view.Selected = serverDirectory
	s.settle("the directory", func() bool { return f.directory.read })
	s.frame()
	return s, &f.directory
}

// A directory is told of, tried, compared, given groups and saved.
func TestADirectoryIsToldOf(t *testing.T) {
	s, d := openDirectory(t, team.DirectoryNow{})
	s.wants("Nobody comes in by a directory", "nobody of the directory would come in")
	s.push(&d.try)
	if got := s.app.teamAsked(); len(got) != 0 {
		t.Fatalf("asked %q of nothing", got)
	}
	d.addresses.SetText("dc1.corp.example, dc2.corp.example")
	d.reader.SetText("svc@corp.example")
	d.password.SetText("Service-pass-7")
	s.app.trial = func(is accounts.Directory, _, name string) (r team.DirectoryTrial, err error) {
		if is.Authorities == "" {
			return team.DirectoryTrial{Certificate: &team.ShownCertificate{At: "dc1.corp.example:636", Subject: "CN=dc1", Issuer: "CN=corp CA", Fingerprint: "AB:CD", PEM: "the certificate"}}, nil
		}
		r = team.DirectoryTrial{By: "dc1.corp.example:636", Is: directory.Root{Kind: directory.ActiveDirectory, Base: "DC=corp,DC=example", Locks: 5}}
		switch name {
		case "":
			return r, nil
		case "nobody":
			return r, team.NobodyThere
		}
		r.Somebody = &team.Somebody{Person: directory.Person{Name: "jdoe", Called: "Jane Doe", DN: "CN=Jane Doe,DC=corp,DC=example"}}
		if len(is.Gives) > 0 {
			r.Somebody.Groups, r.Somebody.Rights = []string{is.Gives[0].Name}, is.Gives[0].Rights
		}
		return r, nil
	}
	s.push(&d.try)
	s.settle("the certificate", func() bool { return d.trial != nil })
	s.frame()
	s.wants("AB", "CN=dc1", "CN=corp CA", "Compare this fingerprint")
	s.push(&d.trust)
	s.settle("the directory", func() bool { return d.trial != nil && d.trial.Certificate == nil })
	s.frame()
	s.wants("Active Directory answers on dc1.corp.example:636", "DC=corp,DC=example", "It locks an account after 5 wrong passwords, and this server after 10")
	if d.authorities.Text() != "the certificate" {
		t.Errorf("trusted %q", d.authorities.Text())
	}

	// Its groups: one chosen, given something.
	s.app.fakeTeam.groups = []directory.Group{{ID: "g1", Name: "net-ops", DN: "CN=net-ops,DC=corp,DC=example"}, {ID: "g2", Name: "net-guests", DN: "CN=net-guests,DC=corp,DC=example", About: "Visitors"}}
	d.text.SetText("net")
	s.push(&d.search)
	s.settle("the groups", func() bool { return d.searched })
	s.frame()
	s.wants("net-ops", "net-guests", "Visitors")
	s.push(d.adds["g1"])
	s.frame()
	e := d.edit
	if e == nil {
		t.Fatal("what the group gives is not asked")
	}
	s.wants("What net-ops gives", "What its people may do")
	e.role.Selected = slices.Index(accounts.Roles, accounts.Operator)
	e.some.Selected = 1
	s.push(&e.ok)
	s.frame()
	s.wants("Choose one group at least")
	e.some.Selected = 0
	s.tick(&e.writes)
	s.push(&e.ok)
	s.frame()
	if d.edit != nil || len(d.gives) != 1 || d.gives[0].Rights.Role != accounts.Operator || !d.gives[0].Rights.Writes {
		t.Fatalf("%+v", d.gives)
	}

	d.who.SetText("nobody")
	s.push(&d.try)
	s.settle("nobody", func() bool { return d.trialFailed != "" })
	s.frame()
	s.wants("Nobody in the directory comes in by this name.")
	d.who.SetText("CORP\\jdoe")
	s.push(&d.try)
	s.settle("jane", func() bool { return d.trial != nil && d.trial.Somebody != nil })
	s.frame()
	s.wants("jdoe · Jane Doe", "Comes in", "By: net-ops", "operator")

	s.tick(&d.on)
	s.app.answers(&team.Refusal{Code: team.NoReader.Code, Text: "the directory refuses the account: 52e"})
	s.push(&d.save)
	s.settle("the refusal", func() bool { return d.saveFailed != "" })
	s.frame()
	s.wants("The directory refuses the account that reads it", "52e")
	s.app.answers(nil)
	s.push(&d.save)
	s.settle("it is kept", func() bool { return !d.saving && d.now.On })
	s.frame()
	if d.password.Len() != 0 || len(d.changes()) != 0 || d.base.Text() != "DC=corp,DC=example" {
		t.Errorf("%q, %+v, %q", d.password.Text(), d.changes(), d.base.Text())
	}
	want := `directory true [dc1.corp.example dc2.corp.example] "svc@corp.example" "Service-pass-7"`
	if got := s.app.teamAsked(); got[len(got)-1] != want {
		t.Errorf("asked %q", got[len(got)-1])
	}
}

// The password that is kept goes where it was given for, and is asked again for anywhere else.
func TestThePasswordOfTheDirectoryGoesNowhereElse(t *testing.T) {
	is := accounts.Directory{On: true, Config: directory.Config{Addresses: []string{"dc1.corp.example"}, Reader: "svc", Kind: directory.ActiveDirectory, Base: "DC=corp,DC=example"},
		Gives: []accounts.Gift{{Group: "g1", Name: "net-ops", Rights: accounts.Rights{Role: accounts.Reader, Groups: []string{"gone"}}}}}
	s, d := openDirectory(t, team.DirectoryNow{Directory: is, Password: true, Failed: time.Now(), Why: "no route to host"})
	s.wants("The directory could not be asked on", "no route to host", "Kept by the server", "net-ops", "Sees these groups of targets: gone")
	if !d.whole() {
		t.Error("the password that is kept is not enough")
	}
	d.addresses.SetText("dc1.corp.example, evil.example")
	s.frame()
	s.wants("To be typed again")
	if d.whole() || d.directory().Kind != "" {
		t.Error("the password would go somewhere else")
	}
	s.push(&d.back)
	s.frame()
	if len(d.changes()) != 0 {
		t.Errorf("%+v", d.changes())
	}
	s.push(&d.gives[0].remove)
	s.tick(&d.on)
	s.frame()
	s.wants("Everybody who came in by it is signed out at once")
	// Read again meanwhile, what is being typed stays.
	d.readAt = time.Time{}
	s.frame()
	s.settle("it is read", func() bool { return !d.reading })
	if d.on.Value || len(d.gives) != 0 {
		t.Error("the draft is gone")
	}
	s.u.anon.on = true
	s.frame()
	if drawn := s.drawn(); strings.Contains(drawn, "no route to host") || strings.Contains(drawn, "DC=corp") {
		t.Error("shown in Anonymous Mode")
	}
}

// Somebody of the directory: what they may do is shown, and only being switched off is changed;
// and their account is made before they come.
func TestAnAccountOfTheDirectory(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	s.app.fakeTeam.directory = team.DirectoryNow{Directory: accounts.Directory{On: true}}
	s.app.people = []accounts.Account{{Name: "ana", Role: accounts.Admin, Source: accounts.FromDirectory}, {Name: "jdoe", Called: "Jane Doe", Role: accounts.Operator, Writes: true, Source: accounts.FromDirectory}}
	f := s.openServer()
	s.settle("their own", func() bool { return f.mine.read })
	s.frame()
	s.wants("Your password is the one you have in the directory of your company")
	if strings.Contains(s.drawn(), "Change my password") {
		t.Error("a password of the directory is changed here")
	}
	p := &f.people
	f.view.Selected = serverPeople
	s.settle("the accounts", func() bool { return p.read && f.directory.read })
	s.frame()
	s.wants("jdoe · Jane Doe", "directory")
	s.push(&p.rows["jdoe"].remove)
	s.frame()
	s.wants("made again the next time they come")
	s.push(&p.removeNo)
	s.push(&p.rows["jdoe"].edit)
	s.frame()
	e := p.edit
	s.wants("This account is of the directory")
	s.tick(&e.writes)
	s.tick(&e.off)
	s.push(&e.save)
	s.settle("jane", func() bool { return p.edit == nil })

	s.push(&p.add)
	s.frame()
	e = p.edit
	e.from.Selected = 1
	s.push(&e.save)
	s.frame()
	s.wants("The name they have in the directory")
	e.name.SetText("Bob")
	s.push(&e.save)
	s.settle("bob", func() bool { return p.edit == nil })
	want := []string{"rights jdoe {Role:operator Writes:true Mibs:false Agent:false Groups:[] Disabled:true}", "from Bob"}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked %q, not %q", got, want)
	}
}
