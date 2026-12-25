package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/mib"
)

// A library with a module in each state the Library tells apart, beside the
// workshop's index of EXAMPLE-SMI and EXAMPLE-PROC-MIB.
var libraryFiles = map[string]string{
	// Loaded, and declared by a second file the load leaves out.
	"EXAMPLE-SMI":     workshopFiles["EXAMPLE-SMI"],
	"EXAMPLE-SMI.txt": workshopFiles["EXAMPLE-SMI"],
	// Loaded, importing a module the index offers and one no source holds.
	"EXAMPLE-USER-MIB": "EXAMPLE-USER-MIB DEFINITIONS ::= BEGIN\n" +
		"IMPORTS OBJECT-TYPE, Integer32 FROM SNMPv2-SMI exProc FROM EXAMPLE-PROC-MIB gone FROM EXAMPLE-GONE-MIB;\n" +
		"exUser OBJECT IDENTIFIER ::= { exProc 9 }\nEND\n",
	// SMIv1, importing a module the engine carries; switched off.
	"EXAMPLE-OFF-MIB": "EXAMPLE-OFF-MIB DEFINITIONS ::= BEGIN\n" +
		"IMPORTS enterprises FROM RFC1155-SMI;\n" +
		"exOff OBJECT IDENTIFIER ::= { enterprises 99992 }\nEND\n",
}

