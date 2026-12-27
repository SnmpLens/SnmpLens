package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/datadir"
)

// A change is there at once and in its file a moment later, the newest one
// alone, and whoever waits for it finds it there.
func TestAChangeWaitsForNoDisk(t *testing.T) {
	writeAside(t)
	a := &App{dataDir: t.TempDir()}
	path := filepath.Join(a.stateDir(), "settings.state")
	for _, theme := range []string{"dark", "light", "dark", "system"} {
		if err := a.setSetting(theme, "theme"); err != nil {
			t.Fatal(err)
		}
		if got := a.windowSettings().Theme; got != theme {
			t.Fatalf("set to %q, it is %q", theme, got)
		}
	}
	if err := a.files.settleAll(); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(path); err != nil || !strings.Contains(string(body), `"theme":"system"`) {
		t.Fatalf("the file holds %s, %v", body, err)
	}
	// What another process writes is seen: an agent's reads what the window
	// wrote.
	if err := datadir.Write(path, []byte(`{"theme":"light"}`)); err != nil {
		t.Fatal(err)
	}
	if got := a.windowSettings().Theme; got != "light" {
		t.Errorf("another process set it to light, it is %q", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := a.windowSettings().Theme; got != windowDefaults.Theme {
		t.Errorf("with its file gone it is %q", got)
	}
}

// What cannot be written is kept and said once, to whoever waits when somebody
// does, and is written once it can be.
func TestADocumentThatCannotBeWrittenIsKept(t *testing.T) {
	writeAside(t)
	desk := &saidDesk{}
	a := &App{dataDir: t.TempDir(), desk: desk}
	docs := a.documents()
	// A file where the directory should be.
	if err := os.WriteFile(a.stateDir(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.files.waited = map[string]int{filepath.Join(a.stateDir(), "snmplens_favorites.state"): 1}
	if err := docs.save("snmplens_favorites", "", `["1.3"]`); err != nil {
		t.Fatal(err)
	}
	if err := docs.settle("snmplens_favorites"); err == nil {
		t.Fatal("a write that failed said nothing")
	}
	if got := desk.names(); len(got) != 0 {
		t.Errorf("whoever waited was told, and so was the window: %v", got)
	}
	if err := docs.save("settings", "", `{"theme":"dark"}`); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(30 * time.Second); len(desk.names()) == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if got := desk.names(); len(got) != 1 || got[0] != documentFailed {
		t.Errorf("the window was told %v", got)
	}
	if got := a.windowSettings().Theme; got != "dark" {
		t.Errorf("the change is lost: %q", got)
	}
	if err := os.Remove(a.stateDir()); err != nil {
		t.Fatal(err)
	}
	if err := a.files.settleAll(); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"settings", "snmplens_favorites"} {
		if _, err := os.Stat(filepath.Join(a.stateDir(), key+stateFileSuffix)); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
}

// A target taken away loses what an agent was granted of it by the time the
// change is kept.
func TestAGrantGoesWithItsTarget(t *testing.T) {
	writeAside(t)
	a := &App{dataDir: t.TempDir()}
	if err := a.StateSave("settings", `{"targets":"10.0.0.1\n10.0.0.2"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Change(a.dataDir, func(acc *agent.Access) { acc.Targets = []string{"10.0.0.1", "10.0.0.2"} }); err != nil {
		t.Fatal(err)
	}
	if err := a.changeTargets(func(b *TargetBook) error { b.Remove("10.0.0.1"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := a.files.settleAll(); err != nil {
		t.Fatal(err)
	}
	if acc, err := agent.Load(a.dataDir); err != nil || len(acc.Targets) != 1 || acc.Targets[0] != "10.0.0.2" {
		t.Errorf("granted: %v, %v", acc.Targets, err)
	}
}

// saidDesk keeps the names of what it is told.
type saidDesk struct {
	NoDesktop
	mu   sync.Mutex
	said []string
}

func (d *saidDesk) Emit(name string, _ ...interface{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.said = append(d.said, name)
}

func (d *saidDesk) names() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.said...)
}

// writeAside has the documents written as the application writes them.
func writeAside(t *testing.T) {
	was := aside
	aside = func(write func()) { go write() }
	t.Cleanup(func() { aside = was })
}
