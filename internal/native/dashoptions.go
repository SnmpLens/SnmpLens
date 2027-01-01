package native

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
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

	title, body                                     widget.Editor
	size, style, shape                              kit.Choice
	period, sort, top, by, only                     kit.Select
	periods, tops                                   []int
	sorts                                           []string
	stacked, log, zero, legend, spark, trend, wrong widget.Bool
	stats                                           map[string]*widget.Clickable
	statsOn                                         []string
	colours                                         []int
	swatches                                        map[string]*widget.Clickable
	scaleMin, scaleMax, goal                        widget.Editor
	valueForm
	// columns are a table's, and column the one whose fields are shown.
	columns []*columnForm
	column  kit.Choice

	reset, cancel, save widget.Clickable
	saving              bool
	problems            []string
	card                *dashCard

	// of is the board it is over, as it was when the widget was last there: somebody
	// else may move it, and then the form follows, or change it, and then it is lost.
	of   board
	lost bool
	// again is a save to do over, one more dashboard having been saved just before it,
	// and tries how many there were.
	again bool
	tries int
}

// valueForm is how one figure is written and judged: a widget's, or a table's
// column's.
type valueForm struct {
	unit                                widget.Editor
	decimals                            kit.Select
	states                              []stateChoice
	warnMin, warnMax, min, max, lasting widget.Editor
	alert                               widget.Bool
}

// columnForm is one column of a table. base is the column as it was, whose
// object is kept.
type columnForm struct {
	base preset.Column
	name widget.Editor
	bar  widget.Bool
	valueForm
}

// stateChoice is the colour given to one state, "" leaving it to its word, and whether it
// is one to be told of.
type stateChoice struct {
	key, word string
	colour    *kit.Select
	wrong     *widget.Bool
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
	form := &widgetForm{board: f.board.key, of: f.board, index: i, base: ws[i], stats: map[string]*widget.Clickable{},
		swatches: map[string]*widget.Clickable{}, card: &dashCard{scope: scope{follow: true}, zoom: map[string]*past{}}}
	form.list.Axis = layout.Vertical
	form.show(ws[i])
	u.dash.form = form
}

// show fills the fields with a widget.
func (e *widgetForm) show(w preset.Widget) {
	v := w.Drawn()
	single(&e.title, w.Title)
	e.body.SetText(w.Text)
	words := preset.ViewWords()
	e.size.Selected = pick(words["size"], v.Size)
	e.style.Selected = pick(words["style"], v.Style)
	e.shape.Selected = pick(words["shape"], v.Shape)
	e.by.Selected = pick(words["by"], v.By)
	e.only.Selected = slices.Index(words["only"], v.Only) + 1
	e.sorts = preset.SortsOf(w.Kind)
	if w.Kind != preset.KindRanking {
		e.sorts = append([]string{""}, e.sorts...) // the device's own order
	}
	e.sort.Selected = pick(e.sorts, v.Sort)
	e.tops = slices.Clone(topChoices)
	if v.Top > 0 && !slices.Contains(e.tops, v.Top) {
		e.tops = append(e.tops, v.Top) // the preset's own
		slices.Sort(e.tops)
	}
	if w.Kind == preset.KindTable {
		e.tops = append([]int{0}, e.tops...) // all of them
	}
	e.top.Selected = max(0, slices.Index(e.tops, v.Top))
	setNumber(&e.scaleMin, v.Min)
	setNumber(&e.scaleMax, v.Max)
	setNumber(&e.goal, v.Goal)
	e.periods = append([]int{0}, periods...)
	if v.PeriodSec > 0 && !slices.Contains(e.periods, v.PeriodSec) {
		e.periods = append(e.periods, v.PeriodSec) // the preset's own
		slices.Sort(e.periods)
	}
	e.period.Selected = max(0, slices.Index(e.periods, v.PeriodSec))
	e.stacked.Value, e.log.Value, e.zero.Value, e.legend.Value = v.Stacked, v.Log, *v.FromZero, *v.Legend
	e.spark.Value, e.trend.Value, e.wrong.Value = v.Spark, v.Trend, v.Problems
	e.statsOn = slices.Clone(*v.Stats)
	e.colours = make([]int, min(len(w.OIDs), maxSeries))
	copy(e.colours, v.Colours)

	e.fill(w.Unit, v.Decimals, w.Labels, w.States, w.Threshold)
	e.columns = make([]*columnForm, len(w.Columns))
	for i, c := range w.Columns {
		f := &columnForm{base: c}
		single(&f.name, c.Name)
		f.bar.Value = c.Bar
		f.fill(c.Unit, c.Decimals, c.Labels, c.States, c.Threshold)
		e.columns[i] = f
	}
}

