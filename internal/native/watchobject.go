package native

import (
	"context"
	"image"
	"maps"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// One object, watched on the devices chosen: looked for by its name or by words, its rows
// ticked or all of them, how it is shown and what it is held to, and read there and then
// before anything is kept.

// watchObject is the form: the one a widget is chosen with, less what is a dashboard's.
type watchObject struct {
	*addForm
	every kit.Select

	rowsAll, rowsUp, rowsSome widget.Clickable
	max, min, mins            widget.Editor
	// wrong are the states that are, for what is a state, by value.
	wrong map[string]*widget.Bool
	// badly says that the limits written are none.
	badly bool
	keep  widget.Clickable
	busy  bool
	why   string
	kept  string

	try *objectTry
}

// objectEvery are the cadences offered for it.
var objectEvery = []int{10_000, 30_000, 60_000, 300_000, 900_000, 3_600_000}

func (u *ui) newWatchObject() *watchObject {
	f := &watchObject{addForm: newAddForm(), wrong: map[string]*widget.Bool{}}
	f.picked, f.some, f.every.Selected = true, true, 2
	for _, e := range []*widget.Editor{&f.max, &f.min, &f.mins} {
		e.SingleLine = true
	}
	f.mins.Filter = "0123456789"
	f.mins.SetText("5")
	return f
}

func (f *watchObject) close() {
	f.addForm.close()
	f.try.end()
}

func (f *watchObject) interval() int { return objectEvery[min(f.every.Selected, len(objectEvery)-1)] }

// states are the words of what is chosen when it is a state, by value.
func (f *watchObject) states() map[string]string {
	if len(f.objects) != 1 || f.objects[0].formula != "" {
		return nil
	}
	return stateWordsOf(f.objects[0].info)
}

// kindOf is what the object is kept as: a state, a figure, or one of each row.
func (f *watchObject) kindOf() string {
	switch {
	case len(f.objects) == 0:
		return ""
	case len(f.states()) > 0 && f.objects[0].everyRow():
		return preset.KindGrid
	case len(f.states()) > 0:
		return preset.KindStatus
	case f.objects[0].everyRow():
		return preset.KindRanking
	}
	return preset.KindValue
}

// limit is what the form holds it to, nil for nothing, and false for what is no limit.
func (f *watchObject) limit() (*preset.Threshold, bool) {
	number := func(e *widget.Editor) (*float64, bool) { return readFigure(e.Text()) }
	t := &preset.Threshold{}
	if mins, ok := number(&f.mins); ok && mins != nil {
		t.ForSeconds = int(min(*mins, 24*60) * 60)
	}
	if states := f.states(); len(states) > 0 {
		for value := range states {
			if b := f.wrong[value]; b != nil && b.Value {
				t.Is = append(t.Is, value)
			}
		}
		if len(t.Is) == 0 {
			return nil, true
		}
		slices.Sort(t.Is)
		return t, true
	}
	var okMax, okMin bool
	t.Max, okMax = number(&f.max)
	t.Min, okMin = number(&f.min)
	if !okMax || !okMin || t.Max != nil && t.Min != nil && *t.Min >= *t.Max {
		return nil, false
	}
	if t.Max == nil && t.Min == nil {
		return nil, true
	}
	return t, true
}

// watchObjectUpdate reads the form.
func (u *ui) watchObjectUpdate(gtx C, f *watchObject, devices []string) {
	if f.calc != nil && u.calcDialogUpdate(gtx, f.calc) {
		f.calc = nil
	}
	f.of = devices
	before := len(f.objects)
	u.searchObjects(gtx, f.addForm)
	if n := u.mib.sel; f.fromTree.Clicked(gtx) && n != nil {
		u.addNamed(f.addForm, n.Oid)
	}
	if f.compute.Clicked(gtx) {
		f.calc = newCalcDialog(nil, func(d calcDraft) { f.objects = nil; f.addCalc(d) })
		f.calc.everyRow = true
	}
	if len(f.objects) > before && before > 0 {
		f.objects = f.objects[len(f.objects)-1:] // the one before leaves its place
	}
	for i, o := range f.objects {
		o.way.Update(gtx, 3)
		if o.edit.Clicked(gtx) {
			f.calc = newCalcDialog(&o.draft, func(d calcDraft) { o.draft, o.formula, o.name, o.unit = d, d.Formula, d.Name, d.Unit })
			f.calc.everyRow = true
		}
		if o.remove.Clicked(gtx) {
			f.objects = slices.Delete(slices.Clone(f.objects), i, i+1)
			break
		}
	}
	if f.rows.Update(gtx) {
		f.rowsSet = true
	}
	f.naming.Update(gtx, len(f.names))
	f.every.Update(gtx, len(objectEvery))
	submitted(gtx, &f.title, &f.filter, &f.max, &f.min, &f.mins)
	if f.again.Clicked(gtx) {
		f.readOf = nil
	}
	f.kind = f.kindOf()
	band, ok := f.limit()
	f.band, f.badly = band, !ok
	u.makeWidget(gtx, f.addForm, f.interval())
	u.tryObject(f)
	if f.keep.Clicked(gtx) && len(f.made) > 0 {
		u.keepObject(f)
	}
}

// board is what is watched of device k: one thing, under its name.
func (f *watchObject) board(u *ui, k int) engine.Board {
	w := f.made[k].widget
	w.Title = cmpOr(strings.TrimSpace(f.title.Text()), f.titled)
	w.Layout = nil
	return engine.Board{Name: u.tr.T("native.watch.card.hand"), IntervalMs: f.interval(), Widgets: []preset.Widget{w}, Calcs: f.made[k].calcs}
}

// watchIt has the devices watched for it.
func (u *ui) watchIt(a *watchAdd) {
	f := a.form
	boards := map[string]engine.Board{}
	for k, target := range f.madeOf {
		boards[target] = f.board(u, k)
	}
	f.busy, f.why = true, ""
	src := u.app
	go func() {
		var first error
		done := 0
		for _, target := range slices.Sorted(maps.Keys(boards)) {
			if _, err := src.WatchMore(target, boards[target]); err == nil {
				done++
			} else if first == nil {
				first = err
			}
		}
		u.m.post(func() {
			f.busy = false
			if done > 0 {
				u.m.reloadSoon(false)
			}
			if first != nil {
				f.why = u.reason(first)
				return
			}
			if u.watching.adding == a {
				u.closeWatch()
			}
			u.m.tell(message{key: "native.watch.new.done", args: []any{"count", done}}, kit.StateGood)
		})
	}()
}

// keepObject makes a model of it, for the devices to come.
func (u *ui) keepObject(f *watchObject) {
	b := f.board(u, 0)
	b.Name = b.Widgets[0].Title
	src := u.app
	go func() {
		file, err := src.AddPreset(b.Preset(true))
		u.m.post(func() {
			if err != nil {
				f.why = u.reason(err)
				return
			}
			f.why, f.kept = "", file
		})
	}()
}

// objectTry reads what is chosen again and again for a moment, on the first device: a
// figure that is counted by the second is only seen so. Of many rows it goes on with the
// highest, since a port nothing is plugged into has nothing to show.
type objectTry struct {
	of     string
	target string
	shown  string // the row that is
	points []sample
	stop   context.CancelFunc
}

const (
	tryEvery = 2 * time.Second
	tryTimes = 15
	trySpan  = tryEvery * tryTimes
	// tryRows is how many rows it looks for the highest in.
	tryRows = 60
)

func (t *objectTry) end() {
	if t != nil {
		t.stop()
	}
}

// triedValue is one that is read: an object, or a formula and what it reads.
type triedValue struct {
	name    string
	formula *calc.Formula // nil for an object itself
	oids    []string
	counts  bool // shown by the second
	state   bool
}

// now is what it is worth from what was read, nil for nothing yet.
func (v triedValue) now(of map[string]calc.Reading) *float64 {
	if v.oids == nil {
		return nil
	}
	if v.formula == nil {
		r := of[v.oids[0]]
		if v.counts {
			return r.Rate
		}
		return r.Value
	}
	got, ok, err := v.formula.Eval(func(oid string) (calc.Reading, bool) { r, ok := of[oid]; return r, ok })
	if !ok || err != nil {
		return nil
	}
	return &got
}

func (u *ui) tryObject(f *watchObject) {
	if len(f.made) == 0 {
		if f.try != nil && (len(f.objects) == 0 || len(f.of) == 0) {
			f.try.end()
			f.try = nil
		}
		return
	}
	w := f.made[0].widget
	var values []triedValue
	of := f.madeOf[0]
	for _, reading := range preset.ReadBy(w) {
		if len(values) == tryRows {
			break
		}
		v := triedValue{name: w.OIDLabels[reading], oids: []string{reading}, counts: f.objects[0].counter(), state: len(w.Labels) > 0}
		for _, c := range f.made[0].calcs {
			if c.Key != reading {
				continue
			}
			if parsed, err := calc.Parse(c.Formula); err == nil {
				v.formula, v.oids = parsed, parsed.OIDs()
			}
		}
		of += " " + reading
		values = append(values, v)
	}
	if len(values) == 0 || f.try != nil && f.try.of == of {
		return
	}
	f.try.end()
	ctx, stop := context.WithCancel(context.Background())
	t := &objectTry{of: of, target: f.madeOf[0], stop: stop}
	f.try = t
	src := u.app
	go tryValues(ctx, values, func(oids []string) (map[string]app.WidgetValue, error) {
		got, err := src.ReadWidget(ctx, t.target, preset.Widget{Kind: preset.KindChart, OIDs: oids})
		return got.Values, err
	}, func(name string, at time.Time, v *float64) {
		u.m.post(func() { t.shown, t.points = name, append(t.points, sample{at: at, v: v}) })
	})
}

// tryValues reads values until it is over, and says each reading of the one it goes on with.
func tryValues(ctx context.Context, values []triedValue, read func([]string) (map[string]app.WidgetValue, error), say func(string, time.Time, *float64)) {
	type last struct {
		at time.Time
		v  float64
	}
	before := map[string]last{}
	for i := range tryTimes {
		if i > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(tryEvery):
			}
		}
		var oids []string
		for _, v := range values {
			oids = append(oids, v.oids...)
		}
		slices.Sort(oids)
		got, err := read(slices.Compact(oids))
		if ctx.Err() != nil {
			return
		}
		at := time.Now()
		if err != nil {
			continue
		}
		of := map[string]calc.Reading{}
		for _, oid := range oids {
			v, ok := got[strings.TrimPrefix(oid, ".")]
			if !ok || v.Number == nil {
				continue
			}
			r := calc.Reading{Value: v.Number}
			if was, ok := before[oid]; ok && of[oid].Value == nil {
				delta, right := monitor.CorrectedDelta(was.v, *v.Number, v.Type)
				if seconds, ok := monitor.ElapsedSeconds(was.at, at); ok && right {
					rate := delta / seconds
					r.Delta, r.Rate = &delta, &rate
				}
			}
			if of[oid].Value == nil {
				before[oid], of[oid] = last{at, *v.Number}, r
			}
		}
		best := -1
		var most *float64
		for i, v := range values {
			if now := v.now(of); now != nil && (most == nil || !v.state && *now > *most) {
				best, most = i, now
			}
		}
		if best >= 0 {
			values = values[best : best+1]
			say(values[0].name, at, most)
		}
	}
}

