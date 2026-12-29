package native

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// settle draws frames until done says so, keeping what the window was told
// to say; it fails the test after half a minute, which only a test that fails waits.
func (s *shell) settle(what string, done func() bool) (said []string) {
	s.t.Helper()
	return s.settleIn(30*time.Second, what, done)
}

func (s *shell) settleIn(most time.Duration, what string, done func() bool) (said []string) {
	s.t.Helper()
	deadline := time.Now().Add(most)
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

// openedTargets is the window over the bench, its presets read.
func openedTargets(t *testing.T, width int) (*shell, *targetsDialog) {
	t.Helper()
	s := newShell(t, width)
	// Tall enough for the whole of a panel: what is out of its view is not
	// laid out, nor read.
	s.size.Y = 1300
	s.bench()
	s.u.m.started = true
	s.u.openTargets(true)
	d := &s.u.targets
	s.settle("the presets", func() bool { return len(d.presets) == 2 })
	s.frame()
	return s, d
}

// shown are the addresses the table lists, in its order.
func (d *targetsDialog) shown() []string {
	var out []string
	for _, r := range d.table.Rows() {
		out = append(out, d.rows[r].Address)
	}
	return out
}

// row clicks the row of a target: on its box, or on its name.
func (s *shell) row(address string, box bool) {
	s.t.Helper()
	i := slices.Index(s.u.targets.shown(), address)
	if i < 0 {
		s.t.Fatalf("%s is not in the table: %v", address, s.u.targets.shown())
	}
	x := 24 + targetsSide + 1 + targetColumns[colTick]
	if box {
		x -= targetColumns[colTick] / 2
	} else {
		x += targetColumns[colState] + 20
	}
	s.click(x, 125+29*i)
	s.frame()
}

func (s *shell) target(address string) app.Target {
	s.t.Helper()
	i := slices.IndexFunc(s.app.book.List, func(t app.Target) bool { return t.Address == address })
	if i < 0 {
		s.t.Fatalf("%s is not in the list: %+v", address, s.app.book.List)
	}
	return s.app.book.List[i]
}

// write types a text in a field of the panel and leaves it.
func (s *shell) write(ed *widget.Editor, text string) {
	s.gtx.Execute(key.FocusCmd{Tag: ed})
	s.frame()
	ed.SetText(text)
	s.frame()
	s.gtx.Execute(key.FocusCmd{Tag: &s.u.targets.table})
	s.frame()
	s.frame()
}

// The header's Target button opens the window on every target; it is modal, and
// Escape steps back one thing at a time, the window last.
func TestTheTargetsOpenFromTheHeaderAndCloseStepByStep(t *testing.T) {
	s := newShell(t, 1400)
	s.bench()
	d := &s.u.targets
	for x := 60; x < 360 && !d.open; x += 8 {
		s.click(x, headerHeight/2)
	}
	s.frame()
	if !d.open || !slices.Equal(d.shown(), []string{"10.0.0.1", "10.0.0.3", "10.9.0.2"}) || d.at != "10.0.0.1" {
		t.Fatalf("open %v, shown %v, on %q", d.open, d.shown(), d.at)
	}
	s.press("3", key.ModShortcut)
	if tabs[s.u.tab.Selected].id != tabOperations {
		t.Error("Ctrl+3 changed the tab under the window")
	}
	d.table.Tick("10.0.0.1", "10.0.0.3")
	d.naming, d.adding = true, true
	d.overridesFor = "10.0.0.1"
	d.question = &targetQuestion{doomed: []string{"10.0.0.1"}}
	for i, done := range []func() bool{
		func() bool { return d.question == nil && d.overridesFor != "" },
		func() bool { return d.overridesFor == "" && d.adding },
		func() bool { return !d.adding && d.naming },
		func() bool { return !d.naming && d.table.Ticks() == 2 },
		func() bool { return d.table.Ticks() == 0 && d.open },
		func() bool { return !d.open },
	} {
		s.press(key.NameEscape, 0)
		if !done() {
			t.Fatalf("Escape %d: question %v, form %q, adding %v, naming %v, ticks %d, open %v",
				i, d.question, d.overridesFor, d.adding, d.naming, d.table.Ticks(), d.open)
		}
	}
	if len(s.app.book.List) != 3 {
		t.Error("Escape changed the list")
	}
}

// Every state of the window lays out at every width: three columns, two, and
// the panel over the table.
func TestTheTargetsWindowLaysOut(t *testing.T) {
	for _, width := range []int{1400, 900, 700, 380} {
		s, d := openedTargets(t, width)
		s.app.book.SetPlace("10.0.0.1", app.TargetPlace{Site: "Lyon", Rack: "1", Unit: "38"})
		s.u.readTargets(s.app.book)
		s.frame()
		if d.over != (width < targetsTwo+48) {
			t.Errorf("%d: the panel over the table: %v", width, d.over)
		}
		for _, c := range []int{colTick, colState, colName, colAddress} {
			if !slices.Contains(d.cols, c) {
				t.Errorf("%d: column %d is gone: %v", width, c, d.cols)
			}
		}
		d.showing = true
		s.frame()
		d.one.picking = true
		s.frame()
		s.u.openOverrides(s.target("10.0.0.1"), -1)
		s.settle("the form", func() bool { return d.overridesFor != "" })
		d.overridesFor = ""
		d.table.Tick("10.0.0.1", "10.0.0.3")
		s.frame()
		s.wants("2 targets chosen", "Apply to the 2")
		s.u.startAdding()
		s.frame()
		s.wants("Add targets")
		d.question = &targetQuestion{group: "grp-1"}
		s.frame()
		s.wants("Delete this group?")
	}
}

// A click opens a target without choosing it, and a box chooses it: the panel
// is about those chosen from the second one on.
func TestAClickOpensAndABoxChooses(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.row("10.9.0.2", false)
	if d.at != "10.9.0.2" || d.table.Ticks() != 0 || d.several() {
		t.Fatalf("a click: on %q, %d ticked", d.at, d.table.Ticks())
	}
	s.row("10.0.0.1", true)
	if d.at != "10.0.0.1" || d.table.Ticks() != 1 || d.several() {
		t.Fatalf("one box: on %q, %d ticked", d.at, d.table.Ticks())
	}
	// A click elsewhere is about that row, and lets go of those chosen.
	s.row("10.0.0.3", false)
	if d.at != "10.0.0.3" || d.table.Ticks() != 0 {
		t.Fatalf("a click beside a box: on %q, %d ticked", d.at, d.table.Ticks())
	}
	s.row("10.0.0.1", true)
	s.row("10.9.0.2", true)
	if !d.several() || !slices.Equal(targetAddresses(d.chosen()), []string{"10.0.0.1", "10.9.0.2"}) {
		t.Fatalf("two boxes: %v", d.chosen())
	}
	s.wants("2 targets chosen", "2 chosen of 3")
	s.push(clickAt(&d.many.chips, "10.0.0.1"))
	s.frame()
	if d.several() || d.at != "10.9.0.2" {
		t.Errorf("one chip taken away: %d ticked, on %q", d.table.Ticks(), d.at)
	}
}

// The left column counts and filters by group, by state and by site; what is no
// longer there goes back to all of them.
func TestTheListsOfTheLeftNarrowTheTable(t *testing.T) {
	s, d := openedTargets(t, 1400)
	if d.tally.placed(3) || strings.Contains(s.drawn(), "Sites") {
		t.Error("sites are listed before one is named")
	}
	s.app.book.SetPlace("10.0.0.1", app.TargetPlace{Site: "Lyon"})
	s.app.book.SetPlace("10.9.0.2", app.TargetPlace{Site: "lyon", Rack: "2"})
	s.u.checks = map[string]*targetCheck{"10.9.0.2": {TargetCheck: app.TargetCheck{At: time.Now(), Error: "request timeout"}}}
	s.u.readTargets(s.app.book)
	s.frame()
	s.wants("Sites", "Lyon", "No location yet")
	for _, c := range []struct {
		look targetScope
		want []string
	}{
		{targetScope{scopeGroup, "grp-1"}, []string{"10.0.0.3"}},
		{targetScope{kind: scopeSilent}, []string{"10.9.0.2"}},
		{targetScope{kind: scopeUntested}, []string{"10.0.0.1"}},
		{targetScope{kind: scopeOff}, []string{"10.0.0.3"}},
		{targetScope{scopeSite, "Lyon"}, []string{"10.0.0.1", "10.9.0.2"}},
		{targetScope{kind: scopeUnplaced}, []string{"10.0.0.3"}},
		{targetScope{}, []string{"10.0.0.1", "10.0.0.3", "10.9.0.2"}},
	} {
		s.push(d.lines[c.look])
		s.frame()
		if d.scope != c.look || !slices.Equal(d.shown(), c.want) {
			t.Errorf("%+v shows %v, want %v", c.look, d.shown(), c.want)
		}
	}
	// What is typed is looked for in the place too.
	d.table.Search.SetText("rack 2")
	s.frame()
	if !slices.Equal(d.shown(), []string{"10.9.0.2"}) {
		t.Errorf("a search by rack: %v", d.shown())
	}
	d.table.Search.SetText("")
	s.push(d.lines[targetScope{scopeSite, "Lyon"}])
	s.app.book.SetPlace("10.0.0.1", app.TargetPlace{})
	s.app.book.SetPlace("10.9.0.2", app.TargetPlace{})
	s.u.readTargets(s.app.book)
	s.frame()
	if d.scope != (targetScope{}) || len(d.shown()) != 3 {
		t.Errorf("a site nobody names any more is still shown: %+v", d.scope)
	}
}

// A group is made, renamed and deleted from the left column; its targets go to
// Default.
func TestGroupsAreNamedInTheirPlace(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.push(&d.newGroup)
	d.groupName.SetText("  Racks ")
	s.push(&d.groupOK)
	s.frame()
	made := s.app.book.Groups[len(s.app.book.Groups)-1]
	if made.Name != "Racks" || d.scope != (targetScope{scopeGroup, made.ID}) || d.naming {
		t.Fatalf("made %+v, shown %+v", made, d.scope)
	}
	s.push(d.lines[targetScope{scopeGroup, "grp-1"}])
	s.frame()
	s.push(&d.editGroup)
	if d.renaming != "grp-1" || d.groupName.Text() != "Lab" {
		t.Fatalf("renaming %q %q", d.renaming, d.groupName.Text())
	}
	d.groupName.SetText("Bench")
	s.push(&d.groupOK)
	if s.app.book.Groups[1].Name != "Bench" {
		t.Errorf("groups %+v", s.app.book.Groups)
	}
	s.frame()
	s.push(&d.dropGroup)
	s.push(&d.no)
	if len(s.app.book.Groups) != 3 || d.question != nil {
		t.Fatal("Cancel deleted the group")
	}
	s.push(&d.dropGroup)
	s.push(&d.yes)
	s.frame()
	if len(s.app.book.Groups) != 2 || s.app.book.GroupOf("10.0.0.3") != "default" || d.scope != (targetScope{}) {
		t.Errorf("left %+v, shown %+v", s.app.book.Groups, d.scope)
	}
}

// What is typed in the panel is written when its field is left, and never
// before; a new address carries what the window knows of the target.
func TestAPanelIsWrittenFieldByField(t *testing.T) {
	s, d := openedTargets(t, 1400)
	p := &d.one
	s.gtx.Execute(key.FocusCmd{Tag: &p.name})
	s.frame()
	p.name.SetText("core-1")
	s.frame()
	if s.target("10.0.0.1").Label != "core" {
		t.Error("a field being typed in is written already")
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if p.name.Text() != "core" || !d.open {
		t.Errorf("Escape left %q in the field, open %v", p.name.Text(), d.open)
	}
	s.write(&p.name, "core-1")
	s.write(&p.place.eds[placeSite], "Lyon")
	s.write(&p.place.eds[placeUnit], "38")
	if s.target("10.0.0.1").Label != "core-1" || s.app.book.Place("10.0.0.1") != (app.TargetPlace{Site: "Lyon", Unit: "38"}) {
		t.Errorf("written %+v, place %+v", s.target("10.0.0.1"), s.app.book.Place("10.0.0.1"))
	}

	// Going to another target keeps what was typed of this one, and what is
	// typed there is not this one's.
	s.gtx.Execute(key.FocusCmd{Tag: &p.name})
	s.frame()
	p.name.SetText("core-2")
	s.row("10.9.0.2", false)
	if s.target("10.0.0.1").Label != "core-2" || s.target("10.9.0.2").Label != "" || p.name.Text() != "" {
		t.Errorf("list %+v, field %q", s.app.book.List, p.name.Text())
	}
	s.row("10.0.0.1", false)

	d.table.Tick("10.0.0.1")
	s.u.operateOn("10.0.0.1", "core-2")
	s.u.tab.Selected = 0
	s.write(&p.address, "10.0.0.10")
	if s.target("10.0.0.10").Label != "core-2" || d.at != "10.0.0.10" || !d.table.Ticked("10.0.0.10") || d.table.Ticks() != 1 ||
		s.u.ops.only != "10.0.0.10" || s.app.book.Place("10.0.0.10").Site != "Lyon" {
		t.Errorf("renamed: on %q, %d ticked, operations on %q", d.at, d.table.Ticks(), s.u.ops.only)
	}
	for text, want := range map[string]string{"10.9.0.2": "10.9.0.2 already exists", "not an address": "not an address is no address or host name"} {
		from := len(s.said)
		s.write(&p.address, text)
		if !slices.Contains(s.said[from:], want) || p.address.Text() != "10.0.0.10" || len(s.app.book.List) != 3 {
			t.Errorf("%q: said %q, the field has %q", text, s.said[from:], p.address.Text())
		}
	}
}

// What a register of assets calls a target is written in its panel, then it has a column,
// is found by it, and is in the list written out.
func TestATargetIsFoundByItsAssetID(t *testing.T) {
	s, d := openedTargets(t, 1500)
	if slices.Contains(d.cols, colAsset) {
		t.Error("a column nobody has anything in")
	}
	s.write(&d.one.asset, " INV-0042 ")
	s.app.book.SetPlace("10.0.0.1", app.TargetPlace{Site: "Lyon", Notes: `=1+1`})
	s.u.readTargets(s.app.book)
	s.frame()
	if s.app.book.Asset("10.0.0.1") != "INV-0042" || !slices.Contains(d.cols, colAsset) || !strings.Contains(s.drawn(), "INV-0042") {
		t.Fatalf("written %q, columns %v", s.app.book.Asset("10.0.0.1"), d.cols)
	}
	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "targets.csv")}
	s.u.files = fd
	saved := func() string {
		t.Helper()
		_ = os.Remove(fd.path)
		s.push(&d.csv)
		var data []byte
		s.settle("saved", func() bool { data, _ = os.ReadFile(fd.path); return len(data) > 0 })
		return string(data)
	}
	if all := saved(); strings.Count(all, "\n") != 3 || !strings.HasPrefix(all, "name,address,enabled,") || !strings.Contains(all, ",Lyon,,,,,,INV-0042,'=1+1") {
		t.Errorf("the whole list:\n%s", all)
	}
	d.table.Search.SetText("inv-0042")
	s.frame()
	if !slices.Equal(d.shown(), []string{"10.0.0.1"}) {
		t.Errorf("found %v", d.shown())
	}
	if found := saved(); strings.Count(found, "\n") != 1 || !strings.Contains(found, "INV-0042") {
		t.Errorf("what is found:\n%s", found)
	}
	s.u.anon.on = true
	s.u.readTargets(s.app.book)
	d.table.Search.SetText("")
	s.frame()
	if all := saved() + s.drawn(); strings.Contains(all, "INV-0042") || strings.Contains(all, "10.0.0.1,") || strings.Contains(all, "core") {
		t.Errorf("Anonymous Mode names it:\n%s", all)
	}
}

