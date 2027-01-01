package native

import (
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// How a simulated device lives by itself, on its page: its autopilot, what each value
// does and what it goes after, and why something changed (pkg/simulator, pilot.go).

// pilotForm is what the autopilot's line has of its own.
type pilotForm struct {
	on, mishaps   widget.Bool
	rhythm, often kit.Select
	speed         kit.Choice
	speedTip      kit.Tip
}

var (
	simRhythms = []string{simulator.RhythmOffice, simulator.RhythmAlways, simulator.RhythmQuiet}
	// simOften is about how often a device may break down by itself.
	simOften = []string{"6h", "24h", "7d"}
)

// lives is how the device of the page lives by itself, as the page shows it.
func (p *simPage) lives() simulator.Pilot {
	if p.wants != nil {
		return *p.wants
	}
	return p.data.Pilot
}

// own is the device's own time, which may go faster than ours.
func (p *simPage) own(now time.Time) time.Time {
	if p.data.Clock.IsZero() {
		return now
	}
	return p.data.Clock.Add(now.Sub(p.tookAt) * time.Duration(max(p.data.Pilot.Speed, 1)))
}

// moved says that a person put c elsewhere than its model has it.
func moved(c *simulator.PageControl) bool {
	return c.ByHand || c.Goes == "" && c.To != c.Start
}

func (u *ui) updateSimPilot(gtx C, p *simPage) {
	f, next, changed := &p.pilot, p.lives(), false
	if f.on.Update(gtx) {
		next.On, changed = f.on.Value, true
	}
	if f.rhythm.Update(gtx, len(simRhythms)) {
		next.Rhythm, changed = simRhythms[f.rhythm.Selected], true
	}
	if f.speed.Update(gtx) {
		next.Speed, changed = simulator.PilotSpeeds[f.speed.Selected], true
	}
	often := oftenOf(next)
	if f.often.Update(gtx, len(often)) {
		next.Every, changed = often[f.often.Selected], true
	}
	if f.mishaps.Update(gtx) {
		if next.Every, changed = "", true; f.mishaps.Value {
			next.Every = "24h"
		}
	}
	if changed {
		u.pilotTo(p, next)
	}
	now := p.lives()
	f.on.Value, f.mishaps.Value = now.On, now.Every != ""
	f.rhythm.Selected = max(0, slices.Index(simRhythms, now.Rhythm))
	f.speed.Selected = max(0, slices.Index(simulator.PilotSpeeds, max(now.Speed, 1)))
	f.often.Selected = max(0, slices.Index(oftenOf(now), now.Every))
	if now.Every == "" {
		f.often.Selected = 1
	}
}

// oftenOf are the choices of how often it breaks down, the one it has among them.
func oftenOf(p simulator.Pilot) []string {
	if p.Every == "" || slices.Contains(simOften, p.Every) {
		return simOften
	}
	return append(slices.Clone(simOften), p.Every)
}

// pilotTo has the device live as next says, in its turn after what was set before.
func (u *ui) pilotTo(p *simPage, next simulator.Pilot) {
	src, id := u.app, p.id
	p.wants = &next
	p.queue = append(p.queue, simSetting{do: func() error { return src.PilotSimulated(id, next) }})
	u.sendSettings(p)
}

// updateMode reads the button of a control that says how it goes: one a person holds is
// given back, one that goes by itself is held where it is, and one that was moved goes
// back to its start.
func (u *ui) updateMode(gtx C, p *simPage, c *simulator.PageControl) {
	if c.Level != nil && made(p.shapings, c.Key).Clicked(gtx) {
		p.shaping = u.newShapeForm(p, c)
	}
	if !made(p.modes, c.Key).Clicked(gtx) {
		return
	}
	switch {
	case c.ByHand:
		src, id := u.app, p.id
		p.queue = append(p.queue, simSetting{do: func() error { return src.ReleaseSimulatedControl(id, c.Key) }})
		u.sendSettings(p)
	case c.Goes != "":
		v := c.Value
		if c.Level != nil {
			r := levelRange(c.Level)
			if r.Step > 0 {
				v = math.Round(v/r.Step) * r.Step
			}
			v = min(max(v, r.Min), r.Max)
		}
		u.set(p, c.Key, v, true)
	case moved(c):
		u.set(p, c.Key, c.Start, true)
	}
}

// simPilot is the autopilot's line: whether the device lives by itself, at what rhythm,
// how fast, and what time it is there.
func (u *ui) simPilot(gtx C, dev app.SimulatedDevice) D {
	p := u.sim.page
	f, now := &p.pilot, p.lives()
	th, tr := u.th, u.tr
	c := th.C
	held, goes := 0, false
	for i := range p.data.Controls {
		x := &p.data.Controls[i]
		goes = goes || x.Goes != ""
		if x.ByHand {
			held++
		}
	}
	said := tr.T("native.simpilot.off")
	switch {
	case now.On && !goes:
		said = tr.T("native.simpilot.nothing")
	case now.On && held > 0:
		said = tr.T("native.simpilot.held", "count", held)
	case now.On:
		said = tr.T("native.simpilot.lives")
	}
	tick := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Checkbox(&f.on, "").Called(tr.T("native.simpilot.title")).Layout),
			layout.Rigid(layout.Spacer{Width: 9}.Layout),
			layout.Rigid(func(gtx C) D {
				col := c.TextLight
				if now.On {
					col = c.Accent
				}
				return icon.Layout(gtx, "gauge", 18, col)
			}),
			layout.Rigid(layout.Spacer{Width: 7}.Layout),
			layout.Rigid(th.Label(14, c.Text, tr.T("native.simpilot.title")).Bold().Layout),
		)
	}
	rhythms := make([]string, len(simRhythms))
	for i, r := range simRhythms {
		rhythms[i] = map[string]string{simulator.RhythmOffice: tr.T("native.simpilot.office"), simulator.RhythmAlways: tr.T("native.simpilot.always"),
			simulator.RhythmQuiet: tr.T("native.simpilot.quiet")}[r]
	}
	speeds := make([]string, len(simulator.PilotSpeeds))
	for i, s := range simulator.PilotSpeeds {
		speeds[i] = "×" + strconv.Itoa(s)
	}
	beside := func(label string, w layout.Widget) func(C) D {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.Muted, label).Layout),
				layout.Rigid(layout.Spacer{Width: 7}.Layout),
				layout.Rigid(w),
			)
		}
	}
	rest := []func(C) D{
		beside(tr.T("native.simpilot.rhythm"), th.Select(&f.rhythm, rhythms...).Wide(178).Off(!now.On).Layout),
		beside(tr.T("native.simpilot.time"), th.Tip(&f.speedTip, tr.T("native.simpilot.timeHint")).Of(th.Segmented(&f.speed, speeds...).Layout)),
	}
	if dev.Running && !p.data.Clock.IsZero() {
		at := p.own(gtx.Now)
		rest = append(rest, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "timer", 15, c.TextLight) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Code(13, c.Text, u.dayAndTime(at)).Layout),
			)
		})
	}
	says := th.Label(13, c.TextLight, said).Wrapped(3)
	return th.Card(gtx, 12, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < simPageWide {
			return u.column(gtx, 9, tick, says.Layout, func(gtx C) D { return kit.Flow(gtx, 16, rest...) })
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(tick),
			layout.Rigid(layout.Spacer{Width: 16}.Layout),
			layout.Flexed(1, says.Layout),
			layout.Rigid(layout.Spacer{Width: 16}.Layout),
			layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 16, rest...) }),
		)
	})
}

