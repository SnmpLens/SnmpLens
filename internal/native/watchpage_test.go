package native

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// watchLines are the rows of the page: a group as its title, a device as its name.
func watchLines(s *shell) (out []string) {
	for _, r := range s.u.watching.rows {
		if r.group != nil {
			out = append(out, "# "+r.group.name)
		} else {
			out = append(out, s.u.deviceName(r.device.address))
		}
	}
	return out
}

func (p *watchPage) partNamed(address, name string) *watchedPart {
	for _, part := range p.book.of[address].parts {
		if part.name == name {
			return part
		}
	}
	return nil
}

func at(book *watchPage, s *shell, name string) string {
	for _, d := range book.book.devices {
		if s.u.deviceName(d.address) == name {
			return d.address
		}
	}
	s.t.Fatalf("no %s", name)
	return ""
}

// What is wrong is listed first, the worst before the rest, then each site folded on a line
// that counts its states; a group opened shows its devices, and one that is wrong is in both.
func TestWhatIsWrongIsListedFirst(t *testing.T) {
	s := newShell(t, 1400)
	n := office(t, s, 4)
	n.raise(n.all[0].Targets[0], "Gi1/0/24", watch.InUse, 12*time.Minute)
	n.silence(n.all[len(n.all)-1].Targets[0], time.Hour)
	n.show()
	p := &s.u.watching
	got := watchLines(s)
	if len(got) < 6 || !strings.HasPrefix(got[0], "# ") || got[1] != "ups-nan" || got[2] != "sw-par-01" {
		t.Fatalf("listed %q", got)
	}
	for _, r := range p.rows[1:3] {
		if r.device.cond < watch.Alert {
			t.Errorf("%s is %v", s.u.deviceName(r.device.address), r.device.cond)
		}
	}
	sites := slices.DeleteFunc(slices.Clone(got), func(r string) bool { return !strings.HasPrefix(r, "# ") })[1:]
	if !slices.Equal(sites, []string{"# Lyon", "# Nantes", "# Paris"}) {
		t.Errorf("the sites: %q", sites)
	}
	s.wants("Gi1/0/24", "94", "ups-nan")

	// Folded and opened by a press on its line.
	before := len(p.rows)
	for i, r := range p.rows {
		if r.group != nil && r.group.name == "Lyon" {
			open := r.group.open
			p.list.Select(i)
			p.open[p.grouping()+" "+r.group.key] = !open
			p.made = madeOf{}
			break
		}
	}
	s.frame()
	if len(p.rows) == before {
		t.Error("a site pressed neither opens nor folds")
	}

	// By kind of device, and by nothing.
	p.by.Selected = slices.Index(watchGroupings, watchByKind)
	s.frame()
	if got := strings.Join(watchLines(s), " "); strings.Contains(got, "# Lyon") || !strings.Contains(got, "# ") {
		t.Errorf("by kind: %s", got)
	}
}

