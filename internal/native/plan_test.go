package native

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/topology"
)

// openPlan is the network page on an empty plan, whose sheet is as large as the canvas.
func openPlan(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openMap(t)
	s.u.showPlan(&netPlan{Made: 1}, nil)
	s.frame()
	s.frame()
	return s, p
}

func (u *ui) showPlan(n *netPlan, spots map[string]mapSpot) {
	p := &u.network.topo
	m := &netMap{ID: newPlanID(), Name: "Lyon", Group: byNetwork, Shape: shapeOrganic, Plan: n, Spots: spots}
	p.doc.Maps = append(p.doc.Maps, m)
	p.showMap(m)
}

// aPlan is a plan of a site: a firewall, two switches, one of which is a target, and an
// access point in place that nothing asks.
func aPlan() (*netPlan, map[string]mapSpot) {
	lyon := app.TargetPlace{Site: "Lyon", Floor: "1"}
	n := &netPlan{Made: 1, Devices: []planDevice{
		{ID: "fw", Name: "fw-lyon-01", Kind: kindFirewall, Address: "10.20.0.1", VLAN: "10", Place: lyon, Vendor: "Fortinet", Model: "100F", Asset: "INV-7"},
		{ID: "sw", Name: "sw-lyon-01", Kind: "switch", Address: "10.20.0.11", Subnet: "10.20.0.0/24", Place: lyon},
		{ID: "core", Kind: "switch", Target: "10.0.0.1"},
		{ID: "ap", Name: "ap-lyon-01", Kind: "ap", There: true, Place: app.TargetPlace{Site: "Lyon", Notes: "over the door"}},
	}, Cables: []planCable{
		{ID: "one", A: "fw", B: "sw", APort: "port2", BPort: "Gi1/0/48", Media: "copper", Notes: "20 m"},
		{ID: "two", A: "sw", B: "core", Media: "fibre"},
		{ID: "three", A: "sw", B: "ap", There: true},
	}}
	return n, map[string]mapSpot{"fw": {X: 300, Y: 100}, "sw": {X: 300, Y: 300}, "core": {X: 620, Y: 300}, "ap": {X: 300, Y: 480}}
}

func openAPlan(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openMap(t)
	s.u.showPlan(aPlan())
	for range 3 {
		s.frame()
	}
	return s, p
}

// inUnits is the canvas's corner and how a place on the sheet is reached in the window.
func (s *shell) inUnits(p *topoPage) func(x, y float64) f32.Point {
	s.t.Helper()
	corner, _ := s.canvas()
	return func(x, y float64) f32.Point { return p.onCanvas(corner, x, y) }
}

func (s *shell) pointer(kind pointer.Kind, at f32.Point, mods key.Modifiers) {
	s.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at, Modifiers: mods})
	s.frame()
}

func (s *shell) drawTo(from, to f32.Point) {
	s.pointer(pointer.Press, from, 0)
	s.pointer(pointer.Move, to, 0)
	s.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: to})
	s.frame()
	s.frame()
}

func (p *topoPage) toolButton(tool planTool, kind string) *planToolButton {
	for i := range p.plan.tools {
		if b := &p.plan.tools[i]; b.tool == tool && b.kind == kind {
			return b
		}
	}
	return nil
}

