package native

import (
	"encoding/json"
	"fmt"
	"image"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// The options of a widget, set over the dashboard it is on: a dialog showing
// the widget as it would be, and what its kind has a use for. What is saved is
// the session's, for every device the dashboard draws together, and never the
// preset's file; what is polled does not move.

// widgetForm is the dialog over one widget.
type widgetForm struct {
	dlg   kit.Dialog
	list  widget.List
	board string
	index int
	// base is the widget as it was, whose readings, place and drawing are
	// kept as they are.
	base preset.Widget

	title, unit                                     widget.Editor
	size, style                                     kit.Choice
	period, decimals, sort                          kit.Select
	periods                                         []int
	stacked, log, zero, legend, spark, trend, wrong widget.Bool
	stats                                           map[string]*widget.Clickable
	statsOn                                         []string
	colours                                         []int
	swatches                                        map[string]*widget.Clickable
	states                                          []stateChoice
	warnMin, warnMax, min, max, lasting             widget.Editor
	alert                                           widget.Bool

	reset, cancel, save widget.Clickable
	saving              bool
	problems            []string
	card                *dashCard
}

// stateChoice is the colour given to one state, "" leaving it to its word.
type stateChoice struct {
	key, word string
	colour    *kit.Select
}

// stateWords are the colours a state can be given, after the choice that
// leaves it to its word.
var stateWords = preset.ViewWords()["state"]

// openWidgetForm opens the options of widget i of the board shown.
func (u *ui) openWidgetForm(f frame, i int) {
	ws := f.board.widgets()
	if i >= len(ws) {
		return
	}
	form := &widgetForm{board: f.board.key, index: i, base: ws[i], stats: map[string]*widget.Clickable{},
		swatches: map[string]*widget.Clickable{}, card: &dashCard{scope: scope{follow: true}, zoom: map[string]*past{}}}
	form.list.Axis = layout.Vertical
	for _, ed := range []*widget.Editor{&form.title, &form.unit, &form.warnMin, &form.warnMax, &form.min, &form.max, &form.lasting} {
		ed.SingleLine = true
	}
	form.show(ws[i])
	u.dash.form = form
}

// show fills the fields with a widget.
func (e *widgetForm) show(w preset.Widget) {
	v := w.Drawn()
	single(&e.title, w.Title)
	single(&e.unit, w.Unit)
	words := preset.ViewWords()
	e.size.Selected = pick(words["size"], v.Size)
	e.style.Selected = pick(words["style"], v.Style)
	e.sort.Selected = slices.Index(words["sort"], v.Sort) + 1
	e.periods = append([]int{0}, periods...)
	if v.PeriodSec > 0 && !slices.Contains(e.periods, v.PeriodSec) {
		e.periods = append(e.periods, v.PeriodSec) // the preset's own
		slices.Sort(e.periods)
	}
	e.period.Selected = max(0, slices.Index(e.periods, v.PeriodSec))
	e.decimals.Selected = 0
	if v.Decimals != nil {
		e.decimals.Selected = *v.Decimals + 1
	}
	e.stacked.Value, e.log.Value, e.zero.Value, e.legend.Value = v.Stacked, v.Log, *v.FromZero, *v.Legend
	e.spark.Value, e.trend.Value, e.wrong.Value = v.Spark, v.Trend, v.Problems
	e.statsOn = slices.Clone(*v.Stats)
	e.colours = make([]int, min(len(w.OIDs), maxSeries))
	copy(e.colours, v.Colours)

	keys := slices.Collect(maps.Keys(w.Labels))
	for k := range w.States {
		if _, ok := w.Labels[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, kit.NaturalCompare)
	e.states = nil
	for _, k := range keys {
		e.states = append(e.states, stateChoice{key: k, word: w.Labels[k],
			colour: &kit.Select{Selected: slices.Index(stateWords, w.States[k]) + 1}})
	}

	var t preset.Threshold
	if w.Threshold != nil {
		t = *w.Threshold
	}
	number := func(ed *widget.Editor, v *float64) {
		s := ""
		if v != nil {
			s = strconv.FormatFloat(*v, 'f', -1, 64)
		}
		single(ed, s)
	}
	number(&e.warnMin, t.WarnMin)
	number(&e.warnMax, t.WarnMax)
	number(&e.min, t.Min)
	number(&e.max, t.Max)
	single(&e.lasting, "")
	if t.ForSeconds > 0 {
		single(&e.lasting, strconv.Itoa(t.ForSeconds))
	}
	e.alert.Value = t.Alerts()
}

// widget is what the fields say, and the fields that hold no number where they
// should. What is as it would be without being said is left out, so that a
// widget nobody touched is written as it was read.
func (e *widgetForm) widget() (preset.Widget, []*widget.Editor) {
	w := e.base
	words := preset.ViewWords()
	takes := func(option string) bool { return preset.ViewTakes(w.Kind, option) }
	w.Title, w.Unit = strings.TrimSpace(e.title.Text()), strings.TrimSpace(e.unit.Text())

	var v preset.View
	if w.View != nil {
		v = *w.View
	}
	word := func(option string, i int, usual string) string {
		if s := words[option][i]; takes(option) && s != usual {
			return s
		}
		return ""
	}
	v.Size = word("size", e.size.Selected, preset.SizeNormal)
	v.Style = word("style", e.style.Selected, preset.StyleArea)
	v.Sort = ""
	if i := e.sort.Selected; i > 0 {
		v.Sort = word("sort", i-1, "")
	}
	v.PeriodSec = 0
	if takes("periodSec") {
		v.PeriodSec = e.periods[min(e.period.Selected, len(e.periods)-1)]
	}
	v.Decimals = nil
	if n := e.decimals.Selected - 1; n >= 0 && takes("decimals") {
		v.Decimals = &n
	}
	v.Stacked, v.Log = takes("stacked") && e.stacked.Value, takes("log") && e.log.Value && !e.stacked.Value
	off := func(option string, on bool) *bool {
		if on || !takes(option) {
			return nil
		}
		return new(bool)
	}
	v.FromZero, v.Legend = off("fromZero", e.zero.Value), off("legend", e.legend.Value)
	v.Spark, v.Trend = takes("spark") && e.spark.Value, takes("trend") && e.trend.Value
	v.Problems = takes("problems") && e.wrong.Value
	v.Stats = nil
	if takes("stats") && !slices.Equal(e.statsOn, *(preset.Widget{Kind: w.Kind}).Drawn().Stats) {
		stats := append([]string{}, e.statsOn...)
		v.Stats = &stats
	}
	v.Colours = nil
	if takes("colours") {
		// Up to the last one chosen.
		n := len(e.colours)
		for n > 0 && e.colours[n-1] == 0 {
			n--
		}
		if n > 0 {
			v.Colours = slices.Clone(e.colours[:n])
		}
	}
	w.View = &v
	if said, err := json.Marshal(v); err == nil && string(said) == "{}" {
		w.View = nil
	}

	w.States = nil
	for _, s := range e.states {
		if i := s.colour.Selected; i > 0 {
			if w.States == nil {
				w.States = map[string]string{}
			}
			w.States[s.key] = stateWords[i-1]
		}
	}

	var wrong []*widget.Editor
	number := func(ed *widget.Editor) *float64 {
		n := bandNumber(ed.Text())
		if n == nil && strings.TrimSpace(ed.Text()) != "" {
			wrong = append(wrong, ed)
		}
		return n
	}
	if preset.TakesThreshold(w.Kind) {
		t := preset.Threshold{Min: number(&e.min), Max: number(&e.max), WarnMin: number(&e.warnMin), WarnMax: number(&e.warnMax)}
		if t.Bounded() {
			if s := number(&e.lasting); s != nil {
				t.ForSeconds = int(*s)
			}
			if !e.alert.Value {
				t.AlertEnabled = new(bool)
			}
		}
		w.Threshold = &t
		if !t.Bounded() && t.WarnMin == nil && t.WarnMax == nil {
			w.Threshold = nil
		}
	}
	return w, wrong
}

// boardIn is the board a form is over, or false once it is gone.
func (e *widgetForm) boardIn(f frame) bool {
	return f.board.key == e.board && e.index < len(f.board.widgets()) && f.board.widgets()[e.index].Kind == e.base.Kind
}

// widgetFormUpdate reads the dialog.
func (u *ui) widgetFormUpdate(gtx C, f frame) {
	e := u.dash.form
	if e == nil {
		return
	}
	if e.dlg.Dismissed(gtx) || e.cancel.Clicked(gtx) || !e.boardIn(f) {
		u.dash.form = nil
		return
	}
	e.size.Update(gtx)
	e.style.Update(gtx)
	e.period.Update(gtx, len(e.periods))
	e.decimals.Update(gtx, preset.MaxDecimals+2)
	e.sort.Update(gtx, len(preset.ViewWords()["sort"])+1)
	for _, s := range e.states {
		s.colour.Update(gtx, len(stateWords)+1)
	}
	for _, k := range preset.ViewWords()["stats"] {
		if clickOf(e.stats, k).Clicked(gtx) {
			if i := slices.Index(e.statsOn, k); i >= 0 {
				e.statsOn = slices.Delete(e.statsOn, i, i+1)
			} else {
				e.statsOn = append(e.statsOn, k)
			}
		}
	}
	for i := range e.colours {
		for c := 1; c <= preset.PaletteSize; c++ {
			if clickOf(e.swatches, fmt.Sprint(i, "/", c)).Clicked(gtx) {
				if e.colours[i] == c {
					c = 0 // pressed again, its own
				}
				e.colours[i] = c
				break
			}
		}
	}
	if e.reset.Clicked(gtx) {
		// How it looks: what it is called, its unit and its limits are what
		// it says.
		plain, _ := e.widget()
		plain.View, plain.States = nil, nil
		e.show(plain)
	}
	if e.save.Clicked(gtx) && !e.saving {
		u.saveWidget(f, e)
	}
}

// saveWidget writes the widget into every session of the board, each keeping
// its own readings.
func (u *ui) saveWidget(f frame, e *widgetForm) {
	w, wrong := e.widget()
	e.problems = nil
	if len(wrong) > 0 {
		e.problems = []string{u.tr.T("native.dash.notNumber")}
		return
	}
	type change struct {
		id           string
		widgets, was []preset.Widget
	}
	var changes []change
	for _, s := range f.board.sessions {
		ws := slices.Clone(s.Preset.Widgets)
		own := ws[e.index]
		set := w
		set.OIDs, set.OIDLabels, set.Calcs, set.Discover, set.Map, set.Layout = own.OIDs, own.OIDLabels, own.Calcs, own.Discover, own.Map, own.Layout
		ws[e.index] = set
		changes = append(changes, change{s.ID, ws, s.Preset.Widgets})
	}
	for _, p := range preset.CheckDrawing(changes[0].widgets) {
		e.problems = append(e.problems, u.tr.T(p.Message, presetArgs(p.Args)...))
	}
	if len(e.problems) > 0 {
		return
	}
	e.saving = true
	src := u.app
	go func() {
		var done []storage.Session
		var err error
		for i, c := range changes {
			var s storage.Session
			if s, err = src.SetWidgets(c.id, c.widgets); err != nil {
				// All of them or none: devices drawn differently are no
				// longer one dashboard.
				done = done[:0]
				for _, c := range changes[:i] {
					if s, back := src.SetWidgets(c.id, c.was); back == nil {
						done = append(done, s)
					}
				}
				break
			}
			done = append(done, s)
		}
		u.m.post(func() {
			for _, s := range done {
				u.m.putSession(s)
			}
			e.saving = false
			if err != nil {
				e.problems = []string{err.Error()}
				return
			}
			if u.dash.form == e {
				u.dash.form = nil
			}
		})
	}()
}

// widgetFormDrawing is the widget as the form has it, over the readings of the
// one it is about.
func (u *ui) widgetFormDrawing(f frame) (drawing, bool) {
	e := u.dash.form
	if e == nil || !e.boardIn(f) {
		return drawing{}, false
	}
	w, _ := e.widget()
	d := u.drawingOf(f, e.index, &w, e.card)
	d.trial = true
	// Its own period, and not the one the page is looked at over.
	cadence := 0
	for _, s := range f.board.sessions {
		cadence = max(cadence, s.IntervalMs/1000)
	}
	d.period = time.Duration(w.Period(cadence)) * time.Second
	d.past = func(id string) *past { return u.dash.past[pastKey{id, d.period}] }
	return d, true
}

// The words of the options, written out for keys_test.
var (
	sizeNames  = []string{"native.dash.sizeSmall", "native.dash.sizeNormal", "native.dash.sizeLarge"}
	styleNames = []string{"native.dash.styleArea", "native.dash.styleLine", "native.dash.styleBars"}
	sortNames  = []string{"native.dash.sortDevice", "native.dash.sortName", "native.dash.sortWorst", "native.dash.sortHighest"}
	colourings = []string{"native.dash.stateAuto", "native.dash.stateGood", "native.dash.stateWarn", "native.dash.stateBad", "native.dash.stateNone"}
)

func (u *ui) said(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = u.tr.T(k)
	}
	return out
}

// widgetFormView draws the dialog over the page.
func (u *ui) widgetFormView(gtx C, f frame, d drawing) {
	e := u.dash.form
	th, tr := u.th, u.tr
	th.Dialog(&e.dlg, tr.T("native.dash.set")).WithIcon("sliders-horizontal").Wide(780).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(18).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return u.widgetTrial(gtx, d) }),
					layout.Rigid(layout.Spacer{Height: 14}.Layout),
					layout.Flexed(1, func(gtx C) D {
						return material.List(th.Material(), &e.list).Layout(gtx, 1, func(gtx C, _ int) D {
							return layout.Inset{Right: 12}.Layout(gtx, func(gtx C) D { return u.widgetFields(gtx, f, d) })
						})
					}),
				)
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Button(&e.reset, kit.Tertiary, tr.T("native.dash.reset")).WithIcon("undo-2").Layout),
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&e.save, kit.Primary, tr.T("common.save")).Off(e.saving).Layout),
			)
		})
}

