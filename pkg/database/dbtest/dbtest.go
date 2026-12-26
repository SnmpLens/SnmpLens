// Package dbtest gives a test a database of its own: a file in its directory or, when
// SNMPLENS_TEST_POSTGRES is the address of a PostgreSQL server, a schema there that goes
// with the test. The same tests are run on both.
//
//	docker run -d --rm -p 127.0.0.1:5433:5432 -e POSTGRES_PASSWORD=test postgres:17-alpine
//	SNMPLENS_TEST_POSTGRES='postgres://postgres:test@127.0.0.1:5433/postgres' go test ./pkg/storage
package dbtest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/pkg/database"
)

// Server is the address of the PostgreSQL server the tests run on, "" for SQLite.
func Server() string { return os.Getenv("SNMPLENS_TEST_POSTGRES") }

// Address is where a database of the test's own is, empty.
func Address(t testing.TB) string {
	t.Helper()
	if at := Server(); at != "" {
		return schema(t, at)
	}
	// A space, and a directory that is not there yet: a person's may have either.
	return filepath.Join(t.TempDir(), "SnmpLens data", "test.db")
}

// Open opens a database of the test's own, closed at its end.
func Open(t testing.TB) *database.DB { return open(t, Address(t)) }

func open(t testing.TB, address string) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// Each runs a test on SQLite, and on PostgreSQL when there is one.
func Each(t *testing.T, test func(t *testing.T, db *database.DB)) {
	t.Run("SQLite", func(t *testing.T) { test(t, open(t, filepath.Join(t.TempDir(), "test.db"))) })
	t.Run("PostgreSQL", func(t *testing.T) { test(t, open(t, Postgres(t))) })
}

// Postgres is the address of an empty schema of the test's own, which is skipped where there
// is no server.
func Postgres(t testing.TB) string {
	t.Helper()
	at := Server()
	if at == "" {
		t.Skip("SNMPLENS_TEST_POSTGRES names no PostgreSQL server")
	}
	return schema(t, at)
}

func schema(t testing.TB, at string) string {
	t.Helper()
	name := "test_" + strings.ToLower(rand.Text()[:16])
	run := func(statement string) {
		db, err := database.Open(context.Background(), at)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE SCHEMA "` + name + `"`)
	t.Cleanup(func() { run(`DROP SCHEMA "` + name + `" CASCADE`) })
	u, err := url.Parse(at)
	if err != nil {
		t.Fatal("SNMPLENS_TEST_POSTGRES is no address")
	}
	u.RawQuery = strings.TrimPrefix(u.RawQuery+"&search_path="+name, "&")
	return u.String()
}
