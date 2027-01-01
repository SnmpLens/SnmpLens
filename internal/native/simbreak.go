package native

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// A breakdown a person puts together without writing a file: what changes, when,
// and how it ends. It is tried on the device as it runs, and kept in a model of
// the person's own.

type breakForm struct {
	list       widget.List
	name       widget.Editor
	lines      []*breakLine
	add, asIs  widget.Clickable
	begin, end kit.Select // the notifications
	ends       kit.Select
	last       widget.Editor // minutes
	every      widget.Editor // hours
	back       widget.Editor // minutes
	which      kit.Select
	try, keep  widget.Clickable
	cancel     widget.Clickable
	busy       bool
	failed     string
}

// breakLine is one thing that changes.
type breakLine struct {
	what   kit.Select
	key    string
	state  kit.Select
	level  kit.Slider
	value  float64
	when   kit.Select
	delay  widget.Editor // minutes
	remove widget.Clickable
}

// When a line happens: a state changes at once or later, a level little by little
// too.
const (
	breakNow = iota
	breakAfter
	breakOver
)

// How a breakdown ends.
const (
	endByHand = iota
	endAlone
	endAgain
)

// breakTarget is what a line may change: one control, or the one of its kind that
// is chosen when the breakdown is started, whose key has no row.
type breakTarget struct {
	key  string
	of   *simulator.PageControl
	pick bool
}

// Of what there are many of, only those that are not as they start and those the
// form already names are given: a list of every port of a stack is no list.
func breakTargets(controls []simulator.PageControl, lines ...*breakLine) []breakTarget {
	var out []breakTarget
	for i := range controls {
		c := &controls[i]
		if c.Row == 1 {
			id, _, _ := strings.Cut(c.Key, ".")
			out = append(out, breakTarget{key: id, of: c, pick: true})
		}
		if c.Rows > simWallFrom && !moved(c) && !slices.ContainsFunc(lines, func(l *breakLine) bool { return l.key == c.Key }) {
			continue
		}
		out = append(out, breakTarget{key: c.Key, of: c})
	}
	return out
}

func newBreakForm(p *simPage) *breakForm {
	f := &breakForm{}
	f.list.Axis = layout.Vertical
	single(&f.name, "")
	single(&f.last, "30")
	single(&f.every, "2")
	single(&f.back, "2")
	f.addLine(p.data.Controls, "", 0)
	return f
}

// addLine adds what a control is set to; with no key, the first the form does not
// have, where it is now.
func (f *breakForm) addLine(controls []simulator.PageControl, key string, to float64) {
	list := breakTargets(controls, f.lines...)
	if len(list) == 0 {
		return
	}
	at := slices.IndexFunc(list, func(t breakTarget) bool { return t.key == key })
	if at < 0 {
		at = max(0, slices.IndexFunc(list, func(t breakTarget) bool {
			return !t.pick && !slices.ContainsFunc(f.lines, func(l *breakLine) bool { return l.key == t.key })
		}))
		to = list[at].of.Value
	}
	l := &breakLine{key: list[at].key, value: to}
	l.what.Selected = at
	single(&l.delay, "5")
	f.lines = append(f.lines, l)
}

func targetOf(list []breakTarget, key string) (breakTarget, bool) {
	i := slices.IndexFunc(list, func(t breakTarget) bool { return t.key == key })
	if i < 0 {
		return breakTarget{}, false
	}
	return list[i], true
}

// whens are the choices of when for a control, by the constants above.
func whens(c *simulator.PageControl) []int {
	if c.Level != nil {
		return []int{breakNow, breakOver, breakAfter}
	}
	return []int{breakNow, breakAfter}
}

func (l *breakLine) at(c *simulator.PageControl) int {
	w := whens(c)
	return w[min(l.when.Selected, len(w)-1)]
}

// minutesOf reads a time typed in minutes or in hours, false for what is none.
func minutesOf(ed *widget.Editor, unit time.Duration) (time.Duration, bool) {
	n := jsNumber(strings.ReplaceAll(ed.Text(), ",", "."))
	if math.IsNaN(n) || n <= 0 || n > float64(24*time.Hour/unit) {
		return 0, false
	}
	return time.Duration(n * float64(unit)).Round(time.Second), true
}

