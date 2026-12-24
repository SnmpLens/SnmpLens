package native

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

func (s *shell) arrange() *boardDraft {
	s.t.Helper()
	s.push(&s.u.dash.bar.edit.click)
	if s.u.dash.draft == nil {
		s.t.Fatal("the dashboard is not being arranged")
	}
	s.frame()
	return s.u.dash.draft
}

// drag takes the pointer from a point of the board to another, step by step.
func (s *shell) drag(from, to image.Point) {
	s.t.Helper()
	d := s.u.dash.draft
	origin := s.boardOrigin(d)
	send := func(kind pointer.Kind, p image.Point, held pointer.Buttons) {
		at := p.Add(origin)
		s.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: held, Position: f32.Pt(float32(at.X), float32(at.Y))})
		s.frame()
	}
	send(pointer.Press, from, pointer.ButtonPrimary)
	for i := 1; i <= 4; i++ {
		send(pointer.Move, from.Add(to.Sub(from).Mul(i).Div(4)), pointer.ButtonPrimary)
	}
	send(pointer.Release, to, 0)
	s.frame()
}

// boardOrigin is where the board is in the window: what the board says of a
// press, against where the window was pressed.
func (s *shell) boardOrigin(d *boardDraft) image.Point {
	s.t.Helper()
	for y := 150; y < 600; y += 20 {
		s.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(700, float32(y))})
		s.frame()
		m := d.move
		s.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(700, float32(y))})
		s.frame()
		d.last.id = 0 // not the first of two clicks
		if m != nil {
			return image.Pt(700, y).Sub(m.at)
		}
	}
	s.t.Fatal("no card answers the pointer")
	return image.Point{}
}

func middle(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }

// Moved, sized, copied and taken out with the pointer or the keyboard, undone,
// and written only by Save.
func TestADashboardIsArrangedOnThePage(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	d := s.arrange()
	was := slices.Clone(d.step().cells())
	if d.changed() {
		t.Error("opened, it is already changed")
	}

	// The first card goes where the second is, which goes down.
	g := d.grid
	s.drag(middle(g.rect(was[0])).Sub(image.Pt(0, 20)), middle(g.rect(was[0])).Sub(image.Pt(0, 20)).Add(g.rect(was[1]).Min).Sub(g.rect(was[0]).Min))
	moved := d.step().cells()
	if moved[0].x != was[1].x || moved[0].y != was[1].y || moved[1].y <= was[1].y {
		t.Errorf("moved: %v, from %v", moved, was)
	}
	if !d.changed() || d.at != 1 {
		t.Errorf("one step is one drag: at %d", d.at)
	}

	// Its corner sizes it, and what the pointer goes over meanwhile is no step.
	r := d.grid.rect(moved[0])
	s.drag(r.Max.Sub(image.Pt(5, 5)), r.Max.Sub(image.Pt(5+d.grid.left(1)*2, 5)))
	if c := d.step().cells()[0]; c.w != moved[0].w-2 || c.x != moved[0].x || d.at != 2 {
		t.Errorf("sized: %v from %v, at %d", c, moved[0], d.at)
	}

	s.press("Z", key.ModShortcut)
	s.press("Z", key.ModShortcut)
	if got := d.step().cells(); !slices.Equal(got, was) || d.changed() {
		t.Errorf("undone: %v, want %v", got, was)
	}
	s.press("Y", key.ModShortcut)
	if got := d.step().cells(); !slices.Equal(got, moved) {
		t.Errorf("done again: %v", got)
	}
	s.push(&d.undo.click)
	if got := d.step().cells(); !slices.Equal(got, was) {
		t.Errorf("undone by the button: %v", got)
	}

	// The keyboard, once a card is chosen by a click.
	s.drag(middle(d.grid.rect(was[2])), middle(d.grid.rect(was[2])))
	if d.sel != d.step().ids[2] || d.at != 0 {
		t.Fatalf("a click chooses the card and moves nothing: %d, at %d", d.sel, d.at)
	}
	s.press(key.NameLeftArrow, key.ModShift)
	if c := d.step().cells()[2]; c.w != was[2].w-1 {
		t.Errorf("a column less: %v", c)
	}
	s.press("D", key.ModShortcut)
	if n := len(d.step().ids); n != 5 || d.index(d.sel) != 4 {
		t.Errorf("duplicated: %d widgets, chosen %d", n, d.index(d.sel))
	}
	s.press(key.NameDeleteForward, 0)
	if n := len(d.step().ids); n != 4 || d.sel != 0 {
		t.Errorf("taken out: %d widgets", n)
	}
	s.press(key.NameRightArrow, 0)
	if d.sel != d.step().ids[0] {
		t.Errorf("an arrow with none chosen takes the first: %d", d.sel)
	}
	s.press(key.NameReturn, 0)
	if s.u.dash.form == nil || s.u.dash.form.index != 0 {
		t.Fatal("Return opens its options")
	}

	// Its options are written with the rest, and not before.
	s.u.dash.form.title.SetText("Charge")
	s.push(&s.u.dash.form.save)
	if s.u.dash.form != nil || d.step().widgets[0][0].Title != "Charge" {
		t.Error("the options are not in the draft")
	}
	if len(s.app.fakeDash.set) != 0 {
		t.Error("something was written before Save")
	}

	// Left, it asks first.
	s.push(&d.cancel)
	if s.u.dash.draft == nil || s.u.dash.asking == nil {
		t.Fatal("what was changed is given up without a word")
	}
	s.press(key.NameEscape, 0)
	if s.u.dash.asking != nil || s.u.dash.draft == nil {
		t.Fatal("Escape is no")
	}

	d.name.SetText("Serveur")
	d.cadence.Selected = slices.Index(d.cadences, 60000)
	want := d.step().cells()
	s.push(&d.save)
	s.settle("saved", func() bool { return s.u.dash.draft == nil })
	b := s.app.fakeDash.board("a")
	if b.Name != "Serveur" || b.IntervalMs != 60000 || len(b.Widgets) != 4 || b.Widgets[0].Title != "Charge" || !slices.Equal(place(b.Widgets), want) {
		t.Errorf("written: %+v", b)
	}
	if said := s.drawn(); !strings.Contains(said, "Serveur") {
		t.Error("the page does not say its new name")
	}
}

