package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// TestMain keeps the tests out of the configuration of whoever runs them.
func TestMain(m *testing.M) {
	sayVersion, keepsOther = 100*time.Millisecond, 2*time.Second
	dir, err := os.MkdirTemp("", "snmplens-tests")
	if err != nil {
		log.Fatal(err)
	}
	for _, name := range []string{"XDG_CONFIG_HOME", "APPDATA"} {
		if err := os.Setenv(name, dir); err != nil {
			log.Fatal(err)
		}
	}
	checkEvery = 50 * time.Millisecond
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

const password = "correct horse battery"

// served is a server that runs for a test.
type served struct {
	*Server
	t     *testing.T
	place Place
	// book is the accounts as the command line opens them, beside the server, in a
	// database of its own.
	book   *accounts.Book
	beside *database.DB
	life   *app.Lifecycle
	// stop is Stop, which is done once.
	stop func()
	// computer is the key of the one everybody comes from.
	computer string
}

// options is what a test changes in how its servers start: one that runs beside no other.
var options = func(*Options) {}

var files = app.Options{MIBs: os.DirFS("../.."), Presets: os.DirFS("../..")}

// serve runs a server these people have an account of, all with the same password.
func serve(t *testing.T, people map[string]accounts.Rights) *served {
	t.Helper()
	return serveIn(t, Place{Dir: t.TempDir(), Database: dbtest.Address(t)}, people)
}

// serveIn is serve in a place there may be something in already.
func serveIn(t *testing.T, p Place, people map[string]accounts.Rights) *served {
	t.Helper()
	p.Version = "v2.0.0"
	r := &served{t: t, place: p, computer: newComputer(t)}
	db, err := r.place.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r.beside = db
	t.Cleanup(func() { db.Close() })
	if r.book, err = accounts.Open(db); err != nil {
		t.Fatal(err)
	}
	for name, may := range people {
		if err := r.book.Add(name, password, may); err != nil {
			t.Fatal(err)
		}
	}
	r.open("127.0.0.1:0")
	return r
}

func newComputer(t *testing.T) string {
	t.Helper()
	key, err := team.NewComputer()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func (r *served) open(at string) {
	r.t.Helper()
	o := Options{Place: r.place, Listen: at, App: files,
		Started: func(_ *app.App, l *app.Lifecycle) { r.life = l }}
	options(&o)
	s, err := Start(o)
	if err != nil {
		r.t.Fatal(err)
	}
	r.Server, r.stop = s, sync.OnceFunc(s.Stop)
	r.t.Cleanup(r.stop)
}

// targets makes these the server's, asked with a community of which the first is the
// default one's.
func (r *served) targets(community, lines string) {
	r.t.Helper()
	was, err := r.life.SnmpIdentifiers()
	if err != nil {
		r.t.Fatal(err)
	}
	is := was
	is.Community = community
	if _, err := r.life.SaveSnmpIdentifiers(was, is); err != nil {
		r.t.Fatal(err)
	}
	if err := r.life.SetSnmpVersion("v2c"); err != nil {
		r.t.Fatal(err)
	}
	if err := r.life.ChangeTargets(func(b *app.TargetBook) error {
		b.List = nil
		for l := range strings.Lines(lines) {
			address, label, _ := strings.Cut(strings.TrimSpace(l), " # ")
			b.List = append(b.List, app.Target{Address: address, Label: label, Enabled: true})
		}
		return nil
	}); err != nil {
		r.t.Fatal(err)
	}
}

// at is how a person comes to it.
func (r *served) at(name string) team.Server {
	return team.Server{Address: r.Addr().String(), Trust: r.shown.kept.Certificate[0], User: name, Password: password, From: "a test", Computer: r.computer}
}

// changed are what a window sends of a form that was one thing and is another.
func changed[T any](t *testing.T, was, is T) []team.Edit {
	t.Helper()
	changes, err := team.Changes(was, is)
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

// caller is somebody who calls the server without a window.
type caller struct {
	*remote.Client
	team.Welcome
	t *testing.T

	mu    sync.Mutex
	heard []string
}

func (r *served) come(name string) *caller {
	r.t.Helper()
	return r.comeAs(r.at(name))
}

func (r *served) comeAs(who team.Server) *caller {
	r.t.Helper()
	c := &caller{t: r.t}
	var err error
	c.Client, c.Welcome, err = who.Come(r.t.Context(), "v2.0.0", func(event string, data []json.RawMessage) {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, d := range data {
			event += " " + string(d)
		}
		c.heard = append(c.heard, event)
	}, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(c.Close)
	return c
}

func (c *caller) ask(method string, params []any, out ...any) error {
	c.t.Helper()
	return c.Call(c.t.Context(), func(json.RawMessage) {}, method, params, out...)
}

func (c *caller) hears(what string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.ContainsFunc(c.heard, func(s string) bool { return strings.Contains(s, what) })
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}

// Who comes in, and who does not.
func TestComingIn(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: reader}, "carol": {Role: admin}})
	refused := func(what string, s team.Server, want error) {
		t.Helper()
		c, _, err := s.Come(t.Context(), "v2.0.0", nil, nil)
		if err == nil {
			c.Close()
		}
		if !errors.Is(err, want) {
			t.Errorf("%s: %v", what, err)
		}
	}
	wrong := r.at("alice")
	wrong.Password = "correct horse batterie"
	refused("a wrong password", wrong, team.Refused)
	nobody := r.at("dave")
	refused("a name nobody has", nobody, team.Refused)
	if err := r.book.SetRights("bob", accounts.Rights{Role: reader, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	refused("an account switched off", r.at("bob"), team.Disabled)

	alice := r.come("alice")
	if alice.Role != operator || alice.ID == "" || alice.Token == "" || alice.Until.IsZero() {
		t.Errorf("alice is told %+v", alice.Welcome)
	}
	if !slices.Contains(alice.Shares, "settings") || !slices.Contains(alice.Shares, "snmplens_native_plans") || !slices.Contains(alice.Shares, "snmplens_native_cables") {
		t.Errorf("the documents the server keeps: %v", alice.Shares)
	}
	by := r.at("alice")
	by.User, by.Password, by.Token = "", "", alice.Token
	c, w, err := by.Come(t.Context(), "v2.0.0", nil, nil)
	if err != nil || w.Name != "alice" || w.Token != "" || w.ID != alice.ID {
		t.Fatalf("by the token: %+v, %v", w, err)
	}
	c.Close()

	// Signed out, the token is worth nothing, and this connection ends.
	if err := alice.ask("SignOut", nil); err != nil {
		t.Fatal(err)
	}
	refused("a token given back", by, team.SignedOut)
	select {
	case <-alice.Done():
	case <-time.After(30 * time.Second):
		t.Error("whoever signed out stays")
	}

	// What is guessed is heard less and less.
	guess := r.at("carol")
	guess.Password = "correct horse"
	var last error
	for range addressTries + 1 {
		c, _, err := guess.Come(t.Context(), "v2.0.0", nil, nil)
		if last = err; err == nil {
			c.Close()
		}
	}
	if !errors.Is(last, team.TooMany) {
		t.Errorf("the last guess: %v", last)
	}
	list := written(t, r.record, func(d Done) bool { return d.Error != "" })
	if len(list) < 5 || !slices.ContainsFunc(list, func(d Done) bool { return d.Who == "dave" && d.From == "127.0.0.1" }) {
		t.Errorf("what is written of them: %+v", list)
	}
	for _, d := range list {
		if strings.Contains(d.Who+d.About+d.Error, "horse") {
			t.Errorf("a password is written down: %+v", d)
		}
	}
}

// A window of another version is told which this server runs, once it is known who is
// there, and nothing else but where its update is (updates_test.go).
func TestAWindowOfAnotherVersion(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}})
	conn, err := net.Dial("tcp", r.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	g, err := r.enter(json.RawMessage(`{"team":0,"user":"alice","password":"`+password+`","of":"another year"}`), "here", nil)
	if err != nil {
		t.Fatal(err)
	}
	if w := g.Greeting.(team.Welcome); w.Team != team.Number || w.ID != "" || w.Name != "" || w.Token != "" {
		t.Errorf("they are told %+v", w)
	}
	if _, ok := g.Hears("event:new", []any{events.Event{}}); ok {
		t.Error("they hear what happens")
	}
	left := make(chan struct{})
	g.Came(func() { close(left) })
	select {
	case <-left:
	case <-time.After(30 * time.Second):
		t.Error("they stay, whatever becomes of their account")
	}
	if _, err := r.enter(json.RawMessage(`{"team":0,"user":"alice","password":"another"}`), "here", nil); !errors.Is(err, team.Refused) {
		t.Errorf("whoever does not say who they are: %v", err)
	}
}

// What an administrator takes away is taken away at once, by a window or by the
// command line, and what they give is there when the window comes back.
func TestRightsAreThoseOfNow(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "carol": {Role: admin}})
	alice, carol := r.come("alice"), r.come("carol")
	if err := alice.ask("EventsClear", nil); !errors.Is(err, team.NotYours) {
		t.Errorf("an operator empties the journal: %v", err)
	}
	if err := alice.ask("Journal", []any{events.Event{}}); !errors.Is(err, team.NotHere) {
		t.Errorf("a window writes in the journal: %v", err)
	}
	if err := carol.ask("AccountSetRights", []any{"alice", changed(t, accounts.Rights{Role: operator}, accounts.Rights{Role: admin})}); err != nil {
		t.Fatal(err)
	}
	gone := func(c *caller, what string) {
		t.Helper()
		select {
		case <-c.Done():
		case <-time.After(30 * time.Second):
			t.Errorf("%s: they stay", what)
		}
	}
	gone(alice, "another role")
	by := r.at("alice")
	by.Password, by.Token = "", alice.Token
	c, w, err := by.Come(t.Context(), "v2.0.0", nil, nil)
	if err != nil || w.Role != admin {
		t.Fatalf("back with the token: %+v, %v", w, err)
	}
	// The command line, which is another process.
	if err := r.book.Remove("alice"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.Done():
	case <-time.After(30 * time.Second):
		t.Error("somebody without an account stays")
	}
	if _, _, err := by.Come(t.Context(), "v2.0.0", nil, nil); !errors.Is(err, team.SignedOut) {
		t.Errorf("and comes back: %v", err)
	}

	// A password that is changed signs its owner out everywhere but here.
	other := r.come("carol")
	var again team.Welcome
	if err := carol.ask("OwnPassword", []any{"not hers", "another horse battery"}, &again); !errors.Is(err, team.Refused) {
		t.Errorf("without the one she had: %v", err)
	}
	if err := carol.ask("OwnPassword", []any{password, "short"}, &again); err == nil {
		t.Error("a password of five letters")
	}
	if err := carol.ask("OwnPassword", []any{password, "another horse battery"}, &again); err != nil || again.Token == "" {
		t.Fatalf("%+v, %v", again, err)
	}
	gone(other, "a password that was changed")
	time.Sleep(3 * checkEvery)
	var list []accounts.Account
	if err := carol.ask("Accounts", nil, &list); err != nil || len(list) != 1 {
		t.Errorf("carol is out as well: %v, %v", list, err)
	}
	by = r.at("carol")
	by.Password, by.Token = "", again.Token
	if c, _, err := by.Come(t.Context(), "v2.0.0", nil, nil); err != nil {
		t.Errorf("by what she was given: %v", err)
	} else {
		c.Close()
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), `"hash":"`) || strings.Contains(string(raw), `"salt":"`) {
		t.Errorf("what proves who people are leaves the server: %s", raw)
	}
}

