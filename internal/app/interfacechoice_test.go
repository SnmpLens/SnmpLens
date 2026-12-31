package app

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"SnmpLens/internal/windowpref"
	"SnmpLens/pkg/updater"
)

// quitDesk is a window that counts the times it was asked to quit.
type quitDesk struct {
	Desktop
	quits int
}

func (d *quitDesk) Quit() { d.quits++ }

func TestTheNextStartOpensTheWindowChosen(t *testing.T) {
	a := &App{dataDir: t.TempDir(), window: windowState{running: windowpref.Native, webview: true}}
	if got := a.InterfaceGet(); got.Window != "native" || got.Running != "native" || !got.Webview {
		t.Fatalf("a new installation: %+v, want the native window chosen and running", got)
	}
	got, err := a.InterfaceSet("webview")
	if err != nil || got.Window != "webview" || got.Running != "native" {
		t.Fatalf("InterfaceSet(webview) = %+v, %v", got, err)
	}
	if windowpref.Load(a.dataDir).Window != windowpref.WebView {
		t.Error("the choice was not written where the next start reads it")
	}
	if _, err := a.InterfaceSet("electron"); err == nil {
		t.Error("a window nobody knows was chosen")
	}
	if a.InterfaceGet().Window != "webview" {
		t.Error("a refused choice replaced the one before it")
	}
}

// The classic window says that it goes, whichever is chosen for the next start; the one
// that stays has nothing to say.
func TestTheClassicWindowSaysThatItGoes(t *testing.T) {
	for _, c := range []struct {
		opts            Options
		leaving, reader bool
	}{
		{Options{Window: "native", Webview: true}, false, false},
		{Options{Window: "webview", Webview: true}, true, false},
		{Options{Window: "webview", Webview: true, Reader: true}, true, true},
	} {
		c.opts.DataDir = t.TempDir()
		a, _ := New(c.opts)
		if got := a.InterfaceGet(); got.Leaving != c.leaving || got.Reader != c.reader {
			t.Errorf("%+v: leaving %v, a screen reader %v", c.opts, got.Leaving, got.Reader)
		}
	}
}

