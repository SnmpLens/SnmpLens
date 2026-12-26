package app

import (
	"os"
	"strings"
	"testing"

	"SnmpLens/pkg/notify"
)

// A backup is a file somebody else may have written: a program it brings is
// there to be read, and off.
func TestABackupBringsAProgramSwitchedOff(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src := newBackupApp(t)
	saved, err := (&Lifecycle{a: src}).SaveSink(notify.SinkConfig{}, notify.SinkConfig{Name: "Ticket", Kind: notify.SinkProgram, Enabled: true,
		Program: notify.ProgramConfig{Path: exe, Args: []string{"-test.run=^$"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.NotifySaveRoute(notify.Route{Name: "all", Enabled: true, SinkIDs: []string{saved.ID}}); err != nil {
		t.Fatal(err)
	}
	restore := func(a *App) (BackupRestoreResult, notify.SinkConfig) {
		t.Helper()
		sum, err := a.holdBackup("x.snmplens", exportFrom(t, src, false), "")
		if err != nil {
			t.Fatal(err)
		}
		res, err := a.BackupRestore(BackupRestoreRequest{Token: sum.Token})
		if err != nil {
			t.Fatal(err)
		}
		sinks, err := a.NotifyListSinks()
		if err != nil || len(sinks) != 1 {
			t.Fatalf("%d destinations, %v", len(sinks), err)
		}
		return res, sinks[0]
	}

	res, got := restore(newBackupApp(t))
	if got.Enabled || got.Program.Path != exe || len(got.Program.Args) != 1 {
		t.Errorf("restored %+v", got)
	}
	if res.Restored.Sinks != 1 || res.Restored.Routes != 1 || len(res.Problems) != 1 || !strings.Contains(res.Problems[0], "Ticket") {
		t.Errorf("said %+v", res)
	}

	// Over the very one it came from, nothing has to be read again.
	if res, got = restore(src); !got.Enabled || len(res.Problems) != 0 {
		t.Errorf("over itself: on %v, %v", got.Enabled, res.Problems)
	}
}
