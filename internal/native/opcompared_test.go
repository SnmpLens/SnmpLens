package native

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// portSaid is what a device says of a port.
type portSaid struct {
	name  string
	state int64
	alias string
}

func portsWalk(ports map[string]portSaid, addrs bool) []*snmp.Result {
	var vbs []*snmp.Result
	add := func(col mib.TableColumn, inst string, v any) {
		vbs = append(vbs, &snmp.Result{Oid: "." + col.Oid + "." + inst, Type: col.WireType, Value: v})
	}
	insts := make([]string, 0, len(ports))
	for i := range ports {
		insts = append(insts, i)
	}
	slices.Sort(insts)
	for _, i := range insts {
		add(exampleInfo.Columns[1], i, ports[i].name)
	}
	for _, i := range insts {
		add(exampleInfo.Columns[2], i, ports[i].state)
	}
	for _, i := range insts {
		add(exampleXInfo.Columns[0], i, ports[i].alias)
	}
	for _, i := range insts {
		add(exampleXInfo.Columns[1], i, int64(len(vbs))*1000+int64(len(ports)))
	}
	if addrs {
		add(addrInfo.Columns[0], "5", int64(1))
	}
	return vbs
}

// walkSeveral has three devices walked: two of one model, the second with a port that is
// down, one of a maker that calls its ports otherwise and has a table more; and a fourth
// that is silent.
func walkSeveral(s *shell) *opShown {
	s.t.Helper()
	ops := &s.app.fakeOps
	ops.otherTables = []mib.TableInfo{exampleXInfo, addrInfo}
	ops.reply = func(op app.Operation) (app.Ran, bool) {
		if op.Kind != app.OpWalk {
			return app.Ran{}, false
		}
		ran := app.Ran{}
		for target, vbs := range map[string][]*snmp.Result{
			"10.0.0.1": portsWalk(map[string]portSaid{"1": {"Gi1", 1, "core"}, "2": {"Gi2", 1, ""}, "3": {"Gi3", 1, ""}}, false),
			"10.0.0.2": portsWalk(map[string]portSaid{"2": {"Gi1", 1, "core"}, "3": {"Gi2", 2, "desk"}, "4": {"Gi4", 1, ""}}, false),
			"10.0.0.3": portsWalk(map[string]portSaid{"1": {"a", 1, "core"}, "2": {"b", 2, ""}}, true),
			"10.0.0.4": nil,
		} {
			r := &snmp.BulkResult{Target: target, Error: "request timeout"}
			if vbs != nil {
				r.Error, r.Result = "", &snmp.Result{Oid: op.OID, Type: "WalkResponse", Value: vbs}
			}
			ran.Results = append(ran.Results, r)
		}
		slices.SortFunc(ran.Results, func(a, b *snmp.BulkResult) int { return strings.Compare(a.Target, b.Target) })
		for _, r := range ran.Results {
			ran.Targets = append(ran.Targets, r.Target)
		}
		return ran, true
	}
	sh := s.send(opWalk, "1.3.6.1.4.1.99999")
	pickView(s, viewInstance)
	return sh
}

// tickDevice ticks one in the list, or the other way round.
func tickDevice(s *shell, target string) {
	s.t.Helper()
	s.listDevices()
	s.tick(&s.u.ops.bar.devices.line(target).tick)
	s.frame()
}

// said is each row of the list of the comparison: a name, and what differs.
func (d *devicesCompared) said(u *ui) []string {
	m := d.listModel(u)
	var out []string
	for _, r := range d.list.Rows() {
		out = append(out, m.Text(r, 0)+": "+m.Text(r, len(m.Columns)-1))
	}
	return out
}

// The devices are searched by their name and their address; Enter looks at the first found.
func TestTheDevicesOfAWalkAreSearched(t *testing.T) {
	s := newShell(t, 1400)
	sh := walkSeveral(s)
	b := &s.u.ops.bar
	s.listDevices()
	if !s.gtx.Focused(&b.devices.find) {
		t.Error("the search does not have the keyboard")
	}
	if at := s.u.answersFound(sh); len(at) != 4 {
		t.Errorf("with nothing typed, %v", at)
	}
	b.devices.find.SetText("0.0.3")
	s.frame()
	if at := s.u.answersFound(sh); !slices.Equal(at, []int{2}) {
		t.Fatalf("found %v", at)
	}
	s.press(key.NameReturn, 0)
	s.frame()
	if sh.at != 2 || sh.across != acrossOne || b.shows(panelDevices) {
		t.Errorf("on %v, %d, the list open %v", sh.across, sh.at, b.shows(panelDevices))
	}
	s.listDevices()
	if b.devices.find.Text() != "" {
		t.Error("opened again on the last search")
	}
}

