package native

import (
	"encoding/json"
	"slices"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// compared is answered by both targets, in ways that differ.
const compared = "1.3.6.1.4.1.99999.3"

// comparedResults are two targets' answers: a number apart, two addresses,
// a text alike, and an OID only the first has.
func comparedResults(kind string) []*snmp.BulkResult {
	if kind == app.OpGet {
		return []*snmp.BulkResult{
			{Target: "127.0.0.1", Result: &snmp.Result{Oid: compared + ".1", Type: "Integer", Value: int64(10)}},
			{Target: "10.9.0.1", Result: &snmp.Result{Oid: compared + ".1", Type: "Integer", Value: int64(10)}},
		}
	}
	walk := func(vbs ...*snmp.Result) *snmp.Result {
		return &snmp.Result{Oid: compared, Type: "WalkResponse", Value: vbs}
	}
	return []*snmp.BulkResult{
		{Target: "127.0.0.1", Result: walk(
			&snmp.Result{Oid: compared + ".1", Type: "Integer", Value: int64(10)},
			&snmp.Result{Oid: compared + ".2", Type: "IpAddress", Value: "10.0.0.1"},
			&snmp.Result{Oid: compared + ".10", Type: "OctetString", Value: "same"},
			&snmp.Result{Oid: compared + ".4", Type: "Integer", Value: int64(7)},
		)},
		{Target: "10.9.0.1", Result: walk(
			&snmp.Result{Oid: compared + ".1", Type: "Integer", Value: int64(15)},
			&snmp.Result{Oid: compared + ".2", Type: "IpAddress", Value: "10.0.0.2"},
			&snmp.Result{Oid: compared + ".10", Type: "OctetString", Value: "same"},
		)},
	}
}

// testCatalog is the English messages.
func testCatalog(t *testing.T) *i18n.Catalog {
	t.Helper()
	tr := inWords(t, "en")
	return tr
}

// The delta view compares each OID across the targets: how far apart two
// numbers are, an address as text and not as the number it starts with, an
// OID a target did not answer; across three, from the lowest to the highest.
func TestTargetsAreComparedOIDByOID(t *testing.T) {
	labels := map[string]string{"10.9.0.1": "edge"}
	info := map[string]mib.OidInfo{compared + ".1": {Name: "exCount"}}
	cmp := buildComparison(comparedResults(app.OpWalk), info, labels)
	if cmp == nil || !slices.Equal(cmp.labels, []string{"127.0.0.1", "edge"}) || len(cmp.rows) != 4 {
		t.Fatalf("comparison %+v", cmp)
	}
	m := cmp.model(kit.NewTheme(), testCatalog(t), &anonymizer{})
	var got [][]string
	for r := range cmp.rows {
		var line []string
		for c := range m.Columns {
			line = append(line, m.Text(r, c))
		}
		got = append(got, line)
	}
	want := [][]string{
		{compared + ".1", "exCount", "10", "15", "5.00", "50.0%"},
		{compared + ".2", "", "10.0.0.1", "10.0.0.2", "—", "—"},
		{compared + ".10", "", "same", "same", "—", "—"},
		{compared + ".4", "", "7", "—", "—", "—"},
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("row %d: %q, want %q", i, got[i], want[i])
		}
	}
	statuses := []int{cmp.rows[0].status, cmp.rows[1].status, cmp.rows[2].status, cmp.rows[3].status}
	if !slices.Equal(statuses, []int{compareDifferent, compareDifferent, compareIdentical, compareMissing}) {
		t.Errorf("statuses %v", statuses)
	}
	if m.Columns[4].Title != "Delta" || m.Columns[5].Title != "% Diff" {
		t.Errorf("titles %q, %q", m.Columns[4].Title, m.Columns[5].Title)
	}

	three := []*snmp.BulkResult{
		{Target: "a", Result: &snmp.Result{Oid: "1.1", Value: int64(4)}},
		{Target: "b", Result: &snmp.Result{Oid: "1.1", Value: int64(6)}},
		{Target: "c", Result: &snmp.Result{Oid: "1.1", Value: "10"}},
		{Target: "d", Error: "request timeout"},
	}
	cmp = buildComparison(three, nil, nil)
	if r := cmp.rows[0]; len(cmp.targets) != 3 || r.delta != 6 || r.pct != 150 || r.status != compareDifferent {
		t.Errorf("across three: %+v", r)
	}
	if buildComparison(three[2:], nil, nil) != nil {
		t.Error("one target compared with nothing")
	}
}

