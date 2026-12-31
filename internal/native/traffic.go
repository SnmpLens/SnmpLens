package native

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/traffic"
)

// The Network tab's Traffic: what goes through each port of a device and how
// much of its speed that is, read again and again while the view is drawn and
// kept nowhere (design/network-tools.md). "Keep watching" makes a session of
// the ports ticked: that is when it becomes a history and an alert. This
// window's alone.

// trafficPeriods are how often the ports are read.
var trafficPeriods = []time.Duration{5 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute}

// firstRates is how soon the second reading comes: there is no rate before it.
const firstRates = 2 * time.Second

// watchPeriods are how often a session of them polls, and maxWatched the ports
// it holds: what a preset may discover.
var watchPeriods = []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute}

const maxWatched = 64

// busyFrom and fullFrom are the shares of a port's speed from which it is
// marked.
const (
	busyFrom = 70
	fullFrom = 90
)

type trafficPage struct {
	init    bool
	targets []string
	labels  map[string]string
	device  kit.Select
	every   kit.Select
	run     widget.Clickable
	upOnly  widget.Bool
	// want is a device to read, asked for by its sheet.
	want string
	// isolated is the isolation the device was last chosen for.
	isolated int

	// on says the ports of the device of are being read. gen numbers the
	// readings asked for, so that one given up is not drawn as another's.
	on      bool
	of      string
	gen     int
	reading bool
	cancel  context.CancelFunc
	asked   time.Time
	next    time.Time

	now    *traffic.Reading
	rates  []traffic.Rate
	failed string
	shown  []traffic.Rate

	// ticked are the ports to keep watching, by their key.
	ticked            map[string]bool
	ticks             map[string]*widget.Clickable
	untick, csv, keep widget.Clickable
	table             kit.Table
	version           int
	watch             *watchDialog
}

// watchDialog asks what a session of the ports ticked alerts on.
type watchDialog struct {
	dlg kit.Dialog
	// aside is one opened from the map's own window, and drawn there.
	aside     bool
	of, label string // the device
	ports     []traffic.Port
	// speeds are those given to ports that can carry more than they do, out and
	// in, in bits per second.
	speeds       map[int][2]float64
	use, errors  widget.Editor
	dropped      widget.Editor
	forSeconds   widget.Editor
	every        kit.Select
	save, cancel widget.Clickable
}

func (p *trafficPage) ensure() {
	if p.init {
		return
	}
	p.init = true
	p.every.Selected = 1
	p.upOnly.Value = true
	p.ticked, p.ticks = map[string]bool{}, map[string]*widget.Clickable{}
}

// portKey is a port across readings: a device that restarts may give its number
// to another.
func portKey(p traffic.Port) string { return strconv.Itoa(p.Index) + "|" + p.Name }

func (p *trafficPage) period() time.Duration { return trafficPeriods[p.every.Selected] }

func (u *ui) trafficUpdate(gtx C, book *app.TargetBook) {
	p := &u.network.traffic
	p.ensure()
	p.targets, p.labels = u.askable(book)
	if open, _ := u.opensOn(p.targets, &p.isolated); len(open) > 0 {
		p.device.Selected = slices.Index(p.targets, open[0])
	}
	if p.device.Selected >= len(p.targets) {
		p.device.Selected = 0
	}
	if i := slices.Index(p.targets, p.want); i >= 0 {
		if p.device.Selected = i; !p.on || p.of != p.want {
			p.stop()
			p.start(p.want)
		}
	}
	p.want = ""
	chosen := ""
	if len(p.targets) > 0 {
		chosen = p.targets[p.device.Selected]
	}
	if p.run.Clicked(gtx) && chosen != "" {
		if p.on {
			p.stop()
		} else {
			p.start(chosen)
		}
	}
	if p.on && p.of != chosen {
		// Another device chosen while one is read: it is read instead.
		if p.stop(); chosen != "" {
			p.start(chosen)
		}
	}
	if p.upOnly.Update(gtx) {
		p.find()
	}
	for _, r := range p.shown {
		if k := portKey(r.Port); clickOf(p.ticks, k).Clicked(gtx) {
			if p.ticked[k] {
				delete(p.ticked, k)
			} else if len(p.ticked) == maxWatched {
				u.m.tell(message{key: "native.traffic.tooMany", args: []any{"max", maxWatched}}, kit.StateWarn)
			} else {
				p.ticked[k] = true
			}
		}
	}
	if p.untick.Clicked(gtx) {
		clear(p.ticked)
	}
	if p.csv.Clicked(gtx) {
		u.saveTraffic()
	}
	if p.keep.Clicked(gtx) && len(p.ticked) > 0 {
		p.watch = newWatch(p.of, cmpOr(p.labels[p.of], p.of), p.tickedPorts())
	}
	u.watchUpdate(gtx)
	u.readTraffic(gtx)
}