// objectRows is which rows are watched: every one, those in service, or some.
func (u *ui) objectRows(gtx C, f *watchObject) D {
	th, tr := u.th, u.tr
	all := f.rowsOf(0, f.template(u))
	count := func(on bool) any {
		if !on || len(f.reads) == 0 || !f.reads[0].done {
			return ""
		}
		return len(all)
	}
	every, up := f.rows.Selected == 0 && !f.upOnly.Value, f.rows.Selected == 0 && f.upOnly.Value
	if f.rowsAll.Clicked(gtx) {
		f.rows.Selected, f.rowsSet, f.upOnly.Value = 0, false, false
	}
	if f.rowsUp.Clicked(gtx) {
		f.rows.Selected, f.rowsSet, f.upOnly.Value = 0, false, true
	}
	if f.rowsSome.Clicked(gtx) {
		f.rows.Selected, f.rowsSet, f.upOnly.Value = 1, true, false
	}
	chips := []func(C) D{th.Chip(&f.rowsAll, tr.T("native.watch.object.rowsAll", "count", count(every))).On(every).Layout}
	if f.ports() {
		chips = append(chips, th.Chip(&f.rowsUp, tr.T("native.watch.object.rowsUp", "count", count(up))).On(up).Layout)
	}
	chips = append(chips, th.Chip(&f.rowsSome, tr.T("native.watch.object.rowsChosen")).On(f.rows.Selected == 1).Layout)
	said := tr.T("native.watch.object.rowsOn", "count", len(all), "device", u.deviceName(f.of[0]))
	switch {
	case len(f.reads) > 0 && !f.reads[0].done:
		said = tr.T("common.loading")
	case len(all) > f.fits && f.fits > 0:
		said = tr.T("native.dash.rowsCut", "count", len(all), "max", f.fits)
	case len(f.of) > 1:
		said += ". " + tr.T("native.watch.object.rowsEach")
	}
	parts := []layout.Widget{
		u.grpHead(tr.T("native.dash.rows")),
		func(gtx C) D { return kit.Flow(gtx, 6, chips...) },
		u.sub(said),
	}
	if f.rows.Selected == 1 && len(all) > 0 {
		parts = append(parts, func(gtx C) D { return u.pickRows(gtx, f.addForm, all, true) })
	}
	return u.rows(gtx, 8, parts...)
}

