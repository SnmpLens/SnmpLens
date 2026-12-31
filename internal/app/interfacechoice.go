package app

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"SnmpLens/internal/remote"
	"SnmpLens/internal/windowpref"
	"SnmpLens/pkg/flatpak"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/updater"
)

// InterfaceChoice is which window `SnmpLens` opens, as Settings > General
// shows it in both windows.
type InterfaceChoice struct {
	// Window is what the next start opens: "native" or "webview".
	Window string `json:"window"`
	// Running is the window this process draws.
	Running string `json:"running"`
	// Webview says whether this build carries the classic window at all: a
	// build tagged nowebview has the native one alone.
	Webview bool `json:"webview"`
	// Ready says whether this computer has what the classic window is drawn
	// by: on Windows, the WebView2 runtime.
	Ready bool `json:"ready"`
	// Leaving says that the window running is the classic one, which the update
	// after this version removes: it says so each time it is opened. Reader
	// says a screen reader runs, which cannot read the window that stays.
	Leaving bool `json:"leaving"`
	Reader  bool `json:"reader"`
	// Report is where a problem with the native window is reported: a new
	// issue on GitHub, its form told this copy's version and system.
	Report string `json:"report"`
}

// windowState is what the application knows of the two windows.
type windowState struct {
	// line is where an AI agent's process asks this window (agentwindow.go).
	line *remote.Server
	// offers are what an agent connected from outside proposed (agentoffered.go).
	offers offers

	running windowpref.Window
	webview bool
	// reader says a screen reader runs, and this window opened with it.
	reader bool
	// ready says whether the computer has what the classic window needs, and
	// instead why the native one opened in its place, when it did.
	ready   func() bool
	instead windowpref.Instead
	// relaunch starts the copy that follows this one; a test replaces it.
	relaunch func() error
	// handOver is a start of the classic window, hidden, for what an earlier
	// version kept in its localStorage (HandOverDue); handOverEnded is set by
	// whichever ends it first, the renderer or the patience running out.
	handOver      bool
	handOverEnded atomic.Bool
}

// reportURL is the issue form for the native window, its version and system
// filled in: what a person reporting is asked first, and the two things they
// are least likely to know. Nothing else of the machine goes in it.
func reportURL(version string) string {
	q := url.Values{}
	q.Set("template", "native-window.yml")
	q.Set("version", version)
	q.Set("os", runtime.GOOS+"/"+runtime.GOARCH)
	return "https://github.com/SnmpLens/SnmpLens/issues/new?" + q.Encode()
}

// InterfaceGet says which window opens at the next start, and which runs.
func (a *App) InterfaceGet() InterfaceChoice {
	chosen := windowpref.Load(a.dataDir)
	if !a.window.webview {
		chosen.Window = windowpref.Native
	}
	running := a.window.running
	if running == "" {
		running = windowpref.WebView
	}
	return InterfaceChoice{
		Window:  string(chosen.Window),
		Running: string(running),
		Webview: a.window.webview,
		Ready:   a.window.webview && (a.window.ready == nil || a.window.ready()),
		Leaving: running == windowpref.WebView,
		Reader:  a.window.reader,
		Report:  reportURL(updater.Version),
	}
}

// InterfaceSet chooses the window the next start opens. It takes effect then,
// or at once through InterfaceRestart.
func (a *App) InterfaceSet(window string) (InterfaceChoice, error) {
	w := windowpref.Window(window)
	if !w.Valid() {
		return a.InterfaceGet(), fmt.Errorf("no such interface: %q", window)
	}
	if w == windowpref.WebView && !a.window.webview {
		return a.InterfaceGet(), errors.New("this build carries the native interface alone")
	}
	if w == windowpref.WebView {
		// Chosen again, it is tried again, whatever became of it before.
		if err := windowpref.TryAgain(a.dataDir); err != nil {
			return a.InterfaceGet(), err
		}
	}
	err := windowpref.Change(a.dataDir, func(c *windowpref.Choice) { c.Window = w })
	return a.InterfaceGet(), err
}

// InterfaceRestart starts SnmpLens again in the window chosen, and quits
// this one: the copy it starts waits for this process to exit, since both
// windows hold a lock one account has a single copy of.
func (a *App) InterfaceRestart() error {
	relaunch := a.window.relaunch
	if relaunch == nil {
		relaunch = startAfterThisOne
	}
	if err := relaunch(); err != nil {
		return fmt.Errorf("starting SnmpLens again: %w", err)
	}
	a.QuitApp()
	return nil
}

// startAfterThisOne starts this executable with no window named, so that it
// opens the one chosen, told to wait for this process as an update's copy is.
func startAfterThisOne() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	sandboxed := flatpak.Sandboxed()
	argv := relaunchCommand(exe, os.Getpid(), sandboxed)
	if sandboxed {
		return flatpak.Spawn(argv)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Not waited for: it outlives this process.
	return cmd.Process.Release()
}