// topChoices are how many lines a widget may be asked to keep to.
var topChoices = []int{3, 5, 10, 15, 20, 30, 50, 100}

// setNumber fills a field with a number, or with nothing.
func setNumber(ed *widget.Editor, v *float64) {
	s := ""
	if v != nil {
		s = trimAll(*v)
	}
	single(ed, s)
}

// fill shows how a figure is written and judged.
func (e *valueForm) fill(unit string, decimals *int, labels, states map[string]string, band *preset.Threshold) {
	single(&e.unit, unit)
	e.decimals.Selected = 0
	if decimals != nil {
		e.decimals.Selected = *decimals + 1
	}
	keys := slices.Collect(maps.Keys(labels))
	for k := range states {
		if _, ok := labels[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, kit.NaturalCompare)
	var t preset.Threshold
	if band != nil {
		t = *band
	}
	e.states = nil
	for _, k := range keys {
		e.states = append(e.states, stateChoice{key: k, word: labels[k],
			colour: &kit.Select{Selected: slices.Index(stateWords, states[k]) + 1}, wrong: &widget.Bool{Value: slices.Contains(t.Is, k)}})
	}

	setNumber(&e.warnMin, t.WarnMin)
	setNumber(&e.warnMax, t.WarnMax)
	setNumber(&e.min, t.Min)
	setNumber(&e.max, t.Max)
	single(&e.lasting, "")
	if t.ForSeconds > 0 {
		single(&e.lasting, strconv.Itoa(t.ForSeconds))
	}
	e.alert.Value = t.Alerts()
}

// written are the decimals chosen, nil to leave them to the figure.
func (e *valueForm) written() *int {
	if n := e.decimals.Selected - 1; n >= 0 {
		return &n
	}
	return nil
}

// coloured are the colours given to the states, nil when none was.
func (e *valueForm) coloured() map[string]string {
	var out map[string]string
	for _, s := range e.states {
		if i := s.colour.Selected; i > 0 {
			if out == nil {
				out = map[string]string{}
			}
			out[s.key] = stateWords[i-1]
		}
	}
	return out
}

// wrong are the states to be told of.
func (e *valueForm) wrong() []string {
	var out []string
	for _, s := range e.states {
		if s.wrong.Value && s.word != "" {
			out = append(out, s.key)
		}
	}
	return out
}

// numbers reads fields, remembering those that hold something else.
type numbers struct{ wrong []*widget.Editor }

func (n *numbers) of(ed *widget.Editor) *float64 {
	v := bandNumber(ed.Text())
	if v == nil && strings.TrimSpace(ed.Text()) != "" {
		n.wrong = append(n.wrong, ed)
	}
	return v
}

// limits is the band, nil when there is none.
func (e *valueForm) limits(n *numbers) *preset.Threshold {
	t := preset.Threshold{Min: n.of(&e.min), Max: n.of(&e.max), WarnMin: n.of(&e.warnMin), WarnMax: n.of(&e.warnMax), Is: e.wrong()}
	if t.Bounded() {
		if s := n.of(&e.lasting); s != nil {
			t.ForSeconds = int(*s)
		}
		if !e.alert.Value {
			t.AlertEnabled = new(bool)
		}
	} else if t.WarnMin == nil && t.WarnMax == nil {
		return nil
	}
	return &t
}

func (e *valueForm) update(gtx C) {
	e.decimals.Update(gtx, preset.MaxDecimals+2)
	for _, s := range e.states {
		s.colour.Update(gtx, len(stateWords)+1)
	}
}

// widget is what the fields say, and the fields that hold no number where they
// should. What is as it would be without being said is left out, so that a
// widget nobody touched is written as it was read.
func (e *widgetForm) widget() (preset.Widget, []*widget.Editor) {
	w := e.base
	words := preset.ViewWords()
	takes := func(option string) bool { return preset.ViewTakes(w.Kind, option) }
	var n numbers
	w.Title = strings.TrimSpace(e.title.Text())
	if takesUnit(w.Kind) {
		w.Unit = strings.TrimSpace(e.unit.Text())
	}
	if w.Kind == preset.KindText {
		w.Text = strings.TrimSpace(e.body.Text())
	}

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
	v.Shape = word("shape", e.shape.Selected, preset.GaugeArc)
	v.By = word("by", e.by.Selected, preset.ByLast)
	v.Only = ""
	if i := e.only.Selected; i > 0 {
		v.Only = word("only", i-1, "")
	}
	usual := (preset.Widget{Kind: w.Kind}).Drawn()
	v.Sort = ""
	if s := e.sorts[e.sort.Selected]; takes("sort") && s != usual.Sort {
		v.Sort = s
	}
	v.Top = 0
	if t := e.tops[e.top.Selected]; takes("top") && t != usual.Top {
		v.Top = t
	}
	v.Min, v.Max, v.Goal = nil, nil, nil
	if takes("min") {
		v.Min, v.Max = n.of(&e.scaleMin), n.of(&e.scaleMax)
	}
	if takes("goal") {
		v.Goal = n.of(&e.goal)
	}
	v.PeriodSec = 0
	if takes("periodSec") {
		v.PeriodSec = e.periods[min(e.period.Selected, len(e.periods)-1)]
	}
	v.Decimals = nil
	if takes("decimals") {
		v.Decimals = e.written()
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
	if takes("stats") && !slices.Equal(e.statsOn, *usual.Stats) {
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

	w.States = e.coloured()
	if preset.TakesThreshold(w.Kind) {
		w.Threshold = e.limits(&n)
	}
	w.Columns = nil
	for _, c := range e.columns {
		col := c.base
		col.Name, col.Unit = strings.TrimSpace(c.name.Text()), strings.TrimSpace(c.unit.Text())
		col.Bar, col.Decimals, col.States, col.Threshold = c.bar.Value, c.written(), c.coloured(), c.limits(&n)
		w.Columns = append(w.Columns, col)
	}
	return w, n.wrong
}

// takesUnit says whether a kind writes figures of its readings.
func takesUnit(kind string) bool {
	switch kind {
	case preset.KindValue, preset.KindRate, preset.KindChart, preset.KindGrid, preset.KindGauge, preset.KindRanking:
		return true
	}
	return false
}

// formFrame is the frame with the board the form is over: the page's, wherever the
// widget is on it now, or the last one it was on.
func (u *ui) formFrame(f frame) frame {
	e := u.dash.form
	if e == nil {
		return f
	}
	if !e.saving { // what it writes may be on the page before it is said to be
		if i := e.where(f.board); i >= 0 {
			e.of, e.index, e.lost = f.board, i, false
		} else {
			e.lost = true
		}
	}
	f.board = e.of
	return f
}

// where is where the widget is on a board, whatever its place in it is now, or -1 when
// it is not there as it was.
func (e *widgetForm) where(b board) int {
	if b.key != e.board {
		return -1
	}
	same := func(w preset.Widget) bool {
		w.Layout = e.base.Layout
		return reflect.DeepEqual(w, e.base)
	}
	ws := b.widgets()
	if e.index < len(ws) && same(ws[e.index]) {
		return e.index
	}
	return slices.IndexFunc(ws, same)
}

// widgetFormUpdate reads the dialog.
func (u *ui) widgetFormUpdate(gtx C, f frame) {
	e := u.dash.form
	if e == nil {
		return
	}
	if e.dlg.Dismissed(gtx) || e.cancel.Clicked(gtx) {
		u.dash.form = nil
		return
	}
	e.size.Update(gtx)
	e.style.Update(gtx)
	e.shape.Update(gtx)
	e.column.Update(gtx)
	e.period.Update(gtx, len(e.periods))
	e.sort.Update(gtx, len(e.sorts))
	e.top.Update(gtx, len(e.tops))
	e.by.Update(gtx, len(byWords))
	e.only.Update(gtx, len(onlyNames))
	e.valueForm.update(gtx)
	for _, c := range e.columns {
		c.update(gtx)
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
		for i := range plain.Columns {
			c := &plain.Columns[i]
			c.Decimals, c.States, c.Bar = nil, nil, false
		}
		e.show(plain)
	}
	if again := e.again; (e.save.Clicked(gtx) || again) && !e.saving && !e.lost {
		e.again = false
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
	all := make([][]preset.Widget, len(f.board.sessions))
	for k, s := range f.board.sessions {
		all[k] = slices.Clone(s.Preset.Widgets)
		set, own := w, all[k][e.index]
		set.OIDs, set.OIDLabels, set.Calcs, set.Rows, set.Discover, set.From = own.OIDs, own.OIDLabels, own.Calcs, own.Rows, own.Discover, own.From
		set.Map, set.Layout, set.Part, set.Absent = own.Map, own.Layout, own.Part, own.Absent
		all[k][e.index] = set
	}
	for _, p := range preset.CheckDrawing(all[0]) {
		e.problems = append(e.problems, u.tr.T(p.Message, presetArgs(p.Args)...))
	}
	if len(e.problems) > 0 {
		return
	}
	if d := u.dash.draft; d != nil {
		// Written with the rest, when the dashboard is.
		s := d.step().clone()
		s.widgets = all
		d.take(s)
		u.dash.form = nil
		return
	}
	var changes []boardChange
	for k, s := range f.board.sessions {
		if all[k][e.index].Absent {
			continue
		}
		was := boardWas(s)
		to := was
		to.Widgets = present(all[k])
		changes = append(changes, boardChange{s.ID, to, was})
	}
	e.saving = true
	u.writeBoards(changes, func(err error) {
		e.saving = false
		if errors.Is(err, engine.ErrOvertaken) && e.tries < 3 {
			// What somebody has just saved is in the next frame, and this goes with it
			// unless it is this very widget.
			e.tries++
			e.again = true
			return
		}
		if err != nil {
			e.problems = []string{u.reason(err)}
			return
		}
		if u.dash.form == e {
			u.dash.form = nil
		}
	})
}

// widgetFormDrawing is the widget as the form has it, over the readings of the
// one it is about.
func (u *ui) widgetFormDrawing(f frame) (drawing, bool) {
	e := u.dash.form
	if e == nil {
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
	d.past = func(id string) *past { return u.dash.past[pastKey{id, d.period, d.asks()}] }
	return d, true
}

// The words of the options, written out for keys_test.
var (
	sizeNames  = []string{"native.dash.sizeSmall", "native.dash.sizeNormal", "native.dash.sizeLarge"}
	styleNames = []string{"native.dash.styleArea", "native.dash.styleLine", "native.dash.styleBars"}
	sortNames  = map[string]string{"": "native.dash.sortDevice", preset.SortName: "native.dash.sortName", preset.SortWorst: "native.dash.sortWorst",
		preset.SortHighest: "native.dash.sortHighest", preset.SortLowest: "native.dash.sortLowest"}
	shapeNames = []string{"native.dash.shapeArc", "native.dash.shapeBar"}
	byWords    = []string{"native.dash.byLast", "native.dash.byAvg", "native.dash.byMax", "native.dash.byP95"}
	onlyNames  = []string{"native.dash.onlyAll", "native.dash.onlyTraps", "native.dash.onlyIncidents"}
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
				layout.Flexed(1, func(gtx C) D {
					if !e.lost {
						return D{Size: gtx.Constraints.Min}
					}
					said := u.overtakenSaid(overtakenBy(f.board.sessions, f.sessions)) + " " + tr.T("native.dash.openAgain")
					return layout.Inset{Left: 12, Right: 12}.Layout(gtx, th.Label(12, th.C.Warn, said).Wrapped(3).Layout)
				}),
				layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&e.save, kit.Primary, tr.T("common.save")).Off(e.saving || e.lost).Layout),
			)
		})
}

