package native

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/scanplan"
)

// fakeRepeats are the repeated discoveries of a test.
type fakeRepeats struct {
	again     app.Repeats
	plans     []scanplan.Plan
	repeated  []string
	refuseAll error
	// notThere is what is answered instead of where they stand.
	notThere error
	// held keeps the answer back until it is closed.
	held chan struct{}
}

func (f *fakeApp) Repeats(_ context.Context, seen uint64) (app.Repeats, error) {
	f.mu.Lock()
	held := f.held
	f.mu.Unlock()
	if held != nil {
		<-held
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	is := f.again
	if f.notThere != nil {
		return app.Repeats{}, f.notThere
	}
	is.Plans, is.Found = slices.Clone(is.Plans), slices.Clone(is.Found)
	if is.Rev == seen {
		is.Plans, is.Found = nil, nil
	}
	return is, nil
}

func (f *fakeApp) SaveRepeat(was, is scanplan.Plan) (scanplan.Plan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuseAll != nil {
		return was, f.refuseAll
	}
	if is.ID == "" {
		is.ID = "r-new"
	}
	f.plans = append(f.plans, is)
	return is, nil
}

func (f *fakeApp) didRepeat(what string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repeated = append(f.repeated, what)
	return f.refuseAll
}

func (f *fakeApp) RemoveRepeat(id string) error { return f.didRepeat("remove " + id) }
func (f *fakeApp) RunRepeat(id string) error    { return f.didRepeat("run " + id) }
func (f *fakeApp) StopRepeat(id string) error   { return f.didRepeat("stop " + id) }
func (f *fakeApp) IgnoreFound(of []scanplan.Key, ignored bool) error {
	what := "ignore"
	if !ignored {
		what = "wait"
	}
	for _, k := range of {
		what += " " + k.Address
	}
	return f.didRepeat(what)
}

func (f *fakeApp) hasDone(what string) func() bool {
	return func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Contains(f.repeated, what)
	}
}

// aRepeatedNetwork is one plan with two runs behind it and what it found.
func aRepeatedNetwork() app.Repeats {
	now := time.Date(2026, 12, 28, 14, 30, 0, 0, time.FixedZone("CET", 3600))
	return app.Repeats{
		Rev: 1, Now: now, Zone: "CET (UTC+01:00)",
		Plans: []app.RepeatPlan{{
			Plan: scanplan.Plan{ID: "r-1", Name: "Floor 2", On: true, CIDR: "10.0.2.0/24", Profiles: []string{"", "p-edge"}, Timeout: 2,
				When: scanplan.When{Day: 1, At: 125}, Group: "g-2"},
			Next: now.Add(24 * time.Hour),
			Runs: []scanplan.Run{
				{At: now.Add(-time.Hour), Took: 9 * time.Second, How: scanplan.Done, Counts: scanplan.Counts{Addresses: 254, Answered: 12, Known: 9, New: 3}},
				{At: now.Add(-50 * time.Hour), How: scanplan.Missed, Times: 4},
			},
		}},
		Found: []scanplan.Found{
			{Address: "10.0.2.7", Plan: "r-1", Credential: "p-edge", Name: "sw-7", Vendor: "Cisco", First: now.Add(-time.Hour)},
			{Address: "10.0.2.8", Plan: "r-1", Name: "sw-8", First: now.Add(-time.Hour)},
			{Address: "10.0.2.9", Plan: "r-1", Name: "sw-7", First: now.Add(-time.Hour), Same: "10.0.2.7", Why: scanplan.WhySame},
			{Address: "10.0.2.10", Plan: "r-1", Credential: "p-old", Name: "sw-10", First: now.Add(-time.Hour)},
			{Address: "10.0.2.11", Plan: "r-1", Name: "printer", First: now.Add(-time.Hour), Ignored: true},
		},
	}
}

func openRepeats(t *testing.T) (*shell, *repeatsPage) {
	t.Helper()
	s := openNetwork(t, netDiscovery)
	s.app.mu.Lock()
	s.app.again = aRepeatedNetwork()
	s.app.mu.Unlock()
	s.app.book.Groups = []app.TargetGroup{{ID: "g-1", Name: "Everything"}, {ID: "g-2", Name: "Floors"}}
	p := &s.u.network.repeats
	p.at = time.Time{}
	s.settle("what is repeated", func() bool { return len(p.now.Plans) == 1 })
	return s, p
}

