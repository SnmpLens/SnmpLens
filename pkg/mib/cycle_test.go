package mib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// X and Y import a symbol FROM EACH OTHER, and use it, so their OIDs form a
// loop.
//
// gosmi recursed through such a pair until the stack ended — internal.LoadModule
// -> BuildModule -> GetModule -> LoadModule, a module not being registered
// until BuildModule finished — holding the package lock, so the whole
// application stopped, and SnmpLens refused any file in a cycle before gosmi
// saw it. gomib registers a module before it follows the imports, so the pair
// loads, and the loop is reported where it is: the two OIDs that cannot be
// placed.
const cycleX = `X-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32 FROM SNMPv2-SMI
        yRoot FROM Y-MIB;
xRoot OBJECT IDENTIFIER ::= { yRoot 1 }
xThing OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "x"
    ::= { xRoot 1 }
END
`

const cycleY = `Y-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32 FROM SNMPv2-SMI
        xRoot FROM X-MIB;
yRoot OBJECT IDENTIFIER ::= { xRoot 1 }
yThing OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "y"
    ::= { yRoot 1 }
END
`

func cycleDir(t *testing.T, files map[string]string) *Service {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return NewService(dir)
}

// The load must RETURN, and say where the loop is.
func TestAnImportCycleLoadsAndIsReported(t *testing.T) {
	s := cycleDir(t, map[string]string{"X-MIB": cycleX, "Y-MIB": cycleY})

	for _, list := range [][]string{{"X-MIB"}, {"Y-MIB"}, {"X-MIB", "Y-MIB"}} {
		done := make(chan MibLoadResponse, 1)
		go func(names []string) {
			defer func() {
				if r := recover(); r != nil {
					done <- MibLoadResponse{}
				}
			}()
			done <- s.LoadWithDiagnostics(names)
		}(list)

		select {
		case resp := <-done:
			if len(resp.Diagnostics) != len(list) {
				t.Fatalf("%v: %d results for %d files", list, len(resp.Diagnostics), len(list))
			}
			for _, d := range resp.Diagnostics {
				if d.Diagnosis == nil || !strings.Contains(d.Diagnosis.Summary, "cycle") {
					t.Errorf("%v, %s: the loop is not what the diagnosis says: %+v", list, d.FileName, d.Diagnosis)
				}
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%v: the load did not return", list)
		}
	}
}

// A module importing ITSELF is the degenerate case.
func TestASelfImportLoads(t *testing.T) {
	s := cycleDir(t, map[string]string{
		"SELF-MIB": `SELF-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32 FROM SNMPv2-SMI
        selfRoot FROM SELF-MIB;
selfThing OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "self"
    ::= { selfRoot 1 }
END
`,
	})
	resp := s.LoadWithDiagnostics([]string{"SELF-MIB"})
	if len(resp.Diagnostics) != 1 || resp.Diagnostics[0].Diagnosis == nil {
		t.Errorf("a self-import is not explained: %+v", resp.Diagnostics)
	}
}

// The scan reads only the IMPORTS clause, and reads it correctly.
func TestReadImports(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	cases := []struct {
		name    string
		body    string
		module  string
		imports []string
	}{
		{"multi-line", `A-MIB DEFINITIONS ::= BEGIN
IMPORTS
    OBJECT-TYPE, Integer32
        FROM SNMPv2-SMI
    DisplayString
        FROM SNMPv2-TC;
END
`, "A-MIB", []string{"SNMPv2-SMI", "SNMPv2-TC"}},

		{"single-line", "B-MIB DEFINITIONS ::= BEGIN\nIMPORTS x FROM C-MIB;\nEND\n",
			"B-MIB", []string{"C-MIB"}},

		{"none", "D-MIB DEFINITIONS ::= BEGIN\nEND\n", "D-MIB", nil},

		// A module named in a comment is not an import.
		{"commented", `E-MIB DEFINITIONS ::= BEGIN
IMPORTS
    x FROM REAL-MIB   -- was FROM GHOST-MIB
    ;
END
`, "E-MIB", []string{"REAL-MIB"}},

		// Text after the clause must not be scanned.
		{"after", `F-MIB DEFINITIONS ::= BEGIN
IMPORTS x FROM ONE-MIB;
foo OBJECT IDENTIFIER ::= { iso 1 }
-- FROM TWO-MIB
END
`, "F-MIB", []string{"ONE-MIB"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, err := readHead(write(c.name, c.body))
			if err != nil {
				t.Fatal(err)
			}
			if h.module != c.module {
				t.Errorf("module = %q, want %q", h.module, c.module)
			}
			if strings.Join(h.imports, ",") != strings.Join(c.imports, ",") {
				t.Errorf("imports = %v, want %v", h.imports, c.imports)
			}
		})
	}
}
