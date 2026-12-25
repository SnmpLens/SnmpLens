package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnAccountLetsInWithItsPasswordAlone(t *testing.T) {
	dir := t.TempDir()
	b := Open(dir)
	if empty, err := b.Empty(); !empty || err != nil {
		t.Fatalf("a new server: %v %v", empty, err)
	}
	if err := b.Set("Alice", Operator, "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if role, err := b.Enter("alice", "correct horse battery"); role != Operator || err != nil {
		t.Errorf("alice: %v %v", role, err)
	}
	for _, c := range [][2]string{{"alice", "correct horse"}, {"bob", "correct horse battery"}, {"", ""}} {
		if role, err := b.Enter(c[0], c[1]); role != "" || !errors.Is(err, ErrRefused) {
			t.Errorf("%q with %q: %v %v", c[0], c[1], role, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "accounts.json"))
	if err != nil || strings.Contains(string(raw), "horse") {
		t.Errorf("the file holds the password, or cannot be read: %v", err)
	}
	for _, bad := range []error{b.Set("al ice", Reader, "correct horse battery"), b.Set("bob", "root", "correct horse battery"), b.Set("bob", Reader, "short")} {
		if bad == nil {
			t.Error("an account that cannot be was made")
		}
	}
}

func TestARoleCoversThoseBelowIt(t *testing.T) {
	if !Admin.Covers(Operator) || !Operator.Covers(Reader) || Reader.Covers(Operator) || Role("").Covers(Reader) || Role("root").Covers(Reader) {
		t.Error("the roles are not in order")
	}
}