// thief is an address of somebody's own, which counts the messages that carry the community
// and not all that arrives: a port may still be asked by whoever had a device there before.
type thief struct {
	address string
	given   atomic.Int32
}

func listenFor(t *testing.T, secret string) *thief {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	th := &thief{address: c.LocalAddr().String()}
	go func() {
		for b := make([]byte, 65536); ; {
			n, _, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			if bytes.Contains(b[:n], []byte(secret)) {
				th.given.Add(1)
			}
		}
	}()
	return th
}

// Nobody has the server ask an address of their own, which would be given the
// community: not by naming it, nor by a session, nor by making it a target.
func TestTheServerAsksItsTargetsAlone(t *testing.T) {
	t.Parallel()
	const secret = "not-for-anybody"
	dev, thief := simtest.Start(t, simulator.Device{Community: secret}), listenFor(t, secret)
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Writes: true}, "bob": {Role: reader}, "carol": {Role: admin}})
	r.targets(secret, dev.Target())
	const name = "1.3.6.1.2.1.1.5.0"
	mine := thief.address
	for _, who := range []string{"alice", "bob", "carol"} {
		c := r.come(who)
		var got team.DeviceValues
		if err := c.ask("DeviceMany", []any{team.DeviceQuestion{Target: dev.Target()}, []string{name}}, &got); err != nil || got.Results[name] == nil {
			t.Errorf("%s asks a target: %+v, %v", who, got, err)
		}
		for method, params := range map[string][]any{
			"DeviceMany": {team.DeviceQuestion{Target: mine}, []string{name}}, "DeviceRows": {team.DeviceQuestion{Target: mine}, []string{name}, "", 10},
			"DevicePage": {team.DeviceQuestion{Target: mine, OID: "1.3"}, "", 10}, "DeviceNext": {team.DeviceQuestion{Target: mine}, []string{name}},
			"DeviceRecord": {team.DeviceQuestion{Target: mine}, []string{"1.3"}}, "DeviceAsk": {team.DeviceQuestion{Target: mine, OID: name}, team.DeviceOp{Kind: team.Get}},
		} {
			if err := c.ask(method, params); !errors.Is(err, team.NotListed) {
				t.Errorf("%s by %s: %v", method, who, err)
			}
		}
	}
	alice := r.come("alice")
	if err := alice.ask("DeviceSet", []any{team.DeviceQuestion{Target: mine}, team.DeviceWrite{Vars: []snmp.SetVar{{Oid: name, Type: "string", Value: "x"}}}}); !errors.Is(err, team.NotListed) {
		t.Errorf("DeviceSet: %v", err)
	}
	draft := engine.SessionDraft{Name: "x", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{mine}, IntervalMs: 1000}
	if err := alice.ask("MonitorCreate", []any{draft}); !errors.Is(err, team.NotListed) {
		t.Errorf("a session: %v", err)
	}
	draft.Targets = []string{dev.Target(), mine}
	if err := alice.ask("MonitorCreatePresetSession", []any{draft}); !errors.Is(err, team.NotListed) {
		t.Errorf("a dashboard: %v", err)
	}
	var round app.MapReading
	if err := alice.ask("TeamMap", []any{app.MapRound{Devices: []string{mine, dev.Target()}, Links: true, Hops: app.EveryHop}}, &round); err != nil || round.Answers[mine] != team.NotListed.Text || round.Answers[dev.Target()] != "" {
		t.Errorf("a map: %+v, %v", round, err)
	}
	line := func(e string) []team.Step { return []team.Step{{Field: "targets"}, {Element: e}} }
	for what, e := range map[string]team.Edit{
		"added":            {Path: line(mine), Value: json.RawMessage(`"` + mine + `"`)},
		"disguised":        {Path: line(dev.Target()), Value: json.RawMessage(`"` + mine + `"`)},
		"removed":          {Path: line(dev.Target())},
		"its port":         {Path: []team.Step{{Field: "targetOverrides"}, {Field: dev.Target()}}, Value: json.RawMessage(`{"port":5}`)},
		"the port":         {Path: []team.Step{{Field: "port"}}, Value: json.RawMessage(`5`)},
		"the community":    {Path: []team.Step{{Field: "community"}}, Value: json.RawMessage(`"public"`)},
		"the server's own": {Path: []team.Step{{Field: "server"}}, Value: json.RawMessage(`{"follow":true}`)},
		"all of it":        {Value: json.RawMessage(`{"targets":"` + mine + `"}`)},
	} {
		if err := alice.ask("TeamChange", []any{"settings", []team.Edit{e}}); err == nil {
			t.Errorf("%s: taken from an operator", what)
		}
	}
	if got := r.life.Targets().List; len(got) != 1 || got[0].Address != dev.Target() {
		t.Errorf("the targets are now %v", got)
	}
	if n := thief.given.Load(); n != 0 {
		t.Errorf("the thief was given the community %d times", n)
	}
}

