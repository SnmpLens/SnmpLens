package app

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type mibSelectionCase struct {
	Name   string          `json:"name"`
	Paths  json.RawMessage `json:"paths"`
	OnDisk []string        `json:"onDisk"`
	Want   []string        `json:"want"`
}

// The table is frontend/tests/mibselection.test.mjs's too: the window drawn
// without the webview must load what the webview would.
func TestTheMibSelectionIsTheRenderers(t *testing.T) {
	raw, err := os.ReadFile("testdata/mibselection.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		MibDir string             `json:"mibDir"`
		Cases  []mibSelectionCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, c := range table.Cases {
		var p mibPaths
		if err := json.Unmarshal(c.Paths, &p); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if got := enabledMibFiles(p, table.MibDir, c.OnDisk); !reflect.DeepEqual(got, c.Want) {
			t.Errorf("%s: %v, want %v", c.Name, got, c.Want)
		}
	}
}

// The document is the one the interface wrote, read back through the state.
func TestTheKeptSelectionIsRead(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	if p, err := a.keptMibPaths(); err != nil || p.CustomPaths != nil {
		t.Fatalf("a first run: %+v, %v", p, err)
	}
	if err := a.StateSave("snmplens_paths", `{"customPaths":["/v"],"enabledMibs":{"/v":{"X":false}}}`); err != nil {
		t.Fatal(err)
	}
	p, err := a.keptMibPaths()
	if err != nil || len(p.CustomPaths) != 1 || p.EnabledMibs["/v"]["X"] != false {
		t.Fatalf("read back %+v, %v", p, err)
	}
	if err := a.StateSave("snmplens_paths", `"not an object"`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.keptMibPaths(); err == nil {
		t.Fatal("a document of the wrong shape was read")
	}
}
