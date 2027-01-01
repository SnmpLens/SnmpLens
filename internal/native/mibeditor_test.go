package native

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
)

// fakeEditor is the MIB folder in memory: its files, their drafts, what was
// saved and rebuilt.
type fakeEditor struct {
	edMu       sync.Mutex
	edFiles    map[string]string
	drafts     map[string]string
	edSaved    []string
	forced     []bool
	conflict   bool
	rebuilt    int
	quick      []string
	mutedAsked [][]string
	// What the file list's actions did: the files off, those deleted by
	// the ID of their copy, the copies of each file and what they hold.
	edOff     map[string]bool
	edDeleted map[string]string
	edCopies  map[string][]app.MibBackup
	copyText  map[string]string
	edActs    []string
}

func (f *fakeEditor) MibEditorList() ([]mib.FileInfo, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	var out []mib.FileInfo
	for _, name := range slices.Sorted(maps.Keys(f.edFiles)) {
		module, _, _ := strings.Cut(f.edFiles[name], " DEFINITIONS")
		out = append(out, mib.FileInfo{Name: name, Module: module, Bundled: name == "SNMPv2-TC"})
	}
	return out, nil
}

func (f *fakeEditor) noteFile(what string) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	f.edActs = append(f.edActs, what)
}

func (f *fakeEditor) fileActs() []string {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	return slices.Clone(f.edActs)
}

func (f *fakeEditor) MibEditorRevealFile(name string) error { f.noteFile("reveal " + name); return nil }

func (f *fakeEditor) MibEditorDuplicateFile(name, newName string) error {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	if _, ok := f.edFiles[newName]; ok {
		return errors.New(newName + " already exists")
	}
	f.edFiles[newName] = f.edFiles[name]
	return nil
}

func (f *fakeEditor) MibEditorDeleteFiles(names []string) ([]string, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	var moved []string
	for _, n := range names {
		id := n + ".1.deleted"
		f.edDeleted[id], f.copyText[id] = n, f.edFiles[n]
		delete(f.edFiles, n)
		moved = append(moved, n)
	}
	return moved, nil
}

func (f *fakeEditor) MibEditorBackups(name string) ([]app.MibBackup, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	return slices.Clone(f.edCopies[name]), nil
}

func (f *fakeEditor) MibEditorDeletedFiles() ([]app.MibBackup, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	var out []app.MibBackup
	for _, id := range slices.Sorted(maps.Keys(f.edDeleted)) {
		out = append(out, app.MibBackup{ID: id, Name: f.edDeleted[id], SavedAt: "2026-12-15T10:00:00Z", Size: 2048, Deleted: true})
	}
	return out, nil
}

func (f *fakeEditor) MibEditorReadBackup(id string) (string, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	text, ok := f.copyText[id]
	if !ok {
		return "", errors.New("no copy " + id)
	}
	return text, nil
}

func (f *fakeEditor) MibEditorRestoreDeleted(id string) (string, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	name := f.edDeleted[id]
	f.edFiles[name] = f.copyText[id]
	delete(f.edDeleted, id)
	return name, nil
}

func (f *fakeEditor) MibEditorBundledContent(name string) (string, error) { return "BUNDLED", nil }

func (f *fakeEditor) MibEditorModuleRoot(module string) string {
	if module == "ACME-MIB" {
		return "1.3.6.1.2.1"
	}
	return ""
}

func (f *fakeEditor) MibFilesOff() map[string]bool {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	return maps.Clone(f.edOff)
}

func (f *fakeEditor) RenameMibFile(from, to string) error {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	if strings.ContainsAny(to, "/\\") {
		return errors.New("a name, not a path")
	}
	if _, ok := f.edFiles[to]; ok {
		return errors.New(to + " already exists")
	}
	f.edFiles[to] = f.edFiles[from]
	delete(f.edFiles, from)
	if d, ok := f.drafts[from]; ok {
		f.drafts[to] = d
		delete(f.drafts, from)
	}
	if f.edOff[from] {
		f.edOff[to] = true
		delete(f.edOff, from)
	}
	return nil
}