// The form takes over what the page is about to scan, and asks for the rest: a scan is
// kept only once it is one, and done at once when asked.
func TestAScanIsRepeatedFromItsForm(t *testing.T) {
	s := openNetwork(t, netDiscovery)
	n := &s.u.network
	p := &n.repeats
	s.app.book.Groups = []app.TargetGroup{{ID: "g-1", Name: "Everything"}, {ID: "g-2", Name: "Floors"}}
	n.cidr.SetText("10.0.3.0/24")
	n.asks["p-edge"].Value = true
	n.timeout.Selected = 2
	s.push(&p.create)
	f := p.form
	if f == nil || f.name.Text() != "10.0.3.0/24" || f.cidr.Text() != "10.0.3.0/24" || !f.asks["p-edge"].Value || f.timeouts[f.timeout.Selected] != 5 {
		t.Fatalf("the form opened on %+v", f)
	}
	s.wants("254 addresses each time", "2 communities are sent in clear to every address", "Every 6 hours", "SnmpLens does it while it is open")
	s.size.Y = 420
	s.frame()
	if !s.shows(&f.save) {
		t.Error("a low window has no room for its buttons")
	}
	s.size.Y = 700

	for what, change := range map[string]func(){
		"no name":        func() { f.name.SetText(" ") },
		"no network":     func() { f.cidr.SetText("10.0.3") },
		"too large":      func() { f.cidr.SetText("10.0.0.0/8") },
		"no identifiers": func() { f.asks[""].Value, f.asks["p-edge"].Value = false, false },
		"no time": func() {
			f.when.Selected = slices.Index(everies(), scanplan.When{Day: 5})
			f.at.SetText("25:00")
		},
	} {
		change()
		s.frame()
		if s.shows(&f.save) {
			t.Errorf("%s: it can be kept", what)
		}
		f.name.SetText("Floor 3")
		f.cidr.SetText("10.0.3.0/24")
		f.asks[""].Value, f.asks["p-edge"].Value = true, true
		f.at.SetText("7:05")
	}
	f.when.Selected = slices.Index(everies(), scanplan.When{Day: 5})
	f.group.Selected = 1
	f.add.Selected = 1
	s.frame()
	s.wants("Every Friday", "500 at most each time")
	s.push(&f.save)
	s.settle("kept", func() bool { return p.form == nil })
	want := scanplan.Plan{ID: "r-new", Name: "Floor 3", On: true, CIDR: "10.0.3.0/24", Profiles: []string{"", "p-edge"}, Timeout: 5,
		When: scanplan.When{Day: 5, At: 7*60 + 5}, Group: "g-2", Add: true}
	if got := s.app.plans; len(got) != 1 || !samePlan(got[0], want) {
		t.Errorf("kept %+v, want %+v", got, want)
	}
	if !s.app.hasDone("run r-new")() {
		t.Error("it is not done at once")
	}
}

func samePlan(a, b scanplan.Plan) bool {
	return a.ID == b.ID && a.Name == b.Name && a.On == b.On && a.CIDR == b.CIDR && slices.Equal(a.Profiles, b.Profiles) &&
		a.Timeout == b.Timeout && a.When == b.When && a.Group == b.Group && a.Add == b.Add
}

