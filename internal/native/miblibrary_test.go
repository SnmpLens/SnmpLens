package native

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibfetch"
)

// fakeLibrary is the Library's half of the application: rows searched as Go
// searches them, near enough for the window — by part of the name and by
// state — and every action recorded.
type fakeLibrary struct {
	modMu      sync.Mutex
	libRows    []app.MibLibraryRow
	libQueries []app.MibLibraryQuery
	modActs    []string
	switches   []app.MibSwitch
	fetchAs    map[string]app.MibFetchResult
	importAs   map[string][]app.MibImportResult
	libGraph   []mib.GraphNode
	// findAs is the index's answer for an OID, which may depend on what
	// was fetched (moduleCalls).
	findAs func(oid string) app.MibFinding
}

func (f *fakeLibrary) noteModule(s string) {
	f.modMu.Lock()
	defer f.modMu.Unlock()
	f.modActs = append(f.modActs, s)
}

func (f *fakeLibrary) moduleCalls() []string {
	f.modMu.Lock()
	defer f.modMu.Unlock()
	return slices.Clone(f.modActs)
}

func (f *fakeLibrary) MibLibrarySearch(q app.MibLibraryQuery, _ app.MibSourcePrefs) (app.MibLibraryPage, error) {
	f.modMu.Lock()
	defer f.modMu.Unlock()
	f.libQueries = append(f.libQueries, q)
	page := app.MibLibraryPage{Counts: map[string]int{}}
	var all []app.MibLibraryRow
	for _, r := range f.libRows {
		if r.State == libIndex && !q.Index {
			continue
		}
		if !strings.Contains(strings.ToLower(r.Module), strings.ToLower(q.Text)) {
			continue
		}
		page.Counts[r.State]++
		if q.State == "" || q.State == r.State {
			all = append(all, r)
		}
	}
	page.Total = len(all)
	limit := q.Limit
	if limit == 0 {
		limit = libPage
	}
	page.Rows = all[min(q.Offset, len(all)):min(q.Offset+limit, len(all))]
	if q.Index {
		page.Asked, page.IndexBuilt = 2, "2026-12-08T01:16:20Z"
	}
	return page, nil
}

func (f *fakeLibrary) MibModuleInfo(module string, _ app.MibSourcePrefs) (app.MibModuleInfo, error) {
	f.modMu.Lock()
	defer f.modMu.Unlock()
	for _, r := range f.libRows {
		if r.Module == module {
			info := app.MibModuleInfo{Row: r, Imports: []string{"SNMPv2-SMI"}}
			if r.State == libLoaded {
				info.Identity = &mib.ModuleIdentity{Organization: "Example", LastUpdated: "202312011230Z",
					Description: "What the module is for.", Objects: 12, Tables: 2}
			}
			return info, nil
		}
	}
	return app.MibModuleInfo{}, os.ErrNotExist
}

func (f *fakeLibrary) MibIndexFetch(source, module string, _ app.MibSourcePrefs) (app.MibFetchResult, error) {
	f.noteModule("fetch " + source + " " + module)
	f.modMu.Lock()
	defer f.modMu.Unlock()
	return f.fetchAs[module], nil
}

func (f *fakeLibrary) MibDependencyGraph() ([]mib.GraphNode, error) {
	f.modMu.Lock()
	defer f.modMu.Unlock()
	return slices.Clone(f.libGraph), nil
}

func (f *fakeLibrary) MibDiagnose(file string) mib.LoadDiagnosis {
	f.noteModule("diagnose " + file)
	return mib.LoadDiagnosis{FileName: file, Stage: mib.StageParse, Summary: "The file does not parse."}
}

func (f *fakeLibrary) MibEditorExportWithDependencies(names []string) (app.MibExportResult, error) {
	f.noteModule("export " + strings.Join(names, ","))
	return app.MibExportResult{Path: "/tmp/mibs.zip", Files: names}, nil
}