// The values other targets have are offered under the field being typed in:
// those of the same site, and never in Anonymous Mode.
func TestThePlacesOfOthersAreOffered(t *testing.T) {
	s, d := openedTargets(t, 1400)
	b := s.app.book
	b.SetPlace("10.0.0.1", app.TargetPlace{Site: "Lyon"})
	b.SetPlace("10.0.0.3", app.TargetPlace{Site: "Lyon", Room: "Network room"})
	b.SetPlace("10.9.0.2", app.TargetPlace{Site: "Paris", Room: "Basement"})
	s.u.readTargets(b)
	s.frame()
	p := &d.one
	s.gtx.Execute(key.FocusCmd{Tag: &p.place.eds[placeRoom]})
	s.frame()
	s.frame()
	if p.place.chips["Network room"] == nil || p.place.chips["Basement"] != nil {
		t.Fatalf("offered in Lyon: %v", slices.Collect(maps.Keys(p.place.chips)))
	}
	s.push(p.place.chips["Network room"])
	s.frame()
	if b := s.app.book; b.Place("10.0.0.1").Room != "Network room" || !s.gtx.Focused(&p.place.eds[placeRoom]) {
		t.Errorf("pressed: %+v", b.Place("10.0.0.1"))
	}
	s.gtx.Execute(key.FocusCmd{Tag: &p.place.eds[placeSite]})
	s.frame()
	p.place.eds[placeSite].SetText("p")
	s.frame()
	if got := d.placesLike(&p.place, placeSite); !slices.Equal(got, []string{"Paris"}) {
		t.Errorf("sites holding p: %v", got)
	}
	s.u.anon.on = true
	s.frame()
	if strings.Contains(s.drawn(), "Paris") {
		t.Error("a site is offered in Anonymous Mode")
	}
}