// Nothing done, nothing asked.
func TestADashboardIsLeftAsItWas(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	d := s.arrange()
	s.push(&d.cancel)
	if s.u.dash.draft != nil || s.u.dash.asking != nil {
		t.Fatal("nothing was changed, and it asks")
	}
	s.arrange()
	s.u.dash.draft.remove(s.u.dash.draft.step().ids[0])
	s.frame()
	s.push(&s.u.dash.draft.cancel)
	s.push(&s.u.dash.asking.yes)
	if s.u.dash.draft != nil || len(s.u.snapshot().board.widgets()) != 4 {
		t.Error("given up, the dashboard is as it was")
	}
}

func (s *shell) adding(i int) *addForm {
	s.t.Helper()
	if i < 0 {
		s.push(&s.u.dash.draft.add)
	} else {
		s.push(&s.u.dash.card(cardKey(s.u.dash.draft.board(), i)).shows)
	}
	if s.u.dash.adding == nil {
		s.t.Fatal("no widget is being added")
	}
	return s.u.dash.adding
}

func (s *shell) choose(a *addForm, text, name string) {
	s.t.Helper()
	i := -1
	find := func() bool {
		i = slices.IndexFunc(a.found, func(o mib.ObjectInfo) bool { return o.Name == name })
		return i >= 0
	}
	a.search.SetText(text)
	s.settle("found "+name, find)
	s.push(clickOf(a.finds, a.found[i].Oid+"/"+a.found[i].Instance))
	s.settle("read", func() bool {
		return len(a.reads) > 0 && !slices.ContainsFunc(a.reads, func(r deviceRead) bool { return !r.done })
	})
	s.frame()
}

