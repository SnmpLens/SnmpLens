package native

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
)

// A version set aside is chosen as importReport.js chooses it, case for case
// (tests/importreport.test.mjs).
func TestAVersionSetAsideIsChosenAsTheWebviewDoes(t *testing.T) {
	loads := []mib.MibLoadResult{{FileName: "BOX-MIB.mib", Success: true, Warnings: []mib.Diagnostic{{Code: "escaped-quote", Line: 8, Message: "x"}}}}
	statuses := []app.MibFileStatus{{Name: "BOX-MIB.mib", Verdict: mib.Verdict{Level: "warning", Count: 1}}}
	rep := buildImportReport([]app.MibImportResult{
		{FileName: "pack/box/2.0/box.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeImported, Date: "2023-04-01", Success: true, Source: "C:/drop/pack/box/2.0/box.mib"},
		{FileName: "pack/box/1.0/box.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeSetAside, Reason: "older", Date: "2019-01-01", Success: true, Source: "C:/drop/pack/box/1.0/box.mib"},
		{FileName: "pack/box/2.1/box.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeSetAside, Reason: "unparsable", Success: true},
	}, loads, statuses)
	older := rep.modules[0].setAside[0]
	if !canChoose(older) || canChoose(rep.modules[0].setAside[1]) || canChoose(setAsideVersion{path: "x", reason: "identical"}) {
		t.Error("the versions that can be chosen are not the webview's")
	}
	after := chooseVersion(rep, "BOX-MIB", older,
		app.MibImportResult{StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeReplaced, Date: "2019-01-01", Replaced: "BOX-MIB.mib", Success: true},
		loads, []app.MibFileStatus{{Name: "BOX-MIB.mib", Loaded: true, Verdict: mib.Verdict{Level: "ok"}}})
	row := after.modules[0]
	if row.source != "pack/box/1.0/box.mib" || row.date != "2019-01-01" || row.outcome != app.ImportOutcomeReplaced || row.load.status != "ok" {
		t.Errorf("the row: %+v", row)
	}
	if want := []setAsideVersion{{"pack/box/2.0/box.mib", "C:/drop/pack/box/2.0/box.mib", importChosen, "2023-04-01"}, {"pack/box/2.1/box.mib", "", "unparsable", ""}}; !reflect.DeepEqual(row.setAside, want) {
		t.Errorf("set aside: %+v", row.setAside)
	}
	if after.counts.warned != 0 || after.counts.setAside != rep.counts.setAside {
		t.Errorf("the counts: %+v", after.counts)
	}
	if rep.modules[0].source != "pack/box/2.0/box.mib" || len(rep.modules[0].setAside) != 2 || rep.modules[0].setAside[0] != older {
		t.Errorf("the original report changed: %+v", rep.modules[0])
	}
}

// Files chosen from the Library are imported, the folder listed again and the
// MIBs loaded; a report with something to say opens over the window, a
// version it set aside can be used instead, and Escape closes it.
func TestFilesAreImportedFromTheWindow(t *testing.T) {
	s := newShell(t, 1400)
	f, i := s.app, &s.u.imp
	fd := &fakeDialogs{picked: []string{"/home/me/box.zip"}}
	s.u.files = fd
	kept := app.MibImportResult{FileName: "box.zip/2.0/box.mib", Source: "/home/me/box.zip/2.0/box.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeImported, Success: true}
	aside := app.MibImportResult{FileName: "box.zip/1.0/box.mib", Source: "/home/me/box.zip/1.0/box.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeSetAside, Reason: "older", Success: true, Skipped: true}
	chosen := aside
	chosen.Outcome, chosen.Reason, chosen.Skipped, chosen.Replaced = app.ImportOutcomeReplaced, "", false, "BOX-MIB.mib"
	f.folders = []app.MibFolder{{Path: "/mibs", Default: true, Files: 14}}
	f.importAs = map[string][]app.MibImportResult{
		"/home/me/box.zip": {kept, aside}, aside.Source: {chosen},
		"/home/me/again.mib": {{FileName: "again.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomePresent, Success: true, Skipped: true}},
	}
	s.press("7", key.ModShortcut)
	s.settle("the Library", func() bool { return s.u.lib.started && !s.u.mib.loading })

	s.push(&i.library)
	s.settle("the report", func() bool { return i.report != nil })
	if calls := f.moduleCalls(); !slices.Equal(calls, []string{"import /home/me/box.zip", "detect /mibs"}) || !slices.Contains(f.mibCalls(), "load") {
		t.Errorf("asked %q, %q", calls, f.mibCalls())
	}
	if !slices.Contains(s.said, "1 module imported") {
		t.Errorf("said %q", s.said)
	}
	if d := fd.asked[0]; len(d.Filters) != 1 || d.Filters[0].Pattern != "*" {
		t.Errorf("the dialog asked for %+v: a MIB may have any extension, or none", d.Filters)
	}
	if i.running || i.asking {
		t.Error("the import did not end")
	}

	s.push(clickOf(i.report.heads, "BOX-MIB"))
	s.frame()
	if !strings.Contains(s.drawn(), s.u.tr.T("mibImport.useVersion")) {
		t.Error("the version set aside cannot be used instead")
	}
	s.push(clickOf(i.report.use, aside.Source))
	s.settle("the version chosen", func() bool { return i.report.report.modules[0].source == aside.FileName && i.report.choosing == "" })
	if v := i.report.report.modules[0].setAside; len(v) != 1 || v[0].path != kept.Source || v[0].reason != importChosen {
		t.Errorf("set aside: %+v", v)
	}
	s.settle("it said", func() bool { return slices.Contains(s.said, s.u.tr.T("mibImport.versionUsed", "module", "BOX-MIB")) })
	s.press(key.NameEscape, 0)
	if i.report != nil {
		t.Error("Escape left the report open")
	}

	// From the settings, a file that is already there: said, and nothing
	// loaded again. One the person thought better of: nothing at all.
	s.press(",", key.ModShortcut)
	s.u.settings.nav.Selected = 1
	s.frame()
	s.settle("the section", func() bool { return s.u.settings.mibs.folders != nil })
	loads := len(f.mibCalls())
	fd.picked = []string{"/home/me/again.mib"}
	s.push(&i.settings)
	s.settle("said", func() bool { return slices.Contains(s.said, s.u.tr.T("app.mibDrop.allSkipped", "count", 1)) })
	if i.report != nil || !s.u.settings.open || len(f.mibCalls()) != loads {
		t.Errorf("a file already there: report %v, settings open %v, %q", i.report, s.u.settings.open, f.mibCalls()[loads:])
	}
	calls := len(f.moduleCalls())
	fd.picked = nil
	s.push(&i.settings)
	s.settle("dismissed", func() bool { return fd.calls() == 3 && !i.asking })
	if n := f.moduleCalls(); len(n) != calls {
		t.Errorf("a dialog dismissed imported: %q", n[calls:])
	}
}

// A file opened from a report asks first when the one in the editor has
// changes, and the question is over the report: under it, nobody saw why
// nothing happened.
func TestOpeningAFileFromTheReportAsksOverIt(t *testing.T) {
	s := newShell(t, 1400)
	i := &s.u.imp
	rep := buildImportReport([]app.MibImportResult{{FileName: "bad.mib", Module: "BAD-MIB", StoredAs: "BAD-MIB.mib", Outcome: app.ImportOutcomeImported, Success: true}},
		[]mib.MibLoadResult{{FileName: "BAD-MIB.mib", Error: "syntax error"}}, nil)
	r := &fetchReport{report: &rep}
	s.u.openReportIn(r)
	i.report, s.u.settings.open = r, true
	s.u.ask(editorQuestion{title: "Revert", text: "Discard?", yes: "Confirm", then: func() {}})
	s.frame()
	drawn := s.drawn()
	if at, over := strings.Index(drawn, s.u.tr.T("mibImport.title")), strings.Index(drawn, "Discard?"); at < 0 || over < at {
		t.Errorf("the report is drawn at %d and the question at %d", at, over)
	}
	s.press(key.NameEscape, 0)
	if s.u.editor.asking != nil || i.report == nil {
		t.Error("Escape did not answer the question first")
	}
	s.press(key.NameEscape, 0)
	if i.report != nil || !s.u.settings.open {
		t.Error("Escape did not close the report next")
	}
}
