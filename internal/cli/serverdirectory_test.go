package cli

import (
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/server"
	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/directory/directorytest"
)

func TestTheDirectoryFromTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	try := func(args ...string) (int, string, string) {
		t.Helper()
		return command("", false, append(args, "--data-dir", dir)...)
	}
	do := func(args ...string) string {
		t.Helper()
		code, out, errs := try(args...)
		if code != 0 {
			t.Fatalf("%q: %d, %s", args, code, errs)
		}
		return out
	}
	do("user", "add", "admin", "--role", "admin")
	if out := do("directory"); !strings.Contains(out, "the server has none") {
		t.Errorf("%q", out)
	}
	if code, _, errs := try("directory", "check"); code != 1 || !strings.Contains(errs, "the server has no directory") {
		t.Errorf("%d, %q", code, errs)
	}

	b := directorytest.New(t, directory.ActiveDirectory)
	s, err := (&directory.Directory{Config: b.Config, Password: b.Password}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	groups, _, err := s.Groups(directorytest.Operators, 1)
	if err != nil || len(groups) != 1 {
		t.Fatalf("%+v, %v", groups, err)
	}
	place := server.Place{Dir: dir}
	book := bookAt(t, place)
	store, err := place.Secrets(book.db)
	if err != nil {
		t.Fatal(err)
	}
	book.KeepsIn(store)
	set := func(change func(*accounts.Directory)) {
		t.Helper()
		if err := book.SetDirectory(func(d accounts.Directory) (accounts.Directory, error) { change(&d); return d, nil }, b.Password); err != nil {
			t.Fatal(err)
		}
	}
	set(func(d *accounts.Directory) {
		d.On, d.Config, d.Kind, d.Base = true, b.Config, s.Kind, s.Base
		d.Gives = []accounts.Gift{{Group: groups[0].ID, Name: groups[0].Name, DN: groups[0].DN, Rights: accounts.Rights{Role: accounts.Operator, Writes: true}}}
	})
	if out := do("directory"); !strings.Contains(out, "People come in by the directory of "+b.Config.Addresses[0]) || !strings.Contains(out, "an Active Directory") || !strings.Contains(out, "operator") || strings.Contains(out, b.Password) {
		t.Errorf("%q", out)
	}
	if out := do("directory", "check"); !strings.Contains(out, "answers: it is an Active Directory") {
		t.Errorf("%q", out)
	}
	if out := do("directory", "check", "CORP\\Bob"); !strings.Contains(out, "By "+directorytest.Operators+": ") {
		t.Errorf("%q", out)
	}
	for name, want := range map[string]string{directorytest.NoGroup: "in no group", "nobody": "nobody in the directory", directorytest.Gone: "switched off in the directory"} {
		if code, _, errs := try("directory", "check", name); code != 1 || !strings.Contains(errs, want) {
			t.Errorf("%s: %d, %q", name, code, errs)
		}
	}
	set(func(d *accounts.Directory) { d.Authorities = "" })
	if code, _, errs := try("directory", "check"); code != 1 || !strings.Contains(errs, "Its fingerprint: ") {
		t.Errorf("%d, %q", code, errs)
	}
	do("directory", "off")
	if out := do("directory"); !strings.Contains(out, "switched off") {
		t.Errorf("%q", out)
	}
	if out := do("directory", "off"); !strings.Contains(out, "already") {
		t.Errorf("%q", out)
	}
	done := strings.Join(did(t, book), "\n")
	for _, want := range []string{"directory.try", "directory.change"} {
		if !strings.Contains(done, want) {
			t.Errorf("%s is not written down: %s", want, done)
		}
	}
}
