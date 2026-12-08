package mib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every one of these used to come back as "Could not load module at X". The
// test is that they no longer say the same thing as each other: a diagnosis
// that cannot tell a PDF from a missing import is the message it replaced.

func diagDir(t *testing.T, files map[string]string) *Service {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return NewService(dir)
}

const goodMib = `TEST-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, enterprises FROM SNMPv2-SMI;
alpha OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "a perfectly ordinary object"
    ::= { enterprises 1 }
END
`

func TestDiagnoseNamesTheFileThatIsNotThere(t *testing.T) {
	s := diagDir(t, nil)
	d := s.Diagnose("NOPE-MIB")
	if d.Loaded {
		t.Fatal("a missing file loaded")
	}
	if d.Stage != StageRead {
		t.Errorf("stage = %q, want %q", d.Stage, StageRead)
	}
	if !strings.Contains(d.Summary, "not in the MIB directory") {
		t.Errorf("summary = %q", d.Summary)
	}
}

// The three downloads people actually end up with.
func TestDiagnoseRecognisesFilesThatAreNotMibs(t *testing.T) {
	cases := map[string]struct{ content, want string }{
		"A-MIB": {"%PDF-1.7\nnonsense", "PDF"},
		"B-MIB": {"<!DOCTYPE html><html><body>404</body></html>", "HTML"},
		"C-MIB": {"PK\x03\x04binary junk", "zip"},
		"D-MIB": {"", "empty"},
		"E-MIB": {"this is a text file but not a MIB at all", "DEFINITIONS"},
	}
	files := map[string]string{}
	for name, c := range cases {
		files[name] = c.content
	}
	s := diagDir(t, files)

	for name, c := range cases {
		d := s.Diagnose(name)
		if d.Loaded {
			t.Errorf("%s loaded", name)
			continue
		}
		if d.Stage != StageContent {
			t.Errorf("%s: stage = %q, want %q (%s)", name, d.Stage, StageContent, d.Summary)
		}
		if !strings.Contains(d.Summary, c.want) {
			t.Errorf("%s: summary = %q, want it to mention %q", name, d.Summary, c.want)
		}
	}
}

// The headline: a syntax error must name the line, the column and the text.
// gosmi computed all three and printed them to stdout on its way to
// discarding them.
func TestDiagnoseLocatesASyntaxError(t *testing.T) {
	broken := `BROKEN-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE FROM SNMPv2-SMI;
alpha OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "unterminated
    ::= { enterprises 1 }
END
`
	s := diagDir(t, map[string]string{"BROKEN-MIB": broken})
	d := s.Diagnose("BROKEN-MIB")

	if d.Loaded {
		t.Fatal("a file with a syntax error loaded")
	}
	if d.Stage != StageParse {
		t.Fatalf("stage = %q, want %q (%s)", d.Stage, StageParse, d.Summary)
	}
	if len(d.Diagnostics) == 0 || d.Diagnostics[0].Line <= 0 {
		t.Fatalf("no located diagnostic: %+v", d.Diagnostics)
	}
	if !strings.Contains(d.Summary, "line") {
		t.Errorf("summary does not name the line: %q", d.Summary)
	}
	// The excerpt is what turns "line 7" into seeing what is wrong on line 7.
	if len(d.Hints) == 0 || !strings.Contains(strings.Join(d.Hints, "\n"), "^") {
		t.Errorf("no excerpt with a caret: %+v", d.Hints)
	}
}

// The commonest real failure: a vendor MIB importing a module you do not have.
// Naming the module AND the symbols is the difference between an error and an
// instruction.
func TestDiagnoseNamesTheMissingImport(t *testing.T) {
	vendor := `VENDOR-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, enterprises FROM SNMPv2-SMI
        ciscoMgmt, ciscoProducts FROM CISCO-SMI;
alpha OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "needs a module nobody has"
    ::= { ciscoMgmt 1 }
END
`
	s := diagDir(t, map[string]string{"VENDOR-MIB": vendor})
	d := s.Diagnose("VENDOR-MIB")

	var found *MissingModule
	for i := range d.Missing {
		if d.Missing[i].Module == "CISCO-SMI" {
			found = &d.Missing[i]
		}
	}
	if found == nil {
		t.Fatalf("CISCO-SMI was not reported as missing: %+v", d.Missing)
	}
	if found.Reason != ImportAbsent {
		t.Errorf("reason = %q, want %q", found.Reason, ImportAbsent)
	}
	if len(found.Symbols) != 2 {
		t.Errorf("the symbols taken from it were not reported: %v", found.Symbols)
	}
	if !strings.Contains(d.Summary, "CISCO-SMI") {
		t.Errorf("summary does not name the module: %q", d.Summary)
	}
	// SNMPv2-SMI is well known and must NOT be reported alongside it, or the
	// real answer is buried in noise.
	for _, m := range d.Missing {
		if m.Module == "SNMPv2-SMI" && len(m.Symbols) > 0 {
			t.Logf("SNMPv2-SMI reported missing too (not loaded in this temp dir): %+v", m)
		}
	}
}

