package mib

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A head remembered is the head of the file as it is: a file rewritten, even
// to the same size, is read again.
func TestARememberedHeadIsReadAgainOnceTheFileChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "A-MIB")
	write := func(module string, mod time.Time) {
		t.Helper()
		text := module + " DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\nEND\n"
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	then := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	write("A-MIB", then)
	if got := headOf(path).module; got != "A-MIB" {
		t.Fatalf("declared %q", got)
	}
	if h := headOf(path); !h.mib || len(h.imports) != 1 || h.imports[0] != "SNMPv2-SMI" {
		t.Fatalf("read of A-MIB: %+v", h)
	}

	// The same size, a minute later: read again.
	write("B-MIB", then.Add(time.Minute))
	if got := headOf(path).module; got != "B-MIB" {
		t.Errorf("after a rewrite of the same size: %q", got)
	}
	// Longer, at the same time: read again too.
	write("LONGER-MIB", then.Add(time.Minute))
	if got := headOf(path).module; got != "LONGER-MIB" {
		t.Errorf("after a longer rewrite: %q", got)
	}
	// Gone: nothing remembered answers for it.
	os.Remove(path)
	if got := headOf(path).module; got != "" {
		t.Errorf("a file that is gone still declares %q", got)
	}
}
