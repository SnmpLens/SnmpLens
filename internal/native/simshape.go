package native

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// How a value goes by itself: one shape among a dozen, its settings, and what it comes
// to, drawn as it is set (pkg/simulator, curves.go).

type shapeForm struct {
	list widget.List
	// c is the value as it was when this was opened, and row its key.
	c simulator.PageControl
	// sets are the shapes as they are set here, by their names: one looked at, then
	// left for another, is found again as it was. shape is the one chosen, empty while
	// it goes as its model says.
	sets  map[string]*simulator.Auto
	shape string
	// drawn are what they look like, until one is set otherwise.
	drawn map[string]simulator.AutoSample
	big   simulator.AutoSample

	picks         map[string]*widget.Clickable
	knobs         map[string]*kit.Slider
	days, of      kit.Select
	noisy, peaky  widget.Bool
	noise         float64
	peaks         simulator.Spikes
	every         widget.Bool // for all there are of it
	model, copied widget.Clickable
	cancel, save  widget.Clickable
	busy          bool
	failed        string
}

const (
	shapeNameKey = "native.simshape.name."
	shapeLikeKey = "native.simshape.like."
	shapeNoteKey = "native.simshape.note."
	shapeSetKey  = "native.simshape.set."
)

// shapeSpans are the lengths of time a slider stops at, in seconds.
var shapeSpans = []float64{1, 2, 5, 10, 20, 30, 45, 60, 90, 120, 180, 240, 300, 420, 600, 720, 900, 1200, 1500, 1800, 2400, 2700,
	3600, 5400, 7200, 3 * 3600, 4 * 3600, 6 * 3600, 8 * 3600, 12 * 3600, 18 * 3600, 86400, 2 * 86400, 3 * 86400, 5 * 86400, 7 * 86400,
	10 * 86400, 14 * 86400, 21 * 86400, 30 * 86400, 60 * 86400, 90 * 86400, 180 * 86400, 365 * 86400}

// spansWith are the lengths a setting may take, the one it has among them, and none at
// all where that is one.
func spansWith(x float64, none bool) []float64 {
	out := slices.Clone(shapeSpans)
	if none {
		out = append([]float64{0}, out...)
	}
	if i, ok := slices.BinarySearch(out, x); !ok && x > 0 {
		out = slices.Insert(out, i, x)
	}
	return out
}

// spanSaid is a length of time in one unit where one is enough.
func spanSaid(u *ui, seconds float64) string {
	s := int(math.Round(seconds))
	switch {
	case s >= 86400 && s%86400 == 0:
		return u.tr.T("native.simshape.days", "count", s/86400)
	case s >= 86400:
		return u.tr.T("native.simshape.days", "count", s/86400) + " " + spanSaid(u, float64(s%86400))
	case s >= 3600 && s%3600 != 0:
		return strconv.Itoa(s/3600) + " h " + strconv.Itoa(s%3600/60)
	case s >= 3600:
		return strconv.Itoa(s/3600) + " h"
	case s >= 60 && s%60 != 0:
		return strconv.Itoa(s/60) + " min " + strconv.Itoa(s%60)
	case s >= 60:
		return strconv.Itoa(s/60) + " min"
	}
	return strconv.Itoa(s) + " s"
}

func clockSaid(seconds float64) string {
	m := int(math.Round(seconds / 60))
	return strconv.Itoa(m/60) + ":" + strings.Repeat("0", 2-len(strconv.Itoa(m%60))) + strconv.Itoa(m%60)
}

// followable are the values c may go after: every other level, one row alone of what
// there are many of.
func followable(controls []simulator.PageControl, c *simulator.PageControl) []*simulator.PageControl {
	id := controlID(c.Key)
	var out []*simulator.PageControl
	for i := range controls {
		if x := &controls[i]; x.Level != nil && controlID(x.Key) != id && (x.Rows <= simWallFrom || x.Row == 1) {
			out = append(out, x)
		}
	}
	return out
}

// controlID is the control a key names, whichever of its rows.
func controlID(key string) string {
	id, _, _ := strings.Cut(key, ".")
	return id
}

