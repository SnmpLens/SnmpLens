package native

import (
	"cmp"
	"image"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/topology"
)

// The list of the Monitoring page over a period (design/availability.md): the same devices,
// gathered the same way, by how much of the time they answered. What is now is one of the
// periods, so there is no page beside the other.

// availabilitySource is what it asks of the application.
type availabilitySource interface {
	Availability(q availability.Query) (availability.Answer, error)
	AvailabilityGoal() availability.Goal
	SetAvailabilityGoal(g availability.Goal) error
}

// availSpans are the periods of the list, now being the first.
var availSpans = []time.Duration{0, 24 * time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour, 90 * 24 * time.Hour}

const (
	// availAge is how old the figures are let become while they are looked at, and
	// availAgain when they are asked for again after nobody could give them.
	availAge   = time.Minute
	availAgain = 10 * time.Second
)

// What of the devices is kept in the list, in the order of the chips.
const (
	availAll = iota
	availBelow
	availCut
	availLittle
)

// availPage is the state of the list.
type availPage struct {
	nav   kit.Choice
	span  int // the period shown, 0 for the list as it is now
	by    kit.Select
	list  kit.Table
	rows  []watchRow
	rev   int
	made  availMade
	all   availRead
	only  int
	chips [4]widget.Clickable
	// counts are how many devices each chip keeps.
	counts [4]int
	strips map[string]*availStrip
	beside string

	goal      availability.Goal
	goalKnown bool
	goalPop   kit.Popover
	aim       widget.Clickable
	goalForm  goalForm

	exportPop                 kit.Popover
	export                    widget.Clickable
	sheet, detail, png, paper widget.Clickable
}

// goalForm is what is typed of the goal.
type goalForm struct {
	share, measured widget.Editor
	typing          bool
}

// availMade is what the rows were made of.
type availMade struct {
	book, read int
	by         string
	searched   string
	only       int
	opened     string
	whereAt    time.Time
	locale     string
	labels     *app.TargetBook
	anon       bool
	goal       availability.Goal
}

// availRead is what was answered of a period.
type availRead struct {
	span  time.Duration
	edges []int64
	now   int64
	of    map[string]*availability.Device
	// filling says that what was read before is still being gone through.
	filling bool
	err     error
	known   bool
	rev     int
	// at is when it was asked last, and gen which question is waited for.
	at     time.Time
	asking bool
	gen    int
}

// availEdges cuts the time up to now in days, which begin at midnight here, in hours when
// it is one day at most, and in pieces of two minutes when it is an hour.
func availEdges(now time.Time, span time.Duration) []int64 {
	now = now.Local()
	from := now.Add(-span)
	next := func(t time.Time) time.Time {
		switch {
		case span <= time.Hour:
			return t.Truncate(2 * time.Minute).Add(2 * time.Minute)
		case span <= 24*time.Hour:
			// By the minutes that are written: a zone may be half an hour off.
			return t.Add(time.Hour - time.Duration(t.Minute())*time.Minute - time.Duration(t.Second())*time.Second - time.Duration(t.Nanosecond()))
		}
		y, m, d := t.Date()
		return time.Date(y, m, d+1, 0, 0, 0, 0, t.Location())
	}
	edges := []int64{from.UnixMilli()}
	for t := next(from); t.Before(now); {
		if at := t.UnixMilli(); at > edges[len(edges)-1] {
			edges = append(edges, at)
		}
		n := next(t)
		if !n.After(t) { // a day whose midnight the clocks went over
			n = t.Add(24 * time.Hour)
		}
		t = n
	}
	if end := now.UnixMilli(); end > edges[len(edges)-1] {
		edges = append(edges, end)
	}
	return edges
}

// askAvailability asks for what r shows of span when it does not have it, or has had it for a
// while. Nothing is asked by a page that is not drawn.
func (u *ui) askAvailability(gtx C, r *availRead, span time.Duration, targets []string, listed bool) {
	if r.span != span {
		*r = availRead{span: span, gen: r.gen + 1, rev: r.rev + 1}
	}
	wait := availAge
	if r.err != nil {
		wait = availAgain
	}
	if r.asking || !r.at.IsZero() && gtx.Now.Sub(r.at) < wait || u.away() && r.known {
		return
	}
	r.asking, r.at = true, gtx.Now
	edges, gen := availEdges(gtx.Now, span), r.gen
	go func() {
		got, err := u.app.Availability(availability.Query{Edges: edges, Targets: targets, Listed: listed})
		goal := u.app.AvailabilityGoal()
		u.m.post(func() {
			if r.gen != gen {
				return
			}
			r.asking, r.err = false, err
			r.rev++
			if err != nil {
				return
			}
			if a := &u.watching.avail; !a.goalForm.typing {
				a.goal, a.goalKnown = goal, true
			}
			r.known, r.edges, r.now, r.filling = true, edges, got.Now, got.Filling
			r.of = make(map[string]*availability.Device, len(got.Devices))
			for i := range got.Devices {
				r.of[got.Devices[i].Target] = &got.Devices[i]
			}
		})
	}()
}

