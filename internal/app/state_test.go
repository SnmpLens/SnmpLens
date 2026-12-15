package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheInterfacesDocumentsAreKeptAndReadBack(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	if got, err := a.StateLoad(); err != nil || len(got) != 0 {
		t.Fatalf("a first run holds %v, %v", got, err)
	}
	if err := a.StateSave("settings", `{"community":"enc:abc"}`); err != nil {
		t.Fatal(err)
	}
	if err := a.StateSave("snmplens_favorites", `[]`); err != nil {
		t.Fatal(err)
	}
	if err := a.StateSave("settings", `{"community":"enc:def"}`); err != nil {
		t.Fatal(err)
	}
	got, err := a.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	if got["settings"] != `{"community":"enc:def"}` || got["snmplens_favorites"] != `[]` || len(got) != 2 {
		t.Fatalf("read back %v", got)
	}
	if err := a.StateRemove("snmplens_favorites"); err != nil {
		t.Fatal(err)
	}
	if err := a.StateRemove("snmplens_favorites"); err != nil {
		t.Fatalf("removing what is gone: %v", err)
	}
	if got, _ := a.StateLoad(); len(got) != 1 {
		t.Fatalf("after a removal: %v", got)
	}
}

// What the renderer may write into the configuration directory is a list: a key
// outside it — a path above all — is refused, and a file that is not one of
// the documents is never read back.
func TestOnlyTheListedDocumentsAreKept(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	for _, key := range []string{"../monitoring.db", "secrets", "settings/../x", ""} {
		if err := a.StateSave(key, "x"); err == nil {
			t.Errorf("%q was written", key)
		}
	}
	if err := os.MkdirAll(a.stateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.stateDir(), "other.state"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.StateLoad(); len(got) != 0 {
		t.Fatalf("an unlisted file was read: %v", got)
	}
	if err := a.StateSave("snmplens_paths", string(make([]byte, maxStateBytes+1))); err == nil {
		t.Error("a document past the bound was written")
	}
}