// The matrix of a walk lays every target's varbinds side by side, the OIDs
// in their order, a row that differs or that a target lacks marked.
func TestAWalkIsLaidOutAcrossItsTargets(t *testing.T) {
	mx := buildMatrix(opWalk, comparedResults(app.OpWalk), nil, nil, "en")
	if mx == nil {
		t.Fatal("no matrix")
	}
	want := []string{compared + ".1", compared + ".2", compared + ".4", compared + ".10"}
	if !slices.Equal(mx.oids, want) || !slices.Equal(mx.differ, []bool{true, true, true, false}) {
		t.Errorf("oids %q, differ %v", mx.oids, mx.differ)
	}
	m := mx.model(kit.NewTheme(), testCatalog(t), &anonymizer{})
	if m.Text(2, 2) != "7" || m.Text(2, 3) != "-" || m.Columns[0].Title != "OID" {
		t.Errorf("row of .4: %q %q", m.Text(2, 2), m.Text(2, 3))
	}
	if buildMatrix(opGet, comparedResults(app.OpGet), nil, nil, "en") != nil {
		t.Error("a GET laid out as a walk")
	}
	if buildMatrix(opWalk, comparedResults(app.OpWalk)[:1], nil, nil, "en") != nil {
		t.Error("one target laid out against nothing")
	}
}

// The results offer the comparisons they allow, and each stays on for the
// next results; the matrix is drawn in place of the targets' answers.
func TestTheComparisonsAreOfferedWhereTheyApply(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	run := func(k int, oid string) {
		o.tab.Selected = k
		o.oid[k].SetText(oid)
		s.frame()
		o.shown = nil
		s.u.runOperation(k, "v2c")
		s.settle("the operation", func() bool { return o.shown != nil })
		s.frame()
	}
	run(opWalk, compared)
	if o.shown.cmp == nil || o.shown.mx == nil {
		t.Fatalf("comparison %v, matrix %v", o.shown.cmp, o.shown.mx)
	}
	s.lookOver(acrossMatrix, 0)
	s.lookOver(acrossDelta, 0)
	if o.shown.across != acrossDelta || o.shown.mx.table.Shown() != 4 || o.shown.cmp.table.Shown() != 4 {
		t.Errorf("on %v, %d and %d rows", o.shown.across, o.shown.mx.table.Shown(), o.shown.cmp.table.Shown())
	}
	run(opGet, compared+".1")
	if o.shown.cmp == nil || o.shown.mx != nil || o.shown.across != acrossDelta {
		t.Errorf("a GET: comparison %v, matrix %v", o.shown.cmp, o.shown.mx)
	}
	if o.shown.cmp.rows[0].status != compareIdentical {
		t.Errorf("the same number: %+v", o.shown.cmp.rows[0])
	}
	run(opWalk, "1.3.6.1.2.1.2.2.1")
	if o.shown.cmp != nil || o.shown.mx != nil {
		t.Error("one target answering compared")
	}
}

