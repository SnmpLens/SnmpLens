package native

import (
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/snmp"
)

// fakeDebug is the client's debug log and the settings' reset.
type fakeDebug struct {
	debugMu sync.Mutex
	debugOn bool
	log     []snmp.DebugEntry
	reads   int
	removed []string
	forgot  int
}

func (f *fakeDebug) SnmpSetDebug(on bool) {
	f.debugMu.Lock()
	defer f.debugMu.Unlock()
	f.debugOn = on
}

func (f *fakeDebug) SnmpGetDebugLog() []snmp.DebugEntry {
	f.debugMu.Lock()
	defer f.debugMu.Unlock()
	f.reads++
	return append([]snmp.DebugEntry(nil), f.log...)
}

func (f *fakeDebug) SnmpClearDebugLog() {
	f.debugMu.Lock()
	defer f.debugMu.Unlock()
	f.log = nil
}

func (f *fakeDebug) StateRemove(key string) error {
	f.debugMu.Lock()
	defer f.debugMu.Unlock()
	f.removed = append(f.removed, key)
	return nil
}

func (f *fakeDebug) SettingsForgetKey() error {
	f.debugMu.Lock()
	defer f.debugMu.Unlock()
	f.forgot++
	return nil
}

func (f *fakeDebug) debugState() (on bool, reads int, removed []string, forgot int) {
	f.debugMu.Lock()
	defer f.debugMu.Unlock()
	return f.debugOn, f.reads, append([]string(nil), f.removed...), f.forgot
}

func TestTheDebugPanelReadsTheLogWhileItIsOn(t *testing.T) {
	defer func(d time.Duration) { debugEvery = d }(debugEvery)
	debugEvery = 10 * time.Millisecond
	s := newShell(t, 1280)
	s.app.fakeDebug.log = []snmp.DebugEntry{{Timestamp: "12:00:00.000", Message: "SENDING PACKET to 10.0.0.5"}}
	s.size.Y = 1400
	s.app.workstation()
	diagnosed(t, s)
	s.push(&s.u.settings.diagnostic.debug)
	if !s.u.debug.shown {
		t.Fatal("the button of the Diagnostic showed no panel")
	}
	s.frame()
	s.wants("They are shown under the pages, once the settings are closed.")
	s.u.settings.open = false // the dialog covers the panel
	s.frame()
	if on, reads, _, _ := s.app.fakeDebug.debugState(); on || reads != 0 {
		t.Fatalf("a panel just shown switched the log on (%v) or read it (%d)", on, reads)
	}
	s.push(&s.u.debug.toggle)
	s.settle("the log read", func() bool { return len(s.u.debug.entries) == 1 })
	s.settle("the log read again", func() bool { _, r, _, _ := s.app.fakeDebug.debugState(); return r >= 3 })
	if on, _, _, _ := s.app.fakeDebug.debugState(); !on {
		t.Error("Enable did not switch the client's debug log on")
	}
	if got := s.u.debugText(s.u.debug.entries[0].Message); got != "SENDING PACKET to 10.0.0.5" {
		t.Errorf("the message reads %q", got)
	}
	s.u.anon.on = true
	if got := s.u.debugText(s.u.debug.entries[0].Message); got != "SENDING PACKET to Device-1" {
		t.Errorf("in Anonymous Mode the message reads %q", got)
	}
	s.u.anon.on = false
	s.push(&s.u.debug.clear)
	if len(s.u.debug.entries) != 0 {
		t.Error("Clear left the entries shown")
	}
	// Hidden, it stops reading.
	s.push(&s.u.debug.hide)
	if s.u.debug.shown || s.u.debug.stop != nil {
		t.Fatal("the panel hidden still reads the log")
	}
	s.settle("the log left alone, once what was asked of it has come", func() bool {
		_, before, _, _ := s.app.fakeDebug.debugState()
		time.Sleep(10 * debugEvery)
		_, after, _, _ := s.app.fakeDebug.debugState()
		return after == before
	})
}

func TestResetAsksAndThenForgetsTheSettings(t *testing.T) {
	s := newShell(t, 1280)
	s.u.openSettings()
	s.frame()
	s.push(&s.u.settings.reset)
	if !s.u.settings.resetting {
		t.Fatal("Reset acted without asking")
	}
	s.push(&s.u.settings.resetNo)
	if _, _, removed, _ := s.app.fakeDebug.debugState(); s.u.settings.resetting || len(removed) != 0 {
		t.Fatal("Cancel reset the settings")
	}
	s.push(&s.u.settings.reset)
	s.push(&s.u.settings.resetYes)
	s.settle("the reset", func() bool { _, _, _, f := s.app.fakeDebug.debugState(); return f == 1 })
	s.settle("the reset said", func() bool {
		return strings.Contains(strings.Join(s.said, "\n"), "The settings are back to their defaults.")
	})
	if _, _, removed, _ := s.app.fakeDebug.debugState(); len(removed) != 1 || removed[0] != "settings" {
		t.Errorf("Reset removed %q, want the settings document", removed)
	}
	if s.u.settings.open {
		t.Error("the settings stayed open over what they no longer hold")
	}
}
