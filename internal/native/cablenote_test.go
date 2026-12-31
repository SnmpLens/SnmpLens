package native

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// openCables is the floor with its cabling read, and the link between two of its devices.
func openCables(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openFloor(t, floorPorts)
	s.withLayer(p, layers.Links)
	return s, p
}

// types has a field of the map written in, as if somebody typed the text.
func (s *shell) typesIn(ed *widget.Editor, text string) {
	s.t.Helper()
	s.gtx.Execute(key.FocusCmd{Tag: ed})
	s.frame()
	ed.SetText(text)
	s.frame()
	s.frame()
}

func (s *shell) cables() app.CableNotes {
	s.t.Helper()
	s.kept()
	return app.ReadCableNotes(s.app.stateOf(app.CablesKey))
}

// The type and the ID of a cable are written under its two ends, kept at one of its ports,
// and read from the other.
func TestACableIsDescribed(t *testing.T) {
	s, p := openCables(t)
	_, l := p.between(t, floorCore, floorB, "")
	s.clickLink(p, *l)
	n := &p.cables
	s.wants("Type and ID of the cable…")
	s.push(&n.edit)
	s.frame()
	if !n.open || !s.gtx.Focused(&n.id) {
		t.Fatalf("open %v, the ID to be typed %v", n.open, s.gtx.Focused(&n.id))
	}
	// Copper by what the ports say: no fibre is offered.
	s.wants("Cable ID", "Copper", "Cat 6A", "DAC")
	if d := s.drawn(); strings.Contains(d, "OM4") {
		t.Error("a type of fibre is offered for a copper cable")
	}
	s.typesIn(&n.id, "LY-C-0117")
	s.push(n.chips["Cat 6A"])
	if n.kind.Text() != "Cat 6A" {
		t.Errorf("the type pressed gives %q", n.kind.Text())
	}
	s.typesIn(&n.kind, "cat6")
	s.gtx.Execute(key.FocusCmd{Tag: &n.kind})
	s.frame()
	s.press(key.NameReturn, 0)
	if n.open {
		t.Error("Return leaves the entry open")
	}
	s.wants("LY-C-0117", "Cat 6")
	want := app.CableNote{Type: "Cat 6", ID: "LY-C-0117"}
	if got := s.cables(); len(got) != 1 || got["10.0.0.1|gi1/0/5"] != want {
		t.Errorf("kept: %v", got)
	}
	if strings.Contains(s.app.stateOf(mapsKey), "LY-C-0117") {
		t.Error("it is in the document of the maps, which an earlier version writes without it")
	}
	// Known by the other end alone, however it writes the port.
	p.doc.Cables = app.CableNotes{"10.0.0.3|gi0/1": want}
	p.cables.rev++
	if got := p.cableSaid(*l); got.CableNote != want {
		t.Errorf("by its other end: %+v", got)
	}

	// Emptied, nothing is kept. Escape ends the entry too, and what was typed stays.
	s.push(&n.edit)
	s.typesIn(&n.id, "")
	s.typesIn(&n.kind, "")
	s.gtx.Execute(key.FocusCmd{Tag: &n.kind})
	s.frame()
	s.press(key.NameEscape, 0)
	if n.open || p.link == "" {
		t.Errorf("Escape: open %v, link %q", n.open, p.link)
	}
	if got := s.cables(); len(got) != 0 {
		t.Errorf("nothing is said, and this is kept: %v", got)
	}
	s.wants("Type and ID of the cable…")
}

// What somebody else says of a cable that is being described is taken, and the entry goes
// with the link.
func TestACableDescribedByTwo(t *testing.T) {
	s, p := openCables(t)
	_, l := p.between(t, floorCore, floorB, "")
	s.clickLink(p, *l)
	n := &p.cables
	s.push(&n.edit)
	s.typesIn(&n.id, "MINE")
	s.kept()
	s.app.StateSave(app.CablesKey, `{"10.0.0.1|gi1/0/5":{"id":"THEIRS","type":"Cat 7"}}`)
	s.u.docsArrived(map[string]bool{app.CablesKey: true})
	s.settle("what they said", func() bool { return n.id.Text() == "THEIRS" && n.kind.Text() == "Cat 7" })
	if got := s.cables()["10.0.0.1|gi1/0/5"]; got.ID != "THEIRS" {
		t.Errorf("written back: %+v", got)
	}
	_, other := p.between(t, floorA, floorB, "")
	p.choose(chosen{link: linkKey(*other)})
	s.frame()
	s.frame()
	if n.open || p.cableSaid(*other).ID != "" {
		t.Errorf("on another link: open %v, %+v", n.open, p.cableSaid(*other))
	}
}

