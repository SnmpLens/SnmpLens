package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"SnmpLens/pkg/mib"
)

const twiceMib = `TWICE-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;
twice OBJECT IDENTIFIER ::= { enterprises 99987 }
twiceA OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "a"
    ::= { twice 1 }
twiceA OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "a"
    ::= { twice 2 }
END
`

const fineMib = `FINE-MIB DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM SNMPv2-SMI;
fine OBJECT IDENTIFIER ::= { enterprises 99986 }
END
`

// verdictApp is a MIB directory holding the bundled MIBs and files, loaded
// through the App so the verdicts know what the load did. The verdict depends
// on what is loaded — an import is satisfied or not — so the test loads the
// bundled set itself rather than inheriting whatever the tests before it
// loaded.
func verdictApp(t *testing.T, files map[string]string) (*App, string, func(string, string)) {
	t.Helper()
	a, dir := newMibApp(t)
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(repoRoot, "mibs"))
	if err != nil {
		t.Skip("no bundled MIBs")
	}
	var names []string
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(repoRoot, "mibs", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		write(e.Name(), string(raw))
		names = append(names, e.Name())
	}
	for name, content := range files {
		write(name, content)
		names = append(names, name)
	}
	mib.InitPath(dir)
	a.LoadMibsWithDiagnostics(names)
	return a, dir, write
}

func statusesByName(a *App) map[string]MibFileStatus {
	out := map[string]MibFileStatus{}
	for _, s := range a.MibFileStatuses() {
		out[s.Name] = s
	}
	return out
}

// One verdict per file, joining the load and the analysis: a module that
// loads with a duplicate definition is an ERROR, not "loaded" on one screen
// and "error" on another.
func TestEveryFileHasOneVerdict(t *testing.T) {
	a, dir, write := verdictApp(t, map[string]string{
		"BROKEN-MIB": "BROKEN-MIB DEFINITIONS ::= BEGIN\nIMPORTS FROM;\nEND\n",
		"TWICE-MIB":  twiceMib,
		"FINE-MIB":   fineMib,
	})

	got := statusesByName(a)
	if s := got["BROKEN-MIB"]; s.Verdict.Level != mib.VerdictFailed || s.Verdict.Detail == "" || !s.Loaded {
		t.Errorf("a file the engine reads nothing of: %+v", s)
	}
	if s := got["TWICE-MIB"]; s.Verdict.Level != mib.VerdictError || s.Verdict.Count == 0 {
		t.Errorf("a duplicate definition is an error in a file that loads: %+v", s)
	}
	if s := got["FINE-MIB"]; s.Verdict.Level != mib.VerdictOK {
		t.Errorf("a clean file: %+v", s)
	}

	// A file in the directory that was not loaded is judged by its text, and
	// says it was not loaded.
	write("OFF-MIB", "OFF-MIB DEFINITIONS ::= BEGIN\nIMPORTS FROM;\nEND\n")
	if s := statusesByName(a)["OFF-MIB"]; s.Loaded || s.Verdict.Level != mib.VerdictFailed {
		t.Errorf("a file switched off: %+v", s)
	}

	// Fixed on disk, the analysis follows — the cache is keyed by the file —
	// and the load still says what it said until the next load.
	write("BROKEN-MIB", "BROKEN-MIB DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\nb OBJECT IDENTIFIER ::= { enterprises 99985 }\nEND\n")
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(filepath.Join(dir, "BROKEN-MIB"), future, future)
	if s := statusesByName(a)["BROKEN-MIB"]; s.Verdict.Level != mib.VerdictFailed {
		t.Errorf("not reloaded yet, the load still stands: %+v", s)
	}
	a.LoadMibsWithDiagnostics([]string{"SNMPv2-SMI", "BROKEN-MIB"})
	if s := statusesByName(a)["BROKEN-MIB"]; s.Verdict.Level != mib.VerdictOK {
		t.Errorf("after the fix and a load: %+v", s)
	}

	// A file that is gone is gone from the answer.
	_ = os.Remove(filepath.Join(dir, "FINE-MIB"))
	if _, ok := statusesByName(a)["FINE-MIB"]; ok {
		t.Error("a deleted file is still reported")
	}
}

