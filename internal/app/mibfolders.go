package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"SnmpLens/internal/library"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/logs"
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
	// Partial is MibFolderFiles.Partial.
	Partial bool
}

// MibFolderFiles is what a folder added in the settings holds.
type MibFolderFiles struct {
	Path string `json:"path"`
	// Files are its MIBs and those of the folders under it, each by its path
	// below it: the name it loads, switches and opens by.
	Files []string `json:"files"`
	// Partial says there is more under it than SnmpLens looks at
	// (mib.ReadFolder): Files are those nearest its top.
	Partial bool `json:"partial"`
}

// ListMibFolders lists the MIBs of the folders added in the settings, each
// with the folders under it; one that cannot be read holds none. All of them
// in one call, since a folder inside another is listed on its own, and not
// with the one it is in.
//
// List…, so the screenshot bridge answers it with an empty list rather than
// null (tools/genbridge.mjs).
func (a *App) ListMibFolders(dirs []string) []MibFolderFiles {
	out := make([]MibFolderFiles, 0, len(dirs))
	for _, dir := range dirs {
		held := MibFolderFiles{Path: dir, Files: []string{}}
		if filepath.IsAbs(dir) {
			files, whole, err := mib.ReadFolder(dir, a.mibDir(), dirs)
			for _, f := range files {
				held.Files = append(held.Files, f.Name)
			}
			if held.Partial = err == nil && !whole; held.Partial {
				logs.Warnf("MIBs: there is more in %s than SnmpLens looks at: %d MIBs are read, those nearest its top", dir, len(files))
			}
		}
		out = append(out, held)
	}
	return out
}