// dayAndTime is a time of the week, as the device's clock is shown: "Mon 14:32".
func (u *ui) dayAndTime(t time.Time) string {
	t = t.Local()
	days := strings.Fields(u.tr.T("native.simpilot.weekdays"))
	day := ""
	if len(days) == 7 {
		day = days[(int(t.Weekday())+6)%7] + " "
	}
	return day + t.Format("15:04")
}

// simHow says how a control goes, under its name.
func (u *ui) simHow(m *simulator.ModelInfo, c *simulator.PageControl) string {
	tr := u.tr
	switch {
	case c.Held != "":
		return u.simText(m, c.Held, simulator.Spot{})
	case c.ByHand:
		return tr.T("native.simpilot.byHand")
	case c.Goes == simulator.GoesAfter && c.Shape != nil:
		return tr.T("native.simpilot.follows", "what", u.keyName(m, c.Shape.Of))
	case c.Goes == simulator.GoesAfter && len(c.After) > 0:
		names := make([]string, len(c.After))
		for i, n := range c.After {
			names[i] = u.kindOf(m, n)
		}
		return tr.T("native.simpilot.follows", "what", strings.Join(names, ", "))
	case c.Goes == simulator.GoesAfter:
		return tr.T("native.simpilot.goesOn")
	case c.Goes == simulator.GoesAlone && c.Shape != nil:
		how := u.shapeSaid(*c.Shape)
		if c.Shape.Spikes != nil {
			how = tr.T("native.simpilot.withPeaks", "how", how)
		}
		return how
	case c.Goes == simulator.GoesAlone:
		return tr.T("native.simpilot.goesOn")
	}
	return tr.T("native.simpilot.stays")
}