// A device is put where the sheet is pressed, joined to another by a press on each or by a
// drag, moved on the grid, and taken off with its cables; every one of those is undone, and
// done again, a step at a time. Nothing is asked of anything.
func TestAPlanIsDrawn(t *testing.T) {
	s, p := openPlan(t)
	n := func() *netPlan { return p.shown().Plan }
	s.wants("Lyon")
	at := s.inUnits(p)
	place := func(kind string, x, y float64, mods key.Modifiers) {
		t.Helper()
		if p.plan.tool != toolPlace || p.plan.kind != kind {
			s.push(&p.toolButton(toolPlace, kind).click)
		}
		q := at(x, y)
		s.pointer(pointer.Press, q, mods)
		s.pointer(pointer.Release, q, mods)
		s.frame()
	}
	place("switch", 303, 198, 0)
	if len(n().Devices) != 1 || p.plan.tool != toolChoose || p.selected != n().Devices[0].ID {
		t.Fatalf("one switch: %+v, tool %v, chosen %q", n(), p.plan.tool, p.selected)
	}
	a := n().Devices[0]
	if q := p.shown().Spots[a.ID]; q.X != 300 || q.Y != 200 || !q.Hand || a.Name != "Switch 1" || a.Kind != "switch" {
		t.Errorf("put at %+v as %+v", q, a)
	}
	place("ap", 500, 200, key.ModShift)
	if p.plan.tool != toolPlace {
		t.Error("with Shift the tool did not stay")
	}
	place("ap", 500, 400, key.ModShift)
	s.pointer(pointer.Press, at(500, 300), 0)
	s.pointer(pointer.Release, at(500, 300), 0)
	if len(n().Devices) != 4 || n().Devices[3].Name != "Access point 3" {
		t.Fatalf("four devices: %+v", n().Devices)
	}
	b, c := n().Devices[1], n().Devices[2]

	// Cables: a press on each, then a drag from one to the other.
	s.push(&p.toolButton(toolCable, "").click)
	for _, q := range []f32.Point{at(300, 200), at(500, 200)} {
		s.pointer(pointer.Press, q, 0)
		s.pointer(pointer.Release, q, 0)
	}
	if len(n().Cables) != 1 || n().Cables[0].A != a.ID || n().Cables[0].B != b.ID {
		t.Fatalf("a cable by two presses: %+v", n().Cables)
	}
	s.drawTo(at(300, 200), at(500, 400))
	if len(n().Cables) != 2 || n().Cables[1].B != c.ID {
		t.Fatalf("a cable by a drag: %+v", n().Cables)
	}
	s.push(&p.toolButton(toolCable, "").click)
	s.pointer(pointer.Press, at(300, 200), 0)
	s.pointer(pointer.Release, at(300, 200), 0)
	s.press(key.NameEscape, 0)
	if p.plan.tool != toolChoose || p.plan.from != "" {
		t.Error("Escape left the cable in the hand")
	}

	// Moved by the pointer, which is a step, and by the arrows, which are one together.
	steps := len(p.plan.of(p.shown().ID).back)
	s.drawTo(at(300, 200), at(243, 257))
	if q := p.shown().Spots[a.ID]; q.X != 240 || q.Y != 260 {
		t.Errorf("dragged to %+v", q)
	}
	if o := p.shown().Spots[b.ID]; o.X != 500 || o.Y != 200 {
		t.Errorf("another made room for it: %+v", o)
	}
	s.click(int(at(240, 260).X), int(at(240, 260).Y))
	s.frame()
	s.press(key.NameRightArrow, 0)
	s.press(key.NameRightArrow, 0)
	s.press(key.NameUpArrow, 0)
	if q := p.shown().Spots[a.ID]; q.X != 240+2*planGrid || q.Y != 260-planGrid {
		t.Errorf("by the arrows: %+v", q)
	}
	if got := len(p.plan.of(p.shown().ID).back) - steps; got != 2 {
		t.Errorf("%d steps for a drag and three arrows", got)
	}

	s.press("D", key.ModShortcut)
	if len(n().Devices) != 5 || n().Devices[4].Name != "Switch 2" || p.selected != n().Devices[4].ID {
		t.Errorf("copied: %+v", n().Devices)
	}
	// Its name is being typed: undone there, it is the device that goes.
	if !s.gtx.Focused(&p.plan.form.name) {
		t.Error("the name of the copy is not being typed")
	}
	s.press("Z", key.ModShortcut)
	s.frame()
	if len(n().Devices) != 4 || !s.gtx.Focused(p) {
		t.Errorf("the copy undone: %+v", n().Devices)
	}

	p.choose(chosen{node: a.ID})
	s.frame()
	s.press(key.NameDeleteForward, 0)
	if len(n().Devices) != 3 || len(n().Cables) != 0 || n().device(a.ID) != nil || p.selected != "" {
		t.Fatalf("taken off: %+v", n())
	}
	s.press("Z", key.ModShortcut)
	if len(n().Devices) != 4 || len(n().Cables) != 2 {
		t.Errorf("undone: %+v", n())
	}
	s.press("Z", key.ModShortcut|key.ModShift)
	if len(n().Devices) != 3 {
		t.Errorf("done again: %+v", n())
	}
	for range 40 {
		s.push(&p.plan.undo)
	}
	if len(n().Devices) != 0 || len(n().Cables) != 0 {
		t.Errorf("all undone: %+v", n())
	}
	for range 40 {
		s.push(&p.plan.redo)
	}
	if len(n().Devices) != 3 {
		t.Errorf("all done again: %+v", n())
	}
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("drawing asked %q", got)
	}
}