// device is what is known of one: that nothing is, when it was given none.
func (r *availRead) device(address string) *availability.Device {
	if d := r.of[address]; d != nil {
		return d
	}
	d := &availability.Device{Target: address}
	if n := len(r.edges); n > 1 {
		d.Unknown = max(r.end()-r.edges[0], 0)
		for i := range n - 1 {
			d.Parts = append(d.Parts, availability.Part{I: i, Sums: availability.Sums{Unknown: max(min(r.edges[i+1], r.end())-r.edges[i], 0)}})
		}
		r.of[address] = d
	}
	return d
}

// end is where the time there is anything to say of ends.
func (r *availRead) end() int64 { return min(r.now, r.edges[len(r.edges)-1]) }

// availGroupings are what the devices are gathered by over a period: what is watched of them
// says nothing of whether they answered.
var availGroupings = []string{watchBySite, watchByGroup, watchByKind, watchByNone}

// availGrouping is the one of the list, by site when it was by what is watched.
func (p *watchPage) availGrouping() string {
	if by := p.grouping(); by != watchByWhat {
		return by
	}
	return watchBySite
}

// overPeriod says that the list is of a period and not of what is now.
func (p *watchPage) overPeriod() bool { return p.avail.span > 0 }

// showPeriod has the list be of one of its periods, and the device beside it with it.
func (u *ui) showPeriod(span int) {
	p := &u.watching
	a := &p.avail
	a.span, a.only = span, availAll
	a.list.Forget()
	a.goalPop.Close()
	a.exportPop.Close()
	if p.pane != nil {
		p.pane.follow(a.span)
	}
}

// follow shows, in the panel of a device, the period the list is of.
func (p *watchPane) follow(span int) {
	p.answered = span > 0
	if i := slices.Index(paneSpans, availSpans[span]); i >= 0 {
		p.showSpan(i)
	}
}

func (u *ui) availUpdate(gtx C) {
	p := &u.watching
	a := &p.avail
	if a.strips == nil {
		a.strips = map[string]*availStrip{}
	}
	if a.nav.Update(gtx) {
		u.showPeriod(a.nav.Selected)
	}
	a.nav.Selected = a.span
	if !p.overPeriod() {
		return
	}
	if a.by.Update(gtx, len(availGroupings)) {
		p.by.Selected = slices.Index(watchGroupings, availGroupings[a.by.Selected])
		a.list.Forget()
	}
	a.by.Selected = slices.Index(availGroupings, p.availGrouping())
	for i := range a.chips {
		if a.chips[i].Clicked(gtx) {
			if a.only == i {
				i = availAll // pressed again, it lets go
			}
			a.only = i
		}
	}
	u.goalUpdate(gtx)
	u.availExportsUpdate(gtx)
	u.askAvailability(gtx, &a.all, availSpans[a.span], nil, false)
	for _, ev := range a.list.Update(gtx) {
		if ev.Row < 0 || ev.Row >= len(a.rows) {
			continue
		}
		row := a.rows[ev.Row]
		pressed := ev.Kind == kit.TableClick
		switch {
		case pressed && row.group != nil && !row.group.wrong:
			p.open[p.availGrouping()+" "+row.group.key] = !row.group.open
		case (pressed || ev.Kind == kit.TableKey && (ev.Name == key.NameReturn || ev.Name == key.NameEnter)) && row.device != nil:
			u.openWatched(row.device.address, nil)
			if p.pane != nil {
				p.pane.follow(a.span)
			}
		}
	}
	u.makeAvailRows(gtx)
}

// goalUpdate reads the two fields of the goal, which are kept when they are left.
func (u *ui) goalUpdate(gtx C) {
	a := &u.watching.avail
	f := &a.goalForm
	was := a.goalPop.IsOpen()
	if was {
		a.goalPop.Update(gtx)
	}
	if a.aim.Clicked(gtx) {
		if was {
			a.goalPop.Close()
		} else {
			a.exportPop.Close()
			a.goalPop.Open()
			single(&f.share, percentTyped(a.goal.Share))
			single(&f.measured, percentTyped(a.goal.Measured))
			f.share.Submit, f.measured.Submit = true, true
		}
	}
	enter := submitted(gtx, &f.share, &f.measured)
	typing := a.goalPop.IsOpen() && (gtx.Focused(&f.share) || gtx.Focused(&f.measured))
	if f.typing && !typing || enter {
		u.keepGoal()
	}
	f.typing = typing
}

// percentTyped is a percentage as a field holds it.
func percentTyped(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// typed is the goal the fields say, and whether they say one.
func (f *goalForm) typed() (g availability.Goal, ok bool) {
	read := func(ed *widget.Editor) float64 {
		s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(ed.Text()), "%"))
		v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
		if err != nil {
			return -1
		}
		return v
	}
	g = availability.Goal{Share: read(&f.share), Measured: read(&f.measured)}
	return g, g.Check() == nil
}

