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
	Serve(dir, Engine, srv)
	return eng, srv
}

func TestADirectorysSupervisionAnswersItsAccount(t *testing.T) {
	dir := shortDir(t)
	if _, err := Dial(dir, Engine, time.Second); !errors.Is(err, ErrNone) {
		t.Fatalf("with nothing running: %v", err)
	}
	// Twice: what the first left behind is not in the second's way.
	for range 2 {
		eng, srv := open(t, dir)
		conn, err := Dial(dir, Engine, 2*time.Second)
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
		if _, err := Dial(dir, Engine, time.Second); !errors.Is(err, ErrNone) {
			t.Errorf("once it stopped: %v", err)
		}
	}
}

// A window and a supervision answer for one directory, each on its own line.
func TestAWindowAndASupervisionAreTwoLines(t *testing.T) {
	dir := shortDir(t)
	eng, srv := open(t, dir)
	defer eng.Close()
	defer srv.Close()
	if _, err := Dial(dir, Window, time.Second); !errors.Is(err, ErrNone) {
		t.Fatalf("the supervision answers for the window: %v", err)
	}
	window := remote.NewOf(windowed{}, "test")
	Serve(dir, Window, window)
	defer window.Close()
	for channel, method := range map[Channel]string{Window: "Shows", Engine: "MonitorRunning"} {
		conn, err := Dial(dir, channel, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c, err := remote.NewClient(conn, "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Call(t.Context(), nil, method, nil); err != nil {
			t.Errorf("%s: %v", method, err)
		}
		for _, other := range []string{"Shows", "MonitorRunning"} {
			if other != method && c.Call(t.Context(), nil, other, nil) == nil {
				t.Errorf("the line of %s answers %s", method, other)
			}
		}
		c.Close()
	}
}

type windowed struct{}

func (windowed) Shows() string { return "the window" }

// Two directories are two supervisions.
func TestADirectoryDoesNotAnswerForAnother(t *testing.T) {
	eng, srv := open(t, shortDir(t))
	defer eng.Close()
	defer srv.Close()
	if _, err := Dial(shortDir(t), Engine, time.Second); !errors.Is(err, ErrNone) {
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
	if l, err := listen(dir, Engine); err == nil {
		l.Close()
		t.Error("a file that is no socket was replaced")
	}
	if body, _ := os.ReadFile(path); string(body) != "mine" {
		t.Error("the file is gone")
	}
	if _, err := listen(filepath.Join(dir, strings.Repeat("long", 30)), Engine); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("a path no socket can have: %v", err)
	}
}