// widgetTrial is the card as it would be, at the height it asks for up to
// what leaves room for the fields.
func (u *ui) widgetTrial(gtx C, d drawing) D {
	w := gtx.Constraints.Max.X
	h := min(max(u.natural(gtx, d, w), gtx.Dp(minRowH)), gtx.Constraints.Max.Y*45/100)
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	u.card(gtx, d, nil)
	return D{Size: image.Pt(w, h)}
}

// widgetFields are the options the widget's kind has a use for.
func (u *ui) widgetFields(gtx C, f frame, d drawing) D {
	e := u.dash.form
	th, tr := u.th, u.tr
	kind := e.base.Kind
	takes := func(option string) bool { return preset.ViewTakes(kind, option) }

	fields := []layout.Widget{u.fld(tr.T("preset.widgetTitle"), th.Field(&e.title, "").Layout, "")}
	if takesUnit(kind) {
		fields = append(fields, u.fld(tr.T("native.dash.unit"), th.Field(&e.unit, "").Layout, ""))
	}
	if takes("size") {
		fields = append(fields, u.fld(tr.T("native.dash.size"), th.Segmented(&e.size, u.said(sizeNames)...).Layout, ""))
	}
	if takes("style") {
		fields = append(fields, u.fld(tr.T("native.dash.style"), th.Segmented(&e.style, u.said(styleNames)...).Layout, ""))
	}
	if takes("shape") {
		fields = append(fields, u.fld(tr.T("native.dash.style"), th.Segmented(&e.shape, u.said(shapeNames)...).Layout, ""),
			u.optionNumber(tr.T("native.dash.scaleMin"), &e.scaleMin), u.optionNumber(tr.T("native.dash.scaleMax"), &e.scaleMax))
	}
	if takes("only") {
		fields = append(fields, u.fld(tr.T("native.dash.only"), th.Select(&e.only, u.said(onlyNames)...).Layout, ""))
	}
	if takes("by") {
		fields = append(fields, u.fld(tr.T("native.dash.by"), th.Select(&e.by, u.said(byWords)...).Layout, ""))
	}
	if takes("top") {
		choices := make([]string, len(e.tops))
		for i, n := range e.tops {
			if choices[i] = strconv.Itoa(n); n == 0 {
				choices[i] = tr.T("native.dash.topAll")
			}
		}
		fields = append(fields, u.fld(tr.T("native.dash.top"), th.Select(&e.top, choices...).Layout, ""))
	}
	if takes("goal") {
		fields = append(fields, u.optionNumber(tr.T("native.dash.goal"), &e.goal))
	}
	if takes("periodSec") {
		choices := []string{tr.T("native.dash.auto")}
		for _, s := range e.periods[1:] {
			choices = append(choices, u.periodText(time.Duration(s)*time.Second))
		}
		fields = append(fields, u.fld(tr.T("native.dash.period"), th.Select(&e.period, choices...).Layout, ""))
	}
	if takes("decimals") {
		fields = append(fields, u.decimalsField(&e.valueForm))
	}
	if takes("sort") {
		choices := make([]string, len(e.sorts))
		for i, s := range e.sorts {
			choices[i] = tr.T(sortNames[s])
		}
		fields = append(fields, u.fld(tr.T("native.dash.sort"), th.Select(&e.sort, choices...).Layout, ""))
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
	if kind == preset.KindText {
		rows = append(rows, u.fld(tr.T("native.dash.text"), th.Field(&e.body, "").Rows(6).Layout, tr.T("native.dash.textHint")))
	}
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
		rows = append(rows, u.stateRows(&e.valueForm, preset.TakesThreshold(kind))...)
	}
	if preset.TakesThreshold(kind) {
		rows = append(rows, u.limitRows(&e.valueForm, d.readings)...)
	}
	if n := len(e.columns); n > 0 {
		names := make([]string, n)
		for i, c := range e.columns {
			names[i] = cmpOr(strings.TrimSpace(c.name.Text()), "—")
		}
		at := min(e.column.Selected, n-1)
		c := e.columns[at]
		var its []reading
		for i := at; i < len(d.readings); i += n {
			its = append(its, d.readings[i])
		}
		rows = append(rows, u.grpHead(tr.T("native.dash.columns")), th.Segmented(&e.column, names...).Layout)
		fields := []layout.Widget{u.fld(tr.T("common.name"), th.Field(&c.name, "").Layout, "")}
		if len(c.states) == 0 {
			fields = append(fields, u.fld(tr.T("native.dash.unit"), th.Field(&c.unit, "").Layout, ""), u.decimalsField(&c.valueForm))
		}
		rows = append(rows, func(gtx C) D { return u.formGrid(gtx, fields...) })
		if len(c.states) == 0 {
			rows = append(rows, th.Checkbox(&c.bar, tr.T("native.dash.bar")).Layout)
		} else {
			rows = append(rows, u.stateRows(&c.valueForm, true)...)
		}
		rows = append(rows, u.limitRows(&c.valueForm, its)...)
	}
	kept := tr.T("native.dash.kept")
	if n := len(f.board.having(e.index)); n > 1 {
		kept = tr.T("native.dash.keptAll", "count", n)
	}
	return u.rows(gtx, 14, append(rows, u.sub(kept))...)
}

