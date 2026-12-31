package native

import (
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// frameAt draws a frame as if it were at.
func (s *shell) frameAt(at time.Time) {
	s.gtx.Reset()
	s.gtx.Now = at
	s.u.layout(s.gtx)
	s.r.Frame(s.gtx.Ops)
}

// walkOf is the example table with port-1's state as given.
func walkOf(state int64) app.Ran {
	vbs := exampleWalk()
	for _, vb := range vbs {
		if vb.Oid == "."+exampleTable+".1.3.1" {
			vb.Value = state
		}
	}
	return app.Ran{Targets: []string{"127.0.0.1"}, Total: len(vbs), Results: []*snmp.BulkResult{
		{Target: "127.0.0.1", Result: &snmp.Result{Oid: exampleTable, Type: "WalkResponse", Value: vbs}}}}
}

// A table read again keeps its order, its search and its place, marks what
// changed and leaves nothing in the history; a round the device misses
// leaves the last values there; and while a menu is open nothing moves under
// it.
func TestATableReadsItselfAgain(t *testing.T) {
	s := newShell(t, 1400)
	ops := &s.app.fakeOps
	var state atomic.Int64
	var down atomic.Bool
	state.Store(1)
	ops.reply = func(app.Operation) (app.Ran, bool) {
		ran := walkOf(state.Load())
		if down.Load() {
			ran.Results[0] = &snmp.BulkResult{Target: "127.0.0.1", Error: "request timeout"}
		}
		return ran, true
	}
	c := walkExample(s)
	o := &s.u.ops
	shown := o.shown
	r := &shown.refresh
	if !shown.refreshable() || r.period != 0 {
		t.Fatalf("refreshable %v, every %v", shown.refreshable(), r.period)
	}
	kept := len(ops.history)
	c.ctable.Sort = kit.TableSort{On: true, Col: 0, Desc: true}
	c.ctable.Search.SetText("port")

	// Chosen, it is read at once; then not before the period is over.
	r.every.Selected = 1
	state.Store(2)
	at := time.Now()
	s.frameAt(at)
	s.settle("the first refresh", func() bool { return !r.running })
	if o.shown != shown || shown.cards[0] != c {
		t.Fatal("the results were replaced, and not read again in place")
	}
	moved := "." + exampleTable + ".1.3.1"
	if len(c.changed) != 1 || !c.changed[moved] {
		t.Errorf("marked %v", c.changed)
	}
	if !c.ctable.Sort.Desc || c.ctable.Search.Text() != "port" {
		t.Error("the order or the search was lost")
	}
	if cell, _ := shown.table.cellAt(c, 0, 3); cell.raw != "2" {
		t.Errorf("the cell still reads %q", cell.raw)
	}
	asked := len(ops.asked())
	s.frameAt(r.at.Add(4 * time.Second))
	if len(ops.asked()) != asked || r.running {
		t.Error("asked again before five seconds")
	}
	if last := ops.asked()[asked-1]; !last.Quiet || last.Kind != app.OpWalk || last.OID != exampleTable {
		t.Errorf("asked %+v", last)
	}
	if len(ops.history) != kept {
		t.Errorf("%d entries in the history, there were %d", len(ops.history), kept)
	}

	// Read again unchanged, nothing is marked.
	s.frameAt(r.at.Add(6 * time.Second))
	s.settle("the second refresh", func() bool { return !r.running })
	if len(ops.asked()) != asked+1 || len(c.changed) != 0 {
		t.Errorf("asked %d times, marked %v", len(ops.asked())-asked, c.changed)
	}

	// A round missed.
	down.Store(true)
	s.frameAt(r.at.Add(6 * time.Second))
	s.settle("the missed round", func() bool { return !r.running })
	if c.missed != "request timeout" || c.res.Error != "" || len(c.rows) != 4 || shown.table == nil {
		t.Errorf("missed %q, %d rows", c.missed, len(c.rows))
	}
	s.frame()
	if !strings.Contains(s.drawn(), "request timeout") {
		t.Error("the round missed is not said")
	}
	down.Store(false)
	state.Store(1)
	s.frameAt(r.at.Add(6 * time.Second))
	s.settle("the answer after it", func() bool { return !r.running })
	if c.missed != "" || !c.changed[moved] {
		t.Errorf("after it: missed %q, marked %v", c.missed, c.changed)
	}

	// A menu open on a row, nothing is asked: what it would do is about the
	// row in that place.
	asked = len(ops.asked())
	o.cell = cellAsk{card: 0, row: 0, col: 2}
	o.cellMenu.Open(s.u.th)
	s.frameAt(r.at.Add(time.Minute))
	if len(ops.asked()) != asked {
		t.Error("read again under an open menu")
	}
	o.cellMenu.Close()

	// Nothing answers any more: it stops, and says why.
	ops.opErr = app.ErrNoTargets
	s.frameAt(r.at.Add(time.Minute))
	said := s.settle("the end", func() bool { return !r.running })
	if r.period != 0 || r.every.Selected != 0 || !slices.Contains(said, "Please enter at least one target IP.") {
		t.Errorf("still every %v, said %q", r.period, said)
	}
	ops.opErr = nil

	// A walk of no table is not offered to be read again and again.
	ops.reply = nil
	o.oid[opWalk].SetText("1.3.6.1.2.1.2.2.1")
	s.frame()
	o.shown = nil
	s.u.runOperation(opWalk, "v2c")
	s.settle("a walk", func() bool { return o.shown != nil })
	if o.shown.refreshable() {
		t.Error("a walk of anything reads itself again")
	}
}

// What a person asks for while a refresh is out is what stays.
func TestARefreshDoesNotReplaceWhatIsAskedSince(t *testing.T) {
	s := newShell(t, 1400)
	ops := &s.app.fakeOps
	c := walkExample(s)
	o := &s.u.ops
	old := o.shown
	gate := make(chan struct{})
	ops.reply = func(op app.Operation) (app.Ran, bool) {
		if op.Quiet {
			<-gate
			return walkOf(2), true
		}
		return app.Ran{}, false
	}
	old.refresh.every.Selected = 1
	s.frame()
	if !old.refresh.running {
		t.Fatal("not read again")
	}
	o.oid[opGet].SetText("1.3.6.1.2.1.1.1.0")
	s.u.runOperation(opGet, "v2c")
	s.settle("the GET", func() bool { return o.shown != nil && o.shown != old })
	got := o.shown
	close(gate)
	s.settle("the refresh", func() bool { return !old.refresh.running })
	if o.shown != got || len(c.changed) != 0 {
		t.Error("the refresh came back over what was asked since")
	}
}

// Several OIDs are one request and one table; the tree's menu adds to them,
// and a node chosen afterwards leaves them alone.
func TestSeveralOIDsAreAskedAtOnce(t *testing.T) {
	s := newShell(t, 1400)
	ops := &s.app.fakeOps
	ops.reply = func(op app.Operation) (app.Ran, bool) {
		if op.Kind != app.OpGet || !strings.Contains(op.OID, ",") {
			return app.Ran{}, false
		}
		of := func(target string, up any) *snmp.BulkResult {
			return &snmp.BulkResult{Target: target, Result: &snmp.Result{Oid: op.OID, Type: "GetResponse", Value: []*snmp.Result{
				{Oid: ".1.3.6.1.2.1.2.2.1.10.1", Type: "Counter32", Value: up},
				{Oid: "1.3.6.1.2.1.1.1.0", Type: "Error", Value: "get failed: noAccess"},
			}}}
		}
		return app.Ran{Targets: []string{"127.0.0.1", "10.9.0.1"}, Results: []*snmp.BulkResult{of("127.0.0.1", uint64(5)), of("10.9.0.1", uint64(9))}}, true
	}
	o := &s.u.ops
	o.autoGet.Value, o.autoFill.Value = true, true
	u := s.u
	u.addToGet(".1.3.6.1.2.1.2.2.1.10.1", "ifInOctets.1")
	u.act(s.gtx, actAddToGet, sysDescr)
	u.addToGet("1.3.6.1.2.1.2.2.1.10.1", "ifInOctets.1")
	want := "1.3.6.1.2.1.2.2.1.10.1, 1.3.6.1.2.1.1.1.0"
	if got := o.oid[opGet].Text(); got != want || o.tab.Selected != opGet {
		t.Fatalf("the GET asks %q", got)
	}
	u.mib.sel = sysDescr
	s.frame()
	if got := o.oid[opGet].Text(); got != want || len(ops.asked()) != 0 {
		t.Errorf("a node chosen left %q, and asked %+v", got, ops.asked())
	}
	u.runOperation(opGet, "v2c")
	s.settle("the GET", func() bool { return o.shown != nil })
	s.frame()
	c := o.shown.cards[0]
	if !c.walk || len(c.walked) != 2 || c.walked[0].value != "5" || c.walked[1].typ != "Error" || c.savable() {
		t.Fatalf("read %+v", c.walked)
	}
	if !o.shown.refreshable() || o.shown.mx == nil || len(o.shown.mx.oids) != 1 || o.shown.table != nil {
		t.Errorf("refreshable %v, matrix %+v", o.shown.refreshable(), o.shown.mx)
	}
	csv := resultsCSV(opGet, []*snmp.BulkResult{c.res})
	if !strings.Contains(csv, "Counter32,5") || !strings.Contains(csv, "noAccess") || len(strings.Split(csv, "\n")) != 3 {
		t.Errorf("exported %q", csv)
	}
	if got := s.fields()[opSet]; strings.Contains(got, ",") {
		t.Errorf("the SET holds %q", got)
	}
}

// A walk's file is shown as the walk, in its table, with nothing offered
// that would ask a device; another of its tables is a click in the tree.
func TestAWalkIsOpenedFromAFile(t *testing.T) {
	s := newShell(t, 1400)
	ops := &s.app.fakeOps
	vbs := append([]*snmp.Result{{Oid: ".1.3.6.1.2.1.1.1.0", Type: "OctetString", Value: "core"}}, exampleWalk()...)
	ops.opened = map[string]app.OpenedWalk{"/tmp/core.snmprec": {Skipped: 2, First: "line 7: Weird", Ran: app.Ran{
		Targets: []string{"core.snmprec"}, Total: len(vbs),
		Results: []*snmp.BulkResult{{Target: "core.snmprec", Result: &snmp.Result{Oid: "1.3.6.1", Type: "WalkResponse", Value: vbs}}}}}}
	fd := &fakeDialogs{picked: []string{"/tmp/notes.txt"}}
	s.u.files = fd
	o := &s.u.ops
	o.tab.Selected = opWalk
	s.frame()
	s.fromBar(panelAsk, &o.open)
	s.settle("the refusal", func() bool { return len(s.said) > 0 })
	said := s.said
	if len(said) != 1 || !strings.Contains(said[0], "neither a .snmprec") || o.shown != nil {
		t.Errorf("said %q", said)
	}

	fd.picked = []string{"/tmp/core.snmprec"}
	from := len(s.said)
	s.fromBar(panelAsk, &o.open)
	s.settle("the file", func() bool { return o.shown != nil })
	said = s.said[from:]
	if o.shown.file != "core.snmprec" || o.shown.refreshable() || len(said) != 1 || !strings.Contains(said[0], "line 7") {
		t.Fatalf("shown %+v, said %q", o.shown.file, said)
	}
	s.frame()
	if drawn := s.drawn(); !strings.Contains(drawn, "from a file") || strings.Contains(drawn, "New row") {
		t.Error("a file is not said to be one, or offers a row")
	}

	// Its table, chosen in the tree.
	s.u.mib.sel = &mib.Node{Oid: exampleTable, Name: "exampleTable", MibType: "Table"}
	s.frame()
	s.settle("the table", func() bool { return o.shown.table != nil && o.shown.tabled() })
	s.frame()
	if c := o.shown.cards[0]; len(c.rows) != 4 || len(c.walked) != len(vbs) || o.shown.writable() {
		t.Errorf("%d rows, %d varbinds", len(c.rows), len(c.walked))
	}
	if n := len(ops.asked()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

func TestAWalkIsSavedAsAFile(t *testing.T) {
	s := newShell(t, 1400)
	path := t.TempDir() + "/out.snmprec"
	fd := &fakeDialogs{path: path}
	s.u.files = fd
	c := walkExample(s)
	if !c.savable() {
		t.Fatal("a walk just read cannot be saved")
	}
	s.fromBar(panelRead, &c.save)
	// The fake's strings were never octets, as the history's are not. The walk
	// itself said something too, before or after.
	s.settle("the file", func() bool { return strings.Contains(strings.Join(s.said, "|"), "without 4 objects") })
	if name := fd.asked[0].DefaultFilename; !strings.HasPrefix(name, "127.0.0.1-") || !strings.HasSuffix(name, ".snmprec") {
		t.Errorf("named %q", name)
	}
	got, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(got), strings.TrimPrefix(exampleTable, ".")+".1.3.1|2|1\n") {
		t.Errorf("written %q", got)
	}
}
