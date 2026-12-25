package native

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/demo"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/simulator/simtest"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"image"
)

// spy counts the calls the window makes of the application, apart those made
// while a frame is laid out: whatever they wait for, the window waits for.
type spy struct {
	mu     sync.Mutex
	where  string
	inside map[string]map[string]int // call → where → how many
	aside  map[string]int
	slow   map[string]time.Duration
}

func (s *spy) call(name string) func() {
	pc := make([]uintptr, 64)
	frames := runtime.CallersFrames(pc[:runtime.Callers(2, pc)])
	drawn := false
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.Function, "(*ui).layout") {
			drawn = true
			break
		}
		if !more {
			break
		}
	}
	start := time.Now()
	return func() {
		took := time.Since(start)
		s.mu.Lock()
		defer s.mu.Unlock()
		if !drawn {
			s.aside[name]++
			return
		}
		if s.inside[name] == nil {
			s.inside[name] = map[string]int{}
		}
		s.inside[name][s.where]++
		s.slow[name] = max(s.slow[name], took)
	}
}

func (s *spy) at(where string) { s.mu.Lock(); s.where = where; s.mu.Unlock() }

type noDesk struct{ m *model }

func (d noDesk) Emit(name string, data ...interface{})      { d.m.onEvent(name, data...) }
func (noDesk) OpenFile(app.FileDialog) (string, error)      { return "", nil }
func (noDesk) OpenFiles(app.FileDialog) ([]string, error)   { return nil, nil }
func (noDesk) OpenDirectory(app.FileDialog) (string, error) { return "", nil }
func (noDesk) SaveFile(app.FileDialog) (string, error)      { return "", nil }
func (noDesk) OpenURL(string)                               {}
func (noDesk) Show()                                        {}
func (noDesk) Hide()                                        {}
func (noDesk) Quit()                                        {}
func (noDesk) PreferDark(bool)                              {}

// TestWhatTheWindowAsksWhileItDraws goes through every page of the window over
// the demo's bench and lists what it asks of the application on the goroutine
// that draws: SNMPLENS_MEASURE=1.
func TestWhatTheWindowAsksWhileItDraws(t *testing.T) {
	if os.Getenv("SNMPLENS_MEASURE") == "" {
		t.Skip("a measure, not a check")
	}
	addrs := make([]string, 8)
	for i := range addrs {
		addrs[i] = simtest.OwnAddress(t, 60+i)
	}
	port, traps := simtest.FreePort(t, addrs[0]), simtest.FreePort(t, "127.0.0.1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	a, l := app.New(app.Options{MIBs: os.DirFS("../.."), Presets: os.DirFS("../.."), Window: "native"})
	m := newModel(func() {})
	m.desk.out = &fakeNotifier{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l.Start(ctx, noDesk{m})
	defer l.Stop()
	g := l.GeneralSettings()
	g.Port = port
	if err := l.SaveGeneralSettings(g); err != nil {
		t.Fatal(err)
	}
	if err := demo.Make(a, l, demo.Bench{At: func(i int) (string, int) { return addrs[i], port }, Traps: traps}); err != nil {
		t.Fatal(err)
	}
	tr, err := i18n.Load(os.DirFS("../../frontend/src/i18n"), "en")
	if err != nil {
		t.Fatal(err)
	}
	sp := &spy{inside: map[string]map[string]int{}, aside: map[string]int{}, slow: map[string]time.Duration{}}
	src := spySource{appOf{a, l}, sp}
	s := &shell{t: t, size: image.Pt(1600, 1000)}
	s.u = newUI(m, &names{}, "test", tr, src, os.DirFS("../../frontend/src/i18n"))
	s.u.browse = func(string) {}
	s.u.files = &fakeDialogs{}
	s.gtx = layout.Context{Ops: new(op.Ops), Source: s.r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	m.setSource(a)
	go m.watchHead(appOf{a, l}, ctx.Done())
	docs, err := a.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	s.u.adoptDocuments(docs)
	s.u.loadRecent()
	resp := l.LoadMibs()
	m.post(func() { s.u.mib.load(resp) })
	m.setMibs(12)
	s.u.names.ready(l.NameOIDs)

	rest := func(where string) {
		sp.at(where)
		for range 25 {
			s.frame()
			time.Sleep(12 * time.Millisecond)
		}
	}
	rest("start")
	for i, name := range []string{"operations", "traps", "history", "monitor", "network", "events", "mib", "dashboard"} {
		s.press(key.Name(fmt.Sprint(i+1)), key.ModShortcut)
		rest(name)
	}
	s.press("5", key.ModShortcut)
	for i, name := range []string{"discovery", "ipscan", "portmap", "traffic", "routes", "vpn", "map", "ping", "traceroute", "tools"} {
		s.u.network.view.Selected = i
		rest("network/" + name)
	}
	s.press("7", key.ModShortcut)
	s.u.lib.editor = true
	rest("mib/editor")
	s.press("1", key.ModShortcut)
	for _, sec := range settingsSections {
		m.post(func() { s.u.openSection(sec.id) })
		rest("settings/" + sec.id)
	}
	m.post(func() { s.u.settings.open = false })
	s.frame()
	m.post(func() { s.u.openTargets(false) })
	rest("targets")
	m.post(func() { s.u.targets.open = false })
	m.post(func() { s.u.openSimulator() })
	rest("simulator")
	m.post(func() { s.u.sim.open = false })
	first := l.Targets().List[0].Address
	m.post(func() { s.u.openSheet(first, "") })
	rest("sheet")
	m.post(func() { s.u.sheet.close() })
	m.post(func() { s.u.openFinder("1.3.6.1.4.1.9.9.42") })
	rest("finder")

	names := []string{}
	for n := range sp.inside {
		names = append(names, n)
	}
	slices.Sort(names)
	fmt.Printf("%d methods called while drawing, %d called aside\n", len(names), len(sp.aside))
	for _, n := range names {
		fmt.Printf("%-28s %8v  %v\n", n, sp.slow[n].Round(time.Microsecond), sp.inside[n])
	}
}
