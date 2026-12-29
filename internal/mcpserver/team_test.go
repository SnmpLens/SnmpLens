package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/internal/server"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/updater"
)

const password = "correct horse battery"

var files = app.Options{MIBs: os.DirFS("../.."), Presets: os.DirFS("../..")}

// together is a server with the bench's targets, and alice's window working on it.
type together struct {
	t     *testing.T
	place server.Place
	book  *accounts.Book
	*server.Server
	// host is the server's application, and dir the window's directory.
	host *app.App
	dir  string
	*app.Lifecycle
	// closed closes the window, and stopped stops the server.
	closed, stopped func()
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

func serveTeam(t *testing.T, settings []byte, alice accounts.Rights) *together {
	t.Helper()
	s := &together{t: t, place: server.Place{Dir: t.TempDir(), Version: updater.Version}, dir: t.TempDir()}
	db, err := s.place.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if s.book, err = accounts.Open(db); err != nil {
		t.Fatal(err)
	}
	if err := s.book.Add("alice", password, alice); err != nil {
		t.Fatal(err)
	}
	s.Server, err = server.Start(server.Options{Place: s.place, Listen: "127.0.0.1:0", App: files, Started: func(a *app.App, _ *app.Lifecycle) {
		s.host = a
		if err := a.StateSave("settings", string(settings)); err != nil {
			t.Error(err)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	s.stopped = sync.OnceFunc(s.Server.Stop)
	t.Cleanup(s.stopped)

	s.window()
	login := app.ServerLogin{Address: s.Addr().String(), User: "alice", Password: password, Keep: true}
	var shown *team.Untrusted
	if err := s.JoinServer(t.Context(), login, nil); !errors.As(err, &shown) {
		t.Fatalf("a certificate nobody vouches for: %v", err)
	}
	login.Trust = shown.Trust()
	if err := s.JoinServer(t.Context(), login, nil); err != nil {
		t.Fatal(err)
	}
	s.window()
	eventually(t, "the window is connected, and has the MIBs", func() bool {
		_, err := os.Stat(filepath.Join(s.copied(), "mibs", "IF-MIB"))
		return s.Team().Connected && err == nil && !s.SharedFiles().Following
	})
	return s
}

// window opens alice's again, as it is after what it works on has changed.
func (s *together) window() {
	s.t.Helper()
	if s.closed != nil {
		s.closed()
	}
	o := files
	o.DataDir, o.Window = s.dir, "native"
	_, s.Lifecycle = app.New(o)
	s.closed = sync.OnceFunc(s.Lifecycle.Stop)
	s.t.Cleanup(s.closed)
	s.Start(s.t.Context(), app.NoDesktop{})
}

// copied is where this computer keeps the server's files, and the agent's access.
func (s *together) copied() string {
	list, _ := filepath.Glob(filepath.Join(s.dir, "servers", "*"))
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

func (s *together) allow(on bool, targets ...string) {
	s.t.Helper()
	var all []string
	for _, t := range s.AgentSettings().Targets {
		all = append(all, t.Address)
	}
	if err := errors.Join(s.AllowAgent(on), s.GrantAgent(all, false), s.GrantAgent(targets, true)); err != nil {
		s.t.Fatal(err)
	}
}

func (s *together) lists(on bool, places string) error {
	for _, p := range s.AgentSettings().Places {
		if err := s.UnlistPlace(p); err != nil {
			return err
		}
	}
	if places != "" {
		if err := s.ListPlaces(places); err != nil {
			return err
		}
	}
	return s.AllowTests(on)
}

// questions are those written down on the server, the newest first.
func (s *together) questions() []team.Done {
	s.t.Helper()
	db, err := s.place.Open(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	defer db.Close()
	r, err := server.OpenRecord(db)
	if err != nil {
		s.t.Fatal(err)
	}
	list, err := r.Newest(team.RecordQuestion{Agents: true, Most: 100})
	if err != nil {
		s.t.Fatal(err)
	}
	return list
}

// newTeamBench is the bench for an agent of somebody who works on a server: the same
// targets, which are the server's, and which it is the one to ask.
func newTeamBench(t *testing.T) (*bench, *together) {
	t.Helper()
	return newTeamBenchOf(t, accounts.Reader)
}

func newTeamBenchOf(t *testing.T, role accounts.Role) (*bench, *together) {
	t.Helper()
	b := devices(t)
	s := serveTeam(t, b.settings(), accounts.Rights{Role: role, Agent: true})
	b.dir, b.allows, b.lists = s.dir, s.allow, s.lists
	b.allow(true, b.catalyst.Target(), b.linux.Target())
	b.connect()
	return b, s
}

// onBoth runs a test for an agent of a computer alone, and of a team's.
func onBoth(t *testing.T, test func(*testing.T, *bench)) {
	t.Run("alone", func(t *testing.T) { test(t, newBench(t)) })
	t.Run("on a server", func(t *testing.T) {
		b, _ := newTeamBench(t)
		test(t, b)
	})
}

// What an agent asks through a server is written down there before it is answered, and it
// stops at once when it is switched off, on either side.
func TestAnAgentOnAServer(t *testing.T) {
	b, s := newTeamBench(t)
	get := map[string]any{"target": "Core switch", "oids": []string{"sysDescr.0"}}
	b.must("snmp_get", get, nil)
	b.call("snmp_get", map[string]any{"target": b.other.Target(), "oids": []string{"sysDescr.0"}}, nil)
	list := s.questions()
	if len(list) != 2 {
		t.Fatalf("what is written on the server: %+v", list)
	}
	for i, target := range []string{b.other.Target(), b.catalyst.Target()} {
		if d := list[i]; d.Who != "alice" || !strings.Contains(d.About, "snmp_get") || !strings.Contains(d.About, target) || !strings.Contains(d.About, "test-agent 7") {
			t.Errorf("question %d: %+v", i, d)
		}
	}
	calls, err := agent.Recent(b.readers.Now().Dir(), 10)
	if err != nil || len(calls) != 2 || calls[0].Outcome != agent.Refused || calls[1].Target != b.catalyst.Target() {
		t.Errorf("what is written here: %+v, %v", calls, err)
	}
	if shown := s.AgentSettings().Calls; len(shown) != 2 {
		t.Errorf("what the window shows of them: %+v", shown)
	}
	for _, name := range []string{agent.FileName, agent.LogName} {
		if _, err := os.Stat(filepath.Join(s.dir, name)); err == nil {
			t.Errorf("%s is that of this computer alone", name)
		}
	}

	off := func(what, want string) {
		t.Helper()
		if msg := b.call("snmp_get", get, nil); !strings.Contains(msg, want) || !strings.Contains(msg, "Settings > Agent") {
			t.Errorf("%s: %q", what, msg)
		}
	}
	// By the person, and then again.
	b.allow(false, b.catalyst.Target())
	off("switched off here", "switched off")
	b.allow(true, b.catalyst.Target())
	b.must("snmp_get", get, nil)

	// The right to write to the devices goes with what the agent could propose of it.
	rights := func(r accounts.Rights) {
		t.Helper()
		r.Role = accounts.Reader
		if err := s.book.SetRights("alice", r); err != nil {
			t.Fatal(err)
		}
	}
	rights(accounts.Rights{Agent: true, Writes: true})
	eventually(t, "the window may write", func() bool { return s.Team().Connected && s.Team().MayWrite() })
	if err := s.AllowWrites(true); err != nil {
		t.Fatal(err)
	}
	rights(accounts.Rights{Agent: true})
	eventually(t, "the window has switched the proposals off", func() bool { return !s.AgentSettings().Writes })
	if !s.AgentSettings().Enabled {
		t.Error("the agent went with the proposals")
	}
	b.must("snmp_get", get, nil)

	// By an administrator: what the agent came in by is worth nothing, whatever its process
	// holds, and the window says that it is off.
	rights(accounts.Rights{})
	eventually(t, "the window has switched it off", func() bool { return !s.AgentSettings().Enabled })
	off("not allowed any more", "switched off")
	if _, err := agent.Change(b.readers.Now().Dir(), func(a *agent.Access) { a.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	off("not allowed, and its file changed by hand", "administrator")
	if err := s.AllowAgent(true); !errors.Is(err, team.NotYours) {
		t.Errorf("switched on without the right: %v", err)
	}

	// Allowed again, it is the person who switches it on.
	rights(accounts.Rights{Agent: true})
	eventually(t, "the window has the right", func() bool { return s.Team().Connected && s.Team().MayAgent() })
	b.allow(true, b.catalyst.Target())
	b.must("snmp_get", get, nil)
}

// The agent goes on when its connection does not, and when the window that let it in is
// closed, signed in again, or leaves the server.
func TestAnAgentStaysWithItsWindow(t *testing.T) {
	b, s := newTeamBench(t)
	// By its number: the window that opens again has this process forget the MIBs it read.
	get := map[string]any{"target": "Core switch", "oids": []string{"1.3.6.1.2.1.1.1.0"}}
	b.must("snmp_get", get, nil)
	first := b.readers.Now()
	first.Close() // as after some minutes without a question
	b.must("snmp_get", get, nil)
	s.closed()
	b.must("snmp_get", get, nil)
	if b.readers.Now() != first {
		t.Error("another reader for the same server")
	}

	// Another password signs everybody out, the agent too, and the window has it back.
	s.window()
	eventually(t, "the window is connected", func() bool { return s.Team().Connected })
	if err := s.OwnPassword(password, "another horse battery"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is answered again", func() bool { return b.call("snmp_get", get, nil) == "" })

	// Left, the questions are for this computer's own targets, of which it was granted none.
	store, err := secrets.Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.Get(secrets.ServerAgentRef())
	if err != nil || token == "" {
		t.Fatalf("what brings it to the server: %v", err)
	}
	if err := s.LeaveServer(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.window()
	if msg := b.call("snmp_get", get, nil); !strings.Contains(msg, "switched off") {
		t.Errorf("once the server is left: %q", msg)
	}
	if _, _, err := s.book.Resume(token, ""); !errors.Is(err, accounts.ErrSignedOut) {
		t.Error("what brought it to the server is still worth something")
	}
}

// What the server supervises is read there, of the granted devices alone.
func TestTheRecordsOfAServer(t *testing.T) {
	b, s := newTeamBench(t)
	db, err := s.place.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	kept, err := storage.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	shared, others := b.seed(kept)
	core, linux, other := b.catalyst.Target(), b.linux.Target(), b.other.Target()
	for i, target := range []string{core, other, linux} {
		if _, err := kept.InsertEvent(events.Event{
			Ts: time.Date(2026, 12, 21, 10, i, 0, 0, time.UTC).Format(time.RFC3339), Category: events.CategoryReachability,
			Kind: events.KindReachabilityDown, Severity: "major", State: events.StateOpen, Source: target, TitleKey: "k",
			Summary: target + " stopped responding", Params: map[string]any{"error": "request timeout"},
		}, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := kept.InsertEvent(events.Event{Ts: "2026-12-21T11:00:00Z", Category: events.CategoryThreshold, Kind: events.KindThresholdOpened, Severity: "critical",
		State: events.StateOpen, Source: core, TitleKey: "k", OID: "1.3.6.1.2.1.2.2.1.8.1", CorrID: "c1", DedupKey: "d1", Summary: "2 is above 1"}, ""); err != nil {
		t.Fatal(err)
	}
	kept.Close() // which writes the readings
	db.Close()
	var out eventsOut
	b.must("events", nil, &out)
	if out.Total != 3 || out.Events[0].Severity != "critical" || out.Events[1].Target != linux || out.Events[2].Target != core {
		t.Errorf("the journal: %+v", out)
	}
	var list sessionsOut
	b.must("sessions", nil, &list)
	if list.Total != 1 || list.Sessions[0].ID != shared || !slices.Equal(list.Sessions[0].Targets, []string{core}) {
		t.Errorf("the sessions: %+v", list)
	}
	var d dataOut
	b.must("session_data", map[string]any{"session": "uplinks", "points": 4}, &d)
	if len(d.Series) != 2 || d.Series[0].Readings != 121 || d.Series[0].Errors != 1 || d.Series[1].Rate == nil {
		t.Errorf("its history: %+v", d)
	}
	if msg := b.call("session_data", map[string]any{"session": others}, nil); !strings.Contains(msg, "no monitoring session") {
		t.Errorf("of a device not granted: %q", msg)
	}
	var p problemsOut
	b.must("problems", map[string]any{"about": []string{"alerts"}}, &p)
	if len(p.Unknown) > 0 || !slices.ContainsFunc(p.Problems, func(p problem) bool { return p.Address == core && p.Reading == "2 is above 1" }) {
		t.Errorf("what is wrong: %+v", p)
	}
}

// A server that is away is said to be, soon, and is found again.
func TestAServerThatIsAway(t *testing.T) {
	b, s := newTeamBench(t)
	b.must("targets", nil, nil)
	s.stopped()
	began := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	eventually(t, "it is said to be away", func() bool {
		return ctx.Err() != nil || strings.Contains(b.call("targets", nil, nil), "cannot be reached")
	})
	if d := time.Since(began); d > 20*time.Second {
		t.Errorf("said after %s", d)
	}
}
