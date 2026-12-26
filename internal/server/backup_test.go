package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/backup"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/secrets"
)

const phrase = "a passphrase for a test"

func backupOf(t *testing.T, p Place, readings bool) []byte {
	t.Helper()
	p.Version = "v2.0.0"
	var out bytes.Buffer
	if _, err := p.Backup(t.Context(), &out, "a file", phrase, readings); err != nil {
		t.Fatal(err)
	}
	if left := halves(t, p.Dir); len(left) > 0 {
		t.Errorf("it leaves %v", left)
	}
	return out.Bytes()
}

func restored(t *testing.T, p Place, from []byte) Restored {
	t.Helper()
	r, err := p.Restore(t.Context(), bytes.NewReader(from), phrase, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if left := halves(t, p.Dir); len(left) > 0 {
		t.Errorf("it leaves %v", left)
	}
	return r
}

func halves(t *testing.T, dir string) []string {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(dir, beside+"*"))
	if err != nil {
		t.Fatal(err)
	}
	return left
}

// A backup comes back whole, on another computer and in a database of either kind.
func TestABackupComesBack(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	places := map[string]func(t *testing.T) Place{
		"SQLite":     func(t *testing.T) Place { return Place{Dir: t.TempDir()} },
		"PostgreSQL": func(t *testing.T) Place { return Place{Dir: t.TempDir(), Database: dbtest.Postgres(t)} },
	}
	for name, from := range places {
		t.Run("of "+name, func(t *testing.T) {
			p := from(t)
			was := lived(t, p)
			whole, light := backupOf(t, p, true), backupOf(t, p, false)
			if did := commandsOn(t, opened(t, p)); did != " server.backup: a file\n server.backup: a file" {
				t.Errorf("the record says %q", did)
			}
			for _, secret := range []string{"alice", "SQLite", "secrets.key"} {
				if bytes.Contains(whole, []byte(secret)) {
					t.Errorf("%q is in it in the clear", secret)
				}
			}
			for other, to := range places {
				t.Run("in "+other, func(t *testing.T) {
					q := to(t)
					r := restored(t, q, whole)
					if r.AppVersion != "v2.0.0" || !r.Certificate {
						t.Errorf("%+v", r)
					}
					db := opened(t, q)
					if did := commandsOn(t, db); did != " server.restore: "+r.CreatedAt {
						t.Errorf("the record says %q", did)
					}
					db.Close()
					for table, is := range keeps(t, q) {
						if was[table] != is {
							t.Errorf("%s was %v\nand is %v", table, was[table], is)
						}
					}
					if a, b := printOf(t, p), printOf(t, q); a != b {
						t.Errorf("its certificate is %s and was %s", b, a)
					}
					if _, err := q.Restore(t.Context(), bytes.NewReader(whole), phrase, func(int64) {}); !errors.Is(err, ErrTaken) {
						t.Errorf("over a server: %v", err)
					}

					// Where there is a key already, it is the one that serves.
					q = to(t)
					own := secrets.NewKey()
					if err := writeKey(filepath.Join(q.Dir, SecretsKeyFile), own); err != nil {
						t.Fatal(err)
					}
					restored(t, q, light)
					is := keeps(t, q)
					if is["readings"] != "" || is["sessions"] != was["sessions"] || is["accounts"] != was["accounts"] {
						t.Errorf("without its readings it holds %v", is)
					}
					if with, err := sealedWith(opened(t, q), keyAt{is: own}); with == nil || err != nil {
						t.Errorf("the identifiers are not sealed with the key there is: %v", err)
					}
				})
			}
		})
	}
}

func printOf(t *testing.T, p Place) string {
	t.Helper()
	print, err := p.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	return print
}

// A backup is made while the server runs, and somebody who was signed in is at the server
// that comes back.
func TestABackupOfAServerThatRuns(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}})
	r.targets("public", "10.0.0.1 # Core")
	alice := r.come("alice")
	made := backupOf(t, r.place, true)
	if err := alice.ask("TeamChange", []any{"settings", []team.Edit{{
		Path: []team.Step{{Field: "targets"}, {Element: "10.0.0.1"}}, Value: []byte(`"10.0.0.1 # Later"`)}}}); err != nil {
		t.Errorf("after a backup: %v", err)
	}

	p := Place{Dir: t.TempDir(), Database: dbtest.Address(t)}
	restored(t, p, made)
	again := serveIn(t, p, nil)
	if list := again.life.Targets().List; len(list) != 1 || list[0].Label != "Core" {
		t.Errorf("its targets are %+v", list)
	}
	if again.id != r.id || again.Fingerprint() != r.Fingerprint() {
		t.Errorf("it is another server: %s, and was %s", again.id, r.id)
	}
	again.come("alice")
}

