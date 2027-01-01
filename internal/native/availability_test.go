package native

import (
	"bytes"
	"errors"
	"image/png"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/accounts"
	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/maintenance"
)

// fakeAvailability answers as the supervision does, from what was seen of each device.
type fakeAvailability struct {
	availMu   sync.Mutex
	stretches map[string][]availability.Stretch
	worked    []maintenance.Run
	opened    map[int64]int64 // by when the outage began
	aimed     availability.Goal
	goalsKept []availability.Goal
	periods   []availability.Query
	goesOn    bool
	noFigures error
	noGoal    error
}

func (f *fakeAvailability) Availability(q availability.Query) (availability.Answer, error) {
	f.availMu.Lock()
	defer f.availMu.Unlock()
	f.periods = append(f.periods, q)
	if f.noFigures != nil {
		return availability.Answer{}, f.noFigures
	}
	now := q.Edges[len(q.Edges)-1]
	a := availability.Answer{Now: now, Filling: f.goesOn}
	for _, target := range slices.Sorted(maps.Keys(f.stretches)) {
		if q.Targets != nil && !slices.Contains(q.Targets, target) {
			continue
		}
		first := int64(math.MaxInt64)
		for _, s := range f.stretches[target] {
			first = min(first, s.From)
		}
		d := availability.Work(target, f.stretches[target], f.worked, q, now, first)
		for i := range d.Listed {
			if l := &d.Listed[i]; l.Kind == availability.Down {
				l.Event, l.Incident = "e1", f.opened[l.From]
			}
		}
		a.Devices = append(a.Devices, d)
	}
	return a, nil
}

func (f *fakeAvailability) AvailabilityGoal() availability.Goal {
	f.availMu.Lock()
	defer f.availMu.Unlock()
	if f.aimed == (availability.Goal{}) {
		return availability.DefaultGoal
	}
	return f.aimed
}

func (f *fakeAvailability) SetAvailabilityGoal(g availability.Goal) error {
	f.availMu.Lock()
	defer f.availMu.Unlock()
	if f.noGoal != nil {
		return f.noGoal
	}
	f.aimed, f.goalsKept = g, append(f.goalsKept, g)
	return nil
}

func (f *fakeAvailability) periodsAsked() []availability.Query {
	f.availMu.Lock()
	defer f.availMu.Unlock()
	return slices.Clone(f.periods)
}

// live has a device read every minute since a while, silent over some times and not read over
// others, each from so long ago to so long ago.
func (f *fakeAvailability) live(now time.Time, target string, since time.Duration, cuts, gaps [][2]time.Duration) {
	type turn struct {
		at   time.Duration
		kind string
	}
	var turns []turn
	for _, c := range cuts {
		turns = append(turns, turn{c[0], "down"}, turn{c[1], "up"})
	}
	for _, c := range gaps {
		turns = append(turns, turn{c[0], "off"}, turn{c[1], "up"})
	}
	slices.SortFunc(turns, func(a, b turn) int { return int(b.at/time.Second - a.at/time.Second) })
	turns = append(turns, turn{0, "end"})
	f.availMu.Lock()
	defer f.availMu.Unlock()
	if f.stretches == nil {
		f.stretches = map[string][]availability.Stretch{}
	}
	from, kind := since, "up"
	for _, t := range turns {
		if t.at < from && kind != "off" {
			ended := ""
			if t.kind == "off" {
				ended = availability.Off
			}
			f.stretches[target] = append(f.stretches[target], availability.Stretch{Target: target, Session: "s", From: now.Add(-from).UnixMilli(), To: now.Add(-t.at).UnixMilli(),
				Up: kind == "up", Every: 60_000, Ended: ended})
		}
		from, kind = t.at, t.kind
	}
}

const aDay = 24 * time.Hour

