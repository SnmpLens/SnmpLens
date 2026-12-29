package native

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// The page of a simulated device: what it is set to, what it breaks down with and
// how it answers, all of it at once and while it runs, and under it what changed
// as a manager reads it. What there is to set is its model's file's to say
// (pkg/simulator, controls.go), in the file's own words.

// simPageSource is what the page asks of the application.
type simPageSource interface {
	SimulatedPage(id string) (simulator.DevicePage, error)
	SetSimulatedControl(id, key string, v float64, keep bool) error
	ReleaseSimulatedControl(id, key string) error
	PilotSimulated(id string, p simulator.Pilot) error
	RestoreSimulated(id string) error
	BreakSimulated(id, breakdown string, row int) error
	MendSimulated(id, breakdown string, row int) error
	TrySimulated(id string, d simulator.BreakdownDraft, row int) error
	KeepSimulatedBreakdown(id string, d simulator.BreakdownDraft, name string) error
	DropSimulatedBreakdown(id, breakdown string) error
}

// simPagePoll is how often the page of a running device is read again: its levels
// move.
const simPagePoll = time.Second

type simPage struct {
	id   string
	list widget.List

	data    simulator.DevicePage
	read    bool
	reading bool
	readAt  time.Time
	failed  string

	back, start, stop, target, configure, export, restore, create widget.Clickable

	sliders map[string]*kit.Slider
	states  map[string]*kit.Select
	// walls are which row is chosen of the settings there are many of, by group.
	walls map[string]*kit.Choice
	// modes are what gives a value back, or holds it, and shapings what opens how it goes.
	modes, shapings map[string]*widget.Clickable
	tips            map[string]*kit.Tip
	breaks          map[string]*breakRow
	mends           map[string]*widget.Clickable
	answers         faultsForm
	form            *breakForm
	pilot           pilotForm
	shaping         *shapeForm
	// dropping is the breakdown whose deletion is asked again.
	dropping string

	// queue is what was set and is still to be sent, the last of each alone, and
	// shown what the page says meanwhile, by key.
	queue   []simSetting
	shown   map[string]float64
	sending bool
	// wants is how the device was last asked to live, until it says so itself, and
	// tookAt when it was last read.
	wants  *simulator.Pilot
	tookAt time.Time

	allChanges bool
	more       widget.Clickable
}

// simSetting is a control's new value, or something else to do in its turn.
type simSetting struct {
	key  string
	to   float64
	keep bool
	do   func() error
}

type breakRow struct {
	run, drop widget.Clickable
	which     kit.Select
}

func made[K comparable, V any](m map[K]*V, k K) *V {
	v := m[k]
	if v == nil {
		v = new(V)
		m[k] = v
	}
	return v
}

func (u *ui) openSimPage(dev app.SimulatedDevice) {
	p := &simPage{id: dev.ID, sliders: map[string]*kit.Slider{}, states: map[string]*kit.Select{}, walls: map[string]*kit.Choice{}, modes: map[string]*widget.Clickable{}, shapings: map[string]*widget.Clickable{}, tips: map[string]*kit.Tip{},
		breaks: map[string]*breakRow{}, mends: map[string]*widget.Clickable{}, shown: map[string]float64{}}
	p.list.Axis = layout.Vertical
	p.answers.load(dev.Faults)
	u.sim.page = p
	u.readSimPage()
}

// openSimulatedNamed opens the simulator, and the page of the device of that name once
// the devices are read.
func (u *ui) openSimulatedNamed(name string) {
	u.openSimulator()
	u.sim.wanted = name
}

func (p *simPage) escape(d *simDialog) {
	switch {
	case p.form != nil:
		p.form = nil
	case p.shaping != nil:
		p.shaping = nil
	default:
		d.page = nil
	}
}

// readSimPage reads the page again, unless something set is on its way: what it
// says then would be from before.
func (u *ui) readSimPage() {
	p := u.sim.page
	if p == nil || p.reading || p.sending || len(p.queue) > 0 {
		return
	}
	p.reading = true
	src, id := u.app, p.id
	go func() {
		data, err := src.SimulatedPage(id)
		u.m.post(func() {
			p.reading = false
			if !p.sending && len(p.queue) == 0 {
				p.take(data, err)
			}
		})
	}()
}

