package app

import (
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/vitals"
)

func TestWhatADirectoryKeeps(t *testing.T) {
	dir := t.TempDir()
	for path, size := range map[string]int{
		"monitoring.db": 1000, "monitoring.db-wal": 500, "monitoring.db.before-service-20261224-101010": 70,
		"mibs/IF-MIB": 30, "mibs/IP-MIB": 20, "mib-index/index.gz": 400, "mib-backups/IF-MIB.1.bak": 9,
		"backups/a.zip": 80, "state/settings.state": 7, "sinks.secrets": 3,
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, path), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	k := keptIn(dir)
	if k.Bytes != 2119 || k.Measures.Bytes != 1500 || k.MIBs.Bytes != 450 || k.Modules != 2 || k.Backups.Bytes != 159 || k.Other.Bytes != 10 || k.Partial || k.Unread {
		t.Errorf("%+v", k)
	}
	size, free := uint64(5000), uint64(9)
	if w := k.with(&engine.Work{Dir: dir, Kept: &size, Free: &free}); w.Bytes != 2119 || *w.Free != 9 {
		t.Errorf("the window's own supervision is counted twice: %+v", w)
	}
	if w := k.with(&engine.Work{Dir: t.TempDir(), Kept: &size}); w.Bytes != 7119 || w.Measures.Bytes != 6500 {
		t.Errorf("a service's is not counted: %+v", w)
	}
	if k := keptIn(filepath.Join(dir, "nothing")); !k.Unread || k.Bytes != 0 {
		t.Errorf("a directory that is not there: %+v", k)
	}
}

// The whole of it on a window that holds secrets: nothing of them is in the text, nothing is
// written by looking, and what is said is what there is.
func TestTheDiagnosticOfAWindow(t *testing.T) {
	a := newLiveApp(t)
	l := &Lifecycle{a: a.App}
	// Once the secrets are open: macOS looks for the Keychain in the home directory, and asks in
	// a dialog where there is none.
	home := filepath.Dir(a.dataDir)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	secrets := map[string]any{
		"targets":   "10.20.30.40 # Paris core\n10.20.30.41",
		"community": "a-community",
		"v3":        map[string]any{"User": "ops-ro", "AuthPass": "auth-phrase", "PrivPass": "priv-phrase"},
		"polling":   map[string]any{"retentionDays": 45},
	}
	saveSettings(t, a.App, secrets)
	list := func() string {
		var b strings.Builder
		_ = filepath.WalkDir(a.dataDir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil
			}
			if info, err := e.Info(); err == nil {
				fmt.Fprintln(&b, path, info.Size(), info.ModTime())
			}
			return nil
		})
		return b.String()
	}
	if err := a.files.settleAll(); err != nil {
		t.Fatal(err)
	}
	was := list()
	var m vitals.Meter
	m.Add(l.Vitals())
	time.Sleep(50 * time.Millisecond)
	m.Add(l.Vitals())
	d := l.Diagnosis()
	said := d.Report(m.Costs())
	if is := list(); is != was {
		t.Errorf("looking at it wrote something:\n%s\n%s", was, is)
	}
	if d.Work == nil || d.Why != "" || d.Kept.Bytes == 0 || d.Kept.Days != 45 || d.Elsewhere {
		t.Errorf("%+v", d)
	}
	for _, s := range []string{"10.20.30", "Paris", "a-community", "ops-ro", "auth-phrase", "priv-phrase", home} {
		if strings.Contains(said, s) {
			t.Errorf("%q is in what is copied:\n%s", s, said)
		}
	}
	for _, s := range []string{"SnmpLens ", "Processes", "Computer", "Supervision", "0 devices", "Kept", "readings are kept 45 days", " in " + filepath.Join("~", "SnmpLens")} {
		if !strings.Contains(said, s) {
			t.Errorf("%q is not in it:\n%s", s, said)
		}
	}
}

