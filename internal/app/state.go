package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The interface's own documents — its settings with the targets, their
// overrides and the credential profiles, the MIB folders and the files switched
// on, the sources the Library asks, favourites, saved queries, the views
// chosen — are kept by Go, one file each in state/ beside mibs/, rather than in
// the webview's localStorage. The webview's own pixel geometry stays there.
//
// Because a window drawn without the webview (internal/native) reads none of
// localStorage, and the state must be one truth while both windows exist
// (design/native-ui.md). The renderer reads them all once before it mounts and
// writes each through as it changes (frontend/src/utils/persist.js); what was in
// localStorage is copied here the first time, and localStorage is still written
// beside, so that a version from before reads what this one wrote.
//
// The documents are the renderer's, as it wrote them: the settings' credentials
// are sealed (crypto.js, the key in pkg/secrets) exactly as they were in
// localStorage, and nothing here opens them.

// stateKeys is every document the interface keeps, by the name its stores read
// it under. A key not listed is refused: what the renderer may write into the
// configuration directory is a list somebody chose. persist.js lists the same
// keys and tests/persist.test.mjs holds the two together.
var stateKeys = map[string]bool{
	"settings":                      true,
	"snmplens_saved_queries":        true,
	"snmplens_favorites":            true,
	"snmplens_paths":                true,
	"snmplens_mib_sources":          true,
	"snmplens_mib_view":             true,
	"snmplens_library_sources":      true,
	"snmplens_table_transposed":     true,
	"snmplens.mibEditor.mutedRules": true,
	"snmpMonitorView":               true,
	// The native window's own sizes: the webview keeps its pixels in
	// localStorage and never writes this one.
	"snmplens_native_layout": true,
	// The machines its Wake-on-LAN keeps.
	"snmplens_native_wol": true,
	// Its network maps, and what their devices last said.
	"snmplens_native_maps":     true,
	"snmplens_native_map_seen": true,
}

// maxStateBytes bounds one document. The largest is the settings, a few
// kilobytes for a few hundred targets.
const maxStateBytes = 8 << 20

// stateFileSuffix names each document's file: <key>.state.
const stateFileSuffix = ".state"

func (a *App) stateDir() string { return filepath.Join(a.localDataDir(), "state") }

// StateLoad returns every document the interface keeps, by key. An empty map
// is a first run of this version, or a person who has kept nothing yet.
func (a *App) StateLoad() (map[string]string, error) {
	docs, err := a.localDocuments()
	if err != nil || a.team == nil {
		return docs, err
	}
	return a.team.over(docs)
}

func (a *App) localDocuments() (map[string]string, error) {
	entries, err := os.ReadDir(a.stateDir())
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		key, ok := strings.CutSuffix(e.Name(), stateFileSuffix)
		if !ok || !stateKeys[key] || !e.Type().IsRegular() {
			continue
		}
		body, err := readStateFile(filepath.Join(a.stateDir(), e.Name()))
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", key, err)
		}
		out[key] = string(body)
	}
	return out, nil
}

// StateSave writes one document whole, replacing what was kept.
func (a *App) StateSave(key, value string) error {
	if !stateKeys[key] {
		return fmt.Errorf("%q is not a document the interface keeps", key)
	}
	if len(value) > maxStateBytes {
		return fmt.Errorf("%s is %d bytes, more than %d", key, len(value), maxStateBytes)
	}
	if a.team != nil {
		mine, err := a.team.save(key, value)
		if err != nil || mine == "" {
			return err
		}
		value = mine
	}
	dir := a.stateDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(dir, key+stateFileSuffix), []byte(value)); err != nil {
		return err
	}
	if key == "settings" {
		a.dropGrants()
	}
	return nil
}

// StateRemove deletes one document; one never kept is no error.
func (a *App) StateRemove(key string) error {
	if !stateKeys[key] {
		return fmt.Errorf("%q is not a document the interface keeps", key)
	}
	err := os.Remove(filepath.Join(a.stateDir(), key+stateFileSuffix))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil && key == "settings" {
		a.dropGrants()
	}
	return err
}

// writeAtomic writes path through a temporary file renamed over it, so a crash
// mid-write leaves the previous document rather than half of the new one.
func writeAtomic(path string, body []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// readStateFile reads one document, refusing one larger than maxStateBytes.
func readStateFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxStateBytes {
		return nil, fmt.Errorf("%d bytes, more than %d", info.Size(), maxStateBytes)
	}
	return os.ReadFile(path)
}
