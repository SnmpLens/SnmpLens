package native

import (
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibfetch"
)

func (f *fakeLibrary) MibIndexFind(oid string, _ app.MibSourcePrefs) (app.MibFinding, error) {
	f.noteModule("find " + oid)
	f.modMu.Lock()
	answer := f.findAs
	f.modMu.Unlock()
	if answer == nil {
		return app.MibFinding{OID: oid, Asked: 2}, nil
	}
	return answer(oid), nil
}

// What the finder decides is utils/mibFinder.js's, case for case
// (tests/mibfinder.test.mjs).
func TestTheFindersRulesAreTheWebviews(t *testing.T) {
	// Where the question is offered: an OID the loaded MIBs name short of
	// an object.
	if namedShortOfAnObject(mib.OidInfo{}, false) {
		t.Error("details not there yet offered the finder")
	}
	if !namedShortOfAnObject(mib.OidInfo{Name: "enterprises", Vendor: "Cisco Systems"}, true) {
		t.Error("an OID named after a node was not offered the finder")
	}
	if namedShortOfAnObject(mib.OidInfo{Name: "sysDescr", Syntax: "DisplayString"}, true) {
		t.Error("an instance of a known object was offered the finder")
	}

	// What a fetch achieved.
	if oidDepth(".1.3.6.1.4.1") != 6 || oidDepth("1.3") != 2 || oidDepth("") != 0 {
		t.Error("the depth of an OID")
	}
	if got := fetchOutcomeOf(&app.MibFinding{At: "1.3.6.1.4.1"}, &app.MibFinding{At: "1.3.6.1.4.1.9.9.109.1.1.1.1.8"}); got != findDeeper {
		t.Errorf("named deeper after the fetch: %s", got)
	}
	if got := fetchOutcomeOf(&app.MibFinding{At: "1.3.6.1.4.1.9"}, &app.MibFinding{At: "1.3.6.1.4.1.9"}); got != findSame {
		t.Errorf("named at the same place: %s", got)
	}
	if got := fetchOutcomeOf(&app.MibFinding{At: "1.3.6.1.4.1"}, nil); got != findSame {
		t.Errorf("no answer after the fetch: %s", got)
	}
	if fetchProblemKey("surprise") != "mibFinder.problem.network" {
		t.Error("an unknown reason is not the network's")
	}
}

const cpuOID = "1.3.6.1.4.1.9.9.109.1.1.1.1.8.1"