// A query is saved under a name, or its operation and OID; loaded, it fills
// its operation and shows it; deleted, it is gone; the document is the
// webview's, which reads it back.
func TestAQueryIsSavedLoadedAndDeleted(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	q := &o.queries
	o.tab.Selected = opGetBulk
	o.oid[opGetBulk].SetText("1.3.6.1.2.1.2.2")
	o.maxRep.SetText("25")
	o.toEnd.Value = true
	s.frame()
	o.bar.show(panelAsk)
	s.frame()
	s.push(&q.add)
	if !q.naming {
		t.Fatal("no name asked")
	}
	q.name.SetText("ports")
	s.press(key.NameReturn, 0)
	said := s.settle("the query", func() bool { return len(q.list) == 1 })
	if !slices.Contains(said, `Query "ports" saved`) || q.naming {
		t.Errorf("said %q", said)
	}
	o.tab.Selected = opGet
	o.oid[opGet].SetText("1.3.6.1.2.1.1.3.0")
	s.frame()
	s.push(&q.add)
	s.push(&q.save)
	if len(q.list) != 2 || q.list[0].Name != "GET 1.3.6.1.2.1.1.3.0" {
		t.Fatalf("unnamed: %+v", q.list)
	}

	var doc []map[string]any
	if err := json.Unmarshal([]byte(s.app.state[queriesKey]), &doc); err != nil || len(doc) != 2 {
		t.Fatalf("document %q: %v", s.app.state[queriesKey], err)
	}
	if p := doc[1]["params"].(map[string]any); doc[1]["operation"] != "GETBULK" || p["maxRepetitions"] != 25.0 || p["nonRepeaters"] != 0.0 || p["toEnd"] != true {
		t.Errorf("written %v", doc[1])
	}
	if _, ok := doc[1]["id"].(float64); !ok {
		t.Errorf("an id the webview cannot read: %v", doc[1]["id"])
	}

	o.maxRep.SetText("10")
	o.toEnd.Value = false
	o.oid[opGetBulk].SetText("")
	from := len(s.said)
	s.fromBar(panelSaved, &q.rows[1].load)
	said = s.said[from:]
	if o.tab.Selected != opGetBulk || o.oid[opGetBulk].Text() != "1.3.6.1.2.1.2.2" || o.maxRep.Text() != "25" || !o.toEnd.Value || o.bar.pop.IsOpen() {
		t.Errorf("loaded: operation %d, %q, %q, open %v", o.tab.Selected, o.oid[opGetBulk].Text(), o.maxRep.Text(), o.bar.pop.IsOpen())
	}
	if !slices.Contains(said, `Query "ports" loaded`) {
		t.Errorf("said %q", said)
	}

	s.fromBar(panelSaved, &q.rows[0].del)
	if len(q.list) != 1 || q.list[0].Name != "ports" {
		t.Errorf("after deleting: %+v", q.list)
	}
	o.tab.Selected = opWalk
	o.oid[opWalk].SetText("1.3.6.1.2.1.17")
	o.walkRep.SetText("10")
	s.u.saveQuery()
	o.walkRep.SetText("")
	if s.u.loadQuery(0); o.walkRep.Text() != "10" {
		t.Errorf("a walk is loaded for %q values at once", o.walkRep.Text())
	}
	webview := `[{"id":1734256791123.4567,"createdAt":"2026-12-15T09:00:00.000Z","lastUsedAt":"2026-12-15T09:00:00.000Z",` +
		`"name":"uptime","operation":"SET","oid":"1.3.6.1.2.1.1.5.0","params":{"value":"core","type":"OctetString"}}]`
	read := readQueries(webview)
	if len(read) != 1 || read[0].ID != 1734256791123.4567 || read[0].Params["value"] != "core" {
		t.Errorf("read %+v", read)
	}
}

// The recent history lists the last five operations, newest first, each
// with what it read, and opens the History tab.
func TestTheRecentHistoryListsTheLastOperations(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	for _, k := range []int{opGet, opGet, opGet, opGet, opWalk, opGet} {
		o.tab.Selected = k
		o.oid[k].SetText("1.3.6.1.2.1.1.3.0")
		s.frame()
		o.shown = nil
		s.u.runOperation(k, "v2c")
		s.settle("the operation", func() bool { return o.shown != nil })
	}
	s.settle("the history", func() bool {
		return len(o.recent.rows) == 5 && o.recent.rows[0].op == "GET" && o.recent.rows[1].op == "WALK"
	})
	first, walk := o.recent.rows[0], o.recent.rows[1]
	if first.value != "8640123" || first.targets != 2 || first.duration != 12 || !first.ok || first.when == "" {
		t.Errorf("a GET: %+v", first)
	}
	if walk.found != "3" || walk.value != "" {
		t.Errorf("a walk: %+v", walk)
	}
	// Pressed again while the list is read again under it, each operation having it read.
	s.settle("the walk in the History tab", func() bool {
		s.fromBar(panelRecent, &o.recent.rows[1].click)
		return tabs[s.u.tab.Selected].id == tabHistory
	})
	rows := recentRows([]map[string]any{{"operation": "SET", "oid": "1.3", "success": false, "timestamp": "bad"}})
	if rows[0].ok || rows[0].when != "" || rows[0].value != "" {
		t.Errorf("a failed SET: %+v", rows[0])
	}
	// Several objects read at once are said by how many.
	rows = recentRows([]map[string]any{{"operation": "GET", "success": true,
		"results": []any{map[string]any{"result": map[string]any{"value": []any{map[string]any{"oid": "1.3"}, map[string]any{"oid": "1.4"}}}}}}})
	if rows[0].found != "2" || rows[0].value != "" {
		t.Errorf("a GET of two objects: %+v", rows[0])
	}
}