// A type its ports contradict and an ID given twice are said, on the cable and in the list,
// and nothing is refused.
func TestWhatGoesAgainstACable(t *testing.T) {
	s, p := openCables(t)
	_, fibre := p.between(t, floorCore, floorA, "Te1/1/1")
	_, copper := p.between(t, floorCore, floorB, "")
	_, second := p.between(t, floorCore, floorRouter, "")
	for l, n := range map[*topology.Link]app.CableNote{fibre: {Type: "OS2", ID: "LY-1"}, copper: {Type: "OM4", ID: "LY-2"}, second: {ID: "ly-2"}} {
		if !s.u.sayCable(n, p.cableEnds(*l)...) {
			t.Fatal("refused")
		}
	}
	for l, want := range map[*topology.Link]string{fibre: "SFP-10G-SR is for multimode fibre", copper: "The ports say copper"} {
		p.choose(chosen{link: linkKey(*l)})
		s.frame()
		s.frame()
		s.wants(want)
	}
	p.choose(chosen{link: linkKey(*copper)})
	s.frame()
	s.frame()
	s.wants("Also the ID of core Gi1/0/1 — rtr Gi0/0/1")
	p.choose(chosen{})
	p.openBoard(boardLayers)
	s.frame()
	s.frame()
	s.wants("3 of 6 have an ID", "OS2 · LY-1 · SFP-10G-SR is for multimode fibre", "no ID")
	if d := s.drawn(); strings.Contains(d, "Nothing wrong with the links") {
		t.Error("the list says that all is well")
	}
	// It is no fault of the network's: nothing is counted, nor put to the assistant.
	for _, l := range []*topology.Link{fibre, second} {
		if f := s.u.faultsOf(l); slices.ContainsFunc(f, func(f linkFault) bool { return strings.Contains(f.word, "ID") || strings.Contains(f.word, "fibre") }) {
			t.Errorf("taken for a fault of the link: %+v", f)
		}
	}
	if said := strings.Join(s.u.linkAsked(fibre, true), "\n"); !strings.Contains(said, "OS2") || !strings.Contains(said, "cable ID LY-1") {
		t.Errorf("the assistant is given\n%s", said)
	}
}

// A type somebody wrote is offered on the next cable, and not letter by letter as it is
// written.
func TestATypeOfTheirOwnIsOffered(t *testing.T) {
	s, p := openCables(t)
	_, l := p.between(t, floorCore, floorA, "Te1/1/1")
	p.choose(chosen{link: linkKey(*l)})
	s.frame()
	n := &p.cables
	s.push(&n.edit)
	s.typesIn(&n.kind, "MPO-12 trunk")
	if d := s.drawn(); strings.Contains(d, "Yours") {
		t.Error("the type that is being written is offered")
	}
	_, l = p.between(t, floorCore, floorA, "Te1/1/2")
	p.choose(chosen{link: linkKey(*l)})
	s.frame()
	s.frame()
	s.push(&n.edit)
	s.frame()
	s.wants("Yours", "MPO-12 trunk", "Single-mode", "OS2")
	s.push(n.chips["MPO-12 trunk"])
	if got := p.cableSaid(*l); got.Type != "MPO-12 trunk" || got.against != nil {
		t.Errorf("%+v", got)
	}
}

// A cable is found by its ID, from its beginning first, and Return goes from one to the
// next.
func TestACableIsFoundByItsID(t *testing.T) {
	s, p := openCables(t)
	_, a := p.between(t, floorCore, floorB, "")
	_, b := p.between(t, floorCore, floorRouter, "")
	_, c := p.between(t, floorA, floorB, "")
	s.u.sayCable(app.CableNote{ID: "LY-F-02"}, p.cableEnds(*a)...)
	s.u.sayCable(app.CableNote{ID: "F-021", Type: "Cat 6"}, p.cableEnds(*b)...)
	s.u.sayCable(app.CableNote{ID: "LY-9"}, p.cableEnds(*c)...)
	p.find.SetText("f-02")
	s.frame()
	s.frame()
	s.wants("LY-F-02", "F-021", "core Gi1/0/1 — rtr Gi0/0/1")
	if found := s.u.cablesFound(); len(found) != 2 || linkKey(*found[0]) != linkKey(*b) {
		t.Fatalf("found %d", len(found))
	}
	s.gtx.Execute(key.FocusCmd{Tag: &p.find})
	s.frame()
	for _, want := range []*topology.Link{b, a, b} {
		if s.press(key.NameReturn, 0); p.link != linkKey(*want) {
			t.Errorf("Return goes to %q, not %q", p.link, linkKey(*want))
		}
	}
	p.choose(chosen{})
	s.frame()
	s.push(p.cables.rows[linkKey(*a)])
	if p.link != linkKey(*a) {
		t.Errorf("pressed, it goes to %q", p.link)
	}
	// Nothing is found by an ID that is hidden.
	s.u.anon.on = true
	if len(s.u.cablesFound()) != 0 {
		t.Error("found in Anonymous Mode by an ID it hides")
	}
}