func (u *ui) newShapeForm(p *simPage, c *simulator.PageControl) *shapeForm {
	f := &shapeForm{c: *c, sets: map[string]*simulator.Auto{}, drawn: map[string]simulator.AutoSample{},
		picks: map[string]*widget.Clickable{}, knobs: map[string]*kit.Slider{}}
	f.list.Axis = layout.Vertical
	for _, s := range simulator.AutoShapes {
		a := simulator.DefaultAuto(s, *c.Level, p.at(c))
		f.sets[s] = &a
	}
	if others := followable(p.data.Controls, c); len(others) > 0 {
		f.sets[simulator.ShapeFollow].Of = others[0].Key
	}
	f.noise = c.Noise
	wide := c.Level.Max - c.Level.Min
	f.peaks = simulator.Spikes{Height: math.Round(0.25*wide*10) / 10, Every: 2 * 3600, Lasts: 300}
	if a := c.Shape; a != nil {
		own := *a
		own.Set = map[string]float64{}
		for k, v := range a.Set {
			own.Set[k] = v
		}
		f.sets[a.Shape], f.shape = &own, a.Shape
		if a.Noise != nil {
			f.noise = *a.Noise
		}
		if a.Spikes != nil {
			f.peaks, f.peaky.Value = *a.Spikes, true
		}
	}
	if f.noisy.Value = f.noise > 0; !f.noisy.Value {
		f.noise = math.Round(0.03*wide*10) / 10
	}
	_, mine := p.lives().Shapes[c.Key]
	f.every.Value = c.Own && !mine
	f.draw()
	return f
}

// auto is the shape chosen with what is laid over it.
func (f *shapeForm) auto(shape string) simulator.Auto {
	a := *f.sets[shape]
	noise := 0.0
	if f.noisy.Value {
		noise = f.noise
	}
	a.Noise, a.Spikes = &noise, nil
	if f.peaky.Value {
		s := f.peaks
		a.Spikes = &s
	}
	return a
}

// draw works out what the shapes look like, those that are not known yet.
func (f *shapeForm) draw() {
	for _, s := range simulator.AutoShapes {
		if _, ok := f.drawn[s]; !ok {
			f.drawn[s] = f.sets[s].Sample(*f.c.Level, 90)
		}
	}
	if f.shape != "" {
		f.big = f.auto(f.shape).Sample(*f.c.Level, 320)
	}
}

// overlaid are the settings of what is laid over a shape, as a shape's own are.
var overlaid = []simulator.AutoField{{Key: "height", Kind: simulator.FieldChange}, {Key: "every", Kind: simulator.FieldLasts}, {Key: "lasts", Kind: simulator.FieldLasts}}

// shapeKnob is one setting of the form: where it is, and where it goes.
type shapeKnob struct {
	id    string // of its slider
	name  string // the key of what it is called
	kind  string
	level simulator.Level
	none  bool // a length that may be nothing
	most  float64
	at    *float64
	set   func(float64)
}

func (f *shapeForm) settings() []shapeKnob {
	if f.shape == "" {
		return nil
	}
	a := f.sets[f.shape]
	var out []shapeKnob
	for _, x := range simulator.AutoFields(f.shape) {
		v := a.Set[x.Key]
		k := shapeKnob{id: f.shape + "/" + x.Key, name: shapeSetKey + f.shape + "." + x.Key, kind: x.Kind, level: *f.c.Level,
			none: f.shape == simulator.ShapeFollow || x.Key == "wait", most: 100, at: &v, set: func(to float64) { a.Set[x.Key] = to }}
		if x.Key == "past" {
			k.most = 60
		}
		out = append(out, k)
	}
	return out
}

// over are the settings of the noise and of the peaks, those that are on.
func (f *shapeForm) over() []shapeKnob {
	var out []shapeKnob
	if f.noisy.Value {
		l := *f.c.Level
		l.Min, l.Max = 0, (l.Max-l.Min)/5
		if l.Step == 0 || l.Step > l.Max/20 {
			l.Step = math.Pow(10, math.Floor(math.Log10(l.Max/20)))
		}
		out = append(out, shapeKnob{id: "noise", name: shapeSetKey + "noise", kind: simulator.FieldLevel, level: l, at: &f.noise, set: func(v float64) { f.noise = v }})
	}
	if f.peaky.Value {
		for i, at := range []*float64{&f.peaks.Height, &f.peaks.Every, &f.peaks.Lasts} {
			x := overlaid[i]
			out = append(out, shapeKnob{id: "spikes/" + x.Key, name: shapeSetKey + "spikes." + x.Key, kind: x.Kind, level: *f.c.Level, at: at, set: func(v float64) {
				*at = v
				f.peaks.Lasts = min(f.peaks.Lasts, f.peaks.Every)
			}})
		}
	}
	return out
}