// Two devices ticked are compared: what differs first, what is the same left out until
// asked, and a counter never a difference. The next walk is compared the same way.
func TestTwoDevicesTickedAreCompared(t *testing.T) {
	s := newShell(t, 1400)
	sh := walkSeveral(s)
	tickDevice(s, "10.0.0.1")
	if sh.across != acrossOne || sh.at != 0 {
		t.Errorf("one ticked: %v, %d", sh.across, sh.at)
	}
	tickDevice(s, "10.0.0.2")
	if sh.across != acrossPicked {
		t.Fatalf("two ticked: %v", sh.across)
	}
	s.u.ops.bar.pop.Close()
	s.frame()
	s.frame()
	d := &s.u.ops.compared
	// Gi1 is 1 on one and 2 on the other: they are the same port all the same.
	if want := []string{"Gi2: 2", "Gi3: 1 of 2 devices", "Gi4: 1 of 2 devices", "Gi1: ="}; !d.byName || !slices.Equal(d.said(s.u), want) {
		t.Fatalf("by name %v, compared as %q", d.byName, d.said(s.u))
	}
	lines := func() []string {
		var out []string
		for _, l := range d.lines {
			if !l.title {
				out = append(out, l.name+" "+l.cells[0].raw+"/"+l.cells[1].raw)
			}
		}
		return out
	}
	if got := lines(); !slices.Equal(got, []string{"exState 1/2", "exAlias /desk"}) {
		t.Errorf("of Gi2: %q", got)
	}
	s.wants("3 of 4 differ", "Show everything (+2)")
	said := &screenSaid{}
	s.u.lookedAtSaid(said, sh)
	if got := strings.Join(said.lines, "\n"); !strings.Contains(got, "2 devices compared: 10.0.0.1, 10.0.0.2") || !strings.Contains(got, "its row Gi2, with 2 objects that differ") {
		t.Errorf("an agent is told %q", got)
	}
	s.tick(&s.u.ops.same)
	s.frame()
	if got := lines(); len(got) != 4 {
		t.Errorf("all of Gi2: %q", got)
	}

	// Matched by their index, the ports are others.
	s.u.ops.bar.show(panelRead)
	s.frame()
	s.tick(&s.u.ops.byIndex)
	s.u.ops.bar.pop.Close()
	s.frame()
	if want := []string{"Gi3: 2", "Gi2: 1", "Gi1: 1 of 2 devices", "Gi4: 1 of 2 devices"}; d.byName || !slices.Equal(d.said(s.u), want) {
		t.Errorf("by index: by name %v, %q", d.byName, d.said(s.u))
	}
	s.u.ops.byIndex.Value = false

	s.send(opWalk, "1.3.6.1.4.1.99999")
	if got := s.u.ops.shown; got.across != acrossPicked || len(got.pickedAt()) != 2 {
		t.Errorf("the next walk is looked at as %v", got.across)
	}
	tickDevice(s, "10.0.0.2")
	if got := s.u.ops.shown; got.across != acrossOne || got.at != 0 {
		t.Errorf("unticked: %v, %d", got.across, got.at)
	}
}

// Where the makers call their ports otherwise, the index puts them together, and their
// names, which cannot be the same, are no difference.
func TestTwoMakersAreComparedByIndex(t *testing.T) {
	s := newShell(t, 1400)
	walkSeveral(s)
	s.u.pick([]string{"10.0.0.1", "10.0.0.3"})
	s.frame()
	s.frame()
	d := &s.u.ops.compared
	if want := []string{"Gi2: 1", "Gi3: 1 of 2 devices", "Gi1: ="}; d.byName || !slices.Equal(d.said(s.u), want) {
		t.Fatalf("by name %v, %q", d.byName, d.said(s.u))
	}
	if r, _ := d.chosen(); r.also != "b" {
		t.Errorf("the other device's name for it is not said: %+v", r)
	}
}

// The tables every device has come first; the others are after them, and are still to be
// looked at.
func TestTheTablesEveryDeviceHasComeFirst(t *testing.T) {
	s := newShell(t, 1400)
	sh := walkSeveral(s)
	names := func() (out []string, partly int) {
		list, partly := sh.tablesListed()
		for _, t := range list {
			out = append(out, t.info.Name+" "+sh.rowsOfTable(t))
		}
		return out, partly
	}
	s.u.pick([]string{"10.0.0.1", "10.0.0.2"})
	if got, partly := names(); partly != -1 || !slices.Equal(got, []string{"exampleTable 3 / 3", "exampleXTable 3 / 3"}) {
		t.Errorf("one model: %q, %d", got, partly)
	}
	s.u.pick([]string{"10.0.0.1", "10.0.0.3"})
	if got, partly := names(); partly != 2 || !slices.Equal(got, []string{"exampleTable 3 / 2", "exampleXTable 3 / 2", "addrTable 0 / 1"}) {
		t.Errorf("two makers: %q, %d", got, partly)
	}
	s.lookAt(addrInfo.Oid)
	d := &s.u.ops.compared
	if sh.table.info.Name != "addrTable" || len(d.rows) != 1 || d.rows[0].missing != 1 {
		t.Errorf("on %s, %+v", sh.table.info.Name, d.rows)
	}
}

