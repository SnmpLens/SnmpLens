package app

// SnmpLens against its own simulator, one thing followed through several
// features at once: a device identified, a preset bound to it and polled; a
// threshold crossed, journalled and delivered to a webhook; a device going down
// and coming back; its notifications journalled and routed; a request it
// refuses coming back as a trap; a v3 session outliving the device's restart.
//
// Each feature has its own tests. These are for the seams between them, which
// no single package owns and which only a real agent on the other side of a real
// socket exercises.

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

const liveUptime = "1.3.6.1.2.1.1.3.0"

var liveUser = snmp.V3Params{User: "ops", SecLevel: "AuthPriv",
	AuthProto: "SHA256", AuthPass: "authpass-1", PrivProto: "AES", PrivPass: "privpass-1"}

var liveSimUser = simulator.User{Name: "ops", SecLevel: "AuthPriv",
	AuthProto: "SHA256", AuthPass: "authpass-1", PrivProto: "AES", PrivPass: "privpass-1"}

// liveApp is an App wired as startup wires it — the poll clock persisting and
// evaluating, the event router, the notification dispatcher, the simulator, and
// a headless SNMP client journalling what it hears — with no window.
type liveApp struct {
	*App
	presets string

	mu     sync.Mutex
	points []monitor.Point
}

func newLiveApp(t *testing.T) *liveApp {
	t.Helper()
	l := &liveApp{}
	// The engine tells l what it polled, as it tells a window.
	a, presetDir := newBindAppWith(t, l)
	l.App, l.presets = a, presetDir
	a.sim = newSimulatorService(t.TempDir())
	t.Cleanup(a.sim.fleet.StopAll)
	return l
}

// Emit keeps what the engine polled.
func (l *liveApp) Emit(name string, data ...interface{}) {
	if name != "monitor:samples" || len(data) == 0 {
		return
	}
	m, ok := data[0].(map[string]interface{})
	if !ok {
		return
	}
	points, _ := m["points"].([]monitor.Point)
	l.mu.Lock()
	l.points = append(l.points, points...)
	l.mu.Unlock()
}

