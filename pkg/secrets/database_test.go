package secrets

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
)

func TestSecretsAreSealedInTheDatabase(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		if n, err := Sealed(db); n != 0 || err != nil {
			t.Errorf("of a database that never had any: %d, %v", n, err)
		}
		key := NewKey()
		s, err := OpenIn(db, key, "a test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get("sink/1/secret"); !errors.Is(err, ErrNotFound) {
			t.Errorf("one that is not there: %v", err)
		}
		const secret = "très secret\x00 et plus"
		if err := s.Set("sink/1/secret", secret); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(s.Set("sink/1/secret", secret+"!"), s.Set("sink/1/secret", secret), s.Set("sink/2/secret", "another")); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Get("sink/1/secret"); got != secret || err != nil {
			t.Errorf("%q, %v", got, err)
		}
		var kept []byte
		if err := db.QueryRow(`SELECT sealed FROM secrets WHERE ref = 'sink/1/secret'`).Scan(&kept); err != nil || bytes.Contains(kept, []byte("secret")) {
			t.Errorf("the database holds %q, %v", kept, err)
		}
		if err := s.Set("sink/3/secret", strings.Repeat("x", MaxSecretLen+1)); !errors.Is(err, ErrTooLong) {
			t.Errorf("one that is too long: %v", err)
		}

		// Whoever may write in the database cannot have one opened as another.
		if _, err := db.Exec(`UPDATE secrets SET sealed = ? WHERE ref = 'sink/2/secret'`, kept); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Get("sink/2/secret"); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("one in the place of another: %q, %v", got, err)
		}
		if err := s.Set("sink/2/secret", "another"); err != nil {
			t.Fatal(err)
		}

		if n, err := Sealed(db); n != 2 || err != nil {
			t.Errorf("%d are kept, %v", n, err)
		}
		if _, err := OpenIn(db, NewKey(), ""); !errors.Is(err, ErrOtherKey) {
			t.Errorf("with another key: %v", err)
		}
		again, err := OpenIn(db, key, "")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := again.Get("sink/1/secret"); got != secret || err != nil {
			t.Errorf("opened again: %q, %v", got, err)
		}
		if err := again.Delete("sink/1/secret"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get("sink/1/secret"); !errors.Is(err, ErrNotFound) {
			t.Errorf("one that was deleted: %v", err)
		}
	})
}

func TestManySecretsAreReadAndWrittenAtOnce(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		s, err := OpenIn(db, NewKey(), "")
		if err != nil {
			t.Fatal(err)
		}
		values, refs := map[string]string{}, []string{"of nobody"}
		for i := range 2*atOnce + 7 {
			ref := SimulatorDeviceRef(fmt.Sprint(i))
			refs, values[ref] = append(refs, ref), fmt.Sprint("secret ", i)
		}
		if err := SetMany(s, values); err != nil {
			t.Fatal(err)
		}
		got, err := GetMany(s, refs)
		if err != nil || len(got) != len(values) {
			t.Fatalf("%d of %d, %v", len(got), len(values), err)
		}
		for ref, v := range values {
			if got[ref] != v {
				t.Errorf("%s: %q", ref, got[ref])
			}
		}
		if got, err := GetMany(s, nil); len(got) != 0 || err != nil {
			t.Errorf("of nothing: %v, %v", got, err)
		}
	})
}

// Another key takes the place of the one there was, for everything or for nothing.
func TestTheKeyIsChanged(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		was, is := NewKey(), NewKey()
		s, err := OpenIn(db, was, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(s.Set("sink/1/secret", "one"), s.Set("sink/2/secret", "two")); err != nil {
			t.Fatal(err)
		}
		if _, err := Reseal(db, is, NewKey()); !errors.Is(err, ErrOtherKey) {
			t.Errorf("with a key that is not the one: %v", err)
		}
		if n, err := Reseal(db, was, is); n != 2 || err != nil {
			t.Fatalf("%d are sealed again, %v", n, err)
		}
		if _, err := OpenIn(db, was, ""); !errors.Is(err, ErrOtherKey) {
			t.Errorf("the key there was still opens it: %v", err)
		}
		again, err := OpenIn(db, is, "")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := again.Get("sink/2/secret"); got != "two" || err != nil {
			t.Errorf("%q, %v", got, err)
		}
		// One that cannot be opened: nothing is changed.
		if _, err := db.Exec(`UPDATE secrets SET sealed = ? WHERE ref = 'sink/2/secret'`, []byte("somebody wrote here")); err != nil {
			t.Fatal(err)
		}
		if _, err := Reseal(db, is, was); err == nil {
			t.Error("what cannot be opened was sealed again")
		}
		if got, err := again.Get("sink/1/secret"); got != "one" || err != nil {
			t.Errorf("after a change that failed: %q, %v", got, err)
		}
	})
}