// What is typed is kept, the letters of a field one step, and the plan is written in a
// document of its own, with nothing of it in the maps'.
func TestAPlanIsDescribedAndKept(t *testing.T) {
	s, p := openAPlan(t)
	f := &p.plan.form
	p.choose(chosen{node: "sw"})
	s.frame()
	s.gtx.Execute(key.FocusCmd{Tag: &f.model})
	s.frame()
	for i := range "C9200" {
		f.model.SetText("C9200"[:i+1])
		s.frame()
	}
	d := p.shown().Plan.device("sw")
	if d.Model != "C9200" || len(p.plan.of(p.shown().ID).back) != 1 {
		t.Errorf("typed: %+v in %d steps", d, len(p.plan.of(p.shown().ID).back))
	}
	f.kind.Choose(slices.Index(planKinds, "router"))
	s.frame()
	s.frame()
	if d.Kind != "router" && p.shown().Plan.device("sw").Kind != "router" {
		t.Errorf("a router: %+v", p.shown().Plan.device("sw"))
	}
	p.choose(chosen{link: cableKey("two")})
	s.frame()
	f.aPort.SetText("Te1/1/1")
	f.media.Choose(slices.Index(planMedia, mediumRadio))
	s.frame()
	s.frame()
	if c := p.shown().Plan.cable("two"); c.APort != "Te1/1/1" || c.Media != mediumRadio {
		t.Errorf("the cable: %+v", c)
	}
	kept := s.kept()
	if len(kept.Maps) != 1 || kept.Maps[0].Plan != nil || strings.Contains(s.app.stateOf(mapsKey), "fw-lyon-01") {
		t.Errorf("the maps' document has %s", s.app.stateOf(mapsKey))
	}
	read := readPlans(s.app.stateOf(plansKey))
	if len(read) != 1 {
		t.Fatalf("the plans' document: %s", s.app.stateOf(plansKey))
	}
	if got := read[0].Plan; got.device("sw").Model != "C9200" || got.cable("two").Media != mediumRadio || got.device("ap").Place.Notes != "over the door" ||
		read[0].Spots["core"].X != 620 {
		t.Errorf("read again: %+v at %+v", got, read[0].Spots)
	}

	// Opened again, it is there and is the one shown.
	o := openNetwork(t, netTopology)
	o.u.adoptDocuments(map[string]string{mapsKey: s.app.stateOf(mapsKey), plansKey: s.app.stateOf(plansKey)})
	q := &o.u.network.topo
	o.settle("the documents", func() bool { return q.adopted && q.pos != nil })
	if len(q.doc.Maps) != 2 || q.plans() != 1 || !q.planned() {
		t.Errorf("opened on %+v of %d", q.shown(), len(q.doc.Maps))
	}

	// Taken away, it is in no document.
	s.fromPanel(p, panelMore, &p.setup)
	s.push(&p.remove)
	s.push(&p.yes)
	s.kept()
	if p.planned() || len(readPlans(s.app.stateOf(plansKey))) != 0 {
		t.Errorf("taken away: %s", s.app.stateOf(plansKey))
	}
}

// A plan is shown as one: what its devices are, no word of any that would answer, and
// nothing that asks. A target it refers to is named as it is now.
func TestAPlanIsNotTakenForANetwork(t *testing.T) {
	s, p := openAPlan(t)
	want := map[string]mapState{"fw": mapPlanned, "sw": mapPlanned, "core": mapExisting, "ap": mapExisting}
	if got := p.states(); !maps.Equal(got, want) {
		t.Errorf("states %v", got)
	}
	s.wants("fw-lyon-01", "core", "10.20.0.11", s.u.tr.T("native.plan.word"))
	for _, said := range []string{s.u.tr.T("native.map.neverRead"), "answering"} {
		if strings.Contains(s.drawn(), said) {
			t.Errorf("a plan says %q", said)
		}
	}
	p.every.Choose(1)
	p.shown().Traffic, p.shown().Layers = true, []string{"vpn", "speed"}
	for range 5 {
		s.frame()
	}
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("asked %q", got)
	}
	if s.shows(&p.refresh) {
		t.Error("a plan offers to be read")
	}

	// Its cables make ways as those of a map, and nothing of it is a problem.
	if w := topology.WeakPoints(p.all, nil); len(w) == 0 {
		t.Error("the switch everything is on is no weak point")
	}
	s.fromPanel(p, panelLook, &p.relayout)
	if len(p.plan.of(p.shown().ID).back) != 1 {
		t.Error("laid out, which cannot be undone")
	}
}