// between is what a setting's slider goes between, where it is on it, and what a place
// on it comes to.
func (k shapeKnob) between() (r kit.Range, at float64, to func(float64) float64) {
	same := func(v float64) float64 { return v }
	switch k.kind {
	case simulator.FieldLasts:
		spans := spansWith(*k.at, k.none)
		i, _ := slices.BinarySearch(spans, *k.at)
		return kit.Range{Max: float64(len(spans) - 1), Step: 1}, float64(min(i, len(spans)-1)),
			func(v float64) float64 { return spans[min(max(int(math.Round(v)), 0), len(spans)-1)] }
	case simulator.FieldClock:
		return kit.Range{Max: 86400 - 900, Step: 900}, *k.at, same
	case simulator.FieldPercent:
		return kit.Range{Max: k.most, Step: 1}, *k.at, same
	case simulator.FieldChange:
		wide := k.level.Max - k.level.Min
		l := k.level
		l.Min, l.Max = -wide, wide
		return levelRange(&l), *k.at, same
	}
	return levelRange(&k.level), *k.at, same
}

func (u *ui) knobSaid(k shapeKnob) string {
	switch k.kind {
	case simulator.FieldLasts:
		return spanSaid(u, *k.at)
	case simulator.FieldClock:
		return clockSaid(*k.at)
	case simulator.FieldPercent:
		return u.levelSays(*k.at, "%", 1)
	}
	step := k.level.Step
	if step == 0 && *k.at != math.Trunc(*k.at) {
		step = 0.1
	}
	said := u.levelSays(*k.at, k.level.Unit, step)
	if k.kind == simulator.FieldChange && *k.at > 0 {
		said = "+" + said
	}
	return said
}

func (u *ui) updateShapeForm(gtx C, p *simPage) {
	f := p.shaping
	if f.cancel.Clicked(gtx) {
		p.shaping = nil
		return
	}
	changed := false
	for _, s := range simulator.AutoShapes {
		if made(f.picks, s).Clicked(gtx) && f.can(p, s) {
			f.shape, changed = s, true
		}
	}
	for _, k := range slices.Concat(f.settings(), f.over()) {
		if k.kind == simulator.FieldDays {
			if f.days.Update(gtx, 2) {
				k.set(float64(f.days.Selected))
				changed = true
			}
			f.days.Selected = int(*k.at)
			continue
		}
		r, at, to := k.between()
		s := made(f.knobs, k.id)
		if moved, _ := s.Update(gtx, r, at); moved {
			k.set(to(s.Value))
			changed = true
		}
	}
	if f.shape == simulator.ShapeFollow {
		others, a := followable(p.data.Controls, &f.c), f.sets[f.shape]
		if f.of.Update(gtx, len(others)) && f.of.Selected < len(others) {
			a.Of, changed = others[f.of.Selected].Key, true
		}
		f.of.Selected = max(0, slices.IndexFunc(others, func(x *simulator.PageControl) bool { return x.Key == a.Of }))
	}
	if f.noisy.Update(gtx) || f.peaky.Update(gtx) {
		changed = true
	}
	f.every.Update(gtx)
	if changed {
		if f.failed = ""; f.shape != "" {
			delete(f.drawn, f.shape)
		}
		f.draw()
	}
	if f.copied.Clicked(gtx) && f.shape != "" {
		u.copyAs(gtx, u.shapeInFile(p, f), u.tr.T("native.simshape.inFile"))
	}
	src, id := u.app, p.id
	if f.model.Clicked(gtx) && f.c.Own && !f.busy {
		next := p.lives()
		next.Shapes = f.without(next.Shapes, f.every.Value)
		u.shapeDo(p, func() error { return src.PilotSimulated(id, next) })
	}
	if f.save.Clicked(gtx) && f.shape != "" && !f.busy {
		next := p.lives()
		next.Shapes = f.without(next.Shapes, f.every.Value)
		key := f.c.Key
		if f.every.Value {
			key = controlID(key)
		}
		next.Shapes[key] = f.auto(f.shape)
		held := f.c.ByHand
		u.shapeDo(p, func() error {
			err := src.PilotSimulated(id, next)
			if err == nil && held {
				err = src.ReleaseSimulatedControl(id, f.c.Key)
			}
			return err
		})
	}
}

// can says whether a shape may be chosen: one that follows needs something to follow.
func (f *shapeForm) can(p *simPage, shape string) bool {
	return shape != simulator.ShapeFollow || len(followable(p.data.Controls, &f.c)) > 0
}