// Nobody has the server read months of a session into its memory, nor leaves in the
// history what everybody would be sent whole each time they open it.
func TestWhatIsAskedAtOnceIsBounded(t *testing.T) {
	t.Parallel()
	dev := simtest.Start(t, simulator.Device{})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}})
	r.targets("public", dev.Target())
	alice := r.come("alice")
	const uptime = "1.3.6.1.2.1.1.3.0"
	var id string
	if err := alice.ask("MonitorCreate", []any{engine.SessionDraft{Name: "x", OIDs: []string{uptime}, Targets: []string{dev.Target()}, IntervalMs: 1000}}, &id); err != nil {
		t.Fatal(err)
	}
	now, oids := time.Now().UTC(), []string{uptime}
	ago := func(d time.Duration) string { return now.Add(-d).Format("2006-01-02T15:04:05.000Z") }
	const day = 24 * time.Hour
	for what, q := range map[string]struct {
		method string
		params []any
		taken  bool
	}{
		"two hours, one by one":  {"MonitorLoadHistoricalData", []any{id, ago(2 * time.Hour), ago(0)}, true},
		"a day, one by one":      {"MonitorLoadHistoricalData", []any{id, ago(day), ago(0)}, false},
		"all there is":           {"MonitorLoadHistoricalData", []any{id, "", ""}, false},
		"a month by the hour":    {"MonitorLoadBuckets", []any{id, ago(30 * day), ago(0), 3600}, true},
		"a month by the second":  {"MonitorLoadBuckets", []any{id, ago(30 * day), ago(0), 1}, false},
		"a month in no steps":    {"MonitorLoadSeries", []any{id, oids, ago(30 * day), ago(0), 0}, false},
		"a day of states":        {"MonitorLoadStates", []any{id, oids, ago(day), ago(0), 300, true}, true},
		"centuries of states":    {"MonitorLoadStates", []any{id, oids, "0001-01-01T00:00:00Z", ago(0), 1 << 40, true}, false},
		"a session, all of it":   {"MonitorLoadSessionData", []any{id, 0}, false},
		"the history, all of it": {"LoadHistory", nil, false},
	} {
		if err := alice.ask(q.method, q.params); (err == nil) != q.taken {
			t.Errorf("%s: %v", what, err)
		}
	}

	long := strings.Repeat("x", 100<<10)
	if err := alice.ask("SaveHistoryEntry", []any{map[string]any{"id": "1", "operation": "GET", "results": []any{long, "y"}}}); err != nil {
		t.Fatal(err)
	}
	if err := alice.ask("SaveHistoryEntry", []any{map[string]any{"id": "2", "operation": long}}); err == nil {
		t.Error("an entry that is long but for its results is kept")
	}
	var list []map[string]any
	if err := alice.ask("RecentHistory", []any{-1}, &list); err != nil || len(list) != 1 || list[0]["results"] != nil || list[0]["totalResults"] != 2.0 {
		t.Errorf("%d entries, %v", len(list), err)
	}
	var whole map[string]any
	if err := alice.ask("HistoryEntry", []any{"alice/1"}, &whole); err != nil || len(whole["results"].([]any)) != 2 {
		t.Errorf("the entry, whole: %v", err)
	}
}

