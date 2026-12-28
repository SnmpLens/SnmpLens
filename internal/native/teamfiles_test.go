package native

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/internal/team"
)

// fakeShared is a window's copy of its server's files.
type fakeShared struct {
	copyMu   sync.Mutex
	copying  app.FilesState
	wrote    map[string]library.File
	ownMibs  []string
	followed int
}

func (f *fakeShared) SharedFiles() app.FilesState {
	f.copyMu.Lock()
	defer f.copyMu.Unlock()
	return f.copying
}
func (f *fakeShared) FollowSharedFiles() {
	f.copyMu.Lock()
	defer f.copyMu.Unlock()
	f.followed++
}
func (f *fakeShared) SharedFile(kind library.Kind, name string) (library.File, bool) {
	f.copyMu.Lock()
	defer f.copyMu.Unlock()
	is, ok := f.wrote[string(kind)+" "+name]
	return is, ok
}
func (f *fakeShared) MibsOfThisComputer() ([]string, error) {
	f.copyMu.Lock()
	defer f.copyMu.Unlock()
	return slices.Clone(f.ownMibs), nil
}

func (f *fakeShared) copyIs(change func()) {
	f.copyMu.Lock()
	defer f.copyMu.Unlock()
	change()
}

// atMibs has the window of a team open its settings on the MIBs.
func atMibs(t *testing.T, role accounts.Role, mibs bool) (*shell, *mibsForm) {
	t.Helper()
	s := newMember(t, 1400, role)
	s.app.isAt(atServer(role, func(st *app.TeamState) { st.Mibs = mibs }))
	s.app.folders = []app.MibFolder{{Path: "/cfg/servers/ab12/mibs", Default: true, Files: 21}}
	s.press(",", key.ModShortcut)
	s.u.settings.nav.Selected = 1
	s.frame()
	f := &s.u.settings.mibs
	s.settle("the section", func() bool { return f.folders != nil && f.src.info != nil })
	s.frame()
	return s, f
}

// The section is about the server's MIBs: this computer's folders are not offered, how its copy
// is doing is said, and its own MIBs may be given.
func TestTheSettingsAreAboutTheTeamsMibs(t *testing.T) {
	s, f := atMibs(t, accounts.Reader, true)
	s.wants("The team's MIBs", "Paris keeps them, and this computer has a copy of them all.", "The copy is what the server has.")
	for _, no := range []string{"/usr/share/snmp/mibs", s.u.tr.T("settings.mibs.addCustomTitle"), "of this computer"} {
		if strings.Contains(s.drawn(), no) {
			t.Errorf("%q is drawn", no)
		}
	}
	s.app.copyIs(func() { s.app.copying = app.FilesState{Following: true, Coming: 120, All: 480} })
	s.frame()
	s.wants("120 of 480 files received")
	s.app.copyIs(func() { s.app.copying = app.FilesState{Following: true} })
	s.frame()
	s.wants("Looking at what the server has…")
	s.app.copyIs(func() { s.app.copying = app.FilesState{Failed: errors.New("no space left on device")} })
	s.frame()
	s.wants("This copy is not what the server has: no space left on device")
	s.push(&s.u.shared.retry)
	if s.app.followed != 1 {
		t.Errorf("tried again %d times", s.app.followed)
	}

	s.app.copyIs(func() {
		s.app.copying, s.app.ownMibs = app.FilesState{}, []string{"/cfg/mibs/ACME-MIB", "/vendor/BOX-MIB.my"}
	})
	s.app.importAs = map[string][]app.MibImportResult{"/cfg/mibs/ACME-MIB": {
		{FileName: "ACME-MIB", Module: "ACME-MIB", StoredAs: "ACME-MIB", Outcome: app.ImportOutcomeImported, Success: true},
		{FileName: "BOX-MIB.my", Module: "BOX-MIB", StoredAs: "BOX-MIB.my", Outcome: app.ImportOutcomeImported, Success: true}}}
	s.u.readMibs()
	s.settle("this computer's", func() bool { return len(s.u.shared.own) == 2 })
	s.frame()
	s.wants("2 MIBs of this computer are not on the server.")
	s.app.copyIs(func() { s.app.ownMibs = nil })
	s.push(&s.u.shared.give)
	s.settle("they are given", func() bool { return !s.u.imp.running && len(s.u.shared.own) == 0 })
	if calls := s.app.moduleCalls(); !slices.Contains(calls, "import /cfg/mibs/ACME-MIB,/vendor/BOX-MIB.my") {
		t.Errorf("asked %q", calls)
	}
	if f.clicks["/cfg/servers/ab12/mibs"] == nil {
		t.Error("its folder has no buttons")
	}
}

