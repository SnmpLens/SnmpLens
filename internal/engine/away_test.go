package engine

import (
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
)

// A server's database is stopped for longer than an event waits: what happened meanwhile is
// refused, which leaves an INFORM unacknowledged, and counted, and its return says how much
// was lost.
func TestWhatTheDatabaseDidNotKeepIsSaid(t *testing.T) {
	at, wire := dbtest.Wired(t)
	db, err := database.Open(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	eng := New(Options{DataDir: t.TempDir(), Database: db})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	sink, err := eng.NotifySaveSink(notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Webhook: notify.WebhookConfig{URL: "http://127.0.0.1:1/"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.NotifySaveRoute(notify.Route{Name: "all", Enabled: true, SinkIDs: []string{sink.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := eng.recordEvent(trapEvent(1), ""); err != nil { // routed after the cut
		t.Fatal(err)
	}
	wire.Cut()
	for n := 2; n < 5; n++ {
		if err := eng.recordEvent(trapEvent(n), ""); err == nil {
			t.Errorf("event %d was kept by nobody", n)
		}
	}
	wire.Mend()
	for end := time.Now().Add(30 * time.Second); eng.recordEvent(trapEvent(5), "") != nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it answers again, and nothing is kept")
		}
	}
	page, err := eng.EventsQuery(events.Filter{Categories: []string{events.CategorySystem}, Limit: 10})
	if err != nil || len(page.Items) != 1 || !strings.Contains(page.Items[0].Summary, "events could not be journalled") {
		t.Errorf("%+v: %v", page.Items, err)
	}
	// The three that were kept: the first, the last, and what says that others were not.
	if n := waitForDeliveries(t, eng, 3, 15*time.Second); n != 3 {
		t.Errorf("%d were routed", n)
	}
}