func (u *ui) optionNumber(label string, ed *widget.Editor) layout.Widget {
	return u.fld(label, func(gtx C) D {
		bad := strings.TrimSpace(ed.Text()) != "" && bandNumber(ed.Text()) == nil
		return u.th.Field(ed, "").Wrong(bad).Layout(gtx)
	}, "")
}

func (u *ui) decimalsField(e *valueForm) layout.Widget {
	choices := []string{u.tr.T("native.dash.auto")}
	for n := 0; n <= preset.MaxDecimals; n++ {
		choices = append(choices, strconv.Itoa(n))
	}
	return u.fld(u.tr.T("native.dash.decimals"), u.th.Select(&e.decimals, choices...).Layout, "")
}

// stateRows are the states, the colour of each and, where there is a limit, whether it is
// one to be told of.
func (u *ui) stateRows(e *valueForm, limited bool) []layout.Widget {
	th := u.th
	cells := make([]layout.Widget, len(e.states))
	for i, s := range e.states {
		cells[i] = func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, th.C.Text, strings.TrimSpace(s.key+"  "+s.word)).Layout),
				layout.Rigid(func(gtx C) D {
					if !limited || s.word == "" {
						return D{}
					}
					return layout.Inset{Left: 8, Right: 8}.Layout(gtx, th.Checkbox(s.wrong, u.tr.T("native.dash.stateWrong")).Layout)
				}),
				layout.Rigid(th.Select(s.colour, u.said(colourings)...).Wide(130).Called(u.tr.T("native.dash.colours")).Layout),
			)
		}
	}
	return []layout.Widget{u.grpHead(u.tr.T("native.dash.states")), func(gtx C) D { return u.formGrid(gtx, cells...) }}
}