// fakeAnalysis finds what the tests write: a misspelt type is an error, a
// word UNUSED an unused import, an OBJECT-TYPE an entry of the outline.
func fakeAnalysis(content string) mib.Analysis {
	var an mib.Analysis
	errs := 0
	for i, line := range strings.Split(content, "\n") {
		if c := strings.Index(line, "Integerr32"); c >= 0 {
			an.Diagnostics = append(an.Diagnostics, mib.Diagnostic{Line: i + 1, Column: c + 1, Severity: "error", Code: "unknown-type", Message: "no type Integerr32", Symbol: "Integerr32"})
			errs++
		}
		if c := strings.Index(line, "UNUSED"); c >= 0 {
			an.Diagnostics = append(an.Diagnostics, mib.Diagnostic{Line: i + 1, Column: c + 1, Severity: "info", Code: "unused-import", Message: "imported, never used", Symbol: fmt.Sprintf("U%d", i)})
		}
		if strings.Contains(line, "OBJECT-TYPE") {
			an.Outline = append(an.Outline, mib.OutlineItem{Name: strings.Fields(line)[0], Kind: "object", Line: i + 1, Column: 1})
		}
	}
	an.Verdict = mib.Verdict{Level: "ok"}
	if errs > 0 {
		an.Verdict = mib.Verdict{Level: "error", Count: errs}
	}
	return an
}

func (f *fakeEditor) MibEditorRead(name string) (mib.Source, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	text, ok := f.edFiles[name]
	if !ok {
		return mib.Source{}, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	s := mib.Source{Name: name, Content: text, Eol: "lf", Encoding: "utf-8", Sha256: "sha:" + text, Bundled: name == "SNMPv2-TC"}
	s.SetAnalysis(fakeAnalysis(text))
	return s, nil
}

func (f *fakeEditor) MibEditorReadAs(name, enc string) (mib.Source, error) {
	s, err := f.MibEditorRead(name)
	s.Encoding = enc
	return s, err
}

func (f *fakeEditor) MibEditorReopenExternalAs(string) (mib.Source, error) {
	return mib.Source{}, errors.New("nothing opened from outside")
}

func (f *fakeEditor) MibEditorOpenExternal() (mib.Source, error) {
	text := "EXT-MIB DEFINITIONS ::= BEGIN\nEND\n"
	s := mib.Source{Name: "EXT-MIB", Path: "/far/EXT-MIB.txt", External: true, Content: text, Eol: "lf", Encoding: "utf-8"}
	s.SetAnalysis(fakeAnalysis(text))
	return s, nil
}

func (f *fakeEditor) MibEditorEncodings() []string { return []string{"utf-8", "windows-1252"} }

func (f *fakeEditor) MibEditorAnalyse(_, content string) mib.Analysis { return fakeAnalysis(content) }

func (f *fakeEditor) MibEditorSave(name, content, sha string, force bool) (mib.SaveResult, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	if f.conflict && !force {
		return mib.SaveResult{Conflict: true}, nil
	}
	f.edFiles[name] = content
	f.edSaved, f.forced = append(f.edSaved, name), append(f.forced, force)
	return mib.SaveResult{Saved: true, Sha256: "sha:" + content}, nil
}

func (f *fakeEditor) MibEditorRestoreBundled(name string) (mib.Source, error) {
	f.edMu.Lock()
	f.edFiles[name] = "BUNDLED"
	f.edMu.Unlock()
	return f.MibEditorRead(name)
}

func (f *fakeEditor) MibEditorSymbols() mib.Catalogue {
	return mib.Catalogue{Symbols: []mib.Symbol{
		{Name: "ifIndex", Module: "IF-MIB"}, {Name: "ifDescr", Module: "IF-MIB"},
		{Name: "sysDescr", Module: "SNMPv2-MIB", Oid: "1.3.6.1.2.1.1.1"}, {Name: "acmeTemp", Module: "ACME-MIB"},
	}}
}

func (f *fakeEditor) MibEditorFixImports(content string) mib.ImportFix {
	return mib.ImportFix{Content: strings.Replace(content, "BEGIN", "BEGIN\nIMPORTS ifIndex FROM IF-MIB;", 1), Missing: []mib.MissingImport{{Symbol: "ifIndex"}}}
}

func (f *fakeEditor) MibEditorQuickFix(content, code string, symbols []string) mib.QuickFixResult {
	f.edMu.Lock()
	f.quick = append(f.quick, code+":"+strings.Join(symbols, ","))
	f.edMu.Unlock()
	n := strings.Count(content, "UNUSED")
	return mib.QuickFixResult{Content: strings.ReplaceAll(content, "UNUSED", "used"), Fixed: make([]string, n)}
}

func (f *fakeEditor) MibEditorRepair(content string) mib.RepairResult { return mib.RepairResult{} }

func (f *fakeEditor) MibEditorSaveDraft(name, content string) error {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	f.drafts[name] = content
	return nil
}

func (f *fakeEditor) MibEditorReadDraft(name string) (string, error) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	return f.drafts[name], nil
}

