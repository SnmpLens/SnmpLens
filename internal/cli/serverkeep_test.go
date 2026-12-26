package cli

import (
	"bytes"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/server"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
)

const chosen = "correct horse battery"

// withAlice is the directory of a server alice has an account on.
func withAlice(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if code, _, errs := command(chosen+"\n", false, "user", "add", "alice", "--role", "admin", "--password-stdin", "--data-dir", dir); code != 0 {
		t.Fatal(errs)
	}
	return dir
}

func aliceEnters(t *testing.T, p server.Place) {
	t.Helper()
	if _, err := bookAt(t, p).Enter("alice", chosen); err != nil {
		t.Errorf("alice: %v", err)
	}
}

func TestABackupFromTheCommandLine(t *testing.T) {
	dir, out := withAlice(t), t.TempDir()
	file := filepath.Join(out, "backup")
	code, said, errs := command("", true, "backup", file, "--data-dir", dir)
	m := regexp.MustCompile(`said again: ([a-z0-9-]{23})\n`).FindStringSubmatch(said)
	if code != 0 || m == nil {
		t.Fatalf("%d, %q, %q", code, said, errs)
	}
	if at, err := os.Stat(file); err != nil || at.Mode().Perm()&0o077 != 0 && filepath.Separator == '/' {
		t.Errorf("others may read it: %v, %v", at, err)
	}
	if code, _, errs := command("", true, "backup", file, "--data-dir", dir); code != 1 || !errors.Is(notThere(file), nil) {
		t.Errorf("a backup is written over: %d, %q", code, errs)
	}

	to := t.TempDir()
	if code, said, errs := command(m[1]+"\n", false, "restore", file, "--password-stdin", "--data-dir", to); code != 0 || !strings.Contains(said, "as it was on 20") {
		t.Fatalf("%d, %q, %q", code, said, errs)
	}
	aliceEnters(t, server.Place{Dir: to})
	if code, _, errs := command(m[1]+"\n", false, "restore", file, "--password-stdin", "--data-dir", to); code != 1 || !strings.Contains(errs, server.ErrTaken.Error()) {
		t.Errorf("over a server: %d, %q", code, errs)
	}
	if said := did(t, bookOf(t, dir)); len(said) != 2 || said[1] != "server.backup "+file {
		t.Errorf("the record says %q", said)
	}

	// By a script: its passphrase in a file, itself on the standard output, and back from the
	// standard input.
	phrase := filepath.Join(out, "phrase")
	if err := os.WriteFile(phrase, []byte("a passphrase of a script\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := command("", false, "backup", "-", "--data-dir", dir); code != 1 || !strings.Contains(errs, envPassphrase) {
		t.Errorf("with no passphrase: %d, %q", code, errs)
	}
	t.Setenv(envPassphrase, phrase)
	code, piped, errs := command("", false, "backup", "-", "--without-readings", "--data-dir", dir)
	if code != 0 || !strings.Contains(errs, "is not in it") {
		t.Fatalf("%d, %q", code, errs)
	}
	to = t.TempDir()
	if code, _, errs := command(piped, false, "restore", "-", "--data-dir", to); code != 0 {
		t.Fatalf("%d, %q", code, errs)
	}
	aliceEnters(t, server.Place{Dir: to})

	// What fails leaves no file, and what is asked for is.
	if code, _, _ := command("", true, "backup", filepath.Join(out, "none"), "--data-dir", t.TempDir()); code != 1 || notThere(filepath.Join(out, "none")) == nil {
		t.Errorf("a server that is not there is backed up: %d", code)
	}
	os.Unsetenv(envPassphrase)
	to = t.TempDir()
	var o, e bytes.Buffer
	c := serverCommand{in: strings.NewReader(""), out: &o, errs: &e, ask: func(string) (string, error) { return m[1], nil }}
	if code := c.run([]string{"restore", file, "--data-dir", to}); code != 0 {
		t.Errorf("%d, %q", code, e.String())
	}
	aliceEnters(t, server.Place{Dir: to})
}

func notThere(file string) error { _, err := os.Stat(file); return err }

func TestAServerIsGivenAnotherDatabase(t *testing.T) {
	dir := withAlice(t)
	if code, out, errs := command("", true, "database", "--data-dir", dir); code != 0 || !strings.Contains(out, "SQLite 3.") || !strings.Contains(out, "1 account(s)") || !strings.Contains(out, "the accounts") {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	full := dbtest.Postgres(t)
	u, err := url.Parse(full)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	u.User = url.User(u.User.Username())
	bare := u.String()

	if code, _, errs := command("", true, "database", "use", full, "--data-dir", dir); code != 1 || strings.Contains(errs, password) || !strings.Contains(errs, "--password-stdin") {
		t.Errorf("a password everybody may read: %d, %q", code, errs)
	}
	// One that is given in the environment, and holds nobody, is not a new server's.
	t.Setenv(envDatabase, full)
	if code, _, errs := command("", true, "--data-dir", dir); code != 1 || !strings.Contains(errs, "server database use") || !strings.Contains(errs, server.DatabaseFile) {
		t.Errorf("a server is left behind: %d, %q", code, errs)
	}
	os.Unsetenv(envDatabase)

	code, out, errs := command(password+"\n", true, "database", "use", bare, "--password-stdin", "--data-dir", dir)
	if code != 0 || !strings.Contains(out, "is copied") || strings.Contains(out+errs, password) {
		t.Fatalf("%d, %q, %q", code, out, errs)
	}
	aliceEnters(t, server.Place{Dir: dir})
	if db := bookOf(t, dir).db; db.Kind() != database.Postgres {
		t.Errorf("it works from %s", db)
	}
	if code, out, errs := command("", true, "database", "--data-dir", dir); code != 0 || !strings.Contains(out, "PostgreSQL") || !strings.Contains(out, "in the clear") {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	if code, _, errs := command("", true, "database", "use", "file", "--data-dir", dir); code != 0 {
		t.Fatal(errs)
	}

	// The environment's own, with its password in a file, and nothing of it in the directory.
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte(password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envDatabase, bare)
	t.Setenv(envDatabasePassword, file)
	if code, _, errs := command("", true, "database", "use", "--data-dir", dir); code != 1 || !strings.Contains(errs, "--no-copy") {
		t.Errorf("both hold a server: %d, %q", code, errs)
	}
	if code, _, errs := command("", true, "database", "use", "--no-copy", "--data-dir", dir); code != 0 {
		t.Fatal(errs)
	}
	aliceEnters(t, server.Place{Dir: dir, Database: bare, Password: password})
	if _, err := os.Stat(filepath.Join(dir, server.AddressFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the address is in the directory: %v", err)
	}
}

func TestTheKeyFromTheCommandLine(t *testing.T) {
	dir := withAlice(t)
	if code, out, errs := command("", true, "key", "forget", "--data-dir", dir); code != 0 || !strings.Contains(out, "keeps no identifiers") {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	if code, out, errs := command("", true, "key", "change", "--data-dir", dir); code != 0 || !strings.Contains(out, server.SecretsKeyFile+".old") {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	file := filepath.Join(t.TempDir(), "backup")
	if code, _, errs := command("a passphrase that is long\n", false, "backup", file, "--password-stdin", "--data-dir", dir); code != 0 {
		t.Fatal(errs)
	}
	if code, _, errs := command("another that is long\n", false, "key", "restore", file, "--password-stdin", "--data-dir", dir); code != 1 || !strings.Contains(errs, "passphrase") {
		t.Errorf("%d, %q", code, errs)
	}
	if code, _, errs := command("a passphrase that is long\n", false, "key", "restore", file, "--password-stdin", "--data-dir", dir); code != 1 || !strings.Contains(errs, "holds no key") {
		t.Errorf("the backup of a server that keeps no identifiers: %d, %q", code, errs)
	}
	given := filepath.Join(t.TempDir(), "given")
	if err := os.WriteFile(given, server.NewKeyFile(), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envKey, given)
	if code, _, errs := command("", true, "key", "change", "--data-dir", dir); code != 1 || !strings.Contains(errs, given+".old") {
		t.Errorf("one that is given: %d, %q", code, errs)
	}
	if said := did(t, bookOf(t, dir)); !slices.Equal(said, []string{"account.add alice: admin", "server.backup " + file}) {
		t.Errorf("the record says %q", said)
	}
}