// limitRows are the limits, and what they mean for the readings they are of.
func (u *ui) limitRows(e *valueForm, of []reading) []layout.Widget {
	rows := []layout.Widget{u.grpHead(u.tr.T("native.dash.levels")), func(gtx C) D { return u.levelRows(gtx, e) }}
	if slices.ContainsFunc(of, func(r reading) bool { return isCounter(r.typ()) }) {
		rows = append(rows, u.sub(u.tr.T("native.dash.levelsCounter")))
	}
	return rows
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
	var rows []layout.Widget
	for i, r := range d.readings[:min(len(d.readings), len(e.colours))] {
		rows = append(rows, func(gtx C) D {
			items := []layout.FlexChild{layout.Flexed(1, u.th.Label(13, u.th.C.Text, u.nameOf(d, r)).Layout)}
			for c := 1; c <= preset.PaletteSize; c++ {
				on := e.colours[i] == c || e.colours[i] == 0 && c == i+1
				items = append(items, layout.Rigid(func(gtx C) D {
					swatch := clickOf(e.swatches, fmt.Sprint(i, "/", c))
					return u.th.Ticked(gtx, swatch, on, u.tr.T("native.heard.colour", "n", c), func(gtx C) D {
						return swatch.Layout(gtx, func(gtx C) D {
							side, in := gtx.Dp(24), gtx.Dp(4)
							box := image.Rect(in, in, side-in, side-in)
							kit.Fill(gtx, u.th.C.Series(c-1), box, gtx.Dp(3))
							if on {
								kit.Outline(gtx, u.th.C.Text, image.Rect(1, 1, side-1, side-1), gtx.Dp(5), gtx.Dp(2))
							}
							defer op.Offset(image.Point{}).Push(gtx.Ops).Pop()
							pointer.CursorPointer.Add(gtx.Ops)
							return D{Size: image.Pt(side, side)}
						})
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
func (u *ui) levelRows(gtx C, e *valueForm) D {
	th, tr := u.th, u.tr
	bound := u.optionNumber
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
	if bandNumber(e.min.Text()) != nil || bandNumber(e.max.Text()) != nil || len(e.wrong()) > 0 {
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
