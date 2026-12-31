package app

import (
	"fmt"
	"os"
	"path/filepath"

	"SnmpLens/pkg/datadir"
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
	// The last scans of its IP scanner.
	"snmplens_native_scans": true,
	// Its network maps, and what their devices last said.
	"snmplens_native_maps":     true,
	"snmplens_native_map_seen": true,
	// The networks drawn on it that are not there yet.
	"snmplens_native_plans": true,
	// What is said of the cables.
	"snmplens_native_cables": true,
	// What its targets last said of themselves, on this computer or on each server.
	"snmplens_native_targets_seen": true,
	// The discoveries it does again and again with what they found, and what was done of
	// each (repeats.go), and which targets wait for a model (nextmodels.go).
	"snmplens_native_repeats":      true,
	"snmplens_native_repeat_runs":  true,
	"snmplens_native_next_devices": true,
}

// maxStateBytes bounds one document. The largest is the settings, a few
// kilobytes for a few hundred targets.
const maxStateBytes = 8 << 20

// stateFileSuffix names each document's file: <key>.state.
const stateFileSuffix = ".state"

func (a *App) stateDir() string { return filepath.Join(a.dataDir, "state") }

// StateLoad returns every document the interface keeps, by key. An empty map
// is a first run of this version, or a person who has kept nothing yet.
func (a *App) StateLoad() (map[string]string, error) {
	out := map[string]string{}
	docs := a.documents()
	for key := range stateKeys {
		text, ok, err := docs.get(key)
		if err != nil {
			return nil, err
		}
		if ok {
			out[key] = text
		}
	}
	return out, nil
}

func checkDocument(key, value string) error {
	if !stateKeys[key] {
		return fmt.Errorf("%q is not a document the interface keeps", key)
	}
	if len(value) > maxStateBytes {
		return fmt.Errorf("%s is %d bytes, more than %d", key, len(value), maxStateBytes)
	}
	return nil
}

// StateSave writes one document whole, replacing what was kept, and waits until
// it is.
func (a *App) StateSave(key, value string) error {
	if err := checkDocument(key, value); err != nil {
		return err
	}
	docs := a.documents()
	was, _, err := docs.get(key)
	if err != nil {
		return err
	}
	if key == settingsKey {
		value = neverLooser(was, value)
	}
	if err := docs.save(key, was, value); err != nil {
		return err
	}
	return docs.settle(key)
}

// StateRemove deletes one document; one never kept is no error.
func (a *App) StateRemove(key string) error {
	if err := checkDocument(key, ""); err != nil {
		return err
	}
	docs := a.documents()
	if err := docs.remove(key); err != nil {
		return err
	}
	return docs.settle(key)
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
	return datadir.Read(path)
}