// The identifiers are given at once, but for a target with its own: those would
// be lost, so the form opens on the choice and Save decides.
func TestIdentifiersAreChosenInThePanel(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.u.checks = map[string]*targetCheck{"10.0.0.1": {TargetCheck: app.TargetCheck{Took: time.Millisecond}}}
	s.u.chooseAccess(s.target("10.0.0.1"), 1)
	s.frame()
	if s.app.book.Profile("10.0.0.1") != "p-ops1" || s.u.checks["10.0.0.1"] != nil || d.overridesFor != "" {
		t.Errorf("a profile: %q, check %v", s.app.book.Profile("10.0.0.1"), s.u.checks["10.0.0.1"])
	}
	s.wants("Ops · v3")
	s.u.chooseAccess(s.target("10.0.0.1"), 0)
	if s.app.book.Profile("10.0.0.1") != "" {
		t.Error("the defaults were not given back")
	}
	s.app.defaults.Profiles = []app.CredentialProfile{{ID: "p-ops1", Name: "Ops", Version: "v3"}}
	s.u.chooseAccess(s.target("10.0.0.1"), 2)
	s.settle("the form", func() bool { return d.overridesFor == "10.0.0.1" })
	if !d.ov.custom() || s.app.book.Profile("10.0.0.1") != "" {
		t.Errorf("its own: identity %d", d.ov.identity.Selected)
	}
	s.push(&d.ov.cancel)
	if d.overridesFor != "" {
		t.Error("Cancel left the form open")
	}
	// Opened for a target that is no longer the one shown, it does not open.
	s.u.openOverrides(s.target("10.0.0.1"), -1)
	s.u.openTarget("10.9.0.2")
	s.settle("nothing", func() bool { return true })
	time.Sleep(20 * time.Millisecond)
	s.frame()
	if d.overridesFor != "" {
		t.Errorf("the form of another target opened: %q", d.overridesFor)
	}
}