// watchObjectView draws the form.
func (u *ui) watchObjectView(gtx C, f *watchObject) D {
	left := func(gtx C) D { return u.objectChosen(gtx, f) }
	right := func(gtx C) D { return u.objectKept(gtx, f) }
	if gtx.Constraints.Max.X < gtx.Dp(700) {
		return u.rows(gtx, 14, left, right)
	}
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(0.54, left),
		layout.Rigid(layout.Spacer{Width: 20}.Layout),
		layout.Flexed(0.46, right))
}

// objectChosen is the object, found and chosen, and its rows.
func (u *ui) objectChosen(gtx C, f *watchObject) D {
	th, tr := u.th, u.tr
	rows := []layout.Widget{u.grpHead(tr.T("native.watch.object.title")),
		th.Field(&f.search, tr.T("native.watch.object.search")).WithIcon("search").Layout}
	for _, o := range f.found {
		rows = append(rows, func(gtx C) D { return u.foundRow(gtx, clickOf(f.finds, o.Oid+"/"+o.Instance), o) })
	}
	if f.foundFor != "" && len(f.found) == 0 {
		rows = append(rows, u.sub(tr.T("common.noResults")))
	}
	if len(f.objects) == 0 {
		rows = append(rows, func(gtx C) D {
			var offers []func(C) D
			if n := u.mib.sel; n != nil && (canGet(n.MibType) || canWalkAsTable(n.MibType)) {
				offers = append(offers, th.Button(&f.fromTree, kit.Secondary, tr.T("native.dash.fromTree", "name", n.Name)).WithIcon("plus").Smaller().Layout)
			}
			offers = append(offers, th.Button(&f.compute, kit.Secondary, tr.T("native.calc.add")).WithIcon("zap").Smaller().Layout)
			return kit.Flow(gtx, 8, offers...)
		})
	}
	for _, o := range f.objects {
		rows = append(rows, func(gtx C) D { return u.objectRow(gtx, f.addForm, o) })
	}
	if len(f.columns()) > 0 {
		if len(f.of) > 0 {
			rows = append(rows, func(gtx C) D { return u.objectRows(gtx, f) })
		}
	}
	return u.rows(gtx, 8, rows...)
}

