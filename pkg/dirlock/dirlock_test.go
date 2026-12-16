package dirlock

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// A directory is held by one claim at a time, and free again once released.
func TestADirectoryIsHeldByOneClaim(t *testing.T) {
	dir := t.TempDir()
	release, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); !errors.Is(err, ErrInUse) {
		t.Fatalf("a second claim: %v", err)
	}
	release()
	again, err := Lock(dir)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	again()
}

// A copy waiting for the lock goes on once the holder lets go, and not
// before; held throughout, it gives up at its deadline.
func TestWaitingForALockEndsWhenItIsLetGo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window.lock")
	release, err := LockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if WaitFree(path, 150*time.Millisecond) {
		t.Fatal("a held lock was said to be free")
	}
	let := time.AfterFunc(300*time.Millisecond, release)
	defer let.Stop()
	start := time.Now()
	if !WaitFree(path, 10*time.Second) {
		t.Fatal("the lock was never seen free")
	}
	if waited := time.Since(start); waited < 250*time.Millisecond {
		t.Fatalf("went on after %v, before the lock was let go", waited)
	}
	// Waiting took nothing: the lock can be claimed.
	again, err := LockFile(path)
	if err != nil {
		t.Fatalf("after the wait: %v", err)
	}
	again()
}