func (f *fakeEditor) MibEditorDiscardDraft(name string) error {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	delete(f.drafts, name)
	return nil
}

func (f *fakeEditor) MibEditorSetMutedRules(codes []string) []string {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	f.mutedAsked = append(f.mutedAsked, codes)
	return slices.DeleteFunc(slices.Clone(codes), func(c string) bool { return !mib.Mutable(c) })
}

func (f *fakeEditor) RebuildMibs() mib.Reloaded {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	f.rebuilt++
	return mib.Reloaded{Health: mib.Health{Ok: true, Modules: 3}}
}

func (f *fakeEditor) draft(name string) (string, bool) {
	f.edMu.Lock()
	defer f.edMu.Unlock()
	d, ok := f.drafts[name]
	return d, ok
}

const acmeMib = "ACME-MIB DEFINITIONS ::= BEGIN\nacmeTemp OBJECT-TYPE\n    SYNTAX Integerr32\nEND\n"

// editorShell is a shell on the MIB tab's Editor view over two files.
func editorShell(t *testing.T) (*shell, *mibEditor) {
	t.Helper()
	s := newShell(t, 1400)
	s.app.edFiles = map[string]string{"ACME-MIB": acmeMib, "OTHER-MIB": "OTHER-MIB DEFINITIONS ::= BEGIN\nEND\n"}
	s.app.drafts = map[string]string{}
	s.app.edOff, s.app.edDeleted = map[string]bool{}, map[string]string{}
	s.app.edCopies, s.app.copyText = map[string][]app.MibBackup{}, map[string]string{}
	s.u.showMibView(true)
	e := &s.u.editor
	s.settle("the files", func() bool { return len(e.files) == 2 })
	return s, e
}

// type writes text at the caret as the keyboard does.
func (s *shell) typeText(e *mibEditor, text string) {
	// A click on the list leaves the keyboard there, as the webview's
	// does: the text is clicked into to be typed in.
	if !s.gtx.Focused(e.surface.ed) {
		s.gtx.Execute(key.FocusCmd{Tag: e.surface.ed})
		s.frame()
	}
	start, end := e.surface.ed.Selection()
	s.r.Queue(key.EditEvent{Range: key.Range{Start: start, End: end}, Text: text})
	s.frame()
}

func (s *shell) openFile(e *mibEditor, name string) {
	s.t.Helper()
	s.push(clickOf(e.fileRows, name))
	s.settle("the file open", func() bool { return e.src != nil && e.src.Name == name })
	s.frame()
}

// A frame is drawn between two letters, and looks at the text past the caret.
func TestWhatIsTypedGoesWhereTheCaretIs(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	e.surface.ed.SetCaret(0, 0)
	const typed = "-- one two, three "
	for _, r := range typed {
		s.typeText(e, string(r))
	}
	if got := e.surface.text(); got != typed+acmeMib {
		t.Fatalf("typed: %.60q", got)
	}
}

