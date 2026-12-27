package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/testport"
	"SnmpLens/pkg/timewatch"
)

// heard keeps what an engine says of the time.
type heard struct {
	mu   sync.Mutex
	said []timewatch.State
}

func (h *heard) Emit(name string, data ...any) {
	if name == eventTime {
		h.mu.Lock()
		h.said = append(h.said, data[0].(timewatch.State))
		h.mu.Unlock()
	}
}

// timed is an engine whose rounds a test makes itself.
func timed(t *testing.T, dir string, ask func(server string) timewatch.Answer) *Engine {
	t.Helper()
	eng := New(Options{DataDir: dir, Emitter: &heard{}})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	if ask != nil {
		eng.timeWatch.ask = func(_ context.Context, server string) timewatch.Answer { return ask(server) }
	}
	return eng
}

func rounds(t *testing.T, eng *Engine, n int) {
	for range n {
		if wait := eng.timeWatch.round(t.Context()); wait <= 0 {
			t.Fatal("the servers are not to be asked again")
		}
	}
}

// ofTheTime are the events about the time, the oldest first.
func ofTheTime(t *testing.T, eng *Engine) []events.Event {
	t.Helper()
	page, err := eng.Storage().QueryEvents(events.Filter{Categories: []string{events.CategorySystem}})
	if err != nil {
		t.Fatal(err)
	}
	var out []events.Event
	for _, e := range slices.Backward(page.Items) {
		if strings.HasPrefix(e.Kind, "system.time_") || strings.HasPrefix(e.Kind, "system.clock_") {
			out = append(out, e)
		}
	}
	return out
}

func watched(t *testing.T, eng *Engine, servers ...string) {
	t.Helper()
	if err := eng.SetTimeWatch(timewatch.Config{Servers: servers, Every: 5 * time.Minute, Most: 5 * time.Second}); err != nil {
		t.Fatal(err)
	}
}

func TestAServerThatStopsIsJournalledUntilItIsBack(t *testing.T) {
	answers := map[string]timewatch.Answer{"10.0.0.1": {Stratum: 2}, "10.0.0.2": {Why: ntp.Silent}}
	dir := t.TempDir()
	eng := timed(t, dir, func(s string) timewatch.Answer { return answers[s] })
	watched(t, eng, "10.0.0.1", "10.0.0.2")
	rounds(t, eng, 4)
	got := ofTheTime(t, eng)
	if len(got) != 1 {
		t.Fatalf("journalled %+v", got)
	}
	lost := got[0]
	if lost.Kind != events.KindSystemTimeLost || lost.State != events.StateOpen || lost.Severity != "warning" || lost.Source != "10.0.0.2" ||
		lost.CorrID == "" || lost.TitleKey != "events.kind.system.time_lost" || lost.Summary != "Time server 10.0.0.2 does not answer" {
		t.Errorf("a server that stopped is journalled as %+v", lost)
	}

	// The alert outlives the program, and ends in the next run.
	eng.Close()
	again := timed(t, dir, func(string) timewatch.Answer { return timewatch.Answer{Stratum: 2} })
	s, err := again.TimeWatch()
	if err != nil || !slices.Equal(s.Servers, []string{"10.0.0.1", "10.0.0.2"}) || !s.Watched[1].Told() {
		t.Fatalf("after a restart: %+v, %v", s, err)
	}
	if !s.Stale(time.Now().Add(time.Hour)) {
		t.Error("what was found an hour ago is said to be how things are")
	}
	rounds(t, again, 1)
	got = ofTheTime(t, again)
	if len(got) != 2 || got[1].Kind != events.KindSystemTimeBack || got[1].State != events.StateResolved || got[1].CorrID != lost.CorrID ||
		got[1].Params["startedAt"] != lost.Params["startedAt"] || got[1].Params["durationSeconds"] == nil {
		t.Errorf("its end is %+v", got[1:])
	}
}

