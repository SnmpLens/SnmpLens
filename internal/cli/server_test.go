package cli

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/server"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/secrets"
)

// files are what comes with SnmpLens.
var files = app.Options{MIBs: os.DirFS("../.."), Presets: os.DirFS("../..")}

// command runs "SnmpLens server args" with in on its standard input.
func command(in string, read bool, args ...string) (code int, out, errs string) {
	var o, e bytes.Buffer
	c := serverCommand{files: files, in: strings.NewReader(in), out: &o, errs: &e, read: read}
	return c.run(args), o.String(), e.String()
}

// bookOf is the accounts of the server that keeps everything in dir.
func bookOf(t *testing.T, dir string) people { t.Helper(); return bookAt(t, server.Place{Dir: dir}) }

func bookAt(t *testing.T, p server.Place) people {
	t.Helper()
	book, err := peopleOf(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.db.Close() })
	return book
}

// did is what the record of a server says that commands did.
func did(t *testing.T, book people) []string {
	t.Helper()
	r, err := server.OpenRecord(book.db)
	if err != nil {
		t.Fatal(err)
	}
	list, err := r.Newest(team.RecordQuestion{})
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, d := range slices.Backward(list) {
		if d.Who != whoRuns() || d.From != team.CommandLine {
			t.Errorf("%+v is by nobody who runs commands", d)
		}
		said = append(said, d.What+" "+d.About)
	}
	return said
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
	made := func(in string, read, given bool) (people, string, error) {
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
	if out := do("", "user", "set", "bob", "--write=false", "--off"); !regexp.MustCompile(`bob +operator \(off\) +false +false`).MatchString(out) {
		t.Errorf("the list: %q", out)
	}
	if err := enters("bob", chosen); err != accounts.ErrDisabled {
		t.Errorf("switched off: %v", err)
	}
	book := bookOf(t, dir)
	var locked error
	for range accounts.FirstRules.Tries + 1 {
		_, locked = book.Try("alice", "")
	}
	if list := do("", "user", "list"); !errors.Is(locked, accounts.ErrLocked) || !regexp.MustCompile(`alice +admin \(locked\)`).MatchString(list) {
		t.Errorf("%v, and the list: %q", locked, list)
	}
	do("", "user", "unlock", "alice")
	if _, err := bookOf(t, dir).Try("alice", ""); err != nil {
		t.Errorf("opened: %v", err)
	}
	secret := accounts.NewCodeSecret()
	book = bookOf(t, dir)
	store, err := secrets.OpenIn(book.db, secrets.NewKey(), "a test")
	if err != nil {
		t.Fatal(err)
	}
	book.KeepsIn(store)
	if _, err := book.AddCode("alice", secret, saysCode(t, secret), "her telephone"); err != nil {
		t.Fatal(err)
	}
	if list := do("", "user", "factors", "alice"); !regexp.MustCompile(`code +her telephone +20`).MatchString(list) || !strings.Contains(list, "are left: 10\n") {
		t.Errorf("her factors: %q", list)
	}
	do("", "user", "factors", "alice", "--remove")
	if list := do("", "user", "factors", "alice"); list != "alice has no second factor.\n" {
		t.Errorf("her factors, once taken away: %q", list)
	}
	invited := regexp.MustCompile(`said again: ([a-z0-9-]{19})\n`).FindStringSubmatch(do("", "user", "invite", "alice"))
	if err := book.SetRules(func(r accounts.Rules) (accounts.Rules, error) { r.Known = true; return r, nil }); err != nil {
		t.Fatal(err)
	}
	if invited == nil || !errors.Is(book.LetsIn("alice", "a key", ""), accounts.ErrNotKnown) || book.LetsIn("alice", "a key", invited[1]) != nil {
		t.Errorf("the code that lets one in: %q", invited)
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
	want := []string{"account.add alice: admin", "account.add bob: reader, writes", "account.rights bob: operator, writes",
		"account.rights bob: operator, off", "account.unlock alice", "account.unfactor alice", "account.invite alice", "account.rights bob: operator", "account.password bob", "account.remove bob"}
	if said := did(t, bookOf(t, dir)); !slices.Equal(said, want) {
		t.Errorf("the record says %q", said)
	}
	print := strings.TrimSpace(do("", "fingerprint"))
	if again, err := (server.Place{Dir: dir}).Fingerprint(); err != nil || again != print || print == "" {
		t.Errorf("the fingerprint: %q, then %q, %v", print, again, err)
	}
}

// saysCode is what an application that was given secret says now.
func saysCode(t *testing.T, secret string) string {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	m := hmac.New(sha1.New, raw)
	_ = binary.Write(m, binary.BigEndian, time.Now().Unix()/30)
	sum := m.Sum(nil)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[sum[len(sum)-1]&0xf:])&0x7fffffff%1_000_000)
}

