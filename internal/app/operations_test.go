package app

import (
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

func saveSettings(t *testing.T, a *App, doc map[string]any) {
	t.Helper()
	body, _ := json.Marshal(doc)
	if err := a.StateSave("settings", string(body)); err != nil {
		t.Fatal(err)
	}
}

// The enabled targets are sent one request per identity, as
// groupTargetsByConfig groups them: the same identifiers and the same
// transport go together, in the order their first target is listed, the
// credentials opened.
func TestOperationsAreSentOneRequestPerIdentity(t *testing.T) {
	a := settingsApp(t)
	a.dataDir = t.TempDir()
	sealed, err := a.SettingsSeal([]string{"s3cr3t", "auth-pass-1", "lab"})
	if err != nil {
		t.Fatal(err)
	}
	saveSettings(t, a, map[string]any{
		"community": sealed[0],
		"targets":   "10.0.0.1\n//10.0.0.2\n10.0.0.3 # core\n10.0.0.4:1161\n10.0.0.5\n10.0.0.6",
		"credentialProfiles": []any{map[string]any{"id": "p-ops1", "name": "Ops", "version": "v3",
			"v3": map[string]any{"user": "ops", "secLevel": "AuthNoPriv", "authProto": "SHA", "authPass": sealed[1]}}},
		"targetOverrides": map[string]any{
			"10.0.0.3": map[string]any{"profile": "p-ops1"},
			"10.0.0.5": map[string]any{"community": sealed[2], "retries": 3, "walkRepetitions": 10},
		},
	})
	reqs, targets, err := a.operationRequests(a.loadSettings(), Operation{Kind: OpGet, OID: "1.3.6.1.2.1.1.5.0"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"10.0.0.1", "10.0.0.3", "10.0.0.4:1161", "10.0.0.5", "10.0.0.6"}; !reflect.DeepEqual(targets, want) {
		t.Errorf("targets %v, want %v", targets, want)
	}
	noV3 := snmp.V3Params{AuthProto: "MD5", PrivProto: "DES", SecLevel: "NoAuthNoPriv"}
	want := []snmp.SnmpRequest{
		{Targets: []string{"10.0.0.1", "10.0.0.6"}, OID: "1.3.6.1.2.1.1.5.0", Community: "s3cr3t", Version: "v2c", Port: 161, Timeout: 5, Retries: 1, V3: noV3, Repetitions: 50},
		{Targets: []string{"10.0.0.3"}, OID: "1.3.6.1.2.1.1.5.0", Version: "v3", Port: 161, Timeout: 5, Retries: 1, Repetitions: 50,
			V3: snmp.V3Params{User: "ops", SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: "auth-pass-1", PrivProto: "AES"}},
		{Targets: []string{"10.0.0.4:1161"}, OID: "1.3.6.1.2.1.1.5.0", Community: "s3cr3t", Version: "v2c", Port: 1161, Timeout: 5, Retries: 1, V3: noV3, Repetitions: 50},
		{Targets: []string{"10.0.0.5"}, OID: "1.3.6.1.2.1.1.5.0", Community: "lab", Version: "v2c", Port: 161, Timeout: 5, Retries: 3, V3: noV3, Repetitions: 10},
	}
	if !reflect.DeepEqual(reqs, want) {
		t.Errorf("requests\n %+v\nwant\n %+v", reqs, want)
	}
	// One target alone, with its own identifiers, switched off or not; and none
	// when the list no longer holds it, rather than every other.
	for address, n := range map[string]int{"10.0.0.5": 1, "10.0.0.2": 1, "10.0.0.7": 0} {
		reqs, targets, err := a.operationRequests(a.loadSettings(), Operation{Kind: OpSet, Targets: []string{address}})
		if err != nil || len(reqs) != n || len(targets) != n || n == 1 && !reflect.DeepEqual(reqs[0].Targets, []string{address}) {
			t.Errorf("%s alone: %+v %v %v", address, reqs, targets, err)
		}
	}
}

// An operation reaches every enabled target, and is kept in the history in
// the shape historyStore.add gives an entry, which the History tab reads;
// one that cannot be sent says why and is kept only when something was
// asked of a device.
func TestAnOperationIsSentAndRemembered(t *testing.T) {
	l := newLiveApp(t)
	l.dataDir = t.TempDir()
	d := simtest.Start(t, simulator.Device{Name: "op-target"})
	saveSettings(t, l.App, map[string]any{"targets": d.Target() + " # lab\n//192.0.2.1", "timeout": 2})

	ran, err := l.runOperation(Operation{Kind: OpGet, OID: "1.3.6.1.2.1.1.5.0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ran.Results) != 1 || ran.Results[0].Error != "" || ran.Results[0].Result.Value != "op-target" {
		t.Fatalf("GET sysName.0: %+v", ran.Results[0])
	}
	walked, err := l.runOperation(Operation{Kind: OpWalk, OID: "1.3.6.1.2.1.1"}, nil)
	if err != nil || walked.Total < 7 || walked.Results[0].Result.Type != "WalkResponse" {
		t.Fatalf("WALK system: %d varbinds, %v", walked.Total, err)
	}
	bulk, err := l.runOperation(Operation{Kind: OpGetBulk, OID: "1.3.6.1.2.1.2.2.1.2", MaxRepetitions: 3}, nil)
	if err != nil || bulk.Total != 3 {
		t.Fatalf("GETBULK ifDescr, 3 repetitions: %d varbinds, %v", bulk.Total, err)
	}

	history, err := l.LoadHistory()
	if err != nil || len(history) != 3 {
		t.Fatalf("%d entries kept, %v", len(history), err)
	}
	e := history[2]
	for k, want := range map[string]any{"operation": "GET", "oid": "1.3.6.1.2.1.1.5.0", "version": "v2c", "success": true} {
		if e[k] != want {
			t.Errorf("the GET's %s: %v, want %v", k, e[k], want)
		}
	}
	if !reflect.DeepEqual(e["targets"], []any{d.Target()}) {
		t.Errorf("targets %v", e["targets"])
	}
	if !regexp.MustCompile(`^\d{13}-\d+$`).MatchString(e["id"].(string)) ||
		!regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`).MatchString(e["timestamp"].(string)) {
		t.Errorf("named %v, dated %v", e["id"], e["timestamp"])
	}
	results, _ := e["results"].([]any)
	if len(results) != 1 || results[0].(map[string]any)["result"].(map[string]any)["value"] != "op-target" {
		t.Errorf("results kept %v", e["results"])
	}
	if _, ok := e["totalResults"]; ok {
		t.Error("a GET counts no total")
	}
	if history[1]["totalResults"] != float64(walked.Total) || history[0]["operation"] != "GETBULK" {
		t.Errorf("the walk's total %v, the last %v", history[1]["totalResults"], history[0]["operation"])
	}

	saveSettings(t, l.App, map[string]any{"targets": "//" + d.Target()})
	if _, err := l.runOperation(Operation{Kind: OpGet, OID: "1.3.6.1.2.1.1.5.0"}, nil); !errors.Is(err, ErrNoTargets) {
		t.Errorf("every target off: %v", err)
	}
	saveSettings(t, l.App, map[string]any{"targets": d.Target(), "snmpVersion": "v1"})
	if _, err := l.runOperation(Operation{Kind: OpGetBulk, OID: "1.3.6.1.2.1.2"}, nil); !errors.Is(err, ErrBulkInV1) {
		t.Errorf("GETBULK in v1: %v", err)
	}
	saveSettings(t, l.App, map[string]any{"targets": d.Target(), "community": "enc:" + strings.Repeat("A", 40)})
	if _, err := l.runOperation(Operation{Kind: OpGet, OID: "1.3.6.1.2.1.1.5.0"}, nil); err == nil || !strings.Contains(err.Error(), "cannot be opened") {
		t.Errorf("a community that cannot be opened: %v", err)
	}
	history, _ = l.LoadHistory()
	if len(history) != 4 || history[0]["success"] != false || !strings.Contains(history[0]["error"].(string), "cannot be opened") {
		t.Errorf("what was not sent: %d entries, the last %v", len(history), history[0])
	}
}

// A SET goes with the value typed and the MIB's syntax as its type, is
// remembered with both, and one the device refuses is journalled when the
// service's settings ask for it — never with the value.
func TestASetIsSentRememberedAndAudited(t *testing.T) {
	l := newLiveApp(t)
	l.dataDir = t.TempDir()
	d := simtest.Start(t, simulator.Device{Name: "set-target", WriteCommunity: "private"})
	saveSettings(t, l.App, map[string]any{"targets": d.Target(), "community": "private", "timeout": 2})

	ran, err := l.runOperation(Operation{Kind: OpSet, OID: "1.3.6.1.2.1.1.4.0", Value: "noc@example.net", ValueType: "DisplayString"}, nil)
	if err != nil || len(ran.Results) != 1 || ran.Results[0].Error != "" {
		t.Fatalf("SET sysContact.0: %+v, %v", ran.Results, err)
	}
	read, err := l.runOperation(Operation{Kind: OpGet, OID: "1.3.6.1.2.1.1.4.0"}, nil)
	if err != nil || read.Results[0].Result.Value != "noc@example.net" {
		t.Fatalf("read back: %+v, %v", read.Results[0], err)
	}
	history, _ := l.LoadHistory()
	set := history[1]
	if set["operation"] != "SET" || set["value"] != "noc@example.net" || set["valueType"] != "DisplayString" || set["success"] != true {
		t.Errorf("the SET remembered as %v", set)
	}
	if _, ok := history[0]["value"]; ok {
		t.Error("a GET remembered a value")
	}

	l.serviceCfg.AuditFailedSets = true
	saveSettings(t, l.App, map[string]any{"targets": d.Target(), "community": "public", "timeout": 2})
	refused, err := l.runOperation(Operation{Kind: OpSet, OID: "1.3.6.1.2.1.1.4.0", Value: "secret-value", ValueType: "DisplayString"}, nil)
	if err != nil || refused.Results[0].Error == "" {
		t.Fatalf("a SET with the read community: %+v, %v", refused.Results, err)
	}
	page, err := l.localEngine().Storage().QueryEvents(events.Filter{Kinds: []string{events.KindOperationFailed}})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("journalled %d refusals, %v", len(page.Items), err)
	}
	if e := page.Items[0]; e.Source != d.Target() || e.OID != "1.3.6.1.2.1.1.4.0" || strings.Contains(e.Summary, "secret-value") {
		t.Errorf("journalled %+v", e)
	}
}

// A row is written to the one target whose table it is, with that target's
// own identifiers, and to no other.
func TestARowIsWrittenToItsTargetAlone(t *testing.T) {
	l := newLiveApp(t)
	l.dataDir = t.TempDir()
	one := simtest.Start(t, simulator.Device{Name: "one", WriteCommunity: "private"})
	two := simtest.Start(t, simulator.Device{Name: "two", WriteCommunity: "secret"})
	saveSettings(t, l.App, map[string]any{
		"targets": one.Target() + "\n" + two.Target(), "community": "private", "timeout": 2,
		"targetOverrides": map[string]any{two.Target(): map[string]any{"community": "secret"}},
	})
	vars := []snmp.SetVar{
		{Oid: "1.3.6.1.2.1.1.4.0", Value: "noc@example.net", Type: "DisplayString"},
		{Oid: "1.3.6.1.2.1.1.6.0", Value: "rack 4", Type: "DisplayString"},
	}
	res, err := l.writeRow(two.Target(), vars)
	if err != nil || res.Error != "" {
		t.Fatalf("the row: %+v, %v", res, err)
	}
	read, err := l.runOperation(Operation{Kind: OpGet, OID: "1.3.6.1.2.1.1.6.0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range read.Results {
		want := "rack 4"
		if r.Target == one.Target() {
			want = ""
		}
		if got, _ := r.Result.Value.(string); (got == "rack 4") != (want == "rack 4") {
			t.Errorf("%s reads %q", r.Target, got)
		}
	}
	if _, err := l.writeRow("", vars); !errors.Is(err, ErrNoTargets) {
		t.Errorf("no target: %v", err)
	}
}