func (p *simPage) take(data simulator.DevicePage, err error) {
	p.read, p.data, p.failed, p.wants, p.tookAt = true, data, "", nil, time.Now()
	if err != nil {
		p.failed = err.Error()
	}
	clear(p.shown)
}

// set has the device set to v, in its turn: a slider drawn along sends where it is
// when the last answer came, and not everywhere it was.
func (u *ui) set(p *simPage, key string, v float64, keep bool) {
	p.shown[key] = v
	i := len(p.queue) - 1
	for i >= 0 && p.queue[i].do == nil && p.queue[i].key != key {
		i--
	}
	if i >= 0 && p.queue[i].do == nil {
		p.queue[i].to, p.queue[i].keep = v, keep || p.queue[i].keep
	} else {
		p.queue = append(p.queue, simSetting{key: key, to: v, keep: keep})
	}
	u.sendSettings(p)
}

func (u *ui) sendSettings(p *simPage) {
	if p.sending || len(p.queue) == 0 {
		return
	}
	p.sending = true
	list := p.queue
	p.queue = nil
	src, id := u.app, p.id
	go func() {
		var failed error
		for _, s := range list {
			do := s.do
			if do == nil {
				do = func() error { return src.SetSimulatedControl(id, s.key, s.to, s.keep) }
			}
			if err := do(); err != nil {
				failed = err
			}
		}
		data, err := src.SimulatedPage(id)
		u.m.post(func() {
			p.sending = false
			if failed != nil {
				u.m.tell(plainError(failed), kit.StateBad)
			}
			if len(p.queue) > 0 {
				u.sendSettings(p)
				return
			}
			p.take(data, err)
		})
	}()
}

// simDo does something to the device of the page, and reads it again.
func (u *ui) simDo(p *simPage, do func() error, done func()) {
	go func() {
		err := do()
		u.m.post(func() {
			if err != nil {
				u.m.tell(plainError(err), kit.StateBad)
			} else if done != nil {
				done()
			}
			p.readAt = time.Time{}
			u.readSimulator(false)
		})
	}()
}

// at is where a control is, as the page shows it.
func (p *simPage) at(c *simulator.PageControl) float64 {
	if v, ok := p.shown[c.Key]; ok {
		return v
	}
	return c.Value
}

// levelRange is what a slider goes between, by ones where the file gives no step.
func levelRange(l *simulator.Level) kit.Range {
	r := kit.Range{Min: l.Min, Max: l.Max, Step: l.Step}
	if r.Step == 0 && r.Max-r.Min >= 20 {
		r.Step = 1
	}
	return r
}

