package native

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// A widget added to the dashboard being arranged, or given other readings: the
// objects are looked for in the MIBs or taken from the tree, the device is
// asked for their rows and their values as they are chosen, and the widget is
// shown as it would be before it is added.

// addForm is the dialog.
type addForm struct {
	dlg  kit.Dialog
	list widget.List
	// at is the widget it changes, base as it was, or -1 for a new one.
	at   int
	base preset.Widget
	// kind is what it is drawn as: what suits its objects, until a person
	// says otherwise.
	kind   string
	picked bool
	kinds  map[string]*widget.Clickable

	// of are the devices the widget is of, by address, and another what adds
	// one. choice says there is one: the devices of one preset are the same
	// page for each.
	of      []string
	choice  bool
	devices map[string]*widget.Clickable
	another kit.Select
	targets []string // every one there is
	brought []string // those another gave, ticked or not

	objects []*addObject
	search  widget.Editor
	sought  string
	found   []mib.ObjectInfo
	// foundFor is what found answers, and first what Return was pressed on
	// before its answer came.
	foundFor, first   string
	finds             map[string]*widget.Clickable
	fromTree, compute widget.Clickable
	calc              *calcDialog

	title  widget.Editor
	titled string // the title worked out of the objects, while it is
	body   widget.Editor

	// names are the columns the rows can be called by, the last being none.
	names    []nameColumn
	naming   kit.Select
	namesFor string
	// rows says every row or those ticked.
	rows    kit.Choice
	rowsSet bool
	ticks   map[string]*widget.Bool
	filter  widget.Editor
	rowList widget.List

	// reads is what each device answered, for what readFor names.
	reads   []deviceRead
	readOf  []string // the devices, by address
	readFor string
	stop    context.CancelFunc
	again   widget.Clickable

	// made is what the form comes to, for each device, worked out when madeFor
	// no longer says it; problem is why it is nothing.
	made    []boundWidget
	madeFor string
	problem string
	fits    int
	// some says that a device without what is asked for is left out, and is in left with
	// the reason: madeOf are then those the made ones are of.
	some   bool
	madeOf []string
	left   map[string]string
	// band is what it is held to, and upOnly leaves out the ports that are down.
	band   *preset.Threshold
	upOnly widget.Bool

	card        *dashCard
	ok, giveUp  widget.Clickable
	readsNumber int
}

type nameColumn struct{ oid, name string }

type deviceRead struct {
	app.WidgetRead
	done bool
	err  string
}

// boundWidget is a widget as one device has it, and what it computes.
type boundWidget struct {
	widget preset.Widget
	calcs  []calc.Value
}

// addObject is one thing the widget shows: an object of the device, at one row
// or at each, or a value computed from several.
type addObject struct {
	info mib.ObjectInfo
	// oid is what is read, with calc.Instance where the row goes; formula takes
	// its place for a computed value.
	oid, formula string
	draft        calcDraft
	name, unit   string
	// way is how a counter is shown.
	way kit.Select
	// column is what it was as a table's column, whose look is kept.
	column preset.Column

	edit, remove widget.Clickable
}

// The ways a counter is shown.
const (
	wayRate = iota
	wayBits
	wayRaw
)

func (o *addObject) counter() bool { return strings.HasPrefix(o.info.WireType, "Counter") }

func (o *addObject) everyRow() bool { return strings.Contains(o.oid+o.formula, calc.Instance) }

// written is the formula an object is shown by, "" for its reading itself.
func (o *addObject) written() (formula, unit string) {
	switch {
	case o.formula != "":
		return o.formula, o.unit
	case !o.counter() || o.way.Selected == wayRaw:
		return "", ""
	case o.way.Selected == wayBits:
		return "rate(" + o.oid + ") * 8", "bit/s"
	}
	return "rate(" + o.oid + ")", "/s"
}

// takesCalcs says whether a kind shows a computed value: the others are of
// readings themselves, a rate of its counter.
func takesCalcs(kind string) bool { return preset.TakesCalcs(kind) || kind == preset.KindTable }

// kindNames are what the kinds are called.
var kindNames = map[string]string{
	preset.KindValue: "preset.widget.value", preset.KindRate: "preset.widget.rate", preset.KindChart: "preset.widget.chart",
	preset.KindStatus: "preset.widget.status", preset.KindGrid: "preset.widget.grid", preset.KindMap: "preset.widget.map",
	preset.KindGauge: "preset.widget.gauge", preset.KindRanking: "preset.widget.ranking", preset.KindTable: "preset.widget.table",
	preset.KindTimeline: "preset.widget.timeline", preset.KindAvailability: "preset.widget.availability",
	preset.KindEvents: "preset.widget.events", preset.KindText: "preset.widget.text",
}

func (u *ui) kindName(kind string) string {
	if k := kindNames[kind]; k != "" {
		return u.tr.T(k)
	}
	return kind
}

// kindIcons and kindWidths are how a kind is offered, and how many columns a
// new one takes.
var kindIcons = map[string]string{
	preset.KindValue: "tag", preset.KindRate: "zap", preset.KindChart: "activity", preset.KindStatus: "circle-dot", preset.KindGrid: "layers",
	preset.KindGauge: "timer", preset.KindRanking: "trending-down", preset.KindTable: "table", preset.KindTimeline: "history",
	preset.KindAvailability: "check-square", preset.KindEvents: "bell", preset.KindText: "message-square",
}

func widthOf(w preset.Widget) int {
	switch w.Kind {
	case preset.KindValue, preset.KindRate, preset.KindStatus:
		return 3
	case preset.KindGauge:
		if len(w.OIDs) <= 1 {
			return 3
		}
	case preset.KindGrid:
		if len(w.OIDs) > 24 {
			return preset.LayoutColumns
		}
	case preset.KindTable, preset.KindTimeline, preset.KindText:
		return preset.LayoutColumns
	}
	return 6
}

func newAddForm() *addForm {
	a := &addForm{at: -1, kinds: map[string]*widget.Clickable{}, finds: map[string]*widget.Clickable{}, devices: map[string]*widget.Clickable{}, ticks: map[string]*widget.Bool{},
		card: &dashCard{scope: scope{follow: true}, zoom: map[string]*past{}}}
	a.list.Axis, a.rowList.Axis = layout.Vertical, layout.Vertical
	for _, ed := range []*widget.Editor{&a.search, &a.title, &a.filter} {
		single(ed, "")
	}
	a.search.Submit = true
	return a
}

// close stops what the form is still asking.
func (a *addForm) close() {
	if a.stop != nil {
		a.stop()
	}
}

