package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// settle draws frames until done says so, keeping what the window was told
// to say; it fails the test after two seconds.
func (s *shell) settle(what string, done func() bool) (said []string) {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	from := len(s.said)
	for {
		s.frame()
		if done() {
			return s.said[from:]
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("%s: still waiting", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// bench gives the shell's application three targets in two groups, a profile
// and two presets that can be bound.
func (s *shell) bench() {
	s.app.book = &app.TargetBook{
		List: []app.Target{
			{Address: "10.0.0.1", Label: "core", Enabled: true},
			{Address: "10.9.0.2", Enabled: true},
			{Address: "10.0.0.3", Enabled: false},
		},
		Groups:      []app.TargetGroup{{ID: "default", Name: "Default"}, {ID: "grp-1", Name: "Lab"}},
		Assignments: map[string]string{"10.0.0.3": "grp-1"},
		Profiles:    []app.ProfileRef{{ID: "p-ops1", Name: "Ops", Version: "v3"}},
	}
	s.app.presets = []preset.Info{
		{File: "linux.json", Name: "Linux server"},
		{File: "broken.json", Name: "Broken", Problems: 2},
		{File: "cisco.json", Name: "Cisco (IF-MIB)"},
	}
}

// The header's Target button opens the dialog on every group; Escape steps
// back one thing at a time, and the dialog last.
func TestTheTargetsOpenFromTheHeaderAndCloseStepByStep(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	for x := 60; x < 360 && !s.u.targets.open; x += 8 {
		s.click(x, headerHeight/2)
	}
	d := &s.u.targets
	if !d.open || d.group != "" || len(d.shown()) != 3 {
		t.Fatalf("open %v, group %q, shown %d", d.open, d.group, len(d.shown()))
	}
	// Modal: the tabs' shortcuts wait.
	s.press("3", key.ModShortcut)
	if tabs[s.u.tab.Selected].id != tabOperations {
		t.Error("Ctrl+3 changed the tab under the dialog")
	}
	d.importing, d.editing, d.naming = true, "10.0.0.1", true
	for _, step := range []func() bool{
		func() bool { return !d.importing && d.editing != "" },
		func() bool { return d.editing == "" && d.naming },
		func() bool { return !d.naming && d.open },
		func() bool { return !d.open },
	} {
		s.press(key.NameEscape, 0)
		if !step() {
			t.Fatalf("after Escape: importing %v, editing %q, naming %v, open %v", d.importing, d.editing, d.naming, d.open)
		}
	}
}

// Every part of the dialog lays out, wide and narrow, with the forms and a
// preset line open.
func TestTheTargetsDialogLaysOut(t *testing.T) {
	for _, width := range []int{1400, 700} {
		s := newShell(t, width)
		s.bench()
		s.u.openTargets(true)
		d := &s.u.targets
		s.settle("the presets", func() bool { return len(d.presets) == 2 })
		d.adding, d.naming = true, true
		d.identity = &app.DeviceIdentity{Vendor: "Cisco", SysDescr: "Cisco IOS\nSoftware", Matched: 1}
		d.status["10.0.0.1"], d.status["10.9.0.2"] = testPassed, testFailed
		s.u.openPresetRow("10.0.0.1")
		s.frame()
		d.importing = true
		s.frame()
		d.importing, d.question, d.questionCount = false, askDeleteShown, 3
		s.frame()
		if got := identityText(d.identity, s.u.tr, false); got != "Cisco — Cisco IOS Software  1 preset(s) match this equipment." {
			t.Errorf("identity %q", got)
		}
	}
}

// A preset with problems cannot be bound, so it is not offered.
func TestOnlyBindablePresetsAreOffered(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.u.openTargets(true)
	d := &s.u.targets
	s.settle("the presets", func() bool { return d.presets != nil })
	if len(d.presets) != 2 || d.presets[0].File != "linux.json" || d.presets[1].File != "cisco.json" {
		t.Errorf("offered %+v", d.presets)
	}
}

// Detect asks with the profile picked, and puts what claims the device
// first, chosen unless something was.
func TestDetectOffersWhatClaimsTheDevice(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.app.identity = app.DeviceIdentity{Vendor: "Cisco", Matched: 1, Presets: []preset.Info{
		{File: "cisco.json", Name: "Cisco (IF-MIB)"}, {File: "broken.json", Problems: 1}, {File: "linux.json", Name: "Linux server"},
	}}
	s.u.openTargets(true)
	d := &s.u.targets
	d.adding = true
	d.address.SetText(" 10.0.0.7 ")
	d.profile.Selected = 1
	s.u.identify()
	s.settle("the identification", func() bool { return d.identity != nil })
	if len(s.app.asked) != 1 || s.app.asked[0].Target != "10.0.0.7" || s.app.asked[0].Community != "publicp-ops1" {
		t.Errorf("asked %+v", s.app.asked)
	}
	if d.chosenPreset() != "cisco.json" || len(d.presets) != 2 {
		t.Errorf("chosen %q among %+v", d.chosenPreset(), d.presets)
	}
	// Chosen already, it stays chosen wherever it now is.
	d.preset.Selected = 2 // linux.json
	s.u.identify()
	s.settle("the identification", func() bool { return !d.identifying })
	if d.chosenPreset() != "linux.json" {
		t.Errorf("the choice moved to %q", d.chosenPreset())
	}
}

// The library read when the dialog opens may arrive after Detect has
// answered: Detect's order, and the preset it chose, stay.
func TestTheLibraryArrivingLateKeepsWhatDetectChose(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.app.slowLibrary = make(chan struct{})
	s.app.identity = app.DeviceIdentity{Vendor: "Cisco", Matched: 1, Presets: []preset.Info{
		{File: "cisco.json", Name: "Cisco (IF-MIB)"}, {File: "linux.json", Name: "Linux server"},
	}}
	s.u.openTargets(true)
	d := &s.u.targets
	d.adding = true
	d.address.SetText("10.0.0.7")
	s.u.identify()
	s.settle("the identification", func() bool { return d.identity != nil })
	close(s.app.slowLibrary)
	s.settle("the library", func() bool { return true })
	for range 20 {
		s.frame()
		time.Sleep(time.Millisecond)
	}
	if d.chosenPreset() != "cisco.json" || d.presets[0].File != "cisco.json" {
		t.Errorf("chosen %q among %+v", d.chosenPreset(), d.presets)
	}
}

// Adding writes the target into the group shown with the profile picked,
// then binds the preset chosen, and the Dashboard shows it.
func TestAddingATargetBindsItsPreset(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.u.openTargets(true)
	d := &s.u.targets
	s.settle("the presets", func() bool { return len(d.presets) == 2 })
	s.u.tab.Selected = indexOf(tabHistory)
	d.group, d.adding = "grp-1", true
	d.address.SetText("10.0.0.8")
	d.label.SetText("edge")
	d.profile.Selected = 1
	d.preset.Selected = 2 // cisco.json
	s.u.addTarget()
	b := s.app.book
	if i := slices.IndexFunc(b.List, func(t app.Target) bool { return t.Address == "10.0.0.8" }); i < 0 || b.List[i].Label != "edge" ||
		b.GroupOf("10.0.0.8") != "grp-1" || b.Profile("10.0.0.8") != "p-ops1" {
		t.Fatalf("written %+v, group %s, profile %s", b.List, b.GroupOf("10.0.0.8"), b.Profile("10.0.0.8"))
	}
	if d.adding || d.address.Text() != "" {
		t.Error("the form stayed open, or kept the address")
	}
	said := s.settle("the binding", func() bool { return !d.open })
	if !slices.Equal(s.app.bound, []string{"cisco.json@10.0.0.8"}) || tabs[s.u.tab.Selected].id != tabDashboard {
		t.Errorf("bound %v, tab %d", s.app.bound, s.u.tab.Selected)
	}
	if !slices.Contains(said, "10.0.0.8 is now polling its preset.") {
		t.Errorf("said %q", said)
	}
}

// An address the list holds is refused and said, and the list is as it was.
func TestATargetIsNotAddedTwice(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.u.openTargets(true)
	d := &s.u.targets
	d.adding = true
	d.address.SetText("10.0.0.1")
	s.u.addTarget()
	said := s.settle("the refusal", func() bool { return true })
	if len(s.app.book.List) != 3 || !slices.Contains(said, "10.0.0.1 already exists") || !d.adding {
		t.Errorf("list %d, said %q, adding %v", len(s.app.book.List), said, d.adding)
	}
}

// Test all tests the targets switched on, each with its own identifiers, and
// marks each row as it went.
func TestTestingMarksEachTarget(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.u.openTargets(true)
	d := &s.u.targets
	s.u.testTargets("10.0.0.1", "10.9.0.2")
	said := s.settle("the tests", func() bool {
		return d.status["10.0.0.1"] == testPassed && d.status["10.9.0.2"] == testFailed
	})
	said = append(said, s.settle("the last toast", func() bool { return true })...)
	if !slices.Contains(said, "10.0.0.1: Connection OK") || !slices.Contains(said, "10.9.0.2: request timeout") {
		t.Errorf("said %q", said)
	}
}

// Renaming carries the target's mark; deleting a group sends its targets to
// Default; deleting what is shown asks first.
func TestTheListIsChangedInPlace(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.u.openTargets(true)
	d := &s.u.targets
	d.status["10.0.0.1"] = testPassed
	d.editing = "10.0.0.1"
	d.editAddress.SetText("10.0.0.10")
	s.u.saveAddress()
	if d.editing != "" || s.app.book.List[0].Address != "10.0.0.10" || d.status["10.0.0.10"] != testPassed {
		t.Errorf("renamed: editing %q, list %+v, status %v", d.editing, s.app.book.List, d.status)
	}
	d.group = "grp-1"
	d.question, d.questionGroup = askDeleteGroup, "grp-1"
	s.frame()
	s.u.questionAnswered(true)
	if d.group != "" || len(s.app.book.Groups) != 1 || s.app.book.GroupOf("10.0.0.3") != "default" {
		t.Errorf("group deleted: shown %q, groups %+v", d.group, s.app.book.Groups)
	}
	d.question, d.doomed = askDeleteShown, []string{"10.0.0.10", "10.9.0.2"}
	s.u.questionAnswered(false)
	if len(s.app.book.List) != 3 || d.question != noQuestion {
		t.Error("Cancel deleted something")
	}
	d.question = askDeleteShown
	s.u.questionAnswered(true)
	if len(s.app.book.List) != 1 || s.app.book.List[0].Address != "10.0.0.3" {
		t.Errorf("left %+v", s.app.book.List)
	}
}

// The import adds every line it does not hold already into the group shown,
// and says how many.
func TestImportingAList(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.u.openTargets(true)
	d := &s.u.targets
	d.group, d.importing = "grp-1", true
	d.importText.SetText("10.0.0.1\n10.0.0.20 # spare\n\n10.0.0.21")
	said := s.u.importList()
	if d.importing || len(s.app.book.List) != 5 || s.app.book.GroupOf("10.0.0.20") != "grp-1" || said != "2 added, 1 skipped" {
		t.Errorf("importing %v, list %+v, said %q", d.importing, s.app.book.List, said)
	}
}

// The preset line says what is bound to the target already.
func TestThePresetLineSaysWhatIsBound(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	s.app.sessions = []storage.Session{
		{Targets: []string{"10.0.0.1"}, Preset: &storage.SessionPreset{File: "linux.json", Name: "Linux server"}},
		{Targets: []string{"10.0.0.1"}},
		{Targets: []string{"10.0.0.2"}, Preset: &storage.SessionPreset{File: "cisco.json"}},
	}
	s.u.openTargets(true)
	d := &s.u.targets
	s.u.openPresetRow("10.0.0.1")
	s.settle("the sessions", func() bool { return d.bound != nil })
	if strings.Join(d.bound, ",") != "Linux server" {
		t.Errorf("bound %q", d.bound)
	}
	s.u.openPresetRow("10.0.0.1")
	if d.presetFor != "" {
		t.Error("a second click did not close the line")
	}
}
