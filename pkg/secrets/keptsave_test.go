package secrets

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// stuckProtector is a keychain whose save never returns by itself, as macOS's did once when
// several processes made their key at the same moment. Another's is kept after a few looks.
type stuckProtector struct {
	others []byte
	looks  atomic.Int32
	limit  time.Duration
}

func (p *stuckProtector) name() string { return "stuck" }

func (p *stuckProtector) loadKey() ([]byte, error) {
	if p.looks.Load() < 3 {
		return nil, errNoKeyYet
	}
	return p.others, nil
}

func (p *stuckProtector) saveKey([]byte) error {
	return saveUntilKept(p.limit, time.Millisecond, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}, func(context.Context) bool {
		p.looks.Add(1)
		_, err := p.loadKey()
		return err == nil
	})
}

func TestASaveThatNeverReturnsIsGivenUpForTheKeyThatWasKept(t *testing.T) {
	p := &stuckProtector{others: bytes.Repeat([]byte{7}, 32), limit: time.Hour}
	key, err := resolveKey(p)
	if err != nil || !bytes.Equal(key, p.others) {
		t.Fatalf("the key is %x, %v", key, err)
	}
}

func TestASaveIsNotWaitedForWithoutEnd(t *testing.T) {
	stuck := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	never := func(context.Context) bool { return false }
	if err := saveUntilKept(20*time.Millisecond, time.Millisecond, stuck, never); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a save nobody answers ends with %v", err)
	}
	if err := saveUntilKept(time.Hour, time.Hour, func(context.Context) error { return nil }, never); err != nil {
		t.Errorf("a save that worked is said to have failed: %v", err)
	}
	refused := errors.New("refused")
	if err := saveUntilKept(time.Hour, time.Hour, func(context.Context) error { return refused }, never); !errors.Is(err, refused) {
		t.Errorf("a refusal is said as %v", err)
	}
}
