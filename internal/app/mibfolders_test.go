package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// emptyMibs writes a module defining nothing at each path below dir, declared
// under the file's name.
func emptyMibs(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		module := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if err := os.WriteFile(path, []byte(module+" DEFINITIONS ::= BEGIN\nEND\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The folders are changed as mibPathsStore changes them: a folder added is
// listed with the folders under it and its files on, what was switched off in
// it is kept when it is listed again or removed, every file of a folder
// switches together, and a field the window does not know is written back as
// it was.
func TestTheMibFoldersAreChangedAsTheWebviewChangesThem(t *testing.T) {
	root := t.TempDir()
	mibDir, vendor := filepath.Join(root, "mibs"), filepath.Join(root, "vendor")
	emptyMibs(t, mibDir, "IF-MIB", "SNMPv2-MIB")
	emptyMibs(t, vendor, "ACME-MIB", "poe/ACME-TC.my")
	if err := os.WriteFile(filepath.Join(vendor, "poe", "README"), []byte("Nothing to load."), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{configDir: root, persistentMibDir: mibDir}
	if err := a.StateSave(mibPathsKey, `{"customPaths":[],"enabledMibs":{"`+jsonEscape(mibDir)+`":{"IF-MIB":false}},"mine":7}`); err != nil {
		t.Fatal(err)
	}
	if err := a.addMibFolder(vendor); err != nil {
		t.Fatal(err)
	}
	if err := a.addMibFolder(vendor); err != nil {
		t.Fatal(err)
	}
	folders, err := a.mibFolders()
	if err != nil || len(folders) != 2 || !folders[0].Default || folders[0].Files != 2 || folders[1].Path != vendor || folders[1].Files != 2 {
		t.Fatalf("the folders: %+v, %v", folders, err)
	}
	p, _ := a.keptMibPaths()
	if !slices.Equal(p.CustomPaths, []string{vendor}) || p.EnabledMibs[mibDir]["IF-MIB"] != false || p.EnabledMibs[mibDir]["SNMPv2-MIB"] != true ||
		p.EnabledMibs[vendor]["ACME-MIB"] != true {
		t.Fatalf("after adding: %+v", p)
	}
	if got := enabledMibFiles(p, mibDir, nil); !slices.Equal(got, []string{"SNMPv2-MIB", "ACME-MIB", "poe/ACME-TC.my"}) {
		t.Errorf("loaded: %v", got)
	}

	// The folder under it added as well is listed on its own, and no longer
	// with the one it is in, until it is removed.
	poe := filepath.Join(vendor, "poe")
	if err := a.addMibFolder(poe); err != nil {
		t.Fatal(err)
	}
	p, _ = a.keptMibPaths()
	if !slices.Equal(p.DetectedMibs[vendor], []string{"ACME-MIB"}) || !slices.Equal(p.DetectedMibs[poe], []string{"ACME-TC.my"}) {
		t.Errorf("a folder inside another: %+v", p.DetectedMibs)
	}
	if err := a.removeMibFolder(poe); err != nil {
		t.Fatal(err)
	}
	p, _ = a.keptMibPaths()
	if !slices.Equal(p.DetectedMibs[vendor], []string{"ACME-MIB", "poe/ACME-TC.my"}) {
		t.Errorf("once removed: %+v", p.DetectedMibs)
	}

	if err := a.switchMibFolder(vendor, false); err != nil {
		t.Fatal(err)
	}
	p, _ = a.keptMibPaths()
	if p.EnabledMibs[vendor]["ACME-MIB"] != false || p.EnabledMibs[vendor]["poe/ACME-TC.my"] != false {
		t.Errorf("switched off: %+v", p.EnabledMibs[vendor])
	}
	if err := a.removeMibFolder(vendor); err != nil {
		t.Fatal(err)
	}
	p, _ = a.keptMibPaths()
	if len(p.CustomPaths) != 0 || p.DetectedMibs[vendor] != nil || p.EnabledMibs[vendor]["ACME-MIB"] != false {
		t.Errorf("removed: %+v", p)
	}
	docs, _ := a.StateLoad()
	var whole map[string]any
	if json.Unmarshal([]byte(docs[mibPathsKey]), &whole) != nil || whole["mine"] != float64(7) {
		t.Errorf("a field the window does not know was lost: %s", docs[mibPathsKey])
	}

	// A document that cannot be read is not written over.
	if err := a.StateSave(mibPathsKey, `"not an object"`); err != nil {
		t.Fatal(err)
	}
	if err := a.addMibFolder(vendor); err == nil {
		t.Error("a document of the wrong shape was written over")
	}
}

// The sources are read as normalisePrefs reads them and written back.
func TestTheMibSourcesAreKept(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	if p := a.keptMibSources(); len(p.Order) != 0 || p.Off == nil {
		t.Fatalf("none kept: %+v", p)
	}
	if err := a.StateSave(mibSourcesKey, `{"order":["b","a","b",3,""],"off":"x"}`); err != nil {
		t.Fatal(err)
	}
	if p := a.keptMibSources(); !slices.Equal(p.Order, []string{"b", "a"}) || len(p.Off) != 0 {
		t.Errorf("read as %+v", p)
	}
	if err := a.keepMibSources(MibSourcePrefs{Order: []string{"a"}, Off: []string{"c"}}); err != nil {
		t.Fatal(err)
	}
	if docs, _ := a.StateLoad(); docs[mibSourcesKey] != `{"order":["a"],"off":["c"]}` {
		t.Errorf("written %s", docs[mibSourcesKey])
	}
}

func jsonEscape(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

// The folders added are listed as they are now, each under the path the
// settings hold: one that cannot be read, or is no absolute path, holds none,
// and never null, which the interface would read as no answer.
func TestTheAddedFoldersAreListed(t *testing.T) {
	root := t.TempDir()
	vendor := filepath.Join(root, "vendor")
	emptyMibs(t, vendor, "ACME-MIB", "a/b/DEEP-MIB.txt")
	a := &App{persistentMibDir: filepath.Join(root, "SnmpLens", "mibs")}
	gone := filepath.Join(root, "unplugged")
	got := a.ListMibFolders([]string{vendor + "/", gone, "vendor"})
	want := []MibFolderFiles{
		{Path: vendor + "/", Files: []string{"ACME-MIB", "a/b/DEEP-MIB.txt"}},
		{Path: gone, Files: []string{}},
		{Path: "vendor", Files: []string{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("listed %+v", got)
	}
	if none := a.ListMibFolders(nil); none == nil || len(none) != 0 {
		t.Errorf("no folder added: %#v", none)
	}
}

// A load is given what the folders hold now, not what they held when the
// settings last listed them, and a file of a folder under an added one by its
// path below it.
func TestALoadReadsTheFoldersAsTheyAreNow(t *testing.T) {
	a, mibDir := newMibApp(t)
	a.configDir = t.TempDir()
	vendor := t.TempDir()
	emptyMibs(t, mibDir, "A-MIB")
	emptyMibs(t, vendor, "one/ACME-MIB", "two/ACME-MIB", "two/OFF-MIB")
	doc := `{"customPaths":["` + jsonEscape(vendor) + `"],"detectedMibs":{"` + jsonEscape(vendor) + `":["GONE-MIB"]},` +
		`"enabledMibs":{"` + jsonEscape(vendor) + `":{"two/OFF-MIB":false}}}`
	if err := a.StateSave(mibPathsKey, doc); err != nil {
		t.Fatal(err)
	}
	if got := a.keptMibFiles(); !slices.Equal(got, []string{"A-MIB", "one/ACME-MIB", "two/ACME-MIB"}) {
		t.Fatalf("a load is given %q", got)
	}

	// Two files of one module: one is loaded, and the other is said to be a
	// duplicate, which is no failure of the module.
	a.loadKeptMibs()
	status := statusesByName(a)
	one, two := status["one/ACME-MIB"], status["two/ACME-MIB"]
	if !one.Loaded || !two.Loaded || one.Duplicate == two.Duplicate {
		t.Errorf("one %+v, two %+v", one, two)
	}
	if status["A-MIB"].Duplicate {
		t.Error("a module of one file has a duplicate")
	}
}

// The Library switches a module's file in the folder of the settings it was
// read from, found as folderKeyOf finds it whatever the separator, by its path
// below it; a file of a folder the settings do not hold is refused.
func TestTheLibrarySwitchesAFileWhereTheSettingsKeepIt(t *testing.T) {
	a, mibDir := newMibApp(t)
	root := t.TempDir()
	vendor := filepath.Join(root, "vendor")
	emptyMibs(t, mibDir, "IF-MIB")
	emptyMibs(t, vendor, "poe/ACME-MIB", "poe/ACME-TC")
	a.configDir = root
	if err := a.StateSave(mibPathsKey, `{"customPaths":["`+jsonEscape(vendor)+`/"],"enabledMibs":{},"detectedMibs":{},"mine":1}`); err != nil {
		t.Fatal(err)
	}
	refused, err := a.switchMibFiles([]MibSwitch{
		{Folder: mibDir, File: "IF-MIB", On: false},
		{Folder: vendor, File: "poe/ACME-MIB", On: false},
		{Folder: filepath.Join(root, "elsewhere"), File: "OTHER-MIB", On: true},
	})
	if err != nil || !slices.Equal(refused, []string{"OTHER-MIB"}) {
		t.Fatalf("refused %v, %v", refused, err)
	}
	p, _ := a.keptMibPaths()
	key := vendor + "/"
	if p.EnabledMibs[mibDir]["IF-MIB"] != false || p.EnabledMibs[key]["poe/ACME-MIB"] != false {
		t.Errorf("after switching: %+v", p)
	}
	if got := a.keptMibFiles(); !slices.Equal(got, []string{"poe/ACME-TC"}) {
		t.Errorf("a load is given %q", got)
	}
	docs, _ := a.StateLoad()
	if !strings.Contains(docs[mibPathsKey], `"mine":1`) {
		t.Errorf("a field the window does not know is lost: %s", docs[mibPathsKey])
	}

	if err := os.WriteFile(filepath.Join(mibDir, "NEW-MIB"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.detectMibFolder(mibDir); err != nil {
		t.Fatal(err)
	}
	p, _ = a.keptMibPaths()
	if p.EnabledMibs[mibDir]["NEW-MIB"] != true || p.EnabledMibs[mibDir]["IF-MIB"] != false {
		t.Errorf("a fetched file: %+v", p.EnabledMibs[mibDir])
	}
}

// A renamed file keeps whether it loads, as mibPathsStore.renameMib keeps it,
// and its draft.
func TestARenamedMibKeepsItsSwitch(t *testing.T) {
	root := t.TempDir()
	mibDir := filepath.Join(root, "mibs")
	if err := os.MkdirAll(mibDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"vendor.txt", "other.txt"} {
		if err := os.WriteFile(filepath.Join(mibDir, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{configDir: root, persistentMibDir: mibDir}
	if err := a.StateSave(mibPathsKey, `{"customPaths":[],"enabledMibs":{"`+jsonEscape(mibDir)+`":{"vendor.txt":false,"other.txt":true}},"detectedMibs":{},"mine":1}`); err != nil {
		t.Fatal(err)
	}
	if err := a.MibEditorSaveDraft("vendor.txt", "draft"); err != nil {
		t.Fatal(err)
	}
	if off := a.mibFilesOff(); len(off) != 1 || !off["vendor.txt"] {
		t.Fatalf("off: %v", off)
	}
	if err := a.renameMibFile("vendor.txt", "  ACME-MIB.txt "); err != nil {
		t.Fatal(err)
	}
	if off := a.mibFilesOff(); len(off) != 1 || !off["ACME-MIB.txt"] {
		t.Errorf("after the rename, off: %v", off)
	}
	if d, _ := a.MibEditorReadDraft("ACME-MIB.txt"); d != "draft" {
		t.Errorf("the draft: %q", d)
	}
	docs, _ := a.StateLoad()
	if !strings.Contains(docs[mibPathsKey], `"mine":1`) {
		t.Errorf("a field the window does not know is lost: %s", docs[mibPathsKey])
	}
	if err := a.renameMibFile("other.txt", "../x"); err == nil {
		t.Error("a path is a name")
	}
	if _, err := os.Stat(filepath.Join(mibDir, "other.txt")); err != nil {
		t.Errorf("a refused rename moved the file: %v", err)
	}
}

// folderKeyOf is mibLibrary.js's, case for case.
func TestAFolderIsFoundAsTheLibraryFindsIt(t *testing.T) {
	if got := normaliseFolder(`C:\MIBs\vendor\`); got != "C:/MIBs/vendor" {
		t.Errorf("%q", got)
	}
	if normaliseFolder("/") != "/" {
		t.Error("the root is not the root")
	}
	mibDir := "/home/u/.config/SnmpLens/mibs"
	added := []string{"/opt/mibs/", `C:\Vendor MIBs`}
	for folder, want := range map[string]string{
		"/home/u/.config/SnmpLens/mibs": mibDir,
		"/opt/mibs":                     "/opt/mibs/",
		`c:\vendor mibs`:                `C:\Vendor MIBs`,
		"/elsewhere":                    "",
		"":                              "",
	} {
		if got := folderKeyOf(folder, mibDir, added); got != want {
			t.Errorf("%q: %q, want %q", folder, got, want)
		}
	}
}
