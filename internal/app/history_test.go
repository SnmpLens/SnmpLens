package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	"SnmpLens/internal/remote"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// slowHistory is a supervision that writes an entry once it is let, and may fail to.
type slowHistory struct {
	remote.Backend
	let  chan error
	kept []string
}

func (s *slowHistory) SaveHistoryEntry(entry map[string]interface{}) error {
	if err := <-s.let; err != nil {
		return err
	}
	s.kept = append(s.kept, entry["operation"].(string))
	return s.Backend.SaveHistoryEntry(entry)
}

// What an operation found is given before the history has it, and whoever reads the history, or
// takes something out of it, finds what was being written.
func TestTheHistoryIsWrittenBehindTheOperation(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24"})
	l := opApp(t, map[string]any{"targets": d.Target(), "timeout": 5})
	slow := &slowHistory{Backend: l.a.Backend, let: make(chan error, 3)}
	l.a.Backend = slow
	ask := func(kind string) (Ran, *OpRun) {
		t.Helper()
		run := NewOpRun()
		ran, err := l.RunOperation(Operation{Kind: kind, OID: "1.3.6.1.2.1.1"}, run)
		if err != nil || ran.Entry == "" {
			t.Fatalf("%s: %+v, %v", kind, ran, err)
		}
		return ran, run
	}
	walk, one := ask(OpWalk)
	_, two := ask(OpGetNext)
	if walk.Total < 7 || len(slow.kept) != 0 {
		t.Fatalf("%d objects, and %q kept", walk.Total, slow.kept)
	}
	read := make(chan []map[string]any)
	go func() {
		entries, err := l.RecentHistory(9)
		if err != nil {
			t.Error(err)
		}
		read <- entries
	}()
	select {
	case got := <-read:
		t.Fatalf("read before it was written: %d entries", len(got))
	case <-time.After(50 * time.Millisecond):
	}
	slow.let <- nil
	slow.let <- nil
	entries := <-read
	if len(entries) != 2 || one.Lost() || two.Lost() || !slices.Equal(slow.kept, []string{OpWalk, OpGetNext}) {
		t.Fatalf("%d entries, written as %q", len(entries), slow.kept)
	}
	if e, err := l.HistoryEntry(walk.Entry); err != nil || e == nil || e["results"] == nil {
		t.Errorf("the walk is not there under the name it was given: %v, %v", e, err)
	}

	// One that could not be written is said to be lost, and costs the next one nothing.
	_, lost := ask(OpGetNext)
	_, next := ask(OpGetNext)
	slow.let <- errors.New("full")
	slow.let <- nil
	if !lost.Lost() || next.Lost() {
		t.Errorf("lost: %v, and the next one %v", lost.Lost(), next.Lost())
	}

	// What is taken out of it was there, and what was being written is not left behind.
	last, _ := ask(OpGetNext)
	slow.let <- nil
	if err := l.a.DeleteHistoryEntry(last.Entry); err != nil {
		t.Fatal(err)
	}
	ask(OpGetNext)
	slow.let <- nil
	if err := l.a.DeleteHistoryEntries([]string{walk.Entry}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := l.a.LoadHistory(); len(entries) != 3 {
		t.Errorf("%d entries are left", len(entries))
	}
	ask(OpGetNext)
	slow.let <- nil
	if err := l.a.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := l.RecentHistory(9); len(entries) != 0 {
		t.Errorf("cleared, it has %d entries", len(entries))
	}

	// Closing waits for it.
	_, run := ask(OpGetNext)
	closed := make(chan struct{})
	go func() { l.a.history.settle(); close(closed) }()
	select {
	case <-closed:
		t.Error("closed over what was being written")
	case <-time.After(50 * time.Millisecond):
	}
	slow.let <- nil
	<-closed
	if run.Lost() {
		t.Error("lost as it was closed")
	}
	if NewOpRun().Lost() {
		t.Error("one that is kept nowhere is lost")
	}
}
