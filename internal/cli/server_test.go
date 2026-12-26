package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/server"
	"SnmpLens/pkg/datadir"
)

// command runs "SnmpLens server args" with in on its standard input.
func command(in string, read bool, args ...string) (code int, out, errs string) {
	var o, e bytes.Buffer
	c := serverCommand{in: strings.NewReader(in), out: &o, errs: &e, read: read}
	return c.run(args), o.String(), e.String()
}

// bookOf is the accounts of the server that keeps everything in dir.
func bookOf(t *testing.T, dir string) *accounts.Book {
	t.Helper()
	book, err := peopleOf(server.Place{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.db.Close() })
	return book.Book
}

// A server nobody has an account on says how the first is given, and never writes a
// password where nobody reads.
func TestAServerWithNobodyDoesNotStartInSilence(t *testing.T) {
	dir := t.TempDir()
	code, out, errs := command("", false, "--data-dir", dir)
	if code != 1 || out != "" || !strings.Contains(errs, "user add NAME --role admin --data-dir "+dir) {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	if none, err := bookOf(t, dir).Empty(); !none || err != nil {
		t.Errorf("an account was made all the same: %v", err)
	}
}

// The first account's password is said to a person, or given: a server started or
// installed by a script writes none in its log.
func TestTheFirstAccount(t *testing.T) {
	const chosen = "correct horse battery"
	made := func(in string, read, given bool) (*accounts.Book, string, error) {
		var out bytes.Buffer
		c, book := serverCommand{in: strings.NewReader(in), out: &out, read: read, passwordStdin: given}, bookOf(t, t.TempDir())
		err := c.firstAccount(book)
		return book, out.String(), err
	}
	if book, _, err := made("", false, false); !errors.Is(err, errNobodyReads) {
		t.Errorf("nobody reads: %v", err)
	} else if none, err := book.Empty(); !none || err != nil {
		t.Errorf("an account was made all the same: %v", err)
	}
	for _, read := range []bool{true, false} {
		book, out, err := made(chosen+"\n", read, true)
		if err != nil || strings.Contains(out, chosen) {
			t.Fatalf("one that is given: %v, %q", err, out)
		}
		if a, err := book.Enter("admin", chosen); err != nil || a.Role != accounts.Admin {
			t.Errorf("it does not let its administrator in: %+v, %v", a, err)
		}
	}
	if book, _, err := made("", true, false); err != nil {
		t.Errorf("on a terminal: %v", err)
	} else if _, err := book.Get("admin"); err != nil {
		t.Errorf("on a terminal: %v", err)
	}
}

func TestAccountsAreKeptFromTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	do := func(in string, args ...string) string {
		t.Helper()
		code, out, errs := command(in, false, append(args, "--data-dir", dir)...)
		if code != 0 {
			t.Fatalf("%q: %d, %s", args, code, errs)
		}
		return out
	}
	made := regexp.MustCompile(`said again: ([a-z0-9-]{23})\n`)
	password := func(out string) string {
		t.Helper()
		m := made.FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no password is said: %q", out)
		}
		return m[1]
	}
	enters := func(name, password string) error { _, err := bookOf(t, dir).Enter(name, password); return err }

	if err := enters("alice", password(do("", "user", "add", "alice", "--role", "admin"))); err != nil {
		t.Error(err)
	}
	const chosen = "correct horse battery"
	if out := do(chosen+"\r\n", "user", "add", "--write", "bob", "--password-stdin"); strings.Contains(out, chosen) || made.MatchString(out) {
		t.Errorf("a password that was given is said: %q", out)
	}
	if a, err := bookOf(t, dir).Enter("bob", chosen); err != nil || a.Role != accounts.Reader || !a.Writes {
		t.Errorf("bob: %+v, %v", a, err)
	}
	do("", "user", "set", "bob", "--role", "operator")
	if a, _ := bookOf(t, dir).Get("bob"); a.Role != accounts.Operator || !a.Writes || a.Disabled {
		t.Errorf("only his role was to change: %+v", a)
	}
	if out := do("", "user", "set", "bob", "--write=false", "--off"); !regexp.MustCompile(`bob +operator \(off\) +false`).MatchString(out) {
		t.Errorf("the list: %q", out)
	}
	if err := enters("bob", chosen); err != accounts.ErrDisabled {
		t.Errorf("switched off: %v", err)
	}
	do("", "user", "set", "bob", "--off=false")
	if again := password(do("", "user", "password", "bob")); enters("bob", again) != nil || enters("bob", chosen) == nil {
		t.Error("the password is not the new one")
	}
	do("", "user", "remove", "bob")
	if code, _, errs := command("", false, "user", "remove", "alice", "--data-dir", dir); code != 1 || !strings.Contains(errs, accounts.ErrLastAdmin.Error()) {
		t.Errorf("the last administrator: %d, %q", code, errs)
	}
	if list, _ := bookOf(t, dir).List(); len(list) != 1 || list[0].Name != "alice" {
		t.Errorf("who is left: %+v", list)
	}
	print := strings.TrimSpace(do("", "fingerprint"))
	if again, err := (server.Place{Dir: dir}).Fingerprint(); err != nil || again != print || print == "" {
		t.Errorf("the fingerprint: %q, then %q, %v", print, again, err)
	}
}

func TestAServerCommandNobodyCanReadIsRefused(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"start"}, {"user"}, {"user", "list", "bob"}, {"user", "add"}, {"user", "add", "a", "b"}, {"user", "set", "bob"},
		{"fingerprint", "--role", "admin"}, {"--purge"}, {"user", "remove", "bob", "--password-stdin"}, {"--nothing"}, {"user", "add", "bob", "--off"},
	} {
		if code, out, errs := command("", true, append(args, "--data-dir", dir)...); code != 2 || out != "" || !strings.Contains(errs, "--help") {
			t.Errorf("%q: %d, %q, %q", args, code, out, errs)
		}
	}
	for _, args := range [][]string{{"install"}, {"uninstall"}} {
		if code, _, _ := command("", true, append(args, "--data-dir", dir)...); code != 2 {
			t.Errorf("%q takes no directory: the unit has its own", args)
		}
	}
	if code, out, _ := command("", true, "user", "--help"); code != 0 || !strings.Contains(out, "server user add NAME") {
		t.Errorf("the help: %d, %q", code, out)
	}
	if left, _ := os.ReadDir(dir); len(left) > 0 {
		t.Errorf("something was written: %v", left)
	}
}

// Two of them in one directory would be two supervisions and one set of credentials
// for everybody.
func TestAServerIsNotAnAccountsOwnSnmpLens(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"XDG_CONFIG_HOME", "HOME", "AppData"} {
		t.Setenv(v, home)
	}
	own, err := datadir.Default()
	if err != nil {
		t.Fatal(err)
	}
	if code, _, errs := command("", true, "--data-dir", own+string(filepath.Separator)); code != 1 || !strings.Contains(errs, "one of its own") {
		t.Errorf("%d, %q", code, errs)
	}
	if code, out, errs := command("", false, "user", "add", "alice", "--role", "admin"); code != 0 || !strings.Contains(out, filepath.Join(filepath.Dir(own), "SnmpLens-server")) {
		t.Errorf("a person's own: %d, %q, %q", code, out, errs)
	}
}