// Whoever may not change the MIBs reads them all the same: what changes them is off and says
// who may, and nothing is asked of the server.
func TestTheMibsAreReadByWhoeverMayNotChangeThem(t *testing.T) {
	s, f := atMibs(t, accounts.Operator, false)
	s.app.copyIs(func() { s.app.ownMibs = []string{"/cfg/mibs/ACME-MIB"} })
	s.u.readMibs()
	s.settle("this computer's", func() bool { return len(s.u.shared.own) == 1 })
	s.frame()
	folder := f.clicks["/cfg/servers/ab12/mibs"]
	for name, c := range map[string]any{"Import": &s.u.imp.settings, "Enable all": &folder.on, "Disable all": &folder.off, "Give": &s.u.shared.give} {
		if s.u.team.tips[c] == nil {
			t.Errorf("%s does not say who may", name)
		}
	}
	for name, c := range map[string]bool{"Import": s.shows(&s.u.imp.settings), "Enable all": s.shows(&folder.on), "Give": s.shows(&s.u.shared.give)} {
		if c {
			t.Errorf("%s can be pressed", name)
		}
	}
	if !s.shows(&folder.open) || !s.shows(&f.reload) {
		t.Error("the folder cannot be opened, or the MIBs loaded again")
	}
	s.press(key.NameEscape, 0)

	s.app.edFiles = map[string]string{"ACME-MIB": acmeMib, "OTHER-MIB": "OTHER-MIB DEFINITIONS ::= BEGIN\nEND\n"}
	s.app.drafts, s.app.edOff = map[string]string{}, map[string]bool{}
	s.u.showMibView(true)
	e := &s.u.editor
	s.settle("the files", func() bool { return len(e.files) == 2 })
	s.openFile(e, "ACME-MIB")
	s.wants("what you write here stays on this computer")
	s.typeText(e, "-- mine\n")
	if !e.dirty() || s.shows(&e.save) {
		t.Errorf("written in: %v, and Save can be pressed", e.dirty())
	}
	why := s.u.tr.T("native.team.only.mibs")
	n := len(s.said)
	s.u.editorSave(false)
	s.focusRow(e, "ACME-MIB")
	s.press(key.NameDeleteForward, 0)
	s.press(key.NameF2, 0)
	s.settle("each is said", func() bool { return len(s.said) == n+3 })
	if e.asking != nil || e.fa.naming != nil || len(s.app.edSaved) > 0 || !slices.Equal(s.said[n:], []string{why, why, why}) {
		t.Errorf("asked %v, naming %v, saved %q, said %q", e.asking, e.fa.naming, s.app.edSaved, s.said[n:])
	}
	s.u.openFileMenu([]string{"ACME-MIB"})
	var offered []string
	for i, it := range e.fa.menuItems {
		if it.line && (i == 0 || e.fa.menuItems[i-1].line || i == len(e.fa.menuItems)-1) {
			t.Error("a line with nothing on one side")
		}
		if changesFiles[it.action] {
			offered = append(offered, it.action)
		}
	}
	if len(offered) > 0 || len(e.fa.menuItems) < 8 {
		t.Errorf("the menu offers %q, of %d", offered, len(e.fa.menuItems))
	}
	if got := s.u.fileEntries(listMenu()); len(got) != 2 || got[0].action != "openFolder" {
		t.Errorf("the list's menu: %+v", got)
	}

	// The same, for whoever may.
	s.app.isAt(atServer(accounts.Reader, func(st *app.TeamState) { st.Mibs = true }))
	s.frame()
	s.u.openFileMenu([]string{"ACME-MIB"})
	if !slices.ContainsFunc(e.fa.menuItems, func(it fileEntry) bool { return it.action == "rename" }) || len(s.u.fileEntries(listMenu())) != 3 {
		t.Errorf("the menu of whoever may: %+v", e.fa.menuItems)
	}
	s.frame()
	if strings.Contains(s.drawn(), "what you write here stays on this computer") {
		t.Error("whoever may is told they may not")
	}
}

