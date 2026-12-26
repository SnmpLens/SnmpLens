package server

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

const sysLocation = "1.3.6.1.2.1.1.6.0"

func opened(t *testing.T, p Place) *database.DB {
	t.Helper()
	db, err := p.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func file(t *testing.T, name, holds string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(holds), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The key is in a file of the directory, unless it is given: another is never made in the
// place of one that was lost, which would lose what it sealed without a word.
func TestTheKeyOfTheIdentifiers(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	p := Place{Dir: t.TempDir(), Database: dbtest.Address(t)}
	db := opened(t, p)
	s, err := p.Secrets(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("a", "the secret"); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(p.Dir, SecretsKeyFile)
	raw, err := os.ReadFile(kept)
	if err != nil {
		t.Fatal(err)
	}
	if at, err := os.Stat(kept); err != nil || runtime.GOOS != "windows" && at.Mode().Perm() != 0o600 {
		t.Errorf("the key's file is %v, %v", at.Mode(), err)
	}
	reads := func(p Place) error {
		s, err := p.Secrets(db)
		if err != nil {
			return err
		}
		if v, err := s.Get("a"); v != "the secret" || err != nil {
			t.Errorf("%q, %v", v, err)
		}
		return nil
	}
	if err := reads(p); err != nil {
		t.Errorf("at the next start: %v", err)
	}

	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	given := p
	if err := os.Remove(kept); err != nil {
		t.Fatal(err)
	}
	if err := reads(p); err == nil || !strings.Contains(err.Error(), "put "+kept+" back") {
		t.Errorf("one that was lost: %v", err)
	}
	for _, as := range []string{string(raw), hex.EncodeToString(key) + "\n", base64.RawStdEncoding.EncodeToString(key)} {
		given.Key = file(t, "key", as)
		if err := reads(given); err != nil {
			t.Errorf("given as %q: %v", as, err)
		}
	}
	for _, as := range []string{"", "a passphrase somebody chose", hex.EncodeToString(key[1:]), base64.StdEncoding.EncodeToString(append(key, 0))} {
		given.Key = file(t, "key", as)
		if err := reads(given); err == nil || errors.Is(err, secrets.ErrOtherKey) {
			t.Errorf("given as %q: %v", as, err)
		}
	}
	given.Key = file(t, "key", hex.EncodeToString(secrets.NewKey()))
	if err := reads(given); !errors.Is(err, secrets.ErrOtherKey) {
		t.Errorf("another: %v", err)
	}
	given.Key = filepath.Join(t.TempDir(), "nothing")
	if err := reads(given); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file that is not there: %v", err)
	}
	t.Setenv("CREDENTIALS_DIRECTORY", filepath.Dir(file(t, KeyCredential, string(raw))))
	if err := reads(p); err != nil {
		t.Errorf("given by systemd: %v", err)
	}
	if left, _ := os.ReadDir(p.Dir); len(left) != 0 {
		t.Errorf("a key that was given is written: %v", left)
	}
}

func TestWhereTheDatabaseIs(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	const at, other = "postgres://snmplens:secret@db/snmplens", "postgres://snmplens:secret@elsewhere/snmplens"
	p := Place{Dir: t.TempDir()}
	is := func(want string) {
		t.Helper()
		if got, err := p.address(); got != want || err != nil {
			t.Errorf("%q, %v", got, err)
		}
	}
	is(filepath.Join(p.Dir, DatabaseFile))
	kept := filepath.Join(p.Dir, AddressFile)
	if err := os.WriteFile(kept, []byte(at+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	is(at)
	t.Setenv("CREDENTIALS_DIRECTORY", filepath.Dir(file(t, AddressCredential, other)))
	is(other)
	p.Database = at
	is(at)

	// Read as anything else, it would be a new database with nobody in it.
	p.Database = ""
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	for _, holds := range []string{"", "snmplens@db", "mysql://db/snmplens"} {
		if err := os.WriteFile(kept, []byte(holds), 0o600); err != nil {
			t.Fatal(err)
		}
		if at, err := p.address(); err == nil {
			t.Errorf("%q is read as %q", holds, at)
		}
	}
}

// Two servers on one database would ask every device twice, and send every alert twice.
func TestTwoServersDoNotWorkFromOneDatabase(t *testing.T) {
	at := dbtest.Postgres(t)
	p := Place{Dir: t.TempDir(), Database: at}
	book, err := accounts.Open(opened(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if err := book.Add("alice", password, accounts.Rights{Role: admin}); err != nil {
		t.Fatal(err)
	}
	first, err := Start(Options{Place: p, Listen: "127.0.0.1:0", App: files})
	if err != nil {
		t.Fatal(err)
	}
	second := Options{Place: Place{Dir: t.TempDir(), Database: at, Key: filepath.Join(p.Dir, SecretsKeyFile)}, Listen: "127.0.0.1:0", App: files}
	if s, err := Start(second); !errors.Is(err, database.ErrHeld) {
		t.Errorf("the second: %v", err)
		if err == nil {
			s.Stop()
		}
	}
	id := first.id
	first.Stop()
	// Its directory is another, and it is the same server.
	s, err := Start(second)
	if err != nil {
		t.Fatalf("once the first has stopped: %v", err)
	}
	if s.id != id {
		t.Errorf("it is another server, %s and not %s", s.id, id)
	}
	s.Stop()
}

// What brings a window back may have been copied: from another place than the last, it is
// written down as somebody coming in.
func TestComingBackFromAnotherPlaceIsWritten(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}})
	alice := r.come("alice")
	back := func() {
		t.Helper()
		by := r.at("alice")
		by.Password, by.Token = "", alice.Token
		c, _, err := by.Come(t.Context(), "v2.0.0", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}
	signedIn := func() int {
		return len(written(t, r.record, func(d Done) bool { return d.What == didSignIn && d.Who == "alice" }))
	}
	back()
	if n := signedIn(); n != 1 {
		t.Errorf("coming back from the same place is written: %d", n)
	}
	a, err := r.Server.book.Get("alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Server.book.Used(a.Tokens[0], "10.9.8.7"); err != nil {
		t.Fatal(err)
	}
	back()
	back()
	if n := signedIn(); n != 2 {
		t.Errorf("coming in and back from another place is written %d times", n)
	}
	if a, err = r.Server.book.Get("alice"); err != nil || a.Tokens[0].Place != "127.0.0.1" {
		t.Errorf("%+v, %v", a.Tokens, err)
	}
}

// While its database does not answer, a server says so to whoever changes something, and
// does nothing that it could not write down; what is only asked is answered.
func TestWithoutItsDatabaseAServerChangesNothing(t *testing.T) {
	at, wire := dbtest.Wired(t)
	r := serveIn(t, Place{Dir: t.TempDir(), Database: at}, map[string]accounts.Rights{"alice": {Role: admin, Writes: true}, "bob": {Role: reader}})
	dev := simtest.Start(t, simulator.Device{WriteCommunity: "private", Location: "Paris"})
	r.targets("private", dev.Target()+" # Core")
	alice, bob := r.come("alice"), r.come("bob")
	name := func(as string) error {
		return alice.ask("TeamChange", []any{"settings", []team.Edit{{
			Path: []team.Step{{Field: "targets"}, {Element: dev.Target()}}, Value: json.RawMessage(strconv.Quote(dev.Target() + " # " + as)),
		}}})
	}
	location := func() string {
		t.Helper()
		var said json.RawMessage
		if err := bob.ask("DeviceMany", []any{team.DeviceQuestion{Target: dev.Target()}, []string{sysLocation}}, &said); err != nil {
			t.Fatalf("a device is not asked: %v", err)
		}
		return string(said)
	}
	set := func() error {
		var said team.DeviceAnswer
		err := alice.ask("DeviceSet", []any{team.DeviceQuestion{Target: dev.Target()}, team.DeviceWrite{Vars: []snmp.SetVar{{Oid: sysLocation, Type: "string", Value: "Lyon"}}}}, &said)
		if err == nil && said.Error != "" {
			err = errors.New(said.Error)
		}
		return err
	}
	away := func(what string, err error) {
		t.Helper()
		if engine.CodeOf(err) != database.ErrAway.ErrorCode() {
			t.Errorf("%s: %v", what, err)
		}
	}
	if err := name("Before"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bob is told", func() bool { return bob.hears("Before") })

	wire.Cut()
	eventually(t, "it is noticed", func() bool {
		return engine.CodeOf(name("Meanwhile")) == database.ErrAway.ErrorCode() && r.db.Answers() != nil
	})
	away("a target is named", name("Meanwhile"))
	away("a device is written to", set())
	if at := location(); !strings.Contains(at, "Paris") {
		t.Errorf("a device was written to, and nothing says by whom: %s", at)
	}
	if err := alice.ask("Accounts", nil, new([]accounts.Account)); err != nil {
		t.Errorf("who is there is not known any more: %v", err)
	}

	wire.Mend()
	eventually(t, "it is back", func() bool { return name("After") == nil })
	eventually(t, "bob is told of it", func() bool { return bob.hears("After") })
	if bob.hears("Meanwhile") {
		t.Error("what was not kept was told")
	}
	if err := set(); err != nil || !strings.Contains(location(), "Lyon") {
		t.Errorf("once it is back: %v", err)
	}
}
