package native

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/snmp"
)

// The notifications the filters leave are written as TrapPanel.svelte
// writes them: as CSV with their varbinds OID=value, and as the JSON the list
// keeps, the payload as it came.
func TestTheTrapsAreExportedAsTheWebviewExportsThem(t *testing.T) {
	s := newShell(t, 1280)
	s.u.m.onEvent("newTrap", trap("10.0.0.1", "2c", "Trap", ".1.3.6.1.6.3.1.1.5.3",
		snmp.Result{Oid: ".1.3.6.1.2.1.2.2.1.2.3", Type: "OctetString", Value: "=Gi0/3, uplink"}))
	s.u.m.onEvent("newTrap", trap("10.0.0.2", "3", "Inform", ".1.3.6.1.4.1.9.9.41.2.0.1"))
	s.settle("the traps", func() bool { return len(s.u.traps.list) == 2 })
	s.u.tab.Selected = indexOf(tabTraps)
	s.frame()
	p := &s.u.traps
	dir := t.TempDir()
	fd := &fakeDialogs{path: filepath.Join(dir, "traps.csv")}
	s.u.files = fd

	p.pdu.Selected = 1 // Trap
	s.frame()
	s.push(&p.exportCSV)
	s.settle("the CSV", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	b, _ := os.ReadFile(fd.path)
	lines := strings.Split(string(b), "\n")
	if len(lines) != 2 || lines[0] != "Timestamp,Source,Version,Type,Variables" {
		t.Fatalf("the CSV:\n%s", b)
	}
	if want := `,10.0.0.1,2c,Trap,".1.3.6.1.2.1.1.3.0=8640123; .1.3.6.1.6.3.1.1.4.1.0="".1.3.6.1.6.3.1.1.5.3""; .1.3.6.1.2.1.2.2.1.2.3=""=Gi0/3, uplink"""`; !strings.HasSuffix(lines[1], want) {
		t.Errorf("the trap:\n%s\nwant it ending\n%s", lines[1], want)
	}

	p.pdu.Selected = 0
	s.frame()
	fd.mu.Lock()
	fd.path = filepath.Join(dir, "traps.json")
	fd.mu.Unlock()
	s.push(&p.exportJSON)
	s.settle("the JSON", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	b, _ = os.ReadFile(fd.path)
	var recs []map[string]any
	if err := json.Unmarshal(b, &recs); err != nil || len(recs) != 2 {
		t.Fatalf("the JSON (%v):\n%s", err, b)
	}
	if recs[1]["source"] != "10.0.0.1" || recs[1]["id"] == "" || recs[0]["pduType"] != "Inform" {
		t.Errorf("the records %v", recs)
	}
	if v := recs[1]["variables"].([]any)[0].(map[string]any)["value"]; v != 8640123.0 {
		t.Errorf("a number written as %v", v)
	}
	if !strings.HasPrefix(fd.asked[1].DefaultFilename, "traps-") || !strings.HasSuffix(fd.asked[1].DefaultFilename, ".json") {
		t.Errorf("proposed %q", fd.asked[1].DefaultFilename)
	}
}

// The events listed are written as EventsPanel.svelte writes them.
func TestTheEventsAreExportedAsTheWebviewExportsThem(t *testing.T) {
	got := eventsCSV([]events.Event{
		{Ts: "2026-12-15T10:00:00Z", Severity: "major", Category: "trap", Kind: "trap.received", Source: "10.0.0.1",
			OID: "1.3.6.1.6.3.1.1.5.3", Summary: "-linkDown, on Gi0/3"},
		{Ts: "2026-12-15T10:01:00Z", Severity: "info", Category: "system", Kind: "app.started", Summary: "started"},
	})
	want := "timestamp,severity,category,kind,source,oid,summary\n" +
		`2026-12-15T10:00:00Z,major,trap,trap.received,10.0.0.1,1.3.6.1.6.3.1.1.5.3,"'-linkDown, on Gi0/3"` + "\n" +
		"2026-12-15T10:01:00Z,info,system,app.started,,,started"
	if got != want {
		t.Errorf("the events:\n%s\nwant\n%s", got, want)
	}
}

// The history is exported as HistoryExportModal.svelte offers it: every
// entry, those the filters leave or those selected, as JSON or CSV, copied
// or saved.
func TestTheHistoryIsExportedAsTheWebviewExportsIt(t *testing.T) {
	s := newShell(t, 1400)
	s.app.keep(
		walkEntry("b", "2026-12-15T09:30:00.000Z", map[string]any{".1.3.6.1.2.1.2.2.1.10.1": 5.0, ".1.3.6.1.2.1.2.2.1.10.2": 9.0}),
		map[string]any{"id": "get", "operation": "GET", "oid": "1.3.6.1.2.1.1.5.0", "success": true, "duration": 12.0,
			"timestamp": "2026-12-15T09:20:00.000Z", "targets": []any{"10.0.0.1", "10.0.0.2"}, "version": "v2c",
			"results": []any{map[string]any{"target": "10.0.0.1", "result": map[string]any{"oid": "1.3.6.1.2.1.1.5.0", "type": "OctetString", "value": "=core"}}}},
		map[string]any{"id": "bad", "operation": "GET", "oid": "1.3.6.1.2.1.1.6.0", "success": false, "error": "timeout",
			"timestamp": "2026-12-15T09:10:00.000Z", "targets": []any{"10.0.0.3"}},
	)
	p := openHistory(s, 3)
	s.push(&p.exportBtn)
	x := p.export
	if x == nil {
		t.Fatal("no dialog")
	}
	// The walk was listed without what it found: it is read before it is written.
	if !p.entry("b").cut {
		t.Fatal("the walk is listed whole")
	}
	s.settle("the entries", func() bool { return x.text != "" })
	var all []map[string]any
	if err := json.Unmarshal([]byte(x.text), &all); err != nil || len(all) != 3 || all[1]["id"] != "get" || all[0]["results"] == nil || all[0]["cut"] != nil {
		t.Fatalf("every entry as JSON (%v):\n%s", err, x.text)
	}

	x.format.Selected = formatCSV
	s.frame()
	lines := strings.Split(x.text, "\r\n")
	if len(lines) != 4 || lines[0] != "timestamp,operation,targets,oid,name,value,version,durationMs,success,error" {
		t.Fatalf("as CSV:\n%s", x.text)
	}
	if lines[2] != "2026-12-15T09:20:00.000Z,GET,\"10.0.0.1; 10.0.0.2\",1.3.6.1.2.1.1.5.0,1.3.6.1.2.1.1.5.0,'=core,v2c,12,true," {
		t.Errorf("the GET: %q", lines[2])
	}
	if lines[3] != "2026-12-15T09:10:00.000Z,GET,10.0.0.3,1.3.6.1.2.1.1.6.0,1.3.6.1.2.1.1.6.0,,,,false,timeout" {
		t.Errorf("the error: %q", lines[3])
	}
	if !strings.HasPrefix(lines[1], "2026-12-15T09:30:00.000Z,WALK,") || !strings.Contains(lines[1], ",2,") {
		t.Errorf("the walk: %q", lines[1])
	}

	// The selected scope is the selection; with none it cannot be chosen.
	x.scope.Selected = scopeSelected
	s.frame()
	if x.scope.Selected != scopeAll {
		t.Error("the selected scope with nothing selected")
	}
	p.selected = map[string]bool{"bad": true}
	x.scope.Selected = scopeSelected
	s.frame()
	if strings.Count(x.text, "\r\n") != 1 || !strings.Contains(x.text, "timeout") {
		t.Errorf("the selection:\n%s", x.text)
	}

	s.push(&x.copy)
	if _, got, ok := s.r.WriteClipboard(); !ok || !strings.Contains(string(got), "timeout") || p.export != nil {
		t.Errorf("copied %q, the dialog %v", got, p.export)
	}

	dir := t.TempDir()
	fd := &fakeDialogs{path: filepath.Join(dir, "h.json")}
	s.u.files = fd
	s.push(&p.exportBtn)
	s.settle("the entries", func() bool { return p.export.text != "" })
	s.push(&p.export.download)
	s.settle("the file", func() bool { return slices.Contains(s.said, s.u.tr.T("history.downloaded")) })
	if b, _ := os.ReadFile(fd.path); !strings.HasPrefix(string(b), "[\n  {") {
		t.Errorf("saved:\n%s", b)
	}
	if name := fd.asked[0].DefaultFilename; !strings.HasPrefix(name, "snmp-history-") || !strings.HasSuffix(name, ".json") || len(name) != len("snmp-history-2026-12-15.json") {
		t.Errorf("proposed %q", name)
	}
}