func TestAPlanIsReadWithinBounds(t *testing.T) {
	long := strings.Repeat("x", 1000)
	raw := fmt.Sprintf(`{"p1":{"name":"A","w":800,"h":600,"group":"nonsense","shape":"cube","layers":["vpn"],"traffic":true,
		"spots":{"a":{"x":-9,"y":9000},"gone":{"x":1,"y":1}},
		"plan":{"made":5,"devices":[{"id":"a","name":"%s\u0007","kind":"spaceship","created":true},{"id":"a"},{"id":""},{"id":"b","kind":"switch","place":{"site":"Lyon\nParis"}}],
			"cables":[{"id":"c","a":"a","b":"b","media":"string"},{"id":"c","a":"a","b":"b"},{"id":"d","a":"a","b":"a"},{"id":"e","a":"a","b":"z"}]}},
		"p2":{"name":"no plan"},"x3":{"plan":{}},"p4":7,"p0":{"plan":{"made":1}}}`, long)
	list := readPlans(raw)
	if len(list) != 2 || list[0].ID != "p0" || list[1].ID != "p1" {
		t.Fatalf("%d plans: %+v", len(list), list)
	}
	m := list[1]
	a, b := m.Plan.device("a"), m.Plan.device("b")
	if len(m.Plan.Devices) != 2 || len([]rune(a.Name)) != app.MaxPlaceField || a.Kind != "" || a.Created || b.Place.Site != "Lyon Paris" {
		t.Errorf("devices %+v", m.Plan.Devices)
	}
	if len(m.Plan.Cables) != 1 || m.Plan.Cables[0].Media != "" {
		t.Errorf("cables %+v", m.Plan.Cables)
	}
	if m.Group != byNetwork || m.Shape != shapeOrganic || m.Layers != nil || m.Traffic || len(m.Spots) != 1 {
		t.Errorf("%+v", m)
	}
	for _, raw := range []string{"", "nonsense", "[]", "null", `{"p1":null}`} {
		if got := readPlans(raw); len(got) != 0 {
			t.Errorf("%q: %+v", raw, got)
		}
	}
	many := map[string]any{}
	for i := range maxPlans + 9 {
		many[fmt.Sprintf("p%03d", i)] = map[string]any{"plan": map[string]any{"made": i}}
	}
	b2, _ := json.Marshal(many)
	if got := readPlans(string(b2)); len(got) != maxPlans {
		t.Errorf("%d plans are read", len(got))
	}
}

func TestTheNextName(t *testing.T) {
	names := slices.Values([]string{"Switch 1", "switch 4", "sw-lyon-09", "sw-paris-2", "core"})
	for name, want := range map[string]string{"Switch": "Switch 5", "Router": "Router 1", "sw-lyon-09": "sw-lyon-10", "sw-lyon-02": "sw-lyon-10",
		"sw-paris-2": "sw-paris-3", "core": "core 1", "x-99": "x-100"} {
		if got := nextName(name, names); got != want {
			t.Errorf("after %q comes %q, not %q", name, got, want)
		}
	}
}

// A list is read as a spreadsheet writes it, with the names of its columns or without, in
// the window's language or in English.
func TestAPlanIsBegunFromAList(t *testing.T) {
	s, _ := openMap(t)
	s.app.book.Groups = []app.TargetGroup{{ID: "g1", Name: "Lyon"}}
	for name, c := range map[string]struct {
		text string
		want []planDevice
		left int
	}{
		"in the order it says": {text: "sw-1; switch; Lyon / 1 / Hall; 10.0.0.1; 20\n\n# a remark\nap-1;AP", want: []planDevice{
			{Name: "sw-1", Kind: "switch", Address: "10.0.0.1", VLAN: "20", Place: app.TargetPlace{Site: "Lyon", Floor: "1", Room: "Hall"}}, {Name: "ap-1", Kind: "ap"}}},
		"with its columns": {text: "\ufeffaddress,name,kind,group\n10.0.0.1,fw,Firewall,lyon\n,,,\n,,switch,\n", want: []planDevice{
			{Name: "fw", Kind: kindFirewall, Address: "10.0.0.1", Group: "g1"}}, left: 1},
		"pasted from a sheet": {text: "name\tkind\tnotes\n\"srv \"\"one\"\"\"\tserver\tby = the door\n", want: []planDevice{
			{Name: `srv "one"`, Kind: "host", Place: app.TargetPlace{Notes: "by = the door"}}}},
		"nothing": {text: "\n\n"},
	} {
		got, left := s.u.readPlanList(c.text)
		for i := range got {
			got[i].ID = ""
		}
		if !slices.Equal(got, c.want) || left != c.left {
			t.Errorf("%s: %+v, %d left; want %+v, %d", name, got, left, c.want, c.left)
		}
	}
	s.u.tr = inWords(t, "fr")
	if got, _ := s.u.readPlanList("nom;type;adresse\npare-feu;Pare-feu;10.0.0.9"); len(got) != 1 || got[0].Kind != kindFirewall || got[0].Address != "10.0.0.9" {
		t.Errorf("in French: %+v", got)
	}
	long := strings.Repeat("a;switch\n", maxPlanDevices+3)
	if got, left := s.u.readPlanList(long); len(got) != maxPlanDevices || left != 3 {
		t.Errorf("%d devices and %d left", len(got), left)
	}
}