// changeMibPaths reads the document, applies change and writes it back with
// every other field kept; a document that cannot be read is not written
// over. It is that of the folders of this computer: those of a team are its
// server's, which has no other folder.
func (a *App) changeMibPaths(change func(*mibPaths) error) error {
	if a.teamFiles != nil {
		return team.NotHere
	}
	raw, ok, err := a.documents().get(mibPathsKey)
	if err != nil {
		return err
	}
	whole := map[string]json.RawMessage{}
	var p mibPaths
	if ok {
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

// detectAdded lists every folder added again: adding or removing one changes
// what another holds, when one is inside the other.
func (a *App) detectAdded(p *mibPaths) []MibFolderFiles {
	held := a.ListMibFolders(p.CustomPaths)
	for _, f := range held {
		p.detect(f.Path, f.Files)
	}
	return held
}

// mibFolders lists the MIB folder and every folder added again, as the
// section does when it opens, and says what each holds.
func (a *App) mibFolders() ([]MibFolder, error) {
	mibDir := a.GetPersistentMibDirectory()
	if a.teamFiles != nil {
		return []MibFolder{{Path: mibDir, Default: true, Files: len(listFolder(mibDir))}}, nil
	}
	var out []MibFolder
	err := a.changeMibPaths(func(p *mibPaths) error {
		out = out[:0]
		for _, f := range a.detectAdded(p) {
			if f.Path != mibDir {
				out = append(out, MibFolder{Path: f.Path, Files: len(f.Files), Partial: f.Partial})
			}
		}
		files := listFolder(mibDir)
		p.detect(mibDir, files)
		out = slices.Insert(out, 0, MibFolder{Path: mibDir, Default: true, Files: len(files)})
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
		a.detectAdded(p)
		return nil
	})
}

// removeMibFolder is removePath: the folder and the files found in it go,
// what was switched off in it is remembered.
func (a *App) removeMibFolder(dir string) error {
	return a.changeMibPaths(func(p *mibPaths) error {
		p.CustomPaths = slices.DeleteFunc(p.CustomPaths, func(s string) bool { return s == dir })
		delete(p.DetectedMibs, dir)
		a.detectAdded(p)
		return nil
	})
}

// switchMibFolder is enableAllInPath and disableAllInPath: every file found
// in the folder on or off.
func (a *App) switchMibFolder(dir string, on bool) error {
	if a.teamFiles != nil {
		return a.teamFiles.turnMibs(listFolder(dir), !on)
	}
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
	text, _, err := a.documents().get(mibSourcesKey)
	if err != nil {
		return p
	}
	var raw map[string]any
	if json.Unmarshal([]byte(text), &raw) != nil {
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

// MibSwitch is one module's file switched on or off in the Library: its
// folder and its name, as MibLibraryRow gives them.
type MibSwitch struct {
	Folder string
	File   string
	On     bool
}

// switchMibFiles is the Library's setSwitched: each file's flag in the folder
// of the settings it was read from (folderKeyOf). It returns the files no
// folder of the settings holds, which cannot be switched.
func (a *App) switchMibFiles(list []MibSwitch) ([]string, error) {
	mibDir := a.GetPersistentMibDirectory()
	var refused []string
	if a.teamFiles != nil {
		names := map[bool][]string{}
		for _, s := range list {
			if _, theirs := a.teamFiles.file(library.MIBs, s.File); theirs && folderKeyOf(s.Folder, mibDir, nil) != "" {
				names[s.On] = append(names[s.On], s.File)
			} else {
				refused = append(refused, s.File)
			}
		}
		return refused, errors.Join(a.teamFiles.turnMibs(names[true], false), a.teamFiles.turnMibs(names[false], true))
	}
	err := a.changeMibPaths(func(p *mibPaths) error {
		refused = refused[:0]
		for _, s := range list {
			key := folderKeyOf(s.Folder, mibDir, p.CustomPaths)
			if key == "" || s.File == "" {
				refused = append(refused, s.File)
				continue
			}
			if p.EnabledMibs[key] == nil {
				p.EnabledMibs[key] = map[string]interface{}{}
			}
			p.EnabledMibs[key][s.File] = s.On
		}
		return nil
	})
	return refused, err
}

// mibFilesOff is what the settings switched off in the MIB folder, the MIB
// editor's isEnabled read the other way: a file is on unless it is written
// false.
func (a *App) mibFilesOff() map[string]bool {
	off := map[string]bool{}
	p, err := a.keptMibPaths()
	if err != nil {
		return off
	}
	for name, v := range p.EnabledMibs[a.GetPersistentMibDirectory()] {
		if on, ok := v.(bool); ok && !on {
			off[name] = true
		}
	}
	return off
}

// renameMibFile is the MIB editor's rename: the file and its draft, then
// whether it loads, which the settings keep by name (mibPathsStore.renameMib).
// A name that is not a file name is refused before anything moves.
func (a *App) renameMibFile(from, to string) error {
	to, err := newFileName(to)
	if err != nil {
		return err
	}
	if err := a.MibEditorRenameFile(from, to); err != nil || a.teamFiles != nil {
		return err
	}
	mibDir := a.GetPersistentMibDirectory()
	return a.changeMibPaths(func(p *mibPaths) error {
		flags := p.EnabledMibs[mibDir]
		if v, ok := flags[from]; ok {
			flags[to] = v
			delete(flags, from)
		}
		return nil
	})
}

// detectMibFolder is setDetectedMibs after a fetch: the folder listed again,
// a file it did not hold before switched on.
func (a *App) detectMibFolder(dir string) error {
	if a.teamFiles != nil {
		return nil
	}
	return a.changeMibPaths(func(p *mibPaths) error {
		p.detect(dir, listFolder(dir))
		return nil
	})
}

// normaliseFolder is mibLibrary.js's: a folder as written, for comparing —
// Go gives the folder a file was read from, the settings keep it as typed or
// picked, and the two may differ by a separator.
func normaliseFolder(path string) string {
	s := strings.ReplaceAll(path, `\`, "/")
	for strings.Contains(s, "//") {
		s = strings.ReplaceAll(s, "//", "/")
	}
	if len(s) > 1 {
		s = strings.TrimSuffix(s, "/")
	}
	return s
}

// folderKeyOf is the folder of the settings a file is switched in: the MIB
// folder or an added one, as the settings key them; "" when it is neither.
// Exact first, then whatever the case, for Windows.
func folderKeyOf(folder, mibDir string, added []string) string {
	if folder == "" {
		return ""
	}
	want := normaliseFolder(folder)
	var all []string
	for _, f := range append([]string{mibDir}, added...) {
		if f != "" {
			all = append(all, f)
		}
	}
	for _, f := range all {
		if normaliseFolder(f) == want {
			return f
		}
	}
	for _, f := range all {
		if strings.EqualFold(normaliseFolder(f), want) {
			return f
		}
	}
	return ""
}