// draft is the breakdown the form describes, and what is wrong with it, as a key.
func (f *breakForm) draft(controls []simulator.PageControl, notes []string) (simulator.BreakdownDraft, int, string) {
	d := simulator.BreakdownDraft{Name: strings.TrimSpace(f.name.Text())}
	list := breakTargets(controls, f.lines...)
	most := 0
	type moment struct{ after, over time.Duration }
	var at []moment
	for _, l := range f.lines {
		t, ok := targetOf(list, l.key)
		if !ok {
			return d, 0, "native.simbreak.gone"
		}
		c := t.of
		if t.pick {
			if d.Choose != "" && d.Choose != c.Each {
				return d, 0, "native.simbreak.twoChosen"
			}
			d.Choose, most = c.Each, howMany(controls, t.key)
		}
		var m moment
		if when := l.at(c); when != breakNow {
			v, ok := minutesOf(&l.delay, time.Minute)
			if !ok {
				return d, 0, "native.simbreak.badTime"
			}
			if when == breakAfter {
				m.after = v
			} else {
				m.over = v
			}
		}
		v := simulator.BreakdownValue{Number: l.value}
		if c.Level == nil {
			i := stateAt(c.States, l.value)
			if i < 0 {
				return d, 0, "native.simbreak.gone"
			}
			v = simulator.BreakdownValue{State: c.States[i].Name}
		}
		k := slices.Index(at, m)
		if k < 0 {
			k = len(at)
			at = append(at, m)
			d.Steps = append(d.Steps, simulator.BreakdownStep{After: m.after, Over: m.over, Set: map[string]simulator.BreakdownValue{}})
		}
		if _, twice := d.Steps[k].Set[l.key]; twice {
			return d, 0, "native.simbreak.twice"
		}
		d.Steps[k].Set[l.key] = v
	}
	if f.begin.Selected > 0 && f.begin.Selected <= len(notes) {
		d.Notify = notes[f.begin.Selected-1]
	}
	if f.end.Selected > 0 && f.end.Selected <= len(notes) {
		d.EndNotify = notes[f.end.Selected-1]
	}
	if len(d.Steps) == 0 && d.Notify == "" {
		return d, 0, "native.simbreak.nothing"
	}
	ok := true
	if f.ends.Selected != endByHand {
		if d.For, ok = minutesOf(&f.last, time.Minute); !ok {
			return d, 0, "native.simbreak.badTime"
		}
		if slices.ContainsFunc(d.Steps, func(s simulator.BreakdownStep) bool { return s.After >= d.For }) {
			return d, 0, "native.simbreak.tooLate"
		}
	}
	if f.ends.Selected == endAgain {
		if d.Every, ok = minutesOf(&f.every, time.Hour); !ok {
			return d, 0, "native.simbreak.badTime"
		}
		if d.Every <= d.For {
			return d, 0, "native.simbreak.tooSoon"
		}
	}
	if f.levels(controls) && strings.TrimSpace(f.back.Text()) != "" && strings.TrimSpace(f.back.Text()) != "0" {
		if d.EndOver, ok = minutesOf(&f.back, time.Minute); !ok {
			return d, 0, "native.simbreak.badTime"
		}
	}
	return d, most, ""
}

// levels says whether a level changes, which takes time to come back.
func (f *breakForm) levels(controls []simulator.PageControl) bool {
	list := breakTargets(controls, f.lines...)
	return slices.ContainsFunc(f.lines, func(l *breakLine) bool {
		t, ok := targetOf(list, l.key)
		return ok && t.of.Level != nil
	})
}

// howMany is how many a device has of what is chosen by that id.
func howMany(controls []simulator.PageControl, id string) int {
	n := 0
	for i := range controls {
		if of, _, ok := strings.Cut(controls[i].Key, "."); ok && of == id {
			n++
		}
	}
	return n
}

// spot is which of what is chosen a row is.
func (f *breakForm) spot(controls []simulator.PageControl, row int) simulator.Spot {
	for _, t := range breakTargets(controls) {
		if t.pick && slices.ContainsFunc(f.lines, func(l *breakLine) bool { return l.key == t.key }) {
			for i := range controls {
				if controls[i].Key == t.key+"."+strconv.Itoa(row) {
					return controls[i].Spot
				}
			}
		}
	}
	return simulator.Spot{Row: row}
}