func libraryApp(t *testing.T) (*App, string) {
	t.Helper()
	a, mibDir := workshopApp(t, nil)
	for name, text := range libraryFiles {
		if err := os.WriteFile(filepath.Join(mibDir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.LoadMibsWithDiagnostics([]string{"EXAMPLE-SMI", "EXAMPLE-SMI.txt", "EXAMPLE-USER-MIB"})
	return a, mibDir
}

func rowsByModule(rows []MibLibraryRow) map[string]MibLibraryRow {
	out := map[string]MibLibraryRow{}
	for _, r := range rows {
		out[r.Module] = r
	}
	return out
}

func TestTheLibraryListsEachModuleWithItsState(t *testing.T) {
	a, mibDir := libraryApp(t)

	page, err := a.MibLibrarySearch(MibLibraryQuery{}, MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	rows := rowsByModule(page.Rows)

	// Two files declare it: the one the load reads is the module, the other
	// is named beside it.
	smi := rows["EXAMPLE-SMI"]
	files := append([]string{smi.File}, smi.Others...)
	slices.Sort(files)
	if smi.State != libraryLoaded || smi.Folder != mibDir || !slices.Equal(files, []string{"EXAMPLE-SMI", "EXAMPLE-SMI.txt"}) ||
		smi.Verdict == nil || smi.Root != "1.3.6.1.4.1.99991" || smi.ImportedBy != 0 ||
		len(smi.Copies) != 1 || smi.Copies[0].Source != "librenms" || smi.Copies[0].SourceName != "LibreNMS" {
		t.Errorf("EXAMPLE-SMI = %+v", smi)
	}
	if user := rows["EXAMPLE-USER-MIB"]; user.File != "EXAMPLE-USER-MIB" || (user.State != libraryLoaded && user.State != libraryError) {
		t.Errorf("EXAMPLE-USER-MIB = %+v", user)
	}
	// What a module of the library imports is listed even without the index:
	// it is what has to be fetched, or what nobody can give.
	if proc := rows["EXAMPLE-PROC-MIB"]; proc.State != libraryIndex || proc.File != "" || proc.ImportedBy != 1 ||
		proc.Root != "1.3.6.1.4.1.99991.1" || len(proc.Copies) != 1 {
		t.Errorf("EXAMPLE-PROC-MIB = %+v", proc)
	}
	if gone := rows["EXAMPLE-GONE-MIB"]; gone.State != libraryMissing || gone.ImportedBy != 1 || len(gone.Copies) != 0 {
		t.Errorf("EXAMPLE-GONE-MIB = %+v", gone)
	}
	if off := rows["EXAMPLE-OFF-MIB"]; off.State != libraryOff || off.File != "EXAMPLE-OFF-MIB" {
		t.Errorf("EXAMPLE-OFF-MIB = %+v", off)
	}
	if v1 := rows["RFC1155-SMI"]; v1.State != libraryBuiltIn || v1.File != "" || len(v1.Copies) != 0 {
		t.Errorf("RFC1155-SMI = %+v", v1)
	}

	// The counts are of what was found, and add up.
	sum := 0
	for _, n := range page.Counts {
		sum += n
	}
	if sum != page.Total || page.Total != len(page.Rows) || page.IndexBuilt != "2026-12-08T18:16:47Z" || page.Asked != 1 {
		t.Errorf("total %d, counts %v, rows %d, page %+v", page.Total, page.Counts, len(page.Rows), page)
	}

	// The state filter keeps one state, and the counts still say them all.
	off, err := a.MibLibrarySearch(MibLibraryQuery{State: libraryOff}, MibSourcePrefs{})
	if err != nil || off.Total != 1 || off.Rows[0].Module != "EXAMPLE-OFF-MIB" || off.Counts[libraryLoaded] == 0 {
		t.Errorf("off = %+v, %v", off, err)
	}
	// A source keeps the modules it holds.
	held, _ := a.MibLibrarySearch(MibLibraryQuery{Source: "librenms"}, MibSourcePrefs{})
	if got := rowsByModule(held.Rows); len(got) != 2 || got["EXAMPLE-SMI"].Module == "" || got["EXAMPLE-PROC-MIB"].Module == "" {
		t.Errorf("held by LibreNMS = %+v", held.Rows)
	}
	// A page is a slice of the same order.
	all, _ := a.MibLibrarySearch(MibLibraryQuery{}, MibSourcePrefs{})
	second, _ := a.MibLibrarySearch(MibLibraryQuery{Offset: 1, Limit: 2}, MibSourcePrefs{})
	if second.Total != all.Total || len(second.Rows) != 2 || second.Rows[0].Module != all.Rows[1].Module || second.Rows[1].Module != all.Rows[2].Module {
		t.Errorf("the page from 1 = %+v", second.Rows)
	}
	past, _ := a.MibLibrarySearch(MibLibraryQuery{Offset: 1000}, MibSourcePrefs{})
	if len(past.Rows) != 0 || past.Total != all.Total {
		t.Errorf("past the end = %+v", past)
	}
}

// A module of an added folder is given by the folder the settings hold and its
// file's path below it, which is what switches it, however deep it is.
func TestTheLibraryGivesAFileByItsPlaceInTheSettings(t *testing.T) {
	a, mibDir := libraryApp(t)
	added := t.TempDir()
	emptyMibs(t, added, "ACME-MIB.my", "poe/v2/ACME-POE-MIB.my")
	a.SetMibDirectories([]string{added})
	list := func(load ...string) map[string]MibLibraryRow {
		t.Helper()
		a.LoadMibsWithDiagnostics(load)
		page, err := a.MibLibrarySearch(MibLibraryQuery{}, MibSourcePrefs{})
		if err != nil {
			t.Fatal(err)
		}
		return rowsByModule(page.Rows)
	}
	rows := list("EXAMPLE-SMI", "EXAMPLE-USER-MIB", "ACME-MIB.my", "poe/v2/ACME-POE-MIB.my")
	for module, want := range map[string][2]string{
		"EXAMPLE-USER-MIB": {mibDir, "EXAMPLE-USER-MIB"}, "ACME-MIB": {added, "ACME-MIB.my"}, "ACME-POE-MIB": {added, "poe/v2/ACME-POE-MIB.my"},
	} {
		if r := rows[module]; r.Folder != want[0] || r.File != want[1] {
			t.Errorf("%s is %q in %q", module, r.File, r.Folder)
		}
	}

	// Of two files, the module is the one it was loaded from: with the one
	// SnmpLens prefers switched off, the other, and not a module that is off.
	for _, on := range []string{"EXAMPLE-SMI", "EXAMPLE-SMI.txt"} {
		off := map[string]string{"EXAMPLE-SMI": "EXAMPLE-SMI.txt", "EXAMPLE-SMI.txt": "EXAMPLE-SMI"}[on]
		if r := list(on)["EXAMPLE-SMI"]; r.State != libraryLoaded || r.File != on || !slices.Equal(r.Others, []string{off}) {
			t.Errorf("loaded from %s: %+v", on, r)
		}
	}
}

func TestTheLibraryIsSearchedByNameAndByOID(t *testing.T) {
	a, _ := libraryApp(t)

	// By name, whatever its case: the one named exactly first, then those
	// the text begins.
	page, err := a.MibLibrarySearch(MibLibraryQuery{Text: "example-smi"}, MibSourcePrefs{})
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Module != "EXAMPLE-SMI" || page.OID != "" {
		t.Errorf("example-smi = %+v, %v", page, err)
	}
	page, _ = a.MibLibrarySearch(MibLibraryQuery{Text: "Example"}, MibSourcePrefs{})
	var names []string
	for _, r := range page.Rows {
		names = append(names, r.Module)
	}
	if !slices.Equal(names, []string{"EXAMPLE-GONE-MIB", "EXAMPLE-OFF-MIB", "EXAMPLE-PROC-MIB", "EXAMPLE-SMI", "EXAMPLE-USER-MIB"}) {
		t.Errorf("Example = %v", names)
	}

	// By OID: what the loaded MIBs define on its path, then what the index
	// offers below where they name it.
	page, err = a.MibLibrarySearch(MibLibraryQuery{Text: ".1.3.6.1.4.1.99991.1.1.0", Index: true}, MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	names = nil
	for _, r := range page.Rows {
		names = append(names, r.Module)
	}
	if page.OID != "1.3.6.1.4.1.99991.1.1.0" || !slices.Contains(names, "EXAMPLE-SMI") || !slices.Contains(names, "EXAMPLE-PROC-MIB") ||
		slices.Contains(names, "EXAMPLE-OFF-MIB") || slices.Index(names, "EXAMPLE-SMI") > slices.Index(names, "SNMPv2-SMI") {
		t.Errorf("on the OID's path: %v", names)
	}

	// Every source switched off: the library is listed, the index is not
	// asked, and nothing says a module can be fetched.
	off := MibSourcePrefs{Off: []string{"librenms"}}
	page, err = a.MibLibrarySearch(MibLibraryQuery{Index: true}, off)
	if err != nil || page.Asked != 0 {
		t.Fatalf("%+v, %v", page, err)
	}
	rows := rowsByModule(page.Rows)
	if rows["EXAMPLE-PROC-MIB"].State != libraryMissing || len(rows["EXAMPLE-SMI"].Copies) != 0 || rows["EXAMPLE-SMI"].State != libraryLoaded {
		t.Errorf("with every source off: %+v / %+v", rows["EXAMPLE-PROC-MIB"], rows["EXAMPLE-SMI"])
	}
}

func TestAModuleIsDescribed(t *testing.T) {
	a, _ := libraryApp(t)

	info, err := a.MibModuleInfo("EXAMPLE-SMI", MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	if info.Row.State != libraryLoaded || info.Identity == nil || info.Identity.Language != "SMIv2" ||
		info.Identity.Root != "1.3.6.1.4.1.99991" || !slices.Equal(info.Imports, []string{"SNMPv2-SMI"}) ||
		len(info.ImportedBy) != 0 || !slices.Equal(info.Subtrees, []string{"1.3.6.1.4.1.99991"}) {
		t.Errorf("EXAMPLE-SMI = %+v, identity %+v", info, info.Identity)
	}

	// A module only the index has is described by its preferred copy.
	info, err = a.MibModuleInfo("EXAMPLE-PROC-MIB", MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	if info.Row.State != libraryIndex || info.Identity != nil || !slices.Equal(info.Imports, []string{"EXAMPLE-SMI", "SNMPv2-SMI"}) ||
		!slices.Equal(info.Subtrees, []string{"1.3.6.1.4.1.99991.1"}) || !slices.Equal(info.ImportedBy, []string{"EXAMPLE-USER-MIB"}) {
		t.Errorf("EXAMPLE-PROC-MIB = %+v", info)
	}

	// A module switched off says nothing of itself: its file is not loaded.
	if info, err := a.MibModuleInfo("EXAMPLE-OFF-MIB", MibSourcePrefs{}); err != nil || info.Identity != nil || info.Row.State != libraryOff {
		t.Errorf("EXAMPLE-OFF-MIB = %+v, %v", info, err)
	}
	if _, err := a.MibModuleInfo("NO-SUCH-MIB", MibSourcePrefs{}); err == nil {
		t.Error("a module nobody holds was described")
	}
}

// The Library over the index SnmpLens carries.
func TestTheLibrarySearchesTheRealIndex(t *testing.T) {
	root := t.TempDir()
	mibDir := filepath.Join(root, "SnmpLens", "mibs")
	if err := os.MkdirAll(mibDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := &App{dataDir: filepath.Dir(mibDir), mibService: mib.NewService(mibDir), mibs: mibs}
	a.LoadMibsWithDiagnostics(nil)

	page, err := a.MibLibrarySearch(MibLibraryQuery{Text: "cisco-process-mib", Index: true}, MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Rows) == 0 {
		t.Fatal("CISCO-PROCESS-MIB was not found")
	}
	r := page.Rows[0]
	if r.Module != "CISCO-PROCESS-MIB" || r.State != libraryIndex || r.Root != "1.3.6.1.4.1.9.9.109" ||
		r.Vendor != "ciscoSystems" || len(r.Copies) != 4 || r.Copies[0].Source != "cisco" {
		t.Errorf("CISCO-PROCESS-MIB = %+v", r)
	}

	page, err = a.MibLibrarySearch(MibLibraryQuery{Text: "1.3.6.1.4.1.9.9.109.1.1.1.1.8.1", Index: true}, MibSourcePrefs{})
	if err != nil || !slices.ContainsFunc(page.Rows, func(r MibLibraryRow) bool { return r.Module == "CISCO-PROCESS-MIB" }) {
		t.Errorf("by its OID: %+v, %v", page.Rows, err)
	}

	page, err = a.MibLibrarySearch(MibLibraryQuery{Text: "process", Vendor: "CISCOSYSTEMS", Index: true}, MibSourcePrefs{})
	if err != nil || page.Total == 0 {
		t.Fatalf("Cisco's process modules: %+v, %v", page, err)
	}
	for _, r := range page.Rows {
		if r.Vendor != "ciscoSystems" || !strings.Contains(r.Module, "PROCESS") {
			t.Errorf("%s by %q under Cisco's process modules", r.Module, r.Vendor)
		}
	}

	// The whole index, as the Library opens on it: one page, and the time
	// it takes.
	start := time.Now()
	page, err = a.MibLibrarySearch(MibLibraryQuery{Index: true}, MibSourcePrefs{})
	if err != nil || page.Total < 14000 || len(page.Rows) != libraryPageDefault {
		t.Fatalf("the whole index: total %d, rows %d, %v", page.Total, len(page.Rows), err)
	}
	t.Logf("every module: %d, in %v", page.Total, time.Since(start))
}