// Begun from the map shown, a plan has its devices where they are: the targets referred to,
// the others in place, and nothing of the map changed.
func TestAPlanIsBegunFromAMap(t *testing.T) {
	s, p := openMap(t)
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && len(p.graph.Links) == 2 && !p.stale })
	before := s.kept()
	calls := len(s.app.netCalls())
	where := maps.Clone(p.shown().Spots)
	s.u.openNewPlan(s.gtx)
	s.frame()
	n := &p.plan.fresh
	if n.name.Text() != "Plan 1" {
		t.Errorf("proposed %q", n.name.Text())
	}
	n.from.Selected = planOfMap
	s.frame()
	s.push(&n.ok)
	for range 3 {
		s.frame()
	}
	m := p.shown()
	if m.Plan == nil || len(m.Plan.Devices) != 3 || len(m.Plan.Cables) != 2 || n.shown {
		t.Fatalf("begun as %+v", m.Plan)
	}
	of := map[string]*planDevice{}
	for i := range m.Plan.Devices {
		d := &m.Plan.Devices[i]
		of[p.planName(d)] = d
	}
	core, phone := of["core"], of["phone & co"]
	if core == nil || core.Target != "10.0.0.1" || core.Created || core.Name != "" || phone == nil || phone.Target != "" || !phone.There || phone.Kind != "phone" {
		t.Fatalf("the core %+v, the phone %+v", core, phone)
	}
	if q := m.Spots[core.ID]; q.X != where[coreNode].X || q.Y != where[coreNode].Y {
		t.Errorf("the core is at %+v, and was at %+v", q, where[coreNode])
	}
	for _, c := range m.Plan.Cables {
		if !c.There {
			t.Errorf("a cable that is there is planned: %+v", c)
		}
	}
	if after := s.kept(); marshalled(t, after.Maps[0]) != marshalled(t, before.Maps[0]) {
		t.Errorf("the map was %s\nand is %s", marshalled(t, before.Maps[0]), marshalled(t, after.Maps[0]))
	}
	if len(s.app.netCalls()) != calls {
		t.Error("a plan asked for something")
	}
}