// without is shapes less the one this value has, or less all of its kind's.
func (f *shapeForm) without(shapes map[string]simulator.Auto, all bool) map[string]simulator.Auto {
	out := map[string]simulator.Auto{}
	id := controlID(f.c.Key)
	for k, a := range shapes {
		if k == f.c.Key || all && controlID(k) == id {
			continue
		}
		out[k] = a
	}
	return out
}

// shapeDo has the device take what the form says, which stays open with the reason when
// it is refused.
func (u *ui) shapeDo(p *simPage, do func() error) {
	f := p.shaping
	f.busy, f.failed = true, ""
	go func() {
		err := do()
		u.m.post(func() {
			f.busy = false
			if err != nil {
				f.failed = err.Error()
			} else if p.shaping == f {
				p.shaping = nil
			}
			p.readAt = p.readAt.Add(-simPagePoll)
			u.readSimulator(true)
		})
	}()
}

func (u *ui) shapeInFile(p *simPage, f *shapeForm) string {
	a := f.auto(f.shape)
	var of simulator.Level
	for i := range p.data.Controls {
		if c := &p.data.Controls[i]; c.Key == a.Of && c.Level != nil {
			of = *c.Level
		}
	}
	return a.InFile(of)
}

func (u *ui) shapeFormBody(gtx C) D {
	p := u.sim.page
	f := p.shaping
	th, tr := u.th, u.tr
	c := th.C
	dev, _ := u.sim.device(p.id)
	m := u.modelOf(dev.Model)
	head := func(gtx C) D {
		return kit.Flow(gtx, 10, th.Label(15, c.Text, u.simText(m, f.c.Name, f.c.Spot)).Bold().Layout,
			th.Label(13, c.Muted, tr.T("native.simshape.hint")).Layout)
	}
	left := func(gtx C) D {
		cards := make([]layout.Widget, len(simulator.AutoShapes))
		for i, s := range simulator.AutoShapes {
			cards[i] = u.shapeCard(s, f.can(p, s))
		}
		return u.filled(gtx, 150, 10, cards...)
	}
	right := func(gtx C) D { return u.column(gtx, 12, u.shapeSettings(m)...) }
	parts := []layout.Widget{head}
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < simPageWide {
		parts = append(parts, right, left)
	} else {
		parts = append(parts, func(gtx C) D {
			return layout.Flex{}.Layout(gtx, layout.Flexed(1, left), layout.Rigid(layout.Spacer{Width: 18}.Layout), layout.Flexed(1, right))
		})
	}
	return material.List(th.Material(), &f.list).Layout(gtx, len(parts), func(gtx C, i int) D {
		return layout.Inset{Left: 20, Right: 20, Top: 7, Bottom: 7}.Layout(gtx, parts[i])
	})
}

// shapeCard is a shape to choose, drawn small as it is set.
func (u *ui) shapeCard(shape string, can bool) layout.Widget {
	f := u.sim.page.shaping
	th, tr := u.th, u.tr
	c := th.C
	click := made(f.picks, shape)
	name := tr.T(shapeNameKey + shape)
	return func(gtx C) D {
		on := f.shape == shape
		return click.Layout(gtx, func(gtx C) D {
			semantic.Button.Add(gtx.Ops)
			semantic.DescriptionOp(name).Add(gtx.Ops)
			semantic.SelectedOp(on).Add(gtx.Ops)
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			rec := op.Record(gtx.Ops)
			ink, hush := c.Text, c.Muted
			if !can {
				ink, hush = c.Muted, c.Muted
			}
			dims := layout.UniformInset(10).Layout(gtx, func(gtx C) D {
				return u.column(gtx, 4,
					func(gtx C) D {
						size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(40))
						col := c.Accent
						if !can {
							col = c.Muted
						}
						traceLine(gtx, f.drawn[shape].Values, image.Rectangle{Max: size}, col, 1.6, 0.06*(f.c.Level.Max-f.c.Level.Min))
						return D{Size: size}
					},
					th.Label(13, ink, name).Bold().Wrapped(2).Layout,
					th.Label(12, hush, tr.T(shapeLikeKey+shape)).Wrapped(2).Layout,
				)
			})
			call := rec.Stop()
			dims.Size.Y = max(dims.Size.Y, gtx.Dp(118))
			box := image.Rectangle{Max: dims.Size}
			back, edge := c.Card, c.Border
			switch {
			case on:
				back, edge = kit.Mix(c.Accent, c.Card, 0.12), c.Accent
			case click.Hovered() && can:
				back, edge = c.Cell, c.BorderHover
			}
			kit.Fill(gtx, back, box, gtx.Dp(6))
			kit.Outline(gtx, edge, box, gtx.Dp(6), gtx.Dp(1))
			if gtx.Focused(click) {
				kit.FocusRing(gtx, th, dims.Size, gtx.Dp(6))
			}
			call.Add(gtx.Ops)
			return dims
		})
	}
}

