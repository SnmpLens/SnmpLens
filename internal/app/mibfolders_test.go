package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The folders are changed as mibPathsStore changes them: a folder added is
// listed with its files on, what was switched off in it is kept when it is
// listed again or removed, every file of a folder switches together, and a
// field the window does not know is written back as it was.
func TestTheMibFoldersAreChangedAsTheWebviewChangesThem(t *testing.T) {
	root := t.TempDir()
	mibDir, vendor := filepath.Join(root, "mibs"), filepath.Join(root, "vendor")
	for dir, files := range map[string][]string{mibDir: {"IF-MIB", "SNMPv2-MIB"}, vendor: {"ACME-MIB", "ACME-TC"}} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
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
	if got := enabledMibFiles(p, mibDir, nil); !slices.Equal(got, []string{"SNMPv2-MIB", "ACME-MIB", "ACME-TC"}) {
		t.Errorf("loaded: %v", got)
	}

	if err := a.switchMibFolder(vendor, false); err != nil {
		t.Fatal(err)
	}
	p, _ = a.keptMibPaths()
	if p.EnabledMibs[vendor]["ACME-MIB"] != false || p.EnabledMibs[vendor]["ACME-TC"] != false {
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