func TestABackupThatCannotComeBack(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	p := Place{Dir: t.TempDir()}
	lived(t, p)
	made := backupOf(t, p, true)
	q := Place{Dir: t.TempDir()}
	refused := func(what string, from []byte, passphrase string, is func(error) bool) {
		t.Helper()
		if _, err := q.Restore(t.Context(), bytes.NewReader(from), passphrase, func(int64) {}); err == nil || !is(err) {
			t.Errorf("%s: %v", what, err)
		}
		if left := halves(t, q.Dir); len(left) > 0 {
			t.Errorf("%s leaves %v", what, left)
		}
		db := opened(t, q)
		defer db.Close()
		if yes, err := serves(db); yes || err != nil {
			t.Errorf("%s left a server: %v", what, err)
		}
		if _, err := os.Stat(filepath.Join(q.Dir, SecretsKeyFile)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s left a key", what)
		}
	}
	as := func(want error) func(error) bool { return func(err error) bool { return errors.Is(err, want) } }
	refused("another passphrase", made, "not the passphrase", as(backup.ErrPassphrase))
	refused("one cut short", made[:len(made)-100], phrase, func(err error) bool {
		// One of a single piece is not told from one of another passphrase.
		return errors.Is(err, backup.ErrDamaged) || errors.Is(err, backup.ErrPassphrase)
	})
	var other bytes.Buffer
	w, err := backup.Seal(&other, phrase, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("no archive")); err != nil {
		t.Fatal(err)
	}
	w.Close()
	refused("something else that is sealed", other.Bytes(), phrase, func(error) bool { return true })

	// The key is lost, and its backup would open nothing.
	if err := os.Remove(filepath.Join(p.Dir, SecretsKeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Backup(t.Context(), &other, "", phrase, true); err == nil || !strings.Contains(err.Error(), "put "+filepath.Join(p.Dir, SecretsKeyFile)+" back") {
		t.Errorf("without its key: %v", err)
	}
	// What a program that is not this one left of its database is not taken for one.
	newer := Place{Dir: t.TempDir(), Database: dbtest.Address(t)}
	lived(t, newer)
	db := opened(t, newer)
	if _, err := db.Exec(`INSERT INTO schema_migrations (part, version, name, applied_at, app, breaks) VALUES ('server', 99, 'later', '2027-01-01T00:00:00Z', 'v3.0.0', 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := newer.Backup(t.Context(), &other, "", phrase, true); err == nil || !strings.Contains(err.Error(), "by a later version") {
		t.Errorf("of a later version: %v", err)
	}
}

// Whoever asked for a backup, or for one to come back, stops it: nothing is left of it.
func TestABackupIsStopped(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	for _, p := range []Place{{Dir: t.TempDir()}, {Dir: t.TempDir(), Database: dbtest.Address(t)}} {
		lived(t, p)
		made := backupOf(t, p, true)
		over, stop := context.WithCancel(t.Context())
		stop()
		if _, err := p.Backup(over, io.Discard, "", phrase, true); !errors.Is(err, context.Canceled) {
			t.Errorf("before the copy: %v", err)
		}
		late, stop := context.WithCancel(t.Context())
		if _, err := p.Backup(late, writes(func([]byte) { stop() }), "", phrase, true); !errors.Is(err, context.Canceled) {
			t.Errorf("once it is written: %v", err)
		}
		q := Place{Dir: t.TempDir()}
		if _, err := q.Restore(over, bytes.NewReader(made), phrase, func(int64) {}); !errors.Is(err, context.Canceled) {
			t.Errorf("one that comes back: %v", err)
		}
		if left := slices.Concat(halves(t, p.Dir), halves(t, q.Dir)); len(left) > 0 {
			t.Errorf("it leaves %v", left)
		}
		restored(t, q, made)
	}
}

type writes func([]byte)

func (w writes) Write(b []byte) (int, error) { w(b); return len(b), nil }
