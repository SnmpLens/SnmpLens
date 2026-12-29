package native

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
)

// fakeMibSettings is the application's MIB folders and index for the
// settings' MIB section: what was asked, behind its own lock, since the
// section asks from goroutines.
type fakeMibSettings struct {
	mibMu    sync.Mutex
	mibAsked []string
	folders  []app.MibFolder
	prefs    app.MibSourcePrefs
}

func (f *fakeMibSettings) noteMib(s string) {
	f.mibMu.Lock()
	defer f.mibMu.Unlock()
	f.mibAsked = append(f.mibAsked, s)
}

func (f *fakeMibSettings) mibCalls() []string {
	f.mibMu.Lock()
	defer f.mibMu.Unlock()
	return slices.Clone(f.mibAsked)
}

func (f *fakeMibSettings) MibFolders() ([]app.MibFolder, error) {
	f.mibMu.Lock()
	defer f.mibMu.Unlock()
	return slices.Clone(f.folders), nil
}

func (f *fakeMibSettings) AddMibFolder(dir string) error {
	f.noteMib("add " + dir)
	f.mibMu.Lock()
	defer f.mibMu.Unlock()
	f.folders = append(f.folders, app.MibFolder{Path: dir, Files: 3})
	return nil
}

func (f *fakeMibSettings) RemoveMibFolder(dir string) error {
	f.noteMib("remove " + dir)
	f.mibMu.Lock()
	defer f.mibMu.Unlock()
	f.folders = slices.DeleteFunc(f.folders, func(m app.MibFolder) bool { return m.Path == dir })
	return nil
}

func (f *fakeMibSettings) SwitchMibFolder(dir string, on bool) error {
	f.noteMib("switch " + dir + map[bool]string{true: " on", false: " off"}[on])
	return nil
}

func (f *fakeMibSettings) ListSystemMibDirectories() []app.SystemMibDirectory {
	return []app.SystemMibDirectory{{Path: "/usr/share/snmp/mibs", Files: 42}}
}

func (f *fakeMibSettings) MibFileStatuses() []app.MibFileStatus {
	return []app.MibFileStatus{
		{Name: "A", Loaded: true, Verdict: mib.Verdict{Level: "ok"}},
		{Name: "B", Loaded: true, Verdict: mib.Verdict{Level: "warning"}},
		{Name: "C", Loaded: true, Verdict: mib.Verdict{Level: "ok"}},
		{Name: "D", Verdict: mib.Verdict{Level: "failed"}},
		{Name: "old/A", Loaded: true, Duplicate: true, Verdict: mib.Verdict{Level: "failed"}},
	}
}

func (f *fakeMibSettings) OpenFolder(path string) error { f.noteMib("open " + path); return nil }

func (f *fakeMibSettings) LoadMibs() mib.MibLoadResponse {
	f.noteMib("load")
	return mib.MibLoadResponse{Diagnostics: []mib.MibLoadResult{{Success: true}, {Success: true},
		{Diagnosis: &mib.LoadDiagnosis{Stage: mib.StageDuplicate}}}}
}

func (f *fakeMibSettings) MibSources() app.MibSourcePrefs {
	f.mibMu.Lock()
	defer f.mibMu.Unlock()
	return f.prefs
}

func (f *fakeMibSettings) SetMibSources(p app.MibSourcePrefs) error {
	f.noteMib("sources " + strings.Join(p.Order, ",") + " off " + strings.Join(p.Off, ","))
	f.mibMu.Lock()
	defer f.mibMu.Unlock()
	f.prefs = p
	return nil
}

func (f *fakeMibSettings) MibIndexSources() (app.MibIndexInfo, error) {
	return app.MibIndexInfo{Built: "2026-12-08T01:16:20Z", Origin: "embedded", Sources: []app.MibIndexSource{
		{ID: "cisco", Name: "Cisco", Repo: "cisco/cisco-mibs", Commit: "0123456789", Modules: 2000},
		{ID: "netdisco", Name: "netdisco", Repo: "netdisco/netdisco-mibs", Commit: "abcdef0123", Modules: 9000},
	}}, nil
}

func (f *fakeMibSettings) MibIndexUpdate() (app.MibIndexUpdateResult, error) {
	f.noteMib("update")
	return app.MibIndexUpdateResult{Built: "2026-12-08T01:16:20Z"}, nil
}

func (f *fakeMibSettings) MibSymbolsSources() ([]app.MibSymbolsState, error) {
	return []app.MibSymbolsState{{Source: "cisco", State: "absent"}, {Source: "netdisco", State: "kept", Size: 3 << 20, Built: "2026-12-08T01:16:20Z"}}, nil
}

func (f *fakeMibSettings) MibSymbolsFetch(source string) (app.MibSymbolsState, error) {
	f.noteMib("fetch " + source)
	return app.MibSymbolsState{Source: source, State: "kept", Symbols: 1234, Modules: 56}, nil
}

func (f *fakeMibSettings) MibSymbolsRemove(source string) (app.MibSymbolsState, error) {
	f.noteMib("forget " + source)
	return app.MibSymbolsState{Source: source, State: "absent"}, nil
}

func (f *fakeMibSettings) MibSymbolsOffers() (map[string]int64, error) {
	return map[string]int64{"cisco": 5 << 20}, nil
}

