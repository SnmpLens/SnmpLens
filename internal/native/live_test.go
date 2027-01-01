package native

import (
	"context"
	"os"
	"sync"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// quietDesk is a desktop that shows nothing.
type quietDesk struct {
	app.Desktop
	m *model
}

func (quietDesk) PreferDark(bool) {}
func (quietDesk) Show()           {}

func (d quietDesk) Emit(name string, data ...any) { d.m.onEvent(name, data...) }

// newLive is the window over the application itself, on simulated devices: what a page asks
// and what comes of it are both the real ones.
func newLive(t *testing.T, width int, devices ...simulator.Device) (*shell, []string) {
	t.Helper()
	home := t.TempDir()
	for _, v := range []string{"XDG_CONFIG_HOME", "AppData"} { // not HOME, where macOS has the Keychain: without one, it asks
		t.Setenv(v, home)
	}
	files := os.DirFS("../..")
	a, l := app.New(app.Options{MIBs: files, Presets: files, Window: "native", DataDir: home})
	s := newShell(t, width)
	m := newModel(func() {})
	m.teamOf = l.Team
	m.desk.out = s.notes
	n := &names{}
	src := appOf{a, l}
	heard := s.u.heard
	s.u = newUI(m, n, "test", s.u.tr, src, os.DirFS("../../frontend/src/i18n"))
	s.u.heard, s.u.browse, s.u.files = heard, func(string) {}, &fakeDialogs{}
	ctx, cancel := context.WithCancel(context.Background())
	l.Start(ctx, quietDesk{m: m})
	stop := sync.OnceFunc(func() { cancel(); l.Stop() })
	t.Cleanup(stop)

	var targets []string
	for _, d := range devices {
		targets = append(targets, simtest.Start(t, d).Target())
	}
	if err := l.ChangeTargets(func(b *app.TargetBook) error {
		b.List = nil
		for i, target := range targets {
			b.List = append(b.List, app.Target{Address: target, Label: devices[i].Name, Enabled: true})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	resp := l.LoadMibs()
	s.u.mibsLoaded(resp)
	n.ready(l.NameOIDs, a.ResolveOid)
	m.setSource(src)
	s.frame()
	return s, targets
}