// objectKept is how it is watched: its name, how often, its limit, and how it reads now.
func (u *ui) objectKept(gtx C, f *watchObject) D {
	th, tr := u.th, u.tr
	c := th.C
	if len(f.objects) == 0 {
		return u.sub(tr.T("native.watch.object.none"))(gtx)
	}
	cadences := make([]string, len(objectEvery))
	for i, ms := range objectEvery {
		cadences[i] = tr.T("native.watch.new.every", "time", cadence(ms))
	}
	rows := []layout.Widget{side(
		u.fld(tr.T("native.watch.object.name"), th.Field(&f.title, "").Layout, ""),
		u.fld(tr.T("native.watch.new.read"), th.Select(&f.every, cadences...).Layout, ""))}
	mins := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Field(&f.mins, "").Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Label(13, c.TextLight, "min").Layout))
	}
	if states := f.states(); len(states) > 0 {
		values := slices.SortedFunc(maps.Keys(states), kit.NaturalCompare)
		rows = append(rows, u.fld(tr.T("native.watch.limit.whenTitle"), func(gtx C) D {
			var chips []func(C) D
			for _, v := range values {
				b := f.wrong[v]
				if b == nil {
					b = &widget.Bool{}
					f.wrong[v] = b
				}
				chips = append(chips, th.Checkbox(b, states[v]).Layout)
			}
			return kit.Flow(gtx, 12, chips...)
		}, ""), u.fld(tr.T("native.watch.limit.during"), func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(110))
			return mins(gtx)
		}, ""))
	} else {
		unit := ""
		if len(f.made) > 0 {
			unit = f.made[0].widget.Unit
		}
		hint := ""
		if strings.HasSuffix(unit, "/s") {
			hint = "50M" // thousands of thousands are written so
		}
		bound := func(e *widget.Editor) layout.Widget {
			return func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Field(e, hint).Layout),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Label(13, c.TextLight, unit).Layout))
			}
		}
		rows = append(rows, side(u.fld(tr.T("native.watch.limit.max"), bound(&f.max), ""), u.fld(tr.T("native.watch.limit.min"), bound(&f.min), ""),
			u.fld(tr.T("native.watch.limit.during"), mins, "")))
		if f.badly {
			rows = append(rows, th.Label(12, c.Bad, tr.T("native.watch.limit.wrong")).Wrapped(2).Layout)
		}
	}
	rows = append(rows, func(gtx C) D { return u.objectTryView(gtx, f) })
	if n := len(f.left); n > 0 && len(f.made) > 0 {
		names := []string{}
		for _, t := range slices.Sorted(maps.Keys(f.left))[:min(n, 3)] {
			names = append(names, u.deviceName(t))
		}
		rows = append(rows, u.sub(tr.T("native.watch.object.left", "count", n, "names", strings.Join(names, ", "), "why", f.left[slices.Sorted(maps.Keys(f.left))[0]])))
	}
	return u.rows(gtx, 12, rows...)
}

