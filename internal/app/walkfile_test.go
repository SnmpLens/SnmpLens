package app

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// Several OIDs are read in one request: a line each, in the order they were
// written, one in error saying so without costing the others, and an entry
// of the history like a GET's.
func TestSeveralOIDsAreReadAtOnce(t *testing.T) {
	live := newLiveApp(t)
	live.dataDir = t.TempDir()
	l := &Lifecycle{a: live.App}
	d := simtest.Start(t, simulator.Device{Name: "many"})
	saveSettings(t, live.App, map[string]any{"targets": d.Target(), "timeout": 1, "retries": 0})
	ran, err := l.RunOperation(Operation{Kind: OpGet, OID: "1.3.6.1.2.1.1.5.0, sysName  1.3.6.1.2.1.1.99.0;1.3.6.1.2.1.1.7.0 1.3.6.1.2.1.1.5.0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ran.Results) != 1 || ran.Results[0].Error != "" || ran.Results[0].Result.Type != "GetResponse" {
		t.Fatalf("answered %+v", ran.Results)
	}
	list, _ := ran.Results[0].Result.Value.([]*snmp.Result)
	if len(list) != 4 {
		t.Fatalf("%d lines", len(list))
	}
	if list[0].Value != "many" || list[1].Type != "Error" || list[2].Type != "NoSuchObject" || list[3].Type != "Integer" {
		t.Errorf("read %+v %+v %+v %+v", *list[0], *list[1], *list[2], *list[3])
	}
	entries, err := l.RecentHistory(5)
	if err != nil || len(entries) != 1 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	if entries[0]["oid"] != "1.3.6.1.2.1.1.5.0, sysName, 1.3.6.1.2.1.1.99.0, 1.3.6.1.2.1.1.7.0" {
		t.Errorf("remembered as %v", entries[0]["oid"])
	}

	// Quiet, it answers as well and leaves nothing.
	if ran, err := l.RunOperation(Operation{Kind: OpWalk, OID: "1.3.6.1.2.1.1", Quiet: true}, nil); err != nil || ran.Total == 0 {
		t.Fatalf("quiet: %+v, %v", ran, err)
	}
	if entries, _ := l.RecentHistory(5); len(entries) != 1 {
		t.Errorf("a quiet operation is in the history: %d entries", len(entries))
	}

	// A device that does not answer is in error whole, with more OIDs than one
	// request takes too: those it was not asked for are not errors of their own.
	d.Stop()
	oids := make([]string, 2*snmp.MaxVarbindsPerGet)
	for i := range oids {
		oids[i] = fmt.Sprintf("1.3.6.1.2.1.2.2.1.10.%d", i+1)
	}
	for _, asked := range []string{"1.3.6.1.2.1.1.5.0 1.3.6.1.2.1.1.7.0", strings.Join(oids, " ")} {
		ran, err = l.RunOperation(Operation{Kind: OpGet, OID: asked}, nil)
		if err != nil || len(ran.Results) != 1 || !strings.HasPrefix(ran.Results[0].Error, "get failed: ") || ran.Results[0].Result != nil {
			t.Errorf("silent: %+v, %v", ran.Results[0], err)
		}
	}
}

// A walk saved and opened again is the walk: the same OIDs, types and
// octets, binary strings included, as a target's answer named after the file
// and an entry of the history two walks are compared in.
func TestAWalkIsSavedAndOpenedAgain(t *testing.T) {
	live := newLiveApp(t)
	live.dataDir = t.TempDir()
	l := &Lifecycle{a: live.App}
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24"})
	saveSettings(t, live.App, map[string]any{"targets": d.Target()})
	ran, err := l.RunOperation(Operation{Kind: OpWalk, OID: "1.3.6.1.2.1.2"}, nil)
	if err != nil || ran.Total < 100 {
		t.Fatalf("walked %d, %v", ran.Total, err)
	}
	walked := ran.Results[0].Result.Value.([]*snmp.Result)
	data, left := WalkFile(walked)
	if left != 0 {
		t.Errorf("%d varbinds were left out", left)
	}
	path := filepath.Join(t.TempDir(), "switch.snmprec")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := l.OpenWalk(path)
	if err != nil || got.Skipped != 0 {
		t.Fatalf("opened: %d skipped (%s), %v", got.Skipped, got.First, err)
	}
	if got.Results[0].Target != "switch.snmprec" || got.Results[0].Result.Oid != "1.3.6.1.2.1.2" || got.Total != len(walked) {
		t.Errorf("opened as %s, %s, %d of %d", got.Results[0].Target, got.Results[0].Result.Oid, got.Total, len(walked))
	}
	for i, r := range got.Results[0].Result.Value.([]*snmp.Result) {
		if !reflect.DeepEqual(r, walked[i]) {
			t.Fatalf("varbind %d: %+v, want %+v", i, *r, *walked[i])
		}
	}
	entries, _ := l.RecentHistory(1)
	if len(entries) != 1 || entries[0]["operation"] != OpWalk || entries[0]["file"] != true {
		t.Errorf("remembered %+v", entries)
	}
}

func TestAWalkThatCannotBeReadSaysWhy(t *testing.T) {
	live := newLiveApp(t)
	live.dataDir = t.TempDir()
	l := &Lifecycle{a: live.App}
	dir := t.TempDir()
	open := func(name, text string) (OpenedWalk, error) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return l.OpenWalk(path)
	}
	w, err := open("walk.txt", ".1.3.6.1.2.1.1.5.0 = STRING: \"core\"\n.1.3.6.1.2.1.1.3.0 = Timeticks: (100) 0:00:01.00\n.1.3.6.1.2.1.1.7.0 = Weird: 3\n")
	if err != nil || w.Total != 2 || w.Skipped != 1 || !strings.Contains(w.First, "line 3") {
		t.Errorf("snmpwalk's: %+v, %v", w, err)
	}
	if w.Results[0].Result.Oid != "1.3.6.1.2.1.1" {
		t.Errorf("the base is %s", w.Results[0].Result.Oid)
	}
	for name, text := range map[string]string{
		"notes.txt": "nothing like a walk",
		"named.txt": "SNMPv2-MIB::sysName.0 = STRING: core\n",
		"empty.txt": "",
	} {
		if _, err := open(name, text); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if entries, _ := l.RecentHistory(9); len(entries) != 1 {
		t.Errorf("%d entries, want the one walk read", len(entries))
	}
}