// Targets are made of the devices that were ticked, once they were read: what is missing is
// said, nothing is written before the button, and the devices stay, as created. Nothing is
// asked of them, and nothing watched.
func TestTargetsAreCreatedFromAPlan(t *testing.T) {
	s, p := openAPlan(t)
	s.app.book.Groups = []app.TargetGroup{{ID: "g1", Name: "Lyon"}}
	n := p.shown().Plan
	n.Devices[0].Group = "g1"
	n.Devices = append(n.Devices, planDevice{ID: "x", Name: "same", Address: "10.0.0.5"}, planDevice{ID: "y", Name: "no address"})
	p.stale = true
	s.frame()
	listed := func() []string {
		var out []string
		for _, x := range s.app.book.List {
			out = append(out, x.Address)
		}
		return out
	}
	was := listed()

	s.u.openCreate(nil)
	s.frame()
	mk := &p.plan.making
	if len(mk.rows) != 5 {
		t.Fatalf("%d devices offered", len(mk.rows))
	}
	s.wants("fw-lyon-01", s.u.tr.T("native.plan.create.noAddress"), s.u.tr.T("native.plan.create.known"))
	if got := listed(); !slices.Equal(got, was) {
		t.Errorf("opening it made %v", got)
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if mk.shown || !slices.Equal(listed(), was) || p.shown().Plan.device("fw").Created {
		t.Fatal("cancelled, and something was made")
	}

	s.u.openCreate(nil)
	s.frame()
	row := func(id string) *planTargetRow {
		return mk.rows[slices.IndexFunc(mk.rows, func(r *planTargetRow) bool { return r.id == id })]
	}
	for text, key := range map[string]string{"": "noAddress", "not an address!": "badAddress", "10.20.0.1": "twice", "10.0.0.5": "known"} {
		row("sw").address.SetText(text)
		if why, _ := s.u.rowRefusal(row("sw")); why != s.u.tr.T("native.plan.create."+key) {
			t.Errorf("%q: %q", text, why)
		}
	}
	row("sw").address.SetText("10.20.0.12")
	row("y").on.Value = false
	mk.access.Choose(1)
	s.frame()
	s.frame()
	s.push(&row("x").link)
	if d := p.shown().Plan.device("x"); d.Target != "10.0.0.5" || d.Created || len(mk.rows) != 4 {
		t.Errorf("linked to the target there is: %+v", d)
	}
	s.push(&mk.ok)
	s.frame()
	if mk.shown {
		t.Fatal("not made")
	}
	if got := listed(); !slices.Equal(got, append(slices.Clone(was), "10.20.0.1", "10.20.0.12")) {
		t.Fatalf("the targets are %v", got)
	}
	fw := s.app.book.List[len(was)]
	if fw.Label != "fw-lyon-01" || s.app.book.Assignments["10.20.0.1"] != "g1" || s.app.book.Place("10.20.0.1").Site != "Lyon" || s.app.book.Asset("10.20.0.1") != "INV-7" {
		t.Errorf("the firewall is %+v, in %v at %+v", fw, s.app.book.Assignments, s.app.book.Place("10.20.0.1"))
	}
	s.settle("the plan again", func() bool { return p.states()["fw"] == mapCreated && p.states()["sw"] == mapCreated })
	if d := p.shown().Plan.device("sw"); d.Address != "10.20.0.12" || d.Target != "10.20.0.12" || d.Name != "sw-lyon-01" {
		t.Errorf("the switch is %+v", d)
	}
	if got := s.app.netCalls(); len(got) != 0 || len(s.app.checked)+len(s.app.bound)+len(s.app.detected) != 0 {
		t.Errorf("asked %q, checked %v, watched %v", got, s.app.checked, s.app.bound)
	}
	if readPlans(func() string { s.kept(); return s.app.stateOf(plansKey) }())[0].Plan.device("fw").Created != true {
		t.Error("it is not kept as created")
	}

	// Given another address in the Targets window, it is the same device.
	if err := s.app.book.Rename("10.20.0.12", "10.20.0.13"); err != nil {
		t.Fatal(err)
	}
	s.u.targetRenamed("10.20.0.12", "10.20.0.13")
	s.u.network.bookAt = s.u.network.bookAt.Add(-1e12)
	s.settle("its other address", func() bool {
		d := p.shown().Plan.device("sw")
		return d.Address == "10.20.0.13" && p.planState(d) == mapCreated
	})

	// Taken off the targets, it is planned again, with its address.
	s.app.mu.Lock()
	s.app.book = &app.TargetBook{List: slices.Clone(s.app.book.List[:len(was)])}
	s.app.mu.Unlock()
	s.u.network.bookAt = s.u.network.bookAt.Add(-1e12)
	s.settle("planned again", func() bool { return p.states()["fw"] == mapPlanned })
}

// Existing targets are put on a plan as references: neither the list nor their identifiers
// are touched, and one is on a plan once.
func TestTargetsArePutOnAPlan(t *testing.T) {
	s, p := openPlan(t)
	was := marshalled(t, s.app.book)
	s.u.openPick(topoPoint{300, 200})
	s.frame()
	k := &p.plan.picking
	k.on["10.0.0.1"], k.on["10.0.0.5"] = true, true
	s.frame()
	s.push(&k.ok)
	s.frame()
	n := p.shown().Plan
	if len(n.Devices) != 2 || n.Devices[0].Target != "10.0.0.1" || n.Devices[0].Created || k.shown {
		t.Fatalf("put %+v", n.Devices)
	}
	if got := marshalled(t, s.app.book); got != was {
		t.Errorf("the targets were %s\nand are %s", was, got)
	}
	s.wants("core")
	p.choose(chosen{node: n.Devices[0].ID})
	s.press(key.NameDeleteForward, 0)
	p.takeOff(chosen{node: n.Devices[0].ID})
	if got := marshalled(t, s.app.book); got != was {
		t.Error("taken off the plan, and off the targets")
	}
}

// A file of a plan says that it is one, in each of its forms, and names nobody in Anonymous
// Mode.
func TestAPlanIsExported(t *testing.T) {
	s, p := openAPlan(t)
	stamp := s.u.planStampWords()
	name, svg := s.exportAs(p, exportSVG, func(e *mapExport) { e.titled.Value = false })
	if name != "Lyon-plan.svg" || strings.Count(string(svg), ">"+stamp+"<") != 1 || strings.Contains(string(svg), "(MAC)") ||
		!strings.Contains(string(svg), ">Gi1/0/48</text>") || !strings.Contains(string(svg), `stroke-dasharray="3 3"`) {
		t.Errorf("%q, stamped %d times:\n%s", name, strings.Count(string(svg), stamp), svg)
	}
	if err := xml.Unmarshal(svg, new(struct{})); err != nil {
		t.Error(err)
	}
	name, draw := s.exportAs(p, exportDrawio, nil)
	if name != "Lyon-plan.drawio" || !strings.Contains(string(draw), stamp) || !strings.Contains(string(draw), `state="planned"`) || !strings.Contains(string(draw), `state="existing-target"`) {
		t.Errorf("%q:\n%s", name, draw)
	}
	if err := xml.Unmarshal(draw, new(struct{})); err != nil {
		t.Error(err)
	}
	table := func(b []byte) [][]string {
		rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(b, []byte("\ufeff")))).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "map")}
	s.u.files = fd
	name, data := s.exportAs(p, exportCSV, nil)
	rows := table(data)
	if name != "Lyon-plan-devices.csv" || len(rows) != 5 || rows[0][0] != "name" || rows[0][len(rows[0])-1] != "state" {
		t.Errorf("%q: %v", name, rows)
	}
	states := map[string]string{}
	for _, r := range rows[1:] {
		states[r[0]] = r[len(r)-1]
	}
	if !maps.Equal(states, map[string]string{"fw-lyon-01": "planned", "sw-lyon-01": "planned", "core": "existing-target", "ap-lyon-01": "in-place"}) {
		t.Errorf("states %v", states)
	}
	// What is written is what a plan is begun from.
	again, left := s.u.readPlanList(string(data))
	if len(again) != 4 || left != 0 || !slices.ContainsFunc(again, func(d planDevice) bool {
		return d.Name == "fw-lyon-01" && d.Kind == kindFirewall && d.Address == "10.20.0.1" && d.Place.Floor == "1" && d.Model == "100F" && d.Asset == "INV-7"
	}) {
		t.Errorf("read again: %+v", again)
	}
	cables := s.u.planCableTable()
	if len(cables) != 4 || !slices.ContainsFunc(cables, func(r []string) bool {
		return slices.Equal(r, []string{"fw-lyon-01", "port2", "sw-lyon-01", "Gi1/0/48", "copper", "planned", "20 m", "", ""})
	}) {
		t.Errorf("cables %v", cables)
	}

	s.u.anon.on = true
	s.frame()
	all := s.u.svgOf(s.u.th.C, "") + s.u.drawioOf() + fmt.Sprint(s.u.planDeviceTable(), s.u.planCableTable()) + s.drawn()
	for _, real := range []string{"fw-lyon-01", "10.20.0.1", "Fortinet", "over the door", "Lyon / 1", "INV-7"} {
		if strings.Contains(all, real) {
			t.Errorf("Anonymous Mode names %q", real)
		}
	}
}

