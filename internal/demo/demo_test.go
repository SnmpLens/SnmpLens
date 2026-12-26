package demo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/server"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/topology"
)

// desk is a window that draws nothing.
type desk struct{}

func (desk) Emit(string, ...interface{})                  {}
func (desk) OpenFile(app.FileDialog) (string, error)      { return "", nil }
func (desk) OpenFiles(app.FileDialog) ([]string, error)   { return nil, nil }
func (desk) OpenDirectory(app.FileDialog) (string, error) { return "", nil }
func (desk) SaveFile(app.FileDialog) (string, error)      { return "", nil }
func (desk) OpenURL(string)                               {}
func (desk) Show()                                        {}
func (desk) Hide()                                        {}
func (desk) Quit()                                        {}
func (desk) PreferDark(bool)                              {}

// files are what comes with SnmpLens.
var files = os.DirFS("../..")

// anywhere is where this machine's loopback has room for the devices.
func anywhere(t *testing.T) (addrs []string, port, traps int) {
	t.Helper()
	if testing.Short() {
		t.Skip("starts the application and eight devices")
	}
	addrs = make([]string, len(devices))
	for i := range addrs {
		addrs[i] = simtest.OwnAddress(t, 40+i)
	}
	return addrs, simtest.FreePort(t, addrs[0]), simtest.FreePort(t, "127.0.0.1")
}