// In Anonymous Mode no ID is drawn nor exported.
func TestACablesIDIsHidden(t *testing.T) {
	s, p := openCables(t)
	_, l := p.between(t, floorCore, floorB, "")
	s.u.sayCable(app.CableNote{Type: "Cat 6A", ID: "LY-C-0117"}, p.cableEnds(*l)...)
	s.clickLink(p, *l)
	s.frame()
	out := func() string {
		return s.drawn() + s.u.svgOf(s.u.th.C, "") + s.u.drawioOf() + fmt.Sprint(s.u.linkTable())
	}
	if n := strings.Count(out(), "LY-C-0117"); n < 4 {
		t.Errorf("drawn and exported %d times", n)
	}
	s.u.anon.on = true
	s.frame()
	s.frame()
	if all := out(); strings.Contains(all, "LY-C-0117") || !strings.Contains(all, "Cat 6A") {
		t.Error("the ID is shown, or the type is not")
	}
	s.push(&p.cables.edit)
	s.frame()
	if p.cables.id.Mask == 0 {
		t.Error("the ID can be read in its field")
	}
}

// Links that work as one have one text, with the IDs of two of them.
func TestWhatIsWrittenOnAnAggregate(t *testing.T) {
	s, p := openCables(t)
	i, a := p.between(t, floorCore, floorA, "Te1/1/1")
	j, b := p.between(t, floorCore, floorA, "Te1/1/2")
	s.u.sayCable(app.CableNote{Type: "OM4", ID: "A-1"}, p.cableEnds(*a)...)
	s.u.sayCable(app.CableNote{Type: "OM4", ID: "A-2"}, p.cableEnds(*b)...)
	notes := p.notesDrawn()
	if n, other := notes[min(i, j)], notes[max(i, j)]; n.Type != "OM4" || n.ID != "A-1, A-2" && n.ID != "A-2, A-1" || other != (app.CableNote{}) {
		t.Errorf("%+v", notes)
	}
	s.u.sayCable(app.CableNote{Type: "OM3"}, p.cableEnds(*b)...)
	if n := p.notesDrawn()[min(i, j)]; n != (app.CableNote{ID: "A-1"}) {
		t.Errorf("of two types: %+v", n)
	}
	// Without the layer nothing is written.
	p.setLayer(layers.Links, false)
	s.settle("the layer off", func() bool { return !p.stale })
	if n := p.notesDrawn(); n != nil {
		t.Errorf("with the layer off: %+v", n)
	}
}

// An operator writes, a reader reads, and a server that would not keep it is said.
func TestWhoDescribesTheCables(t *testing.T) {
	s, p := openCables(t)
	_, l := p.between(t, floorCore, floorB, "")
	_, none := p.between(t, floorCore, floorRouter, "")
	s.u.sayCable(app.CableNote{ID: "LY-1"}, p.cableEnds(*l)...)
	in := func(role accounts.Role, set func(*app.TeamState)) {
		s.app.isAt(atServer(role, set))
		s.u.team.begun = true
		s.frame()
		s.frame()
	}
	keeps := func(st *app.TeamState) { st.Shares = app.TeamShares() }
	s.clickLink(p, *l)
	for _, role := range []accounts.Role{accounts.Reader, accounts.Operator} {
		in(role, keeps)
		s.wants("LY-1")
		if may := role.Covers(accounts.Operator); s.shows(&p.cables.edit) != may || s.u.mayCables() != may {
			t.Errorf("%s: describes %v", role, s.shows(&p.cables.edit))
		}
	}
	in(accounts.Reader, keeps)
	p.choose(chosen{link: linkKey(*none)})
	s.frame()
	if d := s.drawn(); strings.Contains(d, "Type and ID of the cable…") {
		t.Error("a reader is offered to describe one")
	}
	in(accounts.Operator, nil) // an earlier server
	if s.shows(&p.cables.edit) || s.u.mayCables() {
		t.Error("described to a server that does not keep it")
	}
	s.wants("Type and ID of the cable…")
}

