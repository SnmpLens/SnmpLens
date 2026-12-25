package native

import (
	"context"
	"crypto/tls"
	"fmt"
	"image"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/demo"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// calls is what the window asks of the server, those a frame waits for apart.
type calls struct {
	mu     sync.Mutex
	where  string
	n      map[string]int            // page → calls
	held   map[string]map[string]int // call → page → how many while drawing
	longer map[string]time.Duration
}

func (c *calls) on(method string) func() {
	pc := make([]uintptr, 64)
	frames := runtime.CallersFrames(pc[:runtime.Callers(2, pc)])
	drawn, by := false, ""
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.Function, "(*ui).layout") {
			drawn = true
			break
		}
		if strings.Contains(f.Function, "internal/native.") {
			by = f.Function[strings.LastIndex(f.Function, "native.")+7:]
		}
		if !more {
			break
		}
	}
	start := time.Now()
	c.mu.Lock()
	c.n[c.where]++
	where := c.where
	if drawn {
		k := method + " < " + by
		if c.held[k] == nil {
			c.held[k] = map[string]int{}
		}
		c.held[k][where]++
	}
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.longer[method] = max(c.longer[method], time.Since(start))
		c.mu.Unlock()
	}
}

// TestTheWindowOfAServer opens a window on a server over TLS, as far as
// SNMPLENS_FAR says ("50ms" there and back), goes through every page and says how
// long each took to be drawn: a measure, run by hand.
func TestTheWindowOfAServer(t *testing.T) {
	far, err := time.ParseDuration(os.Getenv("SNMPLENS_FAR"))
	if err != nil {
		t.Skip("a measure, not a check")
	}
	addrs := make([]string, 8)
	for i := range addrs {
		addrs[i] = simtest.OwnAddress(t, 80+i)
	}
	port, traps := simtest.FreePort(t, addrs[0]), simtest.FreePort(t, "127.0.0.1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	home := func() string {
		d := t.TempDir()
		t.Setenv("HOME", d)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(d, ".config"))
		return filepath.Join(d, ".config", "SnmpLens")
	}
	files := app.Options{MIBs: os.DirFS("../.."), Presets: os.DirFS("../.."), Window: "native"}

	// The server, with the demo's bench: eight devices, their sessions, their
	// history.
	dir := home()
	files.Serves = true
	sa, sl := app.New(files)
	sl.Start(ctx, app.NoDesktop{})
	defer sl.Stop()
	g := sl.GeneralSettings()
	g.Port = port
	if err := sl.SaveGeneralSettings(g); err != nil {
		t.Fatal(err)
	}
	if err := demo.Make(sa, sl, demo.Bench{At: func(i int) (string, int) { return addrs[i], port }, Traps: traps}); err != nil {
		t.Fatal(err)
	}
	big := os.Getenv("SNMPLENS_BIG") != ""
	if big {
		makeBig(t, sa, sl)
	}
	at := time.Now()
	if big {
	} else if read, err := sl.ReadMap(ctx, app.MapRound{Devices: []string{sl.Targets().List[0].Address}, Hops: app.EveryHop, Links: true}, nil); err == nil {
		fmt.Printf("the same map, asked by the server for itself: %v, %d devices\n", time.Since(at).Round(time.Millisecond), len(read.Seen))
	}
	book := accounts.Open(dir)
	if err := book.Set("alice", accounts.Operator, "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	cert, print, err := app.ServerCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		_ = sl.ServeTeam(tls.NewListener(l, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}), book, "test")
	}()

	// The window, on a computer of its own.
	home()
	c := &calls{where: "start", n: map[string]int{}, held: map[string]map[string]int{}, longer: map[string]time.Duration{}}
	files.Serves = false
	files.Server = &app.ServerAddress{Address: l.Addr().String(), User: "alice", Password: "correct horse battery", Fingerprint: print, Delay: far / 2, OnCall: c.on}
	a, wl := app.New(files)
	began := time.Now()
	if err := wl.Connect(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("connected in %v\n", time.Since(began).Round(time.Millisecond))
	m := newModel(func() {})
	m.desk.out = &fakeNotifier{}
	wl.Start(ctx, noDesk{m})
	defer wl.Stop()
	tr, err := i18n.Load(os.DirFS("../../frontend/src/i18n"), "en")
	if err != nil {
		t.Fatal(err)
	}
	s := &shell{t: t, size: image.Pt(1600, 1000)}
	s.u = newUI(m, &names{}, "test", tr, appOf{a, wl}, os.DirFS("../../frontend/src/i18n"))
	s.u.browse = func(string) {}
	s.u.files = &fakeDialogs{}
	s.u.heard = func(text string) { fmt.Println("  said:", text) }
	s.gtx = layout.Context{Ops: new(op.Ops), Source: s.r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	opening := time.Now()
	m.setSource(a)
	came, _ := wl.Traffic()
	fmt.Printf("%d sessions, %.1f MB\n", len(m.sessions), float64(came)/1e6)
	fmt.Printf("sessions and readings in %v, %d targets\n", time.Since(opening).Round(time.Millisecond), len(wl.Targets().List))
	go m.watchHead(appOf{a, wl}, ctx.Done())
	docs, err := a.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	s.u.adoptDocuments(docs)
	s.u.loadRecent()
	resp := wl.LoadMibs()
	m.post(func() { s.u.mib.load(resp) })
	s.u.names.ready(wl.NameOIDs)

	if big {
		here := newModel(func() {})
		at := time.Now()
		here.setSource(sa)
		fmt.Printf("the same, by the server for itself: %v\n", time.Since(at).Round(time.Millisecond))
		was, _ := wl.Traffic()
		at = time.Now()
		first, n := time.Duration(0), 0
		if err := wl.Readings(ctx, keepPoints, func(app.SessionCurves) {
			if n++; n == 1 {
				first = time.Since(at)
			}
		}); err != nil {
			t.Fatal(err)
		}
		now, _ := wl.Traffic()
		fmt.Printf("the newest %d of each curve: %d sessions in %v, the first after %v, %.1f MB\n", keepPoints, n, time.Since(at).Round(time.Millisecond), first.Round(time.Millisecond), float64(now-was)/1e6)
		return
	}
	in0, out0 := wl.Traffic()
	fmt.Printf("%-22s %8s %8s %6s %9s %8s\n", "page", "slowest", "median", "calls", "came kB", "went kB")
	draw := func() time.Duration {
		at := time.Now()
		s.frame()
		return time.Since(at)
	}
	var all []time.Duration
	page := func(where string, open func()) {
		c.mu.Lock()
		c.where = where
		c.mu.Unlock()
		m.post(open)
		var took []time.Duration
		for range 40 {
			took = append(took, draw())
			time.Sleep(10 * time.Millisecond)
		}
		all = append(all, took...)
		slices.Sort(took)
		in, out := wl.Traffic()
		c.mu.Lock()
		n := c.n[where]
		c.mu.Unlock()
		fmt.Printf("%-22s %8v %8v %6d %9.1f %8.1f\n", where, took[len(took)-1].Round(100*time.Microsecond), took[len(took)/2].Round(100*time.Microsecond), n, float64(in-in0)/1024, float64(out-out0)/1024)
		in0, out0 = in, out
	}
	page("start", func() {})
	tab := func(n string) func() {
		return func() {
			s.u.tab.Selected = indexOf(map[string]tabID{"traps": tabTraps, "history": tabHistory, "monitor": tabMonitor, "network": tabNetwork, "events": tabEvents, "mib": tabMIB, "dashboard": tabDashboard, "operations": tabOperations}[n])
		}
	}
	for _, n := range []string{"traps", "history", "monitor", "events", "mib", "dashboard", "network"} {
		page(n, tab(n))
	}
	for i, n := range []string{"discovery", "ipscan", "portmap", "traffic", "routes", "vpn", "map", "ping", "traceroute", "tools"} {
		page("network/"+n, func() { s.u.network.view.Selected = i })
	}
	page("operations", tab("operations"))
	first := wl.Targets().List[0].Address
	page("sheet", func() { s.u.openSheet(first, "") })
	page("targets", func() { s.u.sheet.close(); s.u.openTargets(false) })
	page("rename a target", func() {
		_ = s.u.changeTargets(func(b *app.TargetBook) error { b.List[0].Label = "renamed"; return nil })
	})
	page("settings", func() { s.u.targets.open = false; s.u.openSection("notify") })
	_ = key.NameReturn

	slices.Sort(all)
	fmt.Printf("%d frames: median %v, 99th %v, slowest %v\n", len(all), all[len(all)/2], all[len(all)*99/100], all[len(all)-1])
	fmt.Println("asked of the server while drawing:")
	for k, v := range c.held {
		fmt.Println("  ", k, v)
	}
	type took struct {
		m string
		d time.Duration
	}
	var long []took
	for k, d := range c.longer {
		long = append(long, took{k, d})
	}
	slices.SortFunc(long, func(a, b took) int { return int(b.d - a.d) })
	for _, x := range long[:min(8, len(long))] {
		fmt.Printf("  %-28s up to %v\n", x.m, x.d.Round(time.Millisecond))
	}

	if big {
		return
	}
	// What a person asks of the devices.
	for _, o := range []app.Operation{{Kind: app.OpGet, OID: "1.3.6.1.2.1.1.5.0"}, {Kind: app.OpWalk, OID: "1.3.6.1.2.1.2.2"}, {Kind: app.OpSet, OID: "1.3.6.1.2.1.1.4.0", Value: "x", ValueType: "OctetString"}} {
		at := time.Now()
		ran, err := wl.RunOperation(o, nil)
		if err != nil {
			fmt.Println(o.Kind, err)
			continue
		}
		bad := 0
		why := ""
		for _, r := range ran.Results {
			if r.Error != "" {
				bad, why = bad+1, r.Error
			}
		}
		fmt.Printf("%s of %d devices: %v, %d objects, %d failed %s\n", o.Kind, len(ran.Results), time.Since(at).Round(time.Millisecond), ran.Total, bad, why)
	}
	at = time.Now()
	read, err := wl.ReadMap(ctx, app.MapRound{Devices: []string{first}, Hops: app.EveryHop, Links: true}, nil)
	fmt.Printf("map from %s: %v, %d devices, %v\n", first, time.Since(at).Round(time.Millisecond), len(read.Seen), err)
}

// makeBig gives the server five hundred targets and sixty more sessions of four
// readings each, with a day of history.
func makeBig(t *testing.T, a *app.App, l *app.Lifecycle) {
	if err := l.ChangeTargets(func(b *app.TargetBook) error {
		for i := range 500 {
			b.List = append(b.List, app.Target{Address: fmt.Sprintf("10.20.%d.%d", i/250, i%250+1), Label: fmt.Sprintf("switch-%d", i)})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	oids := []string{"1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.2.2.1.10.1", "1.3.6.1.2.1.2.2.1.10.2", "1.3.6.1.2.1.2.2.1.10.3"}
	now := time.Now()
	for i := range 60 {
		target := fmt.Sprintf("10.20.0.%d", i+1)
		id, err := a.MonitorCreateSession(strings.Join(oids, ","), []string{target}, 60000, "v2c", nil, fmt.Sprintf("session %d", i), engine.MonitorConnection{Port: 161, TimeoutSec: 1, Community: "public"})
		if err != nil {
			t.Fatal(err)
		}
		var pts []storage.DataPoint
		for k := range 1440 {
			for j, oid := range oids {
				v := float64(k*100 + j)
				pts = append(pts, storage.DataPoint{SessionID: id, OID: oid, Target: target, Value: &v, Timestamp: now.Add(time.Duration(k-1440) * time.Minute).UTC().Format(time.RFC3339Nano)})
			}
		}
		a.MonitorSaveDataPoints(pts)
	}
	// The buffer is written every few seconds.
	for range 300 {
		all, _ := a.MonitorLoadSessions()
		if pts, _ := a.MonitorLoadSessionData(all[len(all)-1].ID, 10); len(pts) == 10 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
}