func TestTheEditorOpensEditsAndSavesAFile(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	if got := e.surface.text(); got != acmeMib {
		t.Fatalf("on the surface: %q", got)
	}
	if len(e.listed()) != 1 || len(e.surface.diags) != 1 {
		t.Errorf("the analysis it opened with: %v", e.listed())
	}
	if len(e.an.Outline) != 1 || e.an.Outline[0].Name != "acmeTemp" {
		t.Errorf("the outline: %v", e.an.Outline)
	}

	// Typing makes it unsaved, analysed after a pause, kept as a draft.
	e.surface.jumpTo(3, 19)
	s.frame()
	s.typeText(e, "X")
	if !e.dirty() || !e.checking {
		t.Fatalf("typed: dirty %v, checking %v, %q", e.dirty(), e.checking, e.buffer)
	}
	if !strings.Contains(e.buffer, "IntegerXr32") {
		t.Errorf("the buffer: %q", e.buffer)
	}
	s.settle("the analysis", func() bool { return !e.checking })
	if len(e.listed()) != 0 {
		t.Errorf("the type is no longer misspelt, and still: %v", e.listed())
	}
	s.settle("the draft", func() bool { d, ok := s.app.draft("ACME-MIB"); return ok && d == e.buffer })

	said := s.settle("saved", func() bool {
		if !e.saving && e.dirty() {
			s.push(&e.save)
		}
		s.app.edMu.Lock()
		defer s.app.edMu.Unlock()
		return s.app.rebuilt == 1
	})
	if e.dirty() || e.src.Sha256 != "sha:"+e.buffer {
		t.Errorf("after the save: dirty %v, sha %q", e.dirty(), e.src.Sha256)
	}
	// Discarded in the background, beside the rebuild and not before it.
	s.settle("the draft gone", func() bool { _, ok := s.app.draft("ACME-MIB"); return !ok })
	s.settle("the reload said", func() bool { return len(s.said) > 0 && strings.Contains(strings.Join(s.said, "|"), "3 modules") })
	_ = said
	if !strings.Contains(strings.Join(s.said, "|"), "ACME-MIB saved.") {
		t.Errorf("said %q", s.said)
	}

	// Undo, from the toolbar, back to the text before the edit.
	s.push(&e.undo)
	if !strings.Contains(e.buffer, "Integerr32") || !e.dirty() {
		t.Errorf("undone: %q", e.buffer)
	}
}

// A load from anywhere else — Settings' Reload, the Library, a fetch — is
// followed: a file added to the folder is listed, as mibStatusStore asks again
// after every load. It was listed once, when the view was first drawn.
func TestTheEditorFollowsALoadFromElsewhere(t *testing.T) {
	s, e := editorShell(t)
	s.app.edMu.Lock()
	s.app.edFiles["NEW-MIB"] = "NEW-MIB DEFINITIONS ::= BEGIN\nEND\n"
	s.app.edMu.Unlock()
	s.frame()
	if len(e.files) != 2 {
		t.Fatalf("listed before any load: %d files", len(e.files))
	}
	s.u.reloadMibs(nil)
	s.settle("the new file listed", func() bool { return len(e.files) == 3 })
}

func TestTheEditorAsksBeforeLosingChanges(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	s.typeText(e, "-- note\n")
	if !e.dirty() {
		t.Fatal("not dirty")
	}

	// Another file asks first; Escape is Cancel.
	s.push(clickOf(e.fileRows, "OTHER-MIB"))
	if e.asking == nil {
		t.Fatal("another file opened over unsaved changes")
	}
	s.press(key.NameEscape, 0)
	if e.asking != nil || e.src.Name != "ACME-MIB" {
		t.Fatalf("after Escape: %v, %s", e.asking, e.src.Name)
	}
	s.push(clickOf(e.fileRows, "OTHER-MIB"))
	s.push(&e.askYes)
	s.settle("the other file", func() bool { return e.src.Name == "OTHER-MIB" })
	s.settle("the changes let go of", func() bool { _, ok := s.app.draft("ACME-MIB"); return !ok })

	// A file changed on disk is overwritten only when the person says so.
	s.app.conflict = true
	s.typeText(e, "-- mine\n")
	s.push(&e.save)
	s.settle("the conflict", func() bool { return e.asking != nil })
	s.push(&e.askYes)
	s.settle("forced", func() bool {
		s.app.edMu.Lock()
		defer s.app.edMu.Unlock()
		return len(s.app.forced) == 1 && s.app.forced[0]
	})
}