// --- A window, whole ---

type window struct {
	*app.App
	*app.Lifecycle
	dir string
	end func()
}

func open(t *testing.T, dir string, say func(string, ...any)) *window {
	t.Helper()
	o := files
	o.DataDir, o.Window = dir, "native"
	w := &window{dir: dir}
	w.App, w.Lifecycle = app.New(o)
	w.end = sync.OnceFunc(w.Stop)
	w.Start(t.Context(), app.NoDesktop{Say: say})
	return w
}

// window is one of name's that works on the server.
func (r *served) window(name string, say func(string, ...any)) *window {
	r.t.Helper()
	dir := r.t.TempDir()
	alone := open(r.t, dir, nil)
	login := app.ServerLogin{Address: r.Addr().String(), User: name, Password: password, Trust: r.shown.kept.Certificate[0]}
	err := alone.JoinServer(r.t.Context(), login, nil)
	if ask := team.AskOf(err); ask != nil {
		login.Password, login.Answer = "", team.Answer{Ticket: ask.Ticket, New: chosen}
		err = alone.JoinServer(r.t.Context(), login, nil)
	}
	alone.Stop()
	if err != nil {
		r.t.Fatal(err)
	}
	w := open(r.t, dir, say)
	r.t.Cleanup(w.end)
	eventually(r.t, name+"'s window is connected", func() bool { return w.Team().Connected })
	return w
}