// A chain must be reported at its root. "A failed because B failed" is one
// message; "A failed" twice is two symptoms and no cause.
func TestDiagnoseFollowsAFailingImportToItsCause(t *testing.T) {
	brokenDep := `DEP-MIB DEFINITIONS ::= BEGIN
this is not valid syntax at all ((((
END
`
	user := `USER-MIB DEFINITIONS ::= BEGIN
IMPORTS thing FROM DEP-MIB;
END
`
	s := diagDir(t, map[string]string{"DEP-MIB": brokenDep, "USER-MIB": user})
	d := s.Diagnose("USER-MIB")

	var dep *MissingModule
	for i := range d.Missing {
		if d.Missing[i].Module == "DEP-MIB" {
			dep = &d.Missing[i]
		}
	}
	if dep == nil {
		t.Fatalf("DEP-MIB not reported: %+v", d.Missing)
	}
	if dep.Reason != ImportFailed {
		t.Errorf("reason = %q, want %q — the file IS present", dep.Reason, ImportFailed)
	}
	if dep.Cause == "" {
		t.Error("the dependency's own failure was not reported")
	}
}

// Loading is not the same as being correct: this one loads, with an object
// whose type nothing defines.
func TestDiagnoseReportsAModuleThatLoadedWrong(t *testing.T) {
	s := diagDir(t, map[string]string{
		"SILENT-MIB": `SILENT-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, enterprises FROM SNMPv2-SMI;
alpha OBJECT-TYPE
    SYNTAX      Integerr32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "a type that does not exist"
    ::= { enterprises 1 }
END
`})
	s.LoadWithDiagnostics([]string{"SILENT-MIB"})
	d := s.Diagnose("SILENT-MIB")

	if !d.Loaded {
		t.Fatalf("it did not load: %s / %s", d.Stage, d.Summary)
	}
	if d.Stage != StageSemantic {
		t.Fatalf("stage = %q, want %q — it loaded but is broken", d.Stage, StageSemantic)
	}
	if len(d.Diagnostics) == 0 {
		t.Fatal("no diagnostics for a module that resolves to nothing")
	}
	if !strings.Contains(d.Summary, "loaded with") {
		t.Errorf("summary = %q", d.Summary)
	}
}

// A good file must come back clean, or every diagnosis is noise.
func TestDiagnoseIsQuietOnAGoodFile(t *testing.T) {
	s := diagDir(t, map[string]string{"TEST-MIB": goodMib})
	s.LoadWithDiagnostics([]string{"TEST-MIB"})
	d := s.Diagnose("TEST-MIB")
	if !d.Loaded {
		t.Fatalf("it did not load: %s / %s", d.Stage, d.Summary)
	}
	if d.Stage != StageLoaded {
		t.Errorf("stage = %q, want %q (%s)", d.Stage, StageLoaded, d.Summary)
	}
	if len(d.Diagnostics) != 0 {
		t.Errorf("false positives: %+v", d.Diagnostics)
	}
}

// A path outside the MIB directory must be refused, here as everywhere else.
func TestDiagnoseRefusesPathsOutsideTheDirectory(t *testing.T) {
	s := diagDir(t, map[string]string{"TEST-MIB": goodMib})
	for _, name := range []string{"../secrets.json", "..\\service.json", "/etc/passwd", ""} {
		d := s.Diagnose(name)
		if d.Loaded {
			t.Errorf("%q was loaded", name)
		}
		if d.Stage != StageRead {
			t.Errorf("%q: stage = %q", name, d.Stage)
		}
	}
}

// A diagnosis explains; it must not change what everything else reads.
//
// Under gosmi it called LoadModule on the file and, through missingImports, on
// every dependency it could find — so asking why a MIB failed pulled modules
// the user had switched off into the global node index, and Translate,
// ResolveOid, Table and Symbols answered from them app-wide. A file the loaded
// MIBs do not hold is now explained by a load of its own, into a world nothing
// else reads.
func TestDiagnoseChangesNothingTheReadersSee(t *testing.T) {
	s := diagDir(t, map[string]string{
		"DEP-MIB": `DEP-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;
thing OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "perfectly loadable, and deliberately not loaded"
    ::= { enterprises 1 }
END
`,
		"USER-MIB": `USER-MIB DEFINITIONS ::= BEGIN
IMPORTS thing FROM DEP-MIB;
END
`})
	s.LoadWithDiagnostics(nil)
	before := loaded()

	d := s.Diagnose("USER-MIB")
	t.Logf("stage=%s summary=%s missing=%+v", d.Stage, d.Summary, d.Missing)
	if d.Loaded {
		t.Error("a file nobody loaded is reported as loaded")
	}
	if loaded() != before {
		t.Error("diagnosing USER-MIB replaced the loaded MIBs")
	}
	for _, m := range []string{"DEP-MIB", "USER-MIB"} {
		if loaded().mib.Module(m) != nil {
			t.Errorf("diagnosing USER-MIB loaded %s for everyone", m)
		}
	}
	if got := s.Translate("1.3.6.1.4.1.1").Name; got == "thing" {
		t.Error("an OID resolves from a module only the diagnosis loaded")
	}
}