// Every word an entry may be left out by is one the menus have.
func TestWhatIsLeftOutOfTheMenusIsInThem(t *testing.T) {
	s, e := editorShell(t)
	there := map[string]bool{}
	add := func(items []fileEntry) {
		for _, it := range items {
			there[it.action] = true
		}
	}
	add(listMenu())
	files := slices.Clone(e.files)
	files[0].Bundled, files[0].Modified, files[0].Name, files[1].Module = true, true, "acme.txt", files[0].Module
	files = append(files, files[1])
	files[2].Name, files[2].Module = "box.txt", files[0].Module
	for _, off := range []bool{true, false} {
		for _, f := range files {
			add(fileMenu([]string{f.Name}, files, func(string) bool { return off }, nil))
		}
	}
	for a := range changesFiles {
		if !there[a] {
			t.Errorf("no menu has %q", a)
		}
	}
	_ = s
}

// changed is what the window is told once its copy has followed the server.
func (s *shell) changed(kinds ...library.Kind) { s.u.m.onEvent("team:library", kinds) }

// The file open in the editor is what the server has: shown again when somebody changes it, at
// the line it was read at, and kept as it is, which is said, when it is being written in.
func TestTheFileOpenFollowsTheTeam(t *testing.T) {
	s, e := editorShell(t)
	s.app.isAt(atServer(accounts.Operator, func(st *app.TeamState) { st.Mibs = true }))
	s.u.team.begun = true
	s.openFile(e, "ACME-MIB")
	e.surface.jumpTo(3, 5)
	s.frame()

	theirs := strings.Replace(acmeMib, "Integerr32", "Integer32", 1)
	write := func(text, who string) {
		s.app.edMu.Lock()
		defer s.app.edMu.Unlock()
		if text == "" {
			delete(s.app.edFiles, "ACME-MIB")
		} else {
			s.app.edFiles["ACME-MIB"] = text
		}
		s.app.copyIs(func() {
			s.app.wrote = map[string]library.File{"mib ACME-MIB": {Name: "ACME-MIB", Sum: text, By: who, At: time.Now()}}
		})
	}
	loads := func() int {
		n := 0
		for _, c := range s.app.mibCalls() {
			if c == "load" {
				n++
			}
		}
		return n
	}
	write(theirs, "bob")
	was := loads()
	for range 5 {
		s.changed(library.MIBs)
		s.frame()
	}
	if s.settle("it is shown again", func() bool { return e.buffer == theirs }); e.dirty() {
		t.Error("what somebody else wrote is said to be unsaved")
	}
	if n := loads() - was; n != 1 {
		t.Errorf("five changes at once loaded the MIBs %d times", n)
	}
	s.settle("the caret", func() bool { line, col := e.surface.ed.CaretPos(); return line == 2 && col == 4 })
	if len(e.listed()) != 0 {
		t.Errorf("the analysis is that of the text there was: %v", e.listed())
	}
	s.settle("who did is said", func() bool { return slices.Contains(s.said, "bob has changed ACME-MIB: it is shown as it is now.") })

	s.typeText(e, "-- mine\n")
	mine := e.buffer
	write(acmeMib, "bob")
	s.changed(library.MIBs)
	s.settle("it is said", func() bool {
		return slices.Contains(s.said, "bob has changed ACME-MIB, which you are writing in: your text stays, and saving will ask.")
	})
	if e.buffer != mine || !e.dirty() {
		t.Errorf("what was being written is gone: %q", e.buffer)
	}
	// Saving says whose version it would take the place of, as the copy knows it by then.
	s.app.conflict = true
	s.app.copyIs(func() { s.app.wrote = nil })
	s.push(&e.save)
	s.settle("it is asked", func() bool { return e.asking != nil })
	s.wants("Somebody has changed this file since you opened it")
	write(acmeMib, "ana")
	s.frame()
	s.wants("ana has changed this file since you opened it", "Theirs is kept among the earlier versions.")
	s.push(&e.askNo)

	write("", "")
	s.changed(library.MIBs)
	s.settle("it is said", func() bool {
		return slices.ContainsFunc(s.said, func(x string) bool { return strings.HasPrefix(x, "ACME-MIB, which you are writing in, is no longer") })
	})
	if e.src == nil || e.buffer != mine {
		t.Error("what was being written went with the file")
	}
	s.push(&e.revert)
	s.push(&e.askYes)
	s.changed(library.MIBs)
	s.settle("it is closed", func() bool { return e.src == nil })
	s.settle("it is said", func() bool { return slices.Contains(s.said, "ACME-MIB is no longer on the server.") })
}