// openAddForm opens the dialog on a new widget, or on what widget i shows.
func (u *ui) openAddForm(i int) {
	d := u.dash.draft
	if d == nil || d.saving {
		return
	}
	a := newAddForm()
	a.choice = d.open
	for _, t := range u.app.Targets().List {
		a.targets = append(a.targets, t.Address)
	}
	if b := d.board(); i >= 0 && i < len(d.step().ids) {
		on := b.having(i)
		a.of = addressesOf(on)
		u.showWidget(a, i, on[0].Preset.Widgets[i], on[0].Calcs)
	} else if a.of = d.lastOf; !d.open {
		a.of = addressesOf(d.sessions)
	} else if len(a.of) == 0 {
		a.of = addressesOf(d.devices()[:1])
	}
	u.dash.adding = a
}

func addressesOf(sessions []storage.Session) []string {
	out := make([]string, len(sessions))
	for i, s := range sessions {
		out[i] = s.Targets[0]
	}
	return out
}

// offered are the devices the widget may be of: those of the dashboard and of
// the widget, to press, and every other target, to choose from.
func (a *addForm) offered(d *boardDraft) (here, others []string) {
	here = addressesOf(d.sessions)
	for _, t := range slices.Concat(a.brought, a.of) {
		if !slices.Contains(here, t) {
			here = append(here, t)
		}
	}
	return here, slices.DeleteFunc(slices.Clone(a.targets), func(t string) bool { return slices.Contains(here, t) })
}

// chosen reads which devices the widget is of.
func (a *addForm) chosen(gtx C, d *boardDraft) {
	if !a.choice {
		return
	}
	here, others := a.offered(d)
	for _, t := range here {
		if !clickOf(a.devices, t).Clicked(gtx) {
			continue
		}
		if i := slices.Index(a.of, t); i >= 0 {
			a.of = slices.Delete(slices.Clone(a.of), i, i+1)
			continue
		}
		// In the order they stand in, which the rows ticked are the first's of.
		on := append(slices.Clone(a.of), t)
		a.of = slices.DeleteFunc(slices.Clone(here), func(t string) bool { return !slices.Contains(on, t) })
	}
	a.another.Update(gtx, len(others)+1)
	if i := a.another.Selected - 1; i >= 0 && i < len(others) {
		a.of = append(slices.Clone(a.of), others[i])
		a.brought = append(a.brought, others[i])
		a.another.Selected = 0
	}
}

// showWidget fills the form with a widget there already.
func (u *ui) showWidget(a *addForm, i int, w preset.Widget, values []calc.Value) {
	a.at, a.base, a.kind, a.picked = i, w, w.Kind, true
	a.title.SetText(w.Title)
	a.body.SetText(w.Text)
	oids, calcs := w.OIDs, w.Calcs
	if f := w.From; f != nil {
		oids, calcs = f.OIDs, f.Calcs
		a.namesFor, a.names = "", []nameColumn{{oid: strings.TrimPrefix(f.Discover.Walk, ".")}}
		if f.Chosen {
			a.rows.Selected = 1
			rows := w.Rows
			for _, oid := range w.OIDs {
				for _, t := range f.OIDs {
					if row, ok := strings.CutPrefix(oid, strings.TrimSuffix(t, calc.Instance)); ok {
						rows = append(rows, preset.Instance{Suffix: row})
					}
				}
				if at := strings.Index(oid, "."); calc.IsKey(oid) && at > 0 {
					rows = append(rows, preset.Instance{Suffix: oid[at+1:]})
				}
			}
			for _, r := range rows {
				a.ticks[r.Suffix] = &widget.Bool{Value: true}
			}
		}
		a.rowsSet = true
	} else if len(w.Rows) > 0 {
		// A table whose lines were written by hand.
		a.rows.Selected, a.rowsSet = 1, true
		for _, r := range w.Rows {
			a.ticks[r.Suffix] = &widget.Bool{Value: true}
		}
	}
	if w.Kind == preset.KindTable {
		for _, c := range w.Columns {
			o := u.objectOf(c.OID, c.Formula, c.Name, c.Unit)
			o.column = c
			a.objects = append(a.objects, o)
		}
		return
	}
	for _, oid := range oids {
		if calc.IsKey(oid) {
			if v := slices.IndexFunc(values, func(v calc.Value) bool { return v.Key == oid }); v >= 0 {
				a.objects = append(a.objects, u.objectOf("", values[v].Formula, cmpOr(w.OIDLabels[oid], values[v].Name), w.Unit))
			}
			continue
		}
		a.objects = append(a.objects, u.objectOf(oid, "", "", ""))
	}
	for _, c := range calcs {
		a.objects = append(a.objects, u.objectOf("", c.Formula, c.Name, w.Unit))
	}
}

var ofRate = regexp.MustCompile(`^rate\(([0-9.]+(?:\{#\})?)\)( \* 8)?$`)

// objectOf is an object as a widget says it. A rate of one counter is that
// counter, shown so.
func (u *ui) objectOf(oid, formula, name, unit string) *addObject {
	o := &addObject{oid: strings.TrimPrefix(oid, "."), formula: formula, name: name, unit: unit}
	o.way.Selected = wayRaw
	if m := ofRate.FindStringSubmatch(formula); m != nil {
		o.oid, o.formula, o.way.Selected = strings.TrimPrefix(m[1], "."), "", wayRate
		if m[2] != "" {
			o.way.Selected = wayBits
		}
	}
	if o.oid != "" {
		o.info, _ = u.app.DescribeObject(strings.TrimSuffix(o.oid, "."+calc.Instance))
	}
	if o.formula != "" {
		o.draft = calcDraft{Way: calcWays[calcFormula], A: o.formula, Name: name, Unit: unit, Formula: o.formula}
	}
	return o
}

// addThe puts an object of the MIBs in the form, unless it is there.
func (a *addForm) addThe(info mib.ObjectInfo) {
	o := &addObject{info: info, oid: strings.TrimPrefix(info.Oid, ".")}
	switch {
	case info.Instance != "":
		o.oid += "." + info.Instance
	case info.Kind == "Column":
		o.oid += "." + calc.Instance
	case info.Kind == "Scalar":
		o.oid += ".0"
	}
	if slices.ContainsFunc(a.objects, func(was *addObject) bool { return was.formula == "" && was.oid == o.oid }) {
		return
	}
	if name := strings.ToLower(info.Name + " " + info.Units); strings.Contains(name, "octet") || strings.Contains(name, "byte") {
		o.way.Selected = wayBits
	}
	a.objects = append(a.objects, o)
}