func (u *ui) breakNotes(dev app.SimulatedDevice) []string {
	var out []string
	for _, n := range notificationsOf(u.sim.models, dev.Model) {
		out = append(out, n.Name)
	}
	return out
}

func (u *ui) updateBreakForm(gtx C, p *simPage, dev app.SimulatedDevice) {
	f := p.form
	controls := p.data.Controls
	list := breakTargets(controls, f.lines...)
	notes := u.breakNotes(dev)
	src, id := u.app, p.id
	if f.cancel.Clicked(gtx) {
		p.form = nil
		return
	}
	for i := 0; i < len(f.lines); i++ {
		l := f.lines[i]
		if l.remove.Clicked(gtx) {
			f.lines = slices.Delete(f.lines, i, i+1)
			i--
			continue
		}
		if l.what.Update(gtx, len(list)) && l.what.Selected < len(list) {
			t := list[l.what.Selected]
			l.key, l.value, l.when.Selected = t.key, t.of.Value, 0
		}
		t, ok := targetOf(list, l.key)
		if !ok {
			continue
		}
		l.what.Selected = slices.IndexFunc(list, func(x breakTarget) bool { return x.key == l.key })
		l.when.Update(gtx, len(whens(t.of)))
		if c := t.of; c.Level != nil {
			if moved, _ := l.level.Update(gtx, levelRange(c.Level), l.value); moved {
				l.value = l.level.Value
			}
		} else {
			if l.state.Update(gtx, len(c.States)) && l.state.Selected < len(c.States) {
				l.value = float64(c.States[l.state.Selected].Value)
			}
			l.state.Selected = max(0, stateAt(c.States, l.value))
		}
	}
	if f.add.Clicked(gtx) {
		f.addLine(controls, "", 0)
	}
	if f.asIs.Clicked(gtx) {
		f.lines = nil
		for i := range controls {
			if c := &controls[i]; moved(c) {
				f.addLine(controls, c.Key, c.To)
			}
		}
	}
	f.begin.Update(gtx, len(notes)+1)
	f.end.Update(gtx, len(notes)+1)
	f.ends.Update(gtx, 3)

	d, rows, wrong := f.draft(controls, notes)
	f.which.Update(gtx, max(rows, 1))
	row := 0
	if rows > 0 {
		row = min(f.which.Selected, rows-1) + 1
	}
	if f.try.Clicked(gtx) && wrong == "" && !f.busy && dev.Running {
		if d.Name == "" {
			d.Name = u.tr.T("native.simbreak.trial")
		}
		u.breakDo(p, func() error { return src.TrySimulated(id, d, row) }, func() { p.form = nil })
	}
	if f.keep.Clicked(gtx) && wrong == "" && d.Name != "" && !f.busy {
		m := u.modelOf(dev.Model)
		own := u.modelName(m, dev.Model)
		if m == nil || !m.Custom {
			own = u.tr.T("native.simbreak.ownName", "name", own)
		}
		u.breakDo(p, func() error { return src.KeepSimulatedBreakdown(id, d, own) }, func() {
			p.form = nil
			u.m.tell(message{key: "native.simbreak.kept", args: []any{"name", d.Name, "model", own}}, kit.StateGood)
		})
	}
}

// breakDo does what the form asks, which stays open with the reason when it is
// refused.
func (u *ui) breakDo(p *simPage, do func() error, done func()) {
	f := p.form
	f.busy, f.failed = true, ""
	go func() {
		err := do()
		u.m.post(func() {
			f.busy = false
			if err != nil {
				f.failed = err.Error()
				return
			}
			if p.form == f {
				done()
			}
			p.readAt = time.Time{}
			u.readSimulator(true)
		})
	}()
}

