package native

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// The results are written as ResultsDisplay.svelte writes them, a GET's a
// line a target and a walk's a line a varbind, an error in its place.
func TestTheResultsAreExportedAsTheWebviewExportsThem(t *testing.T) {
	get := []*snmp.BulkResult{
		{Target: "10.0.0.1", Result: &snmp.Result{Oid: ".1.3.6.1.2.1.1.5.0", Type: "OctetString", Value: "=core, sw"}},
		{Target: "10.0.0.2", Result: &snmp.Result{Oid: ".1.3.6.1.2.1.1.3.0", Type: "TimeTicks", Value: uint64(4200)}},
		{Target: "10.0.0.3", Error: "request timeout"},
	}
	if got, want := resultsCSV(opGet, get), "Target,OID,Type,Value,Error\n"+
		`10.0.0.1,.1.3.6.1.2.1.1.5.0,OctetString,"'=core, sw",`+"\n"+
		"10.0.0.2,.1.3.6.1.2.1.1.3.0,TimeTicks,4200,\n"+
		"10.0.0.3,,,,request timeout"; got != want {
		t.Errorf("a GET's CSV:\n%s\nwant\n%s", got, want)
	}
	if got, want := resultsText(opGet, get), "--- Target: 10.0.0.1 ---\n  .1.3.6.1.2.1.1.5.0 = OctetString: =core, sw\n\n"+
		"--- Target: 10.0.0.2 ---\n  .1.3.6.1.2.1.1.3.0 = TimeTicks: 4200\n\n"+
		"--- Target: 10.0.0.3 ---\n  Error: request timeout\n"; got != want {
		t.Errorf("a GET's text:\n%q\nwant\n%q", got, want)
	}

	walk := []*snmp.BulkResult{
		{Target: "10.0.0.1", Result: &snmp.Result{Value: []*snmp.Result{
			{Oid: ".1.3.6.1.2.1.2.2.1.2.1", Type: "OctetString", Value: "lo"},
			{Oid: ".1.3.6.1.2.1.2.2.1.5.1", Type: "Gauge32", Value: uint64(10000000)},
		}}},
		{Target: "10.0.0.2", Error: "no such, name"},
	}
	if got, want := resultsCSV(opWalk, walk), "Target,OID,Type,Value\n"+
		"10.0.0.1,.1.3.6.1.2.1.2.2.1.2.1,OctetString,lo\n"+
		"10.0.0.1,.1.3.6.1.2.1.2.2.1.5.1,Gauge32,10000000\n"+
		`10.0.0.2,,,"Error: no such, name"`; got != want {
		t.Errorf("a walk's CSV:\n%s\nwant\n%s", got, want)
	}
	if got := resultsText(opWalk, walk); !strings.Contains(got, "  .1.3.6.1.2.1.2.2.1.5.1 = Gauge32: 10000000\n  (2 results)\n") {
		t.Errorf("a walk's text:\n%s", got)
	}
}