// addCalc puts a computed value in the form.
func (a *addForm) addCalc(d calcDraft) {
	a.objects = append(a.objects, &addObject{formula: d.Formula, draft: d, name: d.Name, unit: d.Unit})
}

// suited is the kind that shows some objects best.
func suited(objects []*addObject) string {
	if len(objects) == 0 {
		return ""
	}
	counters, columns, states := true, true, true
	for _, o := range objects {
		counters = counters && (o.counter() || o.formula != "")
		columns = columns && o.everyRow()
		states = states && len(o.info.EnumValues) > 0
	}
	switch {
	case states && len(objects) == 1 && !columns:
		return preset.KindStatus
	case states && len(objects) == 1:
		return preset.KindGrid
	case counters:
		return preset.KindChart
	case columns && len(objects) > 1:
		return preset.KindTable
	case columns:
		return preset.KindRanking
	case len(objects) == 1:
		return preset.KindValue
	}
	return preset.KindChart
}

// template is the widget the form describes, for any device: its rows are not
// in it.
func (a *addForm) template(u *ui) preset.Widget {
	w := preset.Widget{Kind: a.kind, Title: strings.TrimSpace(a.title.Text())}
	if a.at >= 0 && a.base.Kind == a.kind {
		w = a.base
		w.Title = strings.TrimSpace(a.title.Text())
		w.OIDs, w.OIDLabels, w.Calcs, w.Columns, w.Rows, w.Discover, w.From = nil, nil, nil, nil, nil, nil, nil
	}
	if a.kind == preset.KindText {
		w.Text = strings.TrimSpace(a.body.Text())
	}
	if !preset.TakesReadings(a.kind) {
		return w
	}
	units := map[string]bool{}
	every := false
	words := map[string]string{}
	for _, o := range a.objects {
		every = every || o.everyRow()
		formula, unit := o.written()
		if formula != "" && o.formula == "" && !takesCalcs(a.kind) {
			formula, unit = "", ""
		}
		if len(words) == 0 {
			words = stateWordsOf(o.info)
		}
		switch {
		case a.kind == preset.KindTable:
			c := o.column
			c.Name, c.OID, c.Formula = cmpOr(c.Name, u.objectName(o)), "", formula
			if formula == "" {
				c.OID = o.oid
			}
			if o.formula != "" || c.Unit == "" || c.Unit == "/s" || c.Unit == "bit/s" {
				c.Unit = unit
			}
			if len(c.Labels) == 0 {
				c.Labels = stateWordsOf(o.info)
			}
			w.Columns = append(w.Columns, c)
			continue
		case formula != "":
			name := o.name
			if name == "" && len(a.objects) > 1 {
				name = u.objectName(o)
			}
			w.Calcs = append(w.Calcs, preset.Calc{Name: name, Formula: formula})
		default:
			w.OIDs = append(w.OIDs, o.oid)
		}
		units[unit] = true
	}
	if len(units) == 1 && !units[""] {
		for one := range units {
			w.Unit = one
		}
	} else if len(units) > 0 && (w.Unit == "/s" || w.Unit == "bit/s") {
		w.Unit = ""
	}
	if preset.TakesStates(a.kind) && len(w.Labels) == 0 {
		w.Labels = words
	}
	if a.band != nil {
		w.Threshold = a.band
	}
	if every {
		w.Discover = &preset.Discover{Walk: a.walk()}
		if a.upOnly.Value && a.ports() {
			w.Discover.Where = &preset.Where{Column: portIsUp, Is: []string{"1"}}
		}
	}
	return w
}

// portIsUp is ifOperStatus, 1 for a port that is.
const portIsUp = "1.3.6.1.2.1.2.2.1.8"

// ports says whether the rows are the device's ports.
func (a *addForm) ports() bool { return len(a.names) > 0 && a.names[0].oid == portNames[0].oid }

// stateWordsOf are an enumeration's, by number.
func stateWordsOf(info mib.ObjectInfo) map[string]string {
	if len(info.EnumValues) == 0 {
		return nil
	}
	out := make(map[string]string, len(info.EnumValues))
	for word, n := range info.EnumValues {
		out[strconv.FormatInt(n, 10)] = word
	}
	return out
}

// walk is the column the rows are found by.
func (a *addForm) walk() string {
	if i := a.naming.Selected; i >= 0 && i < len(a.names) && a.names[i].oid != "" {
		return a.names[i].oid
	}
	for _, column := range a.columns() {
		return column
	}
	return ""
}

// columns are those the form reads at every row.
func (a *addForm) columns() []string {
	var out []string
	add := func(oid string) {
		if column, ok := strings.CutSuffix(oid, "."+calc.Instance); ok && !slices.Contains(out, column) {
			out = append(out, column)
		}
	}
	for _, o := range a.objects {
		if o.formula == "" {
			add(o.oid)
		} else if f, err := calc.ParseTemplate(o.formula); err == nil {
			for _, oid := range f.OIDs() {
				add(oid)
			}
		}
	}
	return out
}

// objectName is what an object is called.
func (u *ui) objectName(o *addObject) string {
	switch {
	case o.name != "":
		return o.name
	case o.formula != "":
		return u.formulaShown(o.formula)
	case o.info.Name == "":
		return o.oid
	case o.info.Instance != "" && o.info.Instance != "0":
		return o.info.Name + "." + o.info.Instance
	}
	return o.info.Name
}

// The columns a port is called by, whichever table it is read in.
var portNames = []nameColumn{{"1.3.6.1.2.1.31.1.1.1.1", "ifName"}, {"1.3.6.1.2.1.2.2.1.2", "ifDescr"}, {"1.3.6.1.2.1.31.1.1.1.18", "ifAlias"}}

// namesOf are the columns that say what the rows of some tables are, the
// likeliest first, and why the tables cannot be read together.
func (u *ui) namesOf(columns []string) (names []nameColumn, problem string) {
	var index []string
	var first string
	add := func(n nameColumn) {
		if !slices.ContainsFunc(names, func(h nameColumn) bool { return h.oid == n.oid }) {
			names = append(names, n)
		}
	}
	ports := false
	var others []nameColumn
	for _, column := range columns {
		t, err := u.app.TableOf(column)
		if err != nil || t == nil {
			continue
		}
		by := make([]string, len(t.Index))
		for i, part := range t.Index {
			by[i] = part.Name
		}
		if index == nil {
			index, first = by, t.Name
		} else if !slices.Equal(index, by) {
			problem = u.tr.T("native.dash.otherTable", "one", first, "other", t.Name)
		}
		ports = ports || slices.Equal(by, []string{"ifIndex"})
		for _, c := range t.Columns {
			if c.WireType != "OctetString" || c.IsIndex && c.Access == "not-accessible" {
				continue
			}
			n := nameColumn{strings.TrimPrefix(c.Oid, "."), c.Name}
			if strings.HasSuffix(c.Name, "Name") || strings.HasSuffix(c.Name, "Descr") {
				add(n)
			} else {
				others = append(others, n)
			}
		}
	}
	if ports {
		likely := names
		names = nil
		for _, n := range slices.Concat(portNames, likely) {
			add(n)
		}
	}
	for _, n := range others {
		add(n)
	}
	return names, problem
}

