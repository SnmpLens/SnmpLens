package mib

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/mibindex"
)

const indexSMI = `EXAMPLE-SMI DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM SNMPv2-SMI;
exampleRoot OBJECT IDENTIFIER ::= { enterprises 99991 }
END
`

// indexProc is a module under exampleRoot with two subtrees of its own: its
// MODULE-IDENTITY with the objects beneath it, and a registration elsewhere.
func indexProc(comment string) string {
	return `EXAMPLE-PROC-MIB DEFINITIONS ::= BEGIN
-- ` + comment + `
IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, Integer32 FROM SNMPv2-SMI
    exampleRoot FROM EXAMPLE-SMI;

exampleProcMIB MODULE-IDENTITY
    LAST-UPDATED "202612080000Z"
    ORGANIZATION "Example"
    CONTACT-INFO "Example"
    DESCRIPTION  "Processes."
    ::= { exampleRoot 1 }

exampleProcLoad OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "The load."
    ::= { exampleProcMIB 1 }

exampleProcProducts OBJECT IDENTIFIER ::= { exampleRoot 50 }
END
`
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, text := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// A source is read as SnmpLens reads its library: the declared folders in
// order, what is not a MIB left out, one file kept per module, and for each
// module what the index needs to find it by OID and fetch it.
func TestASourceIsIndexedAsSnmpLensReadsIt(t *testing.T) {
	root := writeTree(t, map[string]string{
		"v2/EXAMPLE-SMI.my":      indexSMI,
		"v2/EXAMPLE-PROC-MIB.my": indexProc("the SMIv2 file"),
		// The same module in the folder declared second, which loses to the
		// first when nothing else tells them apart.
		"v1/EXAMPLE-PROC-MIB-V1SMI.my": indexProc("a copy"),
		"README":                       "These are MIBs.\n",
		".git/config":                  "[core]\n",
		"EXTRAS/old/OLD-MIB.my":        "OLD-MIB DEFINITIONS ::= BEGIN\nEND\n",
		"v2/SNMPv2-SMI.my":             "SNMPv2-SMI DEFINITIONS ::= BEGIN\nEND\n",
	})
	src := mibindex.Source{ID: "example", Paths: []string{"v2", "v1", "."}, Exclude: []string{"EXTRAS"}}
	tree, err := IndexTree(context.Background(), root, src)
	if err != nil {
		t.Fatal(err)
	}

	byName := map[string]mibindex.Module{}
	for _, m := range tree.Modules {
		byName[m.Name] = m
	}
	if len(tree.Modules) != 2 {
		t.Fatalf("modules: %+v (failed %+v, built in %v)", tree.Modules, tree.Failed, tree.BuiltIn)
	}
	proc := byName["EXAMPLE-PROC-MIB"]
	raw, _ := os.ReadFile(filepath.Join(root, "v2", "EXAMPLE-PROC-MIB.my"))
	sum := sha256.Sum256(raw)
	switch {
	case proc.Source != "example" || proc.Path != "v2/EXAMPLE-PROC-MIB.my":
		t.Errorf("kept %s from %s", proc.Path, proc.Source)
	case proc.SHA256 != hex.EncodeToString(sum[:]) || proc.Size != int64(len(raw)):
		t.Errorf("checksum %s, size %d", proc.SHA256, proc.Size)
	case strings.Join(proc.Imports, ",") != "EXAMPLE-SMI,SNMPv2-SMI":
		t.Errorf("imports %v", proc.Imports)
	case strings.Join(proc.Subtrees, ",") != "1.3.6.1.4.1.99991.1,1.3.6.1.4.1.99991.50":
		t.Errorf("subtrees %v", proc.Subtrees)
	case proc.Errors != 0:
		t.Errorf("%d errors", proc.Errors)
	}
	if smi := byName["EXAMPLE-SMI"]; strings.Join(smi.Subtrees, ",") != "1.3.6.1.4.1.99991" {
		t.Errorf("EXAMPLE-SMI's subtrees: %v", smi.Subtrees)
	}

	if len(tree.Duplicates) != 1 || tree.Duplicates[0].Lost != "v1/EXAMPLE-PROC-MIB-V1SMI.my" || tree.Duplicates[0].Why == "" {
		t.Errorf("duplicates: %+v", tree.Duplicates)
	}
	if strings.Join(tree.BuiltIn, ",") != "SNMPv2-SMI" {
		t.Errorf("built in: %v", tree.BuiltIn)
	}
	// README is the only file looked at that is not a MIB: .git and EXTRAS
	// are never walked.
	if tree.NotMibs != 1 || tree.Files != 5 {
		t.Errorf("%d files, %d not MIBs", tree.Files, tree.NotMibs)
	}

	ix := &mibindex.Index{Built: mustTime(t), Engine: "gomib", Modules: tree.Modules,
		Sources: []mibindex.BuiltSource{{ID: "example", Repo: "o/r", Commit: strings.Repeat("0", 40)}}}
	if err := ix.Validate(); err != nil {
		t.Errorf("what IndexTree made is not an index: %v", err)
	}
}

// The full index is what each module defines that a person might search
// for, from the same load: the kinds told apart, the groups left out, the
// types first and everything else by OID.
func TestASourceIsIndexedWithItsSymbols(t *testing.T) {
	root := writeTree(t, map[string]string{
		"EXAMPLE-SMI": indexSMI,
		"EXAMPLE-SYM-MIB": `EXAMPLE-SYM-MIB DEFINITIONS ::= BEGIN
IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, NOTIFICATION-TYPE, Integer32 FROM SNMPv2-SMI
    TEXTUAL-CONVENTION FROM SNMPv2-TC
    OBJECT-GROUP FROM SNMPv2-CONF
    exampleRoot FROM EXAMPLE-SMI;

exampleSymMIB MODULE-IDENTITY
    LAST-UPDATED "202612090000Z"
    ORGANIZATION "Example"
    CONTACT-INFO "Example"
    DESCRIPTION  "Symbols."
    ::= { exampleRoot 2 }

ExampleName ::= TEXTUAL-CONVENTION
    STATUS      current
    DESCRIPTION "A name."
    SYNTAX      OCTET STRING (SIZE (0..32))

ExampleCode ::= INTEGER (0..7)

exampleSymNotifications OBJECT IDENTIFIER ::= { exampleSymMIB 0 }

exampleSymEvent NOTIFICATION-TYPE
    OBJECTS     { exampleSymCount }
    STATUS      current
    DESCRIPTION "An event."
    ::= { exampleSymNotifications 1 }

exampleSymTable OBJECT-TYPE
    SYNTAX      SEQUENCE OF ExampleSymEntry
    MAX-ACCESS  not-accessible
    STATUS      current
    DESCRIPTION "A table."
    ::= { exampleSymMIB 1 }

exampleSymEntry OBJECT-TYPE
    SYNTAX      ExampleSymEntry
    MAX-ACCESS  not-accessible
    STATUS      current
    DESCRIPTION "A row."
    INDEX       { exampleSymIndex }
    ::= { exampleSymTable 1 }

ExampleSymEntry ::= SEQUENCE { exampleSymIndex Integer32, exampleSymName ExampleName }

exampleSymIndex OBJECT-TYPE
    SYNTAX      Integer32 (1..100)
    MAX-ACCESS  not-accessible
    STATUS      current
    DESCRIPTION "An index."
    ::= { exampleSymEntry 1 }

exampleSymName OBJECT-TYPE
    SYNTAX      ExampleName
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A name."
    ::= { exampleSymEntry 2 }

exampleSymCount OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A count."
    ::= { exampleSymMIB 2 }

exampleSymGroup OBJECT-GROUP
    OBJECTS     { exampleSymName, exampleSymCount }
    STATUS      current
    DESCRIPTION "A group."
    ::= { exampleSymMIB 3 }
END
`,
	})
	tree, err := IndexTree(context.Background(), root, mibindex.Source{ID: "example", Paths: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Symbols) != len(tree.Modules) {
		t.Fatalf("%d modules, symbols for %d", len(tree.Modules), len(tree.Symbols))
	}
	for i, m := range tree.Symbols {
		if m.Name != tree.Modules[i].Name || m.SHA256 != tree.Modules[i].SHA256 {
			t.Errorf("symbols of %s (%s) beside module %s (%s)", m.Name, m.SHA256, tree.Modules[i].Name, tree.Modules[i].SHA256)
		}
	}
	var got []string
	for _, sym := range tree.Symbols[1].Symbols {
		got = append(got, strings.TrimSpace(sym.Name+" "+string(rune(sym.Kind))+" "+mibindex.FormatOID(sym.OID)))
	}
	want := []string{
		"ExampleCode T",
		"ExampleName C",
		"exampleSymMIB n 1.3.6.1.4.1.99991.2",
		"exampleSymNotifications n 1.3.6.1.4.1.99991.2.0",
		"exampleSymEvent e 1.3.6.1.4.1.99991.2.0.1",
		"exampleSymTable t 1.3.6.1.4.1.99991.2.1",
		"exampleSymEntry r 1.3.6.1.4.1.99991.2.1.1",
		"exampleSymIndex c 1.3.6.1.4.1.99991.2.1.1.1",
		"exampleSymName c 1.3.6.1.4.1.99991.2.1.1.2",
		"exampleSymCount s 1.3.6.1.4.1.99991.2.2",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("symbols of %s:\n%s\nwant\n%s", tree.Symbols[1].Name, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := tree.Symbols[0].Symbols; len(got) != 1 || got[0].Name != "exampleRoot" {
		t.Errorf("symbols of %s: %+v", tree.Symbols[0].Name, got)
	}
	file := &mibindex.Symbols{Built: mustTime(t), Engine: "gomib", Modules: tree.Symbols,
		Source: mibindex.BuiltSource{ID: "example", Repo: "o/r", Commit: strings.Repeat("0", 40)}}
	if err := file.Validate(); err != nil {
		t.Errorf("what IndexTree made is not a file of symbols: %v", err)
	}
}

// A file with an error is indexed with it counted: the engine reads what it
// can, and a source whose copy loads cleanly is the one to prefer.
func TestAModuleWithAnErrorIsIndexedWithIt(t *testing.T) {
	root := writeTree(t, map[string]string{
		"EXAMPLE-SMI": indexSMI,
		"BAD-MIB": `BAD-MIB DEFINITIONS ::= BEGIN
IMPORTS exampleRoot FROM EXAMPLE-SMI
        missingThing FROM NOWHERE-MIB;
badThing OBJECT IDENTIFIER ::= { exampleRoot 7 }
END
`,
	})
	tree, err := IndexTree(context.Background(), root, mibindex.Source{ID: "example", Paths: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range tree.Modules {
		if m.Name == "BAD-MIB" {
			if m.Errors == 0 || strings.Join(m.Imports, ",") != "EXAMPLE-SMI,NOWHERE-MIB" {
				t.Errorf("BAD-MIB: %d errors, imports %v", m.Errors, m.Imports)
			}
			return
		}
	}
	t.Fatalf("BAD-MIB is not indexed: %+v, failed %+v", tree.Modules, tree.Failed)
}

func TestADeclaredFolderThatIsNotThereIsAnError(t *testing.T) {
	root := writeTree(t, map[string]string{"EXAMPLE-SMI": indexSMI})
	if _, err := IndexTree(context.Background(), root, mibindex.Source{ID: "example", Paths: []string{"v2"}}); err == nil {
		t.Fatal("a source whose folder is missing was indexed: a broken checkout would publish an empty source")
	}
}

func mustTime(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
}