// A state of a table is a grid of its rows, by their names, with its words;
// another kind is a person's to choose, and it is on the board before it is
// written.
func TestAWidgetIsAdded(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	s.app.fakeDash.rowsOf = 24
	d := s.arrange()
	a := s.adding(-1)
	if len(a.made) != 0 {
		t.Error("nothing chosen, there is something to add")
	}
	s.choose(a, "operational", "ifOperStatus")
	if a.kind != preset.KindGrid || a.title.Text() != "ifOperStatus" || len(a.made) != 1 {
		t.Fatalf("made %d, a %s called %q: %s", len(a.made), a.kind, a.title.Text(), a.problem)
	}
	w := a.made[0].widget
	if len(w.OIDs) != 24 || w.OIDLabels[w.OIDs[2]] != "Gi0/3" || w.Labels["2"] != "down" || w.From == nil || w.From.Chosen ||
		w.From.Discover.Walk != "1.3.6.1.2.1.31.1.1.1.1" {
		t.Errorf("the widget: %+v", w)
	}
	if said := s.drawn(); !strings.Contains(said, "Gi0/24") || !strings.Contains(said, "24 rows") {
		t.Error("the rows are not shown")
	}

	// One figure has room for one row.
	s.push(clickOf(a.kinds, preset.KindStatus))
	if len(a.made) != 0 || !strings.Contains(a.problem, "room for 1") {
		t.Errorf("a tile of 24 rows: %q", a.problem)
	}
	a.ticks["3"].Value = true
	s.frame()
	if len(a.made) != 1 || !slices.Equal(a.made[0].widget.OIDs, []string{"1.3.6.1.2.1.2.2.1.8.3"}) || !a.made[0].widget.From.Chosen {
		t.Errorf("the row ticked: %+v %s", a.made, a.problem)
	}
	s.push(&a.ok)
	if s.u.dash.adding != nil || len(d.step().ids) != 5 {
		t.Fatal("it is not on the dashboard")
	}
	if dr := s.drawing(4); len(dr.readings) != 1 || len(dr.readings[0].points) != 1 || *dr.readings[0].points[0].value != 3 {
		t.Errorf("before it is polled it shows what was read: %+v", dr.readings)
	}
	if c := d.step().cells()[4]; c.w != 3 {
		t.Errorf("a tile takes %v", c)
	}
	s.push(&d.save)
	s.settle("saved", func() bool { return s.u.dash.draft == nil })
	if ws := s.app.fakeDash.written("a"); len(ws) != 5 || ws[4].Kind != preset.KindStatus {
		t.Errorf("written: %+v", ws)
	}
}

// Counters are shown by the second, in bits when they count octets, and two of
// one row are told apart.
func TestCountersAreAddedBySecond(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	s.app.fakeDash.rowsOf = 3
	d := s.arrange()
	a := s.adding(-1)
	s.choose(a, "ifHCIn", "ifHCInOctets")
	s.choose(a, "ifHCOut", "ifHCOutOctets")
	if a.kind != preset.KindChart || len(a.made) != 1 {
		t.Fatalf("a %s: %s", a.kind, a.problem)
	}
	m := a.made[0]
	if m.widget.Unit != "bit/s" || len(m.calcs) != 6 || m.calcs[0].Formula != "rate(1.3.6.1.2.1.31.1.1.1.6.1) * 8" ||
		!strings.Contains(m.calcs[0].Name, "Gi0/1") || !strings.Contains(m.calcs[1].Name, "ifHCOutOctets") {
		t.Errorf("made: %+v", m)
	}
	// The kinds that show no computed value show the counter.
	s.push(clickOf(a.kinds, preset.KindTimeline))
	if w := a.made; len(w) != 1 || len(w[0].calcs) != 0 || len(w[0].widget.OIDs) != 6 {
		t.Errorf("over time: %+v %s", w, a.problem)
	}
	s.push(clickOf(a.kinds, preset.KindTable))
	if len(a.made) != 1 || len(a.made[0].widget.Columns) != 2 || a.made[0].widget.Columns[1].Unit != "bit/s" || len(a.made[0].widget.Rows) != 3 {
		t.Fatalf("a table: %+v %s", a.made, a.problem)
	}
	s.push(&a.ok)

	// Opened again, it says the same, and a column more keeps the others'.
	i := len(d.step().ids) - 1
	set := d.step().clone()
	set.widgets[0][i].Columns = slices.Clone(set.widgets[0][i].Columns)
	set.widgets[0][i].Columns[0].Name, set.widgets[0][i].Columns[0].Bar = "In", true
	d.take(set)
	s.frame()
	a = s.adding(i)
	s.choose(a, "ifMtu", "ifMtu")
	if len(a.made) != 1 {
		t.Fatalf("changed: %s", a.problem)
	}
	cols := a.made[0].widget.Columns
	if len(cols) != 3 || cols[0].Name != "In" || !cols[0].Bar || cols[0].Formula != "rate(1.3.6.1.2.1.31.1.1.1.6.{#}) * 8" || cols[2].OID != "1.3.6.1.2.1.2.2.1.4.{#}" {
		t.Errorf("the columns: %+v", cols)
	}
	before := d.step().cells()[i]
	s.push(&a.ok)
	if len(d.step().ids) != i+1 || d.step().cells()[i] != before {
		t.Error("changed, it moved or it is another")
	}
}