// overMonth is an office whose devices have a month behind them: what each was is written
// beside its name.
func overMonth(t *testing.T, width int) (*shell, *watchNet, time.Time) {
	s := newShell(t, width)
	n := office(t, s, 3)
	n.show()
	now := time.Now().Truncate(time.Second)
	f := &s.app.fakeAvailability
	away := [2]time.Duration{12*aDay + 18*time.Hour + 40*time.Minute, 12 * aDay}
	for _, d := range s.u.watching.book.devices {
		var cuts [][2]time.Duration
		gaps := [][2]time.Duration{away}
		since := 400 * aDay
		switch s.u.deviceName(d.address) {
		case "sw-par-01": // 4 h 6 min, which an incident was opened for, and a maintenance
			cuts = [][2]time.Duration{{15 * aDay, 15*aDay - 4*time.Hour - 6*time.Minute}}
			f.opened = map[int64]int64{now.Add(-15 * aDay).UnixMilli(): 12}
			f.worked = []maintenance.Run{{Window: 3, Reason: "Firmware", Start: now.Add(-5 * aDay), End: now.Add(-5*aDay + 90*time.Minute), Devices: []maintenance.Device{{Address: d.address}}}}
		case "ups-nan": // it goes on
			cuts = [][2]time.Duration{{20 * aDay, 20*aDay - 5*time.Hour}, {time.Hour, 0}}
		case "srv-lyo-02": // six minutes, which 99.9 % allows
			cuts = [][2]time.Duration{{6 * aDay, 6*aDay - 6*time.Minute}}
		case "sw-nan-03": // begun two days ago
			since, gaps = 2*aDay, nil
		case "srv-nan-03":
			continue // never read
		}
		f.live(now, d.address, since, cuts, gaps)
	}
	return s, n, now
}

// period chooses one of the periods of the list and waits for its figures.
func (s *shell) period(t *testing.T, i int) {
	t.Helper()
	s.u.showPeriod(i)
	s.settle("the figures", func() bool { return s.u.watching.avail.all.known && s.u.watching.avail.all.span == availSpans[i] })
	s.frame()
}

// addressOf is that of a device of the office.
func (s *shell) addressOf(t *testing.T, name string) string {
	t.Helper()
	for _, d := range s.u.watching.book.devices {
		if s.u.deviceName(d.address) == name {
			return d.address
		}
	}
	t.Fatalf("nothing is called %s", name)
	return ""
}

func (s *shell) availRow(t *testing.T, name string) (out []string) {
	t.Helper()
	a := &s.u.watching.avail
	m := s.u.availModel(nil, true)
	for i, r := range a.rows {
		if r.device != nil && s.u.deviceName(r.device.address) == name {
			for _, col := range []int{availShare, availDown, availSeen} {
				out = append(out, m.Text(i, col))
			}
			return out
		}
	}
	t.Fatalf("%s is not listed", name)
	return nil
}