// The MIBs are not loaded again under an import, nor under a save, but after it.
func TestTheMibsWaitForWhatIsUnderWay(t *testing.T) {
	s, e := editorShell(t)
	s.app.isAt(atServer(accounts.Admin, func(st *app.TeamState) { st.Mibs = true }))
	s.u.team.begun = true
	was := len(s.app.mibCalls())
	for _, busy := range []*bool{&s.u.imp.running, &e.saving, &s.u.mib.loading} {
		*busy = true
		s.changed(library.MIBs)
		s.frame()
		s.u.shared.mibsAt = time.Now().Add(-time.Second)
		s.frame()
		if n := len(s.app.mibCalls()); n != was {
			t.Fatalf("loaded meanwhile: %q", s.app.mibCalls()[was:])
		}
		*busy = false
		s.settle("they are", func() bool { return len(s.app.mibCalls()) > was && !s.u.mib.loading })
		was = len(s.app.mibCalls())
	}
}

// What the server refuses of a whole import is said once, in the window's words, and what it
// refuses of some files is in the report, in the same words.
func TestAnImportTheServerRefuses(t *testing.T) {
	s, _ := atMibs(t, accounts.Operator, true)
	refused := func(file string, err interface{ ErrorCode() string }) app.MibImportResult {
		return app.MibImportResult{FileName: file, Module: strings.ToUpper(file), Outcome: app.ImportOutcomeError, Reason: app.ImportErrorWrite, Error: "refused", Code: err.ErrorCode()}
	}
	all := []app.MibImportResult{refused("a", team.NotYours), refused("b", team.NotYours)}
	some := []app.MibImportResult{refused("a", engine.ErrOvertaken), refused("b", library.ErrFull),
		{FileName: "c", Module: "C", StoredAs: "C", Outcome: app.ImportOutcomeImported, Success: true}}
	s.app.importAs = map[string][]app.MibImportResult{"all": all, "some": some}
	n := len(s.said)
	s.u.importPaths([]string{"all"})
	s.settle("it is said", func() bool { return !s.u.imp.running && len(s.said) > n })
	if got := s.said[n:]; !slices.Equal(got, []string{s.u.refusal(team.NotYours.Code)}) || s.u.imp.report != nil {
		t.Errorf("said %q, and the report is %v", got, s.u.imp.report)
	}
	s.u.importPaths([]string{"some"})
	s.settle("the report", func() bool { return s.u.imp.report != nil })
	s.frame()
	s.wants(s.u.refusal(engine.ErrOvertaken.ErrorCode()), s.u.refusal(library.ErrFull.ErrorCode()))
}

// A picture that is another by now is read again, and the others are not.
func TestThePicturesFollowTheTeam(t *testing.T) {
	s := newMember(t, 1400, accounts.Operator)
	s.app.copyIs(func() {
		s.app.wrote = map[string]library.File{"picture rack.png": {Sum: "1"}, "picture site.png": {Sum: "1"}}
	})
	rack, site, none := s.u.picture("rack.png"), s.u.picture("site.png"), s.u.picture("none.png")
	s.settle("they are read", func() bool { return rack.missing && site.missing && none.missing })
	rack.missing, site.missing = false, false // there are none here
	s.app.copyIs(func() { s.app.wrote["picture site.png"] = library.File{Sum: "2"} })
	s.changed(library.Pictures)
	s.frame()
	if p := s.u.dash.pictures; len(p) != 1 || p["rack.png"] != rack {
		t.Errorf("kept %v", p)
	}
}

// Presets are for operators, and pictures for those who see every target.
func TestWhoMayAddPresetsAndPictures(t *testing.T) {
	for _, c := range []struct {
		role             accounts.Role
		groups           []string
		presets, picture bool
	}{
		{accounts.Reader, nil, false, false},
		{accounts.Operator, nil, true, true},
		{accounts.Operator, []string{"g1"}, true, false},
	} {
		s := newMember(t, 1400, c.role)
		s.app.isAt(atServer(c.role, func(st *app.TeamState) { st.Groups = c.groups }))
		s.press(",", key.ModShortcut)
		s.u.openSection("presets")
		s.frame()
		f := &s.u.settings.presets
		s.settle("the section", func() bool { return len(f.backgrounds) > 0 && f.rows["bg:rack.png"] != nil })
		s.frame()
		if got := s.shows(&f.addBg); got != c.picture || s.shows(&f.rows["bg:rack.png"].remove) != got {
			t.Errorf("%s %v adds or removes a picture: %v", c.role, c.groups, got)
		}
		s.push(&f.models)
		s.frame()
		if got := s.shows(&s.u.watching.library.add); got != c.presets {
			t.Errorf("%s %v adds a model: %v", c.role, c.groups, got)
		}
	}
}