// shapeSaid is a shape as what a value does.
func (u *ui) shapeSaid(a simulator.Auto) string {
	tr := u.tr
	every := func() string { return spanSaid(u, a.Set["every"]) }
	switch a.Shape {
	case simulator.ShapeSteady:
		return tr.T("native.simshape.said.steady")
	case simulator.ShapeRise:
		return tr.T("native.simshape.said.rise")
	case simulator.ShapeDay:
		return tr.T("native.simshape.said.day")
	case simulator.ShapeWave:
		return tr.T("native.simshape.said.wave", "time", every())
	case simulator.ShapeSwitch:
		return tr.T("native.simshape.said.switch")
	case simulator.ShapeFill:
		return tr.T("native.simshape.said.fill", "time", every())
	case simulator.ShapePeaks:
		return tr.T("native.simshape.said.peaks")
	case simulator.ShapeWander:
		return tr.T("native.simshape.said.wander")
	case simulator.ShapeDrift:
		return tr.T("native.simshape.said.drift")
	case simulator.ShapeTimed:
		return tr.T("native.simshape.said.timed", "time", clockSaid(a.Set["at"]))
	case simulator.ShapeSettle:
		return tr.T("native.simshape.said.settle")
	}
	return ""
}

// keyName is the control a key names, as a person knows it.
func (u *ui) keyName(m *simulator.ModelInfo, key string) string {
	for i := range u.sim.page.data.Controls {
		if c := &u.sim.page.data.Controls[i]; c.Key == key {
			return u.simText(m, c.Name, c.Spot)
		}
	}
	return key
}

// modeButton is what is done with how a control goes, by updateMode: nothing for one
// that stays where its model has it.
func (u *ui) modeButton(c *simulator.PageControl) layout.Widget {
	p := u.sim.page
	th, tr := u.th, u.tr
	b := made(p.modes, c.Key)
	tip := made(p.tips, c.Key)
	switch {
	case c.Held != "":
		return func(C) D { return D{} }
	case c.ByHand:
		return th.Tip(tip, tr.T("native.simpilot.releaseHint")).Of(th.Button(b, kit.Secondary, tr.T("native.simpilot.release")).WithIcon("undo-2").Smaller().Layout)
	case c.Goes == simulator.GoesAfter:
		return th.Tip(tip, tr.T("native.simpilot.holdHint")).Of(th.Button(b, kit.Tertiary, tr.T("native.simpilot.after")).Smaller().Layout)
	case c.Goes == simulator.GoesAlone:
		return th.Tip(tip, tr.T("native.simpilot.holdHint")).Of(th.Button(b, kit.Tertiary, tr.T("native.simpilot.alone")).Smaller().Layout)
	case p.at(c) != c.Start && moved(c):
		return th.Tip(tip, tr.T("native.simpilot.backHint")).Of(th.IconButton(b, "undo-2").Smaller().Layout)
	}
	return func(C) D { return D{} }
}