// A file opens with its complete analysis, and the editor's verdict on it is
// the list's: it used to open with the syntax check alone, marked "warning",
// and turn "error" when the full analysis answered a moment later.
func TestAFileOpensJudgedAsTheListJudgesIt(t *testing.T) {
	a, _, _ := verdictApp(t, map[string]string{"TWICE-MIB": twiceMib})

	src, err := a.MibEditorRead("TWICE-MIB")
	if err != nil {
		t.Fatal(err)
	}
	if src.Verdict != statusesByName(a)["TWICE-MIB"].Verdict {
		t.Errorf("opened: %+v, listed: %+v", src.Verdict, statusesByName(a)["TWICE-MIB"].Verdict)
	}
	if len(src.Outline) == 0 {
		t.Error("the outline does not come with the file")
	}
}

// The load speaks for the file as it is on disk. A buffer that IS that text is
// failed when the engine read nothing of it, whatever the analysis says; an edited buffer is
// judged by its analysis — except when another file holds its module, which no
// edit of the text undoes.
func TestTheBufferIsJudgedByTheLoadOnlyWhileItIsTheFile(t *testing.T) {
	a, _, _ := verdictApp(t, map[string]string{"FINE-MIB": fineMib})

	// A load refusing what the analysis accepts: say so, as the load does.
	refused := mib.MibLoadResult{FileName: "FINE-MIB", Success: false, Error: "refused by the engine"}
	a.mibStatuses.rememberLoads([]mib.MibLoadResult{refused})
	if v := a.MibEditorAnalyse("FINE-MIB", fineMib).Verdict; v.Level != mib.VerdictFailed {
		t.Errorf("the file as loaded: %+v", v)
	}
	edited := fineMib + "\n"
	if v := a.MibEditorAnalyse("FINE-MIB", edited).Verdict; v.Level != mib.VerdictOK {
		t.Errorf("an edited buffer is judged by its text: %+v", v)
	}
	if v := a.MibEditorAnalyse("", fineMib).Verdict; v.Level != mib.VerdictOK {
		t.Errorf("a file from elsewhere has no load: %+v", v)
	}

	duplicate := mib.MibLoadResult{FileName: "FINE-MIB", Success: false, Error: "held by another file",
		Diagnosis: &mib.LoadDiagnosis{Stage: mib.StageDuplicate}}
	a.mibStatuses.rememberLoads([]mib.MibLoadResult{duplicate})
	if v := a.MibEditorAnalyse("FINE-MIB", edited).Verdict; v.Level != mib.VerdictFailed {
		t.Errorf("a module another file holds stays refused: %+v", v)
	}
}

// A muted rule leaves the verdict on every screen at once, and an error cannot
// be muted.
func TestAMutedRuleLeavesTheVerdict(t *testing.T) {
	bare := `BARE-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;
bare OBJECT IDENTIFIER ::= { enterprises 99984 }
bareValue OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    ::= { bare 1 }
END
`
	a, _, _ := verdictApp(t, map[string]string{"BARE-MIB": bare, "TWICE-MIB": twiceMib})

	if s := statusesByName(a)["BARE-MIB"]; s.Verdict.Level != mib.VerdictWarning {
		t.Fatalf("the fixture should warn about the missing DESCRIPTION: %+v", s)
	}
	taken := a.MibEditorSetMutedRules([]string{mib.CodeNoDescription, mib.CodeDuplicateName, "nonsense", mib.CodeNoDescription})
	if len(taken) != 1 || taken[0] != mib.CodeNoDescription {
		t.Errorf("only advice is taken, once: %v", taken)
	}
	if s := statusesByName(a)["BARE-MIB"]; s.Verdict.Level != mib.VerdictOK {
		t.Errorf("muted, in the list: %+v", s)
	}
	if v := a.MibEditorAnalyse("BARE-MIB", bare+"\n").Verdict; v.Level != mib.VerdictOK {
		t.Errorf("muted, in the editor: %+v", v)
	}
	if s := statusesByName(a)["TWICE-MIB"]; s.Verdict.Level != mib.VerdictError {
		t.Errorf("an error stays: %+v", s)
	}
	a.MibEditorSetMutedRules(nil)
	if s := statusesByName(a)["BARE-MIB"]; s.Verdict.Level != mib.VerdictWarning {
		t.Errorf("unmuted: %+v", s)
	}
}