// objectTryView is what it reads now, on the first device.
func (u *ui) objectTryView(gtx C, f *watchObject) D {
	th, tr := u.th, u.tr
	c := th.C
	return th.Card(gtx, 12, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		t := f.try
		switch {
		case len(f.of) == 0:
			return th.Label(13, c.Muted, tr.T("native.watch.object.chooseDevices")).Wrapped(3).Layout(gtx)
		case len(f.made) == 0 && f.problem != "":
			return u.rows(gtx, 8, th.Label(13, c.Bad, f.problem).Wrapped(5).Layout, func(gtx C) D {
				return layout.Flex{}.Layout(gtx, layout.Rigid(th.Button(&f.again, kit.Secondary, tr.T("native.dash.readAgain")).WithIcon("refresh-cw").Smaller().Layout))
			})
		case t == nil || len(f.made) == 0:
			return th.Label(13, c.Muted, tr.T("common.loading")).Layout(gtx)
		}
		w, o := f.made[0].widget, f.objects[0]
		name := u.deviceName(t.target)
		if t.shown != "" && o.everyRow() {
			name += " · " + u.anon.shownText(t.shown)
		}
		value, ink := "—", c.Text
		if n := len(t.points); n > 0 {
			last := t.points[n-1]
			if len(w.Labels) > 0 {
				word, kind := stateOf(&point{at: last.at, value: last.v}, w)
				value, ink = word, c.Kind(kind)
			} else if len(f.made[0].calcs) > 0 {
				value = inUnit(w.Unit)(*last.v)
			} else {
				value = formatter(countedBy{o.info.Name, o.info.Writing.Measure()}, o.info.Syntax, w.Unit, o.counter(), nil)(*last.v)
			}
		}
		rows := []layout.Widget{th.Label(12, c.Muted, name).Layout, th.Label(22, ink, value).Bold().Layout}
		if len(w.Labels) == 0 {
			rows = append(rows, func(gtx C) D {
				size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(54))
				var l watch.Limits
				if f.band != nil {
					l.Min, l.Max = f.band.Min, f.band.Max
				}
				return u.drawCurve(gtx, size, t.points, l, trySpan, curveColour(c, watch.Normal), f.band != nil)
			})
		}
		return u.rows(gtx, 6, append(rows, u.sub(tr.T("native.watch.object.trying", "seconds", int(trySpan.Seconds()))))...)
	})
}

