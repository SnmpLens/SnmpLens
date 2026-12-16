// Package dirlock claims a data directory for one process.
//
// One supervision engine per directory is not a convention, it is what keeps
// it whole: two would both poll every session into one monitoring.db, both
// route every event to the same destinations — every alert sent twice — and
// fight over the trap port. A window and a headless run, or a window and the
// system service, started on the same directory are exactly that case.
package dirlock

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// ErrInUse means another process has the directory.
var ErrInUse = errors.New("another SnmpLens process is already using this data directory")

// FileName is the lock file in the directory. The lock is the operating
// system's, held by an open handle, so a process that dies releases it: the file
// left behind means nothing.
const FileName = "engine.lock"

// Lock claims dir for this process until release is called.
func Lock(dir string) (release func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return lockFile(filepath.Join(dir, FileName))
}

// LockFile claims path for this process until release is called: a lock other
// than a directory's engine, such as the one window an account may have open.
func LockFile(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return lockFile(path)
}

// WaitFree waits, up to timeout, for no process to hold the lock at path, and
// says whether none does. It takes nothing: a copy started by the one about to
// exit waits here for the lock it will claim, which is the only sign of that
// exit it can see when the two do not share process IDs (two Flatpak
// sandboxes). A lock that cannot be tried at all holds nobody back.
func WaitFree(path string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		release, err := LockFile(path)
		if err == nil {
			release()
			return true
		}
		if !errors.Is(err, ErrInUse) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}