func (u *ui) breakFormBody(gtx C) D {
	p := u.sim.page
	f := p.form
	th, tr := u.th, u.tr
	c := th.C
	dev, _ := u.sim.device(p.id)
	m := u.modelOf(dev.Model)
	controls := p.data.Controls
	list := breakTargets(controls, f.lines...)
	names := make([]string, len(list))
	for i, t := range list {
		names[i] = u.simText(m, t.of.Name, t.of.Spot)
		if t.pick {
			names[i] = tr.T("native.simbreak.chosen", "name", u.kindOf(m, t.of.Name))
		}
	}
	notes := append([]string{tr.T("native.simbreak.none")}, u.breakNotes(dev)...)

	parts := []layout.Widget{
		func(gtx C) D {
			return u.labelled(gtx, tr.T("native.simbreak.name"), th.Field(&f.name, tr.T("native.simbreak.nameHint")).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, c.Text, tr.T("native.simbreak.changes")).Bold().Layout),
				layout.Rigid(th.Button(&f.asIs, kit.Tertiary, tr.T("native.simbreak.asIs")).WithIcon("sliders-horizontal").Smaller().Off(!anySet(controls)).Layout),
			)
		},
	}
	for _, l := range f.lines {
		parts = append(parts, func(gtx C) D { return u.breakLineView(gtx, m, l, list, names) })
	}
	parts = append(parts,
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx, layout.Rigid(th.Button(&f.add, kit.Secondary, tr.T("native.simbreak.add")).WithIcon("plus").Smaller().Layout))
		},
		func(gtx C) D { return u.breakEnds(gtx, f, f.levels(controls)) },
		func(gtx C) D {
			return u.formGrid(gtx,
				func(gtx C) D {
					return u.labelled(gtx, tr.T("native.simbreak.begin"), th.Select(&f.begin, notes...).Layout)
				},
				func(gtx C) D { return u.labelled(gtx, tr.T("native.simbreak.end"), th.Select(&f.end, notes...).Layout) },
			)
		},
		u.sub(tr.T("native.simbreak.notifyHint")),
	)
	keeps := tr.T("native.simbreak.inYours", "name", u.modelName(m, dev.Model))
	if m == nil || !m.Custom {
		keeps = tr.T("native.simbreak.inACopy", "name", tr.T("native.simbreak.ownName", "name", u.modelName(m, dev.Model)))
	}
	parts = append(parts, u.iconNote("file", keeps))
	return material.List(th.Material(), &f.list).Layout(gtx, len(parts), func(gtx C, i int) D {
		return layout.Inset{Left: 20, Right: 20, Top: 7, Bottom: 7}.Layout(gtx, parts[i])
	})
}

// kindOf is what a control is called when it is about none in particular: "Fan"
// for "Fan {#}", "Power on 1/0/…" for "Power on 1/0/{#}".
func (u *ui) kindOf(m *simulator.ModelInfo, name string) string {
	words := strings.Fields(u.simText(m, name, simulator.Spot{}))
	var out []string
	for i, w := range words {
		if !simulator.Numbered(w) {
			out = append(out, w)
			continue
		}
		// What is before a number is what it is a number of, unless it is a word as short
		// as "of", which would be left with nothing after it.
		last := ""
		if len(out) > 0 {
			last = out[len(out)-1]
		}
		if after := w[strings.LastIndex(w, "}")+1:]; i < len(words)-1 || last == "" || len(last) <= 3 && last == strings.ToLower(last) {
			out = append(out, w[:strings.Index(w, "{")]+"…"+after)
		}
	}
	return strings.Join(out, " ")
}

func anySet(controls []simulator.PageControl) bool {
	return slices.ContainsFunc(controls, func(c simulator.PageControl) bool { return moved(&c) })
}