// The finder opened from the MIB panel: an OID typed and found, the
// likeliest module fetched, the folder listed again and the MIBs loaded,
// and the OID asked again, now named deeper; then the same question in the
// Library, with the sources.
func TestTheFinderFindsAModuleAndFetchesIt(t *testing.T) {
	s := newShell(t, 1400)
	f := s.app
	fetched := func() bool { return slices.Contains(f.moduleCalls(), "fetch cisco CISCO-PROCESS-MIB") }
	f.findAs = func(oid string) app.MibFinding {
		if fetched() {
			return app.MibFinding{OID: oid, Named: "cpmCPUTotal5minRev", At: "1.3.6.1.4.1.9.9.109.1.1.1.1.8", Asked: 2,
				IndexBuilt: "2026-12-08T01:16:20Z"}
		}
		return app.MibFinding{OID: oid, Named: "ciscoMgmt", At: "1.3.6.1.4.1.9.9", Asked: 2, IndexBuilt: "2026-12-08T01:16:20Z",
			Candidates: []app.MibCandidate{
				{Module: "CISCO-PROCESS-MIB", Source: "cisco", SourceName: "Cisco", Subtree: "1.3.6.1.4.1.9.9.109", Deepest: true, Also: []string{"LibreNMS"}},
				{Module: "CISCO-SMI", Source: "cisco", SourceName: "Cisco", Subtree: "1.3.6.1.4.1.9", InLibrary: true},
			}}
	}
	f.fetchAs = map[string]app.MibFetchResult{"CISCO-PROCESS-MIB": {Module: "CISCO-PROCESS-MIB", Source: "cisco",
		Fetched:  []app.MibFetched{{Module: "CISCO-PROCESS-MIB"}, {Module: "CISCO-SMI"}},
		Missing:  []string{"ENTITY-MIB"},
		Imported: []app.MibImportResult{{FileName: "CISCO-PROCESS-MIB.my", Module: "CISCO-PROCESS-MIB", StoredAs: "CISCO-PROCESS-MIB.my", Outcome: app.ImportOutcomeImported, Success: true}}}}

	s.fromTreeMenu("native.mib.finder")
	fd := &s.u.finder
	if !fd.open || fd.input.Text() != "" {
		t.Fatalf("the panel's button opened %v, on %q", fd.open, fd.input.Text())
	}
	s.frame()
	if !s.gtx.Focused(&fd.input) {
		t.Error("the field opened empty without the keyboard")
	}
	fd.input.SetText(cpuOID)
	s.frame()
	s.press(key.NameReturn, 0)
	s.settle("the modules found", func() bool { return fd.finding != nil && len(fd.finding.Candidates) == 2 })
	s.frame()

	s.push(clickOf(fd.fetch, "cisco/CISCO-PROCESS-MIB"))
	s.settle("fetched, loaded and asked again", func() bool { return fd.outcome != nil })
	calls := f.moduleCalls()
	if !fetched() || !slices.Contains(calls, "detect /mibs") || !slices.Contains(f.mibCalls(), "load") {
		t.Fatalf("calls %v, MIB calls %v", calls, f.mibCalls())
	}
	if n := strings.Count(strings.Join(calls, "\n"), "find "+cpuOID); n != 2 {
		t.Errorf("the OID asked %d times: %v", n, calls)
	}
	o := fd.outcome
	if o.kind != findDeeper || o.named != "cpmCPUTotal5minRev" || o.count != 2 || !slices.Equal(o.missing, []string{"ENTITY-MIB"}) || o.module != "CISCO-PROCESS-MIB" {
		t.Errorf("outcome %+v", o)
	}
	if fd.fetching != "" || fd.report != nil {
		t.Errorf("fetching %q, a report %v after an import that simply worked", fd.fetching, fd.report != nil)
	}
	s.frame()

	// The same question in the Library, the sources searched.
	s.push(&fd.library)
	if fd.open || !s.u.lib.sourcesOn || s.u.lib.text.Text() != cpuOID || tabs[s.u.tab.Selected].id != tabMIB || s.u.lib.editor {
		t.Errorf("open %v, sources %v, searching %q, tab %d", fd.open, s.u.lib.sourcesOn, s.u.lib.text.Text(), s.u.tab.Selected)
	}
}