func TestTheTextThatIsCopied(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	n := func(v uint64) *uint64 { return &v }
	now := time.Date(2027, 1, 1, 22, 14, 0, 0, time.UTC)
	since := func(d time.Duration) *int64 { v := now.Add(-d).UnixMilli(); return &v }
	d := Diagnosis{
		Work: &engine.Work{Load: monitor.Load{Sessions: 30, Late: 1, Devices: 27, PerMinute: 1196.6}, Traps: 12, Listening: true, Held: 3},
		Kept: Kept{Dir: "/srv/lens", Bytes: 2 << 30, Measures: vitals.Part{Bytes: 18 << 28}, MIBs: vitals.Part{Bytes: 212 << 20}, Modules: 1459,
			Backups: vitals.Part{Unread: true}, Other: vitals.Part{Bytes: 33 << 20}, Partial: true, Free: n(76 << 30), Days: 30},
	}
	c := vitals.Costs{Since: now.Add(-3 * time.Minute), At: now, Busy: f(34), Machine: vitals.Machine{Cores: 12, Used: n(21 << 30), Memory: n(30 << 30)},
		Rows: []vitals.Row{
			{Mode: vitals.Window, PIDs: []int{48213}, Started: since(134 * time.Minute), Share: f(1.24), Peak: f(9.8), Average: f(0.9), Memory: n(212 << 20), PeakMemory: n(240 << 20)},
			{Mode: vitals.Service, PIDs: []int{0}},
			{Mode: vitals.Agent, PIDs: []int{7, 9, 12}, Started: since(31 * time.Hour), Share: f(0), Peak: f(0.1), Average: f(0), Memory: n(27 << 20), PeakMemory: n(27 << 20)},
		},
		Total: &vitals.Row{PIDs: []int{48213, 0, 7, 9, 12}},
	}
	said := d.Report(c)
	for _, s := range []string{
		"Measured for 3m0s, until 2027-01-01 22:14 UTC\n",
		"Processes        up       cpu      peak     average  memory    peak\n",
		"  window         2h14m    1.2 %    9.8 %    0.9 %    212 MiB   240 MiB\n",
		"  service        unknown  unknown  unknown  unknown  unknown   unknown\n",
		"  mcp, 3         1d7h     0.0 %    0.1 %    0.0 %    27 MiB    27 MiB\n",
		"  all                     unknown  unknown  unknown  unknown   unknown\n",
		"Computer         12 cores (100 % is all of them)\n                 cpu 34.0 %, memory 21 GiB of 30 GiB\n",
		"Supervision      27 devices, 1197 values a minute, 1 of 30 sessions late\n",
		"                 12 traps in the last hour, 0 alerts to send, 3 held by their rule\n",
		"Kept             more than 2 GiB in " + filepath.FromSlash("/srv/lens") + ", 76 GiB free\n",
		"                 database 4.5 GiB, MIBs 212 MiB (1459 files)\n                 backups unknown, other 33 MiB\n",
		"                 readings are kept 30 days\n",
	} {
		if !strings.Contains(said, s) {
			t.Errorf("%q is not in\n%s", s, said)
		}
	}
	if regexp.MustCompile(`(?m)[ \t]+$`).MatchString(said) {
		t.Errorf("a line ends with a space:\n%q", said)
	}
	for what, d := range map[string]Diagnosis{"a server's": {Elsewhere: true}, "unknown, in": {Kept: Kept{Unread: true, Dir: "/srv"}}, "not listening for traps": {Work: &engine.Work{}}, "for ever": {}} {
		if said := d.Report(vitals.Costs{Machine: vitals.Machine{Cores: 2}}); !strings.Contains(said, what) || strings.Contains(said, "Processes") || !strings.Contains(said, "cpu unknown, memory unknown") {
			t.Errorf("%q is not in\n%s", what, said)
		}
	}
}

func TestAPathHasNobodysName(t *testing.T) {
	home := filepath.Join(t.TempDir(), "ada")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for path, want := range map[string]string{
		filepath.Join(home, ".config", "SnmpLens"): filepath.Join("~", ".config", "SnmpLens"), home: "~",
		home + "-other": home + "-other",
	} {
		if got := without(path); got != want {
			t.Errorf("%s is written %s, not %s", path, got, want)
		}
	}
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	name := u.Username[strings.LastIndex(u.Username, `\`)+1:]
	root := filepath.VolumeName(home) + string(filepath.Separator)
	if got := without(filepath.Join(root, "data", name, "lens")); got != filepath.Join(root, "data", "…", "lens") {
		t.Errorf("the account's name is in %s", got)
	}
}