// simTraceWide is the width from which a row has room for where its value was.
const simTraceWide = 600

// simLevel is a level on its row: its name and how it goes, where it was over the last
// hundred minutes, the slider, where it is, and what is done with it.
func (u *ui) simLevel(m *simulator.ModelInfo, c *simulator.PageControl) layout.Widget {
	p := u.sim.page
	th := u.th
	s := made(p.sliders, c.Key)
	v := p.at(c)
	if s.Held {
		v = s.Value
	}
	st := levelState(c.Level, v)
	style := th.Slider(s, levelRange(c.Level)).As(st)
	limit := ""
	for _, x := range []struct {
		at  *float64
		key string
	}{{c.Level.High, "native.simpage.limit"}, {c.Level.Low, "native.simpage.least"}} {
		if x.at != nil {
			style.Marks = append(style.Marks, *x.at)
			limit = u.tr.T(x.key, "value", u.boundSays(*x.at, c.Level.Unit))
		}
	}
	how, col := u.simHow(m, c), th.C.Muted
	if c.Held != "" || c.ByHand {
		col = th.C.Warn
	}
	ink := th.C.Text
	if st != kit.StateGood {
		ink = th.C.Kind(st)
	}
	return func(gtx C) D {
		wide := gtx.Metric.PxToDp(gtx.Constraints.Max.X)
		name := unit.Dp(190)
		if wide < simTraceWide {
			name = 150
		}
		row := []layout.FlexChild{
			layout.Rigid(u.fixed(name, func(gtx C) D {
				return u.column(gtx, 1, th.Label(13, th.C.Text, u.simText(m, c.Name, c.Spot)).Medium().Wrapped(2).Layout,
					th.Label(12, col, how).Wrapped(3).Layout)
			})),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
		}
		if wide >= simTraceWide {
			row = append(row, layout.Rigid(func(gtx C) D {
				size := image.Pt(gtx.Dp(110), gtx.Dp(30))
				u.trace(gtx, c.Trace, c.Level, st, size)
				return D{Size: size}
			}), layout.Rigid(layout.Spacer{Width: 10}.Layout))
		}
		row = append(row,
			layout.Flexed(1, style.Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(u.fixed(88, func(gtx C) D {
				parts := []layout.Widget{th.Code(13, ink, u.levelSays(v, c.Level.Unit, c.Level.Step)).Aligned(text.End).Layout}
				if limit != "" {
					parts = append(parts, th.Label(11, th.C.Muted, limit).Aligned(text.End).Layout)
				}
				return u.column(gtx, 1, parts...)
			})),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(u.fixed(94, u.modeButton(c))),
			layout.Rigid(th.Tip(made(p.tips, c.Key+"/shape"), u.tr.T("native.simshape.open")).Of(
				th.IconButton(made(p.shapings, c.Key), "activity").Smaller().On(c.Own).Layout)),
		)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
	}
}

// trace draws where a level was over a line at the bottom, no steeper than what is a
// change for such a level.
func (u *ui) trace(gtx C, values []float64, l *simulator.Level, st kit.State, size image.Point) {
	c := u.th.C
	kit.Fill(gtx, c.Border, image.Rect(0, size.Y-gtx.Dp(1), size.X, size.Y), 0)
	if len(values) < 2 {
		return
	}
	lo, hi := slices.Min(values), slices.Max(values)
	least := 0.06 * (l.Max - l.Min)
	if hi-lo < least {
		mid := (lo + hi) / 2
		lo, hi = mid-least/2, mid+least/2
	}
	pad := float32(gtx.Dp(3))
	// A hundred minutes over the whole width: one that has run for less begins later.
	step := float32(size.X) / 100
	from := max(float32(size.X)-step*float32(len(values)-1), 0)
	step = (float32(size.X) - from) / float32(len(values)-1)
	pts := make([]f32.Point, len(values))
	for i, v := range values {
		pts[i] = f32.Pt(from+float32(i)*step, float32(size.Y)-pad-float32((v-lo)/(hi-lo))*(float32(size.Y)-2*pad))
	}
	col := c.Accent
	if st != kit.StateGood {
		col = c.Kind(st)
	}
	strokeLine(gtx, pts, col, float32(gtx.Dp(1))*1.5, 0, 0)
}

// simRoles are the levels by what they are to each other: what leads the rest, what
// goes after, and what goes its own way. There are none of a device where nothing
// follows anything.
func (u *ui) simRoles(m *simulator.ModelInfo) []layout.Widget {
	p := u.sim.page
	var leads, after, own []layout.Widget
	for i := range p.data.Controls {
		c := &p.data.Controls[i]
		if !p.inRole(c) {
			continue
		}
		row := u.simLevel(m, c)
		switch {
		case c.Goes == simulator.GoesAfter:
			after = append(after, row)
		case c.Leads:
			leads = append(leads, row)
		default:
			own = append(own, row)
		}
	}
	var out []layout.Widget
	for _, s := range []struct {
		icon, title string
		rows        []layout.Widget
	}{{"activity", u.tr.T("native.simpilot.leads"), leads}, {"trending-up", u.tr.T("native.simpilot.goAfter"), after}, {"timer", u.tr.T("native.simpilot.ownWay"), own}} {
		if len(s.rows) > 0 {
			out = append(out, func(gtx C) D { return u.simSection(gtx, s.icon, s.title, nil, s.rows...) })
		}
	}
	return out
}

// inRole says whether a level is shown by what it is to the others rather than in its
// group.
func (p *simPage) inRole(c *simulator.PageControl) bool {
	return c.Level != nil && p.linked() && !p.walled(c.Each, c.Rows, c.Spot)
}

// homeless says that a computed value's group has no section left to head: its levels are
// all shown by what they are to each other.
func (p *simPage) homeless(x simulator.PageComputed) bool {
	return !slices.ContainsFunc(p.data.Controls, func(c simulator.PageControl) bool { return c.Group == x.Group && !p.inRole(&c) }) &&
		!p.walled(x.Each, x.Rows, x.Spot)
}

func (p *simPage) linked() bool {
	return slices.ContainsFunc(p.data.Controls, func(c simulator.PageControl) bool { return c.Goes == simulator.GoesAfter })
}

// simLinks is what brings what, one line each, lit while it does.
func (u *ui) simLinks(gtx C, m *simulator.ModelInfo) D {
	p := u.sim.page
	th, tr := u.th, u.tr
	var rows []layout.Widget
	for at, l := range p.data.Links {
		alike := func(x simulator.PageLink) bool {
			return !l.Breaks && !x.Breaks && x.Within == l.Within && x.Slowly == l.Slowly && x.Now == l.Now && slices.Equal(x.From, l.From)
		}
		if len(l.From) == 0 || slices.ContainsFunc(p.data.Links[:at], alike) {
			continue
		}
		names := make([]string, len(l.From))
		for i, n := range l.From {
			names[i] = u.kindOf(m, n)
		}
		to := u.kindOf(m, l.To)
		for _, x := range p.data.Links[at+1:] {
			if alike(x) {
				to += ", " + u.kindOf(m, x.To)
			}
		}
		if l.Breaks {
			to = u.simText(m, l.To, simulator.Spot{})
		}
		within := tr.T("native.simpilot.atOnce")
		if l.Breaks && l.Within > 0 {
			within = tr.T("native.simpilot.afterTime", "time", lastingText(l.Within))
		} else if l.Slowly {
			within = tr.T("native.simpilot.littleByLittle")
		} else if l.Within > 0 {
			within = tr.T("native.simpilot.inTime", "time", lastingText(l.Within))
		}
		col := th.C.TextLight
		if l.Now {
			col = th.C.Warn
		}
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(12, col, strings.Join(names, ", ")).Wrapped(5).Layout),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "arrow-right", 13, th.C.Muted) })
				}),
				layout.Flexed(1, th.Label(12, col, to).Medium().Wrapped(3).Layout),
				layout.Rigid(u.fixed(82, th.Label(12, th.C.Muted, within).Aligned(text.End).Wrapped(2).Layout)),
			)
		})
	}
	return u.simSection(gtx, "workflow", tr.T("native.simpilot.links"), nil, rows...)
}

