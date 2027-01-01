package native

import (
	"errors"
	"image"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// exampleTable is a table with a RowStatus, indexed by one number: its
// instances decode but for one with several arcs.
const exampleTable = "1.3.6.1.4.1.99999.2"

var exampleInfo = mib.TableInfo{
	Oid: exampleTable, Name: "exampleTable", RowOid: exampleTable + ".1", RowName: "exampleEntry",
	Index: []mib.IndexPart{{Name: "exIndex", Oid: exampleTable + ".1.1", Syntax: "Integer32"}},
	Columns: []mib.TableColumn{
		{Name: "exIndex", Oid: exampleTable + ".1.1", Syntax: "Integer32", WireType: "Integer", IsIndex: true},
		{Name: "exName", Oid: exampleTable + ".1.2", Syntax: "DisplayString", WireType: "OctetString", Writable: true},
		{Name: "exState", Oid: exampleTable + ".1.3", Syntax: "INTEGER", WireType: "Integer", Writable: true,
			EnumValues: map[string]int64{"up": 1, "down": 2}},
		{Name: "exStatus", Oid: exampleTable + ".1.4", Syntax: "RowStatus", WireType: "Integer", Writable: true},
	},
	RowStatusOid: exampleTable + ".1.4",
}

// exampleWalk is the table as a walk answers it, column by column; the row
// 3.1.2 does not decode.
func exampleWalk() []*snmp.Result {
	var vbs []*snmp.Result
	for _, col := range exampleInfo.Columns {
		for _, inst := range []string{"1", "2", "10", "3.1.2"} {
			if col.Name == "exState" && inst == "2" {
				continue
			}
			v := any(int64(1))
			switch col.Name {
			case "exName":
				v = "port-" + inst
			case "exIndex":
				v = int64(len(inst))
			}
			vbs = append(vbs, &snmp.Result{Oid: "." + col.Oid + "." + inst, Type: col.WireType, Value: v})
		}
	}
	return vbs
}

type writtenRow struct {
	target string
	vars   []snmp.SetVar
}

func (f *fakeOps) MibTable(oid string) (*mib.TableInfo, error) {
	if strings.HasPrefix(oid, exampleTable) {
		info := exampleInfo
		return &info, nil
	}
	return nil, errors.New("not a table")
}

func (f *fakeOps) TablesOf(oids []string) []mib.TableInfo {
	var out []mib.TableInfo
	for _, info := range append([]mib.TableInfo{exampleInfo}, f.otherTables...) {
		if slices.ContainsFunc(oids, func(o string) bool { return strings.HasPrefix(strings.TrimPrefix(o, "."), info.Oid+".") }) {
			out = append(out, info)
		}
	}
	return out
}

func (f *fakeOps) MibDecodeIndexes(table string, instances []string) []mib.DecodedIndex {
	var out []mib.DecodedIndex
	for _, inst := range instances {
		d := mib.DecodedIndex{Raw: inst}
		if strings.Contains(inst, ".") {
			d.Error = "1 sub-identifier left over"
		} else {
			n, _ := strconv.ParseFloat(inst, 64)
			d.Parts = []mib.IndexValue{{Name: "exIndex", Display: "#" + inst, Sort: n, Numeric: true}}
		}
		out = append(out, d)
	}
	return out
}

func (f *fakeOps) MibEncodeIndex(table string, values []string) (string, error) {
	if values[0] == "bad" {
		return "", errors.New(`"bad" is not a number`)
	}
	return values[0], nil
}

func (f *fakeOps) CheckRow(vars []snmp.SetVar) error { return f.rowWrong }

func (f *fakeOps) WriteRow(target string, vars []snmp.SetVar) (*snmp.BulkResult, error) {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	f.rowsWritten = append(f.rowsWritten, writtenRow{target, vars})
	return &snmp.BulkResult{Target: target, Error: f.rowRefusal}, nil
}

func (f *fakeOps) written() []writtenRow {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	return slices.Clone(f.rowsWritten)
}

// walkExample walks the example table and waits for what it found.
func walkExample(s *shell) *resultCard {
	s.t.Helper()
	o := &s.u.ops
	o.tab.Selected = opWalk
	o.oid[opWalk].SetText(exampleTable)
	s.frame()
	o.shown = nil
	s.u.runOperation(opWalk, "v2c")
	s.settle("the walk", func() bool { return o.shown != nil })
	s.frame()
	return o.shown.cards[0]
}

// A walk of a table is drawn as the table at first: one row per instance,
// the index decoded, a column per column; sorted by the index's numbers,
// searched in what the rows do not show, and turned round.
func TestAWalkOfATableIsDrawnAsTheTable(t *testing.T) {
	s := newShell(t, 1400)
	c := walkExample(s)
	o := &s.u.ops
	if o.shown.table == nil || !o.shown.tabled() || len(c.rows) != 4 {
		t.Fatalf("table %v, view %q, %d rows", o.shown.table, o.shown.view, len(c.rows))
	}
	m := s.u.conceptModel(c, o.shown.table)
	grid := c.ctable.Grid(m, nil)
	want := [][]string{
		{"exIndex", "exIndex", "exName", "exState", "exStatus"},
		{"#1", "1", "port-1", "1", "1"},
		{"#2", "1", "port-2", "", "1"},
		{"#10", "2", "port-10", "1", "1"},
		{"3.1.2", "5", "port-3.1.2", "1", "1"},
	}
	for i := range want {
		if !slices.Equal(grid[i], want[i]) {
			t.Errorf("line %d: %q, want %q", i, grid[i], want[i])
		}
	}

	c.ctable.Sort = kit.TableSort{On: true, Col: 0, Desc: true}
	s.frame()
	if got := c.ctable.Grid(m, nil); got[1][0] != "#10" || got[2][0] != "3.1.2" || got[4][0] != "#1" {
		t.Errorf("by the index, down: %q", got[1:])
	}
	c.ctable.Sort = kit.TableSort{}
	c.ctable.Search.SetText(`99999\.2\.1\.2\.10$`)
	s.frame()
	if got := c.ctable.Grid(m, nil); len(got) != 2 || got[1][2] != "port-10" {
		t.Errorf("by a cell's OID: %q", got)
	}
	c.ctable.Search.SetText("")

	pick := func(v resultsView) { pickView(s, v) }
	pick(viewRaw)
	if o.shown.tabled() {
		t.Error("the raw view is not shown")
	}
	pick(viewTable)
	s.fromBar(panelRead, &o.bar.transpose)
	if !o.transposed || s.app.state[tableTransposedKey] != "true" || !c.ctable.Transposed {
		t.Errorf("transposed %v, remembered %q", o.transposed, s.app.state[tableTransposedKey])
	}
	if got := c.ctable.Grid(m, nil); len(got) != 5 || got[2][0] != "exName" || got[2][3] != "port-10" {
		t.Errorf("turned: %q", got)
	}

	// The next walk is shown as the last one was left.
	pick(viewRaw)
	walkExample(s)
	if o.shown.table == nil || o.shown.tabled() {
		t.Error("the next walk did not stay raw")
	}
	pick(viewTable)
	walkExample(s)
	if !o.shown.tabled() {
		t.Error("the next walk did not stay a table")
	}

	// A walk of no table is the varbinds.
	o.oid[opWalk].SetText("1.3.6.1.2.1.2.2.1")
	s.frame()
	o.shown = nil
	s.u.runOperation(opWalk, "v2c")
	s.settle("the walk", func() bool { return o.shown != nil })
	if o.shown.table != nil || o.shown.tabled() {
		t.Error("a walk of no table drawn as one")
	}
}

// A column is as wide as its longest text and its title need, measured with
// the faces the window draws them in, and no wider than the bound.
func TestAColumnFitsWhatItHolds(t *testing.T) {
	s := newShell(t, 1400)
	th := s.u.th
	width := func(l kit.LabelStyle) int {
		gtx := s.gtx
		gtx.Constraints = layout.Constraints{Max: image.Pt(1e6, 1e6)}
		return l.Layout(gtx).Size.X
	}
	for _, x := range []struct{ title, text string }{
		{"ifDescr", "GigabitEthernet1/0/24"},
		{"ifSpeed", "1,000,000,000"},
		{"ifPhysAddress", "00:1B:0D:E8:A8:08"},
		{"ifMtu", "1500"},
		{"ipNetToMediaPhysAddress", "1"},
	} {
		room := s.gtx.Dp(fitted(th, x.title, len(x.text))) - s.gtx.Dp(16)
		if w := width(th.Code(unit.Sp(th.TextSize-1), th.C.Text, x.text)); w > room {
			t.Errorf("%q is %d wide in %d", x.text, w, room)
		}
		if w := width(th.Label(unit.Sp(th.TextSize-2), th.C.Text, x.title).Bold()); w > room {
			t.Errorf("the title %q is %d wide in %d", x.title, w, room)
		}
	}
	if got := fitted(th, "sysDescr", 4000); got != 320 {
		t.Errorf("a long text: %v", got)
	}
	c := walkExample(s)
	if w := s.u.ops.shown.table.widest; !slices.Equal(w, []int{5, 1, 10, 1, 1}) {
		t.Errorf("the longest texts: %v", w)
	}
	cols := s.u.conceptModel(c, s.u.ops.shown.table).Columns
	if cols[2].Width <= cols[3].Width {
		t.Errorf("exName is %v wide and exState %v", cols[2].Width, cols[3].Width)
	}
}

// One column walked is drawn as the index and that column: the others were not
// read. A walk is offered on a column and a scalar, and one asked for as a
// table is one whatever was last chosen.
func TestAColumnIsWalkedAlone(t *testing.T) {
	name := exampleTable + ".1.2"
	one := columnAlone(&exampleInfo, "."+name)
	if len(one.Columns) != 1 || one.Columns[0].Name != "exName" || one.RowStatusOid != "" || len(one.Index) != 1 {
		t.Errorf("one column: %+v", one)
	}
	for _, asked := range []string{exampleTable, exampleTable + ".1", "1.3.6"} {
		if got := columnAlone(&exampleInfo, asked); got != &exampleInfo {
			t.Errorf("%s: %+v", asked, got)
		}
	}
	if !offersWalk("Column") || !offersWalk("Scalar") || !offersWalk("Table") || offersWalk("Notification") {
		t.Error("the walk is not offered where it should be")
	}
	s := newShell(t, 1400)
	s.u.ops.view = viewRaw
	s.u.act(s.gtx, actWalk, &mib.Node{Name: "exName", Oid: name, MibType: "Column"})
	if o := &s.u.ops; o.view != viewRaw || o.tab.Selected != opWalk || o.oid[opWalk].Text() != name {
		t.Errorf("walking a column: view %q, tab %d, %s", o.view, o.tab.Selected, o.oid[opWalk].Text())
	}
	s.u.act(s.gtx, actWalkTable, &mib.Node{Name: "exampleTable", Oid: exampleTable, MibType: "Table"})
	if s.u.ops.view != viewTable {
		t.Error("walked as a table, the view stays raw")
	}
}

// A double click on a cell loads its OID into GET; the cell's menu copies,
// and the index, the row and the column are the conceptual row's.
func TestACellIsUsedAndCopied(t *testing.T) {
	s := newShell(t, 1400)
	c := walkExample(s)
	t1 := s.u.ops.shown.table
	cell, ok := t1.cellAt(c, 2, 2)
	if !ok || cell.oid != "."+exampleTable+".1.2.10" {
		t.Fatalf("cell %+v", cell)
	}
	if _, ok := t1.cellAt(c, 1, 3); ok {
		t.Error("a cell the walk did not answer")
	}
	if got := t1.rowText(c.rows[2]); got != "10\t2\tport-10\t1\t1" {
		t.Errorf("the row: %q", got)
	}
	if got := t1.columnName(0, "Index"); got != "exIndex" {
		t.Errorf("the index's column: %q", got)
	}
	items := s.u.cellMenuItems(false, false, true, false)
	if !items[cellCopyValue].Off || items[cellCopyRow].Off || items[cellDeleteRow].Label != "Delete row" {
		t.Errorf("the menu: %+v", items)
	}
	if len(s.u.cellMenuItems(true, false, false, true)) != cellDeleteRow-1 {
		t.Error("a table with no RowStatus offers to delete a row")
	}
	s.u.useOID(cell.oid)
	if s.u.ops.oid[opGet].Text() != cell.oid || s.u.ops.tab.Selected != opGet {
		t.Errorf("GET holds %q", s.u.ops.oid[opGet].Text())
	}
}

// A row is created with its columns and its RowStatus in one SET to the
// target whose table it is, then the table is walked again; one is
// destroyed once confirmed; a refusal is said.
func TestARowIsCreatedAndDestroyedOnItsTarget(t *testing.T) {
	s := newShell(t, 1400)
	ops := &s.app.fakeOps
	walkExample(s)
	o := &s.u.ops
	s.fromBar(panelRead, &o.bar.newRow)
	f := o.newRow
	if f == nil || f.target != "127.0.0.1" || len(f.index) != 1 || len(f.columns) != 2 || f.columns[1].Name != "exState" {
		t.Fatalf("the form: %+v", f)
	}
	s.press(key.NameEscape, 0)
	if o.newRow != nil {
		t.Fatal("Escape left the form open")
	}
	s.fromBar(panelRead, &o.bar.newRow)
	f = o.newRow
	f.index[0].SetText("bad")
	s.push(&f.create)
	s.settle("the index", func() bool { return !f.busy })
	if f.err != `"bad" is not a number` || o.newRow == nil {
		t.Fatalf("a bad index: %q", f.err)
	}

	f.index[0].SetText("5")
	ops.rowWrong = &mib.TypedError{Name: "exName", Text: "00:1", Why: mib.NotOctets}
	s.push(&f.create)
	s.settle("the value", func() bool { return !f.busy })
	if !strings.HasPrefix(f.err, "exName takes octets in hexadecimal") || o.newRow == nil || len(ops.written()) != 0 {
		t.Fatalf("a value that cannot be written: %q", f.err)
	}
	ops.rowWrong = nil
	f.values[0].SetText("edge")
	f.enums[1].Selected = 2 // "up (1)", after "—" and "down (2)"
	asked := len(ops.asked())
	s.push(&f.create)
	said := s.settle("the row", func() bool { return len(ops.asked()) > asked && o.shown != nil && !o.busy })
	want := []snmp.SetVar{
		{Oid: exampleTable + ".1.2.5", Value: "edge", Type: "OctetString"},
		{Oid: exampleTable + ".1.3.5", Value: "1", Type: "Integer"},
		{Oid: exampleTable + ".1.4.5", Value: "4", Type: "RowStatus"},
	}
	if w := ops.written(); len(w) != 1 || w[0].target != "127.0.0.1" || !reflect.DeepEqual(w[0].vars, want) {
		t.Errorf("written %+v", w)
	}
	if !slices.Contains(said, "Row created in exampleTable [5]") || o.newRow != nil {
		t.Errorf("said %q", said)
	}

	o.cell = cellAsk{card: 0, row: 0, col: 2}
	s.u.cellChosen(s.gtx, cellDeleteRow)
	if o.destroying == nil || o.destroying.instance != "1" {
		t.Fatalf("asked to destroy %+v", o.destroying)
	}
	s.frame()
	s.push(&o.destroyYes)
	said = s.settle("the destruction", func() bool { return len(ops.written()) == 2 && !o.busy })
	if w := ops.written()[1]; !reflect.DeepEqual(w.vars, []snmp.SetVar{{Oid: exampleTable + ".1.4.1", Value: "6", Type: "RowStatus"}}) {
		t.Errorf("destroyed with %+v", w.vars)
	}
	if !slices.Contains(said, "Row destroyed: exampleTable [1]") {
		t.Errorf("said %q", said)
	}

	ops.opsMu.Lock()
	ops.rowRefusal = "noCreation"
	ops.opsMu.Unlock()
	s.u.writeRow("127.0.0.1", want, "exampleTable [6]", false)
	said = s.settle("the refusal", func() bool { return !o.busy })
	if !slices.Contains(said, "exampleTable [6] was refused: noCreation") {
		t.Errorf("said %q", said)
	}
}

// Read again, a table's columns do not come and go with a digit.
func TestATableReadAgainIsNoNarrower(t *testing.T) {
	now := &opTable{widest: []int{3, 9}}
	now.noNarrower(&opTable{widest: []int{5, 4}})
	now.noNarrower(&opTable{widest: []int{50}})
	now.noNarrower(nil)
	if !slices.Equal(now.widest, []int{5, 9}) {
		t.Errorf("%v", now.widest)
	}
}
