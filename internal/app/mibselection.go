package app

import (
	"encoding/json"
	"fmt"

	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/mib"
)

// mibPaths is the interface's snmplens_paths document (stores/mibPathsStore.js):
// the folders added in the MIB settings, the files last found in each, and the
// files switched on or off, by folder and name — in an added folder, a file's
// path below it.
type mibPaths struct {
	CustomPaths  []string                          `json:"customPaths"`
	DetectedMibs map[string][]string               `json:"detectedMibs"`
	EnabledMibs  map[string]map[string]interface{} `json:"enabledMibs"`
}

// enabledMibFiles is what a load is given: every file of the MIB folder, then
// every file of each added folder, less what was switched off — a file nothing
// says anything about is on — and a name an earlier folder already gave asked
// for once, since that file shadows the later one's. onDisk is what each folder
// holds now; one it does not say falls back to the list kept in the document.
//
// The renderer's rule is utils/mibSelection.js. The two are held to one table
// of cases, testdata/mibselection.json, which both languages' tests read.
func enabledMibFiles(p mibPaths, mibDir string, onDisk map[string][]string) []string {
	files := []string{}
	seen := map[string]bool{}
	for _, dir := range append([]string{mibDir}, p.CustomPaths...) {
		held, ok := onDisk[dir]
		if !ok {
			held = p.DetectedMibs[dir]
		}
		for _, name := range held {
			if on, said := p.EnabledMibs[dir][name]; seen[name] || said && on == false {
				continue
			}
			seen[name] = true
			files = append(files, name)
		}
	}
	return files
}

// keptMibPaths is what this window loads: which of a team's MIBs it does is the team's.
func (a *App) keptMibPaths() (mibPaths, error) {
	if a.teamFiles == nil {
		return a.ownMibPaths()
	}
	off := map[string]any{}
	for name := range a.teamFiles.off() {
		off[name] = false
	}
	return mibPaths{EnabledMibs: map[string]map[string]any{a.mibDir(): off}}, nil
}

// ownMibPaths reads the interface's document; one never written is the
// selection of a first run, every file on.
func (a *App) ownMibPaths() (mibPaths, error) {
	var p mibPaths
	raw, ok, err := a.documents().get(mibPathsKey)
	if err != nil {
		return p, err
	}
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
		logs.Warnf("MIBs: %v; loading the MIB folder whole", err)
	}
	mibDir := a.GetPersistentMibDirectory()
	onDisk := map[string][]string{}
	for _, f := range a.ListMibFolders(p.CustomPaths) {
		onDisk[f.Path] = f.Files
	}
	if names, err := mib.ListMibFiles(mibDir); err == nil {
		onDisk[mibDir] = names
	}
	a.mibService.SetDirectories(p.CustomPaths)
	return enabledMibFiles(p, mibDir, onDisk)
}