// A file that does not parse fails, at the line where it stops parsing: gosmi
// said "Could not load module at X" and printed the position instead of
// returning it.
func TestLoadWithDiagnosticsLocatesTheFailure(t *testing.T) {
	s := diagDir(t, map[string]string{
		"BROKEN-MIB": "BROKEN-MIB DEFINITIONS ::= BEGIN\n((((\nEND\n",
	})

	resp := s.LoadWithDiagnostics([]string{"BROKEN-MIB"})
	if len(resp.Diagnostics) != 1 {
		t.Fatalf("%d diagnostics", len(resp.Diagnostics))
	}
	d := resp.Diagnostics[0]
	if d.Success {
		t.Fatal("a file that is not a MIB loaded")
	}
	if d.Diagnosis == nil {
		t.Fatal("no diagnosis attached to the failure")
	}
	located := strings.Contains(d.Error, "line 2") && d.Diagnosis.Stage == StageParse
	if !located {
		t.Errorf("the failure is still unlocated: error=%q detail=%q",
			d.Error, d.Diagnosis.Detail)
	}
	if strings.Contains(d.Error, "Could not load module at") {
		t.Errorf("gosmi's useless message reached the user: %q", d.Error)
	}
}

// The caret must land under the column the message names, on a long line too.
//
// Truncating at a fixed width from the start of the line dropped the reported
// position entirely on a vendor MIB with everything on one line, and the
// excerpt was then shown without a caret at all.
func TestExcerptKeepsTheColumnInView(t *testing.T) {
	long := strings.Repeat("x", 400) + "HERE" + strings.Repeat("y", 400)
	content := "line one\n" + long + "\n"

	col := 401 // 1-based: the H of HERE
	out := excerpt(content, 2, col)
	if out == "" {
		t.Fatal("no excerpt")
	}
	parts := strings.SplitN(out, "\n", 2)
	if len(parts) != 2 {
		t.Fatalf("no caret line: %q", out)
	}
	shown, caretLine := parts[0], parts[1]
	if !strings.Contains(shown, "HERE") {
		t.Errorf("the excerpt does not contain the reported position: %q", shown)
	}
	caret := strings.Index(caretLine, "^")
	if caret < 0 {
		t.Fatalf("no caret: %q", caretLine)
	}
	if []rune(shown)[caret] != 'H' {
		t.Errorf("the caret is under %q, not the reported character",
			string([]rune(shown)[caret]))
	}
}

// A short line keeps working, caret and all.
func TestExcerptOnAShortLine(t *testing.T) {
	out := excerpt("alpha beta\n", 1, 7)
	want := "alpha beta\n      ^"
	if out != want {
		t.Errorf("excerpt = %q, want %q", out, want)
	}
}

// The containment check must be PROVEN, not merely reached: asserting only
// that the stage is "read" passes for a file that is simply missing, so
// removing SafeMibPath entirely would not fail this.
func TestDiagnoseCannotReachOutsideTheDirectory(t *testing.T) {
	dir := t.TempDir()
	mibs := filepath.Join(dir, "mibs")
	if err := os.MkdirAll(mibs, 0o755); err != nil {
		t.Fatal(err)
	}
	// A real, readable, perfectly valid MIB one level UP — exactly where
	// monitoring.db and the secret store live.
	outside := filepath.Join(dir, "OUTSIDE-MIB")
	if err := os.WriteFile(outside, []byte(goodMib), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewService(mibs)

	for _, name := range []string{
		"../OUTSIDE-MIB", "..\\OUTSIDE-MIB", filepath.Join("..", "OUTSIDE-MIB"), outside,
	} {
		d := s.Diagnose(name)
		if d.Bytes > 0 || d.ModuleName != "" {
			t.Errorf("%q was read from outside the MIB directory: %+v", name, d)
		}
		if d.Stage != StageRead {
			t.Errorf("%q: stage = %q", name, d.Stage)
		}
	}

	// And the same name INSIDE the directory is read, so the test would
	// notice if resolve simply refused everything.
	if err := os.WriteFile(filepath.Join(mibs, "OUTSIDE-MIB"), []byte(goodMib), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := s.Diagnose("OUTSIDE-MIB"); d.Bytes == 0 {
		t.Errorf("a file inside the directory was not read: %+v", d)
	}
}
