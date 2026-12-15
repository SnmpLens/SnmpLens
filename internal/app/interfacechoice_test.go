package app

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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
	a := &App{configDir: t.TempDir(), window: windowState{running: windowpref.Native, webview: true}}
	if got := a.InterfaceGet(); got.Window != "native" || got.Running != "native" || !got.Webview {
		t.Fatalf("a new installation: %+v, want the native window chosen and running", got)
	}
	got, err := a.InterfaceSet("webview")
	if err != nil || got.Window != "webview" || got.Running != "native" {
		t.Fatalf("InterfaceSet(webview) = %+v, %v", got, err)
	}
	if windowpref.Load(a.configDir).Window != windowpref.WebView {
		t.Error("the choice was not written where the next start reads it")
	}
	if _, err := a.InterfaceSet("electron"); err == nil {
		t.Error("a window nobody knows was chosen")
	}
	if a.InterfaceGet().Window != "webview" {
		t.Error("a refused choice replaced the one before it")
	}
}

func TestTheChoiceKeepsTheWelcome(t *testing.T) {
	a := &App{configDir: t.TempDir(), window: windowState{running: windowpref.Native, webview: true}}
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
	a := &App{configDir: t.TempDir(), window: windowState{running: windowpref.Native}}
	if err := windowpref.Save(a.configDir, windowpref.Choice{Window: windowpref.WebView}); err != nil {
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
	a := &App{configDir: t.TempDir(), desk: desk}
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
	a := &App{configDir: t.TempDir()}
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