func (u *ui) breakLineView(gtx C, m *simulator.ModelInfo, l *breakLine, list []breakTarget, names []string) D {
	th, tr := u.th, u.tr
	t, ok := targetOf(list, l.key)
	if !ok {
		return D{}
	}
	c := t.of
	value := func(gtx C) D {
		if c.Level != nil {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Slider(&l.level, levelRange(c.Level)).Called(tr.T("common.value")).As(levelState(c.Level, l.value)).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(u.fixed(56, th.Code(12, th.C.Text, u.levelSays(l.value, c.Level.Unit, c.Level.Step)).Layout)),
			)
		}
		states := make([]string, len(c.States))
		for i, s := range c.States {
			states[i] = u.simText(m, s.Name, simulator.Spot{})
		}
		return th.Select(&l.state, states...).Called(tr.T("native.traffic.state")).Layout(gtx)
	}
	when := func(gtx C) D {
		var said []string
		for _, w := range whens(c) {
			said = append(said, map[int]string{breakNow: tr.T("native.simbreak.now"), breakOver: tr.T("native.simbreak.over"), breakAfter: tr.T("native.simbreak.after")}[w])
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Select(&l.when, said...).Called(tr.T("native.path.when")).Layout),
			layout.Rigid(func(gtx C) D {
				if l.at(c) == breakNow {
					return D{}
				}
				_, ok := minutesOf(&l.delay, time.Minute)
				return layout.Inset{Left: 6}.Layout(gtx, u.withUnit(&l.delay, "min", !ok))
			}),
		)
	}
	what := th.Select(&l.what, names...).Called(tr.T("native.heard.component")).Layout
	drop := u.called("common.remove", th.IconButton(&l.remove, "x").Layout)
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 560 {
		return th.Card(gtx, 8, func(gtx C) D {
			return u.column(gtx, 8, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, what), layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(drop))
			}, value, when)
		})
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1.1, what),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Flexed(1, value),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Flexed(1.3, when),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(drop),
	)
}

// withUnit is a short field for a number, with its unit after it.
func (u *ui) withUnit(ed *widget.Editor, of string, wrong bool) layout.Widget {
	th := u.th
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Field(ed, "").Called(of).Wide(unit.Dp(52)).Wrong(wrong).Layout),
			layout.Rigid(layout.Spacer{Width: 5}.Layout),
			layout.Rigid(th.Label(13, th.C.Muted, of).Layout),
		)
	}
}

// breakEnds is when it stops, and how long its levels take to come back.
func (u *ui) breakEnds(gtx C, f *breakForm, levels bool) D {
	th, tr := u.th, u.tr
	how := []func(C) D{th.Select(&f.ends, tr.T("native.simbreak.byHand"), tr.T("native.simbreak.alone"), tr.T("native.simbreak.again")).Wide(250).Layout}
	wrong := func(ed *widget.Editor, of time.Duration) bool { _, ok := minutesOf(ed, of); return !ok }
	if f.ends.Selected != endByHand {
		how = append(how, th.Label(13, th.C.Muted, tr.T("native.simbreak.afterFor")).Layout, u.withUnit(&f.last, "min", wrong(&f.last, time.Minute)))
	}
	if f.ends.Selected == endAgain {
		how = append(how, th.Label(13, th.C.Muted, tr.T("native.simbreak.everyFor")).Layout, u.withUnit(&f.every, "h", wrong(&f.every, time.Hour)))
	}
	rows := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 8, how...) }}
	if levels {
		rows = append(rows, func(gtx C) D {
			return kit.Flow(gtx, 8, th.Label(13, th.C.TextLight, tr.T("native.simbreak.back")).Layout, u.withUnit(&f.back, "min", false))
		})
	}
	return u.labelled(gtx, tr.T("native.simbreak.stops"), func(gtx C) D { return u.column(gtx, 8, rows...) })
}

func (u *ui) breakFormActions(gtx C) D {
	p := u.sim.page
	f := p.form
	th, tr := u.th, u.tr
	dev, _ := u.sim.device(p.id)
	_, rows, wrong := f.draft(p.data.Controls, u.breakNotes(dev))
	said := f.failed
	if wrong != "" {
		said = tr.T(wrong)
	}
	acts := []func(C) D{th.Button(&f.cancel, kit.Tertiary, tr.T("common.cancel")).Layout}
	if rows > 1 {
		which := make([]string, rows)
		for i := range which {
			which[i] = tr.T("native.simpage.nth", "n", spotNumber(f.spot(p.data.Controls, i+1)))
		}
		acts = append(acts, th.Select(&f.which, which...).Wide(80).Called(tr.T("native.heard.which")).Layout)
	}
	acts = append(acts,
		th.Button(&f.try, kit.Secondary, tr.T("native.simbreak.try")).WithIcon("play").Off(wrong != "" || f.busy || !dev.Running).Layout,
		th.Button(&f.keep, kit.Primary, tr.T("native.simbreak.keep")).Off(wrong != "" || f.busy || strings.TrimSpace(f.name.Text()) == "").Layout,
	)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, th.Label(12, th.C.Bad, said).Wrapped(3).Layout),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 8, acts...) }),
	)
}