// What cannot be shown is said, in words, and nothing is added.
func TestWhatAWidgetCannotShow(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	s.app.fakeDash.rowsOf = 3
	s.arrange()
	a := s.adding(-1)
	s.choose(a, "ifAlias", "ifAlias")
	if len(a.made) != 0 || !strings.Contains(a.problem, "is not a number (“to the core”)") {
		t.Errorf("a text: %q", a.problem)
	}
	s.push(&a.objects[0].remove)
	s.choose(a, "ifMtu", "ifMtu")
	s.choose(a, "hrStorageUsed", "hrStorageUsed")
	if len(a.made) != 0 || !strings.Contains(a.problem, "are not those of") {
		t.Errorf("rows of two tables: %q", a.problem)
	}
	s.push(&a.objects[1].remove)
	s.push(&a.objects[0].remove)
	s.choose(a, "tcpCurrEstab", "tcpCurrEstab")
	if a.kind != preset.KindValue || len(a.made) != 1 || a.made[0].widget.OIDs[0] != "1.3.6.1.2.1.6.9.0" {
		t.Errorf("a scalar: a %s, %s", a.kind, a.problem)
	}
	s.push(clickOf(a.kinds, preset.KindTable))
	if len(a.made) != 0 || a.problem == "" {
		t.Error("a table of one value")
	}
	// Return before the answer takes what the answer finds.
	a.search.SetText("ifMtu")
	s.gtx.Execute(key.FocusCmd{Tag: &a.search})
	s.frame()
	s.press(key.NameReturn, 0)
	s.settle("taken", func() bool { return len(a.objects) == 2 && a.objects[1].info.Name == "ifMtu" })
	s.push(&a.objects[1].remove)

	// A table searched for is its columns.
	a.search.SetText("ifTable")
	s.settle("its columns", func() bool { return len(a.found) == 2 })

	s.app.fakeDash.down = map[string]bool{"10.0.0.1": true}
	a.search.SetText("")
	s.push(&a.objects[0].remove)
	s.push(clickOf(a.kinds, preset.KindChart))
	s.choose(a, "tcpInSegs", "tcpInSegs")
	if len(a.made) != 0 || !strings.Contains(a.problem, "request timeout") {
		t.Errorf("a device that does not answer: %q", a.problem)
	}
	s.app.fakeDash.down = nil
	s.push(&a.again)
	s.settle("read again", func() bool { return len(a.made) == 1 })

	// A note reads nothing, and says something.
	s.push(clickOf(a.kinds, preset.KindText))
	if len(a.made) != 0 || a.problem != "" {
		t.Errorf("an empty note: %q", a.problem)
	}
	a.body.SetText("Call **1234**")
	s.push(&a.ok)
	if n := len(s.u.dash.draft.step().ids); n != 5 || s.u.dash.draft.step().widgets[0][4].Text != "Call **1234**" {
		t.Error("the note is not on the dashboard")
	}
}

// A value computed from columns is one for each row.
func TestAComputedValueIsAdded(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	s.app.fakeDash.rowsOf = 2
	s.arrange()
	a := s.adding(-1)
	s.push(&a.compute)
	if a.calc == nil {
		t.Fatal("nothing to compute it with")
	}
	a.calc.a.SetText("hrStorageUsed")
	a.calc.b.SetText("hrStorageSize")
	a.calc.name.SetText("Used")
	s.frame()
	if a.calc.formula != "1.3.6.1.2.1.25.2.3.1.6.{#} / 1.3.6.1.2.1.25.2.3.1.5.{#} * 100" {
		t.Fatalf("the formula: %q %s", a.calc.formula, a.calc.problem)
	}
	s.push(&a.calc.save)
	s.settle("read", func() bool { return len(a.made) == 1 })
	m := a.made[0]
	if a.kind != preset.KindChart || m.widget.Unit != "%" || len(m.calcs) != 2 || m.widget.From.Discover.Walk != "1.3.6.1.2.1.25.2.3.1.3" {
		t.Errorf("made: %s %+v", a.kind, m)
	}
	dr, ok := s.u.addDrawing(a, s.u.dash.draft)
	if !ok || len(dr.readings) != 2 || len(dr.readings[0].points) != 1 || *dr.readings[0].points[0].value != 100 {
		t.Errorf("shown before it is added: %+v", dr.readings)
	}
}