// Test all asks those switched on, several at once; each says what came of it,
// and one sentence counts them.
func TestTestingSaysWhatEachAnswered(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.app.slowCheck = make(chan struct{})
	s.push(&d.testAll)
	s.frame()
	if s.u.tests.total != 2 || s.u.stateOf(s.target("10.0.0.1")) != targetAsked {
		t.Fatalf("asked %+v", s.u.tests)
	}
	s.wants("Testing: 0 of 2", "Asking…")
	close(s.app.slowCheck)
	from := len(s.said)
	s.settle("the tests", func() bool { return s.u.tests.total == 0 && len(s.said) > from })
	if !slices.Contains(s.said[from:], "1 answering, 1 not") {
		t.Errorf("said %q", s.said[from:])
	}
	s.frame()
	s.wants("Answers in 12 ms, tested at 14:32", "The device declares: “rack A1”", "12 ms", "silent")
	s.row("10.9.0.2", false)
	s.wants("Did not answer at 14:32: request timeout")
	// Sorted by state, those that do not answer come first.
	d.table.Sort.Col = slices.Index(d.cols, colState)
	d.version++
	s.frame()
	if got := d.shown(); !slices.Equal(got, []string{"10.9.0.2", "10.0.0.1", "10.0.0.3"}) {
		t.Errorf("by state: %v", got)
	}
}