// widgetTrial is the card as it would be, at the height it asks for up to
// what leaves room for the fields.
func (u *ui) widgetTrial(gtx C, d drawing) D {
	w := gtx.Constraints.Max.X
	h := min(max(u.natural(gtx, d, w), gtx.Dp(minRowH)), gtx.Constraints.Max.Y*45/100)
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	u.card(gtx, d, false)
	return D{Size: image.Pt(w, h)}
}

// widgetFields are the options the widget's kind has a use for.
func (u *ui) widgetFields(gtx C, f frame, d drawing) D {
	e := u.dash.form
	th, tr := u.th, u.tr
	kind := e.base.Kind
	takes := func(option string) bool { return preset.ViewTakes(kind, option) }

	fields := []layout.Widget{u.fld(tr.T("preset.widgetTitle"), th.Field(&e.title, "").Layout, "")}
	if kind != preset.KindStatus && kind != preset.KindMap {
		fields = append(fields, u.fld(tr.T("native.dash.unit"), th.Field(&e.unit, "").Layout, ""))
	}
	if takes("size") {
		fields = append(fields, u.fld(tr.T("native.dash.size"), th.Segmented(&e.size, u.said(sizeNames)...).Layout, ""))
	}
	if takes("style") {
		fields = append(fields, u.fld(tr.T("native.dash.style"), th.Segmented(&e.style, u.said(styleNames)...).Layout, ""))
	}
	if takes("periodSec") {
		choices := []string{tr.T("native.dash.auto")}
		for _, s := range e.periods[1:] {
			choices = append(choices, u.periodText(time.Duration(s)*time.Second))
		}
		fields = append(fields, u.fld(tr.T("native.dash.period"), th.Select(&e.period, choices...).Layout, ""))
	}
	if takes("decimals") {
		choices := []string{tr.T("native.dash.auto")}
		for n := 0; n <= preset.MaxDecimals; n++ {
			choices = append(choices, strconv.Itoa(n))
		}
		fields = append(fields, u.fld(tr.T("native.dash.decimals"), th.Select(&e.decimals, choices...).Layout, ""))
	}
	if takes("sort") {
		fields = append(fields, u.fld(tr.T("native.dash.sort"), th.Select(&e.sort, u.said(sortNames)...).Layout, ""))
	}

	var ticks []func(C) D
	tick := func(option string, b *widget.Bool, label string) {
		if takes(option) {
			ticks = append(ticks, th.Checkbox(b, label).Layout)
		}
	}
	tick("stacked", &e.stacked, tr.T("native.dash.stacked"))
	if !e.stacked.Value {
		tick("log", &e.log, tr.T("native.dash.log"))
		tick("fromZero", &e.zero, tr.T("monitor.zeroBased"))
	}
	tick("legend", &e.legend, tr.T("native.dash.legend"))
	tick("spark", &e.spark, tr.T("native.dash.spark"))
	tick("trend", &e.trend, tr.T("native.dash.trend"))
	tick("problems", &e.wrong, tr.T("native.dash.problems"))

	rows := []layout.Widget{}
	for _, p := range e.problems {
		rows = append(rows, u.problemLine(problem{text: p, bad: true}))
	}
	rows = append(rows, func(gtx C) D { return u.formGrid(gtx, fields...) })
	if len(ticks) > 0 {
		rows = append(rows, func(gtx C) D { return kit.Flow(gtx, 16, ticks...) })
	}
	if takes("stats") {
		rows = append(rows, u.fld(tr.T("native.dash.stats"), u.statChips, ""))
	}
	if takes("colours") && !d.several && len(e.colours) > 0 {
		rows = append(rows, u.grpHead(tr.T("native.dash.colours")), func(gtx C) D { return u.colourRows(gtx, d) })
	}
	if len(e.states) > 0 && preset.TakesStates(kind) {
		cells := make([]layout.Widget, len(e.states))
		for i, s := range e.states {
			cells[i] = func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(13, th.C.Text, strings.TrimSpace(s.key+"  "+s.word)).Layout),
					layout.Rigid(th.Select(s.colour, u.said(colourings)...).Wide(150).Layout),
				)
			}
		}
		rows = append(rows, u.grpHead(tr.T("native.dash.states")), func(gtx C) D { return u.formGrid(gtx, cells...) })
	}
	if preset.TakesThreshold(kind) {
		rows = append(rows, u.grpHead(tr.T("native.dash.levels")), u.levelRows)
		if slices.ContainsFunc(d.readings, func(r reading) bool { return isCounter(r.typ()) }) {
			rows = append(rows, u.sub(tr.T("native.dash.levelsCounter")))
		}
	}
	kept := tr.T("native.dash.kept")
	if n := len(f.board.sessions); n > 1 {
		kept = tr.T("native.dash.keptAll", "count", n)
	}
	return u.rows(gtx, 14, append(rows, u.sub(kept))...)
}