// addUpdate reads the dialog.
func (u *ui) addUpdate(gtx C) {
	p := &u.dash
	a, d := p.adding, p.draft
	if a == nil {
		return
	}
	if a.calc != nil && u.calcDialogUpdate(gtx, a.calc) {
		a.calc = nil
	}
	over := a.calc != nil
	if d == nil || !over && (a.dlg.Dismissed(gtx) || a.giveUp.Clicked(gtx)) {
		a.close()
		p.adding = nil
		return
	}
	for kind := range kindIcons {
		if clickOf(a.kinds, kind).Clicked(gtx) {
			a.kind, a.picked = kind, true
		}
	}
	a.chosen(gtx, d)
	u.searchObjects(gtx, a)
	if n := u.mib.sel; a.fromTree.Clicked(gtx) && n != nil && n.Oid != "" {
		u.addNamed(a, n.Oid)
	}
	if a.compute.Clicked(gtx) {
		a.calc = newCalcDialog(nil, a.addCalc)
		a.calc.everyRow = true
	}
	for i := 0; i < len(a.objects); i++ {
		o := a.objects[i]
		o.way.Update(gtx, 3)
		if o.edit.Clicked(gtx) {
			a.calc = newCalcDialog(&o.draft, func(d calcDraft) { o.draft, o.formula, o.name, o.unit = d, d.Formula, d.Name, d.Unit })
			a.calc.everyRow = true
		}
		if o.remove.Clicked(gtx) {
			a.objects = slices.Delete(a.objects, i, i+1)
			i--
		}
	}
	if a.rows.Update(gtx) {
		a.rowsSet = true
	}
	a.naming.Update(gtx, len(a.names))
	submitted(gtx, &a.title, &a.filter)
	if a.again.Clicked(gtx) {
		a.readOf = nil
	}
	u.makeWidget(gtx, a, d.interval())
	if a.ok.Clicked(gtx) && len(a.made) > 0 {
		u.takeWidget(gtx, a, d)
	}
}

// searchObjects looks for what is typed, away from the window: a word is
// looked for in every description.
func (u *ui) searchObjects(gtx C, a *addForm) {
	entered := submitted(gtx, &a.search)
	for _, o := range a.found {
		if clickOf(a.finds, o.Oid+"/"+o.Instance).Clicked(gtx) {
			a.addThe(o)
			a.search.SetText("")
			return
		}
	}
	text := strings.TrimSpace(a.search.Text())
	if entered {
		a.first = text
	}
	if text != "" && a.first == text && a.foundFor == text {
		if a.first = ""; len(a.found) > 0 {
			a.addThe(a.found[0])
			a.search.SetText("")
			return
		}
	}
	if text == a.sought {
		return
	}
	a.sought = text
	if text == "" {
		a.found, a.foundFor = nil, ""
		return
	}
	src := u.app
	go func() {
		found := findObjects(src, text)
		u.m.post(func() {
			if a.sought == text {
				a.found, a.foundFor = found, text
			}
		})
	}()
}

// maxFound bounds what a search shows.
const maxFound = 10

// findObjects are the objects a widget can show that a text names: the one it
// is, or the columns of the table it is, then those it is found in.
func findObjects(src windowSource, text string) []mib.ObjectInfo {
	var out []mib.ObjectInfo
	add := func(o mib.ObjectInfo) {
		if len(out) < maxFound && !slices.ContainsFunc(out, func(h mib.ObjectInfo) bool { return h.Oid == o.Oid && h.Instance == o.Instance }) {
			out = append(out, o)
		}
	}
	shows := func(o mib.ObjectInfo) bool {
		switch o.WireType {
		case "OctetString", "ObjectIdentifier", "IpAddress":
			return false
		}
		return (o.Kind == "Scalar" || o.Kind == "Column") && o.Access != "not-accessible" && o.Access != "accessible-for-notify"
	}
	if o, err := src.DescribeObject(text); err == nil {
		switch o.Kind {
		case "Scalar", "Column":
			if o.Kind == "Scalar" && o.Instance == "0" {
				o.Instance = ""
			}
			add(o) // even a text, which the form then says it cannot follow
		case "Table", "Row":
			if t, err := src.TableOf(o.Oid); err == nil && o.Instance == "" {
				for _, c := range t.Columns {
					if o, err := src.DescribeObject(c.Oid); err == nil && shows(o) {
						add(o)
					}
				}
			}
		}
	}
	for _, o := range src.FindObjects(text, 60) {
		if shows(o) {
			add(o)
		}
	}
	return out
}

// addNamed puts the object at an OID in the form; a table's are shown to
// choose from.
func (u *ui) addNamed(a *addForm, oid string) {
	o, err := u.app.DescribeObject(oid)
	if err != nil {
		return
	}
	if o.Kind == "Scalar" || o.Kind == "Column" {
		a.addThe(o)
		return
	}
	a.search.SetText(o.Name)
}

// makeWidget works out what the form comes to: the kind and the title its
// objects give it, what the devices answer for them, and the widget each has.
func (u *ui) makeWidget(gtx C, a *addForm, every int) {
	if !a.picked {
		a.kind = suited(a.objects)
	}
	if t := a.title.Text(); t == a.titled {
		a.titled = u.titleOf(a)
		if a.titled != t {
			a.title.SetText(a.titled)
		}
	}
	columns := a.columns()
	mixed := ""
	if of := strings.Join(columns, " "); of != a.namesFor {
		a.namesFor = of
		was := a.walk()
		a.names, a.problem = u.namesOf(columns)
		a.names = append(a.names, nameColumn{})
		a.naming.Selected = 0
		if i := slices.IndexFunc(a.names, func(n nameColumn) bool { return n.oid == was }); i >= 0 {
			a.naming.Selected = i
		} else if a.at >= 0 && slices.Contains(columns, was) {
			a.naming.Selected = len(a.names) - 1
		}
		a.madeFor = ""
	}
	if len(columns) > 1 {
		_, mixed = u.namesOf(columns)
	}

	w := a.template(u)
	by, _ := json.Marshal(w.Discover)
	if of := fmt.Sprint(preset.PolledBy(w), string(by)); of != a.readFor || !slices.Equal(a.of, a.readOf) {
		same := of == a.readFor
		a.readFor = of
		u.readFor(a, w, same)
	}

	ticked := []string{}
	for row, b := range a.ticks {
		if b.Value {
			ticked = append(ticked, row)
		}
	}
	slices.Sort(ticked)
	said, _ := json.Marshal(w)
	if of := fmt.Sprint(string(said), a.rows.Selected, a.rowsSet, ticked, a.of, a.readsNumber, mixed); of != a.madeFor {
		a.madeFor = of
		a.made, a.problem = u.bindWidget(a, every, w, mixed)
	}
}