func (f *fakeLibrary) ListMibOrigins() ([]app.MibOrigin, error) { return nil, nil }
func (f *fakeLibrary) GetPersistentMibDirectory() string        { return "/mibs" }

// ImportMibFiles answers what importAs holds for the first path.
func (f *fakeLibrary) ImportMibFiles(paths []string) []app.MibImportResult {
	f.noteModule("import " + strings.Join(paths, ","))
	f.modMu.Lock()
	defer f.modMu.Unlock()
	return f.importAs[paths[0]]
}

func (f *fakeLibrary) SwitchMibFiles(list []app.MibSwitch) ([]string, error) {
	f.modMu.Lock()
	f.switches = append(f.switches, list...)
	f.modMu.Unlock()
	for _, s := range list {
		f.noteModule("switch " + s.File + map[bool]string{true: " on", false: " off"}[s.On])
	}
	return nil, nil
}

func (f *fakeLibrary) DetectMibFolder(dir string) error { f.noteModule("detect " + dir); return nil }

// What the Library decides is utils/mibLibrary.js's, case for case
// (tests/miblibrary.test.mjs).
func TestTheLibrarysRulesAreTheWebviews(t *testing.T) {
	modules := func(rows []app.MibLibraryRow) []string {
		out := []string{}
		for _, r := range rows {
			out = append(out, r.Module)
		}
		return out
	}
	rows := []app.MibLibraryRow{
		{Module: "A", State: libLoaded, File: "A"},
		{Module: "B", State: libError, File: "b.txt"},
		{Module: "C", State: libFailed, File: "C"},
		{Module: "D", State: libOff, File: "D"},
		{Module: "E", State: libBuiltIn},
		{Module: "F", State: libMissing},
		{Module: "G", State: libIndex, Copies: []app.MibIndexCopy{{Source: "cisco", Path: "v2/G.my"}}},
		{Module: "H", State: libIndex},
	}
	all := actionsFor(rows)
	for _, c := range []struct {
		what      string
		got, want []string
	}{
		{"switching off takes the modules in the load", modules(all.switchOff), []string{"A", "B", "C"}},
		{"switching on takes the modules switched off", modules(all.switchOn), []string{"D"}},
		{"only modules with a file are exported", modules(all.exportable), []string{"A", "B", "C", "D"}},
		{"fetching takes the modules a source holds", modules(all.fetch), []string{"G"}},
		{"the selection on screen, in the order shown", modules(selectedRows(rows, []string{"D", "A", "nowhere"})), []string{"A", "D"}},
		{"a module is added", toggled([]string{"A"}, "B"), []string{"A", "B"}},
		{"then taken out", toggled([]string{"A", "B"}, "A"), []string{"B"}},
		{"the modules something imports", importedAmong([]app.MibLibraryRow{{Module: "A", ImportedBy: 2}, {Module: "B"}}), []string{"A"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %v, want %v", c.what, c.got, c.want)
		}
	}
	if a := actionsFor(nil); a.switchOn != nil || a.switchOff != nil || a.exportable != nil || a.fetch != nil {
		t.Errorf("nothing selected does something: %+v", a)
	}
	for _, r := range append(slices.Clone(rows[:6]), rows[7]) {
		if fetchable(r) {
			t.Errorf("%s is fetched", r.Module)
		}
	}
	for _, r := range rows {
		if want := r.State == libLoaded || r.State == libError || r.State == libBuiltIn; inTree(r) != want {
			t.Errorf("%s in the tree: %v", r.State, inTree(r))
		}
	}
	if totalOf(map[string]int{"loaded": 3, "off": 2, "missing": 1}) != 6 || totalOf(nil) != 0 {
		t.Error("all is not the sum of the states")
	}

	p1 := []app.MibLibraryRow{{Module: "A"}, {Module: "B"}}
	if got := modules(mergePage([]app.MibLibraryRow{{Module: "Z"}}, p1, 0)); !slices.Equal(got, []string{"A", "B"}) {
		t.Errorf("the first page: %v", got)
	}
	if got := modules(mergePage(p1, []app.MibLibraryRow{{Module: "B"}, {Module: "C"}}, 100)); !slices.Equal(got, []string{"A", "B", "C"}) {
		t.Errorf("the next page: %v", got)
	}

	for in, want := range map[string]string{
		"202312011230Z": "2023-12-01 12:30", "9912011200Z": "1999-12-01 12:00",
		"20190415Z": "20190415Z", "": "", "202313011200Z": "202313011200Z",
	} {
		if got := smiDate(in); got != want {
			t.Errorf("smiDate(%q) = %q, want %q", in, got, want)
		}
	}
	for _, c := range []struct {
		row  app.MibLibraryRow
		want string
	}{
		{app.MibLibraryRow{Module: "ACME-MIB", File: "ACME-MIB.my"}, ""},
		{app.MibLibraryRow{Module: "ACME-MIB", File: "acme-mib.txt"}, ""},
		{app.MibLibraryRow{Module: "ACME-POE-MIB", File: "acme-poe.mib"}, "acme-poe.mib"},
		{app.MibLibraryRow{Module: "RFC-1212"}, ""},
		{app.MibLibraryRow{Module: "ACME-MIB", File: "acme/v2/ACME-MIB.my"}, ""},
		{app.MibLibraryRow{Module: "ACME-MIB", File: "acme/base.my"}, "acme/base.my"},
	} {
		if got := shownFile(c.row); got != c.want {
			t.Errorf("shownFile(%s, %s) = %q", c.row.Module, c.row.File, got)
		}
	}
	for file, want := range map[string]string{"ACME-MIB": "/opt/mibs", "acme/v2/ACME-MIB.my": "/opt/mibs/acme/v2"} {
		if got := fileFolder(app.MibLibraryRow{Folder: "/opt/mibs", File: file}); got != filepath.FromSlash(want) {
			t.Errorf("%s is in %q", file, got)
		}
	}
	if isLong("The MIB module to describe active system processes.") || !isLong("a\nb\nc\nd\ne\nf\ng") || !isLong(strings.Repeat("x", 500)) {
		t.Error("isLong folds what the webview does not")
	}

	offered := lackingOffers([]string{"librenms", "gone"},
		[]app.MibIndexSource{{ID: "cisco", Name: "Cisco"}, {ID: "librenms", Name: "LibreNMS"}}, map[string]int64{"librenms": 5801665})
	if want := []libOffer{{"librenms", "LibreNMS", 5.5}, {"gone", "gone", 0}}; !slices.Equal(offered, want) {
		t.Errorf("the offers: %+v", offered)
	}
	if got := lackingOffers(nil, nil, nil); len(got) != 0 {
		t.Errorf("nothing lacking offers %v", got)
	}

	roll := dependencyRoll([]mib.MibLoadResult{
		{FileName: "ACME-MIB", Diagnosis: &mib.LoadDiagnosis{Missing: []mib.MissingModule{
			{Module: "VENDOR-SMI", Reason: mib.ImportNotLoaded, Symbols: []string{"acme", "vendor"}},
			{Module: "GONE-MIB", Reason: mib.ImportAbsent, Symbols: []string{"x"}}}}},
		{FileName: "ACME-2-MIB", Diagnosis: &mib.LoadDiagnosis{Missing: []mib.MissingModule{
			{Module: "GONE-MIB", Reason: mib.ImportFailed, Symbols: []string{"y", "x"}, Cause: "it does not parse"}}}},
		{FileName: "OK-MIB"},
	})
	if len(roll) != 2 || roll[0].module != "GONE-MIB" || len(roll[0].neededBy) != 2 || roll[0].reason != mib.ImportAbsent || roll[0].cause != "it does not parse" {
		t.Errorf("the roll: %+v", roll)
	}
	if e := missingEntry(roll, "GONE-MIB"); e == nil || !slices.Equal(symbolsWanted(*e), []string{"x", "y"}) {
		t.Errorf("GONE-MIB was wanted for %+v", e)
	}
	if missingEntry(roll, "IF-MIB") != nil || missingEntry(nil, "X") != nil {
		t.Error("a module nobody misses is missing")
	}
}

// What fetching several modules did (fetchSummary's cases).
func TestAFetchIsSummedUpAsTheWebviewSumsItUp(t *testing.T) {
	fetched := func(module string, files []string, missing ...string) fetchOutcome {
		r := &app.MibFetchResult{Module: module, Missing: missing}
		for _, f := range files {
			r.Fetched = append(r.Fetched, app.MibFetched{Module: f, Source: "cisco", Path: "v2/" + f + ".my"})
			r.Imported = append(r.Imported, app.MibImportResult{Module: f, Outcome: app.ImportOutcomeImported})
		}
		return fetchOutcome{module: module, result: r}
	}
	s := summariseFetch([]fetchOutcome{
		fetched("CISCO-A-MIB", []string{"CISCO-A-MIB", "CISCO-SMI"}, "CISCO-B-MIB", "GONE-MIB"),
		fetched("CISCO-B-MIB", []string{"CISCO-B-MIB"}, "GONE-MIB"),
		{module: "CISCO-C-MIB", result: &app.MibFetchResult{Module: "CISCO-C-MIB", Problem: &mibfetch.Problem{
			Module: "CISCO-C-MIB", Source: "cisco", Path: "v2/CISCO-C-MIB.my", Reason: "checksum", Detail: "sha256 differs"}}},
		{module: "CISCO-D-MIB", err: "offline"},
		{},
	})
	if !slices.Equal(s.done, []string{"CISCO-A-MIB", "CISCO-B-MIB"}) || s.files != 3 {
		t.Errorf("done %v, %d files", s.done, s.files)
	}
	if b := slices.Sorted(slices.Values(s.brought)); !slices.Equal(b, []string{"CISCO-A-MIB", "CISCO-B-MIB", "CISCO-SMI"}) {
		t.Errorf("brought %v", b)
	}
	if !slices.Equal(s.missing, []string{"GONE-MIB"}) {
		t.Errorf("missing %v", s.missing)
	}
	if len(s.problems) != 1 || s.problems[0].module != "CISCO-C-MIB" || s.problems[0].Reason != "checksum" {
		t.Errorf("problems %+v", s.problems)
	}
	if len(s.errors) != 1 || s.errors[0] != (fetchError{"CISCO-D-MIB", "offline"}) {
		t.Errorf("errors %+v", s.errors)
	}
	if len(s.imported) != 3 {
		t.Errorf("imported %d", len(s.imported))
	}
	if e := summariseFetch(nil); e.done != nil || e.files != 0 || e.missing != nil {
		t.Errorf("nothing asked: %+v", e)
	}
}

// The import report is utils/importReport.js's (tests/importreport.test.mjs).
func TestTheImportReportIsTheWebviews(t *testing.T) {
	results := []app.MibImportResult{
		{FileName: "pack/box/2.0/box.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeImported, Date: "2023-04-01", Success: true, Source: "C:/drop/pack/box/2.0/box.mib"},
		{FileName: "pack/box/1.0/box.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeSetAside, Reason: "older", Date: "2019-01-01", Success: true, Skipped: true, Source: "C:/drop/pack/box/1.0/box.mib"},
		{FileName: "pack/box/2.1/box.mib", Module: "BOX-MIB", StoredAs: "BOX-MIB.mib", Outcome: app.ImportOutcomeSetAside, Reason: "unparsable", Success: true, Skipped: true},
		{FileName: "pack/fan.mib", Module: "FAN-MIB", StoredAs: "FAN-MIB.mib", Outcome: app.ImportOutcomeImported, Success: true},
		{FileName: "pack/psu.mib", Module: "PSU-MIB", StoredAs: "PSU-MIB.mib", Outcome: app.ImportOutcomeReplaced, Replaced: "psu old.mib", Success: true},
		{FileName: "pack/IF-MIB.txt", Module: "IF-MIB", StoredAs: "IF-MIB.txt", Outcome: app.ImportOutcomePresent, Success: true, Skipped: true},
		{FileName: "pack/smi.txt", Module: "SNMPv2-SMI", Outcome: app.ImportOutcomeError, Reason: "bundled", Error: "SNMPv2-SMI ships with SnmpLens"},
		{FileName: "pack/Thumbs.db", Outcome: app.ImportOutcomeIgnored, Reason: "binary"},
		{FileName: "pack/a.smidb", Outcome: app.ImportOutcomeIgnored, Reason: "binary"},
		{FileName: "pack/spec.pdf", Outcome: app.ImportOutcomeIgnored, Reason: "pdf"},
	}
	loads := []mib.MibLoadResult{
		{FileName: "BOX-MIB.mib", Success: true, Warnings: []mib.Diagnostic{{Code: "escaped-quote", Line: 8, Message: "x"}}},
		{FileName: "FAN-MIB.mib", Error: "syntax error", Diagnosis: &mib.LoadDiagnosis{Stage: mib.StageParse}},
		{FileName: "PSU-MIB.mib", Success: true},
		{FileName: "IF-MIB.txt", Success: true},
		{FileName: "UNRELATED-MIB", Error: "not ours"},
	}
	statuses := []app.MibFileStatus{
		{Name: "BOX-MIB.mib", Loaded: true, Verdict: mib.Verdict{Level: "warning", Count: 1, Detail: "quote"}},
		{Name: "FAN-MIB.mib", Loaded: true, Verdict: mib.Verdict{Level: "failed", Count: 1, Detail: "syntax error"}},
		{Name: "PSU-MIB.mib", Loaded: true, Verdict: mib.Verdict{Level: "error", Count: 2, Detail: "psuThing is defined twice"}},
		{Name: "IF-MIB.txt", Loaded: true, Verdict: mib.Verdict{Level: "ok"}},
	}
	r := buildImportReport(results, loads, statuses)
	var order []string
	for _, m := range r.modules {
		order = append(order, m.module)
	}
	if !slices.Equal(order, []string{"FAN-MIB", "PSU-MIB", "BOX-MIB", "IF-MIB"}) {
		t.Errorf("the modules come %v", order)
	}
	if l := r.modules[1].load; l.status != "error" || l.count != 2 || !strings.Contains(l.detail, "twice") {
		t.Errorf("PSU-MIB loads as %+v", l)
	}
	box := r.modules[2]
	if box.source != "pack/box/2.0/box.mib" || box.date != "2023-04-01" || len(box.load.warnings) != 1 {
		t.Errorf("the kept version: %+v", box)
	}
	if len(box.setAside) != 2 || box.setAside[0].reason != "older" || box.setAside[0].path != "C:/drop/pack/box/1.0/box.mib" || box.setAside[1].reason != "unparsable" {
		t.Errorf("set aside: %+v", box.setAside)
	}
	if psu := r.modules[1]; psu.outcome != app.ImportOutcomeReplaced || psu.replaced != "psu old.mib" {
		t.Errorf("PSU-MIB: %+v", psu)
	}
	if r.modules[3].outcome != app.ImportOutcomePresent || r.modules[3].load.status != "ok" {
		t.Errorf("IF-MIB: %+v", r.modules[3])
	}
	if len(r.errors) != 1 || r.errors[0].reason != "bundled" {
		t.Errorf("errors: %+v", r.errors)
	}
	if len(r.ignored) != 2 || r.ignored[0].kind != "binary" || len(r.ignored[0].files) != 2 {
		t.Errorf("ignored: %+v", r.ignored)
	}
	if c := r.counts; c != (importCounts{modules: 4, warned: 1, errored: 1, failed: 1, setAside: 2, ignored: 3, errors: 1}) {
		t.Errorf("counts: %+v", c)
	}
	if !r.needsAttention() {
		t.Error("this one needs no reading")
	}
	clean := buildImportReport([]app.MibImportResult{{FileName: "a.mib", Module: "A-MIB", StoredAs: "A-MIB.mib", Outcome: app.ImportOutcomeImported, Success: true}},
		[]mib.MibLoadResult{{FileName: "A-MIB.mib", Success: true}}, nil)
	if clean.needsAttention() {
		t.Error("a clean import needs reading")
	}
	old := buildImportReport([]app.MibImportResult{{FileName: "b.mib", Success: true}, {FileName: "c.mib", Error: "boom"}}, nil, nil)
	if len(old.modules) != 1 || len(old.errors) != 1 {
		t.Errorf("booleans alone: %d modules, %d errors", len(old.modules), len(old.errors))
	}
	for _, c := range []struct {
		path string
		keep int
		want string
	}{
		{"archive/source/1.10 release/box.mib", 2, "…/1.10 release/box.mib"},
		{"box.mib", 2, "box.mib"},
		{`a\b\c\d.mib`, 3, "…/b/c/d.mib"},
	} {
		if got := shortPath(c.path, c.keep); got != c.want {
			t.Errorf("shortPath(%q) = %q", c.path, got)
		}
	}
}

// Every key the Library builds at run time — a state, a verdict, a fetch's
// problem, an import's reason, a diagnosis's stage — is one en.json has,
// which the key test cannot see; and the reasons are those Go gives.
func TestEveryLibraryKeyBuiltIsTranslated(t *testing.T) {
	s := newShell(t, 1400)
	ask := func(key string) {
		t.Helper()
		if got := s.u.tr.T(key); got == key {
			t.Errorf("en.json does not have %q", key)
		}
	}
	for _, st := range libStates {
		ask(libStateKey + st)
		ask(libStateHintKey + st)
		if libStateIcons[st] == "" {
			t.Errorf("the state %s has no icon", st)
		}
	}
	for level := range verdictIcons {
		ask(verdictKey + level)
	}
	for _, k := range fetchProblemKeys {
		ask(k)
	}
	for _, stage := range []string{mib.StageRead, mib.StageContent, mib.StageParse, mib.StageImports, mib.StageBuild, mib.StageSemantic, mib.StageLoaded, mib.StageDuplicate} {
		ask(dropStageKey + stage)
	}
	for _, reason := range []string{mib.ImportAbsent, mib.ImportFailed, mib.ImportNotLoaded} {
		ask(dropReasonKey + reason)
	}
	for _, reason := range []string{mib.LostIdentical, mib.LostUnparsable, mib.LostOlder, mib.LostUndecided, importChosen} {
		ask(importLostKey + reason)
	}
	for _, code := range append(slices.Clone(repairable), mib.CodeNoType, mib.CodeNoOid) {
		ask(importWarnKey + code)
	}
	for _, reason := range []string{app.ImportErrorBundled, app.ImportErrorTooLarge, app.ImportErrorUnreadable, app.ImportErrorNameConflict, app.ImportErrorWrite,
		app.ImportErrorArchive, app.ImportErrorArchiveSize, app.ImportErrorEncrypted} {
		ask(importErrorKey + reason)
	}

	// What an import says a file that is not a MIB is: every kind
	// pkg/mib names, read from its source, translated.
	src, err := os.ReadFile("../../pkg/mib/diagnose.go")
	if err != nil {
		t.Fatal(err)
	}
	kinds := regexp.MustCompile(`(?m)^\s*NonMib[A-Za-z0-9]+\s*=\s*"([a-z0-9-]+)"`).FindAllSubmatch(src, -1)
	if len(kinds) < 6 {
		t.Fatalf("only %d kinds found in pkg/mib/diagnose.go", len(kinds))
	}
	for _, m := range kinds {
		ask(importKindKey + string(m[1]))
	}
}

// The MIB tab opens on the Library: the modules searched, one chosen and
// described, switched off once the person agreed and the MIBs loaded again,
// and a module only a source holds fetched, the folder listed again and the
// MIBs loaded.
func TestTheLibraryIsDrawnAndDriven(t *testing.T) {
	s := newShell(t, 1400)
	f := s.app
	f.libRows = []app.MibLibraryRow{
		{Module: "ACME-MIB", State: libLoaded, File: "ACME-MIB", Folder: "/mibs", Root: "1.3.6.1.4.1.99999", ImportedBy: 1},
		{Module: "ACME-POE-MIB", State: libOff, File: "acme-poe.mib", Folder: "/mibs"},
		{Module: "CISCO-SMI", State: libIndex, Copies: []app.MibIndexCopy{{Source: "cisco", SourceName: "Cisco", Path: "v2/CISCO-SMI.my"}}},
	}
	f.libGraph = []mib.GraphNode{
		{Module: "ACME-MIB", File: "ACME-MIB", Imports: []string{"SNMPv2-SMI"}, Present: true, Loaded: true, ImportedBy: []string{"ACME-POE-MIB"}},
		{Module: "ACME-POE-MIB", File: "acme-poe.mib", Imports: []string{"ACME-MIB"}, Present: true},
		{Module: "SNMPv2-SMI", Present: true, Loaded: true, ImportedBy: []string{"ACME-MIB"}},
	}
	f.fetchAs = map[string]app.MibFetchResult{"CISCO-SMI": {Module: "CISCO-SMI",
		Fetched:  []app.MibFetched{{Module: "CISCO-SMI", Source: "cisco", Path: "v2/CISCO-SMI.my"}},
		Imported: []app.MibImportResult{{FileName: "CISCO-SMI.my", Module: "CISCO-SMI", StoredAs: "CISCO-SMI.my", Outcome: app.ImportOutcomeImported, Success: true}}}}

	s.press("7", key.ModShortcut)
	p := &s.u.lib
	s.settle("the modules listed", func() bool { return len(p.rows) == 2 })
	if p.editor || p.sourcesOn {
		t.Fatalf("the tab opened on the editor %v, the sources %v", p.editor, p.sourcesOn)
	}

	// Typed, searched once the person pauses.
	p.text.SetText("poe")
	s.settle("the search", func() bool { return len(p.rows) == 1 && p.rows[0].Module == "ACME-POE-MIB" })
	p.text.SetText("")
	s.settle("everything again", func() bool { return len(p.rows) == 2 })

	// Chosen, described, its diagram drawn.
	s.push(clickOf(p.pick, "ACME-MIB"))
	s.settle("the module described", func() bool {
		return p.detail.info != nil && p.detail.info.Row.Module == "ACME-MIB" && p.detail.graph != nil
	})
	s.frame()

	// Switched off: something imports it, so the person is asked first.
	s.push(&p.detail.off)
	if p.confirm == nil || !slices.Equal(p.confirmIn, []string{"ACME-MIB"}) {
		t.Fatalf("switching off asked nothing: %v", p.confirmIn)
	}
	s.push(&p.confirmYes)
	s.settle("switched off and loaded", func() bool {
		return slices.Contains(f.moduleCalls(), "switch ACME-MIB off") && slices.Contains(f.mibCalls(), "load")
	})
	if len(f.switches) != 1 || f.switches[0] != (app.MibSwitch{Folder: "/mibs", File: "ACME-MIB"}) {
		t.Errorf("switched %+v", f.switches)
	}

	// With the sources, a module only a source holds, fetched.
	s.u.setLibrarySources(true)
	s.settle("the sources searched", func() bool { return len(p.rows) == 3 })
	s.settle("the scope remembered", func() bool {
		s.app.stateMu.Lock()
		defer s.app.stateMu.Unlock()
		return s.app.state[librarySourcesKey] == "true"
	})
	s.push(clickOf(p.tick, "CISCO-SMI"))
	s.push(&p.fetchSel)
	s.settle("fetched, listed again and loaded", func() bool {
		calls := f.moduleCalls()
		return slices.Contains(calls, "fetch cisco CISCO-SMI") && slices.Contains(calls, "detect /mibs") &&
			slices.Contains(s.said, "1 module fetched, 1 file with their imports.")
	})
	if p.result != nil {
		t.Error("a fetch that simply worked opened its report")
	}
}