// simMishaps is whether breakdowns come by themselves, and about how often.
func (u *ui) simMishaps(gtx C) D {
	p := u.sim.page
	f, now := &p.pilot, p.lives()
	th, tr := u.th, u.tr
	often := oftenOf(now)
	names := make([]string, len(often))
	for i, s := range often {
		switch s {
		case "6h":
			names[i] = tr.T("native.simpilot.every6h")
		case "24h":
			names[i] = tr.T("native.simpilot.everyDay")
		case "7d":
			names[i] = tr.T("native.simpilot.everyWeek")
		default:
			names[i] = tr.T("native.simpilot.everyTime", "time", s)
		}
	}
	parts := []layout.Widget{func(gtx C) D { return th.Rule(gtx) }, func(gtx C) D {
		return kit.Flow(gtx, 10, th.Checkbox(&f.mishaps, tr.T("native.simpilot.mishaps")).Off(!now.On).Layout,
			func(gtx C) D {
				if now.Every == "" {
					return D{}
				}
				return th.Select(&f.often, names...).Wide(190).Off(!now.On).Layout(gtx)
			})
	}}
	if !now.On {
		parts = append(parts, u.sub(tr.T("native.simpilot.mishapsOff")))
	}
	return u.column(gtx, 9, parts...)
}