func TestTheEditorRecoversADraft(t *testing.T) {
	s, e := editorShell(t)
	s.app.drafts["ACME-MIB"] = "ACME-MIB DEFINITIONS ::= BEGIN\r\nEND\r\n"
	s.openFile(e, "ACME-MIB")
	if e.buffer != "ACME-MIB DEFINITIONS ::= BEGIN\nEND\n" || !e.dirty() {
		t.Errorf("recovered %q", e.buffer)
	}
	if !strings.Contains(strings.Join(s.said, "|"), "recovered") {
		t.Errorf("said %q", s.said)
	}

	// A file from outside keeps its draft under its path, not its name.
	s.push(&e.askNo) // nothing asked: the push is harmless
	e.src.Content = e.buffer
	s.push(&e.external)
	s.settle("the outside file", func() bool { return e.src.External })
	if draftKey(e.src) != "ext__far_EXT-MIB.txt" {
		t.Errorf("its draft: %q", draftKey(e.src))
	}
}

func TestTheProblemTableFixesAndMutes(t *testing.T) {
	s, e := editorShell(t)
	s.app.edFiles["ACME-MIB"] = "ACME-MIB DEFINITIONS ::= BEGIN\nIMPORTS UNUSED\n UNUSED\nx Integerr32\nEND\n"
	s.openFile(e, "ACME-MIB")
	tb := &e.table
	if len(fixAllCodes(e.listed())) != 1 {
		t.Fatalf("fix all: %v", fixAllCodes(e.listed()))
	}
	s.push(clickOf(tb.fixAll, "unused-import"))
	s.settle("fixed", func() bool { return !strings.Contains(e.buffer, "UNUSED") })
	if !e.surface.canUndo() {
		t.Error("the fix is not one undoable edit")
	}
	s.push(&e.undo)
	s.settle("analysed again", func() bool { return !e.checking && len(e.listed()) == 3 })

	// Sorted by line, the first row is the first import.
	s.push(clickOf(tb.heads, "line"))
	if rows := e.shownProblems(); rows[0].Line != 2 {
		t.Fatalf("by line: %v", rows)
	}
	s.push(&tb.mute[0])
	s.settle("muted", func() bool { return slices.Contains(e.muted, "unused-import") })
	s.settle("the document", func() bool {
		st, _ := s.app.StateLoad()
		return st[mutedRulesKey] == `["unused-import"]`
	})
	if len(e.listed()) != 1 {
		t.Errorf("the muted rule is still listed: %v", e.listed())
	}
	s.push(clickOf(tb.unmute, "unused-import"))
	s.settle("unmuted", func() bool { return len(e.muted) == 0 })

	// Hidden, the errors leave the table; the copy is of what is shown.
	s.push(clickOf(tb.sevs, "error"))
	if rows := e.shownProblems(); len(rows) != 2 || rows[0].Severity == "error" {
		t.Errorf("errors hidden: %v", rows)
	}
}

func TestTheEditorTakesTheMutedRulesAtStart(t *testing.T) {
	s := newShell(t, 1400)
	s.app.edFiles, s.app.drafts = map[string]string{}, map[string]string{}
	s.u.adoptMutedRules(`["tabs","syntax"]`)
	s.settle("taken", func() bool { return len(s.u.editor.muted) == 1 })
	if s.u.editor.muted[0] != "tabs" {
		t.Errorf("muted %v", s.u.editor.muted)
	}
}

