package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"SnmpLens/pkg/mib"
)

// The MIB settings' folders (settings/MibSettings.svelte), for the window
// drawn without the webview: the snmplens_paths document changed as
// stores/mibPathsStore.js changes it, at once and with every field it does
// not know kept, and each folder listed again when the section opens.

// mibPathsKey is the document the folders are kept in.
const mibPathsKey = "snmplens_paths"

// MibFolder is a folder the MIBs load from: the MIB folder, or one added,
// with how many files were last found in it.
type MibFolder struct {
	Path    string
	Default bool
	Files   int
}

// changeMibPaths reads the document, applies change and writes it back with
// every other field kept; a document that cannot be read is not written
// over.
func (a *App) changeMibPaths(change func(*mibPaths) error) error {
	docs, err := a.StateLoad()
	if err != nil {
		return err
	}
	whole := map[string]json.RawMessage{}
	var p mibPaths
	if raw, ok := docs[mibPathsKey]; ok {
		if err := json.Unmarshal([]byte(raw), &whole); err != nil {
			return fmt.Errorf("the MIB selection: %w", err)
		}
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return fmt.Errorf("the MIB selection: %w", err)
		}
	}
	if p.CustomPaths == nil {
		p.CustomPaths = []string{}
	}
	if p.DetectedMibs == nil {
		p.DetectedMibs = map[string][]string{}
	}
	if p.EnabledMibs == nil {
		p.EnabledMibs = map[string]map[string]interface{}{}
	}
	if err := change(&p); err != nil {
		return err
	}
	for key, v := range map[string]any{"customPaths": p.CustomPaths, "detectedMibs": p.DetectedMibs, "enabledMibs": p.EnabledMibs} {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		whole[key] = b
	}
	b, err := json.Marshal(whole)
	if err != nil {
		return err
	}
	return a.StateSave(mibPathsKey, string(b))
}

// detect is setDetectedMibs: the files found in a folder, each switched on
// unless something was said of it before.
func (p *mibPaths) detect(dir string, files []string) {
	if files == nil {
		files = []string{}
	}
	p.DetectedMibs[dir] = files
	if p.EnabledMibs[dir] == nil && len(files) > 0 {
		p.EnabledMibs[dir] = map[string]interface{}{}
	}
	for _, f := range files {
		if _, ok := p.EnabledMibs[dir][f]; !ok {
			p.EnabledMibs[dir][f] = true
		}
	}
}

// listFolder is scanPathForMibs: a folder that cannot be listed holds
// nothing.
func listFolder(dir string) []string {
	files, err := mib.ListMibFiles(dir)
	if err != nil {
		return []string{}
	}
	return files
}

// mibFolders lists the MIB folder and every folder added again, as the
// section does when it opens, and says what each holds.
func (a *App) mibFolders() ([]MibFolder, error) {
	mibDir := a.GetPersistentMibDirectory()
	var out []MibFolder
	err := a.changeMibPaths(func(p *mibPaths) error {
		out = out[:0]
		for i, dir := range append([]string{mibDir}, p.CustomPaths...) {
			if i > 0 && dir == mibDir {
				continue
			}
			files := listFolder(dir)
			p.detect(dir, files)
			out = append(out, MibFolder{Path: dir, Default: i == 0, Files: len(files)})
		}
		return nil
	})
	return out, err
}

// addMibFolder is handleAddPath: the folder at the end of the list, listed.
func (a *App) addMibFolder(dir string) error {
	return a.changeMibPaths(func(p *mibPaths) error {
		if dir == "" {
			return errors.New("no folder")
		}
		if !slices.Contains(p.CustomPaths, dir) {
			p.CustomPaths = append(p.CustomPaths, dir)
		}
		p.detect(dir, listFolder(dir))
		return nil
	})
}

// removeMibFolder is removePath: the folder and the files found in it go,
// what was switched off in it is remembered.
func (a *App) removeMibFolder(dir string) error {
	return a.changeMibPaths(func(p *mibPaths) error {
		p.CustomPaths = slices.DeleteFunc(p.CustomPaths, func(s string) bool { return s == dir })
		delete(p.DetectedMibs, dir)
		return nil
	})
}

// switchMibFolder is enableAllInPath and disableAllInPath: every file found
// in the folder on or off.
func (a *App) switchMibFolder(dir string, on bool) error {
	return a.changeMibPaths(func(p *mibPaths) error {
		files, ok := p.DetectedMibs[dir]
		if !ok {
			return nil
		}
		if p.EnabledMibs[dir] == nil {
			p.EnabledMibs[dir] = map[string]interface{}{}
		}
		for _, f := range files {
			p.EnabledMibs[dir][f] = on
		}
		return nil
	})
}

// mibSourcesKey is the document the sources asked are kept in
// (stores/mibSources.js).
const mibSourcesKey = "snmplens_mib_sources"

// keptMibSources reads the sources asked and their order; absent or
// unreadable, every source in the index's order, as normalisePrefs reads it.
func (a *App) keptMibSources() MibSourcePrefs {
	p := MibSourcePrefs{Order: []string{}, Off: []string{}}
	docs, err := a.StateLoad()
	if err != nil {
		return p
	}
	var raw map[string]any
	if json.Unmarshal([]byte(docs[mibSourcesKey]), &raw) != nil {
		return p
	}
	ids := func(v any) []string {
		out := []string{}
		list, _ := v.([]any)
		for _, x := range list {
			if s, ok := x.(string); ok && s != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		return out
	}
	return MibSourcePrefs{Order: ids(raw["order"]), Off: ids(raw["off"])}
}

// keepMibSources writes them, as the store does.
func (a *App) keepMibSources(p MibSourcePrefs) error {
	if p.Order == nil {
		p.Order = []string{}
	}
	if p.Off == nil {
		p.Off = []string{}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return a.StateSave(mibSourcesKey, string(b))
}
