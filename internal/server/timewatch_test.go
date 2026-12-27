package server

import (
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/timewatch"
)

// The time is watched by the server, of its own clock, as an administrator says, and
// everybody is shown how it stands.
func TestTheServerWatchesItsClock(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}, "carol": {Role: reader, Groups: []string{"g-1"}}})
	ahead, err := ntp.Serve(t.Context(), ntp.Serving{Stratum: 2, Ahead: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ahead.Close)
	port := strconv.Itoa(int(ahead.Addr().Port()))
	at := "127.0.0.1:" + port

	var mu sync.Mutex
	var told []timewatch.State
	carol := r.window("carol", func(name string, data ...any) {
		if name != "monitor:time" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		var s timewatch.State
		if raw, err := json.Marshal(data[0]); err == nil && json.Unmarshal(raw, &s) == nil {
			told = append(told, s)
		}
	})
	defer carol.end()
	alice := r.window("alice", nil)
	defer alice.end()

	was := alice.GeneralSettings()
	is := was
	is.References.Time, is.TimeWatch = at, app.TimeWatch{On: true, Every: 1, Most: 5}
	if err := alice.SaveGeneralSettings(was, is); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the reader is told that the server's clock is behind", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(told, func(s timewatch.State) bool { return s.By == at && s.Offset > 59*time.Minute })
	})
	if s, err := carol.TimeWatch(); err != nil || !slices.Equal(s.Servers, []string{at}) || s.Clock.Rounds == 0 {
		t.Errorf("asked, the reader is told %+v (%v)", s, err)
	}
	c := timewatch.Config{Servers: []string{at}, Every: time.Minute, Most: time.Second}
	for _, name := range []string{"alice", "carol"} {
		if err := r.come(name).ask("SetTimeWatch", []any{c}); err == nil {
			t.Errorf("%s has the server watch what its settings do not say", name)
		}
	}
	was = carol.GeneralSettings()
	is = was
	is.TimeWatch.On = false
	if err := carol.SaveGeneralSettings(was, is); err == nil {
		eventually(t, "a reader's change is taken back", func() bool { return carol.GeneralSettings().TimeWatch.On })
	}
	if s, err := alice.TimeWatch(); err != nil || !s.On() {
		t.Errorf("a reader switched it off: %+v (%v)", s, err)
	}
	if page, err := carol.EventsQuery(events.Filter{Search: port}); err != nil || len(page.Items) != 0 {
		t.Errorf("said after one round: %+v (%v)", page.Items, err)
	}
}