func TestTheLibraryOpensAFileInTheEditor(t *testing.T) {
	s, e := editorShell(t)
	s.u.showMibView(false)
	s.frame()
	s.u.openInEditor("OTHER-MIB")
	s.settle("open in the editor", func() bool { return e.src != nil && s.u.lib.editor })
	if e.src.Name != "OTHER-MIB" {
		t.Errorf("opened %q", e.src.Name)
	}
}

func TestSnippetsAndSymbolsAreWrittenAtTheCaret(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "OTHER-MIB")
	e.surface.jumpTo(2, 1)
	s.u.editorInsert(snippetText(smiSnippets[0]))
	if !strings.Contains(e.buffer, "myObject OBJECT-TYPE") || !e.dirty() {
		t.Errorf("the snippet: %q", e.buffer)
	}
	s.settle("the loaded MIBs' names", func() bool { return len(e.catalogue.Symbols) > 0 })
	if got := matchingSymbols(e.catalogue, "if"); len(got) != 2 {
		t.Errorf("symbols: %v", got)
	}
	if matchingSymbols(e.catalogue, "i") != nil {
		t.Error("a symbol from one character")
	}
}

// Every snippet, severity and column is named in the window's language: a
// key built at run time is one keys_test.go cannot read.
func TestEveryEditorWordIsTranslated(t *testing.T) {
	s := newShell(t, 900)
	for _, sn := range smiSnippets {
		if got := s.u.snippetLabel(sn.Key); got == sn.Key || strings.HasPrefix(got, "mibEditor.") {
			t.Errorf("the snippet %s is named %q", sn.Key, got)
		}
	}
	for _, col := range problemColumns {
		if got := s.u.problemColumnTitle(col); got == col || strings.HasPrefix(got, "mibEditor.") {
			t.Errorf("the column %s is titled %q", col, got)
		}
	}
	if s.u.severityWord("hint") != s.u.severityWord("info") {
		t.Error("an unknown severity is not info")
	}
}

// A folder has thousands of files and a file hundreds of problems: what is done to them is read
// from the rows that are drawn, and what is said of them is worked out once.
func TestTheEditorGoesThroughWhatIsDrawn(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	files, statuses := slices.Clone(e.files), slices.Clone(e.statuses)
	for i := range 3000 {
		name := fmt.Sprintf("VENDOR-%04d-MIB", i)
		files = append(files, mib.FileInfo{Name: name})
		statuses = append(statuses, app.MibFileStatus{Name: name, Verdict: mib.Verdict{Level: "warning", Count: 1}})
	}
	e.setFiles(files)
	e.statuses = statuses
	e.an.Diagnostics, e.an.Outline = nil, nil
	for i := range 600 {
		e.an.Diagnostics = append(e.an.Diagnostics, mib.Diagnostic{Severity: "warning", Code: "unused-import", Line: i + 1, Message: "not used"})
		e.an.Outline = append(e.an.Outline, mib.OutlineItem{Name: fmt.Sprintf("acmeThing%d", i), Kind: "object", Line: i + 1})
	}
	s.frame()
	if n := len(e.fa.rowTags); n == 0 || n > 200 {
		t.Errorf("%d rows of files are listened to", n)
	}
	if n, m := len(e.table.drawn), len(e.outlineDrawn); n == 0 || n > 100 || m == 0 || m > 100 {
		t.Errorf("%d problems and %d definitions are listened to", n, m)
	}
	if n := testing.AllocsPerRun(10, func() { e.verdicts() }); n != 0 {
		t.Errorf("the verdicts were worked out again, with nothing changed: %v allocations", n)
	}

	press := func(at f32.Point, button pointer.Buttons, mods key.Modifiers) {
		s.r.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: button, Position: at, Modifiers: mods},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at, Modifiers: mods},
		)
		s.frame()
	}
	at := f32.Pt(450, 100)
	for ; len(e.fa.menuNames) == 0 && at.Y < 700; at.Y += 10 {
		press(at, pointer.ButtonSecondary, 0)
	}
	at.Y -= 10
	s.press(key.NameEscape, 0)
	// A row is pressed as soon as it is seen, before another frame is drawn.
	e.fileList.ScrollTo(2000)
	s.frame()
	drawn := slices.Clone(e.fa.drawn)
	press(at, pointer.ButtonSecondary, 0)
	if got := e.fa.menuNames; len(got) != 1 || !slices.Contains(drawn, got[0]) {
		t.Errorf("the menu is about %v, and the rows were those of %v", got, drawn)
	}
	s.press(key.NameEscape, 0)

	// Shift goes from one row to another through those that are not drawn.
	press(at, pointer.ButtonPrimary, 0)
	s.frame()
	first := e.fa.anchor
	e.fileList.ScrollTo(2500)
	s.frame()
	press(at, pointer.ButtonPrimary, key.ModShift)
	s.frame()
	if got := e.fa.selected; len(got) != 501 || got[0] != first {
		t.Errorf("from %s to 500 files further, %d are selected", first, len(got))
	}
	// Those that are gone leave the selection.
	e.setFiles(files[:2400])
	if got := e.fa.selected; len(got) == 0 || got[len(got)-1] != files[2399].Name {
		t.Errorf("of the files that are left, %d are selected", len(got))
	}
}