func (u *ui) watchObjectFoot(gtx C, a *watchAdd) D {
	th, tr := u.th, u.tr
	f := a.form
	if f == nil {
		return u.saidFoot(gtx, "", &a.cancel, th.Button(&a.ok, kit.Primary, tr.T("native.watch.start")).Off(true))
	}
	ready := len(f.made) > 0 && !f.badly && !f.busy
	if a.ok.Clicked(gtx) && ready {
		if a.into != nil {
			u.addToModel(a)
		} else {
			u.watchIt(a)
		}
	}
	said, values := "", 0
	for _, m := range f.made {
		values += len(preset.ReadBy(m.widget))
	}
	switch {
	case f.why != "":
		said = f.why
	case f.kept != "":
		said = tr.T("native.watch.object.keptAs", "file", f.kept)
	case values > 0:
		said = tr.T("native.watch.counted", "devices", len(f.made), "values", counted(values, tr.Locale()))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if !ready || a.into != nil {
				return D{}
			}
			return layout.Inset{Right: 12}.Layout(gtx, th.Button(&f.keep, kit.Tertiary, tr.T("native.watch.object.keep")).WithIcon("file-plus").Smaller().Layout)
		}),
		layout.Flexed(1, func(gtx C) D {
			if a.into != nil {
				return u.saidFoot(gtx, f.why, &a.cancel, th.Button(&a.ok, kit.Primary, tr.T("native.models.addIt")).WithIcon("check").Off(!ready))
			}
			return u.saidFoot(gtx, said, &a.cancel, th.Button(&a.ok, kit.Primary, tr.T("native.watch.new.go", "count", len(f.madeOf))).WithIcon("play").Off(!ready))
		}))
}

// watchObjectOf opens the dialog on one object, for the devices to be chosen.
func (u *ui) watchObjectOf(oid string) {
	a := u.openWatch()
	a.object, a.form = true, u.newWatchObject()
	u.addNamed(a.form.addForm, oid)
}

// addValueTo opens it on a value for a model: one that is there, or a new one when file is
// empty.
func (u *ui) addValueTo(file, name string) {
	a := u.openWatch()
	a.object, a.form, a.into = true, u.newWatchObject(), &modelInto{file: file, name: name}
	for _, d := range u.watching.book.devices { // one that has what the model is about
		if len(a.of.chosen) == 0 && slices.ContainsFunc(d.sessions, func(s *storage.Session) bool { return file != "" && s.Follows() && s.Preset.File == file }) {
			a.of.chosen = append(a.of.chosen, u.oneDevice(d.address))
		}
	}
}

// addToModel writes what the form made into the model, as it is for any device.
func (u *ui) addToModel(a *watchAdd) {
	f, into := a.form, *a.into
	b := f.board(u, 0)
	b.Name = into.name
	made := b.Preset(true)
	f.busy, f.why = true, ""
	src := u.app
	go func() {
		var was, is preset.Preset
		file, err := into.file, error(nil)
		if file == "" {
			file, err = src.AddPreset(made)
		} else {
			var m app.ModelFile
			if m, err = src.ReadModel(file); err == nil {
				was, is = m.Preset, m.Preset
				is.Widgets = append(slices.Clone(is.Widgets), made.Widgets...)
				_, err = src.ChangeModel(file, m.Read, is)
			}
		}
		u.m.post(func() {
			if f.busy = false; err != nil {
				f.why = u.presetProblem(err)
				return
			}
			if u.watching.adding == a {
				u.closeWatch()
			}
			u.openModels(file)
			if into.file != "" {
				p := u.watching.library
				p.undo[file] = append(p.undo[file], was)
			}
			u.readModels()
		})
	}()
}