// Only what is filled in is written, to all of those ticked, when Apply is
// pressed; a number out of bounds holds it back.
func TestSeveralTargetsAreChangedTogether(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.app.book.SetPlace("10.0.0.1", app.TargetPlace{Site: "Paris", Room: "2"})
	d.table.Tick("10.0.0.1", "10.9.0.2")
	s.frame()
	p := &d.many
	if _, some, _ := p.change(d.book); some {
		t.Error("an empty form changes something")
	}
	p.port.SetText("70000")
	if _, _, ok := p.change(d.book); ok {
		t.Error("port 70000 is accepted")
	}
	p.port.SetText("1161")
	p.group.Selected, p.access.Selected, p.preset.Selected = 2, 2, 1
	p.place.eds[placeSite].SetText("Lyon")
	s.frame()
	if s.app.book.GroupOf("10.0.0.1") != "default" {
		t.Error("written before Apply")
	}
	s.push(&p.apply)
	s.settle("the bindings", func() bool { return !d.binding && len(s.app.bound) == 2 })
	for _, a := range []string{"10.0.0.1", "10.9.0.2"} {
		if b := s.app.book; b.GroupOf(a) != "grp-1" || b.Profile(a) != "p-ops1" || b.Access(a).Port != 1161 || b.Access(a).Timeout != 5 || b.Place(a).Site != "Lyon" {
			t.Errorf("%s: %+v, place %+v", a, b.Access(a), b.Place(a))
		}
	}
	if s.app.book.Place("10.0.0.1").Room != "2" {
		t.Error("a field left empty was written")
	}
	if !slices.Equal(s.app.bound, []string{"linux.json@10.0.0.1", "linux.json@10.9.0.2"}) || !slices.Contains(s.said, "2 targets changed") {
		t.Errorf("bound %v, said %q", s.app.bound, s.said)
	}
	if _, some, _ := p.change(d.book); some || d.table.Ticks() != 2 {
		t.Error("the form kept what it wrote, or the boxes were cleared")
	}
	s.push(&p.off)
	if s.target("10.0.0.1").Enabled || s.target("10.9.0.2").Enabled {
		t.Error("Disable left one on")
	}
	s.push(&p.del)
	s.push(&d.no)
	if len(s.app.book.List) != 3 {
		t.Fatal("Cancel deleted something")
	}
	s.push(&p.del)
	s.push(&d.yes)
	s.frame()
	if len(s.app.book.List) != 1 || d.table.Ticks() != 0 || d.at != "10.0.0.3" {
		t.Errorf("left %+v, on %q", s.app.book.List, d.at)
	}
}