func TestTheListOverAPeriodSaysWhatWasMeasured(t *testing.T) {
	s, _, _ := overMonth(t, 1400)
	s.period(t, 3)
	a := &s.u.watching.avail
	for name, want := range map[string][]string{
		"sw-par-01":  {"99.41 %", "4 h 6 min, once", "97.4 %"},
		"ups-nan":    {"99.14 %", "6 h, 2 times", "97.4 %"},
		"srv-lyo-02": {"99.99 %", "6 min, once", "97.4 %"},
		"srv-par-01": {"100 %", "—", "97.4 %"},
		"sw-nan-03":  {"100 %", "—", "6.7 %"},
		"srv-nan-03": {"—", "—", "0 %"},
	} {
		if got := s.availRow(t, name); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if want := [4]int{21, 2, 3, 2}; a.counts != want {
		t.Errorf("counted %v, want %v", a.counts, want)
	}
	// Those under the goal come first, the least available before the others, and once.
	if g := a.rows[0].group; g == nil || !g.wrong || s.u.deviceName(a.rows[1].device.address) != "ups-nan" || s.u.deviceName(a.rows[2].device.address) != "sw-par-01" {
		t.Errorf("the list begins otherwise: %+v", a.rows[:3])
	}
	seen := map[string]int{}
	for _, r := range a.rows {
		if r.device != nil {
			seen[r.device.address]++
		}
	}
	for address, times := range seen {
		if times != 1 {
			t.Errorf("%s is listed %d times", address, times)
		}
	}
	s.wants("Under the goal", "Goal 99.9 %", "Last 30 days", "99.41 %")
	s.draws("ups-nan", "sw-par-01")

	// One question for all the devices, and no more until the figures are a minute old.
	before := len(s.app.periodsAsked())
	if q := s.app.periodsAsked()[before-1]; q.Targets != nil || q.Listed || len(q.Edges) < 31 || len(q.Edges) > 33 {
		t.Errorf("asked %d parts of %v", len(q.Edges), q.Targets)
	}
	for range 5 {
		s.frame()
	}
	if got := len(s.app.periodsAsked()); got != before {
		t.Errorf("asked %d times more with nothing changed", got-before)
	}
	a.all.at = a.all.at.Add(-2 * time.Minute)
	s.settle("the figures asked again", func() bool { return len(s.app.periodsAsked()) == before+1 })

	// Now is the list as it was.
	s.u.showPeriod(0)
	s.frame()
	if s.u.watching.overPeriod() || len(s.app.periodsAsked()) != before+1 {
		t.Error("the list of now asks for a period")
	}
	s.wants("Last hour")
}

func TestTheChipsKeepWhatTheySay(t *testing.T) {
	s, _, _ := overMonth(t, 1400)
	s.period(t, 3)
	a := &s.u.watching.avail
	names := func() (out []string) {
		for _, r := range a.rows {
			if r.device != nil {
				out = append(out, s.u.deviceName(r.device.address))
			}
		}
		slices.Sort(out)
		return out
	}
	for i, want := range map[int][]string{
		availBelow:  {"sw-par-01", "ups-nan"},
		availCut:    {"srv-lyo-02", "sw-par-01", "ups-nan"},
		availLittle: {"srv-nan-03", "sw-nan-03"},
	} {
		a.only = i
		s.frame()
		if got := names(); !slices.Equal(got, want) {
			t.Errorf("chip %d keeps %q, want %q", i, got, want)
		}
	}
	a.only = availAll
	s.u.watching.searched = "nantes"
	s.frame()
	if got := names(); len(got) != 7 || a.counts[availAll] != 7 {
		t.Errorf("the search keeps %q", got)
	}
	// By what is watched says nothing of a period: the list is by site then.
	s.u.watching.searched = ""
	s.u.watching.by.Selected = slices.Index(watchGroupings, watchByWhat)
	s.frame()
	s.wants("Lyon", "7 of 7 hold the goal")
	s.u.showPeriod(0)
	s.frame()
	if s.u.watching.grouping() != watchByWhat {
		t.Error("what the devices were gathered by was lost")
	}
}

func TestTheGoalIsKeptWhenItsFieldIsLeft(t *testing.T) {
	s, _, _ := overMonth(t, 1400)
	s.period(t, 3)
	a := &s.u.watching.avail
	s.push(&a.aim)
	if !a.goalPop.IsOpen() {
		t.Fatal("the goal does not open")
	}
	s.wants("That is 43 min down over 30 d.")
	s.gtx.Execute(key.FocusCmd{Tag: &a.goalForm.share})
	s.frame()
	s.typeIn(&a.goalForm.share, "99,4")
	s.frame()
	s.wants("That is 4 h 19 min down over 30 d.") // as it is typed
	if len(s.app.goalsKept) != 0 {
		t.Error("kept before the field was left")
	}
	s.press(key.NameReturn, 0)
	s.settle("the goal", func() bool { return s.app.AvailabilityGoal() == availability.Goal{Share: 99.4, Measured: 90} })
	s.frame()
	if a.counts[availBelow] != 1 {
		t.Errorf("%d devices under 99.4 %%", a.counts[availBelow])
	}
	// What is no goal is said, and what there was is put back.
	s.typeIn(&a.goalForm.share, "120")
	s.press(key.NameReturn, 0)
	s.frame()
	if a.goal.Share != 99.4 || a.goalForm.share.Text() != "99.4" {
		t.Errorf("took %v, shows %q", a.goal, a.goalForm.share.Text())
	}
	// A server that refuses it: the goal is the one there is.
	s.app.noGoal = errors.New("no")
	s.typeIn(&a.goalForm.share, "98")
	s.press(key.NameReturn, 0)
	s.settle("the goal put back", func() bool { return slices.Contains(s.said, "no") && a.goal.Share == 99.4 })
}

func TestTheGoalIsAnAdministrators(t *testing.T) {
	s, _, _ := overMonth(t, 1400)
	s.period(t, 3)
	s.as(accounts.Operator)
	a := &s.u.watching.avail
	a.aim.Click()
	s.frame()
	s.frame()
	s.wants("administrators", "That is 43 min")
}

func TestTheDevicesCardTellsItsOutages(t *testing.T) {
	s, _, _ := overMonth(t, 1500)
	s.period(t, 3)
	address := s.addressOf(t, "sw-par-01")
	a := &s.u.watching.avail
	// Opened from the list over a period, the panel is of that period, its card first.
	s.u.openWatched(address, nil)
	s.u.watching.pane.follow(a.span)
	p := s.u.watching.pane
	s.settle("the card", func() bool { return p.avail.read.known })
	s.frame()
	if paneSpans[p.period] != 30*aDay || !p.answered {
		t.Errorf("the panel is of %s", paneSpans[p.period])
	}
	s.draws("99.41 %", "under the goal of 99.9 %", "29 d", "4 h 6 min", "18 h 40 min", "1 h 30 min", "did not answer any more", "Incident #12",
		"Firmware", "SnmpLens was closed")
	q := s.app.periodsAsked()
	if last := q[len(q)-1]; !last.Listed || !slices.Equal(last.Targets, []string{address}) {
		t.Errorf("asked %v", last)
	}
	// Each line leads to what it is about.
	lines := s.u.availLinesOf(p.avail.read.device(address), time.Now())
	if len(lines) != 4 || lines[0].lead == nil || lines[1].lead == nil || lines[2].lead == nil || lines[3].lead != nil {
		t.Fatalf("lines %+v", lines)
	}
	s.push(p.avail.leads[lines[1].key])
	if s.u.incidents.pane == nil || s.u.incidents.pane.number != 12 || tabs[s.u.tab.Selected].id != tabEvents {
		t.Error("the incident does not open")
	}
	s.pressTab(tabMonitor)
	s.push(p.avail.leads[lines[2].key])
	if l := s.u.maint.all; l == nil || l.shown.window != 3 {
		t.Error("the maintenance does not open")
	}

	// The panel opened from the list as it is now has it last, over its own period.
	s.pressTab(tabMonitor)
	s.u.showPeriod(0)
	s.u.watching.pane = nil
	s.u.openWatched(address, nil)
	if s.u.watching.pane.answered || paneSpans[s.u.watching.pane.period] != time.Hour {
		t.Error("the panel of now begins with a month")
	}
}

func TestNothingMeasuredIsNotAllWell(t *testing.T) {
	s, _, _ := overMonth(t, 1500)
	s.period(t, 3)
	address := s.addressOf(t, "srv-nan-03")
	s.u.openWatched(address, nil)
	s.u.watching.pane.follow(3)
	s.settle("the card", func() bool { return s.u.watching.pane.avail.read.known })
	s.frame()
	s.draws("nothing was measured")
	if share := s.u.shareOf(availability.Sums{}); share != "—" {
		t.Errorf("says %s of nothing", share)
	}
}

func TestTheExportsAddUp(t *testing.T) {
	s, _, _ := overMonth(t, 1400)
	s.period(t, 3)
	a := &s.u.watching.avail
	for _, detail := range []bool{false, true} {
		grid := s.u.availSheet(detail)
		rows := 21
		if detail {
			rows *= len(a.all.edges) - 1
		}
		if len(grid) != rows+1 {
			t.Errorf("%d lines, want %d", len(grid)-1, rows)
		}
		at := func(row []string, title string) string { return row[slices.Index(grid[0], title)] }
		for _, row := range grid[1:] {
			if len(row) != len(grid[0]) {
				t.Fatalf("%d cells under %d titles", len(row), len(grid[0]))
			}
			sum := 0.0
			for _, title := range []string{"Answered (s)", "Did not answer (s)", "Not measured (s)"} {
				v, err := strconv.ParseFloat(at(row, title), 64)
				if err != nil {
					t.Fatal(err)
				}
				sum += v
			}
			if all, _ := strconv.ParseFloat(at(row, "Counted (s)"), 64); math.Abs(sum-all) > 1 {
				t.Errorf("%v do not make up %v", sum, all)
			}
			if at(row, "Device") == "srv-nan-03" && at(row, "Available (%)") != "" {
				t.Errorf("nothing measured is written %q", at(row, "Available (%)"))
			}
		}
	}
	grid := s.u.availSheet(false)
	if row := grid[1]; row[0] != "ups-nan" || row[len(row)-1] != "below" {
		t.Errorf("begins with %q", row)
	}
	if paper := s.u.availPaper(); len(paper) != 22 || !slices.Equal(paper[2], []string{"sw-par-01", "99.41 %", "4 h 6 min, once", "97.4 %", "1 h 30 min"}) {
		t.Errorf("the table to paste: %q", paper[2])
	}
	// Anonymous Mode keeps the names out of the files too.
	s.u.anon.on = true
	s.frame()
	if text := csvOf(s.u.availSheet(false)); strings.Contains(text, "sw-par-01") || strings.Contains(text, "10.0.0.1,") {
		t.Errorf("the file names the devices:\n%s", text[:400])
	}
}

func TestThePageIsAPicture(t *testing.T) {
	s, _, _ := overMonth(t, 1400)
	s.period(t, 3)
	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "page.png")}
	s.u.files = fd
	s.u.availPicture(s.gtx, "page.png")
	said := s.settle("the picture", func() bool { return fd.calls() > 0 || len(s.said) > 0 })
	if fd.calls() == 0 {
		t.Skip("no graphics card: ", said)
	}
	s.settle("the file", func() bool { _, err := os.Stat(fd.path); return err == nil && len(s.said) > 0 })
	b, err := os.ReadFile(fd.path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if size := img.Bounds().Size(); size.X != 2240 || size.Y < 800 {
		t.Errorf("the picture is %v", size)
	}
}

