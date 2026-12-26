package storage

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// Writers wait for their turn without the connections that readers need, and are all
// written in the end: SQLite had one of them give up after its five seconds, and the
// others kept everybody from reading meanwhile.
func TestReadersPassWhileWritersWaitForTheirTurn(t *testing.T) {
	s := newTestStorage(t)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	const writers = 8 // twice the connections there are
	var all sync.WaitGroup
	failed := make(chan error, writers)
	for i := range writers {
		all.Go(func() {
			failed <- s.SaveHistory(map[string]any{"id": fmt.Sprint(i), "timestamp": "2026-12-26T00:00:00Z", "operation": "GET"})
		})
	}
	time.Sleep(50 * time.Millisecond)
	read := make(chan int, 1)
	go func() {
		n, _ := s.CountHistory()
		read <- n
	}()
	select {
	case n := <-read:
		if n != 0 {
			t.Errorf("%d written before their turn", n)
		}
	case <-time.After(5 * time.Second):
		t.Error("a reader waits for the writers")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	all.Wait()
	for range writers {
		if err := <-failed; err != nil {
			t.Error(err)
		}
	}
	if n, err := s.CountHistory(); err != nil || n != writers {
		t.Errorf("%d written of %d: %v", n, writers, err)
	}
	if n, waited := s.PoolWaits(); n < writers || waited < 50*time.Millisecond {
		t.Errorf("%d waits of %v are told", n, waited)
	}
}