// The addresses typed are asked with every identifier kept; each is added with
// the one it accepted, the name it gives and the preset that claims it, in the
// group and with the place chosen for all.
func TestAddingWhatWasDetected(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.app.there = map[string]app.FoundTarget{
		"10.0.0.7": {DiscoveryResult: snmp.DiscoveryResult{Reachable: true, SysName: "edge", SysDescr: "Cisco IOS\nSoftware", Credential: "p-ops1", ResponseTime: 9}, Presets: []string{"cisco.json", "linux.json"}},
		"10.0.0.8": {DiscoveryResult: snmp.DiscoveryResult{Reachable: true, SysName: "ignored"}},
		"10.0.0.9": {DiscoveryResult: snmp.DiscoveryResult{AnswersV3: true}},
	}
	s.push(d.lines[targetScope{scopeGroup, "grp-1"}])
	s.frame()
	s.push(&d.addBtn)
	p := &d.add
	if !d.adding || p.group.Selected != 1 {
		t.Fatalf("adding %v in group %d", d.adding, p.group.Selected)
	}
	p.text.SetText("10.0.0.7\n10.0.0.8  web\n10.0.0.9\n10.0.0.1\n10.0.0.300/x\n")
	s.frame()
	s.wants("1 is in the list already: 10.0.0.1", "1 is no address: 10.0.0.300/x", "Add 3 targets")
	s.push(&p.detect)
	s.settle("the detection", func() bool { return p.cancel == nil && len(p.found) == 3 })
	if !slices.Equal(s.app.detected, []string{"10.0.0.7 10.0.0.8 10.0.0.9 any"}) {
		t.Errorf("asked %q", s.app.detected)
	}
	s.wants("Cisco IOS Software", "Ops · v3, name given by the device", "It speaks SNMPv3 and accepts none")
	if p.board != presetOfEach {
		t.Errorf("proposed %q", p.board)
	}
	p.place.eds[placeSite].SetText("Lyon")
	s.push(&p.ok)
	s.settle("the binding", func() bool { return !d.binding && len(s.app.bound) == 1 })
	b := s.app.book
	if len(b.List) != 6 || s.target("10.0.0.7").Label != "edge" || s.target("10.0.0.8").Label != "web" || s.target("10.0.0.9").Label != "" {
		t.Fatalf("list %+v", b.List)
	}
	if b.Profile("10.0.0.7") != "p-ops1" || b.Profile("10.0.0.8") != "" || b.GroupOf("10.0.0.7") != "grp-1" || b.Place("10.0.0.9").Site != "Lyon" {
		t.Errorf("profiles %q %q, group %q", b.Profile("10.0.0.7"), b.Profile("10.0.0.8"), b.GroupOf("10.0.0.7"))
	}
	if !slices.Equal(s.app.bound, []string{"cisco.json@10.0.0.7"}) || !slices.Contains(s.said, "3 targets added") {
		t.Errorf("bound %v, said %q", s.app.bound, s.said)
	}
	if d.adding || d.at != "10.0.0.7" || d.scope != (targetScope{scopeGroup, "grp-1"}) || p.text.Len() != 0 {
		t.Errorf("adding %v, on %q, shown %+v", d.adding, d.at, d.scope)
	}
	// What was found out is their first test.
	if s.u.stateOf(s.target("10.0.0.7")) != targetAnswers || s.u.stateOf(s.target("10.0.0.9")) != targetSilent {
		t.Error("what was detected is not kept as a test")
	}
}

// Identifiers chosen for all are the ones asked with and given; what was typed
// survives Escape and not Cancel, and a detection stopped answers nothing.
func TestAddingWithIdentifiersOfOnesOwnChoice(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.app.slowDetect = make(chan struct{})
	s.push(&d.addBtn)
	p := &d.add
	p.text.SetText("10.0.0.7")
	p.access.Selected = 2
	s.frame()
	s.push(&p.detect)
	s.wants("Stop")
	s.push(&p.detect)
	if p.cancel != nil || len(p.asked) != 0 {
		t.Error("Stop left it asking")
	}
	s.press(key.NameEscape, 0)
	if d.adding {
		t.Fatal("Escape left the panel open")
	}
	s.push(&d.addBtn)
	if p.text.Text() != "10.0.0.7" || p.access.Selected != 2 {
		t.Errorf("after Escape: %q, identifiers %d", p.text.Text(), p.access.Selected)
	}
	p.board, p.picked = "linux.json", true
	s.push(&p.ok)
	s.settle("the binding", func() bool { return !d.binding && len(s.app.bound) == 1 })
	if s.app.book.Profile("10.0.0.7") != "p-ops1" || s.u.checks["10.0.0.7"] != nil {
		t.Errorf("profile %q, check %v", s.app.book.Profile("10.0.0.7"), s.u.checks["10.0.0.7"])
	}
	s.push(&d.addBtn)
	p.text.SetText("10.0.0.8")
	s.push(&p.no)
	s.push(&d.addBtn)
	if p.text.Len() != 0 {
		t.Errorf("text %q", p.text.Text())
	}
	detected := func() []string { s.app.mu.Lock(); defer s.app.mu.Unlock(); return slices.Clone(s.app.detected) }
	s.settle("the detection", func() bool { return len(detected()) > 0 })
	if got := detected(); !slices.Equal(got, []string{"10.0.0.7 profile p-ops1"}) {
		t.Errorf("detected %q", got)
	}
}