// statChips are the statistics, on or off, in the order they were asked for.
func (u *ui) statChips(gtx C) D {
	e := u.dash.form
	var chips []func(C) D
	for _, k := range preset.ViewWords()["stats"] {
		on := slices.Contains(e.statsOn, k)
		chips = append(chips, func(gtx C) D {
			b := u.th.Button(clickOf(e.stats, k), kit.Secondary, u.tr.T(statNames[k])).Smaller().On(on)
			if on {
				b = b.WithIcon("check")
			}
			return b.Layout(gtx)
		})
	}
	return kit.Flow(gtx, 6, chips...)
}

// colourRows are the chart's curves and the palette each picks from.
func (u *ui) colourRows(gtx C, d drawing) D {
	e := u.dash.form
	dark := u.m.dark()
	var rows []layout.Widget
	for i, r := range d.readings[:min(len(d.readings), len(e.colours))] {
		rows = append(rows, func(gtx C) D {
			items := []layout.FlexChild{layout.Flexed(1, u.th.Label(13, u.th.C.Text, u.nameOf(d, r)).Layout)}
			for c := 1; c <= preset.PaletteSize; c++ {
				on := e.colours[i] == c || e.colours[i] == 0 && c == i+1
				items = append(items, layout.Rigid(func(gtx C) D {
					return clickOf(e.swatches, fmt.Sprint(i, "/", c)).Layout(gtx, func(gtx C) D {
						side, in := gtx.Dp(24), gtx.Dp(4)
						box := image.Rect(in, in, side-in, side-in)
						kit.Fill(gtx, seriesColour(c-1, dark), box, gtx.Dp(3))
						if on {
							kit.Outline(gtx, u.th.C.Text, image.Rect(1, 1, side-1, side-1), gtx.Dp(5), gtx.Dp(2))
						}
						defer op.Offset(image.Point{}).Push(gtx.Ops).Pop()
						pointer.CursorPointer.Add(gtx.Ops)
						return D{Size: image.Pt(side, side)}
					})
				}))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
		})
	}
	return u.rows(gtx, 2, rows...)
}

// levelRows are the two limits: one that colours, and one that raises an
// incident.
func (u *ui) levelRows(gtx C) D {
	e := u.dash.form
	th, tr := u.th, u.tr
	bound := func(label string, ed *widget.Editor) layout.Widget {
		return u.fld(label, func(gtx C) D {
			bad := strings.TrimSpace(ed.Text()) != "" && bandNumber(ed.Text()) == nil
			return th.Field(ed, "").Wrong(bad).Layout(gtx)
		}, "")
	}
	level := func(state kit.State, name string, below, above *widget.Editor) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.End}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return th.Stated(gtx, state, name, 13) })
				}),
				layout.Flexed(1, bound(tr.T("native.dash.below"), below)),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, bound(tr.T("native.dash.above"), above)),
			)
		}
	}
	rows := []layout.Widget{
		level(kit.StateWarn, tr.T("native.dash.levelWarn"), &e.warnMin, &e.warnMax),
		level(kit.StateBad, tr.T("native.dash.levelBad"), &e.min, &e.max),
	}
	if bandNumber(e.min.Text()) != nil || bandNumber(e.max.Text()) != nil {
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.End}.Layout(gtx,
				layout.Flexed(2, func(gtx C) D {
					return layout.Inset{Bottom: 8}.Layout(gtx, th.Checkbox(&e.alert, tr.T("native.dash.alert")).Layout)
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, bound(tr.T("native.dash.lasting"), &e.lasting)),
			)
		})
	}
	return u.rows(gtx, 8, append(rows, u.sub(tr.T("native.dash.levelsHint")))...)
}