// Two devices drawn together are arranged together, each with its own rows,
// and written together or not at all.
func TestTwoDevicesAreArrangedTogether(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"), bench("b", "10.0.0.2"))
	s.app.fakeDash.rowsOf = 4
	s.push(clickOf(s.u.dash.tabs, "group:a"))
	d := s.arrange()
	if len(d.sessions) != 2 {
		t.Fatalf("%d devices", len(d.sessions))
	}
	a := s.adding(-1)
	s.choose(a, "ifOperStatus", "ifOperStatus")
	if len(a.made) != 2 {
		t.Fatalf("made for %d: %s", len(a.made), a.problem)
	}
	s.push(&a.ok)
	s.app.fakeDash.refuses = "b"
	s.push(&d.save)
	s.settle("refused", func() bool { return !d.saving })
	if s.u.dash.draft == nil || !strings.Contains(d.problem, "locked") {
		t.Fatalf("one refused: %q", d.problem)
	}
	if n := len(s.app.fakeDash.written("a")); n != 4 {
		t.Errorf("the first keeps %d widgets while the second was refused", n)
	}
	s.app.fakeDash.refuses = ""
	s.push(&d.save)
	s.settle("saved", func() bool { return s.u.dash.draft == nil })
	if len(s.app.fakeDash.written("a")) != 5 || len(s.app.fakeDash.written("b")) != 5 {
		t.Error("not written to both")
	}
	if f := s.u.snapshot(); f.board.key != "group:a" || !f.board.several() {
		t.Errorf("they are drawn together no more: %q", f.board.key)
	}
}

// A dashboard made from nothing, or from a preset, is polled once it is saved.
func TestADashboardIsStarted(t *testing.T) {
	s := openMonitor(t)
	s.app.presets = []preset.Info{{File: "ups.json", Name: "UPS"}, {File: "bad.json", Problems: 2}}
	s.app.fakeDash.rowsOf = 2
	s.u.tab.Selected = indexOf(tabDashboard)
	s.frame()
	s.push(&s.u.dash.bar.begin.click)
	n := s.u.dash.starting
	if n == nil {
		t.Fatal("nothing asked")
	}
	s.settle("the library", func() bool { return len(n.presets) == 1 })
	n.device.Selected = 1
	s.push(&n.ok)
	d := s.u.dash.draft
	if d == nil || !d.fresh || d.sessions[0].Targets[0] != "10.0.0.2" || len(d.step().ids) != 0 {
		t.Fatalf("started: %+v", d)
	}
	s.frame()
	s.push(&d.save)
	if s.u.dash.draft == nil || len(s.app.fakeDash.created) != 0 {
		t.Fatal("an empty one is saved")
	}
	a := s.adding(-1)
	s.choose(a, "ifOperStatus", "ifOperStatus")
	s.push(&a.ok)
	s.push(&d.save)
	s.settle("created", func() bool { return s.u.dash.draft == nil })
	fake := &s.app.fakeDash
	if len(fake.created) != 1 || fake.of[0] != "10.0.0.2" || fake.created[0].Name != "Dashboard" || len(fake.created[0].Widgets) != 1 || s.u.dash.sel != "made" {
		t.Errorf("created: %+v on %v", fake.created, fake.of)
	}

	s.push(&s.u.dash.bar.begin.click)
	n = s.u.dash.starting
	s.settle("the library", func() bool { return len(n.presets) == 1 })
	fake.from = engine.Board{Name: "UPS", IntervalMs: 45000, Widgets: []preset.Widget{{Kind: preset.KindValue, Title: "Charge", OIDs: []string{"1.3.6.1.2.1.33.1.2.4.0"}}}}
	fake.down = map[string]bool{"10.0.0.1": true}
	n.start.Selected = 1
	s.push(&n.ok)
	s.settle("refused", func() bool { return n.problem != "" })
	fake.down = nil
	s.push(&n.ok)
	s.settle("started", func() bool { return s.u.dash.draft != nil })
	d = s.u.dash.draft
	if len(d.step().ids) != 1 || d.name.Text() != "UPS" || d.interval() != 45000 {
		t.Errorf("from the preset: %+v", d.step())
	}
	s.frame()
	s.push(&d.cancel)
	if s.u.dash.asking == nil {
		t.Error("one that is nowhere yet is given up without a word")
	}
}