// Import reads a list from a file, whatever it was written in, under what is
// typed already.
func TestImportingAList(t *testing.T) {
	s, d := openedTargets(t, 1400)
	path := filepath.Join(t.TempDir(), "list.txt")
	if err := os.WriteFile(path, []byte("10.0.0.20 # r\xe9serve\n\n10.0.0.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.u.files = &fakeDialogs{picked: []string{path}}
	d.add.text.SetText("10.0.0.19")
	s.push(&d.importBtn)
	s.settle("the file", func() bool { return !d.add.opening })
	s.frame()
	if !d.adding || len(d.add.list) != 3 || d.add.list[1] != (app.NewTarget{Address: "10.0.0.20", Label: "réserve"}) {
		t.Errorf("read %+v", d.add.list)
	}
}

// With no target, the window opens on the panel that adds them.
func TestAnEmptyListOpensOnAdding(t *testing.T) {
	s := newShell(t, 1400)
	s.app.book = &app.TargetBook{Groups: []app.TargetGroup{{ID: "default", Name: "Default"}}}
	s.u.openTargets(true)
	s.frame()
	d := &s.u.targets
	s.wants("No target yet", "Add targets")
	s.press(key.NameEscape, 0)
	if d.open {
		t.Error("Escape closes a window with nothing in it")
	}
}

// A preset is bound from the panel, and the dashboards of a target open from it.
func TestATargetsDashboardsAreInItsPanel(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.wants("None is bound to this target.")
	s.push(&d.one.bindOpen)
	d.one.preset.Selected = 2
	s.frame()
	s.push(&d.one.bind)
	s.settle("the binding", func() bool { return !d.binding && len(s.app.bound) == 1 })
	if !slices.Equal(s.app.bound, []string{"cisco.json@10.0.0.1"}) || !slices.Contains(s.said, "10.0.0.1 is now watched by its model.") || !d.open {
		t.Errorf("bound %v, said %q, open %v", s.app.bound, s.said, d.open)
	}
	showSessions(s, []storage.Session{
		{ID: "one", Targets: []string{"10.0.0.1"}, Preset: &storage.SessionPreset{File: "cisco.json", Name: "Cisco (IF-MIB)", Widgets: []preset.Widget{{Kind: "value", OIDs: []string{"1.3.6.1.2.1.1.3.0"}}}}},
		{ID: "two", Targets: []string{"10.9.0.2"}, Preset: &storage.SessionPreset{File: "linux.json", Name: "Another"}},
	}, nil, nil)
	s.frame()
	if drawn := s.drawn(); !strings.Contains(drawn, "Cisco (IF-MIB)") || strings.Contains(drawn, "Another") {
		t.Errorf("the panel shows %s", drawn)
	}
	// Bound again, it would be asked everything twice.
	s.push(&d.one.bindOpen)
	d.one.preset.Selected = 2
	s.frame()
	s.push(&d.one.bind)
	s.frame()
	if len(s.app.bound) != 1 || !slices.Contains(s.said, "1 device follows a model already.") {
		t.Errorf("bound again: %v, said %q", s.app.bound, s.said)
	}
	s.push(d.one.boards["one"])
	s.frame()
	if d.open || tabs[s.u.tab.Selected].id != tabDashboard || s.u.dash.sel == "" {
		t.Errorf("open %v, tab %d, dashboard %q", d.open, s.u.tab.Selected, s.u.dash.sel)
	}
}

// Operations asks the one target chosen, says so, and goes back to all of them.
func TestOperationsAskTheTargetChosen(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.push(&d.one.operate)
	s.frame()
	if d.open || tabs[s.u.tab.Selected].id != tabOperations || s.u.ops.only != "10.0.0.1" {
		t.Fatalf("open %v, asks %q", d.open, s.u.ops.only)
	}
	s.wants("core", "The other targets are not asked.")
	s.push(&s.u.ops.every)
	s.frame()
	if s.u.ops.only != "" || strings.Contains(s.drawn(), "The other targets are not asked.") {
		t.Error("the × left the operations on one target")
	}
}

// A target gone from the list is said by its name and let go of: what was asked
// is not sent to the others, and the next operation is for all of them.
func TestAnOperationOnATargetThatIsGone(t *testing.T) {
	s, _ := openedTargets(t, 1400)
	s.u.closeTargets()
	s.u.operateOn("10.0.0.1", "core")
	s.app.fakeOps.opErr = app.ErrNoTargets
	s.u.send(opGet, s.u.operation(opGet))
	s.settle("the refusal", func() bool { return !s.u.ops.busy })
	if ran := s.app.fakeOps.ran; len(ran) != 1 || ran[0].Target != "10.0.0.1" {
		t.Fatalf("asked %+v", ran)
	}
	if s.u.ops.only != "" || !slices.ContainsFunc(s.said, func(m string) bool { return strings.HasPrefix(m, "core is no longer in the list of targets.") }) {
		t.Errorf("still on %q, said %q", s.u.ops.only, s.said)
	}
}

// Nothing of a place or of a name is drawn in Anonymous Mode, nor found.
func TestTheTargetsAreMasked(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.app.book.SetPlace("10.0.0.1", app.TargetPlace{Site: "Lyon", Room: "Basement", Notes: "key at the desk"})
	s.u.checks = map[string]*targetCheck{"10.0.0.1": {TargetCheck: app.TargetCheck{At: time.Now(), Location: "rack A1", Name: "sw-core"}}}
	s.u.anon.on = true
	s.u.readTargets(s.app.book)
	s.frame()
	drawn := s.drawn()
	for _, secret := range []string{"Lyon", "Basement", "key at the desk", "rack A1", "10.0.0.1", "core"} {
		if strings.Contains(drawn, secret) {
			t.Errorf("%q is drawn", secret)
		}
	}
	d.table.Search.SetText("Lyon")
	s.frame()
	if len(d.shown()) != 0 {
		t.Error("a masked place is found by its name")
	}
}

// A place reads as a line: the site, and the two closest things known of it in
// a column of the table.
func TestAPlaceReadsAsALine(t *testing.T) {
	u := newShell(t, 800).u
	for _, c := range []struct {
		p            app.TargetPlace
		short, whole string
	}{
		{app.TargetPlace{}, "", ""},
		{app.TargetPlace{Site: "Lyon"}, "Lyon", "Lyon"},
		{app.TargetPlace{Site: "Lyon", Building: "B", Floor: "2", Room: "Lab", Rack: "4", Unit: "38"}, "Lyon · Rack 4 · U38", "Lyon · B · Floor 2 · Lab · Rack 4 · U38"},
		{app.TargetPlace{Building: "3", Floor: "Ground", Unit: "PDU left"}, "Ground · PDU left", "Building 3 · Ground · PDU left"},
	} {
		if short, whole := u.placeText(c.p, false), u.placeText(c.p, true); short != c.short || whole != c.whole {
			t.Errorf("%+v: %q, %q", c.p, short, whole)
		}
	}
}

func TestAddressesSortAsAddresses(t *testing.T) {
	want := []string{"10.0.0.2", "10.0.0.10", "10.0.0.10:1161", "2001:db8::2", "2001:db8::10", "router-2", "router-10"}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, func(a, b string) int { return kit.NaturalCompare(addressOrder(a), addressOrder(b)) })
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

// The two sides are as wide as they are made, the table keeping its room, and
// so are its columns; closed and opened again, the window is as it was left.
func TestTheSidesOfTheTargetsAreResized(t *testing.T) {
	s, d := openedTargets(t, 1500)
	drag := func(from, to, y float32) {
		t.Helper()
		s.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(from, y)})
		s.frame()
		for _, x := range []float32{(from + to) / 2, to} {
			s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)})
			s.frame()
		}
		s.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(to, y)})
		s.frame()
	}
	// The dialog leaves 24 dp around it.
	const from, to = 24, 1500 - 24
	drag(from+targetsSide+1, from+targetsSide+61, 700)
	if d.left.width != targetsSide+60 || d.left.drawnAt != targetsSide+60 {
		t.Errorf("the left column is %v, drawn %d", d.left.width, d.left.drawnAt)
	}
	drag(to-targetsPane, to-targetsPane-100, 700)
	if d.right.width != targetsPane+100 || d.right.drawnAt != targetsPane+100 {
		t.Errorf("the panel is %v, drawn %d", d.right.width, d.right.drawnAt)
	}
	// What is dragged too far stops where the table has the room it needs.
	drag(to-targetsPane-100, from, 700)
	if got := float32(d.right.width); got != maxTargetsPane {
		t.Errorf("the panel is dragged to %v", got)
	}
	drag(from+targetsSide+61, to, 700)
	if room := unit.Dp(to - from - targetsTable - maxTargetsPane); d.left.width != room {
		t.Errorf("the left column is dragged to %v, want %v", d.left.width, room)
	}
	// From the keyboard, the arrows move the line and not the width.
	s.gtx.Execute(key.FocusCmd{Tag: &d.right.resize})
	s.frame()
	s.press(key.NameRightArrow, 0)
	s.press(key.NameRightArrow, key.ModShift)
	if d.right.width != maxTargetsPane-60 {
		t.Errorf("the arrows made the panel %v", d.right.width)
	}
	d.table.SetWidths(map[string]unit.Dp{"name": 222})
	s.u.closeTargets()
	s.frame()
	s.u.openTargets(true)
	s.frame()
	if d.right.width != maxTargetsPane-60 || d.table.Widths()["name"] != 222 {
		t.Errorf("opened again: the panel %v, the columns %v", d.right.width, d.table.Widths())
	}
	// A window made smaller takes from the sides without forgetting them.
	s.size.X = 1000
	s.frame()
	if d.right.width != maxTargetsPane-60 || d.right.drawnAt != 1000-48-targetsTable {
		t.Errorf("in a window of 1000: %v, drawn %d", d.right.width, d.right.drawnAt)
	}
}

// A column made narrower leaves room for one that had none; one made wider
// takes nobody's, the table scrolling across.
func TestColumnsMadeNarrowerLeaveRoomForOthers(t *testing.T) {
	s, d := openedTargets(t, 1500)
	s.app.book.SetPlace("10.0.0.1", app.TargetPlace{Site: "Lyon"})
	s.u.readTargets(s.app.book)
	all := []int{colTick, colState, colName, colAddress, colPlace, colGroup, colAccess}
	d.left.width, d.right.width = 300, 500 // 650 for the table
	s.frame()
	if want := []int{colTick, colState, colName, colAddress, colPlace}; !slices.Equal(d.cols, want) {
		t.Fatalf("columns %v, want %v", d.cols, want)
	}
	d.table.SetWidths(map[string]unit.Dp{"name": 60, "address": 90, "access": 90})
	s.frame()
	if !slices.Equal(d.cols, all) {
		t.Errorf("names and addresses narrower: columns %v", d.cols)
	}
	d.table.SetWidths(map[string]unit.Dp{"name": 60, "address": 90, "access": 90, "place": 600})
	s.frame()
	if !slices.Equal(d.cols, all) {
		t.Errorf("the location wider: columns %v", d.cols)
	}
}