// titleOf is what its objects call a widget.
func (u *ui) titleOf(a *addForm) string {
	switch {
	case a.kind == "" || !preset.TakesReadings(a.kind) || len(a.objects) == 0:
		if a.kind == preset.KindEvents {
			return u.kindName(a.kind)
		}
		return ""
	case len(a.objects) == 1:
		return u.objectName(a.objects[0])
	}
	names := make([]string, len(a.objects))
	for i, o := range a.objects {
		names[i] = u.objectName(o)
	}
	return capped64(strings.Join(names, ", "))
}

func capped64(s string) string {
	if r := []rune(s); len(r) > 64 {
		return string(r[:63]) + "…"
	}
	return s
}

// readFor asks every device for what a widget would show, but those that have
// just answered the same.
func (u *ui) readFor(a *addForm, w preset.Widget, same bool) {
	a.close()
	a.stop = nil
	was, wasOf := a.reads, a.readOf
	a.reads, a.readOf = make([]deviceRead, len(a.of)), a.of
	a.readsNumber++
	for k, target := range a.of {
		if i := slices.Index(wasOf, target); same && i >= 0 && i < len(was) && was[i].err == "" {
			a.reads[k] = was[i]
		}
	}
	if len(preset.PolledBy(w)) == 0 {
		for k := range a.reads {
			a.reads[k].done = true
		}
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	a.stop = stop
	src, reads := u.app, a.reads
	for k, target := range a.of {
		if reads[k].done {
			continue
		}
		go func() {
			got, err := src.ReadWidget(ctx, target, w)
			u.m.post(func() {
				if ctx.Err() != nil {
					return // asked something else since
				}
				reads[k] = deviceRead{WidgetRead: got, done: true}
				if err != nil {
					reads[k].err = u.reason(err)
				}
				a.readsNumber++
			})
		}()
	}
}

// fixedOf are the OIDs a widget reads that no row completes.
func fixedOf(w preset.Widget) []string {
	return slices.DeleteFunc(preset.PolledBy(w), func(oid string) bool { return strings.Contains(oid, calc.Instance) })
}

// bindWidget gives the widget each device's rows, or says why there is none.
// An empty problem and nothing made is a form that is not over.
func (u *ui) bindWidget(a *addForm, every int, w preset.Widget, mixed string) ([]boundWidget, string) {
	a.fits, a.madeOf, a.left = 0, nil, map[string]string{}
	if a.kind == "" || preset.TakesReadings(a.kind) && len(a.objects) == 0 || a.kind == preset.KindText && w.Title == "" && w.Text == "" {
		return nil, ""
	}
	if mixed != "" {
		return nil, mixed
	}
	if a.kind == preset.KindText {
		return []boundWidget{{widget: w}}, "" // of no device
	}
	if len(a.of) == 0 {
		return nil, u.tr.T("native.dash.chooseDevice")
	}
	if w.Kind == preset.KindTable && w.Discover == nil {
		return nil, u.tr.T("native.dash.tableNeedsColumns")
	}
	for _, r := range a.reads {
		if !r.done {
			return nil, ""
		}
		if r.err != "" && !a.some {
			return nil, r.err
		}
	}
	if w.Discover != nil {
		a.fits = preset.RowsFit(w)
		if !a.rowsSet {
			a.rows.Selected = 0
			if len(a.rowsOf(0, w)) > a.fits {
				a.rows.Selected = 1
			}
		}
	}
	var out []boundWidget
	first := ""
	for k, target := range a.of {
		own, why := u.bindTo(a, k, w)
		if why != "" {
			if !a.some {
				return nil, why
			}
			a.left[target], first = why, cmpOr(first, why)
			continue
		}
		p, calcs := preset.Materialise(preset.Preset{Widgets: []preset.Widget{own}})
		out, a.madeOf = append(out, boundWidget{p.Widgets[0], calcs}), append(a.madeOf, target)
	}
	if len(out) == 0 {
		return nil, first
	}
	alone := engine.Board{Name: "-", IntervalMs: every, Widgets: []preset.Widget{out[0].widget}, Calcs: out[0].calcs}
	alone.Widgets[0].Layout = nil
	for _, e := range u.app.CheckPreset(alone.Preset(false)).Errors {
		if e.Message == "preset.err.readsNothing" {
			continue // a text, which another widget will read for
		}
		return nil, u.tr.T(e.Message, presetArgs(e.Args)...)
	}
	return out, ""
}

// bindTo is the widget with the rows of device k, or why it cannot have it.
func (u *ui) bindTo(a *addForm, k int, w preset.Widget) (preset.Widget, string) {
	device := u.deviceName(a.of[k])
	shown := func(oid string) string {
		return u.oidShownFor(strings.TrimSuffix(oid, "."+calc.Instance)).name
	}
	r := a.reads[k]
	none := func(why string) (preset.Widget, string) { return preset.Widget{}, why }
	if r.err != "" {
		return none(r.err)
	}
	for _, oid := range fixedOf(w) {
		if v, ok := r.Values[strings.TrimPrefix(oid, ".")]; !ok {
			return none(u.tr.T("native.dash.notAnswered", "device", device, "object", shown(oid)))
		} else if v.Number == nil {
			return none(u.tr.T("native.dash.isText", "object", shown(oid), "value", shortened(v.Text)))
		}
	}
	own := w
	if w.Discover != nil {
		rows := a.rowsOf(k, w)
		if len(rows) == 0 {
			for _, column := range a.columns() {
				for oid, v := range r.Values {
					if strings.HasPrefix(oid, column+".") && v.Number == nil {
						return none(u.tr.T("native.dash.isText", "object", shown(column), "value", shortened(v.Text)))
					}
				}
			}
			return none(u.tr.T("native.dash.noRow", "device", device, "object", shown(a.columns()[0])))
		}
		if a.rows.Selected == 0 {
			own = preset.ExpandWidget(w, rows)
		} else {
			rows = slices.DeleteFunc(rows, func(r preset.Instance) bool { b := a.ticks[r.Suffix]; return b == nil || !b.Value })
			switch {
			case len(rows) == 0 && k > 0:
				return none(u.tr.T("native.dash.noneOfThese", "device", device))
			case len(rows) == 0:
				return none(u.tr.T("native.dash.tickRows", "max", a.fits))
			case len(rows) > a.fits:
				return none(u.tr.T("native.dash.tooManyRows", "max", a.fits, "count", len(rows)))
			}
			own = preset.ExpandChosen(w, rows)
		}
	}
	return own, ""
}

func shortened(s string) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > 40 {
		return string(r[:39]) + "…"
	}
	return strings.TrimSpace(s)
}

