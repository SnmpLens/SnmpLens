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
	if got := declaredModule(path); got != "A-MIB" {
		t.Fatalf("declared %q", got)
	}
	if m, imports := headImports(path); m != "A-MIB" || len(imports) != 1 || imports[0] != "SNMPv2-SMI" {
		t.Fatalf("imports of %q: %v", m, imports)
	}

	// The same size, a minute later: read again.
	write("B-MIB", then.Add(time.Minute))
	if got := declaredModule(path); got != "B-MIB" {
		t.Errorf("after a rewrite of the same size: %q", got)
	}
	if m, _ := headImports(path); m != "B-MIB" {
		t.Errorf("imports read from the old text: %q", m)
	}
	// Longer, at the same time: read again too.
	write("LONGER-MIB", then.Add(time.Minute))
	if got := declaredModule(path); got != "LONGER-MIB" {
		t.Errorf("after a longer rewrite: %q", got)
	}
	// Gone: nothing remembered answers for it.
	os.Remove(path)
	if got := declaredModule(path); got != "" {
		t.Errorf("a file that is gone still declares %q", got)
	}
}