// A target whose address changes keeps what is said of its cables.
func TestTheCablesFollowATarget(t *testing.T) {
	s, p := openCables(t)
	_, l := p.between(t, floorCore, floorB, "")
	s.u.sayCable(app.CableNote{ID: "LY-1"}, p.cableEnds(*l)...)
	s.u.targetRenamed("10.0.0.1", "10.0.0.77")
	if got := s.cables(); got["10.0.0.77|gi1/0/5"].ID != "LY-1" || len(got) != 1 {
		t.Errorf("%v", got)
	}
}

// The list of whoever laid the cables, in the order it is in or by its columns. What
// becomes of each line is said before anything is written.
func TestTheCablesAreImported(t *testing.T) {
	s, p := openCables(t)
	_, l := p.between(t, floorCore, floorB, "")
	s.u.sayCable(app.CableNote{Type: "Cat 6", ID: "OLD"}, p.cableEnds(*l)...)
	fates := func(text string) string {
		t.Helper()
		lines, left, _ := s.u.readCableList(text)
		var out []string
		for _, l := range lines {
			out = append(out, fmt.Sprintf("%s %s %s/%s:%d", l.device, l.port, l.say.Type, l.say.ID, l.fate))
		}
		slices.Sort(out)
		return strings.Join(append(out, fmt.Sprint(left)), "\n")
	}
	f := func(line string, fate cableFate) string { return fmt.Sprintf("%s:%d", line, fate) }
	for what, c := range map[string]struct {
		text string
		want []string
	}{
		"in the order it says": {"core; GigabitEthernet1/0/5; LY-1; cat6a\n\n# a remark\nCORE;Gi1/0/1;LY-2\n10.0.0.2;26;;om4\nnobody;Gi1;LY-3\ncore;;LY-4\ncore;Gi1/0/1;",
			[]string{f("10.0.0.2 26 OM4/", cableNew), f("CORE Gi1/0/1 /LY-2", cableNew), f("core GigabitEthernet1/0/5 Cat 6A/LY-1", cableReplaces), f("nobody Gi1 /LY-3", cableUnknown), "2"}},
		"with its columns": {"Cable ID,Switch,Interface,Length\nLY-1,sw-b,Gi0/1,20 m\nLY-7,sw-b,Gi0/48,",
			[]string{f("sw-b Gi0/1 Cat 6/LY-1", cableReplaces), f("sw-b Gi0/48 /LY-7", cableLater), "0"}},
		"the same cable twice": {"core;Gi1/0/1;LY-2;\nrtr;Gi0/0/1;LY-2\nrtr;Gi0/0/1;LY-5\ncore;Gi1/0/5;OLD;Cat 6",
			[]string{f("core Gi1/0/1 /LY-2", cableNew), f("core Gi1/0/5 Cat 6/OLD", cableSame), f("rtr Gi0/0/1 /LY-2", cableSame), f("rtr Gi0/0/1 /LY-5", cableTwice), "0"}},
		"by its other end": {"from\tfrom_port\tto\tto_port\ttype\tcable_type\tcable_id\nsomebody\tx1\tsw-b\tGi0/2\tlink\tCat 6\tLY-8",
			[]string{f("sw-b Gi0/2 Cat 6/LY-8", cableNew), "0"}},
	} {
		if got := fates(c.text); got != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n%s\nand not\n%s", what, got, strings.Join(c.want, "\n"))
		}
	}
	// A column whose name says nothing here is told of, unless there is nothing to miss.
	for text, want := range map[string]string{"device;port;number;type\ncore;Gi1/0/1;LY-2;OM4": "number", "device;port;id;type;length\ncore;Gi1/0/1;LY-2;OM4;3 m": "", "core;Gi1/0/1;LY-2;OM4": ""} {
		if _, _, unread := s.u.readCableList(text); strings.Join(unread, ", ") != want {
			t.Errorf("%q: not read %q", text, unread)
		}
	}
	// Two targets of one name.
	s.u.network.book.List = append(s.u.network.book.List, app.Target{Address: "10.9.9.1", Label: "twin"}, app.Target{Address: "10.9.9.2", Label: "twin"})
	if got := fates("twin;Gi1;X"); got != f("twin Gi1 /X", cableSeveral)+"\n0" {
		t.Errorf("a name two have: %s", got)
	}
	s.u.tr = inWords(t, "fr")
	if got := fates("port;équipement;identifiant du câble\nGi1/0/1;core;LY-2"); got != f("core Gi1/0/1 /LY-2", cableNew)+"\n0" {
		t.Errorf("in French: %s", got)
	}
}