// "Open in the editor" on a file of a folder added in the settings looked for
// it in the MIB folder, and failed (issue #200). It opens as a file from
// outside the folder — saving writes it into the MIB folder, never back — by
// the name the load knows it under, and the MIB folder's file of a name wins,
// as it does in the load.
func TestAFileOfAnAddedFolderOpensInTheEditor(t *testing.T) {
	a, dir, _ := verdictApp(t, nil)
	added := t.TempDir()
	if err := os.WriteFile(filepath.Join(added, "twice.txt"), []byte(twiceMib), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := a.SetMibDirectories([]string{added}); len(got) != 1 {
		t.Fatalf("taken: %v", got)
	}
	a.LoadMibsWithDiagnostics([]string{"SNMPv2-SMI", "twice.txt"})

	src, err := a.MibEditorRead("twice.txt")
	if err != nil {
		t.Fatalf("the added folder's file did not open: %v", err)
	}
	if !src.External || src.Path != filepath.Join(added, "twice.txt") || src.Content != twiceMib {
		t.Errorf("opened as %+v", src)
	}
	if src.Name != "TWICE-MIB" {
		t.Errorf("the name offered for saving is %q, want the module's", src.Name)
	}
	// Read again in another encoding from the bytes kept, as any external file.
	if again, err := a.MibEditorReopenExternalAs("windows-1252"); err != nil || again.Content != twiceMib {
		t.Errorf("reopened as %q, %v", again.Content, err)
	}

	// So does a file of a folder under it, by its path below it; the MIB
	// folder's file of that name is another file.
	if err := os.Mkdir(filepath.Join(added, "poe"), 0o755); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(added, "poe", "SNMPv2-SMI")
	if err := os.WriteFile(deep, []byte(twiceMib), 0o644); err != nil {
		t.Fatal(err)
	}
	if src, err := a.MibEditorRead("poe/SNMPv2-SMI"); err != nil || !src.External || src.Path != deep || src.Bundled || src.Name != "TWICE-MIB" {
		t.Errorf("a file of a folder under it opened as %+v, %v", src, err)
	}

	// A name nothing loaded is still not found, and a path is still refused.
	if _, err := a.MibEditorRead("nowhere.txt"); err == nil {
		t.Error("a file no folder holds opened")
	}
	if _, err := a.MibEditorRead("../twice.txt"); err == nil {
		t.Error("a path opened")
	}

	// The MIB folder's file of the same name is the one opened.
	if err := os.WriteFile(filepath.Join(dir, "twice.txt"), []byte(twiceMib), 0o644); err != nil {
		t.Fatal(err)
	}
	if src, err := a.MibEditorRead("twice.txt"); err != nil || src.External {
		t.Errorf("the MIB folder's file did not win: external=%v, %v", src.External, err)
	}
}

// A file of a folder added in the settings is judged as the MIB folder's are,
// analysis included.
func TestAFileOfAnAddedFolderHasAVerdict(t *testing.T) {
	a, _, _ := verdictApp(t, nil)
	added := t.TempDir()
	if err := os.WriteFile(filepath.Join(added, "twice.txt"), []byte(twiceMib), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := a.SetMibDirectories([]string{added}); len(got) != 1 {
		t.Fatalf("taken: %v", got)
	}
	a.LoadMibsWithDiagnostics([]string{"SNMPv2-SMI", "twice.txt"})
	s, ok := statusesByName(a)["twice.txt"]
	if !ok || !s.Loaded || s.Verdict.Level != mib.VerdictError {
		t.Errorf("a duplicate definition in an added folder: %+v", s)
	}
}