func (p *trafficPage) start(device string) {
	p.on, p.of, p.next = true, device, time.Time{}
	p.now, p.rates, p.shown, p.failed = nil, nil, nil, ""
	clear(p.ticked)
	p.version++
}

// stop gives up the reading under way and leaves what was read on screen.
func (p *trafficPage) stop() {
	p.on = false
	p.gen++
	if p.cancel != nil {
		p.cancel()
	}
	p.cancel, p.reading = nil, false
}

// readTraffic reads the ports when it is time to. Only the view being drawn
// calls it, so nothing is asked of the device once another is.
func (u *ui) readTraffic(gtx C) {
	p := &u.network.traffic
	if !p.on || p.reading || u.away() {
		return
	}
	next := p.next
	if at := p.asked.Add(p.period()); p.now != nil && at.Before(next) {
		next = at // a shorter period chosen since
	}
	if gtx.Now.Before(next) {
		gtx.Execute(op.InvalidateCmd{At: next})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.gen++
	p.reading, p.cancel, p.asked = true, cancel, gtx.Now
	gen, device, before, src := p.gen, p.of, p.now, u.app
	go func() {
		defer cancel()
		r, err := src.ReadTraffic(ctx, device, before)
		ended := time.Now()
		u.m.post(func() {
			if p.gen != gen {
				return
			}
			p.reading, p.cancel = false, nil
			// A period after the last began, and a second of rest at least for
			// a device that takes as long to answer.
			if p.next = p.asked.Add(p.period()); p.next.Before(ended.Add(time.Second)) {
				p.next = ended.Add(time.Second)
			}
			if err != nil {
				p.failed = u.reason(err)
				return
			}
			p.took(r, ended)
		})
	}()
}

// took is a reading arriving. One that comes long after the last, the view left
// for another or the device silent, begins again: the rate between them would
// be the average of all that time, under a title that says now.
func (p *trafficPage) took(r *traffic.Reading, ended time.Time) {
	before := p.now
	if before != nil && r.At.Sub(before.At) > 3*p.period() {
		before = nil
	}
	if before == nil {
		p.next = ended.Add(min(firstRates, p.period()))
	}
	p.now, p.rates, p.failed = r, traffic.Between(before, r), ""
	here := map[string]bool{}
	for _, port := range r.Ports {
		here[portKey(port)] = true
	}
	for k := range p.ticked {
		if !here[k] {
			delete(p.ticked, k)
		}
	}
	p.find()
}

// find is the rows the table shows. A port ticked stays, up or not: what is
// going to be watched is not hidden.
func (p *trafficPage) find() {
	p.shown = p.shown[:0:0]
	for _, r := range p.rates {
		if r.Up || !p.upOnly.Value || p.ticked[portKey(r.Port)] {
			p.shown = append(p.shown, r)
		}
	}
	p.version++
}

func (p *trafficPage) tooFast() bool {
	return slices.ContainsFunc(p.shown, func(r traffic.Rate) bool { return r.TooFast })
}

// saveTraffic writes the ports shown as CSV, the figures in full.
func (u *ui) saveTraffic() {
	p := &u.network.traffic
	figure := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
	lines := []string{"port,ifIndex,description,state,speed(bit/s),in(bit/s),in(%),out(bit/s),out(%),errorsIn(%),errorsOut(%)"}
	for _, r := range p.shown {
		speed := ""
		if r.Speed > 0 {
			speed = strconv.FormatFloat(r.Speed, 'f', -1, 64)
		}
		lines = append(lines, csvRow(r.Name, strconv.Itoa(r.Index), r.Alias, portStates[stateOfPort(r.Port)], speed,
			figure(r.In.Bits), figure(r.In.Use), figure(r.Out.Bits), figure(r.Out.Use), figure(r.In.Errors), figure(r.Out.Errors)))
	}
	u.saveExport(export{name: "traffic-" + notFileChars.ReplaceAllString(p.of, "_") + "-" + fileStamp(time.Now()) + ".csv",
		filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}

// The states of a port, as a file names them.
var portStates = []string{"up", "down", "disabled"}

func stateOfPort(p traffic.Port) int {
	switch {
	case p.Up:
		return 0
	case p.Enabled:
		return 1
	}
	return 2
}

func (p *trafficPage) tickedPorts() []traffic.Port {
	var ports []traffic.Port
	for _, r := range p.rates {
		if p.ticked[portKey(r.Port)] {
			ports = append(ports, r.Port)
		}
	}
	return ports
}

func newWatch(of, label string, ports []traffic.Port) *watchDialog {
	d := &watchDialog{of: of, label: label, ports: ports}
	for _, ed := range []*widget.Editor{&d.use, &d.errors, &d.dropped, &d.forSeconds} {
		ed.SingleLine, ed.Submit = true, true
	}
	d.use.SetText(strconv.Itoa(fullFrom))
	d.errors.SetText("1")
	d.dropped.SetText("1")
	d.forSeconds.SetText("300")
	d.every.Selected = 2
	return d
}

// counts says whether one of the ports has something a formula reads.
func (d *watchDialog) counts(formula func(traffic.Port) string) bool {
	return slices.ContainsFunc(d.ports, func(p traffic.Port) bool { return formula(p) != "" })
}

// cannotFollow is a port whose counters go round between two polls at its
// speed, and the longest period that follows it, 0 when none does.
func (d *watchDialog) cannotFollow() (port *traffic.Port, longest time.Duration) {
	every := watchPeriods[d.every.Selected]
	for i, p := range d.ports {
		if p.Follows(every) {
			continue
		}
		at := time.Duration(0)
		for _, w := range watchPeriods {
			if p.Follows(w) {
				at = w
			}
		}
		if port == nil || at < longest {
			port, longest = &d.ports[i], at
		}
	}
	return port, longest
}

// values are what the session computes and the bands it is watched with: each
// port's share of its speed both ways, or its rate when the speed is not known,
// and its errors.
func (u *ui) watchValues(d *watchDialog) ([]calc.Value, map[string]*storage.Thresholds) {
	forSeconds := 0
	if f := bandNumber(d.forSeconds.Text()); f != nil && *f > 0 {
		forSeconds = int(*f)
	}
	var values []calc.Value
	bands := map[string]*storage.Thresholds{}
	add := func(formula, name, unit string, limit *float64) {
		if formula == "" {
			return
		}
		v := calc.Value{Key: calc.Key(formula, ""), Name: name, Formula: formula, Unit: unit}
		values = append(values, v)
		if limit != nil {
			bands[v.Key] = &storage.Thresholds{Max: limit, ForSeconds: forSeconds, AlertEnabled: true}
		}
	}
	for _, p := range d.ports {
		for _, out := range []bool{false, true} {
			name := u.tr.T("native.traffic.seriesIn", "port", p.Name)
			if out {
				name = u.tr.T("native.traffic.seriesOut", "port", p.Name)
			}
			real := d.speeds[p.Index][1]
			if out {
				real = d.speeds[p.Index][0]
			}
			if f := p.UseFormula(out); real > 0 && p.BitsFormula(out) != "" {
				add(realUseFormula(p, out, real), name, "%", bandNumber(d.use.Text()))
			} else if f != "" {
				add(f, name, "%", bandNumber(d.use.Text()))
			} else {
				add(p.BitsFormula(out), name, "bit/s", nil)
			}
			dropped := u.tr.T("native.traffic.seriesDroppedIn", "port", p.Name)
			if out {
				dropped = u.tr.T("native.traffic.seriesDroppedOut", "port", p.Name)
			}
			add(p.DroppedFormula(out), dropped, "/s", bandNumber(d.dropped.Text()))
		}
		add(p.ErrorsFormula(false), u.tr.T("native.traffic.seriesErrors", "port", p.Name), "%", bandNumber(d.errors.Text()))
	}
	return values, bands
}

// objectsRead is how many objects a round of values asks of the device.
func objectsRead(values []calc.Value) int {
	seen := map[string]bool{}
	for _, v := range values {
		if f, err := calc.Parse(v.Formula); err == nil {
			for _, oid := range f.OIDs() {
				seen[oid] = true
			}
		}
	}
	return len(seen)
}

func (u *ui) watchUpdate(gtx C) {
	p := &u.network.traffic
	d := p.watch
	if d == nil {
		return
	}
	entered := submitted(gtx, &d.use, &d.errors, &d.dropped, &d.forSeconds)
	if d.dlg.Dismissed(gtx) || d.cancel.Clicked(gtx) {
		p.watch = nil
		return
	}
	if port, _ := d.cannotFollow(); !(d.save.Clicked(gtx) || entered) || port != nil {
		return
	}
	p.watch = nil
	values, bands := u.watchValues(d)
	form := app.PollForm{Name: u.tr.T("native.traffic.session", "device", d.label), Calcs: values, Targets: []string{d.of},
		IntervalMs: int(watchPeriods[d.every.Selected] / time.Millisecond), Thresholds: bands,
		DefaultLabel: u.tr.T("profiles.defaultShort"), OwnLabel: u.tr.T("profiles.customShort")}
	count, shown := len(d.ports), u.anon.shownTarget(map[string]string{d.of: d.label}, d.of)
	clear(p.ticked)
	u.startWatch(form, message{key: "native.traffic.watched", args: []any{"count", count, "device", shown}})
}