// Each says when it is done, how the last came out and what may be done of it.
func TestTheRepeatedScansAreListed(t *testing.T) {
	s, p := openRepeats(t)
	s.wants("Repeated scans (1)", "Times in CET (UTC+01:00)", "Floor 2", "10.0.2.0/24", "Every Monday at 02:05", "Default identifiers, Edge",
		"13:30: 12 devices answered out of 254 addresses · 3 new · next: 29/12 14:30")
	r := p.row("r-1")

	s.push(&r.run.click)
	s.settle("done now", s.app.hasDone("run r-1"))
	s.app.mu.Lock()
	s.app.again.Going = &app.RepeatGoing{Plan: "r-1", Done: 60, Total: 254}
	s.app.mu.Unlock()
	p.at = time.Time{}
	s.settle("under way", func() bool { return p.now.Going != nil })
	if len(p.now.Plans) != 1 {
		t.Fatal("what has not changed was forgotten")
	}
	s.wants("60/254 addresses", "scanning now")
	s.push(&r.run.click)
	s.settle("stopped", s.app.hasDone("stop r-1"))

	s.tick(&r.on)
	s.settle("paused", func() bool { s.app.mu.Lock(); defer s.app.mu.Unlock(); return len(s.app.plans) == 1 })
	if s.app.plans[0].On || s.app.plans[0].Name != "Floor 2" {
		t.Errorf("kept %+v", s.app.plans[0])
	}

	s.push(&r.runs.click)
	s.wants("Scans of Floor 2", "Missed", "4 times", "Completed")
	s.press(key.NameEscape, 0)
	if p.history != nil {
		t.Error("Escape leaves the history open")
	}

	s.push(&r.edit.click)
	f := p.form
	if f == nil || f.was.ID != "r-1" || f.at.Text() != "02:05" || f.group.Selected != 1 || f.once.Value {
		t.Fatalf("the form opened on %+v", f)
	}
	s.app.refuseAll = errors.New("the disk is full")
	s.push(&f.save)
	s.settle("refused", func() bool { return f.problem != "" })
	s.wants("the disk is full")
	s.app.refuseAll = nil
	s.push(&f.close)

	s.push(&r.remove.click)
	s.wants("will not be done again")
	s.push(&p.asked.yes)
	s.settle("taken away", s.app.hasDone("remove r-1"))
}

// One that cannot be done as it is says why, with the name of what is missing, and is not
// offered to be done.
func TestARepeatedScanThatCannotBeDoneSaysSo(t *testing.T) {
	s, p := openRepeats(t)
	s.app.mu.Lock()
	s.app.again.Rev++
	s.app.again.Plans[0].Invalid, s.app.again.Plans[0].Gone = app.RepeatNoProfile, "Ops"
	s.app.mu.Unlock()
	p.at = time.Time{}
	s.settle("invalid", func() bool { return p.now.Plans[0].Invalid != "" })
	s.wants(`the profile "Ops" no longer exists`)
	if s.shows(&p.row("r-1").run.click) {
		t.Error("it is offered to be done")
	}
	if !s.shows(&p.row("r-1").edit.click) {
		t.Error("it cannot be put right")
	}
}

// One that adds what it finds says so and where, by what the group is called now; and one
// that took a moment took more than nothing.
func TestARepeatedScanThatAddsByItselfSaysSo(t *testing.T) {
	s, p := openRepeats(t)
	if strings.Contains(s.drawn(), "by itself") {
		t.Error("one that waits for somebody says that it adds")
	}
	s.app.mu.Lock()
	s.app.again.Rev++
	x := &s.app.again.Plans[0]
	x.Add, x.Names = true, map[string]string{"g-2": "What it was called"}
	x.Runs[0].Took = 11 * time.Millisecond
	s.app.mu.Unlock()
	p.at = time.Time{}
	s.settle("adds", func() bool { return p.now.Plans[0].Add })
	s.wants(`adds to "Floors" by itself`)
	s.push(&p.row("r-1").runs.click)
	s.wants("0.1 s")
}

// What waits is added with the identifiers it answered to, to the group of the plan that
// found it, or ignored until somebody says otherwise. What may be a device that is there
// already is added one at a time only, and one whose profile is gone not at all.
func TestTheDevicesFoundAreAddedOrIgnored(t *testing.T) {
	s, p := openRepeats(t)
	s.wants("To approve (4)", "10.0.2.7", "sw-7", "found by Floor 2, 13:30", "Seems to be another address of 10.0.2.7", "no longer exists: it cannot be added")
	if d := s.drawn(); strings.Contains(d, "printer") {
		t.Error("one that is ignored is shown")
	}
	key := func(a string) scanplan.Key { return scanplan.Key{Plan: "r-1", Address: a} }
	if s.shows(&p.foundRow(key("10.0.2.10")).add) {
		t.Error("one whose profile is gone would be added with the default identifiers")
	}

	s.push(&p.foundRow(key("10.0.2.8")).ignore)
	s.settle("ignored", s.app.hasDone("ignore 10.0.2.8"))
	s.wants("To approve (3)", "Show those ignored (2)")
	s.tick(&p.ignored)
	s.wants("printer")
	s.push(&p.foundRow(key("10.0.2.8")).ignore)
	s.settle("no longer ignored", s.app.hasDone("wait 10.0.2.8"))

	s.push(&p.foundRow(key("10.0.2.9")).add)
	s.frame()
	s.push(&p.addAll)
	var got []string
	for _, x := range s.app.book.List[2:] {
		got = append(got, x.Address+" "+x.Label+" "+s.app.book.GroupOf(x.Address)+" "+s.app.book.Profile(x.Address))
	}
	if want := []string{"10.0.2.9 sw-7 g-2 ", "10.0.2.7 sw-7 g-2 p-edge", "10.0.2.8 sw-8 g-2 "}; !slices.Equal(got, want) {
		t.Errorf("added %q, want %q", got, want)
	}
	s.wants("To approve (1)")
}