// rowsOf are the rows of device k that have a number for something shown.
func (a *addForm) rowsOf(k int, w preset.Widget) []preset.Instance {
	if k >= len(a.reads) || w.Discover == nil {
		return nil
	}
	columns := a.columns()
	return slices.DeleteFunc(slices.Clone(a.reads[k].Rows), func(r preset.Instance) bool {
		return !slices.ContainsFunc(columns, func(c string) bool { return a.reads[k].Values[c+"."+r.Suffix].Number != nil })
	})
}

// pointsOf are the readings of a bound widget as the device just gave them.
func pointsOf(target string, b boundWidget, read app.WidgetRead) map[string]point {
	out := map[string]point{}
	now := time.Now()
	put := func(oid, typ string, v *float64) {
		if v != nil {
			out[oid] = point{at: now, target: target, value: v, typ: typ}
		}
	}
	for _, oid := range preset.ReadBy(b.widget) {
		if v, ok := read.Values[strings.TrimPrefix(oid, ".")]; ok {
			put(oid, v.Type, v.Number)
		}
	}
	for _, c := range b.calcs {
		f, err := calc.Parse(c.Formula)
		if err != nil {
			continue
		}
		v, ok, err := f.Eval(func(oid string) (calc.Reading, bool) {
			got, found := read.Values[oid]
			return calc.Reading{Value: got.Number}, found
		})
		if ok && err == nil {
			put(c.Key, calc.Type, &v)
		}
	}
	return out
}

// takeWidget puts what the form came to on the board.
func (u *ui) takeWidget(gtx C, a *addForm, d *boardDraft) {
	var ws []preset.Widget
	var calcs [][]calc.Value
	if a.kind == preset.KindText {
		ws, calcs = make([]preset.Widget, len(d.sessions)), make([][]calc.Value, len(d.sessions))
		for k := range ws {
			ws[k] = a.made[0].widget
		}
	} else {
		at := make([]int, len(a.made))
		for i, target := range a.of {
			at[i] = d.join(target)
		}
		ws, calcs = make([]preset.Widget, len(d.sessions)), make([][]calc.Value, len(d.sessions))
		for k := range ws {
			ws[k] = elsewhere(a.made[0].widget)
		}
		for i, b := range a.made {
			k := at[i]
			ws[k], calcs[k] = b.widget, b.calcs
			for oid, p := range pointsOf(a.of[i], b, a.reads[i].WidgetRead) {
				d.read[k][oid] = p
			}
		}
		d.lastOf = a.of
	}
	a.close()
	u.dash.adding = nil
	if a.at >= 0 {
		d.replace(a.at, ws, calcs)
		return
	}
	d.insert(ws, calcs, widthOf(a.made[0].widget), 1)
	gtx.Execute(key.FocusCmd{Tag: &d.drag})
}

// addDrawing is the widget as it would be, over what was just read.
func (u *ui) addDrawing(a *addForm, d *boardDraft) (drawing, bool) {
	if len(a.made) == 0 {
		return drawing{}, false
	}
	b := board{key: d.key, sessions: make([]storage.Session, len(a.made))}
	series := map[string]map[string][]point{}
	for k, m := range a.made {
		s := &b.sessions[k]
		if k >= len(a.of) {
			*s = d.sessions[0] // a text's
		} else if at := d.device(a.of[k]); at >= 0 {
			*s = d.sessions[at]
		} else {
			*s = storage.Session{ID: newBoardID + " " + a.of[k], Targets: []string{a.of[k]}, IntervalMs: d.interval()}
		}
		s.Preset, s.Calcs = &storage.SessionPreset{Widgets: []preset.Widget{m.widget}}, m.calcs
		series[s.ID] = map[string][]point{}
		if k >= len(a.reads) {
			continue
		}
		for oid, p := range pointsOf(s.Targets[0], m, a.reads[k].WidgetRead) {
			series[s.ID][oid] = []point{p}
		}
	}
	w := b.sessions[0].Preset.Widgets[0]
	dr := u.drawingIn(b, series, 0, &w, a.card)
	dr.trial = true
	return dr, true
}

// addView draws the dialog.
func (u *ui) addView(gtx C) {
	a, d := u.dash.adding, u.dash.draft
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	title, icon, ok := tr.T("native.dash.addWidget"), "plus", tr.T("common.add")
	if a.at >= 0 {
		title, icon, ok = tr.T("native.dash.whatShown"), "list-filter", tr.T("native.dash.apply")
	}
	th.Dialog(&a.dlg, title).WithIcon(icon).Wide(980).Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &a.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(18).Layout(gtx, func(gtx C) D {
					gap := layout.Rigid(layout.Spacer{Height: 14}.Layout)
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return u.kindTiles(gtx, a) }), gap,
						layout.Rigid(func(gtx C) D {
							left := func(gtx C) D { return u.addObjects(gtx, a, d) }
							right := func(gtx C) D { return u.addTrial(gtx, a, d) }
							if gtx.Constraints.Max.X < gtx.Dp(700) {
								return u.rows(gtx, 14, left, right)
							}
							return layout.Flex{}.Layout(gtx,
								layout.Flexed(0.54, left),
								layout.Rigid(layout.Spacer{Width: 20}.Layout),
								layout.Flexed(0.46, right),
							)
						}),
					)
				})
			})
		},
		func(gtx C) D {
			return u.dialogButtons(gtx,
				th.Button(&a.giveUp, kit.Secondary, tr.T("common.cancel")),
				th.Button(&a.ok, kit.Primary, ok).Off(len(a.made) == 0))
		})
	u.calcView(gtx, a.calc)
}

