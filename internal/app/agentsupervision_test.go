package app

import (
	"context"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/localctl"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/sysvc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/secrets"
)

// socketDir is a directory whose path a socket's address can hold: macOS's
// temporary directories are most of the 104 bytes already.
func socketDir(t *testing.T) string {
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

// The window's own supervision answers the agent's process while the window is
// open, and there is nothing to ask once it is closed.
func TestAnOpenWindowAnswersTheAgent(t *testing.T) {
	if info, err := sysvc.Query(); err == nil && info.Installed {
		t.Skip("a SnmpLens service is installed on this machine")
	}
	dir := socketDir(t)
	sec, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{secrets: sec, dataDir: dir}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.5\n10.0.0.6\n10.0.0.7:1161\n10.0.0.7:1162"})
	_ = a.allowAgent(true)
	if err := a.grantAgent([]string{"10.0.0.5", "10.0.0.7:1161"}, true); err != nil {
		t.Fatal(err)
	}
	r := NewAgentReaders(dir).Now()
	ctx := context.Background()
	if _, err := r.Events(ctx, "", events.Filter{}); !errors.Is(err, ErrNoSupervision) {
		t.Errorf("before the window: %v", err)
	}
	a.startLink()
	for _, source := range []string{"10.0.0.5", "10.0.0.6"} {
		a.host.Journal(events.Event{Ts: "2026-12-22T10:00:00Z", Category: events.CategoryReachability, Kind: events.KindReachabilityDown,
			Severity: "major", Source: source, TitleKey: "k", Summary: source})
	}
	got, err := r.Events(ctx, "", events.Filter{})
	if err != nil || got.Total != 1 || got.Events[0].Target != "10.0.0.5" {
		t.Errorf("while it is open: %+v, %v", got, err)
	}
	// A trap names an address, and one a target that is not granted shares may
	// be that target's.
	for source, whose := range map[string]string{"10.0.0.5": "10.0.0.5", "10.0.0.7": ""} {
		a.host.Journal(events.Event{Ts: "2026-12-22T10:01:00Z", Category: events.CategoryTrap, Kind: events.KindTrapReceived,
			Severity: "minor", Source: source, TitleKey: "k", Summary: "trap"})
		got, err := r.Events(ctx, "", events.Filter{Categories: []string{events.CategoryTrap}})
		if err != nil || len(got.Events) == 0 || got.Events[0].Source != source || got.Events[0].Target != whose {
			t.Errorf("a trap from %s: %+v, %v", source, got, err)
		}
	}
	if err := a.grantAgent([]string{"10.0.0.5", "10.0.0.7:1161"}, false); err != nil {
		t.Fatal(err)
	}
	// Nothing granted is nothing, and not no condition.
	if got, err := r.Events(ctx, "", events.Filter{}); err != nil || got.Total != 0 || len(got.Events) != 0 {
		t.Errorf("with no target granted: %+v, %v", got, err)
	}
	a.stopLink()
	_ = a.grantAgent([]string{"10.0.0.5"}, true)
	if _, err := r.Sessions(ctx, ""); !errors.Is(err, ErrNoSupervision) {
		t.Errorf("after it closed: %v", err)
	}
}

// A supervision of another version is said to be one, not misread.
func TestAnotherVersionsSupervisionIsSaid(t *testing.T) {
	dir := socketDir(t)
	eng := engine.New(engine.Options{DataDir: dir})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	srv := remote.NewServer(eng, "v0.0.1-older")
	defer srv.Close()
	localctl.Serve(dir, srv)
	a := &App{dataDir: dir}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.5"})
	_ = a.allowAgent(true)
	_ = a.grantAgent([]string{"10.0.0.5"}, true)
	if _, err := NewAgentReaders(dir).Now().Sessions(context.Background(), ""); !errors.Is(err, ErrOtherVersion) {
		t.Errorf("another version: %v", err)
	}
}

func TestAPeriodIsCutInBucketsAPersonWouldChoose(t *testing.T) {
	for _, c := range []struct {
		span, interval time.Duration
		points         int
		want           time.Duration
	}{
		{24 * time.Hour, 30 * time.Second, 24, time.Hour},
		{24 * time.Hour, time.Minute, 200, 10 * time.Minute},
		{time.Hour, 5 * time.Minute, 200, 5 * time.Minute},
		{time.Minute, 5 * time.Second, 200, 5 * time.Second},
		{90 * 24 * time.Hour, time.Minute, 24, 4 * 24 * time.Hour},
		{time.Second, 500 * time.Millisecond, 200, time.Second},
	} {
		if got := bucketFor(c.span, c.interval, c.points); got != c.want {
			t.Errorf("%s in %d, read every %s: %s, want %s", c.span, c.points, c.interval, got, c.want)
		}
	}
}
