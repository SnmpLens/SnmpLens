package native

import (
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/storage"
)

// openDestinations opens the settings at the notifications.
func openDestinations(t *testing.T, s *shell) *notifyForm {
	t.Helper()
	s.press(",", key.ModShortcut)
	st := &s.u.settings
	st.nav.Selected = slices.IndexFunc(settingsSections, func(x struct{ id, key, icon string }) bool { return x.id == "notify" })
	f := &st.notify
	s.settle("the section", func() bool { return f.read && f.backend == "file" && len(f.deliveries) > 0 })
	return f
}

// A program is chosen, tried and saved, with an argument a line; what the test
// came to stays beside the fields.
func TestAProgramDestinationIsMade(t *testing.T) {
	s := newShell(t, 1400)
	s.app.ntPrograms = engine.ProgramRules{Supported: true}
	s.app.ntRun = engine.ProgramRun{Output: "ticket 42 opened", TookMs: 12}
	fd := &fakeDialogs{picked: []string{"/opt/noc/ticket.sh"}}
	s.u.files = fd
	f := openDestinations(t, s)

	s.push(&f.addProgram)
	e := f.sink
	if e == nil || e.base.Kind != notify.SinkProgram || e.program.timeout.Text() != "30" {
		t.Fatalf("a new one opens as %+v", e)
	}
	e.name.SetText("Ticket")
	s.push(&e.save)
	if f.sink == nil || !e.program.noPath {
		t.Fatal("saved with no program")
	}
	s.push(&e.program.browse)
	s.settle("the file chosen", func() bool { return e.program.path.Text() == "/opt/noc/ticket.sh" })
	e.program.args.SetText("--queue\r\nnetwork operations\n\n  indented\n")
	e.program.timeout.SetText("90")
	s.frame()
	if e.program.noPath {
		t.Error("chosen, it is still said to be missing")
	}
	s.push(&e.test)
	s.settle("the test", func() bool { return e.program.run != nil && f.testing == "" })
	s.wants("ticket 42 opened", s.u.tr.T("notify.program.testRan", "ms", int64(12)))

	s.push(&e.save)
	s.settle("saved", func() bool { return f.sink == nil && len(s.app.ntSaved) == 1 })
	got := s.app.ntSaved[0]
	want := notify.ProgramConfig{Path: "/opt/noc/ticket.sh", Args: []string{"--queue", "network operations", "  indented"}, TimeoutSec: 90}
	if !got.Program.Same(want) || got.Program.TimeoutSec != 90 || got.Kind != notify.SinkProgram || !got.Enabled || got.Secret != "" || got.Redact {
		t.Errorf("saved %+v", got)
	}
	if calls := s.app.ntCalls(); !slices.Contains(calls, "run /opt/noc/ticket.sh") || !slices.Contains(calls, "program saved") {
		t.Errorf("asked %q", calls)
	}
}

// The service takes programs from one folder, a program that would not run is
// said under its row, and what one printed is under its delivery.
func TestWhatAProgramMayDoIsSaid(t *testing.T) {
	s := newShell(t, 1400)
	s.app.ntPrograms = engine.ProgramRules{Supported: true, Folder: "/etc/snmplens/programs"}
	s.app.ntSinks = []notify.SinkConfig{{ID: "p", Name: "Ticket", Kind: notify.SinkProgram, Enabled: true,
		Program: notify.ProgramConfig{Path: "/home/me/ticket.sh"}, Refused: "it is not in the folder"}}
	f := openDestinations(t, s)
	s.settle("the destination", func() bool { return len(f.sinks) == 1 })
	s.wants("/home/me/ticket.sh", "it is not in the folder")

	f.deliveries = []storage.Delivery{
		{ID: 1, SinkID: "p", State: "sent", Attempts: 1, Output: "ticket 42 opened", CreatedAt: "2026-12-24T10:00:00Z"},
		{ID: 2, SinkID: "p", State: "dead", Attempts: 6, Output: "no route", LastError: "the program ended with code 3: no route", CreatedAt: "2026-12-24T10:01:00Z"},
	}
	s.frame()
	s.wants("ticket 42 opened", "the program ended with code 3: no route")
	if strings.Count(s.drawn(), "no route") != 1 {
		t.Error("the same words are there twice")
	}

	s.push(&f.rows["sink:p"].edit)
	s.wants(s.u.tr.T("notify.program.runsAsService", "folder", "/etc/snmplens/programs"))
}

// Where nothing can be run — a page, a sandbox — none is offered.
func TestNoProgramIsOfferedWhereNoneRuns(t *testing.T) {
	s := newShell(t, 1400)
	openDestinations(t, s)
	if strings.Contains(s.drawn(), "+ "+s.u.tr.T("notify.program.path")) {
		t.Error("offered")
	}
}