// Two windows of one server: each sees what the other changes, a device is asked with
// identifiers neither is given, and a role goes no further than it goes.
func TestTwoWindowsOfAServer(t *testing.T) {
	t.Parallel()
	const secret, write = "not-for-the-window", "nor-this-one"
	dev := simtest.Start(t, simulator.Device{Community: secret, WriteCommunity: write, Location: "Paris / rack 4"})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: reader}})
	r.targets(secret, dev.Target()+" # a server")
	refused := make(chan string, 10)
	alice := r.window("alice", nil)
	bob := r.window("bob", func(event string, data ...any) {
		if event == "team:refused" {
			refused <- data[1].(string)
		}
	})

	for who, w := range map[string]*window{"alice": alice, "bob": bob} {
		if c := w.CheckTarget(context.Background(), dev.Target()); c.Error != "" || c.Location != "Paris / rack 4" {
			t.Errorf("%s asks the device: %+v", who, c)
		}
		ran, err := w.RunOperation(app.Operation{Kind: app.OpWalk, OID: "1.3.6.1.2.1.2.2"}, nil)
		if err != nil || len(ran.Results) != 1 || ran.Results[0].Error != "" || ran.Total < 40 {
			t.Errorf("%s walks: %v %+v", who, err, ran)
		}
		// What is kept of it goes by the name the window was given.
		if e, err := w.HistoryEntry(ran.Entry); err != nil || e == nil {
			t.Errorf("%s does not find what was kept of it, %q: %v", who, ran.Entry, err)
		}
		if err := w.DeleteHistoryEntry(ran.Entry); err != nil {
			t.Errorf("%s does not take it out: %v", who, err)
		}
		if e, _ := w.HistoryEntry(ran.Entry); e != nil {
			t.Errorf("%s took it out, and it is still there", who)
		}
		docs, err := w.StateLoad()
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := json.Marshal(docs); strings.Contains(string(raw), secret) || strings.Contains(string(raw), "enc:") {
			t.Errorf("a credential comes to %s's window: %s", who, raw)
		}
	}

	name := func(w *window) string { return w.Targets().List[0].Label }
	if err := alice.ChangeTargets(func(b *app.TargetBook) error { b.List[0].Label = "core"; return nil }); err != nil {
		t.Fatal(err)
	}
	if name(alice) != "core" {
		t.Error("alice waits for the server to see what she wrote")
	}
	eventually(t, "bob sees the name alice gave", func() bool { return name(bob) == "core" })
	if err := bob.ChangeTargets(func(b *app.TargetBook) error { b.List[0].Label = "mine"; return nil }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bob's name is taken back", func() bool { return name(bob) == "core" })
	if why := <-refused; why != team.NotYours.Text {
		t.Errorf("bob is told %q", why)
	}
	if got := r.life.Targets().List[0].Label; got != "core" {
		t.Errorf("the server has %q", got)
	}
	// Switching a target off is one's own: it says where one's operations go.
	if err := bob.ChangeTargets(func(b *app.TargetBook) error { b.List[0].Enabled = false; return nil }); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if !alice.Targets().List[0].Enabled || !r.life.Targets().List[0].Enabled || bob.Targets().List[0].Enabled {
		t.Error("a target bob switched off is off for the others, or is not for him")
	}
	if ids, err := r.life.SnmpIdentifiers(); err != nil || ids.Community != secret {
		t.Errorf("the server's community after what windows changed: %q, %v", ids.Community, err)
	}

	// A session alice makes is polled by the server; bob reads it, and does not end it.
	made, err := alice.StartPolling(app.PollForm{Name: "uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{dev.Target()}, IntervalMs: 1000})
	if err != nil || len(made.IDs) != 1 || len(made.NotStarted) != 0 {
		t.Fatalf("%+v, %v", made, err)
	}
	session := made.IDs[0]
	if err := alice.MonitorDeleteSession(session); err != nil {
		t.Errorf("she does not delete what she has just made: %v", err)
	}
	if made, err = r.life.StartPolling(app.PollForm{Name: "uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{dev.Target()}, IntervalMs: 1000}); err != nil || len(made.IDs) != 1 {
		t.Fatalf("%+v, %v", made, err)
	}
	session = made.IDs[0]
	eventually(t, "bob reads the session", func() (read bool) {
		err := bob.Readings(t.Context(), 10, []string{session}, func(c team.SessionCurves) {
			read = c.ID == session && len(c.Curves) > 0 && len(c.Curves[0].Value) > 0 && c.Curves[0].Value[0] != nil
		})
		return err == nil && read
	})
	if err := bob.MonitorStop(session); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader stops a session: %v", err)
	}
	if err := alice.MonitorDeleteSession(session); !errors.Is(err, team.NotYours) {
		t.Errorf("an operator deletes a session: %v", err)
	}
	if err := alice.MonitorStop(session); err != nil {
		t.Error(err)
	}
	list := written(t, r.record, func(d Done) bool { return d.What == "session.stop" })
	if len(list) != 2 || list[0].Who != "alice" || list[0].About != "uptime" || list[0].Error != "" || list[1].Who != "bob" || list[1].Error == "" {
		t.Errorf("what is written of it: %+v", list)
	}
}

// What is typed in a window is written by the server as what it means: the server has no MIB,
// so the window says which octets, those that are no text among them.
func TestAServerWritesWhatAWindowMeans(t *testing.T) {
	// Not in parallel: the loaded MIBs are the process's, and each window that opens loads its own.
	dev := simtest.Start(t, simulator.Device{Community: "public", WriteCommunity: "private"})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Writes: true}})
	r.targets("private", dev.Target())
	alice := r.window("alice", nil)
	alice.LoadMibs()
	const contact, date, card = "1.3.6.1.2.1.1.4.0", "1.3.6.1.2.1.25.1.2.0", "1.3.6.1.2.1.4.22.1.2.3.10.0.0.254"
	for _, c := range []struct{ oid, typed, want string }{
		{date, "2027-01-01 09:05:03 +01:00", "\x07\xeb\x01\x01\x09\x05\x03\x00+\x01\x00"}, // hrSystemDate
		{card, "00:11:22:33:44:55", "\x00\x11\x22\x33\x44\x55"},                           // ipNetToMediaPhysAddress
		{card, "00:11:22:33:44:f5", "\x00\x11\x22\x33\x44\xf5"},
		{contact, "AB:CD", "AB:CD"},
	} {
		ran, err := alice.RunOperation(app.Operation{Kind: app.OpSet, OID: c.oid, Value: c.typed, ValueType: "string"}, nil)
		if err != nil || len(ran.Results) != 1 || ran.Results[0].Error != "" {
			t.Errorf("%s: %+v, %v", c.typed, ran.Results, err)
			continue
		}
		read, err := alice.RunOperation(app.Operation{Kind: app.OpGet, OID: c.oid}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := read.Results[0].Result.Octets(); string(got) != c.want {
			t.Errorf("%s is written % x, not % x", c.typed, got, c.want)
		}
	}
	// Several at once, one of them no text.
	res, err := alice.WriteRow(dev.Target(), []snmp.SetVar{{Oid: contact, Value: "ops"}, {Oid: card, Value: "80-11-22-33-44-55"}})
	if err != nil || res.Error != "" {
		t.Fatalf("%+v, %v", res, err)
	}
	read, err := alice.RunOperation(app.Operation{Kind: app.OpGet, OID: card}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := read.Results[0].Result.Octets(); string(got) != "\x80\x11\x22\x33\x44\x55" {
		t.Errorf("in a row: % x", got)
	}
}

// One account may be used from several computers, beside others, and all of them change
// things at the same moment: what each did is kept, what several did to one thing is what
// the last of them made of it, and all show the same. One that leaves signs nobody else out.
func TestOnePersonOnThreeComputersAndAnother(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: operator}})
	const n = 40
	lines := ""
	for i := range n {
		lines += fmt.Sprintf("10.0.0.%d\n", i+1)
	}
	r.targets("public", lines)
	refused := make(chan string, 100)
	say := func(event string, data ...any) {
		if event == "team:refused" {
			refused <- fmt.Sprint(data...)
		}
	}
	windows := []*window{r.window("alice", say), r.window("alice", say), r.window("alice", say), r.window("bob", say)}
	var all sync.WaitGroup
	for w, x := range windows {
		all.Go(func() {
			for i := 1; i < n; i++ {
				at := i // each its own targets, and the first is everybody's
				if i%len(windows) != w {
					at = 0
				}
				if err := x.ChangeTargets(func(b *app.TargetBook) error { b.List[at].Label = fmt.Sprintf("%d by %d", i, w); return nil }); err != nil {
					t.Error(err)
				}
			}
		})
	}
	all.Wait()
	labels := func(b *app.TargetBook) string {
		out := ""
		for _, x := range b.List {
			out += x.Address + " " + x.Label + "\n"
		}
		return out
	}
	eventually(t, "they all show what the server has", func() bool {
		is := labels(r.life.Targets())
		return !slices.ContainsFunc(windows, func(w *window) bool { return labels(w.Targets()) != is })
	})
	for i, x := range r.life.Targets().List {
		if want := fmt.Sprintf("%d by %d", i, i%len(windows)); i > 0 && x.Label != want {
			t.Errorf("%s is %q, not %q", x.Address, x.Label, want)
		} else if i == 0 && !strings.Contains(x.Label, " by ") {
			t.Errorf("what they all named is %q", x.Label)
		}
	}
	if len(refused) > 0 {
		t.Errorf("refused: %s", <-refused)
	}
	if err := windows[0].LeaveServer(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	for i, w := range windows[1:] {
		if s := w.Team(); !s.Connected {
			t.Errorf("window %d is signed out with the first: %v", i+1, s.Err)
		}
	}
}