func (u *ui) updateSimPage(gtx C) {
	d := &u.sim
	p := d.page
	dev, ok := d.device(p.id)
	if !ok {
		d.page = nil
		return
	}
	src, id, name := u.app, p.id, dev.Name
	if p.form != nil {
		u.updateBreakForm(gtx, p, dev)
		if p.form != nil {
			return
		}
	}
	if p.shaping != nil {
		u.updateShapeForm(gtx, p)
		if p.shaping != nil {
			return
		}
	}
	if p.back.Clicked(gtx) {
		d.page = nil
		return
	}
	if gtx.Now.Sub(p.readAt) >= simPagePoll {
		p.readAt = gtx.Now
		u.readSimPage()
	}
	gtx.Execute(op.InvalidateCmd{At: p.readAt.Add(simPagePoll)})

	startFailed := func(err error) message {
		return message{key: "simulator.startFailed", args: []any{"name", name, "error", err.Error()}}
	}
	again := func() { p.readAt = time.Time{} }
	if p.start.Clicked(gtx) && !d.busy[id] {
		u.simAct(id, func() error { return src.SimulatorStartDevice(id) }, startFailed, again)
	}
	if p.stop.Clicked(gtx) && !d.busy[id] {
		u.simAct(id, func() error { return src.SimulatorStopDevice(id) }, startFailed, again)
	}
	if p.target.Clicked(gtx) {
		u.simAsTarget(id)
	}
	if p.configure.Clicked(gtx) {
		u.editSimulated(dev)
	}
	if p.export.Clicked(gtx) {
		model := u.modelName(u.modelOf(dev.Model), dev.Model)
		go func() {
			path, err := src.SimulatorExportModelDialog(dev.Model)
			switch {
			case err != nil:
				u.m.tell(plainError(err), kit.StateBad)
			case path != "":
				u.m.tell(message{key: "simulator.models.exported", args: []any{"name", model, "path", path}}, kit.StateGood)
			}
		}()
	}
	if p.restore.Clicked(gtx) {
		p.queue = nil
		u.simDo(p, func() error { return src.RestoreSimulated(id) }, nil)
	}
	if p.more.Clicked(gtx) {
		p.allChanges = !p.allChanges
	}

	u.updateSimPilot(gtx, p)
	for of, w := range p.walls {
		if !w.Update(gtx) {
			continue
		}
		// The one looked at is the one a breakdown is about.
		for i := range p.data.Breakdowns {
			if b := &p.data.Breakdowns[i]; b.Each != "" && strings.HasSuffix(of, "/"+b.Each) && w.Selected < b.Rows {
				made(p.breaks, b.ID).which.Selected = w.Selected
			}
		}
	}
	for i := range p.data.Controls {
		c := &p.data.Controls[i]
		if !p.shows(c) {
			continue
		}
		u.updateMode(gtx, p, c)
		if c.Level != nil {
			s := made(p.sliders, c.Key)
			if moved, done := s.Update(gtx, levelRange(c.Level), p.at(c)); moved || done {
				u.set(p, c.Key, s.Value, done)
			}
			continue
		}
		s := made(p.states, c.Key)
		if s.Update(gtx, len(c.States)) && s.Selected < len(c.States) {
			u.set(p, c.Key, float64(c.States[s.Selected].Value), true)
		}
		s.Selected = max(0, stateAt(c.States, p.at(c)))
	}

	for i := range p.data.Breakdowns {
		b := &p.data.Breakdowns[i]
		r := made(p.breaks, b.ID)
		r.which.Update(gtx, b.Rows)
		if r.run.Clicked(gtx) {
			row := 0
			if b.Rows > 0 {
				row = min(r.which.Selected, b.Rows-1) + 1
			}
			u.simDo(p, func() error { return src.BreakSimulated(id, b.ID, row) }, nil)
		}
		if r.drop.Clicked(gtx) {
			if p.dropping != b.ID {
				p.dropping = b.ID
			} else {
				p.dropping = ""
				u.simDo(p, func() error { return src.DropSimulatedBreakdown(id, b.ID) }, nil)
			}
		}
	}
	for _, r := range p.data.Runs {
		if made(p.mends, runKey(r)).Clicked(gtx) {
			u.simDo(p, func() error { return src.MendSimulated(id, r.ID, r.Row) }, nil)
		}
	}
	if p.create.Clicked(gtx) {
		p.form = newBreakForm(p)
	}

	p.answers.follow(dev.Faults)
	if f, changed := p.answers.update(gtx, p.data.Parts); changed {
		u.simDo(p, func() error {
			err := src.SimulatorSetFaults(id, f)
			if err != nil {
				u.m.post(func() { p.answers.dirty = false })
			}
			return err
		}, nil)
	}
}

func runKey(r simulator.PageRun) string { return r.ID + "/" + strconv.Itoa(r.Row) }

// stateAt is which of states a value is, -1 for none.
func stateAt(states []simulator.State, v float64) int {
	return slices.IndexFunc(states, func(s simulator.State) bool { return float64(s.Value) == v })
}

