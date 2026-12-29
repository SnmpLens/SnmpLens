// Package windowpref is which window `SnmpLens` opens: the interface
// SnmpLens draws itself, or the classic one in a webview, as the person chose
// in Settings > General.
//
// It is read before anything of the desktop application exists, since the
// two windows are two ways of running the executable. A file of its own
// beside service.json rather than a field of it: the webview's
// ServiceSetConfig writes that document whole from what the renderer holds,
// and a field the renderer does not know would be written back empty.
package windowpref

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// FileName is the preference's name in the SnmpLens configuration directory.
const FileName = "window.json"

// Window is a window the desktop application can open.
type Window string

const (
	// Native is the interface SnmpLens draws itself, with Gio: the default.
	Native Window = "native"
	// WebView is the classic interface, drawn in a webview, kept for whoever
	// meets a problem in the native one until it is fixed.
	WebView Window = "webview"
)

// Valid says whether w names a window.
func (w Window) Valid() bool { return w == Native || w == WebView }

// Choice is what the file holds.
type Choice struct {
	// Window is what `SnmpLens` opens.
	Window Window `json:"window"`
	// Welcomed says the native window has said once what it is, where the
	// classic one is and how to report a problem.
	Welcomed bool `json:"welcomed,omitempty"`
	// Owed says that what a version 1.11 or earlier kept in the classic
	// window's storage could not be handed over yet, that window not opening
	// (NotHandedOver): later starts try again until it is, or until the person
	// goes on without it.
	Owed bool `json:"owed,omitempty"`
}

// Defaults is a fresh installation's choice, and an upgraded one's: the
// native window, not yet introduced.
func Defaults() Choice { return Choice{Window: Native} }

// Path is the file in dir.
func Path(dir string) string { return filepath.Join(dir, FileName) }

// LockName is the file the open window locks in the same directory: one window
// per account, of either kind (app.Lifecycle.Claim). A copy started by one
// that is closing waits for it (internal/cli).
const LockName = "window.lock"

// Saved says whether dir holds a choice at all. A copy from before there was
// one to make, 1.11 and earlier, never wrote it.
func Saved(dir string) bool {
	_, err := os.Stat(Path(dir))
	return !errors.Is(err, fs.ErrNotExist)
}

// Settle writes the default choice where none was ever written, so that a
// later start does not take this installation for one from before the choice
// existed (app.HandOverDue). It is also what ends a hand-over that was owed.
func Settle(dir string) error {
	changing.Lock()
	defer changing.Unlock()
	c := Load(dir)
	if Saved(dir) && !c.Owed {
		return nil
	}
	c.Owed = false
	return Save(dir, c)
}

// Owe records that an installation is still to be handed over, whatever is
// written in it meanwhile.
func Owe(dir string) error { return Change(dir, func(c *Choice) { c.Owed = true }) }

// changing is held from the reading of the file to its writing. What it holds is changed
// a field at a time, from more than one place: the welcome was recorded as seen while the
// classic window was being chosen in it, and whichever wrote last took back what the other
// had written.
var changing sync.Mutex

// Change writes what with makes of the choice as it is by then, and nothing when that is
// what it was.
func Change(dir string, with func(*Choice)) error {
	changing.Lock()
	defer changing.Unlock()
	was := Load(dir)
	c := was
	with(&c)
	if c == was && Saved(dir) {
		return nil
	}
	return Save(dir, c)
}

// Load reads the choice. A file that is absent, unreadable or names no
// window is the default: a broken preference must not keep the application
// from opening, and the native window is the one every build carries.
func Load(dir string) Choice {
	raw, err := os.ReadFile(Path(dir))
	if err != nil {
		return Defaults()
	}
	var c Choice
	if json.Unmarshal(raw, &c) != nil {
		return Defaults()
	}
	if !c.Window.Valid() {
		c.Window = Native
	}
	return c
}

// Save writes the choice, through a temporary file renamed over the old one,
// so that a start reading it meanwhile reads one or the other whole.
func Save(dir string, c Choice) error {
	if !c.Window.Valid() {
		return errors.New("windowpref: no such window: " + string(c.Window))
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".window-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), Path(dir)); err != nil {
		// Windows refuses a rename over a file another process has open;
		// there is no other reader of this one but a start, which retries
		// nothing, so the plain write is the fallback.
		if errors.Is(err, fs.ErrPermission) {
			return os.WriteFile(Path(dir), append(raw, '\n'), 0o644)
		}
		return err
	}
	return nil
}