// traceLine draws values over a rectangle, to their own scale but for what moves by less
// than least, which is flat.
func traceLine(gtx C, values []float64, in image.Rectangle, col color.NRGBA, width float32, least float64) {
	if len(values) < 2 {
		return
	}
	lo, hi := slices.Min(values), slices.Max(values)
	if hi-lo < least {
		mid := (lo + hi) / 2
		lo, hi = mid-least/2, mid+least/2
	}
	scaled(gtx, values, in.Inset(gtx.Dp(3)), lo, hi, col, width, 0)
}

// scaled draws values over a rectangle, lo at its bottom and hi at its top.
func scaled(gtx C, values []float64, in image.Rectangle, lo, hi float64, col color.NRGBA, width, dash float32) {
	if hi <= lo {
		hi = lo + 1
	}
	pts := make([]f32.Point, len(values))
	for i, v := range values {
		pts[i] = f32.Pt(float32(in.Min.X)+float32(i)/float32(max(len(values)-1, 1))*float32(in.Dx()),
			float32(in.Max.Y)-float32(min(max((v-lo)/(hi-lo), 0), 1))*float32(in.Dy()))
	}
	px := gtx.Metric.PxPerDp
	strokeLine(gtx, pts, col, width*px, dash*px, dash*0.8*px)
}

// shapeSettings is the shape chosen: what it comes to, its settings, and what a file
// says of it.
func (u *ui) shapeSettings(m *simulator.ModelInfo) []layout.Widget {
	p := u.sim.page
	f := p.shaping
	th, tr := u.th, u.tr
	c := th.C
	if f.shape == "" {
		said := tr.T("native.simshape.stays")
		if f.c.Goes == simulator.GoesAfter {
			names := make([]string, len(f.c.After))
			for i, n := range f.c.After {
				names[i] = u.kindOf(m, n)
			}
			said = tr.T("native.simshape.follows", "what", strings.Join(names, ", "))
		}
		return []layout.Widget{u.iconNote("activity", said)}
	}
	out := []layout.Widget{func(gtx C) D { return u.shapePreview(gtx) }}
	if f.shape == simulator.ShapeFollow {
		others := followable(p.data.Controls, &f.c)
		names := make([]string, len(others))
		for i, x := range others {
			names[i] = u.simText(m, x.Name, x.Spot)
		}
		out = append(out, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.fixed(170, th.Label(13, c.TextLight, tr.T("native.simshape.set.follow.of")).Wrapped(2).Layout)),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return th.Select(&f.of, names...).Wide(gtx.Metric.PxToDp(gtx.Constraints.Max.X)).Layout(gtx)
				}),
			)
		})
	}
	row := func(k shapeKnob) layout.Widget {
		if k.kind == simulator.FieldDays {
			return func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(u.fixed(170, th.Label(13, c.TextLight, tr.T(k.name)).Wrapped(2).Layout)),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(th.Select(&f.days, tr.T("native.simshape.everyDay"), tr.T("native.simshape.workDays")).Wide(200).Layout),
				)
			}
		}
		r, _, _ := k.between()
		return u.sliderRow(tr.T(k.name), 170, 86, th.Slider(made(f.knobs, k.id), r).Layout, u.knobSaid(k), nil)
	}
	for _, k := range f.settings() {
		out = append(out, row(k))
	}
	out = append(out, th.Rule, func(gtx C) D {
		return kit.Flow(gtx, 20, th.Checkbox(&f.noisy, tr.T("native.simshape.noise")).Layout, th.Checkbox(&f.peaky, tr.T("native.simshape.spikes")).Layout)
	})
	for _, k := range f.over() {
		out = append(out, row(k))
	}
	if f.c.Rows > 1 {
		out = append(out, th.Checkbox(&f.every, tr.T("native.simshape.all", "count", f.c.Rows)).Layout)
	}
	if !p.lives().On {
		out = append(out, u.iconNote("gauge", tr.T("native.simshape.pilotOff")))
	}
	code := u.shapeInFile(p, f)
	return append(out, func(gtx C) D {
		return u.column(gtx, 6,
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, u.iconNote("file", tr.T("native.simshape.inFile"))),
					layout.Rigid(th.IconButton(&f.copied, "copy").Smaller().Layout),
				)
			},
			func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				rec := op.Record(gtx.Ops)
				dims := layout.UniformInset(10).Layout(gtx, th.Code(12, c.Text, code).Wrapped(8).Layout)
				call := rec.Stop()
				box := image.Rectangle{Max: dims.Size}
				kit.Fill(gtx, c.Bg, box, gtx.Dp(6))
				kit.Outline(gtx, c.Border, box, gtx.Dp(6), gtx.Dp(1))
				call.Add(gtx.Ops)
				return dims
			},
		)
	})
}