// The table has the rows of all of them, whoever's a row is: its menu, its pencil and what
// a cell is pressed for are of that device.
func TestTheTableHasTheRowsOfAllOfThem(t *testing.T) {
	s := newShell(t, 1400)
	sh := walkSeveral(s)
	s.u.pick([]string{"10.0.0.1", "10.0.0.2", "10.0.0.3"})
	sh.view = viewTable
	s.frame()
	s.frame()
	d := &s.u.ops.compared
	if len(d.joined) != 8 || d.merged.Shown() != 8 {
		t.Fatalf("%d rows, %d shown", len(d.joined), d.merged.Shown())
	}
	d.merged.Search.SetText("10.0.0.3")
	s.frame()
	s.frame()
	rows := d.merged.Rows()
	if len(rows) != 2 || d.joined[rows[1]] != (joinedRow{2, 1}) {
		t.Fatalf("those of the third: %v", rows)
	}
	grid := d.grid(s.u, sh)
	if len(grid) != 3 || grid[0][0] != "Device" || grid[2][0] != "10.0.0.3" || !slices.Contains(grid[2], "b") {
		t.Errorf("for a file: %q", grid)
	}
	state := 1 + len(sh.table.indexTitles("")) + 2 // after the device and the index
	if got := d.mergedModel(s.u, sh.table).Text(rows[1], state); got != "2" {
		t.Fatalf("under the state, %q", got)
	}
	s.u.writeOrUseCell(d.cards[2], sh.table, 1, state-1, conceptCell{oid: "." + exampleTable + ".1.3.2", raw: "2"})
	if w := &s.u.ops.writing; w.to == nil || w.to.card.res.Target != "10.0.0.3" || w.to.oid != exampleTable+".1.3.2" || w.to.of != "b" {
		t.Errorf("written to %+v", w.to)
	}
}

// Side by side, an OID a line: how far apart two numbers are, and what one device has not.
func TestTheValuesAreComparedByOID(t *testing.T) {
	s := newShell(t, 1400)
	sh := walkSeveral(s)
	s.u.pick([]string{"10.0.0.1", "10.0.0.2"})
	sh.view = viewRaw
	s.frame()
	s.frame()
	d := &s.u.ops.compared
	of := func(oid string) (valueRow, bool) {
		i := slices.IndexFunc(d.values, func(r valueRow) bool { return r.oid == "."+oid })
		if i < 0 {
			return valueRow{}, false
		}
		return d.values[i], true
	}
	if r, ok := of(exampleTable + ".1.3.3"); !ok || !r.apart || !r.numbers || r.delta != 1 || r.pc != 100 {
		t.Errorf("a state apart: %+v", r)
	}
	if r, ok := of(exampleTable + ".1.3.1"); !ok || !r.apart || r.in[1] != -1 || r.numbers {
		t.Errorf("a port one of them has not: %+v", r)
	}
	if _, ok := of(exampleTable + ".1.3.2"); ok {
		t.Error("the same on both, and shown")
	}
	if _, ok := of(exampleXInfo.Columns[1].Oid + ".2"); ok {
		t.Error("a counter is a difference")
	}
	n, left := len(d.values), d.left
	s.tick(&s.u.ops.same)
	s.frame()
	if left == 0 || len(d.values) != n+left {
		t.Errorf("%d differ and %d are left out, of %d", n, left, len(d.values))
	}
}

// Ticked by hundreds, the devices are not laid side by side: it is said, and the table has
// them all. A device that did not answer has nothing to compare.
func TestManyDevicesAreATable(t *testing.T) {
	s := newShell(t, 1400)
	ops := &s.app.fakeOps
	ops.otherTables = []mib.TableInfo{exampleXInfo}
	const many = 400
	ops.reply = func(op app.Operation) (app.Ran, bool) {
		ran := app.Ran{}
		for i := range many + 1 {
			r := &snmp.BulkResult{Target: fmt.Sprintf("10.1.%d.%d", i/250, i%250+1), Error: "request timeout"}
			if i < many {
				r.Error, r.Result = "", &snmp.Result{Oid: op.OID, Type: "WalkResponse", Value: portsWalk(map[string]portSaid{"1": {"Gi1", 1, ""}, "2": {"Gi2", 2, ""}}, false)}
			}
			ran.Targets, ran.Results = append(ran.Targets, r.Target), append(ran.Results, r)
		}
		return ran, true
	}
	sh := s.send(opWalk, "1.3.6.1.4.1.99999")
	pickView(s, viewInstance)
	s.listDevices()
	s.push(&s.u.ops.bar.devices.everyone)
	s.frame()
	if at := sh.pickedAt(); len(at) != many || sh.across != acrossPicked {
		t.Fatalf("%d ticked, on %v", len(at), sh.across)
	}
	s.u.ops.bar.pop.Close()
	s.frame()
	s.wants("Up to 8 devices are laid side by side")
	pickView(s, viewTable)
	if d := &s.u.ops.compared; d.merged.Shown() != 2*many {
		t.Errorf("%d rows", d.merged.Shown())
	}
	s.listDevices()
	s.push(&s.u.ops.bar.devices.alone)
	s.frame()
	if len(sh.picked) != 0 || sh.across != acrossOne {
		t.Errorf("%d still ticked, on %v", len(sh.picked), sh.across)
	}
}