// What is kept of one frame to the next is what would be worked out again, whatever changed.
func TestWhatTheEditorKeepsIsNeverOld(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	said := func(level string) []app.MibFileStatus {
		return []app.MibFileStatus{{Name: "ACME-MIB", Verdict: mib.Verdict{Level: level, Count: 1}, Loaded: true}, {Name: "OTHER-MIB", Verdict: mib.Verdict{Level: "ok"}}}
	}
	other := *e.src
	other.Name = "OTHER-MIB"
	outside := other
	outside.External = true
	for _, c := range []struct {
		what   string
		change func()
	}{
		{"as it opened", func() {}},
		{"another list", func() { e.statuses = said("warning") }},
		{"another list of the same size", func() { e.statuses = said("error") }},
		{"typed in", func() { e.buffer += "-- mine"; e.an.Verdict = mib.Verdict{Level: "failed", Count: 1} }},
		{"analysed again", func() { e.an.Verdict = mib.Verdict{Level: "warning", Count: 4} }},
		{"the same level, another count", func() { e.an.Verdict.Count = 5 }},
		{"another file", func() { e.src = &other }},
		{"a file from outside", func() { e.src = &outside }},
		{"as it was read", func() { e.src = &other; e.buffer = other.Content }},
		{"nothing open", func() { e.src = nil }},
		{"no list", func() { e.statuses = nil }},
	} {
		c.change()
		var live *mib.Verdict
		if e.dirty() {
			live = &e.an.Verdict
		}
		want := verdictMap(e.statuses, e.openName(), live)
		if got, counts := e.verdicts(); !maps.Equal(got, want) || !maps.Equal(counts, countFileVerdicts(want)) {
			t.Errorf("%s: %v, %v\nwant %v", c.what, got, counts, want)
		}
	}

	names := func(names ...string) (c mib.Catalogue) {
		for _, n := range names {
			c.Symbols = append(c.Symbols, mib.Symbol{Name: n})
		}
		return c
	}
	for _, c := range []struct {
		what   string
		change func()
		want   int
	}{
		{"one letter", func() { e.catalogue = names("acmeTemp", "acmeFan"); e.symbolFilter.SetText("a") }, 0},
		{"two", func() { e.symbolFilter.SetText("ac") }, 2},
		{"another filter", func() { e.symbolFilter.SetText("FAN") }, 1},
		{"other names, as many", func() { e.catalogue = names("acmeFan", "acmeFans") }, 2},
		{"no name", func() { e.catalogue = names() }, 0},
	} {
		c.change()
		if got := e.foundSymbols(); len(got) != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
		if n := testing.AllocsPerRun(10, func() { e.foundSymbols() }); n > 1 { // the filter's text
			t.Errorf("%s: looked for again, with nothing changed: %v allocations", c.what, n)
		}
	}
}
