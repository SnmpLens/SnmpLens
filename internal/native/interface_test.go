package native

import (
	"errors"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
)

// fakeInterface is the choice of window, kept in memory.
type fakeInterface struct {
	ifaceMu    sync.Mutex
	window     string
	noWebview  bool
	welcomed   bool
	restarts   int
	restartErr error
	// noRuntime is a computer without what the classic window is drawn by,
	// goneOn and tried what the dialog that says so was answered.
	noRuntime     bool
	goneOn, tried int
}

func (f *fakeInterface) GoOnWithout() error {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	f.goneOn++
	f.window = "native"
	return nil
}

func (f *fakeInterface) TryClassicAgain() error {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	f.tried++
	return nil
}

func (f *fakeInterface) answered() (goneOn, tried int) {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	return f.goneOn, f.tried
}

// installRuntime is the runtime arriving while the window is open.
func (f *fakeInterface) installRuntime() {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	f.noRuntime = false
}

func (f *fakeInterface) InterfaceGet() app.InterfaceChoice {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	w := f.window
	if w == "" || f.noWebview {
		w = "native"
	}
	return app.InterfaceChoice{Window: w, Running: "native", Webview: !f.noWebview, Ready: !f.noWebview && !f.noRuntime, Report: "https://github.com/SnmpLens/SnmpLens/issues/new?template=native-window.yml"}
}

func (f *fakeInterface) InterfaceSet(window string) (app.InterfaceChoice, error) {
	f.ifaceMu.Lock()
	if window != "native" && window != "webview" {
		f.ifaceMu.Unlock()
		return f.InterfaceGet(), errors.New("no such interface")
	}
	f.window = window
	f.ifaceMu.Unlock()
	return f.InterfaceGet(), nil
}

func (f *fakeInterface) InterfaceRestart() error {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	if f.restartErr != nil {
		return f.restartErr
	}
	f.restarts++
	return nil
}

func (f *fakeInterface) Welcomed() bool {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	return f.welcomed
}

func (f *fakeInterface) SetWelcomed() error {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	f.welcomed = true
	return nil
}

func (f *fakeInterface) state() (window string, welcomed bool, restarts int) {
	f.ifaceMu.Lock()
	defer f.ifaceMu.Unlock()
	return f.window, f.welcomed, f.restarts
}

// opened records the addresses the window asked the browser for.
func (s *shell) opened() *[]string {
	var urls []string
	s.u.browse = func(url string) { urls = append(urls, url) }
	return &urls
}

func TestTheWelcomeIsSaidOnce(t *testing.T) {
	s := newShell(t, 1280)
	urls := s.opened()
	s.u.welcome.open, s.u.welcome.webview = true, true
	s.frame()
	s.push(&s.u.welcome.report)
	if len(*urls) != 1 || (*urls)[0] != s.app.InterfaceGet().Report {
		t.Fatalf("Report a problem opened %q, want the issue form", *urls)
	}
	if s.u.welcome.open {
		t.Error("the welcome stayed open after the report was opened")
	}
	s.settle("the welcome recorded", func() bool { _, w, _ := s.app.fakeInterface.state(); return w })

	// Continue, or Escape, says it was seen too.
	s.app.fakeInterface = fakeInterface{}
	s.u.welcome.open = true
	s.frame()
	s.press(key.NameEscape, 0)
	if s.u.welcome.open {
		t.Error("Escape left the welcome open")
	}
	s.settle("the welcome recorded", func() bool { _, w, _ := s.app.fakeInterface.state(); return w })
}

func TestTheWelcomeGoesBackToTheClassicWindow(t *testing.T) {
	s := newShell(t, 1280)
	s.u.welcome.open, s.u.welcome.webview = true, true
	s.frame()
	s.push(&s.u.welcome.classic)
	s.settle("the restart", func() bool { _, _, r := s.app.fakeInterface.state(); return r == 1 })
	window, welcomed, _ := s.app.fakeInterface.state()
	if window != "webview" || !welcomed {
		t.Errorf("after the classic window was asked for: window %q, welcomed %v", window, welcomed)
	}
}

func TestTheInterfaceIsChosenInTheSettings(t *testing.T) {
	s := newShell(t, 1280)
	urls := s.opened()
	s.u.openSettings()
	s.frame()
	f := &s.u.settings.iface
	if f.choice.Window != "native" || f.pick.Selected != 0 {
		t.Fatalf("the section opened on %+v", f.choice)
	}
	// The same restart button is not offered while the window chosen runs.
	if s.u.settings.iface.choice.Window != s.u.settings.iface.choice.Running {
		t.Fatal("a restart is offered into the window already running")
	}
	f.pick.Selected = 1
	s.u.chooseInterface(interfaceWindows[f.pick.Selected])
	s.frame()
	if w, _, _ := s.app.fakeInterface.state(); w != "webview" || f.choice.Window != "webview" {
		t.Fatalf("choosing the classic window wrote %q, shows %q", w, f.choice.Window)
	}
	s.push(&f.restart)
	s.settle("the restart", func() bool { _, _, r := s.app.fakeInterface.state(); return r == 1 })

	s.push(&f.report)
	if len(*urls) != 1 {
		t.Errorf("Report a problem opened %q", *urls)
	}
}

func TestARestartThatFailsIsSaid(t *testing.T) {
	s := newShell(t, 1280)
	s.app.fakeInterface.restartErr = errors.New("no such file")
	s.u.openSettings()
	s.u.chooseInterface("webview")
	s.frame()
	s.push(&s.u.settings.iface.restart)
	s.settle("the failed restart", func() bool { return !s.u.settings.iface.busy })
	found := false
	for _, said := range s.said {
		if said == "SnmpLens could not start again: no such file" {
			found = true
		}
	}
	if !found {
		t.Errorf("a restart that failed said %q", s.said)
	}
}

func TestABuildWithoutTheWebviewOffersNoChoice(t *testing.T) {
	s := newShell(t, 1280)
	s.app.fakeInterface.noWebview = true
	s.u.openSettings()
	s.frame()
	if s.u.settings.iface.choice.Webview {
		t.Fatal("the section offers a classic window the build does not carry")
	}
}

func TestTheHeaderReportsAProblem(t *testing.T) {
	s := newShell(t, 1280)
	urls := s.opened()
	s.push(&s.u.hdr.report)
	if len(*urls) != 1 {
		t.Fatalf("the header's button opened %q, want the issue form", *urls)
	}
}