// simWhy is why something changed, empty when nothing says.
func (u *ui) simWhy(m *simulator.ModelInfo, w *simulator.Cause) string {
	if w == nil {
		return ""
	}
	tr := u.tr
	name := ""
	if w.Name != "" {
		name = u.simNamed(m, w.Name, w.Spot)
	}
	says := func(v float64) string {
		if v == math.Trunc(v) || math.Abs(v) >= 100 {
			return u.levelSays(v, w.Unit, 1)
		}
		return u.levelSays(v, w.Unit, 0.1)
	}
	switch w.Kind {
	case simulator.CauseOver, simulator.CauseUnder:
		if name == "" {
			return ""
		}
		if w.Kind == simulator.CauseUnder {
			return tr.T("native.simpilot.why.under", "name", name, "value", says(w.Value), "limit", says(w.Limit))
		}
		return tr.T("native.simpilot.why.over", "name", name, "value", says(w.Value), "limit", says(w.Limit))
	case simulator.CauseState:
		return tr.T("native.simpilot.why.state", "name", name, "state", u.simText(m, w.State, simulator.Spot{}))
	case simulator.CauseBreakdown:
		return tr.T("native.simpilot.why.breakdown", "name", name)
	case simulator.CauseHand:
		return tr.T("native.simpilot.why.hand")
	case simulator.CauseWritten:
		return tr.T("native.simpilot.why.written")
	case simulator.CauseChance:
		return tr.T("native.simpilot.why.chance")
	case simulator.CauseTime:
		return tr.T("native.simpilot.why.time")
	case simulator.CausePilot:
		return tr.T("native.simpilot.why.pilot")
	}
	return ""
}
