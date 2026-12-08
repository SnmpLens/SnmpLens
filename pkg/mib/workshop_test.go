package mib

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheLoadedMIBsSayHowDeepTheyNameAnOID(t *testing.T) {
	s := loadedService(t)
	for _, c := range []struct{ oid, name, at string }{
		{"1.3.6.1.2.1.1.1.0", "sysDescr", "1.3.6.1.2.1.1.1"},
		{".1.3.6.1.2.1.1.1.0", "sysDescr", "1.3.6.1.2.1.1.1"},
		// Nothing loaded is Cisco's: the OID is named after enterprises.
		{"1.3.6.1.4.1.9.9.109.1.1.1.1.8.1", "enterprises", "1.3.6.1.4.1"},
		{"not an OID", "", ""},
	} {
		if name, at := s.NamedAt(c.oid); name != c.name || at != c.at {
			t.Errorf("NamedAt(%s) = %s at %s, want %s at %s", c.oid, name, at, c.name, c.at)
		}
	}
}

func TestTheLibraryListsTheModulesItsFilesDeclare(t *testing.T) {
	primary, added := t.TempDir(), t.TempDir()
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Named after a product, not the module: the module is what counts.
	write(primary, "router.txt", "EXAMPLE-ROUTER-MIB DEFINITIONS ::= BEGIN\nEND\n")
	write(added, "EXAMPLE-SWITCH-MIB", "EXAMPLE-SWITCH-MIB DEFINITIONS ::= BEGIN\nEND\n")
	write(added, "notes.txt", "Not a MIB at all.\n")
	s := NewService(primary)
	s.SetDirectories([]string{added})
	got := s.LibraryModules()
	if !got["EXAMPLE-ROUTER-MIB"] || !got["EXAMPLE-SWITCH-MIB"] || len(got) != 2 {
		t.Errorf("LibraryModules = %v", got)
	}

	for module, carried := range map[string]bool{"SNMPv2-SMI": true, "RFC-1212": true, "RFC1213-MIB": true, "IF-MIB": false} {
		if EngineCarries(module) != carried {
			t.Errorf("EngineCarries(%s) = %v", module, !carried)
		}
	}
}