// The assistant is told that it is a plan before anything of it, and given its real names.
func TestTheAssistantIsToldItIsAPlan(t *testing.T) {
	s, p := openAPlan(t)
	for of, want := range map[chosen][]string{
		{}:                      {"4 devices, 3 cables", "fw-lyon-01: planned, not there yet", "core: an existing target", "fw-lyon-01 port port2 <-> sw-lyon-01 port Gi1/0/48, copper, planned"},
		{node: "ap"}:            {"ap-lyon-01: in place already, and not a target", "sw-lyon-01 <-> ap-lyon-01, in place"},
		{link: cableKey("two")}: {"a cable:", "sw-lyon-01 <-> core, fibre, planned"},
	} {
		lines := s.u.planAsked(of, 40)
		text := strings.Join(lines, "\n")
		if lines[0] != planHead {
			t.Errorf("begins with %q", lines[0])
		}
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%+v: %q is not in\n%s", of, w, text)
			}
		}
	}
	if len(p.all.Nodes) != 4 {
		t.Errorf("%d devices", len(p.all.Nodes))
	}
}

// A plan is drawn by whoever arranges the maps and sees every target, and its targets made
// by an administrator; a server from before it keeps none, which is said and not found out.
func TestAPlanIsDrawnByWhoeverMay(t *testing.T) {
	s, p := openAPlan(t)
	p.editPlan("", func(m *netMap) { m.Plan.device("fw").VLAN = "20" }) // there is something to undo
	p.choose(chosen{node: "fw"})
	s.frame()
	shares := func(st *app.TeamState) { st.Shares = app.TeamShares() }
	in := func(st app.TeamState) {
		s.app.isAt(st)
		s.u.team.begun = true
		s.frame()
		s.frame()
	}
	for _, role := range []accounts.Role{accounts.Reader, accounts.Operator, accounts.Admin} {
		in(atServer(role, shares))
		may := role.Covers(accounts.Operator)
		if s.u.mayPlan() != may || s.shows(&p.plan.undo) != may {
			t.Errorf("%s draws: %v", role, s.u.mayPlan())
		}
		if got := s.shows(&p.plan.create); got != (role == accounts.Admin) {
			t.Errorf("%s makes targets: %v", role, got)
		}
		s.wants("fw-lyon-01")
	}
	in(atServer(accounts.Reader, shares))
	s.gtx.Execute(key.FocusCmd{Tag: p})
	s.frame()
	s.press(key.NameDeleteForward, 0)
	if len(p.shown().Plan.Devices) != 4 {
		t.Error("a reader took a device off")
	}

	// Somebody held to some groups reads.
	in(atServer(accounts.Operator, func(st *app.TeamState) { shares(st); st.Groups = []string{"g1"} }))
	if s.u.mayPlan() {
		t.Error("somebody held to a group draws")
	}

	in(atServer(accounts.Admin, nil))
	s.said = nil
	s.u.openNewPlan(s.gtx)
	s.settle("why", func() bool { return len(s.said) > 0 })
	if p.plan.fresh.shown || s.said[0] != s.u.reason(team.Earlier) {
		t.Errorf("on an earlier server: %q", s.said)
	}
}

