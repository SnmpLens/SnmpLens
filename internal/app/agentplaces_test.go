package app

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// A scan longer than a question goes on, and the question asked again finds
// it; one that failed is made again.
func TestAScanOutlivesTheQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var all agentScans
		runs := 0
		ask := func(fresh bool) (int, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			n, _, err := scanned(ctx, &all, "k", fresh, func(context.Context) (int, error) {
				runs++
				run := runs
				time.Sleep(time.Minute)
				if run == 3 {
					return 0, errors.New("no answer")
				}
				return run, nil
			})
			return n, err
		}
		if _, err := ask(true); !errors.Is(err, ErrStillScanning) {
			t.Fatalf("while it runs: %v", err)
		}
		if n, err := ask(true); n != 1 || err != nil {
			t.Errorf("asked again: %d, %v", n, err)
		}
		time.Sleep(time.Minute)
		if n, err := ask(false); n != 1 || err != nil {
			t.Errorf("a minute later: %d, %v", n, err)
		}
		if _, err := ask(true); !errors.Is(err, ErrStillScanning) {
			t.Errorf("a new one asked for: %v", err)
		}
		if n, _ := ask(false); n != 2 {
			t.Errorf("the new one: %d", n)
		}
		time.Sleep(scanKept + time.Second)
		_, _ = ask(false)
		if _, err := ask(false); err == nil || err.Error() != "no answer" {
			t.Errorf("one that fails: %v", err)
		}
		_, _ = ask(false)
		if n, err := ask(false); n != 4 || err != nil {
			t.Errorf("after a failure: %d, %v", n, err)
		}
	})
}