// A state kept lists its devices alone, and pressed again lets go; what is typed finds a
// device by its name, its address or one of its parts, which its line then says.
func TestTheListIsNarrowed(t *testing.T) {
	s := newShell(t, 1400)
	n := office(t, s, 4)
	n.raise(n.all[0].Targets[0], "Gi1/0/24", watch.InUse, 12*time.Minute)
	n.show()
	p := &s.u.watching
	devices := func() (out []string) {
		for _, r := range p.rows {
			if r.device != nil {
				out = append(out, s.u.deviceName(r.device.address))
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	s.push(p.chips[watch.Alert])
	s.frame()
	if got := devices(); !slices.Equal(got, []string{"sw-par-01"}) {
		t.Errorf("in alert: %q", got)
	}
	s.push(p.chips[watch.Alert])
	if !p.any {
		t.Error("a state pressed again is still kept")
	}
	typed := func(text string) []string {
		p.search.SetText(text)
		s.frame()
		p.typedAt = time.Now().Add(-time.Minute) // the typing has stopped
		s.frame()
		s.frame()
		return devices()
	}
	if got := typed("srv-lyo-03"); !slices.Equal(got, []string{"srv-lyo-03"}) {
		t.Errorf("by its name: %q", got)
	}
	if got := typed("/data"); len(got) != 12 || slices.ContainsFunc(got, func(d string) bool { return !strings.HasPrefix(d, "srv-") }) {
		t.Errorf("by a disk: %q", got)
	}
	s.wants("/data")
	if got := typed("nothing is called this"); len(got) != 0 {
		t.Errorf("for nothing: %q", got)
	}
}

// A device opens beside the list, what is wrong of it first; its part opens on a chart, says
// its limit, and a limit changed is the device's own.
func TestADeviceOpensBesideTheList(t *testing.T) {
	s := newShell(t, 1400)
	s.size.Y = 900
	n := office(t, s, 2)
	n.raise(n.all[0].Targets[0], "Gi1/0/24", watch.InUse, 12*time.Minute)
	n.show()
	p := &s.u.watching
	sw := at(p, s, "sw-par-01")
	part := p.partNamed(sw, "Gi1/0/24")
	s.u.openWatched(sw, nil)
	s.frame()
	s.wants("sw-par-01", "Gi1/0/24", "24 ports")
	l := p.pane.line(part.key)
	if !l.open {
		s.push(&l.click)
	}
	s.frame()
	if len(l.charts) == 0 {
		t.Fatal("no chart under the part opened")
	}
	v := part.head
	s.push(clickFor(l.limits, v.reading))
	f := p.limits
	if f == nil {
		t.Fatal("the limit is not offered")
	}
	f.max.SetText("80")
	f.mins.SetText("10")
	s.frame()
	s.push(&f.save)
	s.settle("the limit written", func() bool { return s.app.askedLimits(v.session.ID) != nil })
	got := s.app.askedLimits(v.session.ID)[v.reading]
	if got == nil || got.Max == nil || *got.Max != 80 || got.ForSeconds != 600 || !got.Own {
		t.Errorf("the limit: %+v", got)
	}

	s.settle("the form closed", func() bool { return p.limits == nil })

	// Escape puts a chart drawn alone back, then closes the device.
	c := l.charts["%"]
	if c == nil {
		t.Fatalf("the charts are %v", slices.Collect(maps.Keys(l.charts)))
	}
	s.push(&c.enlarge)
	if p.pane.full == nil {
		t.Fatal("the chart is not drawn alone")
	}
	s.press(key.NameEscape, 0)
	if p.pane == nil || p.pane.full != nil {
		t.Fatal("Escape closes more than the chart")
	}
	s.press(key.NameEscape, 0)
	if p.pane != nil {
		t.Error("Escape does not close the device")
	}
}

// Close puts the panel away in the frame that reads it, wide or narrow, and so does a second
// press on the device in the list: what was under way is not drawn.
func TestThePanelOfADeviceIsClosed(t *testing.T) {
	for _, width := range []int{1400, 700} {
		s := newShell(t, width)
		n := office(t, s, 2)
		n.show()
		p := &s.u.watching
		sw := at(p, s, "sw-par-01")
		s.u.openWatched(sw, nil)
		s.frame()
		s.push(&p.pane.close)
		if p.pane != nil {
			t.Fatalf("at %d, Close leaves the panel", width)
		}
		s.frame()
		s.wants("sw-par-01", "sw-lyo-01")
	}
}

// A device is watched no more once it was said, and all that is read of it goes.
func TestADeviceIsWatchedNoMore(t *testing.T) {
	s := newShell(t, 1400)
	n := office(t, s, 2)
	n.show()
	p := &s.u.watching
	sw := at(p, s, "sw-par-01")
	s.u.openWatched(sw, nil)
	s.frame()
	for _, a := range s.u.deviceActions(p.book.of[sw]) {
		if a.Icon == "trash-2" {
			a.do()
		}
	}
	s.frame()
	if got := s.app.fakeMonitor.asked(&s.app.deleted); len(got) != 0 {
		t.Fatalf("deleted before anybody said so: %q", got)
	}
	s.push(&p.pane.removing.yes)
	s.settle("deleted", func() bool { return len(s.app.fakeMonitor.asked(&s.app.deleted)) == 2 })
	if got := s.app.fakeMonitor.asked(&s.app.deleted); !slices.Equal(got, []string{sw + " port-traffic.json", sw + " host-resources.json"}) {
		t.Errorf("deleted %q", got)
	}
}

// Every disk of the network is in one list, the fullest first; those ticked are on one
// chart, and their limit is changed together.
func TestTheSameThingsAreCompared(t *testing.T) {
	s := newShell(t, 1400)
	s.size.Y = 900
	n := office(t, s, 3)
	n.show()
	p := &s.u.watching
	w := &p.what
	p.by.Selected = slices.Index(watchGroupings, watchByWhat)
	s.frame()
	w.any, w.open = true, watch.Disk
	s.frame()
	s.frame()
	var parts []whatRow
	for _, r := range w.rows {
		if r.part != nil {
			parts = append(parts, r)
		}
	}
	if len(parts) != 9*3 || s.u.deviceName(parts[0].device.address) != "srv-lyo-01" || parts[0].part.name != "/data" {
		t.Fatalf("%d disks, the first of %s %s", len(parts), s.u.deviceName(parts[0].device.address), parts[0].part.name)
	}
	w.table.Tick(parts[0].key(), parts[1].key(), parts[2].key())
	s.frame()
	s.wants("3 compared")
	s.push(&w.limit)
	if p.limits == nil || len(p.limits.of) != 3 {
		t.Fatalf("the limit of %+v", p.limits)
	}
	p.limits.max.SetText("85")
	s.frame()
	s.push(&p.limits.save)
	of := map[string]bool{}
	for _, r := range parts[:3] {
		of[r.part.head.session.ID] = true
	}
	s.settle("each of them", func() bool {
		return !slices.ContainsFunc(slices.Collect(maps.Keys(of)), func(id string) bool { return s.app.askedLimits(id) == nil })
	})
	s.settle("the form closed", func() bool { return p.limits == nil })

	// Kept on a dashboard: one chart, a part of it for each device, which raises nothing.
	s.push(&w.keep)
	d := s.u.dash.draft
	if d == nil || tabs[s.u.tab.Selected].id != tabDashboard || len(d.sessions) != 3 || len(d.step().ids) != 1 {
		t.Fatalf("the dashboard begun: %+v", d)
	}
	for k, sess := range d.sessions {
		one := d.step().widgets[k][0]
		if len(one.OIDs) != 1 || one.OIDLabels[one.OIDs[0]] == "" || one.Threshold == nil || one.Threshold.Alerts() || len(d.step().calcs[k]) != 1 {
			t.Errorf("%s: %+v", sess.Targets[0], one)
		}
	}
	if problem := s.u.draftProblem(d); problem != "" {
		t.Errorf("it could not be saved: %s", problem)
	}
	s.frame()

	s.u.dash.draft = nil
	s.u.tab.Selected = indexOf(tabMonitor)
	s.frame()
	s.push(&w.none)
	if len(w.ticked()) != 0 {
		t.Error("still ticked")
	}
}

// A state says which of its words are wrong, whether they were named or are out of bounds,
// and its limit is made of words.
func TestTheLimitOfAStateIsMadeOfWords(t *testing.T) {
	w := &preset.Widget{Labels: map[string]string{"1": "unknown", "2": "normal", "3": "low", "4": "depleted"}}
	two := 2.0
	for _, c := range []struct {
		band *storage.Thresholds
		want string
	}{
		{&storage.Thresholds{Min: &two, Max: &two}, "1 3 4"},
		{&storage.Thresholds{Is: map[string]string{"4": "depleted"}}, "4"},
		{&storage.Thresholds{}, ""}, {nil, ""},
	} {
		if got := strings.Join(wrongStates(c.band, w), " "); got != c.want {
			t.Errorf("%+v: %q, want %q", c.band, got, c.want)
		}
	}
	s := newShell(t, 1200)
	v := &watchedValue{states: w, band: &storage.Thresholds{Is: map[string]string{"3": "low", "4": "depleted"}, ForSeconds: 60, AlertEnabled: true}, session: &storage.Session{ID: "x"}}
	if got := s.u.limitSays(v); got != "alert when it is low, depleted for 1m" {
		t.Errorf("said %q", got)
	}
	s.u.setLimits("Battery", []*watchedValue{v})
	f := s.u.watching.limits
	if len(f.states) != 4 || f.states[0].wrong.Value || !f.states[2].wrong.Value {
		t.Fatalf("the form: %+v", f.states)
	}
	f.states[0].wrong.Value, f.states[3].wrong.Value = true, false
	band, ok := f.band()
	if !ok || len(band.Is) != 2 || band.Is["1"] != "unknown" || band.Is["3"] != "low" || band.Max != nil {
		t.Errorf("written: %+v", band)
	}
}

// A figure is written short, and read back as it was.
func TestAFigureIsWrittenAsAPersonWould(t *testing.T) {
	for text, want := range map[string]float64{"50": 50, "1,5": 1.5, "50M": 5e7, "50 Mbit/s": 5e7, "2.5G": 2.5e9, "10k": 1e4, "80 %": 80, "-4": -4} {
		if v, ok := readFigure(text); !ok || v == nil || *v != want {
			t.Errorf("%q is read %v", text, v)
		}
	}
	if v, ok := readFigure(" "); !ok || v != nil {
		t.Errorf("nothing is %v, %v", v, ok)
	}
	for _, text := range []string{"abc", "5x", "--", "1.2.3"} {
		if v, ok := readFigure(text); ok {
			t.Errorf("%q is read %v", text, *v)
		}
	}
	for v, want := range map[float64]string{5e7: "50M", 90: "90", 0.25: "0.25", 1234567: "1234567", 1500: "1500", 15000: "15k", 2.5e9: "2500M", -5e7: "-50M"} {
		got := writeFigure(v)
		if back, ok := readFigure(got); got != want || !ok || *back != v {
			t.Errorf("%v is written %q, want %q", v, got, want)
		}
	}
}

// What the page draws is what is on screen: ten times the devices do not take ten times the
// frame.
func TestAPageOfManyDevicesIsDrawnAsQuicklyAsAFew(t *testing.T) {
	if testing.Short() {
		t.Skip("measures frames")
	}
	frame := func(each int) time.Duration {
		s := newShell(t, 1400)
		s.size.Y = 900
		n := office(t, s, each)
		n.show()
		p := &s.u.watching
		for _, site := range []string{"Paris", "Lyon", "Nantes"} {
			p.open[watchBySite+" "+site] = true
		}
		for range 5 {
			s.frame()
		}
		best := time.Hour
		for range 20 {
			began := time.Now()
			s.frame()
			best = min(best, time.Since(began))
		}
		return best
	}
	few, many := frame(8), frame(80)
	t.Logf("%v for 51 devices, %v for 483", few, many)
	if many > 4*few {
		t.Errorf("a frame takes %v for 51 devices and %v for 483", few, many)
	}
}