// relaunchCommand is the command that starts the copy after this one. In a
// Flatpak the portal starts it, in a sandbox of its own (flatpak.Spawn): a
// child of this process lives in this sandbox's process namespace, which ends
// with this process and takes the child with it. The copy in the other sandbox
// cannot see this process ID, so it is given none and waits for the window's
// lock instead (internal/cli).
func relaunchCommand(exe string, pid int, sandboxed bool) []string {
	if sandboxed {
		return []string{exe, updater.AfterUpdateFlag}
	}
	return []string{exe, updater.AfterUpdateFlag, strconv.Itoa(pid)}
}

// HandOverDue says whether a start about to open the native window must open
// the classic one first, once. Until 1.11 the classic window kept the settings
// — the targets, their overrides and the credential profiles with them —, the
// MIB selection, favourites and saved queries in its webview's localStorage,
// which the native window cannot read; the classic window copies them into
// state/ when it starts (frontend/src/utils/persist.js). Opened after an update
// without that, the native window would show none of them, and whatever was
// entered again would win over them for good. So an installation that has no
// window.json — one from before the choice existed, as a new one has none
// either —, that an earlier version used — its MIB folder or its database is
// there, both made at every start — and whose state/ holds no document yet is
// handed over first. So is one whose hand-over is owed (windowpref.Owe),
// whatever has been written since: the classic window hands over only the
// documents Go does not hold.
func HandOverDue(dir string) bool {
	if windowpref.Saved(dir) {
		return windowpref.Load(dir).Owed
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "state")); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), stateFileSuffix) {
				return false
			}
		}
	}
	for _, used := range []string{"mibs", "monitoring.db"} {
		if _, err := os.Stat(filepath.Join(dir, used)); err == nil {
			return true
		}
	}
	return false
}

// handOverPatience is how long a hand-over start stays hidden waiting for the
// renderer: a renderer that never says is a window that never appears, so the
// window is shown and stays the classic one this time.
const handOverPatience = 20 * time.Second

// awaitHandOver shows the window if the renderer has not ended a hand-over
// start within patience.
func (a *App) awaitHandOver(patience time.Duration) {
	if !a.window.handOver {
		return
	}
	time.AfterFunc(patience, func() {
		if a.window.handOverEnded.CompareAndSwap(false, true) {
			logs.Warnf("the classic window did not hand its documents over in %v; showing it", patience)
			a.RevealWindow()
		}
	})
}

// InterfaceHandedOver is the classic window saying, once it has read its
// documents from Go and handed over what only its localStorage held, whether
// it goes on to draw the interface. It does, except on a hand-over start
// (HandOverDue): that ends by writing the window chosen, so that no later
// start hands over again, and starting again in the native window, and the
// renderer stops there. handed is false when Go's documents could not be
// read, so that nothing was handed over: the window is shown and stays the
// classic one, and the next start tries again.
func (a *App) InterfaceHandedOver(handed bool) (bool, error) {
	if !a.window.handOver || !a.window.handOverEnded.CompareAndSwap(false, true) {
		return false, nil
	}
	if !handed {
		a.RevealWindow()
		return false, nil
	}
	if err := windowpref.Settle(a.dataDir); err != nil {
		a.RevealWindow()
		return false, fmt.Errorf("recording the window chosen: %w", err)
	}
	if err := a.InterfaceRestart(); err != nil {
		a.RevealWindow()
		return false, err
	}
	return true, nil
}

// Instead is why this window opened where the classic one was to: "missing",
// "failed", "notHandedOver" (windowpref.Instead), or "".
func (l *Lifecycle) Instead() string { return string(l.a.window.instead) }

// GoOnWithout ends what Instead said: this window is the one the next starts
// open, and what an earlier version kept where only the classic one reads is
// left there.
func (l *Lifecycle) GoOnWithout() error {
	dir := l.a.dataDir
	if err := windowpref.TryAgain(dir); err != nil {
		return err
	}
	if err := windowpref.Settle(dir); err != nil {
		return err
	}
	_, err := l.a.InterfaceSet(string(windowpref.Native))
	return err
}

// TryClassicAgain starts SnmpLens again in the classic window, or to hand over
// what it kept, although it did not open the last time.
func (l *Lifecycle) TryClassicAgain() error {
	if err := windowpref.TryAgain(l.a.dataDir); err != nil {
		return err
	}
	if !windowpref.Load(l.a.dataDir).Owed {
		if _, err := l.a.InterfaceSet(string(windowpref.WebView)); err != nil {
			return err
		}
	}
	return l.a.InterfaceRestart()
}

// Welcomed says whether the native window has introduced itself: what it is,
// where the classic one is and how to report a problem. Once per account.
func (l *Lifecycle) Welcomed() bool { return windowpref.Load(l.a.dataDir).Welcomed }

// SetWelcomed records that it has.
func (l *Lifecycle) SetWelcomed() error {
	return windowpref.Change(l.a.dataDir, func(c *windowpref.Choice) { c.Welcomed = true })
}