func TestTheImportWritesWhatItSaid(t *testing.T) {
	s, p := openCables(t)
	p.openBoard(boardLayers)
	s.frame()
	i := &p.cables.bringing
	s.push(&i.open)
	s.frame()
	if !i.shown || !p.modal() {
		t.Fatal("the dialog is not open")
	}
	at := filepath.Join(t.TempDir(), "cables.csv")
	if err := os.WriteFile(at, []byte("core;Gi1/0/5;LY-1;cat6a\nsw-b;Gi0/48;LY-7\nnobody;Gi1;LY-3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.u.files = &fakeDialogs{picked: []string{at}}
	s.push(&i.file)
	s.settle("the file", func() bool { return len(i.lines) == 3 })
	s.frame()
	s.wants("3 cables read", "No device of this name", "Found on the map", "No link there yet: kept for later", "Import 2 cables")
	if len(p.doc.Cables) != 0 {
		t.Error("written before anybody agreed")
	}
	s.push(&i.ok)
	want := app.CableNotes{"10.0.0.1|gi1/0/5": {Type: "Cat 6A", ID: "LY-1"}, "10.0.0.3|gi0/48": {ID: "LY-7"}}
	if got := s.cables(); fmt.Sprint(got) != fmt.Sprint(want) || i.shown {
		t.Errorf("%v, still open %v", got, i.shown)
	}
	// Its own export, filled in, is a list of the same kind.
	var rows []string
	for _, r := range s.u.linkTable() {
		if r[0] == "core" && r[3] == "Gi0/0/1" || r[2] == "core" && r[1] == "Gi0/0/1" {
			r[14] = "LY-9"
		}
		rows = append(rows, strings.Join(r, ","))
	}
	lines, left, unread := s.u.readCableList(strings.Join(rows, "\n"))
	count := map[cableFate]int{}
	for _, l := range lines {
		count[l.fate]++
	}
	if left != 4 || len(unread) != 0 || count[cableNew] != 1 || count[cableSame] != 1 || len(lines) != 2 {
		t.Errorf("%d left out, %v", left, count)
	}
	// Escape closes it.
	s.push(&i.open)
	s.frame()
	s.press(key.NameEscape, 0)
	if i.shown {
		t.Error("Escape leaves it open")
	}
}

// On a plan the same is said of a cable that is not there yet. A type says what it is made
// of, and what was written goes to the ports of the targets that are made.
func TestThePlannedCablesAreDescribed(t *testing.T) {
	s, p := openAPlan(t)
	p.choose(chosen{link: cableKey("two")})
	s.frame()
	f := &p.plan.form
	s.typesIn(&f.cableID, "LY-F-0024")
	s.gtx.Execute(key.FocusCmd{Tag: &f.cableType})
	s.frame()
	s.frame()
	s.wants("Multimode", "OM4")
	s.push(p.cables.chips["OM4"])
	c := p.shown().Plan.cable("two")
	if c.CableType != "OM4" || c.CableID != "LY-F-0024" || c.Media != "fibre" {
		t.Errorf("%+v", *c)
	}
	p.choose(chosen{link: cableKey("three")})
	s.frame()
	s.typesIn(&f.cableType, "cat 6a")
	if c = p.shown().Plan.cable("three"); c.CableType != "Cat 6A" || c.Media != "copper" {
		t.Errorf("typed: %+v", *c)
	}
	// What contradicts it is said.
	p.editPlan("", func(m *netMap) { m.Plan.cable("three").Media = "fibre" })
	s.frame()
	s.frame()
	s.wants("Cat 6A is a copper cable")
	s.wants("OM4 · LY-F-0024") // on the sheet
	all := fmt.Sprint(s.u.planCableTable())
	if !strings.Contains(all, "cable_type cable_id") || !strings.Contains(all, "OM4 LY-F-0024") {
		t.Errorf("exported: %s", all)
	}
	if said := s.u.planCableSaid(p.shown().Plan.cable("two")); !strings.Contains(said, "OM4, cable ID LY-F-0024") {
		t.Errorf("the assistant is given %q", said)
	}

	p.editPlan("", func(m *netMap) {
		m.Plan.cable("one").SayOf(app.CableNote{Type: "Cat 6A", ID: "LY-C-1"})
		m.Plan.cable("two").APort = "Te1/1/1"
	})
	s.frame()
	s.u.openCreate([]string{"sw"})
	s.frame()
	s.push(&p.plan.making.ok)
	s.settle("the target", func() bool { return p.shown().Plan.device("sw").Created })
	want := app.CableNotes{"10.20.0.11|gi1/0/48": {Type: "Cat 6A", ID: "LY-C-1"}, "10.20.0.11|te1/1/1": {Type: "OM4", ID: "LY-F-0024"}}
	if got := s.cables(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("on the ports: %v", got)
	}
}