func TestAFailureIsSaid(t *testing.T) {
	s, _, _ := overMonth(t, 1400)
	s.app.noFigures = errors.New("the database does not answer")
	s.u.showPeriod(3)
	s.settle("the failure", func() bool { return s.u.watching.avail.all.err != nil })
	s.frame()
	s.wants("the database does not answer")
	s.app.noFigures = nil
	s.u.watching.avail.all.at = time.Time{}
	s.settle("the figures", func() bool { return s.u.watching.avail.all.known })
	s.app.noFigures = errors.New("the database does not answer")
	s.u.watching.avail.all.at = time.Time{}
	s.settle("the second failure", func() bool { return s.u.watching.avail.all.err != nil })
	s.frame()
	s.wants("the database does not answer", "99.41 %") // what was known stays
}

func TestAPeriodIsCutWhereTheDaysAre(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip(err)
	}
	local := time.Local
	time.Local = zone
	defer func() { time.Local = local }()
	now := time.Date(2026, 10, 28, 15, 30, 0, 0, zone) // three days after the clocks went back
	edges := availEdges(now, 7*aDay)
	if len(edges) != 9 {
		t.Fatalf("%d edges", len(edges))
	}
	for i := range len(edges) - 1 {
		if i > 0 {
			if h, m, _ := time.UnixMilli(edges[i]).In(zone).Clock(); h != 0 || m != 0 {
				t.Errorf("edge %d is at %02d:%02d", i, h, m)
			}
		}
		if edges[i+1] <= edges[i] {
			t.Errorf("edge %d is not before the next", i)
		}
	}
	if d := time.Duration(edges[5]-edges[4]) * time.Millisecond; d != 25*time.Hour {
		t.Errorf("the day the clocks went back lasts %s", d)
	}
	if h := availEdges(now, aDay); len(h) != 26 {
		t.Errorf("a day is cut in %d", len(h)-1)
	}
	if h := availEdges(now, time.Hour); len(h) != 31 {
		t.Errorf("an hour is cut in %d", len(h)-1)
	}
}