// What somebody else drew is taken, and what was chosen and could be undone here goes.
func TestThePlansOfOthersAreFollowed(t *testing.T) {
	s, p := openAPlan(t)
	id := p.shown().ID
	p.editPlan("", func(m *netMap) { m.Plan.device("fw").Name = "fw" })
	s.frame()
	s.kept()
	theirs := readPlans(s.app.stateOf(plansKey))[0]
	theirs.Plan.Devices = append(slices.Clone(theirs.Plan.Devices[1:]), planDevice{ID: "new", Name: "srv-lyon-01", Kind: "host"})
	theirs.Spots["new"] = mapSpot{X: 100, Y: 100}
	text := marshalled(t, map[string]*netMap{id: theirs})
	_ = s.app.StateSave(plansKey, text)
	p.choose(chosen{node: "fw"})
	s.u.m.onEvent("team:documents", []string{plansKey})
	s.settle("theirs", func() bool { return p.shown().Plan.device("new") != nil && !p.stale })
	s.frame()
	s.wants("srv-lyon-01")
	if p.byID["fw"] != nil || p.selected == "fw" || len(p.plan.of(id).back) != 0 {
		t.Errorf("the firewall is still there: chosen %q, %d steps", p.selected, len(p.plan.of(id).back))
	}
	if !p.dirtyAt.IsZero() || s.app.stateOf(plansKey) != text {
		t.Error("it is written back")
	}
}

// One of the documents that cannot be written keeps nothing from the other, and is
// tried again.
func TestAPlanThatIsNotWrittenIsSaid(t *testing.T) {
	s, p := openAPlan(t)
	s.kept()
	p.editPlan("", func(m *netMap) { m.Plan.device("fw").Name = "fw" })
	p.doc.Every++
	w := p.newWrite()
	var wrote []string
	w.save(documentsBy(func(key, was, is string) error {
		if key == plansKey {
			return errors.New("the disk is full")
		}
		wrote = append(wrote, key)
		return nil
	}), mapDocs{})
	if !w.kept[docMaps] || w.kept[docPlans] || w.err == nil || !slices.Equal(wrote, []string{mapsKey}) {
		t.Errorf("%+v, wrote %v", w, wrote)
	}
	if p.kept(w); p.newWrite().docs[docPlans] != w.docs[docPlans] {
		t.Error("what was not written is taken as written")
	}
}

type documentsBy func(key, was, is string) error

func (f documentsBy) SaveDocument(key, was, is string) error { return f(key, was, is) }

// In the map's own window a plan is begun and drawn as in the tab, and its dialogs are
// there.
func TestAPlanIsDrawnInTheMapsWindow(t *testing.T) {
	w, p := besides(t)
	w.u.openNewPlan(w.g)
	w.asideFrame()
	w.frame()
	if !p.plan.fresh.shown {
		t.Fatal("the dialog is not open")
	}
	w.asidePress(key.NameEscape, 0)
	if w.asideFrame(); p.plan.fresh.shown || !w.u.aside.open || len(w.actions) != 0 {
		t.Fatalf("Escape: dialog open %v, window open %v, %v", p.plan.fresh.shown, w.u.aside.open, w.actions)
	}
	w.u.openNewPlan(w.g)
	w.asideFrame()
	w.asidePush(&p.plan.fresh.ok)
	w.asideFrame()
	if !p.planned() || p.plan.fresh.shown {
		t.Fatal("not begun")
	}
	w.asideFrame()
	w.asidePush(&p.toolButton(toolPlace, "router").click)
	at := f32.Pt(float32(w.size.X)/2, float32(w.size.Y)/2)
	for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
		w.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		w.asideFrame()
	}
	w.asideFrame()
	if n := p.shown().Plan; len(n.Devices) != 1 || n.Devices[0].Kind != "router" {
		t.Errorf("drawn: %+v", n.Devices)
	}
	w.asideFrame()
	w.asidePress("Z", key.ModShortcut)
	if n := p.shown().Plan; len(n.Devices) != 0 {
		t.Errorf("undone: %+v", n.Devices)
	}
}

// The documentation's way to a plan begins the first, and shows the last there is after
// that; F1 there explains the plans.
func TestTheDocumentationLeadsToAPlan(t *testing.T) {
	s, p := openMap(t)
	place := placeNamed("network/plan")
	place.open(s.u, "")
	s.frame()
	if !p.plan.fresh.shown {
		t.Fatal("no plan is begun")
	}
	p.plan.escape()
	s.u.showPlan(aPlan())
	drawn := p.shown()
	p.showMap(p.doc.Maps[0])
	s.frame()
	if at := s.u.placeNow(); at != "network/topology" {
		t.Errorf("on a map: %q", at)
	}
	place.open(s.u, "")
	s.frame()
	if at := s.u.placeNow(); p.shown() != drawn || p.plan.fresh.shown || at != "network/plan" {
		t.Errorf("on %q, at %q", p.shown().Name, at)
	}
}