// simAsTarget adds a simulated device to the targets, or brings its target up to
// date.
func (u *ui) simAsTarget(id string) {
	src := u.app
	go func() {
		t, err := src.AddSimulatedTarget(id)
		if err != nil {
			u.m.tell(plainError(err), kit.StateBad)
			return
		}
		key := "simulator.targetUpdated"
		if t.Added {
			key = "simulator.targetAdded"
		}
		u.m.tell(message{key: key, args: []any{"address", t.Target, "version", t.Version}}, kit.StateGood)
		u.m.refreshHead()
	}()
}

// simText is what a model's file says, in the window's language when the file has
// it, about a row where there is one.
func (u *ui) simText(m *simulator.ModelInfo, s string, at simulator.Spot) string {
	if m != nil {
		if said := m.Texts[u.tr.Locale()][s]; said != "" {
			s = said
		}
	}
	return simulator.NameAt(s, at)
}

// simNamed is the same for something whose name may not say which row it is about.
func (u *ui) simNamed(m *simulator.ModelInfo, s string, at simulator.Spot) string {
	name := u.simText(m, s, at)
	if at.Row > 0 && !simulator.Numbered(s) {
		return u.tr.T("native.simpage.numbered", "name", name, "n", spotNumber(at))
	}
	return name
}

// spotNumber is which row at is, as its device numbers it or as a person counts them:
// 2/14 for the fourteenth port of the second member.
func spotNumber(at simulator.Spot) string {
	if at.Number != "" {
		return at.Number
	}
	if at.Of > 0 {
		return strconv.Itoa(at.Of) + "/" + strconv.Itoa(at.Place)
	}
	return strconv.Itoa(at.Row)
}

// finer are the units a level may be written in when it has many figures, each a
// thousand times the one before.
var finer = map[string][]string{
	"ns":   {"ns", "µs", "ms", "s"},
	"ps/s": {"ps/s", "ns/s", "µs/s"},
}

// levelSays writes a level with its unit in the window's language, no finer than its step.
func (u *ui) levelSays(v float64, unit string, step float64) string {
	digits := 0
	switch units, i := finer[unit], 0; {
	case math.Abs(v) >= 1000 && units != nil:
		for ; math.Abs(v) >= 1000 && i < len(units)-1; i++ {
			v /= 1000
		}
		unit = units[i]
		if math.Abs(v) < 100 {
			digits = 1
		}
	case step > 0 && step < 0.1:
		digits = 2
	case step > 0 && step < 1:
		digits = 1
	}
	s := fixedNumber(v, digits, u.tr.Locale())
	if unit != "" {
		s += " " + unit
	}
	return s
}

// boundSays is the same of a limit, which has only the figures it needs.
func (u *ui) boundSays(v float64, unit string) string {
	units := finer[unit]
	for i := 1; i < len(units) && math.Abs(v) >= 1000; i++ {
		v, unit = v/1000, units[i]
	}
	s := grouped(v, v, u.tr.Locale())
	if unit != "" {
		s += " " + unit
	}
	return s
}

// lastingText is how long something takes, in two units at most.
func lastingText(d time.Duration) string {
	d = max(d, 0).Round(time.Second)
	h, m, s := int(d/time.Hour), int(d%time.Hour/time.Minute), int(d%time.Minute/time.Second)
	switch {
	case h > 0 && m > 0:
		return strconv.Itoa(h) + " h " + strconv.Itoa(m) + " min"
	case h > 0:
		return strconv.Itoa(h) + " h"
	case m > 0 && s > 0:
		return strconv.Itoa(m) + " min " + strconv.Itoa(s) + " s"
	case m > 0:
		return strconv.Itoa(m) + " min"
	}
	return strconv.Itoa(s) + " s"
}

func toneState(t string) kit.State {
	switch t {
	case simulator.ToneGood:
		return kit.StateGood
	case simulator.ToneWarn:
		return kit.StateWarn
	case simulator.ToneBad:
		return kit.StateBad
	case simulator.ToneOff:
		return kit.StateUnknown
	}
	return kit.StateValue
}

// levelState is whether a level is past what its file calls too much.
func levelState(l *simulator.Level, v float64) kit.State {
	if l.High != nil && v > *l.High || l.Low != nil && v < *l.Low {
		return kit.StateWarn
	}
	return kit.StateGood
}