// A server that is tried is filled the same way, though it has no folder of presets.
func TestAServerIsFilledToo(t *testing.T) {
	addrs, port, traps := anywhere(t)
	p := server.Place{Dir: t.TempDir()}
	db, err := p.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	book, err := accounts.Open(db)
	if err == nil {
		err = book.Add("alice", "correct horse battery", accounts.Rights{Role: accounts.Admin})
	}
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	s, err := server.Start(server.Options{Place: p, Listen: "127.0.0.1:0", App: app.Options{MIBs: files, Presets: files},
		Started: func(a *app.App, l *app.Lifecycle) {
			was := l.GeneralSettings()
			g := was
			// It listens already, as a server does from its start where the system lets it
			// have its port, and must go to the port of the bench.
			g.TrapPort = simtest.FreePort(t, "127.0.0.1")
			err := l.SaveGeneralSettings(was, g)
			if !l.TrapListenerRunning() {
				_, listens := l.ListenForTraps()
				err = errors.Join(err, listens)
			}
			if err != nil {
				t.Error(err)
			}
			was = g
			g.Port, g.TrapPort = port, traps
			if err := errors.Join(l.SaveGeneralSettings(was, g), Make(a, l, Bench{At: func(i int) (string, int) { return addrs[i], port }, Traps: traps})); err != nil {
				t.Error(err)
			}
			if list, err := a.MonitorLoadSessions(); err != nil || len(list) != len(presets)+1 {
				t.Errorf("%d session(s), %v", len(list), err)
			}
			for tries := 0; ; tries++ {
				c, err := net.ListenPacket("udp", fmt.Sprintf(":%d", traps))
				if err != nil {
					break
				}
				c.Close()
				if tries == 100 {
					t.Errorf("nothing listens on port %d", traps)
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	s.Stop()
}

// The bench the browser demo opens on is made whole by the application's own
// methods: every device started and a target, the cables mapped as one
// network, the presets bound, the server watched, the history begun. The
// browser's network is in memory; here it is this machine's loopback.
func TestTheBenchIsMadeWhole(t *testing.T) {
	addrs, port, traps := anywhere(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	a, l := app.New(app.Options{MIBs: files, Presets: files, Window: "native"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l.Start(ctx, desk{})
	stop := sync.OnceFunc(l.Stop)
	defer stop()

	// The neighbours a walk reaches are asked on the default port, as a
	// network's are on 161, which this machine keeps for root.
	was := l.GeneralSettings()
	g := was
	g.Port = port
	if err := l.SaveGeneralSettings(was, g); err != nil {
		t.Fatal(err)
	}
	bench := Bench{At: func(i int) (string, int) { return addrs[i], port }, Traps: traps}
	if err := Make(a, l, bench); err != nil {
		t.Fatal(err)
	}

	running := 0
	for _, d := range a.ListSimulatedDevices() {
		if d.Running {
			running++
		}
	}
	if running != len(devices) {
		t.Errorf("%d device(s) running, want %d: %+v", running, len(devices), a.ListSimulatedDevices())
	}
	if got := len(l.Targets().List); got != len(devices) {
		t.Errorf("%d target(s), want %d", got, len(devices))
	}
	sessions, err := a.MonitorLoadSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != len(presets)+1 {
		t.Errorf("%d session(s), want a preset's per device bound and the server's load", len(sessions))
	}
	if h, err := l.RecentHistory(5); err != nil || len(h) < 2 {
		t.Errorf("history: %d entries, %v", len(h), err)
	}

	// The targets write: the page says sysContact.0 can be set and read back.
	ran, err := l.RunOperation(app.Operation{Kind: app.OpSet, OID: "1.3.6.1.2.1.1.4.0", Value: "ops@example.net", ValueType: "DisplayString"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range ran.Results {
		if r.Error != "" {
			t.Errorf("SET on %s: %s", r.Target, r.Error)
		}
	}
	ran, err = l.RunOperation(app.Operation{Kind: app.OpGet, OID: "1.3.6.1.2.1.1.4.0"}, nil)
	if err != nil || len(ran.Results) != len(devices) {
		t.Fatalf("GET after the SET: %v, %d results", err, len(ran.Results))
	}
	for _, r := range ran.Results {
		if r.Result == nil || fmt.Sprint(r.Result.Value) != "ops@example.net" {
			t.Errorf("sysContact.0 on %s after the SET: %+v %s", r.Target, r.Result, r.Error)
		}
	}

	read, err := l.ReadMap(ctx, app.MapRound{Devices: []string{net.JoinHostPort(addrs[0], strconv.Itoa(port))}, Hops: app.EveryHop, Links: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	graph, _ := topology.Draw(read.Seen)
	names := map[string]bool{}
	for _, n := range graph.Nodes {
		if n.Managed {
			names[n.Name] = true
		}
	}
	for _, c := range cables {
		for _, name := range []string{c[0], c[2]} {
			if !names[name] {
				t.Errorf("%s is not on the map from the core: %v", name, names)
			}
		}
	}

	// The page keeps what the application wrote, and the next visit starts
	// over it: the bench comes back up as a desktop's does at its next start,
	// with nothing made again.
	stop()
	a, l = app.New(app.Options{MIBs: files, Presets: files, Window: "native"})
	l.Start(ctx, desk{})
	defer l.Stop()
	running = 0
	for _, d := range a.ListSimulatedDevices() {
		if d.Running {
			running++
		}
	}
	if running != len(devices) || len(a.ListSimulatedDevices()) != len(devices) {
		t.Errorf("after a restart, %d device(s) running of %d, want %d", running, len(a.ListSimulatedDevices()), len(devices))
	}
	if !l.TrapListenerRunning() {
		t.Error("after a restart, the trap listener is not running")
	}
	if got := len(a.MonitorRunning()); got != len(presets)+1 {
		t.Errorf("after a restart, %d session(s) running, want %d", got, len(presets)+1)
	}
	// Every session's first poll falls within two seconds of its start
	// (pkg/monitor's startSpreadWindow), and the devices answer it: they start
	// before the supervision resumes the sessions. Started after it, they were
	// silent to it in a browser, where eight devices take seconds to start, and
	// each session said its device had stopped responding at every visit. Here
	// they start in milliseconds and the old order passed too; this holds the
	// outcome, and app.startup's order is what decides it.
	time.Sleep(3 * time.Second)
	down, err := a.EventsQuery(events.Filter{Kinds: []string{events.KindReachabilityDown}})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range down.Items {
		t.Errorf("after a restart, %s stopped responding to %q", e.Source, e.SessionName)
	}
}
