package localctl

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/remote"
)

// shortDir is a directory whose path a socket's address can hold: macOS's
// temporary directories are most of the 104 bytes already.
func shortDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		return t.TempDir()
	}
	dir, err := os.MkdirTemp("/tmp", "snmplens-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func open(t *testing.T, dir string) (*engine.Engine, *remote.Server) {
	t.Helper()
	eng := engine.New(engine.Options{DataDir: dir})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	srv := remote.NewServer(eng, "test")
	Serve(dir, srv)
	return eng, srv
}

func TestADirectorysSupervisionAnswersItsAccount(t *testing.T) {
	dir := shortDir(t)
	if _, err := Dial(dir, time.Second); !errors.Is(err, ErrNone) {
		t.Fatalf("with nothing running: %v", err)
	}
	// Twice: what the first left behind is not in the second's way.
	for range 2 {
		eng, srv := open(t, dir)
		conn, err := Dial(dir, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c, err := remote.NewClient(conn, "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		if sessions, err := c.MonitorLoadSessions(); err != nil || len(sessions) != 0 {
			t.Errorf("its sessions: %v, %v", sessions, err)
		}
		c.Close()
		srv.Close()
		eng.Close()
		if _, err := Dial(dir, time.Second); !errors.Is(err, ErrNone) {
			t.Errorf("once it stopped: %v", err)
		}
	}
}

// Two directories are two supervisions.
func TestADirectoryDoesNotAnswerForAnother(t *testing.T) {
	eng, srv := open(t, shortDir(t))
	defer eng.Close()
	defer srv.Close()
	if _, err := Dial(shortDir(t), time.Second); !errors.Is(err, ErrNone) {
		t.Errorf("another directory is answered for: %v", err)
	}
}

func TestTheSocketIsItsOwnersAndReplacesNothingElse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a pipe there")
	}
	dir := shortDir(t)
	eng, srv := open(t, dir)
	path := filepath.Join(dir, "engine.sock")
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the socket: %v, %v", info, err)
	}
	srv.Close()
	eng.Close()
	_ = os.Remove(path)
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err := listen(dir); err == nil {
		l.Close()
		t.Error("a file that is no socket was replaced")
	}
	if body, _ := os.ReadFile(path); string(body) != "mine" {
		t.Error("the file is gone")
	}
	if _, err := listen(filepath.Join(dir, strings.Repeat("long", 30))); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("a path no socket can have: %v", err)
	}
}
