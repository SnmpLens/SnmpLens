package app

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"

	"SnmpLens/internal/windowpref"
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
	// Report is where a problem with the native window is reported: a new
	// issue on GitHub, its form told this copy's version and system.
	Report string `json:"report"`
}

// windowState is what the application knows of the two windows.
type windowState struct {
	running windowpref.Window
	webview bool
	// relaunch starts the copy that follows this one; a test replaces it.
	relaunch func() error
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
	chosen := windowpref.Load(a.configDir)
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
	c := windowpref.Load(a.configDir)
	c.Window = w
	if err := windowpref.Save(a.configDir, c); err != nil {
		return a.InterfaceGet(), err
	}
	return a.InterfaceGet(), nil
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
	cmd := exec.Command(exe, updater.AfterUpdateFlag, strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return err
	}
	// Not waited for: it outlives this process.
	return cmd.Process.Release()
}

// Welcomed says whether the native window has introduced itself: what it is,
// where the classic one is and how to report a problem. Once per account.
func (l *Lifecycle) Welcomed() bool { return windowpref.Load(l.a.configDir).Welcomed }

// SetWelcomed records that it has.
func (l *Lifecycle) SetWelcomed() error {
	c := windowpref.Load(l.a.configDir)
	c.Welcomed = true
	return windowpref.Save(l.a.configDir, c)
}