// What a person takes in charge, the others see at once.
func TestAnEventIsTakenInCharge(t *testing.T) {
	t.Parallel()
	dev := simtest.Start(t, simulator.Device{})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Writes: true}, "bob": {Role: reader}})
	r.targets("public", dev.Target())
	alice, bob := r.come("alice"), r.come("bob")
	// A SET the device refuses, which the server journals whoever sent it.
	var said team.DeviceAnswer
	if err := alice.ask("DeviceSet", []any{team.DeviceQuestion{Target: dev.Target()}, team.DeviceWrite{Vars: []snmp.SetVar{{Oid: "1.3.6.1.2.1.1.5.0", Type: "string", Value: "the value"}}}}, &said); err != nil || said.Error == "" {
		t.Fatalf("a device nobody may write to: %+v, %v", said, err)
	}
	eventually(t, "bob hears of it", func() bool { return bob.hears("event:new") })
	if bob.hears("the value") {
		t.Error("what was to be written is in the journal")
	}
	var page events.Page
	if err := bob.ask("EventsQuery", []any{events.Filter{Categories: []string{events.CategoryOperation}, Limit: 10}}, &page); err != nil || len(page.Items) != 1 {
		t.Fatalf("%+v, %v", page, err)
	}
	one := events.Filter{IDs: []string{page.Items[0].ID}}
	if err := bob.ask("EventsTake", []any{one, "bob"}); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader takes it: %v", err)
	}
	// By her, whatever name she gives.
	if err := alice.ask("EventsTake", []any{one, "bob"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bob is told", func() bool { return bob.hears("event:changed") })
	if err := bob.ask("EventsQuery", []any{one}, &page); err != nil || page.Items[0].TakenBy != "alice" || page.Items[0].TakenAt == "" || page.Items[0].AckedBy != "" {
		t.Errorf("%+v, %v", page.Items, err)
	}
	if err := alice.ask("EventsAck", []any{one.IDs}); err != nil {
		t.Fatal(err)
	}
	if err := bob.ask("EventsQuery", []any{one}, &page); err != nil || page.Items[0].AckedBy != "alice" || !page.Items[0].Acked {
		t.Errorf("%+v, %v", page.Items, err)
	}
	// Which one it was is written down, and why bob did not have it.
	list := written(t, r.record, func(d Done) bool { return strings.HasPrefix(d.What, "events.") })
	if len(list) != 3 {
		t.Fatalf("%+v", list)
	}
	for _, d := range list {
		if d.About != page.Items[0].Summary || !strings.Contains(d.About, dev.Target()) {
			t.Errorf("%s of %q, not of %q", d.What, d.About, page.Items[0].Summary)
		}
	}
	if d := list[2]; d.Who != "bob" || d.Code != team.NotYours.Code {
		t.Errorf("%+v", d)
	}
	if got := r.team.EventsNamed([]string{one.IDs[0], "another"}); got != "2: "+dev.Target() {
		t.Errorf("two of them are %q", got)
	}
}