func TestAClockThatIsOffIsJournalled(t *testing.T) {
	offset := 754 * time.Second
	eng := timed(t, t.TempDir(), func(string) timewatch.Answer { return timewatch.Answer{Offset: offset, Stratum: 1} })
	watched(t, eng, "10.0.0.1")
	rounds(t, eng, 3)
	offset = 0
	rounds(t, eng, 1)
	offset = -time.Hour
	rounds(t, eng, 3)
	var said []string
	for _, e := range ofTheTime(t, eng) {
		computer, _ := e.Params["computer"].(string)
		if computer == "" || e.Source != "" {
			t.Errorf("of which computer? %+v", e)
		}
		said = append(said, e.Severity+": "+strings.ReplaceAll(e.Summary, computer, "PC"))
	}
	want := []string{"major: The clock of PC is 12 min 34 s behind 10.0.0.1", "info: The clock of PC is right again, compared with 10.0.0.1",
		"major: The clock of PC is 1 h 00 min ahead of 10.0.0.1"}
	if !slices.Equal(said, want) {
		t.Errorf("journalled %q", said)
	}
}

// Every kind of change is an event the journal takes, and ends as it began.
func TestEveryChangeIsAnEvent(t *testing.T) {
	raw, err := os.ReadFile("../../frontend/src/i18n/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var said struct{ Events map[string]any }
	if err := json.Unmarshal(raw, &said); err != nil {
		t.Fatal(err)
	}
	words := func(key string) string {
		at, key := said.Events, strings.TrimPrefix(key, "events.")
		if kind, ok := strings.CutPrefix(key, "kind."); ok {
			at, key = at["kind"].(map[string]any), kind
		}
		s, _ := at[key].(string)
		return s
	}
	seen := map[string]bool{}
	for what := timewatch.Lost; what <= timewatch.Unwatched; what++ {
		for _, why := range []string{ntp.Silent, timewatch.Unknown, timewatch.Unset, timewatch.Kiss, timewatch.Astray, "", "-"} {
			c := timewatch.Change{What: what, Server: "10.0.0.1", Answer: timewatch.Answer{Why: why, Offset: time.Minute}, Since: time.Now(), Corr: "c1"}
			if why == "-" {
				c.Offset = -c.Offset
			}
			if why == "" && what == timewatch.Unwatched {
				c.Server = ""
			}
			e := timeEvent(c, "PC", []string{"10.0.0.1"})
			// Written by the window from its key, it says what the journal has in English.
			told := words(e.TitleKey)
			for k, v := range e.Params {
				told = strings.ReplaceAll(told, "{"+k+"}", fmt.Sprint(v))
			}
			if strings.ReplaceAll(e.Summary, "this computer", "PC") != told {
				t.Errorf("change %d (%s): the journal has %q, the window %q", what, why, e.Summary, told)
			}
			if err := events.Validate(e); err != nil || e.Summary == "" || !strings.HasPrefix(e.TitleKey, "events.") {
				t.Errorf("change %d (%s): %+v: %v", what, why, e, err)
			}
			if e.CorrID != "c1" {
				t.Errorf("change %d is tied to nothing", what)
			}
			seen[e.TitleKey] = true
		}
	}
	if len(seen) != 13 {
		t.Errorf("%d titles: %v", len(seen), seen)
	}
}

func TestWhatIsWatchedIsKeptAndChecked(t *testing.T) {
	dir := t.TempDir()
	asked := 0
	eng := timed(t, dir, func(string) timewatch.Answer { asked++; return timewatch.Answer{} })
	ok := timewatch.Config{Servers: []string{"10.0.0.1"}, Every: time.Minute, Most: time.Second}
	for _, change := range []func(*timewatch.Config){
		func(c *timewatch.Config) { c.Every = time.Second },
		func(c *timewatch.Config) { c.Every = 48 * time.Hour },
		func(c *timewatch.Config) { c.Most = 0 },
		func(c *timewatch.Config) { c.Servers = slices.Repeat(c.Servers, 17) },
	} {
		c := ok
		if change(&c); eng.SetTimeWatch(c) == nil {
			t.Errorf("taken: %+v", c)
		}
	}
	if s, _ := eng.TimeWatch(); s.On() || eng.timeWatch.round(t.Context()) != 0 || asked > 0 {
		t.Fatalf("something is watched: %+v", s)
	}
	if err := eng.SetTimeWatch(ok); err != nil {
		t.Fatal(err)
	}
	eng.Close()
	eng = timed(t, dir, nil)
	if s, _ := eng.TimeWatch(); !s.Same(ok) {
		t.Errorf("kept as %+v", s.Config)
	}
	if err := eng.SetTimeWatch(timewatch.Config{Every: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if kept, err := eng.db.ItsValues().Get(timeValue); err != nil || kept != "" {
		t.Errorf("switched off, %q is kept: %v", kept, err)
	}
	if err := (&Engine{}).SetTimeWatch(ok); err == nil {
		t.Error("an engine with no database watches")
	}
}

// Started, it asks by itself, asks others as soon as it is told to, and shows each round.
func TestTheServersAreAskedByThemselves(t *testing.T) {
	h := &heard{}
	eng := New(Options{DataDir: t.TempDir(), Emitter: h})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.timeWatch.ask = func(_ context.Context, server string) timewatch.Answer { return timewatch.Answer{Stratum: 3} }
	eng.Start()
	for _, server := range []string{"10.0.0.1", "10.0.0.2"} {
		watched(t, eng, server)
		deadline := time.Now().Add(30 * time.Second)
		for {
			s, _ := eng.TimeWatch()
			if len(s.Watched) == 1 && s.Watched[0].Name == server && !s.Watched[0].At.IsZero() && s.By == server {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s was never asked: %+v", server, s)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.said) < 3 {
		t.Errorf("shown %d times", len(h.said))
	}
}

// What a server is said to be is what it is, over the network.
func TestAServerIsAskedTheTime(t *testing.T) {
	serve := func(with ntp.Serving) string {
		s, err := ntp.Serve(t.Context(), with)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), s.Addr().Port()).String()
	}
	refused := ntp.Refused
	if runtime.GOOS == "js" {
		refused = ntp.Unreachable // a page's network has nobody to say so
	}
	for _, c := range []struct {
		server string
		want   timewatch.Answer
	}{
		{serve(ntp.Serving{Stratum: 2}), timewatch.Answer{Stratum: 2}},
		{serve(ntp.Serving{Stratum: 3, Ahead: time.Hour}), timewatch.Answer{Stratum: 3, Offset: time.Hour}},
		{serve(ntp.Serving{Stratum: 3, Ahead: -time.Hour}), timewatch.Answer{Stratum: 3, Offset: -time.Hour}},
		{serve(ntp.Serving{NotSet: true}), timewatch.Answer{Why: timewatch.Unset}},
		{serve(ntp.Serving{Kiss: "DENY"}), timewatch.Answer{Why: timewatch.Kiss}},
		{testport.Closed(t, "udp"), timewatch.Answer{Why: refused}},
		{"no-such-server.invalid", timewatch.Answer{Why: timewatch.Unknown}},
	} {
		got := askTime(t.Context(), c.server)
		if got.Within < 0 || got.Within > 10*time.Second || (got.Offset-c.want.Offset).Abs() > got.Within+time.Second {
			t.Errorf("%s: %v ahead within %v, not %v", c.server, got.Offset, got.Within, c.want.Offset)
		}
		if got.Within, got.Offset, got.Stratum = 0, c.want.Offset, max(got.Stratum, 0); c.want.Why != "" {
			got.Stratum = 0
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, not %+v", c.server, got, c.want)
		}
	}
}