// shapePreview draws the shape over the time that shows it, and dashed what it follows.
func (u *ui) shapePreview(gtx C) D {
	f := u.sim.page.shaping
	th, tr := u.th, u.tr
	c := th.C
	l := f.c.Level
	all := f.big.Values
	lo, hi := slices.Min(all), slices.Max(all)
	room := max(0.12*(hi-lo), 0.04*(l.Max-l.Min))
	lo, hi = max(lo-room, l.Min), min(hi+room, l.Max)
	step := l.Step
	if hi-lo < 10 && (step == 0 || step >= 1) {
		step = 0.1
	}
	return th.Card(gtx, 12, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return u.column(gtx, 8,
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(14, c.Text, tr.T(shapeNameKey+f.shape)).Bold().Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("native.simshape.span", "time", spanSaid(u, f.big.Span.Seconds()))).Layout),
				)
			},
			func(gtx C) D {
				size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(180))
				left, foot := gtx.Dp(62), gtx.Dp(20)
				box := image.Rect(left, gtx.Dp(8), size.X-gtx.Dp(4), size.Y-foot)
				put := func(at image.Point, wide int, s string, how text.Alignment) {
					g := gtx
					g.Constraints = layout.Exact(image.Pt(wide, gtx.Dp(16)))
					g.Constraints.Min.Y = 0
					o := op.Offset(at).Push(gtx.Ops)
					th.Code(11, c.Muted, s).Aligned(how).Layout(g)
					o.Pop()
				}
				for i := range 3 {
					y := box.Min.Y + box.Dy()*i/2
					kit.Fill(gtx, c.Border, image.Rect(box.Min.X, y, box.Max.X, y+max(gtx.Dp(1), 1)), 0)
					put(image.Pt(0, y-gtx.Dp(8)), left-gtx.Dp(8), u.levelSays(hi-(hi-lo)*float64(i)/2, l.Unit, step), text.End)
				}
				third := box.Dx() / 3
				put(image.Pt(box.Min.X, box.Max.Y+gtx.Dp(4)), third, "0", text.Start)
				put(image.Pt(box.Min.X+third, box.Max.Y+gtx.Dp(4)), third, spanSaid(u, math.Round(f.big.Span.Seconds()/2)), text.Middle)
				put(image.Pt(box.Max.X-third, box.Max.Y+gtx.Dp(4)), third, spanSaid(u, f.big.Span.Seconds()), text.End)
				if len(f.big.Lead) > 0 {
					// What is followed is drawn to its own scale: when it goes up, and by how much of
					// what it may.
					scaled(gtx, f.big.Lead, box, l.Min, l.Max, c.Warn, 1.4, 5)
				}
				scaled(gtx, all, box, lo, hi, c.Accent, 2, 0)
				return D{Size: size}
			},
			th.Label(12, c.Muted, tr.T(shapeNoteKey+f.shape)).Wrapped(3).Layout,
		)
	})
}

func (u *ui) shapeFormActions(gtx C) D {
	f := u.sim.page.shaping
	th, tr := u.th, u.tr
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(th.Button(&f.model, kit.Tertiary, tr.T("native.simshape.asModel")).WithIcon("undo-2").Off(!f.c.Own || f.busy).Layout),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Flexed(1, th.Label(12, th.C.Bad, f.failed).Wrapped(3).Layout),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			return kit.Flow(gtx, 8, th.Button(&f.cancel, kit.Tertiary, tr.T("common.cancel")).Layout,
				th.Button(&f.save, kit.Primary, tr.T("common.save")).Off(f.shape == "" || f.busy).Layout)
		}),
	)
}