// kindTiles are the kinds of widget, the one that suits marked.
func (u *ui) kindTiles(gtx C, a *addForm) D {
	var tiles []func(C) D
	for _, k := range preset.WidgetKinds() {
		if icon := kindIcons[k.Kind]; icon != "" {
			tiles = append(tiles, u.th.Button(clickOf(a.kinds, k.Kind), kit.Secondary, u.kindName(k.Kind)).WithIcon(icon).Smaller().On(k.Kind == a.kind).Layout)
		}
	}
	return kit.Flow(gtx, 8, tiles...)
}

// addObjects is what the widget shows: what is looked for, what was chosen,
// and the rows.
func (u *ui) addObjects(gtx C, a *addForm, d *boardDraft) D {
	th, tr := u.th, u.tr
	c := th.C
	if a.kind == preset.KindText {
		return u.fld(tr.T("native.dash.text"), th.Field(&a.body, "").Rows(8).Layout, tr.T("native.dash.textHint"))(gtx)
	}
	rows := u.deviceRows(a, d)
	if a.kind != "" && !preset.TakesReadings(a.kind) {
		return u.rows(gtx, 8, append(rows, th.Label(13, c.Muted, tr.T("native.dash.noObject")).Wrapped(4).Layout)...)
	}
	rows = append(rows,
		u.grpHead(tr.T("native.dash.objects")),
		th.Field(&a.search, tr.T("native.dash.searchObject")).WithIcon("search").Layout,
	)
	for _, o := range a.found {
		rows = append(rows, func(gtx C) D { return u.foundRow(gtx, clickOf(a.finds, o.Oid+"/"+o.Instance), o) })
	}
	if a.foundFor != "" && len(a.found) == 0 {
		rows = append(rows, u.sub(tr.T("common.noResults")))
	}
	rows = append(rows, func(gtx C) D {
		var offers []func(C) D
		if n := u.mib.sel; n != nil && (canGet(n.MibType) || canWalkAsTable(n.MibType)) {
			offers = append(offers, th.Button(&a.fromTree, kit.Secondary, tr.T("native.dash.fromTree", "name", n.Name)).WithIcon("plus").Smaller().Layout)
		}
		offers = append(offers, th.Button(&a.compute, kit.Secondary, tr.T("native.calc.add")).WithIcon("zap").Smaller().Layout)
		return kit.Flow(gtx, 8, offers...)
	})
	for _, o := range a.objects {
		rows = append(rows, func(gtx C) D { return u.objectRow(gtx, a, o) })
	}
	if len(a.columns()) > 0 {
		rows = append(rows, func(gtx C) D { return u.addRows(gtx, a) })
	}
	return u.rows(gtx, 8, rows...)
}

// deviceRows say which devices the widget is of, once there is more than one to
// choose from.
func (u *ui) deviceRows(a *addForm, d *boardDraft) []layout.Widget {
	if !a.choice {
		return nil
	}
	here, others := a.offered(d)
	if len(here)+len(others) < 2 {
		return nil
	}
	labels := targetLabels(u.known.book)
	rows := []layout.Widget{
		u.grpHead(u.tr.T("native.dash.widgetOf")),
		func(gtx C) D {
			var tiles []func(C) D
			for _, t := range here {
				on, icon := slices.Contains(a.of, t), "plus"
				if on {
					icon = "check"
				}
				tiles = append(tiles, u.th.Button(clickOf(a.devices, t), kit.Secondary, u.anon.shownTarget(labels, t)).WithIcon(icon).Smaller().On(on).Layout)
			}
			return kit.Flow(gtx, 8, tiles...)
		},
	}
	if len(others) > 0 {
		names := []string{u.tr.T("native.dash.anotherDevice")}
		for _, t := range others {
			names = append(names, u.anon.shownTarget(labels, t))
		}
		rows = append(rows, u.th.Select(&a.another, names...).Layout)
	}
	return rows
}

// foundRow is one object found, to choose.
func (u *ui) foundRow(gtx C, click *widget.Clickable, o mib.ObjectInfo) D {
	th := u.th
	c := th.C
	return click.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		h := gtx.Dp(42)
		if click.Hovered() || gtx.Focused(click) {
			kit.Fill(gtx, c.Hover(), image.Rect(0, 0, gtx.Constraints.Max.X, h), gtx.Dp(4))
		}
		pointer.CursorPointer.Add(gtx.Ops)
		gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
		name := o.Name
		if o.Instance != "" {
			name += "." + o.Instance
		}
		return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = 0
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return th.Code(12, c.Text, name).Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Label(11, c.Muted, o.Module).Layout))
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(th.Code(11, c.Muted, strings.TrimPrefix(o.Oid, ".")).Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, th.Label(11, c.Muted, strings.Join(strings.Fields(o.Description), " ")).Layout))
				}))
		})
	})
}

// objectRow is one object chosen: how a counter is shown, and out of the
// widget.
func (u *ui) objectRow(gtx C, a *addForm, o *addObject) D {
	th, tr := u.th, u.tr
	c := th.C
	name, more := u.objectName(o), o.info.Module
	if o.formula != "" {
		more = strings.TrimSpace(u.formulaShown(o.formula) + " " + o.unit)
	}
	ways := []string{tr.T("native.dash.wayRate"), tr.T("native.dash.wayBits"), tr.T("native.dash.wayRaw")}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Label(13, c.Text, name).Bold().Layout),
				layout.Rigid(th.Label(11, c.Muted, more).Layout),
			)
		}),
		layout.Rigid(func(gtx C) D {
			if !o.counter() || o.formula != "" || !takesCalcs(a.kind) {
				return D{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, th.Select(&o.way, ways...).Wide(170).Called(name).Layout)
		}),
		layout.Rigid(func(gtx C) D {
			if o.formula == "" {
				return D{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &o.edit, "pencil", c.Muted) })
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &o.remove, "trash-2", c.Muted) })
		}),
	)
}

