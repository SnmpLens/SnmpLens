package native

import (
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// The tables beside the example: one with a row for the same things, and one of its own.
var (
	exampleXInfo = mib.TableInfo{
		Oid: "1.3.6.1.4.1.99999.3", Name: "exampleXTable", RowOid: "1.3.6.1.4.1.99999.3.1", RowName: "exampleXEntry",
		Index: exampleInfo.Index,
		Columns: []mib.TableColumn{
			{Name: "exAlias", Oid: "1.3.6.1.4.1.99999.3.1.1", Syntax: "DisplayString", WireType: "OctetString", Writable: true},
			{Name: "exOctets", Oid: "1.3.6.1.4.1.99999.3.1.2", Syntax: "Counter64", WireType: "Counter64"},
			{Name: "exOperStatus", Oid: "1.3.6.1.4.1.99999.3.1.3", Syntax: "INTEGER", WireType: "Integer", EnumValues: map[string]int64{"up": 1, "down": 2}},
		},
	}
	addrInfo = mib.TableInfo{
		Oid: "1.3.6.1.4.1.99999.4", Name: "addrTable", RowOid: "1.3.6.1.4.1.99999.4.1", RowName: "addrEntry",
		Index:   []mib.IndexPart{{Name: "addr", Oid: "1.3.6.1.4.1.99999.4.1.1", Syntax: "IpAddress"}},
		Columns: []mib.TableColumn{{Name: "addrPort", Oid: "1.3.6.1.4.1.99999.4.1.2", Syntax: "Integer32", WireType: "Integer"}},
	}
)

// wholeWalk is a walk of all three, after as many values of no table as asked.
func wholeWalk(alone int) []*snmp.Result {
	var vbs []*snmp.Result
	for i := range alone {
		vbs = append(vbs, &snmp.Result{Oid: ".1.3.6.1.4.1.99999.1." + count(i+1) + ".0", Type: "Integer", Value: int64(i)})
	}
	vbs = append(vbs, exampleWalk()...)
	add := func(oid, typ string, v any) { vbs = append(vbs, &snmp.Result{Oid: "." + oid, Type: typ, Value: v}) }
	for _, inst := range []string{"1", "2", "10"} {
		add(exampleXInfo.Columns[0].Oid+"."+inst, "OctetString", map[string]string{"1": "uplink"}[inst])
	}
	for _, inst := range []string{"1", "2", "10"} {
		add(exampleXInfo.Columns[1].Oid+"."+inst, "Counter64", map[string]int64{"1": 5000}[inst])
	}
	for _, inst := range []string{"1", "2", "10"} {
		add(exampleXInfo.Columns[2].Oid+"."+inst, "Integer", map[string]int64{"1": 1, "2": 2, "10": 1}[inst])
	}
	add(addrInfo.Columns[0].Oid+".5", "Integer", int64(1))
	return vbs
}

// walkWhole walks them all.
func walkWhole(s *shell, alone int) *resultCard {
	s.t.Helper()
	ops := &s.app.fakeOps
	ops.otherTables = []mib.TableInfo{exampleXInfo, addrInfo}
	ops.reply = func(op app.Operation) (app.Ran, bool) {
		if op.Kind != app.OpWalk {
			return app.Ran{}, false
		}
		vbs := wholeWalk(alone)
		return app.Ran{Targets: []string{"127.0.0.1"}, Total: len(vbs), Results: []*snmp.BulkResult{
			{Target: "127.0.0.1", Result: &snmp.Result{Oid: "1.3.6.1.4.1.99999", Type: "WalkResponse", Value: vbs}}}}, true
	}
	return walkExample(s)
}

func pickView(s *shell, v resultsView) {
	s.t.Helper()
	s.push(s.u.ops.bar.views.Option(slices.Index(resultsViews[:], v)))
	s.frame()
}

// A walk through several tables has each one press away, the values of none too, and
// begins with those when they come first.
func TestAWalkIsDrawnTableByTable(t *testing.T) {
	s := newShell(t, 1400)
	c := walkWhole(s, 1)
	sh := s.u.ops.shown
	if len(sh.tables) != 3 || sh.table.info.Name != "exampleTable" || sh.alone || len(c.alone) != 1 {
		t.Fatalf("%d tables, %v first, %d values of none", len(sh.tables), sh.table, len(c.alone))
	}
	s.wants("exampleTable  ·  4")
	if n := sh.tableEntries(); n != 4 {
		t.Errorf("%d to choose among", n)
	}
	s.lookAt(addrInfo.Oid)
	if sh.table.info.Name != "addrTable" || len(c.rows) != 1 {
		t.Errorf("%s, %d rows", sh.table.info.Name, len(c.rows))
	}
	s.lookAt("")
	if !sh.alone || !strings.Contains(s.drawn(), "1.3.6.1.4.1.99999.1.1.0") {
		t.Error("what is in no table is not drawn")
	}
	s.lookAt(exampleXInfo.Oid)
	if sh.alone || sh.table.info.Name != "exampleXTable" {
		t.Error("a table chosen from there is not drawn")
	}

	// Many of them are listed as varbinds are, and each has their menu.
	c = walkWhole(s, manyValues+1)
	sh = s.u.ops.shown
	s.frame()
	if !sh.alone || c.inst.others.Shown() != manyValues+1 {
		t.Fatalf("alone %v, %d listed", sh.alone, c.inst.others.Shown())
	}
	c.inst.others.Search.SetText("99999.1.7.0")
	s.frame()
	if rows := c.inst.others.Rows(); len(rows) != 1 || c.alone[rows[0]] != 6 {
		t.Errorf("found %v", rows)
	}

	// As system is: seven values, then a table.
	walkWhole(s, 3)
	if sh = s.u.ops.shown; !sh.alone {
		t.Error("a walk that begins with values of no table does not show them")
	}
	// Unless it is the table that was chosen in the tree.
	s.u.ops.node = &mib.Node{Oid: exampleXInfo.Oid, Name: "exampleXTable", MibType: "Table"}
	walkWhole(s, 3)
	if sh = s.u.ops.shown; sh.alone || sh.table.info.Name != "exampleXTable" {
		t.Errorf("the table chosen is not shown: %s, alone %v", sh.table.info.Name, sh.alone)
	}
}

// By instance, each is called what the device calls it, with all that is said of it in
// every table that has a row for it; and one goes from one to the next.
func TestAWalkIsReadAnInstanceAtATime(t *testing.T) {
	s := newShell(t, 1400)
	c := walkWhole(s, 1)
	pickView(s, viewInstance)
	v := &c.inst
	want := []instanceRow{
		{"1", "port-1", "uplink", linkUp}, {"2", "port-2", "", linkDown},
		{"10", "port-10", "", linkUp}, {"3.1.2", "port-3.1.2", "", linkUnsaid},
	}
	if !slices.Equal(v.rows, want) {
		t.Fatalf("the instances: %+v", v.rows)
	}
	drawn := s.drawn()
	for _, w := range []string{"port-1", "exampleTable", "exampleXTable", "exOctets", "5000", "1 of 4"} {
		if !strings.Contains(drawn, w) {
			t.Errorf("no %q in the sheet of the first", w)
		}
	}
	s.push(&v.next)
	s.frame()
	if at, _ := v.chosen(); at.instance != "2" {
		t.Errorf("the next is %+v", at)
	}
	// Its counter is at zero: it is left out, and said to be. Its alias is empty, and is
	// there to be written.
	if drawn = s.drawn(); strings.Contains(drawn, "exOctets") || !strings.Contains(drawn, "exAlias") || !strings.Contains(drawn, "+ 1 empty or zero value") {
		t.Error("what is empty or zero is not left out")
	}
	s.u.ops.zeros.Value = true
	s.frame()
	if !strings.Contains(s.drawn(), "exOctets") {
		t.Error("what is zero is not shown when asked for")
	}
	s.push(&v.prev)
	s.frame()
	if at, _ := v.chosen(); at.instance != "1" {
		t.Errorf("the one before is %+v", at)
	}

	// Searched, it is one of those found that is shown.
	v.list.Search.SetText("port-10")
	s.frame()
	s.frame()
	if at, _ := v.chosen(); at.instance != "10" {
		t.Errorf("searched, %+v is shown", at)
	}
	v.list.Search.SetText("")
	s.frame()

	// The tables of one index are looked at together, another by itself.
	s.lookAt(addrInfo.Oid)
	if len(v.rows) != 1 || v.rows[0].instance != "5" {
		t.Errorf("the other table: %+v", v.rows)
	}
	s.lookAt(exampleXInfo.Oid)
	if len(v.rows) != 4 {
		t.Errorf("the tables of one index: %+v", v.rows)
	}
	if want := (kit.TableSort{}); v.list.Sort != want {
		t.Error("the order of another table's instances was kept")
	}
}

// Two instances ticked are laid side by side, what is the same left out unless asked for.
func TestInstancesAreCompared(t *testing.T) {
	s := newShell(t, 1400)
	c := walkWhole(s, 0)
	pickView(s, viewInstance)
	v := &c.inst
	v.list.Tick("1", "10")
	s.frame()
	var names []string
	for _, l := range v.lines {
		names = append(names, l.name)
	}
	if want := []string{"exampleTable", "exIndex", "exName", "exampleXTable", "exAlias", "exOctets"}; !slices.Equal(names, want) || v.alike != 3 {
		t.Errorf("they differ by %q, %d the same", names, v.alike)
	}
	if !strings.Contains(s.drawn(), "2 instances compared") {
		t.Error("not said to be compared")
	}
	s.u.ops.same.Value = true
	s.frame()
	if len(v.lines) != 9 {
		t.Errorf("%d lines with what is the same", len(v.lines))
	}
	s.u.ops.same.Value = false
	if got := s.u.tableCSV(c, s.u.ops.shown.table); !strings.HasPrefix(got, "Table,Object,port-1,port-10\nexampleTable,exIndex,1,2\nexampleTable,exName,port-1,port-10\n") {
		t.Errorf("written as %q", got)
	}
	s.push(&v.leave)
	s.frame()
	if got := s.u.tableCSV(c, s.u.ops.shown.table); !strings.HasPrefix(got, "Table,Object,port-10\n") && !strings.HasPrefix(got, "Table,Object,port-1\n") {
		t.Errorf("one written as %q", got)
	}
	if v.list.Ticks() != 0 || strings.Contains(s.drawn(), "instances compared") {
		t.Error("the comparison was not left")
	}
}

// One instance is asked for again by itself, in every table that has it: the rest of the
// walk stays, and what the device has no more goes.
func TestAnInstanceIsReadAgain(t *testing.T) {
	s := newShell(t, 1400)
	c := walkWhole(s, 1)
	ops := &s.app.fakeOps
	walked := ops.reply
	pickView(s, viewInstance)
	octets := exampleXInfo.Columns[1].Oid + ".1"
	ops.reply = func(op app.Operation) (app.Ran, bool) {
		if op.Kind != app.OpGet {
			return walked(op)
		}
		var vbs []*snmp.Result
		for _, oid := range app.SplitOIDs(op.OID) {
			r := &snmp.Result{Oid: "." + oid, Type: "Integer", Value: int64(1)}
			switch oid {
			case octets:
				r.Type, r.Value = "Counter64", int64(6000)
			case exampleXInfo.Columns[0].Oid + ".1":
				r.Type, r.Value = "Error", "noSuchInstance"
			case exampleTable + ".1.2.1":
				r.Type, r.Value = "OctetString", "port-1"
			}
			vbs = append(vbs, r)
		}
		return app.Ran{Targets: []string{"127.0.0.1"}, Results: []*snmp.BulkResult{
			{Target: "127.0.0.1", Result: &snmp.Result{Type: "GetResponse", Value: vbs}}}}, true
	}
	before, kept := len(c.walked), len(ops.history)
	s.push(&s.u.ops.bar.sheet)
	s.frame()
	s.press(key.NameDownArrow, 0)
	s.press(key.NameReturn, 0)
	s.settle("the instance", func() bool { return !s.u.ops.shown.refresh.running })
	s.frame()
	last := ops.asked()[len(ops.asked())-1]
	if last.Kind != app.OpGet || !last.Quiet || !slices.Equal(last.Targets, []string{"127.0.0.1"}) || len(app.SplitOIDs(last.OID)) != 7 {
		t.Errorf("asked %+v", last)
	}
	if len(c.walked) != before-1 || len(ops.history) != kept {
		t.Errorf("%d values of %d, %d entries kept of %d", len(c.walked), before, len(ops.history), kept)
	}
	if !strings.Contains(s.drawn(), "6000") {
		t.Error("the new value is not shown")
	}
	if len(c.changed) != 1 || !c.changed["."+octets] {
		t.Errorf("marked %v", c.changed)
	}
	if at, _ := c.inst.chosen(); at.name != "port-1" || at.also != "" {
		t.Errorf("shown after it: %+v", at)
	}
}

// The varbinds are put an instance at a time, each a title that folds; searched for, what is
// folded is found; and one list when asked for.
func TestTheVarbindsAreGroupedByInstance(t *testing.T) {
	s := newShell(t, 1400)
	c := walkWhole(s, 1)
	pickView(s, viewRaw)
	v := &c.raws
	if len(v.groups) != 6 || len(v.lines) != len(c.walked)+6 {
		t.Fatalf("%d groups, %d lines for %d values", len(v.groups), len(v.lines), len(c.walked))
	}
	g := v.groups[1]
	if g.name != "port-1" || g.also != "uplink" || g.says != "exampleTable + exampleXTable · 1" || len(g.rows) != 7 {
		t.Errorf("the first instance: %+v", g)
	}
	all := 0
	for _, g := range v.groups {
		all += len(g.rows)
	}
	if all != len(c.walked) {
		t.Errorf("%d values in the groups, %d walked", all, len(c.walked))
	}
	s.fromBar(panelRead, &s.u.ops.bar.foldAll)
	s.frame()
	if len(v.lines) != 6 {
		t.Errorf("folded, %d lines", len(v.lines))
	}
	v.fold(1)
	s.frame()
	if len(v.lines) != 13 {
		t.Errorf("one opened, %d lines", len(v.lines))
	}
	c.table.Search.SetText("uplink")
	s.frame()
	s.frame()
	if len(v.lines) != len(c.walked)+6 || c.table.Shown() != 2 {
		t.Errorf("searched, %d lines and %d found", len(v.lines), c.table.Shown())
	}
	// Its instance's title, and it.
	rows := c.table.Rows()
	if at := s.u.varbindAt(c, rows[1]); s.u.varbindAt(c, rows[0]) >= 0 || at < 0 || c.walked[at].value != "uplink" {
		t.Errorf("the line found is the value %d", at)
	}
	c.table.Search.SetText("")
	s.u.ops.grouped.Value = false
	s.frame()
	if len(v.lines) != len(c.walked) || s.u.varbindAt(c, 3) != 3 {
		t.Errorf("in one list, %d lines", len(v.lines))
	}
}

// What names an instance is what the device calls it: the name before the description, as
// long as it tells the rows apart, and what a person wrote beside it.
func TestWhatAnInstanceIsCalled(t *testing.T) {
	col := func(name string) mib.TableColumn {
		return mib.TableColumn{Name: name, Oid: name, WireType: "OctetString"}
	}
	rows := func(n int, says map[string]func(i int) string) []conceptRow {
		var out []conceptRow
		for i := range n {
			r := conceptRow{instance: count(i), cells: map[string]conceptCell{}}
			for c, f := range says {
				r.cells[c] = conceptCell{value: f(i)}
			}
			out = append(out, r)
		}
		return out
	}
	each := func(p string) func(int) string { return func(i int) string { return p + count(i) } }
	same := func(p string) func(int) string { return func(int) string { return p } }
	for _, x := range []struct {
		columns    []string
		says       map[string]func(int) string
		name, also string
	}{
		{[]string{"ifDescr", "ifPhysAddress", "ifName", "ifAlias"}, map[string]func(int) string{
			"ifDescr": each("GigabitEthernet"), "ifPhysAddress": each("00"), "ifName": each("Gi"), "ifAlias": same("user")}, "ifName", "ifAlias"},
		{[]string{"entPhysicalDescr", "entPhysicalName"}, map[string]func(int) string{
			"entPhysicalDescr": each("Power supply "), "entPhysicalName": same("PSU")}, "entPhysicalDescr", "entPhysicalName"},
		{[]string{"hrStorageDescr"}, map[string]func(int) string{"hrStorageDescr": each("/mnt/")}, "hrStorageDescr", ""},
		{[]string{"tcpState"}, map[string]func(int) string{"tcpState": each("x")}, "", ""},
		{[]string{"aName"}, map[string]func(int) string{"aName": same("")}, "", ""},
	} {
		table := &opTable{info: &mib.TableInfo{Oid: "t"}}
		for _, c := range x.columns {
			table.info.Columns = append(table.info.Columns, col(c))
		}
		name, also := namingColumns([]*opTable{table}, func(*opTable) []conceptRow { return rows(5, x.says) })
		said := func(c *mib.TableColumn) string {
			if c == nil {
				return ""
			}
			return c.Name
		}
		if said(name) != x.name || said(also) != x.also {
			t.Errorf("%q: called by %q and %q, want %q and %q", x.columns, said(name), said(also), x.name, x.also)
		}
	}
}

// A value in the sheet has the menu of a table's cell, and an instance is opened from the
// table by its index.
func TestAnInstanceIsOpenedFromTheTable(t *testing.T) {
	s := newShell(t, 1400)
	c := walkWhole(s, 0)
	o := &s.u.ops
	o.cell = cellAsk{card: 0, row: 2, col: 2}
	items := s.u.cellItems()
	if items[cellInstance].Off || !items[cellWatch].Off {
		t.Errorf("the menu of a text: %+v", items)
	}
	o.cell.col = 3
	if s.u.cellItems()[cellWatch].Off {
		t.Error("a number is not offered to be watched")
	}
	s.u.cellChosen(s.gtx, cellInstance)
	s.frame()
	if at, _ := c.inst.chosen(); o.shown.view != viewInstance || at.instance != "10" {
		t.Errorf("opened on %+v, view %q", at, o.shown.view)
	}
	s.u.cellChosen(s.gtx, cellWatch)
	a := s.u.watching.adding
	if a == nil || !a.object || a.form.ticks["10"] == nil || !a.form.ticks["10"].Value {
		t.Errorf("what is watched: %+v", a)
	}
}