// A fetch that met a problem imported nothing and says why; every source
// switched off sends the person to the MIB settings; Escape closes the
// finder.
func TestTheFinderSaysWhatCannotBeFetched(t *testing.T) {
	s := newShell(t, 1400)
	f := s.app
	f.findAs = func(oid string) app.MibFinding {
		if oid == "1.3.6.1.4.1.42" {
			return app.MibFinding{OID: oid, Named: "enterprises", At: "1.3.6.1.4.1", Asked: 0}
		}
		return app.MibFinding{OID: oid, Named: "enterprises", At: "1.3.6.1.4.1", Asked: 1,
			Candidates: []app.MibCandidate{{Module: "ACME-MIB", Source: "librenms", SourceName: "LibreNMS", Subtree: "1.3.6.1.4.1.99999", Deepest: true}}}
	}
	f.fetchAs = map[string]app.MibFetchResult{"ACME-MIB": {Module: "ACME-MIB", Problem: &mibfetch.Problem{
		Module: "ACME-MIB", Source: "librenms", Path: "mibs/acme/ACME-MIB", Reason: mibfetch.ReasonChecksum, Detail: "sha256 differs"}}}

	s.u.openFinder("1.3.6.1.4.1.99999.1.0")
	fd := &s.u.finder
	s.settle("the module found", func() bool { return fd.finding != nil && len(fd.finding.Candidates) == 1 })
	s.frame()
	s.push(clickOf(fd.fetch, "librenms/ACME-MIB"))
	s.settle("the fetch refused", func() bool { return fd.outcome != nil })
	if fd.outcome.kind != findProblem || fd.outcome.problem.Reason != mibfetch.ReasonChecksum {
		t.Errorf("outcome %+v", fd.outcome)
	}
	if slices.Contains(f.mibCalls(), "load") || slices.Contains(f.moduleCalls(), "detect /mibs") {
		t.Errorf("a refused fetch loaded the MIBs: %v %v", f.mibCalls(), f.moduleCalls())
	}
	s.frame()
	s.press(key.NameEscape, 0)
	if fd.open {
		t.Fatal("Escape left the finder open")
	}

	// Every source off: nothing asked, the settings offered.
	s.u.openFinder("1.3.6.1.4.1.42")
	s.settle("nothing asked", func() bool { return fd.finding != nil })
	s.frame()
	s.push(&fd.allOff)
	if fd.open || !s.u.settings.open || settingsSections[s.u.settings.nav.Selected].id != "mibs" {
		t.Errorf("finder %v, settings %v at %d", fd.open, s.u.settings.open, s.u.settings.nav.Selected)
	}
}

// A walk's row and a GET's result the loaded MIBs name short of an object
// offer the finder; once a load names them, the results are named again
// and the offer goes.
func TestTheResultsOfferTheFinderUntilALoadNamesThem(t *testing.T) {
	s := newShell(t, 1400)
	s.u.ops.tab.Selected = opGet
	s.u.ops.oid[opGet].SetText("1.3.6.1.4.1.99999.1.0")
	s.frame()
	s.u.runOperation(opGet, "v2c")
	s.settle("the GET", func() bool { return s.u.ops.shown != nil })
	s.frame()
	c := s.u.ops.shown.cards[0]
	if !c.short || c.name != "Example Corp" {
		t.Fatalf("an enterprise's OID: short %v, named %q", c.short, c.name)
	}
	s.push(c.finds["1.3.6.1.4.1.99999.1.0"])
	fd := &s.u.finder
	if !fd.open || fd.input.Text() != "1.3.6.1.4.1.99999.1.0" {
		t.Fatalf("the result's button opened %v on %q", fd.open, fd.input.Text())
	}
	s.settle("asked at once", func() bool { return fd.finding != nil })
	fd.open = false

	// A walk: its unnamed row has the button.
	s.u.ops.tab.Selected = opWalk
	s.u.ops.oid[opWalk].SetText("1.3.6.1.2.1.2.2.1")
	s.frame()
	s.u.runOperation(opWalk, "v2c")
	s.settle("the walk", func() bool { return s.u.ops.shown != nil && len(s.u.ops.shown.cards[0].walked) == 3 })
	s.frame()
	w := s.u.ops.shown.cards[0]
	if w.finds["1.3.6.1.4.1.99999.1.0"] == nil && w.finds[".1.3.6.1.4.1.99999.1.0"] == nil {
		t.Fatalf("the unnamed row drew no button: %v", w.finds)
	}
	if len(w.finds) != 1 {
		t.Errorf("%d rows drew the button", len(w.finds))
	}

	// A load names it: asked again, renamed, no longer offered.
	s.app.opsMu.Lock()
	s.app.vendorNamed = true
	s.app.opsMu.Unlock()
	s.u.mib.loads++
	s.settle("named again", func() bool { return w.walked[2].name == "acmeName.0" })
	if w.walked[2].short || w.walked[2].vendor {
		t.Errorf("the row after the load: %+v", w.walked[2])
	}
}