// The sources are ordered and switched as utils/mibSources.js does it.
func TestTheSourcesAreOrderedAsTheWebviewOrdersThem(t *testing.T) {
	sources := []app.MibIndexSource{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	ids := func(p app.MibSourcePrefs) string {
		var out []string
		for _, l := range orderedSources(sources, p) {
			s := l.ID
			if !l.on {
				s += "-"
			}
			out = append(out, s)
		}
		return strings.Join(out, ",")
	}
	p := app.MibSourcePrefs{Order: []string{"c", "gone"}, Off: []string{"b"}}
	if got := ids(p); got != "c,a,b-" {
		t.Errorf("ordered %s", got)
	}
	if got := ids(moveSource(p, sources, "b", -1)); got != "c,b-,a" {
		t.Errorf("b up: %s", got)
	}
	if got := moveSource(p, sources, "c", -1); !slices.Equal(got.Order, p.Order) {
		t.Errorf("the first moved up: %v", got)
	}
	if got := ids(setSourceOn(setSourceOn(p, "b", true), "a", false)); got != "c,a-,b" {
		t.Errorf("switched: %s", got)
	}
	if kind, mb, down, rm := symbolsView(app.MibSymbolsState{State: "kept", Older: true, Size: 1572864}); kind != "kept" || mb != 1.5 || !down || !rm {
		t.Errorf("kept and older: %s %v %v %v", kind, mb, down, rm)
	}
	if kind, _, down, rm := symbolsView(app.MibSymbolsState{State: "nonsense"}); kind != "absent" || !down || rm {
		t.Errorf("unknown: %s %v %v", kind, down, rm)
	}
}

// The section lists the folders and what the loaded files were judged, adds
// a folder typed and one the system offers, switches a folder's files,
// removes one once asked, reloads the MIBs, and orders, switches and
// downloads the sources.
func TestTheMibSectionChangesTheFolders(t *testing.T) {
	s := newShell(t, 1400)
	s.app.folders = []app.MibFolder{{Path: "/cfg/mibs", Default: true, Files: 14}, {Path: "/vendor", Files: 2}}
	s.press(",", key.ModShortcut)
	st := &s.u.settings
	st.nav.Selected = 1
	s.frame()
	f := &st.mibs
	s.settle("the section read", func() bool { return f.folders != nil && f.src.info != nil && f.verdicts != nil })
	if f.verdicts["ok"] != 2 || f.verdicts["warning"] != 1 || f.verdicts["failed"] != 0 {
		t.Errorf("the verdicts of the loaded files: %v", f.verdicts)
	}

	f.newPath.SetText("  /more  ")
	s.push(&f.add)
	s.settle("added", func() bool { return len(f.folders) == 3 })
	s.push(&f.clicks["system:/usr/share/snmp/mibs"].add)
	s.settle("the system's added", func() bool { return len(f.folders) == 4 })
	s.push(&f.clicks["/vendor"].off)
	s.settle("switched off", func() bool { return slices.Contains(s.app.mibCalls(), "switch /vendor off") })
	s.push(&f.clicks["/vendor"].remove)
	if f.removing != "/vendor" {
		t.Fatalf("asked to remove %q", f.removing)
	}
	s.push(&f.removeYes)
	s.settle("removed", func() bool { return len(f.folders) == 3 })
	// A file put in a folder since the section opened is found by Reload,
	// which lists every folder again before loading.
	s.app.mibMu.Lock()
	last := &s.app.folders[len(s.app.folders)-1]
	last.Files, last.Partial = 9, true
	s.app.mibMu.Unlock()
	partial := s.u.tr.T("settings.mibs.partial")
	if strings.Contains(s.drawn(), partial) {
		t.Error("a folder read whole is said to be read in part")
	}
	before := len(s.said)
	s.push(&f.reload)
	s.settle("reloaded", func() bool { return !f.loading && slices.Contains(s.app.mibCalls(), "load") })
	s.frame()
	if n := f.folders[len(f.folders)-1].Files; n != 9 {
		t.Errorf("the folders were not listed again: the last holds %d files", n)
	}
	if !strings.Contains(s.drawn(), partial) {
		t.Error("a folder read in part is not said to be")
	}
	// What a reload did is said, as mibStore.load says it: the tree it changes
	// is behind the dialog.
	if said := s.said[before:]; !slices.Contains(said, "MIB tree reloaded: 2 modules.") {
		t.Errorf("Reload said %q", said)
	}

	src := &f.src
	s.push(&src.rows["netdisco"].up)
	s.tick(&src.rows["cisco"].ask)
	s.push(&src.rows["cisco"].fetch)
	s.settle("the names", func() bool { return src.notes["cisco"].kind == "good" })
	want := []string{"add /more", "add /usr/share/snmp/mibs", "switch /vendor off", "remove /vendor", "load",
		"sources netdisco,cisco off ", "sources netdisco,cisco off cisco", "fetch cisco"}
	if got := s.app.mibCalls(); !slices.Equal(got, want) {
		t.Errorf("asked\n%q\nwant\n%q", got, want)
	}
	if src.offers["cisco"] != 5<<20 {
		t.Errorf("the download's size: %v", src.offers)
	}

	// A verdict's count opens the Library at the modules in that state, and
	// the settings close, as the webview's tabRequest closes them.
	s.push(f.levels["warning"])
	if st.open || tabs[s.u.tab.Selected].id != tabMIB || s.u.lib.editor || s.u.lib.state != libLoaded {
		t.Errorf("after a verdict's count: settings open %v, tab %v, editor %v, state %q",
			st.open, tabs[s.u.tab.Selected].id, s.u.lib.editor, s.u.lib.state)
	}
}