// They ask addresses that are no target, which a server leaves to its administrators: the
// others are not shown them, and nothing is asked in their name.
func TestTheRepeatedScansAreTheAdministrators(t *testing.T) {
	s, p := openRepeats(t)
	s.offers(offer{"repeating a scan", &p.create, accounts.Admin})
	s.as(accounts.Operator)
	if d := s.drawn(); strings.Contains(d, "Repeated scans") || strings.Contains(d, "Floor 2") {
		t.Error("an operator is shown them")
	}
	if p.known || p.asking != nil {
		t.Error("they are asked for in an operator's name")
	}
	s.as(accounts.Admin)
	s.settle("the server's", func() bool { return len(p.now.Plans) == 1 })
	s.push(&p.create)
	s.wants("The server does it, from its own network")
}

// Asked by an administrator, and answered once whoever is there is one no more: nothing is
// taken of the answer, and nothing waits for it.
func TestAnAnswerIsForWhoeverAsked(t *testing.T) {
	s, p := openRepeats(t)
	s.as(accounts.Operator)
	late := make(chan struct{})
	s.app.mu.Lock()
	s.app.held = late
	s.app.mu.Unlock()
	s.as(accounts.Admin)
	if p.asking == nil {
		t.Fatal("an administrator's window asks nothing")
	}
	s.as(accounts.Operator)
	if p.asking != nil {
		t.Error("they are still asked for in an operator's name")
	}
	close(late)
	for range 20 {
		if s.frame(); p.known || p.asking != nil {
			t.Fatal("an operator's window takes the answer")
		}
		time.Sleep(time.Millisecond)
	}
}

// A server of an earlier version repeats nothing: the button says so, and nothing is said
// to have failed.
func TestAServerFromBeforeRepeatsNothing(t *testing.T) {
	s := openNetwork(t, netDiscovery)
	s.app.mu.Lock()
	s.app.notThere = team.Earlier
	s.app.mu.Unlock()
	p := &s.u.network.repeats
	s.as(accounts.Admin)
	s.settle("asked", func() bool { return p.earlier })
	if s.shows(&p.create) || p.failed != "" || strings.Contains(s.drawn(), "Repeated scans") {
		t.Errorf("offered all the same, or %q", p.failed)
	}
}

// Nothing of a network is shown in Anonymous Mode, the journal's lines included.
func TestTheRepeatedScansAreMasked(t *testing.T) {
	s, _ := openRepeats(t)
	s.u.setAnonymous(true)
	s.frame()
	d := s.drawn()
	for _, told := range []string{"10.0.2.", "sw-7", "sw-8"} {
		if strings.Contains(d, told) {
			t.Errorf("%q is drawn", told)
		}
	}
	said := s.u.anon.param("devices", "10.0.2.7 (sw-7), 10.0.2.8, 10.0.2.9 (hall, north)")
	for _, told := range []string{"10.0.2.", "sw-7", "hall", "north"} {
		if strings.Contains(said, told) {
			t.Errorf("%q is told in %q", told, said)
		}
	}
	if strings.Count(said, "Device-") != 3 {
		t.Errorf("the addresses are not masked as devices in %q", said)
	}
}

func TestATimeOfTheDayIsRead(t *testing.T) {
	for text, want := range map[string]int{"02:05": 125, "2:05": 125, " 23:59 ": 1439, "00:00": 0, "24:00": -1, "2h05": -1, "2:5": -1, "-1:00": -1, "": -1, "12": -1, "12:60": -1} {
		got, ok := dayTimeOf(text)
		if !ok {
			got = -1
		}
		if got != want {
			t.Errorf("%q is %d, want %d", text, got, want)
		}
	}
}