func TestTheChoiceKeepsTheWelcome(t *testing.T) {
	a := &App{dataDir: t.TempDir(), window: windowState{running: windowpref.Native, webview: true}}
	l := &Lifecycle{a: a}
	if l.Welcomed() {
		t.Fatal("a new installation was already welcomed")
	}
	if err := l.SetWelcomed(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.InterfaceSet("webview"); err != nil {
		t.Fatal(err)
	}
	if !l.Welcomed() {
		t.Error("choosing the classic window forgot the welcome, which would be shown again")
	}
}

func TestABuildWithoutTheWebviewOffersTheNativeWindowAlone(t *testing.T) {
	a := &App{dataDir: t.TempDir(), window: windowState{running: windowpref.Native}}
	if err := windowpref.Save(a.dataDir, windowpref.Choice{Window: windowpref.WebView}); err != nil {
		t.Fatal(err)
	}
	if got := a.InterfaceGet(); got.Window != "native" || got.Webview {
		t.Errorf("%+v: a build without the webview says it would open it", got)
	}
	if _, err := a.InterfaceSet("webview"); err == nil {
		t.Error("a build without the webview chose it")
	}
}

func TestARestartQuitsOnlyOnceTheNextCopyRuns(t *testing.T) {
	desk := &quitDesk{}
	started := 0
	a := &App{dataDir: t.TempDir(), desk: desk}
	a.window.relaunch = func() error { started++; return nil }
	if err := a.InterfaceRestart(); err != nil {
		t.Fatal(err)
	}
	if started != 1 || desk.quits != 1 {
		t.Fatalf("started %d copies and quit %d times, want one of each", started, desk.quits)
	}
	a.window.relaunch = func() error { return errors.New("no such file") }
	if err := a.InterfaceRestart(); err == nil {
		t.Error("a copy that did not start was not said")
	}
	if desk.quits != 1 {
		t.Error("the window quit although nothing was started after it")
	}
}

func TestAProblemIsReportedWithTheVersionAndTheSystem(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	raw := a.InterfaceGet().Report
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "github.com" || u.Path != "/SnmpLens/SnmpLens/issues/new" {
		t.Errorf("%s is not the repository's new issue", raw)
	}
	q := u.Query()
	if q.Get("template") != "native-window.yml" || q.Get("version") != updater.Version ||
		q.Get("os") != runtime.GOOS+"/"+runtime.GOARCH || len(q) != 3 {
		t.Errorf("%s: want the form, the version and the system, and nothing else", raw)
	}
	if !strings.Contains(raw, "template=native-window.yml") {
		t.Error("the form is not named")
	}
}

// The form the report opens fills in the fields the address names: GitHub
// matches a query parameter to a field's id and ignores one it has no field
// for, so a renamed id would leave the person typing what we knew.
func TestTheReportFormHasTheFieldsTheAddressFills(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, ".github", "ISSUE_TEMPLATE", "native-window.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// A checkout on Windows ends the lines with CRLF.
	form := strings.ReplaceAll(string(raw), "\r\n", "\n")
	u, _ := url.Parse(reportURL("v0.0.0"))
	for key := range u.Query() {
		if key == "template" {
			continue
		}
		if !strings.Contains(form, "\n    id: "+key+"\n") {
			t.Errorf("the form has no field %q for the address to fill", key)
		}
	}
}

// handDesk is a window that counts the times it was shown and asked to quit.
type handDesk struct {
	Desktop
	shows, quits atomic.Int32
}

func (d *handDesk) Show() { d.shows.Add(1) }
func (d *handDesk) Quit() { d.quits.Add(1) }

// An installation is handed over once: one an earlier version used, before
// the window could be chosen, with nothing in state/ yet.
func TestOnlyAnInstallationFromBeforeTheChoiceIsHandedOver(t *testing.T) {
	used := func(t *testing.T, names ...string) string {
		dir := t.TempDir()
		for _, n := range names {
			path := filepath.Join(dir, n)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(n, "/") {
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	for _, tc := range []struct {
		name  string
		files []string
		due   bool
	}{
		{"1.11, MIBs and history", []string{"mibs/", "monitoring.db", "service.json"}, true},
		{"1.11, its database alone", []string{"monitoring.db"}, true},
		{"1.11, its MIB folder alone", []string{"mibs/"}, true},
		{"a new installation", nil, false},
		{"a new installation's directory", []string{"service.json"}, false},
		{"already chosen", []string{"mibs/", "monitoring.db", windowpref.FileName}, false},
		{"already handed over", []string{"mibs/", "monitoring.db", "state/settings.state"}, false},
		{"state/ without a document", []string{"mibs/", "state/"}, true},
	} {
		if got := HandOverDue(used(t, tc.files...)); got != tc.due {
			t.Errorf("%s: HandOverDue = %v, want %v", tc.name, got, tc.due)
		}
	}
}

// The renderer of a hand-over start, once it has handed over, writes the
// choice and starts the native window; on any other start it goes on.
func TestAHandOverEndsInTheNativeWindow(t *testing.T) {
	desk := &handDesk{}
	started := 0
	a := &App{dataDir: t.TempDir(), desk: desk}
	a.window.webview, a.window.handOver = true, true
	a.window.relaunch = func() error { started++; return nil }
	if leaving, err := a.InterfaceHandedOver(true); !leaving || err != nil {
		t.Fatalf("InterfaceHandedOver(true) = %v, %v; want the window to leave", leaving, err)
	}
	if started != 1 || desk.quits.Load() != 1 || desk.shows.Load() != 0 {
		t.Fatalf("started %d, quit %d, shown %d: want the next copy started and this one gone unseen",
			started, desk.quits.Load(), desk.shows.Load())
	}
	if !windowpref.Saved(a.dataDir) || windowpref.Load(a.dataDir).Window != windowpref.Native {
		t.Error("the choice was not written, so the next start would hand over again")
	}
	if HandOverDue(a.dataDir) {
		t.Error("handed over, and still due")
	}
	if leaving, _ := a.InterfaceHandedOver(true); leaving || started != 1 {
		t.Error("a second call started another copy")
	}

	plain := &App{dataDir: t.TempDir(), desk: desk}
	plain.window.webview = true
	plain.window.relaunch = func() error { started++; return nil }
	if leaving, err := plain.InterfaceHandedOver(true); leaving || err != nil || started != 1 {
		t.Fatalf("an ordinary start: %v, %v, %d copies; want it to go on", leaving, err, started)
	}
	if windowpref.Saved(plain.dataDir) {
		t.Error("an ordinary start of the classic window wrote the choice")
	}
}

// Nothing handed over — Go's documents could not be read — leaves the classic
// window shown, and the next start tries again.
func TestAHandOverThatCouldNotHappenShowsTheClassicWindow(t *testing.T) {
	desk := &handDesk{}
	a := &App{dataDir: t.TempDir(), desk: desk}
	a.window.webview, a.window.handOver = true, true
	a.window.relaunch = func() error { t.Fatal("started again with nothing handed over"); return nil }
	if leaving, err := a.InterfaceHandedOver(false); leaving || err != nil {
		t.Fatalf("InterfaceHandedOver(false) = %v, %v", leaving, err)
	}
	if desk.shows.Load() != 1 || desk.quits.Load() != 0 {
		t.Fatalf("shown %d, quit %d: want the window shown", desk.shows.Load(), desk.quits.Load())
	}
	if windowpref.Saved(a.dataDir) {
		t.Error("the choice was written, so the next start would not try again")
	}

	failing := &App{dataDir: t.TempDir(), desk: &handDesk{}}
	failing.window.webview, failing.window.handOver = true, true
	failing.window.relaunch = func() error { return errors.New("no such file") }
	if leaving, err := failing.InterfaceHandedOver(true); leaving || err == nil {
		t.Fatalf("a copy that did not start: %v, %v; want the error and the window kept", leaving, err)
	}
	if d := failing.desk.(*handDesk); d.shows.Load() != 1 || d.quits.Load() != 0 {
		t.Error("the window was not shown when the next copy could not start")
	}
}

// A renderer that never says is a hidden window nobody can find: it is shown
// once the patience runs out, and a late word no longer starts anything.
func TestAHiddenHandOverIsShownWhenTheRendererNeverSays(t *testing.T) {
	desk := &handDesk{}
	a := &App{dataDir: t.TempDir(), desk: desk}
	a.window.webview, a.window.handOver = true, true
	a.window.relaunch = func() error { t.Fatal("started after the window was shown"); return nil }
	a.awaitHandOver(50 * time.Millisecond)
	deadline := time.Now().Add(30 * time.Second)
	for desk.shows.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if desk.shows.Load() != 1 {
		t.Fatal("the window was never shown")
	}
	if leaving, _ := a.InterfaceHandedOver(true); leaving {
		t.Error("a late hand-over left a window the person may be using")
	}
}

// In a Flatpak the next copy is asked of the portal, in a sandbox of its own:
// a child of this one would end with this sandbox.
func TestTheNextCopyIsStartedWhereItOutlivesThisOne(t *testing.T) {
	if got := relaunchCommand("/opt/snmplens/snmplens", 4242, false); strings.Join(got, " ") != "/opt/snmplens/snmplens "+updater.AfterUpdateFlag+" 4242" {
		t.Errorf("outside a sandbox: %q", got)
	}
	got := relaunchCommand("/app/bin/snmplens", 2, true)
	if strings.Join(got, " ") != "/app/bin/snmplens "+updater.AfterUpdateFlag {
		t.Errorf("in a Flatpak: %q; want no process ID the other sandbox cannot see", got)
	}
}

// The native window opened in the classic one's place: kept, it is the one
// opened from then on; and the classic one is tried again only when asked.
func TestWhatOpenedInsteadIsKeptOrNot(t *testing.T) {
	dir := t.TempDir()
	restarted := 0
	a := &App{dataDir: dir, desk: &quitDesk{}, window: windowState{running: windowpref.Native, webview: true, instead: windowpref.NotHandedOver}}
	a.window.relaunch = func() error { restarted++; return nil }
	l := &Lifecycle{a: a}
	if l.Instead() != "notHandedOver" {
		t.Errorf("Instead() = %q", l.Instead())
	}
	if err := windowpref.Owe(dir); err != nil {
		t.Fatal(err)
	}
	// Whatever this window writes meanwhile, what is owed is still due.
	if err := a.StateSave("snmplens_favorites", "[]"); err != nil {
		t.Fatal(err)
	}
	if !HandOverDue(dir) {
		t.Fatal("a document written in the native window ended what was owed")
	}
	if err := l.TryClassicAgain(); err != nil || restarted != 1 {
		t.Fatalf("tried again: %v, %d starts", err, restarted)
	}
	if c := windowpref.Load(dir); c.Window != windowpref.Native || !HandOverDue(dir) {
		t.Errorf("trying the hand-over again chose the classic window: %+v", c)
	}
	if err := l.GoOnWithout(); err != nil {
		t.Fatal(err)
	}
	if HandOverDue(dir) || windowpref.Load(dir).Window != windowpref.Native {
		t.Errorf("gone on without: %+v", windowpref.Load(dir))
	}
	if err := l.TryClassicAgain(); err != nil || restarted != 2 || windowpref.Load(dir).Window != windowpref.WebView {
		t.Errorf("the classic window tried again: %v, %d starts, %+v", err, restarted, windowpref.Load(dir))
	}
}

func TestTheChoiceSaysWhetherTheClassicWindowWouldOpen(t *testing.T) {
	ready := false
	a := &App{dataDir: t.TempDir(), window: windowState{webview: true, ready: func() bool { return ready }}}
	if a.InterfaceGet().Ready {
		t.Error("ready without what draws it")
	}
	ready = true
	if !a.InterfaceGet().Ready {
		t.Error("not ready with it")
	}
	a.window.webview = false
	if a.InterfaceGet().Ready {
		t.Error("ready in a build without it")
	}
}