// A walk of a table exports the table as the screen shows it, a value as it
// was read, and copies it for Word.
func TestATablesExportsAreWhatTheScreenShows(t *testing.T) {
	s := newShell(t, 1400)
	walkExample(s)
	o := &s.u.ops
	dir := t.TempDir()
	fd := &fakeDialogs{path: filepath.Join(dir, "table.csv")}
	s.u.files = fd

	s.fromBar(panelRead, &o.exports.tableCSV)
	s.settle("the table's CSV", func() bool { return slices.Contains(s.said, "Table exported as CSV") })
	b, err := os.ReadFile(fd.path)
	if err != nil {
		t.Fatal(err)
	}
	want := "exIndex,exIndex,exName,exState,exStatus\n#1,1,port-1,1,1\n#2,1,port-2,,1\n#10,2,port-10,1,1\n3.1.2,5,port-3.1.2,1,1"
	if string(b) != want {
		t.Errorf("the table's CSV:\n%s\nwant\n%s", b, want)
	}
	if name := fd.asked[0].DefaultFilename; !strings.HasPrefix(name, "snmp-table-") || !strings.HasSuffix(name, ".csv") {
		t.Errorf("proposed %q", name)
	}

	fd.mu.Lock()
	fd.path = filepath.Join(dir, "walk.txt")
	fd.mu.Unlock()
	s.fromBar(panelRead, &o.exports.text)
	s.settle("the text", func() bool { return slices.Contains(s.said, "Results exported as text") })
	if b, _ := os.ReadFile(fd.path); !strings.HasPrefix(string(b), "--- Target: 127.0.0.1 ---\n") {
		t.Errorf("the text:\n%s", b)
	}
	if name := fd.asked[1].DefaultFilename; !strings.HasPrefix(name, "snmp-walk-") {
		t.Errorf("proposed %q", name)
	}

	// Gio's clipboard holds text alone: on Linux the table goes as
	// tab-separated lines, which LibreOffice pastes as a table.
	s.fromBar(panelRead, &o.exports.word)
	if _, got, ok := s.r.WriteClipboard(); !ok || !strings.HasPrefix(string(got), "exIndex\texIndex\texName") {
		t.Errorf("copied %q", got)
	}

	// Where the system takes HTML (Windows, macOS), the table goes as HTML
	// with the same text beside it, and Gio's clipboard is left alone.
	var markup, plain string
	s.u.rich = func(m, p string) error { markup, plain = m, p; return nil }
	s.fromBar(panelRead, &o.exports.word)
	if !strings.HasPrefix(markup, "<table") || !strings.Contains(markup, "<th>exName</th>") || !strings.Contains(markup, "<td>port-10</td>") {
		t.Errorf("the HTML offered: %q", markup)
	}
	if !strings.HasPrefix(plain, "exIndex\texIndex\texName") {
		t.Errorf("the text beside it: %q", plain)
	}
	if _, _, ok := s.r.WriteClipboard(); ok {
		t.Error("the table went to Gio's clipboard as well")
	}
}

// The comparisons are written as ResultsComparison.svelte writes them: the
// delta view's raw values, delta and status, and the matrix as shown; both
// headed by the targets' addresses.
func TestTheComparisonsAreExportedAsTheWebviewExportsThem(t *testing.T) {
	info := map[string]mib.OidInfo{compared + ".1": {Name: "exCount"}}
	cmp := buildComparison(comparedResults(app.OpWalk), info, map[string]string{"10.9.0.1": "edge"}, "en")
	want := "OID,Name,127.0.0.1,10.9.0.1,Delta,% Diff,Status\n" +
		compared + ".1,exCount,10,15,5.00,50.0%,different\n" +
		compared + ".2,,10.0.0.1,10.0.0.2,,,different\n" +
		compared + ".10,,same,same,,,identical\n" +
		compared + ".4,,7,,,,missing"
	if got := cmp.csv(); got != want {
		t.Errorf("the delta view:\n%s\nwant\n%s", got, want)
	}

	mx := buildMatrix(opWalk, comparedResults(app.OpWalk), nil, map[string]string{"10.9.0.1": "edge"}, "en")
	want = "OID,Name,127.0.0.1,10.9.0.1\n" +
		compared + ".1,,10,15\n" + compared + ".2,,10.0.0.1,10.0.0.2\n" + compared + ".4,,7,\n" + compared + ".10,,same,same"
	if got := mx.csv(); got != want {
		t.Errorf("the matrix:\n%s\nwant\n%s", got, want)
	}

	rows := []diffRow{{oid: ".1.3", a: "=x", b: "y,z", status: "modified"}, {oid: ".1.4", b: "1", status: "added"}}
	if got := diffCSV(rows); got != "Status,OID,Value A,Value B\nmodified,.1.3,'=x,\"y,z\"\nadded,.1.4,,1" {
		t.Errorf("two walks:\n%s", got)
	}
}