// await waits until done holds over what session has polled so far.
func (l *liveApp) await(t *testing.T, session string, within time.Duration, done func([]monitor.Point) bool) []monitor.Point {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		l.mu.Lock()
		var got []monitor.Point
		for _, p := range l.points {
			if p.SessionID == session {
				got = append(got, p)
			}
		}
		l.mu.Unlock()
		if done(got) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d sample(s) in %v, and not the ones awaited: %+v", len(got), within, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// awaitEvents waits until done holds over the journal's events matching f.
func (l *liveApp) awaitEvents(t *testing.T, f events.Filter, within time.Duration, done func([]events.Event) bool) []events.Event {
	t.Helper()
	f.Limit = 500
	deadline := time.Now().Add(within)
	for {
		page, err := l.localEngine().Storage().QueryEvents(f)
		if err != nil {
			t.Fatal(err)
		}
		if done(page.Items) {
			return page.Items
		}
		if time.Now().After(deadline) {
			var lines []string
			for _, e := range page.Items {
				lines = append(lines, e.Kind+" "+e.Source+" "+e.OID)
			}
			t.Fatalf("the journal holds %d matching event(s), and not the ones awaited:\n%s",
				len(page.Items), strings.Join(lines, "\n"))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func some(n int) func([]events.Event) bool {
	return func(e []events.Event) bool { return len(e) >= n }
}

// listen starts the application's trap listener, accepting users, and returns
// its port. It binds on a goroutine of its own, hence the pause the listener's
// other tests take too.
func (l *liveApp) listen(t *testing.T, users []snmp.V3Params) int {
	t.Helper()
	port := freeUDPPort(t)
	// The engine's listener, as the Traps tab starts it: the window's own
	// client sends, and journals nothing.
	if _, err := l.StartTrapListener(snmp.TrapListenerRequest{Port: port, Users: users}); err != nil {
		t.Fatalf("cannot bind a trap listener: %v", err)
	}
	t.Cleanup(l.StopTrapListener)
	time.Sleep(400 * time.Millisecond)
	return port
}

func copyPresets(t *testing.T, dir string, files ...string) {
	t.Helper()
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(repoRoot, "presets", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// hookServer is a webhook receiver, keeping every body it is sent.
type hookServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []string
}

func newHookServer(t *testing.T) *hookServer {
	t.Helper()
	h := &hookServer{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.bodies = append(h.bodies, string(b))
		h.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(h.Close)
	return h
}

// await waits for n bodies containing want.
func (h *hookServer) await(t *testing.T, n int, want string, within time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		h.mu.Lock()
		var got []string
		for _, b := range h.bodies {
			if strings.Contains(b, want) {
				got = append(got, b)
			}
		}
		total := len(h.bodies)
		h.mu.Unlock()
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d webhook bodies contain %q in %v, want %d", len(got), total, want, within, n)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// route sends the events match selects to a webhook, as an operator sets it up
// in the settings.
func (l *liveApp) route(t *testing.T, match notify.RouteMatch) *hookServer {
	t.Helper()
	h := newHookServer(t)
	sink, err := l.NotifySaveSink(notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true,
		Webhook: notify.WebhookConfig{URL: h.URL}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.localEngine().Storage().SaveRoute(notify.Route{Name: "test", Enabled: true, Priority: 1,
		Match: match, SinkIDs: []string{sink.ID}}); err != nil {
		t.Fatal(err)
	}
	return h
}

// ownAddress is 127.0.0.n where this machine answers on it, 127.0.0.1 where it
// does not (macOS without aliases): a device on an address of its own is how
// the journal's source is told from the listener's own.
func ownAddress(n int) string {
	address := "127.0.0." + string(rune('0'+n/10)) + string(rune('0'+n%10))
	c, err := net.ListenPacket("udp", net.JoinHostPort(address, "0"))
	if err != nil {
		return "127.0.0.1"
	}
	c.Close()
	return address
}

// Every model is identified as what it is, the preset written for it comes
// first, each preset it feeds binds — discovery included, through a target
// naming its port — and the first round of polling answers every OID the preset
// asks for. A healthy device raises none of the bands those presets carry.
func TestSnmpLensIdentifiesBindsAndPollsEachSimulatedModel(t *testing.T) {
	bundled := []string{"interfaces.json", "host-resources.json", "switch-drawing.json",
		"switch-ports.json", "cisco-generic.json", "ups.json", "port-traffic.json", "disk-space.json"}
	for _, c := range []struct {
		model   string
		presets []string
		first   string // the preset that claims the device, if one does
	}{
		{"linux-server", []string{"interfaces.json", "host-resources.json", "disk-space.json"}, ""},
		{"windows-server", []string{"host-resources.json"}, ""},
		{"cisco-catalyst-24", []string{"switch-drawing.json", "switch-ports.json", "cisco-generic.json"}, "cisco-generic.json"},
		{"cisco-isr-4331", []string{"cisco-generic.json"}, "cisco-generic.json"},
		{"synology-nas", []string{"host-resources.json"}, ""},
		{"apc-smart-ups", []string{"ups.json"}, ""},
	} {
		t.Run(c.model, func(t *testing.T) {
			l := newLiveApp(t)
			copyPresets(t, l.presets, bundled...)
			d := simtest.Start(t, simulator.Device{Model: c.model, Name: "dev-" + c.model})

			id := l.IdentifyDevice(snmp.TestRequest{Target: d.Target(), Community: "public", Version: "v2c", Timeout: 2})
			if id.Error != "" || id.SysName != d.Name {
				t.Fatalf("identified as %+v", id)
			}
			switch {
			case c.first != "" && (id.Matched < 1 || id.Presets[0].File != c.first):
				t.Errorf("%d preset(s) claim it and %q comes first; want %s first", id.Matched, id.Presets[0].File, c.first)
			case c.first == "" && id.Matched != 0:
				t.Errorf("%d preset(s) claim a device none is written for", id.Matched)
			}

			for _, file := range c.presets {
				sess, err := l.PresetBind(file, d.Target(), "v2c", engine.MonitorConnection{TimeoutSec: 2, Retries: 1, Community: "public"})
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				oids := sess.Series()
				round := l.await(t, sess.ID, 10*time.Second, func(p []monitor.Point) bool { return len(p) >= len(oids) })
				for _, p := range round[:len(oids)] {
					if p.Error != "" {
						t.Errorf("%s: %s answered %q", file, p.OID, p.Error)
					}
				}
				opened, err := l.localEngine().Storage().QueryEvents(events.Filter{Kinds: []string{events.KindThresholdOpened}, SessionID: sess.ID})
				if err != nil {
					t.Fatal(err)
				}
				if len(opened.Items) != 0 {
					t.Errorf("%s: a healthy %s raised %s", file, c.model, opened.Items[0].Summary)
				}
			}
		})
	}
}

// What a port uses of its speed is worked out from two readings of its counter,
// kept under the port's name and nothing else of what it took: neither the
// counters nor the speed are among what the session shows. A port whose speed
// is 0 says so rather than 0 %.
func TestThePortsOfASimulatedSwitchAreMeasured(t *testing.T) {
	l := newLiveApp(t)
	copyPresets(t, l.presets, "port-traffic.json")
	// At their own speed: ten times faster, the server on Fa0/1 goes past the
	// 100 Mbit/s of its port at its busiest.
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Name: "sw"})
	sess, err := l.PresetBind("port-traffic.json", d.Target(), "v2c", engine.MonitorConnection{TimeoutSec: 2, Retries: 1, Community: "public"})
	if err != nil {
		t.Fatal(err)
	}
	// A minute a round is more than a test waits for: the same session, faster.
	if err := l.MonitorStop(sess.ID); err != nil {
		t.Fatal(err)
	}
	id, err := l.host.MonitorCreate(engine.SessionDraft{Name: "fast", Calcs: sess.Calcs, Targets: sess.Targets, IntervalMs: 1000,
		SnmpVersion: "v2c", Thresholds: sess.Thresholds, Conn: engine.MonitorConnection{TimeoutSec: 2, Retries: 1, Community: "public"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	if sess.OID != "" || len(sess.Calcs) == 0 || sess.Preset == nil || sess.Preset.FormatVersion != 2 {
		t.Fatalf("bound as %+v", sess)
	}
	use := sess.Preset.Widgets[0]
	points := l.await(t, id, 10*time.Second, func(p []monitor.Point) bool { return len(p) >= len(sess.Calcs) })
	measured := 0
	for _, p := range points {
		if _, known := sess.Calc(p.OID); !known || p.SnmpType != calc.Type {
			t.Fatalf("stored %+v", p)
		}
		if !slices.Contains(use.OIDs, p.OID) || p.Value == nil {
			continue
		}
		if *p.Value < 0 || *p.Value > 100 {
			t.Errorf("%s uses %v %% of its speed", use.OIDLabels[p.OID], *p.Value)
		}
		if *p.Value > 0 {
			measured++
		}
	}
	if measured == 0 {
		t.Errorf("no port uses anything: %+v", points[:min(len(points), 5)])
	}
	if c := sess.Calcs[0]; !strings.HasSuffix(c.Name, " Inbound use") || c.Unit != "%" {
		t.Errorf("the first is called %+v", c)
	}
}

// The tour is offered with the simulator's Linux server, so every card of it has
// something to draw there, and a healthy server raises no alert.
func TestTheTourIsAnsweredByTheSimulatedLinuxServer(t *testing.T) {
	l := newLiveApp(t)
	copyPresets(t, l.presets, "widget-tour.json")
	d := simtest.Start(t, simulator.Device{Model: "linux-server", Name: "srv"})
	conn := engine.MonitorConnection{TimeoutSec: 2, Retries: 1, Community: "public"}
	sess, err := l.PresetBind("widget-tour.json", d.Target(), "v2c", conn)
	if err != nil {
		t.Fatal(err)
	}
	// The same session, faster: a rate needs two rounds.
	if err := l.MonitorStop(sess.ID); err != nil {
		t.Fatal(err)
	}
	id, err := l.host.MonitorCreate(engine.SessionDraft{Name: "fast", OIDs: sess.OIDs(), Calcs: sess.Calcs, Targets: sess.Targets, IntervalMs: 1000,
		SnmpVersion: "v2c", Thresholds: sess.Thresholds, Conn: conn})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	readings := sess.Series()
	points := l.await(t, id, 10*time.Second, func(p []monitor.Point) bool { return len(p) >= 2*len(readings) })
	has := map[string]bool{}
	for _, p := range points {
		if p.Error != "" {
			t.Errorf("%s answered %q", p.OID, p.Error)
		}
		has[p.OID] = has[p.OID] || p.Value != nil
	}
	for _, w := range sess.Preset.Widgets {
		// The journal answers one and nothing the other.
		if polled := w.Kind != preset.KindEvents && w.Kind != preset.KindText; polled != (len(w.OIDs) > 0) {
			t.Errorf("%q, a %s, polls %d OIDs", w.Title, w.Kind, len(w.OIDs))
		}
		for _, oid := range w.OIDs {
			if !has[oid] {
				t.Errorf("%q: %s has no value", w.Title, oid)
			}
		}
	}
	opened, err := l.localEngine().Storage().QueryEvents(events.Filter{Kinds: []string{events.KindThresholdOpened}, SessionID: id})
	if err != nil {
		t.Fatal(err)
	}
	if len(opened.Items) != 0 {
		t.Errorf("a healthy server raised %s", opened.Items[0].Summary)
	}
}

// A band crossed on a simulated device is journalled, routed and delivered: the
// processor load of the Linux model swings from 4 to 55 %, and the band allows 1.
func TestAThresholdOnASimulatedDeviceReachesAWebhook(t *testing.T) {
	l := newLiveApp(t)
	hook := l.route(t, notify.RouteMatch{Kinds: []string{events.KindThresholdOpened}})
	d := simtest.Start(t, simulator.Device{})

	const load = "1.3.6.1.2.1.25.3.3.1.2.196608"
	limit := 1.0
	id, err := l.MonitorCreateSession(load, []string{d.Target()}, 300, "v2c",
		map[string]*storage.Thresholds{load: {Max: &limit, AlertEnabled: true}},
		"CPU", engine.MonitorConnection{TimeoutSec: 2, Community: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.MonitorStart(id); err != nil {
		t.Fatal(err)
	}

	opened := l.awaitEvents(t, events.Filter{Kinds: []string{events.KindThresholdOpened}, SessionID: id}, 10*time.Second, some(1))
	if opened[0].OID != load {
		t.Errorf("the incident is about %q, not the processor load", opened[0].OID)
	}
	hook.await(t, 1, events.KindThresholdOpened, 10*time.Second)
}

// A device that stops answering is journalled as down, and as up again once it
// is back.
func TestASimulatedDeviceGoingDownAndComingBackIsJournalled(t *testing.T) {
	l := newLiveApp(t)
	d := simtest.Start(t, simulator.Device{})
	id, err := l.MonitorCreateSession(liveUptime, []string{d.Target()}, 300, "v2c", nil, "uptime",
		engine.MonitorConnection{TimeoutSec: 1, Community: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	l.await(t, id, 8*time.Second, func(p []monitor.Point) bool { return len(p) > 0 && p[len(p)-1].Error == "" })

	d.Stop()
	l.awaitEvents(t, events.Filter{Kinds: []string{events.KindReachabilityDown}, SessionID: id}, 15*time.Second, some(1))
	d.Restart()
	l.awaitEvents(t, events.Filter{Kinds: []string{events.KindReachabilityUp}, SessionID: id}, 15*time.Second, some(1))
}

// A switch's notification is sent on to another manager in SNMPv3, which the
// switch does not speak: it arrives there under the same identifier, with the
// same objects, and says which switch it is from.
func TestASimulatedSwitchsNotificationIsForwarded(t *testing.T) {
	const configChange = ".1.3.6.1.4.1.9.9.43.2.0.1"
	l, next := newLiveApp(t), newLiveApp(t)
	address := ownAddress(23)
	port, nextPort := l.listen(t, nil), next.listen(t, []snmp.V3Params{liveUser})

	sink, err := l.NotifySaveSink(notify.SinkConfig{Name: "NMS", Kind: notify.SinkTrap, Enabled: true,
		Trap: notify.TrapConfig{Host: "127.0.0.1", Port: nextPort, Version: "v3", User: liveUser.User,
			SecLevel: liveUser.SecLevel, AuthProto: liveUser.AuthProto, PrivProto: liveUser.PrivProto},
		Secret: notify.TrapSecret{AuthPass: liveUser.AuthPass, PrivPass: liveUser.PrivPass}.String()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.NotifySaveRoute(notify.Route{Name: "to the NMS", Enabled: true, SinkIDs: []string{sink.ID}}); err != nil {
		t.Fatal(err)
	}
	saved, err := l.SimulatorSaveDevice(simulator.Device{
		Name: "sw-forward", Model: "cisco-catalyst-24", Address: address, Port: simtest.FreePort(t, address),
		Versions: []string{"v2c"}, Community: "public",
		Traps: simulator.Traps{Destinations: []simulator.Destination{
			{Host: "127.0.0.1", Port: port, Version: "v2c", Community: "traps"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SimulatorStartDevice(saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SimulatorSendTrap(saved.ID, "ciscoConfigManEvent"); err != nil {
		t.Fatal(err)
	}

	traps := events.Filter{Categories: []string{events.CategoryTrap}}
	sent := l.awaitEvents(t, traps, 10*time.Second, some(1))[0]
	got := next.awaitEvents(t, traps, 10*time.Second, some(1))[0]
	if got.OID != configChange || got.Params["version"] != "3" {
		t.Errorf("it arrived as %s in version %s", got.OID, got.Params["version"])
	}
	before, err := l.EventsPayload(sent.ID)
	if err != nil {
		t.Fatal(err)
	}
	after, err := next.EventsPayload(got.ID)
	if err != nil {
		t.Fatal(err)
	}
	type varbind struct {
		OID   string `json:"oid"`
		Value any    `json:"value"`
	}
	read := func(payload string) map[string]any {
		var vars []varbind
		if err := json.Unmarshal([]byte(payload), &vars); err != nil || len(vars) == 0 {
			t.Fatalf("%v in %s", err, payload)
		}
		m := map[string]any{}
		for _, v := range vars {
			m[v.OID] = v.Value
		}
		return m
	}
	was, is := read(before), read(after)
	for oid, v := range was {
		if !reflect.DeepEqual(is[oid], v) {
			t.Errorf("%s left as %v and arrived as %v", oid, v, is[oid])
		}
	}
	if from := is[".1.3.6.1.6.3.18.1.3.0"]; from != address {
		t.Errorf("it says it is from %v, want %s", from, address)
	}
}

// A simulated switch's notifications, in every version, reach the journal as
// coming from the switch, and a route on the switch's address delivers them.
// It sends coldStart when it starts, and ciscoConfigManEvent on request —
// SNMPv1, v2c, a v3 trap as the switch's own engine, and a v3 INFORM to the
// engine ID the listener stands for, acknowledged. Each is one notification
// whatever its version: the SNMPv1 trap, which carries no snmpTrapOID, is
// journalled under the one RFC 3584 3.1 gives it, so one rule on the OID
// routes all four.
func TestASimulatedSwitchsNotificationsAreJournalledAndRouted(t *testing.T) {
	const (
		coldStart    = ".1.3.6.1.6.3.1.1.5.1"
		configChange = ".1.3.6.1.4.1.9.9.43.2.0.1"
	)
	l := newLiveApp(t)
	address := ownAddress(21)
	hook := l.route(t, notify.RouteMatch{Categories: []string{events.CategoryTrap}, Sources: []string{address + "/32"}})
	byOID := l.route(t, notify.RouteMatch{Categories: []string{events.CategoryTrap}, OIDPrefix: configChange})
	port := l.listen(t, []snmp.V3Params{liveUser})

	to := func(version string, inform bool) simulator.Destination {
		dest := simulator.Destination{Host: "127.0.0.1", Port: port, Version: version, Inform: inform}
		if version == "v3" {
			dest.User = "ops"
			if inform {
				dest.EngineID = l.TrapListenerEngineID()
			}
		} else {
			dest.Community = "traps"
		}
		return dest
	}
	saved, err := l.SimulatorSaveDevice(simulator.Device{
		Name: "sw-traps", Model: "cisco-catalyst-24", Address: address, Port: simtest.FreePort(t, address),
		Versions: []string{"v2c", "v3"}, Community: "public", Users: []simulator.User{liveSimUser},
		Traps: simulator.Traps{OnStart: true, Destinations: []simulator.Destination{
			to("v1", false), to("v2c", false), to("v3", false), to("v3", true),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SimulatorStartDevice(saved.ID); err != nil {
		t.Fatal(err)
	}

	fromSwitch := events.Filter{Categories: []string{events.CategoryTrap}, Source: address}
	l.awaitEvents(t, fromSwitch, 10*time.Second, func(e []events.Event) bool { return countOID(e, coldStart) >= 4 })

	deliveries, err := l.SimulatorSendTrap(saved.ID, "ciscoConfigManEvent")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range deliveries {
		if d.Error != "" || d.Inform != d.Acknowledged {
			t.Errorf("%s: %+v", d.Destination, d)
		}
	}

	got := l.awaitEvents(t, fromSwitch, 10*time.Second, func(e []events.Event) bool {
		return countOID(e, configChange) >= 4
	})
	informs, v1 := 0, 0
	for _, e := range got {
		if e.Source != address {
			t.Errorf("journalled as coming from %q, not from the switch's %s", e.Source, address)
		}
		if e.Kind == events.KindTrapInform && e.OID == configChange {
			informs++
		}
		if e.Params["version"] == "1" && e.OID == configChange {
			v1++
		}
	}
	if informs != 1 {
		t.Errorf("%d INFORM(s) journalled for the configuration change, want 1", informs)
	}
	if v1 != 1 {
		t.Errorf("%d SNMPv1 configuration change(s) journalled under %s, want 1", v1, configChange)
	}
	// Nothing under the bare enterprise, which is what an SNMPv1 trap used to
	// be journalled under.
	if n := countOID(got, ".1.3.6.1.4.1.9.9.43.2") - countOID(got, configChange); n != 0 {
		t.Errorf("%d notification(s) journalled under the enterprise, not the trap OID", n)
	}
	hook.await(t, 8, address, 10*time.Second)

	// The rule on the OID, written once, routed every version.
	versions := byOID.versions(t, 4, 10*time.Second)
	for _, v := range []string{"1", "2c", "3"} {
		if versions[v] == 0 {
			t.Errorf("the rule on %s routed no SNMP version %s notification: %v", configChange, v, versions)
		}
	}
}

// versions waits for n bodies, and counts them by the SNMP version of the
// notification each delivered.
func (h *hookServer) versions(t *testing.T, n int, within time.Duration) map[string]int {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		h.mu.Lock()
		bodies := append([]string(nil), h.bodies...)
		h.mu.Unlock()
		if len(bodies) >= n || time.Now().After(deadline) {
			out := map[string]int{}
			for _, b := range bodies {
				var body struct {
					Event events.Event `json:"event"`
				}
				if err := json.Unmarshal([]byte(b), &body); err != nil {
					t.Fatalf("a webhook body is not the envelope: %v\n%s", err, b)
				}
				v, _ := body.Event.Params["version"].(string)
				out[v]++
			}
			if len(bodies) < n {
				t.Fatalf("%d of %d webhook bodies in %v: %v", len(bodies), n, within, out)
			}
			return out
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func countOID(e []events.Event, prefix string) int {
	n := 0
	for _, x := range e {
		if strings.HasPrefix(x.OID, prefix) {
			n++
		}
	}
	return n
}

// A request the device refuses — SnmpLens asking with the wrong community — comes
// back as the device's authenticationFailure, journalled.
func TestARefusedRequestComesBackAsAuthenticationFailure(t *testing.T) {
	l := newLiveApp(t)
	port := l.listen(t, nil)
	d := simtest.Start(t, simulator.Device{Traps: simulator.Traps{OnAuthFailure: true,
		Destinations: []simulator.Destination{{ID: "nms", Host: "127.0.0.1", Port: port, Version: "v2c", Community: "public"}}}})

	res := l.snmpClient.Get([]string{d.Target()}, liveUptime, "not-the-community", "v2c", 0, 1, 0, snmp.V3Params{})
	if len(res) != 1 || res[0].Error == "" {
		t.Fatalf("a wrong community was answered: %+v", res)
	}
	l.awaitEvents(t, events.Filter{Categories: []string{events.CategoryTrap}, OID: ".1.3.6.1.6.3.1.1.5.5"},
		10*time.Second, some(1))
}

// A device that refuses the identifiers is a failed test, and a session polling
// with them is down. A user held to authPriv and asked at authNoPriv is answered
// authorizationError, and the NULLs that answer carries used to be read as
// values: "Test connection" said the identifiers worked, and the session charted
// zeros from a device refusing every round, up all the while.
func TestARefusingDeviceFailsTheTestAndIsDown(t *testing.T) {
	l := newLiveApp(t)
	d := simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: []simulator.User{liveSimUser}})
	below := liveUser
	below.SecLevel, below.PrivProto, below.PrivPass = "AuthNoPriv", "", ""

	res := l.TestConnection(snmp.TestRequest{Target: d.Target(), Version: "v3", Timeout: 2, V3: below})
	if !strings.Contains(res.Error, "authorizationError") || res.Result != nil {
		t.Errorf("a test below the user's level: %+v", res)
	}
	if res := l.TestConnection(snmp.TestRequest{Target: d.Target(), Version: "v3", Timeout: 2, V3: liveUser}); res.Error != "" {
		t.Errorf("a test at the user's level: %s", res.Error)
	}

	id, err := l.MonitorCreateSession(liveUptime, []string{d.Target()}, 300, "v3", nil, "refused",
		engine.MonitorConnection{TimeoutSec: 1, V3: below})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	points := l.await(t, id, 8*time.Second, func(p []monitor.Point) bool { return len(p) > 0 })
	if p := points[0]; p.Value != nil || !strings.Contains(p.Error, "authorizationError") {
		t.Errorf("a refused poll was kept as %+v", p)
	}
	l.awaitEvents(t, events.Filter{Kinds: []string{events.KindReachabilityDown}, SessionID: id}, 10*time.Second, some(1))
}

// An SNMPv3 session keeps polling a device that restarts: the device comes back
// one boot later with its clock started over, says so with coldStart, and the
// session's next readings are the new uptime rather than failures.
func TestAV3SessionOutlivesTheDevicesRestart(t *testing.T) {
	l := newLiveApp(t)
	port := l.listen(t, nil)
	d := simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: []simulator.User{liveSimUser},
		Traps: simulator.Traps{OnStart: true, Destinations: []simulator.Destination{
			{ID: "nms", Host: "127.0.0.1", Port: port, Version: "v2c", Community: "public"}}}})

	id, err := l.MonitorCreateSession(liveUptime, []string{d.Target()}, 300, "v3", nil, "v3 uptime",
		engine.MonitorConnection{TimeoutSec: 1, Retries: 1, V3: liveUser})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	up := func(p []monitor.Point, atLeast float64) bool {
		n := len(p)
		return n > 0 && p[n-1].Error == "" && p[n-1].Value != nil && *p[n-1].Value >= atLeast
	}
	before := l.await(t, id, 8*time.Second, func(p []monitor.Point) bool { return up(p, 100) })
	last := *before[len(before)-1].Value

	d.Restart()
	after := l.await(t, id, 10*time.Second, func(p []monitor.Point) bool {
		return len(p) > len(before) && up(p, 0) && *p[len(p)-1].Value < last
	})
	if n := len(after); after[n-1].Error != "" {
		t.Errorf("the session's last reading failed: %s", after[n-1].Error)
	}
	l.awaitEvents(t, events.Filter{Categories: []string{events.CategoryTrap}, OID: ".1.3.6.1.6.3.1.1.5.1"},
		10*time.Second, some(2))
}