// addRows are the rows of the table: what they are called, and which are shown.
func (u *ui) addRows(gtx C, a *addForm) D {
	th, tr := u.th, u.tr
	names := make([]string, len(a.names))
	for i, n := range a.names {
		if names[i] = n.name; n.oid == "" {
			names[i] = tr.T("native.dash.byNumber")
		} else if n.name == "" {
			names[i] = u.oidShownFor(n.oid).name
		}
	}
	all := a.rowsOf(0, a.template(u))
	ticking := a.rows.Selected == 1
	said := tr.T("native.dash.rowsRead", "count", len(all))
	if len(a.of) > 1 {
		said = tr.T("native.dash.rowsReadOf", "count", len(all), "device", u.anon.shownTarget(targetLabels(u.known.book), a.of[0]))
	}
	switch {
	case len(a.reads) > 0 && !a.reads[0].done:
		said = tr.T("common.loading")
	case !ticking && len(all) > a.fits && a.fits > 0:
		said = tr.T("native.dash.rowsCut", "count", len(all), "max", a.fits)
	}
	parts := []layout.Widget{
		u.grpHead(tr.T("native.dash.rows")),
		u.fld(tr.T("native.dash.namedAfter"), th.Select(&a.naming, names...).Layout, ""),
		th.Segmented(&a.rows, tr.T("native.dash.everyRow"), tr.T("native.dash.tickedRows")).Layout,
		u.sub(said),
	}
	if len(all) > 0 {
		parts = append(parts, func(gtx C) D { return u.pickRows(gtx, a, all, ticking) })
	}
	return u.rows(gtx, 8, parts...)
}

// pickRows is the rows of the first device, looked through, and ticked when some are chosen.
func (u *ui) pickRows(gtx C, a *addForm, all []preset.Instance, ticking bool) D {
	th, tr := u.th, u.tr
	filter := strings.ToLower(strings.TrimSpace(a.filter.Text()))
	rows := slices.DeleteFunc(slices.Clone(all), func(r preset.Instance) bool {
		return filter != "" && !strings.Contains(strings.ToLower(r.Label+" "+r.Suffix), filter)
	})
	var parts []layout.Widget
	if len(all) > 12 {
		parts = append(parts, th.Field(&a.filter, tr.T("native.dash.filterRows")).WithIcon("list-filter").Layout)
	}
	if len(rows) > 0 {
		parts = append(parts, func(gtx C) D {
			size := image.Pt(gtx.Constraints.Max.X, min(len(rows)*gtx.Dp(rowPickH)+gtx.Dp(8), gtx.Dp(230)))
			kit.Outline(gtx, th.C.Border, image.Rectangle{Max: size}, gtx.Dp(4), gtx.Dp(1))
			gtx.Constraints = layout.Exact(size)
			layout.UniformInset(4).Layout(gtx, func(gtx C) D {
				return material.List(th.Material(), &a.rowList).Layout(gtx, len(rows), func(gtx C, i int) D {
					return u.rowPick(gtx, a, rows[i], ticking, !ticking && a.fits > 0 && slices.Index(all, rows[i]) >= a.fits)
				})
			})
			return D{Size: size}
		})
	}
	return u.rows(gtx, 8, parts...)
}

const rowPickH = unit.Dp(26)

// rowPick is one row: what it is called, and what it reads now.
func (u *ui) rowPick(gtx C, a *addForm, r preset.Instance, ticking, out bool) D {
	th := u.th
	c := th.C
	name := r.Label
	if _, err := strconv.ParseFloat(name, 64); name == "" || err == nil {
		name = r.Suffix
	} else if len(r.Suffix) <= 12 {
		name += "  ·  " + r.Suffix
	}
	name = u.anon.shownText(name)
	var values []string
	for _, column := range a.columns() {
		v, ok := a.reads[0].Values[column+"."+r.Suffix]
		if ok && v.Number != nil && len(values) < 3 {
			said := trim(*v.Number)
			for _, o := range a.objects {
				if word := stateWordsOf(o.info)[said]; word != "" && strings.HasPrefix(o.oid, column+".") {
					said = word
				}
			}
			values = append(values, said)
		}
	}
	h := gtx.Dp(rowPickH)
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, h)
	gtx.Constraints.Max.Y = h
	return layout.Inset{Left: 6, Right: 14}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if ticking {
					b := a.ticks[r.Suffix]
					if b == nil {
						b = &widget.Bool{}
						a.ticks[r.Suffix] = b
					}
					if b.Update(gtx) && b.Value && a.fits == 1 {
						for row, other := range a.ticks {
							other.Value = row == r.Suffix // there is room for one
						}
					}
					return th.Checkbox(b, name).Layout(gtx)
				}
				col := c.Text
				if out {
					col = c.Muted
				}
				return th.Label(13, col, name).Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Code(11, c.Muted, strings.Join(values, "  ")).Layout),
		)
	})
}

// addTrial is the widget as it would be, under its title.
func (u *ui) addTrial(gtx C, a *addForm, d *boardDraft) D {
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{
		u.fld(tr.T("preset.widgetTitle"), th.Field(&a.title, "").Layout, ""),
	}
	dr, ok := u.addDrawing(a, d)
	switch {
	case ok:
		rows = append(rows, func(gtx C) D { return u.widgetTrial(gtx, dr) })
		if slices.ContainsFunc(a.objects, func(o *addObject) bool {
			formula, _ := o.written()
			return (takesCalcs(a.kind) || a.kind == preset.KindRate) && (a.kind == preset.KindRate || strings.Contains(formula, "rate(") || strings.Contains(formula, "delta("))
		}) {
			rows = append(rows, th.Label(12, c.Muted, tr.T("native.dash.rateLater")).Wrapped(3).Layout)
		}
		rows = append(rows, th.Label(12, c.Muted, tr.T("native.dash.optionsLater")).Wrapped(3).Layout)
	case a.problem != "":
		rows = append(rows, th.Label(13, c.Bad, a.problem).Wrapped(5).Layout)
		if slices.ContainsFunc(a.reads, func(r deviceRead) bool { return r.err != "" }) {
			rows = append(rows, func(gtx C) D {
				return layout.Flex{}.Layout(gtx, layout.Rigid(th.Button(&a.again, kit.Secondary, tr.T("native.dash.readAgain")).WithIcon("refresh-cw").Smaller().Layout))
			})
		}
	case a.kind == preset.KindText:
	case len(a.objects) == 0:
		rows = append(rows, th.Label(13, c.Muted, tr.T("native.dash.chooseObject")).Wrapped(5).Layout)
	default:
		rows = append(rows, th.Label(13, c.Muted, tr.T("common.loading")).Layout)
	}
	return u.rows(gtx, 12, rows...)
}

// addToBoard shows an object of the tree on the dashboard: the one open, or a
// new one when there is none.
func (u *ui) addToBoard(oid string) {
	p := &u.dash
	u.tab.Selected = indexOf(tabDashboard)
	if p.modal() || p.draft != nil && p.draft.saving {
		return
	}
	then := func() {
		u.openAddForm(-1)
		if p.adding != nil {
			u.addNamed(p.adding, oid)
		}
	}
	f := u.snapshot()
	if p.draft == nil && len(f.boards) == 0 {
		u.openNewBoard(then)
		return
	}
	u.openDraft(f)
	then()
}