// Kept as a preset, its rows are looked for again; deleted, its session is.
func TestADashboardIsKeptOrDeleted(t *testing.T) {
	sess := bench("a", "10.0.0.1")
	key := calc.Key("rate(1.3.6.1.2.1.31.1.1.1.6.{#})", "1")
	sess.Calcs = []calc.Value{{Key: key, Name: "Gi0/1", Formula: "rate(1.3.6.1.2.1.31.1.1.1.6.1)"}}
	sess.Preset.Widgets[2] = preset.Widget{Kind: preset.KindChart, Title: "Traffic", OIDs: []string{key},
		From: &preset.From{Discover: preset.Discover{Walk: "1.3.6.1.2.1.2.2.1.2"}, Calcs: []preset.Calc{{Formula: "rate(1.3.6.1.2.1.31.1.1.1.6.{#})"}}}}
	s := openDashboard(t, sess)
	s.push(&s.u.dash.bar.keep.click)
	q := s.u.dash.asking
	if q == nil || q.name.Text() != "Server" {
		t.Fatal("the name is not asked")
	}
	q.name.SetText("Mine")
	s.push(&q.yes)
	s.settle("kept", func() bool { return s.u.dash.asking == nil })
	if got := s.app.fakeAssistant.added; len(got) != 1 || got[0].Name != "Mine" || got[0].Widgets[2].Discover == nil || got[0].Widgets[2].From != nil ||
		got[0].Widgets[2].Calcs[0].Formula != "rate(1.3.6.1.2.1.31.1.1.1.6.{#})" || len(preset.Validate(got[0])) != 0 {
		t.Errorf("kept: %+v", got)
	}

	s.push(&s.u.dash.bar.remove.click)
	if said := s.drawn(); !strings.Contains(said, "“Server” (core)") {
		t.Error("what goes is not said")
	}
	s.push(&s.u.dash.asking.no)
	if len(s.app.fakeMonitor.deleted) != 0 {
		t.Fatal("deleted on no")
	}
	s.push(&s.u.dash.bar.remove.click)
	s.push(&s.u.dash.asking.yes)
	s.settle("deleted", func() bool { return s.u.dash.asking == nil })
	if !slices.Equal(s.app.fakeMonitor.deleted, []string{"a"}) {
		t.Errorf("deleted: %v", s.app.fakeMonitor.deleted)
	}
}

// From the tree: on the dashboard shown, or on a new one.
func TestAnObjectOfTheTreeGoesToTheDashboard(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	s.app.fakeDash.rowsOf = 2
	s.u.tab.Selected = 0
	s.frame()
	s.u.addToBoard("1.3.6.1.2.1.2.2.1.8")
	s.frame()
	a := s.u.dash.adding
	if tabs[s.u.tab.Selected].id != tabDashboard || s.u.dash.draft == nil || a == nil || len(a.objects) != 1 {
		t.Fatal("it is not being added")
	}
	s.settle("made", func() bool { return len(a.made) == 1 })
	s.press(key.NameEscape, 0)
	if s.u.dash.adding != nil || s.u.dash.draft == nil {
		t.Error("Escape closes the dialog and not the dashboard")
	}

	s = openMonitor(t)
	s.u.monitor.book = nil // the Monitor tab was never opened
	s.app.fakeDash.rowsOf = 2
	s.u.addToBoard("1.3.6.1.2.1.2.2.1.8")
	s.frame()
	if s.u.dash.starting == nil {
		t.Fatal("with no dashboard, one is not started")
	}
	s.push(&s.u.dash.starting.ok)
	if a := s.u.dash.adding; a == nil || len(a.objects) != 1 {
		t.Error("the object is lost on the way")
	}
}

// Dashboards made here have no file to be of: only those of one name are the
// same one.
func TestDashboardsMadeHereAreGroupedByName(t *testing.T) {
	made := func(id, name string) storage.Session {
		s := bench(id, "10.0.0.1")
		s.Preset.File, s.Preset.Name = "", name
		return s
	}
	for _, c := range []struct {
		names []string
		want  int
	}{{[]string{"Paris", "Lyon"}, 2}, {[]string{"Paris", "Paris"}, 3}} {
		if got := boardsOf([]storage.Session{made("a", c.names[0]), made("b", c.names[1])}, groupKey); len(got) != c.want {
			t.Errorf("%v: %d dashboards, want %d", c.names, len(got), c.want)
		}
	}
}