// A container is told whether its server answers, and until when it can: one that stopped,
// or whose directory is another's, is not well.
func TestAServerSaysThatItAnswers(t *testing.T) {
	dir := withAlice(t)
	s, err := server.Start(server.Options{Place: server.Place{Dir: dir}, Listen: "127.0.0.1:0", App: files})
	if err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(s.Stop)
	defer stop()
	at := s.Addr().String()
	until := time.Now().AddDate(10, 0, 0).Format(time.DateOnly)
	if code, out, errs := command("", false, "check", "--data-dir", dir); code != 0 || errs != "" || !strings.Contains(out, "answers on "+at) || !strings.Contains(out, until) {
		t.Errorf("it is well: %d, %q, %q", code, out, errs)
	}
	if err := os.WriteFile(filepath.Join(dir, server.ListenFile), []byte(strings.Replace(at, "127.0.0.1", "0.0.0.0", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envDir, dir)
	if code, out, errs := command("", false, "check"); code != 0 || !strings.Contains(out, "answers on localhost:") {
		t.Errorf("one that listens on every address, named by its environment: %d, %q, %q", code, out, errs)
	}
	other, nowhere := t.TempDir(), filepath.Join(t.TempDir(), "nowhere")
	for _, d := range []string{other, nowhere} {
		if code, out, errs := command("", false, "check", "--data-dir", d); code != 1 || out != "" || errs == "" {
			t.Errorf("another directory: %d, %q, %q", code, out, errs)
		}
	}
	if left, _ := os.ReadDir(other); len(left) > 0 {
		t.Errorf("asking wrote something: %v", left)
	}
	if notThere(nowhere) == nil {
		t.Error("asking made the directory")
	}
	stop()
	if code, out, errs := command("", false, "check", "--data-dir", dir); code != 1 || out != "" || errs == "" {
		t.Errorf("once stopped: %d, %q, %q", code, out, errs)
	}
}

func TestAServerCommandNobodyCanReadIsRefused(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"start"}, {"user"}, {"user", "list", "bob"}, {"user", "add"}, {"user", "add", "a", "b"}, {"user", "set", "bob"},
		{"fingerprint", "--role", "admin"}, {"--purge"}, {"key"}, {"key", "change", "it"}, {"backup"}, {"database", "use"}, {"database", "file"}, {"restore", "a", "b"}, {"user", "remove", "bob", "--password-stdin"}, {"--nothing"}, {"user", "add", "bob", "--off"},
	} {
		if code, out, errs := command("", true, append(args, "--data-dir", dir)...); code != 2 || out != "" || !strings.Contains(errs, "--help") {
			t.Errorf("%q: %d, %q, %q", args, code, out, errs)
		}
	}
	for _, args := range [][]string{{"install"}, {"uninstall"}, {"key", "seal"}} {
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

// What looks like a variable of the server and is none is found, but for what Kubernetes
// says of a service called snmplens.
func TestAVariableTypedWrongIsFound(t *testing.T) {
	got := misnamed([]string{"SNMPLENS_DATABASE=x", "SNMPLENS_DATABSE=x", "SNMPLENS_PORT=tcp://10.0.0.1:7161", "HOME=/root",
		"SNMPLENS_SERVICE_HOST=10.0.0.1", "SNMPLENS_DATABASE_PORT_5432_TCP=x", "SNMPLENS_KEY=secret=x", "SNMPLENS_PORTS=1"})
	if want := []string{"SNMPLENS_DATABSE", "SNMPLENS_KEY", "SNMPLENS_PORTS"}; !slices.Equal(got, want) {
		t.Errorf("found %v, not %v", got, want)
	}
	t.Setenv("SNMPLENS_DATABSE", "postgres://elsewhere")
	if code, _, errs := command("", false, "user", "list", "--data-dir", t.TempDir()); code != 0 || !strings.Contains(errs, "SNMPLENS_DATABSE is in the environment") {
		t.Errorf("a command says nothing of it: %d, %q", code, errs)
	}
	_, help, _ := command("", false, "--help")
	for _, name := range variables {
		if !strings.Contains(help, name) {
			t.Errorf("the help says nothing of %s", name)
		}
	}
}