// keepGoal keeps what was typed, or puts back what there was when it is no goal.
func (u *ui) keepGoal() {
	a := &u.watching.avail
	g, ok := a.goalForm.typed()
	was := a.goal
	switch {
	case !ok:
		u.m.tell(message{key: "native.avail.badGoal"}, kit.StateBad)
		a.goalForm.share.SetText(percentTyped(was.Share))
		a.goalForm.measured.SetText(percentTyped(was.Measured))
	case g != was:
		a.goal = g
		go func() {
			if err := u.app.SetAvailabilityGoal(g); err != nil {
				u.failed(err)
				u.m.post(func() { a.goal = was })
			}
		}()
	}
}

// groupsOf gathers devices by site, by group or by kind, those nobody says anything of last.
func (u *ui) groupsOf(devices []*watchedDevice, by string) []*watchGroup {
	of := map[string]*watchGroup{}
	var groups []*watchGroup
	for _, d := range devices {
		where := u.watching.where[d.address]
		g := watchGroup{}
		switch by {
		case watchBySite:
			g.key, g.name = topology.SiteKey(where.site), where.site
		case watchByGroup:
			g.key, g.name = where.group, where.group
		case watchByKind:
			g.key, g.name, g.icon = where.kind, u.tr.T(topoKindKey(where.kind)), topoKindIcon(where.kind)
		}
		if of[g.key] == nil {
			of[g.key], groups = &g, append(groups, &g)
		}
		of[g.key].devices = append(of[g.key].devices, d)
	}
	slices.SortStableFunc(groups, func(a, b *watchGroup) int {
		return cmp.Or(cmp.Compare(b2i(a.key == ""), b2i(b.key == "")), kit.NaturalCompare(a.name, b.name))
	})
	return groups
}

// opens says whether a group is, among all that are listed.
func (p *watchPage) opens(by, key string, devices, groups int) bool {
	if chosen, said := p.open[by+" "+key]; said {
		return chosen
	}
	return devices <= watchFewDevices || groups == 1
}

// makeAvailRows lists the devices again when something they are listed by has changed.
func (u *ui) makeAvailRows(gtx C) {
	p := &u.watching
	a := &p.avail
	u.watchPlaces(gtx)
	by := p.availGrouping()
	var opened strings.Builder
	for _, k := range slices.Sorted(maps.Keys(p.open)) {
		if p.open[k] {
			opened.WriteByte('+')
		}
		opened.WriteString(k + "\n")
	}
	now := availMade{book: len(p.book.devices), read: a.all.rev, by: by, searched: p.searched, only: a.only, opened: opened.String(),
		whereAt: p.whereAt, locale: u.tr.Locale(), labels: u.known.book, anon: u.anon.on, goal: a.goal}
	if now == a.made {
		return
	}
	a.made = now
	a.rev++
	a.rows, a.counts = a.rows[:0], [4]int{}
	if !a.all.known {
		return
	}
	var below, all []*watchedDevice
	share := map[*watchedDevice]float64{}
	for _, d := range p.book.devices {
		if p.searched != "" {
			if ok, _ := u.deviceMatches(d, u.deviceName(d.address), p.searched); !ok {
				continue
			}
		}
		of := a.all.device(d.address)
		judged := a.goal.Judge(of.Sums)
		in := [4]bool{true, judged == availability.Below, of.Outages > 0, judged == availability.Little}
		for i, yes := range in {
			a.counts[i] += b2i(yes)
		}
		if !in[a.only] {
			continue
		}
		all = append(all, d)
		if judged == availability.Below {
			below = append(below, d)
			share[d], _ = of.Share()
		}
	}
	byName := func(a, b *watchedDevice) int {
		return kit.NaturalCompare(u.deviceName(a.address), u.deviceName(b.address))
	}
	put := func(g *watchGroup) {
		a.rows = append(a.rows, watchRow{group: g})
		if !g.open {
			return
		}
		for _, d := range g.devices {
			if _, above := share[d]; above && !g.wrong {
				continue
			}
			a.rows = append(a.rows, watchRow{device: d})
		}
	}
	if len(below) > 0 {
		slices.SortStableFunc(below, func(a, b *watchedDevice) int { return cmp.Or(cmp.Compare(share[a], share[b]), byName(a, b)) })
		put(&watchGroup{key: "!", devices: below, wrong: true, open: true})
	}
	groups := u.groupsOf(all, by)
	for _, g := range groups {
		slices.SortStableFunc(g.devices, byName)
		g.open = p.opens(by, g.key, len(all), len(groups)) || p.searched != "" || a.only != availAll
		put(g)
	}
}

// availStrip is the bars of a device, and the pointer over them.
type availStrip struct {
	hover bool
	at    image.Point
}

func (a *availPage) strip(address string) *availStrip {
	if a.strips[address] == nil {
		a.strips[address] = &availStrip{}
	}
	return a.strips[address]
}
