package app

import (
	"encoding/json"
	"fmt"
	"log"

	"SnmpLens/pkg/mib"
)

// mibPaths is the interface's snmplens_paths document (stores/mibPathsStore.js):
// the folders added in the MIB settings, the files last found in each, and the
// files switched on or off, by folder and name.
type mibPaths struct {
	CustomPaths  []string                          `json:"customPaths"`
	DetectedMibs map[string][]string               `json:"detectedMibs"`
	EnabledMibs  map[string]map[string]interface{} `json:"enabledMibs"`
}

// enabledMibFiles is what a load is given: every file of the MIB folder as it
// is on disk, then every file last found in each added folder, less what was
// switched off — a file nothing says anything about is on — and a name the MIB
// folder already gave asked for once, since that file shadows the added
// folder's copy. onDisk is the MIB folder listed now; nil falls back to the
// list kept in the document.
//
// The renderer's rule is utils/mibSelection.js. The two are held to one table
// of cases, testdata/mibselection.json, which both languages' tests read.
func enabledMibFiles(p mibPaths, mibDir string, onDisk []string) []string {
	if onDisk == nil {
		onDisk = p.DetectedMibs[mibDir]
	}
	off := func(dir, name string) bool {
		v, ok := p.EnabledMibs[dir][name]
		return ok && v == false
	}
	files := []string{}
	seen := map[string]bool{}
	for _, name := range onDisk {
		if !off(mibDir, name) {
			files = append(files, name)
			seen[name] = true
		}
	}
	for _, dir := range p.CustomPaths {
		for _, name := range p.DetectedMibs[dir] {
			if !off(dir, name) && !seen[name] {
				files = append(files, name)
				seen[name] = true
			}
		}
	}
	return files
}

// keptMibPaths reads the interface's document; one never written is the
// selection of a first run, every file on.
func (a *App) keptMibPaths() (mibPaths, error) {
	var p mibPaths
	docs, err := a.StateLoad()
	if err != nil {
		return p, err
	}
	raw, ok := docs["snmplens_paths"]
	if !ok {
		return p, nil
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return mibPaths{}, fmt.Errorf("the MIB selection: %w", err)
	}
	return p, nil
}

// loadKeptMibs loads the MIBs the person switched on, from the folders they
// added, as the webview's mibStore does.
func (a *App) loadKeptMibs() mib.MibLoadResponse {
	return a.LoadMibsWithDiagnostics(a.keptMibFiles())
}

// rebuildKeptMibs is the MIB editor's reload of the same MIBs: rebuilt as
// MibEditorReload rebuilds them, the health probe answered and a tree that no
// longer resolves journalled.
func (a *App) rebuildKeptMibs() mib.Reloaded {
	return a.MibEditorReload(a.keptMibFiles())
}

// keptMibFiles is the files the person switched on, the library given the
// folders they added.
func (a *App) keptMibFiles() []string {
	p, err := a.keptMibPaths()
	if err != nil {
		// Every MIB of the MIB folder rather than none: the tree with too
		// much in it is still the tree.
		log.Printf("MIBs: %v; loading the MIB folder whole", err)
	}
	mibDir := a.GetPersistentMibDirectory()
	onDisk, err := mib.ListMibFiles(mibDir)
	if err != nil {
		onDisk = nil
	}
	a.mibService.SetDirectories(p.CustomPaths)
	return enabledMibFiles(p, mibDir, onDisk)
}
