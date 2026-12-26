package storage

import (
	"errors"
	"testing"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/events"
)

func impatient(t *testing.T, for_ time.Duration) {
	was := patience
	patience = for_
	t.Cleanup(func() { patience = was })
}

func happened(id string) events.Event {
	return events.Event{ID: id, Ts: "2026-12-26T10:00:00Z", Category: events.CategoryTrap, Kind: events.KindTrapReceived, Severity: "info", TitleKey: "events.kind.trap.received", Source: "10.0.0.1"}
}

func TestAnEventWaitsForADatabaseThatIsRestarted(t *testing.T) {
	at, wire := dbtest.Wired(t)
	s := opened(t, at)
	first, err := s.InsertEvent(happened("before"), "")
	if err != nil {
		t.Fatal(err)
	}
	wire.Cut()
	s.QueueDataPoints([]DataPoint{{SessionID: "s", Target: "10.0.0.1", OID: "1.3", Timestamp: "2026-12-26T10:00:00Z"}})
	s.flushBatch()
	mend := time.AfterFunc(1500*time.Millisecond, wire.Mend)
	defer mend.Stop()
	e, err := s.InsertEvent(happened("meanwhile"), `{"kept":true}`)
	if err != nil || e.Seq <= first.Seq {
		t.Fatalf("%+v: %v", e, err)
	}
	if s.mu.Lock(); len(s.batch) != 1 {
		t.Errorf("%d readings wait", len(s.batch))
	}
	s.mu.Unlock()

	// Its answer was lost as it was written: it is asked again, and there once.
	again, err := s.InsertEvent(happened("meanwhile"), `{"kept":true}`)
	if err != nil || again.Seq != e.Seq {
		t.Errorf("%+v: %v", again, err)
	}
	if page, err := s.QueryEvents(events.Filter{Limit: 10}); err != nil || len(page.Items) != 2 {
		t.Errorf("%d events: %v", len(page.Items), err)
	}
}

func TestADatabaseThatStaysAwayKeepsNobodyWaiting(t *testing.T) {
	at, wire := dbtest.Wired(t)
	s := opened(t, at)
	impatient(t, 300*time.Millisecond)
	wire.Cut()
	start := time.Now()
	if _, err := s.InsertEvent(happened("first"), ""); !errors.Is(err, database.ErrAway) {
		t.Fatalf("%v", err)
	}
	if took := time.Since(start); took < patience*9/10 || took > 10*patience {
		t.Errorf("the first waited %v", took)
	}
	start = time.Now()
	for range 100 {
		if _, err := s.InsertEvent(happened("more"), ""); !errors.Is(err, database.ErrAway) {
			t.Fatalf("%v", err)
		}
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Errorf("a hundred events took %v to be refused", took)
	}
	wire.Mend()
	if !s.db.Wait(time.Minute, nil) {
		t.Error("nobody noticed that it answers again")
	}
	if _, err := s.InsertEvent(happened("after"), ""); err != nil {
		t.Errorf("it answers again: %v", err)
	}
}

func TestAStorageIsClosedWhileItsDatabaseIsAway(t *testing.T) {
	at, wire := dbtest.Wired(t)
	s, err := Init(at)
	if err != nil {
		t.Fatal(err)
	}
	impatient(t, 200*time.Millisecond)
	wire.Cut()
	if _, err := s.InsertEvent(happened("lost"), ""); err == nil {
		t.Fatal("it was kept by nobody")
	}
	start := time.Now()
	s.Close()
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("closing took %v", took)
	}
}
