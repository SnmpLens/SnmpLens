package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/snmp"
)

// The identifiers a request is sent with are the renderer's, case for case:
// testdata/effective.json is read by frontend/tests/effective.test.mjs too.
func TestATargetIsAskedWithTheWebviewsIdentifiers(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "effective.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Base  json.RawMessage `json:"base"`
		Cases []struct {
			Name    string `json:"name"`
			Address string `json:"address"`
			Want    struct {
				Request snmp.TestRequest `json:"request"`
				Retries int              `json:"retries"`
				Ref     string           `json:"ref"`
			} `json:"want"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	var d settingsDoc
	if err := json.Unmarshal(table.Base, &d); err != nil {
		t.Fatal(err)
	}
	for _, c := range table.Cases {
		id := targetIdentity(d, c.Address)
		if got := id.request(c.Address); !reflect.DeepEqual(got, c.Want.Request) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.Name, got, c.Want.Request)
		}
		if id.Retries != c.Want.Retries || id.Ref != c.Want.Ref {
			t.Errorf("%s: retries %d ref %q, want %d %q", c.Name, id.Retries, id.Ref, c.Want.Retries, c.Want.Ref)
		}
	}
}

// The credentials are opened with the settings' key before they are sent:
// a sealed string never goes on the wire as a community.
func TestATargetsSealedIdentifiersAreOpened(t *testing.T) {
	a := settingsApp(t)
	a.configDir = t.TempDir()
	sealed, err := a.SettingsSeal([]string{"s3cr3t", "auth-pass-1", "priv-pass-1", "lab-community"})
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"community": sealed[0],
		"credentialProfiles": []any{
			map[string]any{"id": "p-ops1", "name": "Ops", "version": "v3", "v3": map[string]any{
				"user": "ops", "secLevel": "AuthPriv", "authProto": "SHA", "authPass": sealed[1], "privProto": "AES", "privPass": sealed[2]}},
		},
		"targetOverrides": map[string]any{
			"10.0.0.1": map[string]any{"profile": "p-ops1"},
			"10.0.0.2": map[string]any{"community": sealed[3]},
		},
	}
	body, _ := json.Marshal(doc)
	if err := a.StateSave("settings", string(body)); err != nil {
		t.Fatal(err)
	}
	for target, want := range map[string]snmp.TestRequest{
		"192.0.2.1": {Target: "192.0.2.1", Community: "s3cr3t", Version: "v2c", Port: 161, Timeout: 5,
			V3: snmp.V3Params{AuthProto: "MD5", PrivProto: "DES", SecLevel: "NoAuthNoPriv"}},
		"10.0.0.1": {Target: "10.0.0.1", Version: "v3", Port: 161, Timeout: 5,
			V3: snmp.V3Params{User: "ops", SecLevel: "AuthPriv", AuthProto: "SHA", AuthPass: "auth-pass-1", PrivProto: "AES", PrivPass: "priv-pass-1"}},
		"10.0.0.2": {Target: "10.0.0.2", Community: "lab-community", Version: "v2c", Port: 161, Timeout: 5,
			V3: snmp.V3Params{AuthProto: "MD5", PrivProto: "DES", SecLevel: "NoAuthNoPriv"}},
	} {
		got, err := a.targetRequest(target, "")
		if err != nil || got != want {
			t.Errorf("%s: %+v %v\nwant %+v", target, got, err, want)
		}
	}
	// Identifying an address not added yet with a profile picked for it.
	got, err := a.targetRequest("198.51.100.7:1161", "p-ops1")
	if err != nil || got.V3.User != "ops" || got.V3.AuthPass != "auth-pass-1" || got.Port != 1161 || got.Community != "" {
		t.Errorf("with a profile: %+v %v", got, err)
	}
	version, conn, err := a.targetConnection("10.0.0.1")
	if err != nil || version != "v3" || conn.Profile != "p-ops1" || conn.V3.PrivPass != "priv-pass-1" || conn.TimeoutSec != 5 || conn.Retries != 1 {
		t.Errorf("the connection a preset is bound with: %s %+v %v", version, conn, err)
	}
	// What cannot be opened is said, never sent.
	other := settingsApp(t)
	other.configDir = a.configDir
	if _, err := other.targetRequest("192.0.2.1", ""); err == nil || !strings.Contains(err.Error(), "cannot be opened") {
		t.Errorf("a community sealed under another key: %v", err)
	}
}

// The list is read and written as TargetManager.svelte reads and writes it.
func TestTheTargetListIsTheWebviews(t *testing.T) {
	list := parseTargets("10.0.0.1\n\n  //10.0.0.2 # spare \n10.0.0.3 # core # extra\n")
	want := []Target{{"10.0.0.1", "", true}, {"10.0.0.2", "spare", false}, {"10.0.0.3", "core", true}}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("parsed %+v", list)
	}
	if got := serializeTargets(list); got != "10.0.0.1\n//10.0.0.2 # spare\n10.0.0.3 # core" {
		t.Errorf("written %q", got)
	}
}

// A change to the targets writes their four fields and keeps everything
// else as written, the sealed credentials of the overrides included; an
// override moves and goes with its target.
func TestChangingTheTargetsKeepsTheRest(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	doc := `{"community":"enc:AAAA","theme":"dark","targets":"10.0.0.1 # core\n10.0.0.2",
		"targetGroups":[{"id":"default","name":"Default"},{"id":"grp-1","name":"Lab"}],
		"targetGroupAssignments":{"10.0.0.2":"grp-1"},
		"targetOverrides":{"10.0.0.1":{"community":"enc:BBBB","port":1161},"10.0.0.2":{"v3":{"authPass":"enc:CCCC"}}},
		"credentialProfiles":[{"id":"p-ops1","name":"Ops","version":"v2c","community":"enc:DDDD"}]}`
	if err := a.StateSave("settings", doc); err != nil {
		t.Fatal(err)
	}
	b := a.targetBook()
	if len(b.List) != 2 || len(b.Groups) != 2 || b.GroupOf("10.0.0.2") != "grp-1" || b.GroupOf("10.0.0.1") != "default" ||
		!b.HasOverrides("10.0.0.1") || len(b.Profiles) != 1 || b.Profiles[0].Name != "Ops" {
		t.Fatalf("read %+v", b)
	}
	err := a.changeTargets(func(b *TargetBook) error {
		if err := b.Rename("10.0.0.1", "10.0.0.9"); err != nil {
			return err
		}
		if err := b.Add("10.0.0.3", " edge ", "grp-1", "p-ops1"); err != nil {
			return err
		}
		b.SetEnabled("10.0.0.2", false)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	docs, _ := a.StateLoad()
	_ = json.Unmarshal([]byte(docs["settings"]), &got)
	if string(got["community"]) != `"enc:AAAA"` || string(got["theme"]) != `"dark"` || !strings.Contains(string(got["credentialProfiles"]), "enc:DDDD") {
		t.Errorf("the rest was not kept: %s", docs["settings"])
	}
	if string(got["targets"]) != `"10.0.0.9 # core\n//10.0.0.2\n10.0.0.3 # edge"` {
		t.Errorf("targets %s", got["targets"])
	}
	var ov map[string]map[string]any
	_ = json.Unmarshal(got["targetOverrides"], &ov)
	if ov["10.0.0.9"]["community"] != "enc:BBBB" || ov["10.0.0.1"] != nil || ov["10.0.0.3"]["profile"] != "p-ops1" ||
		ov["10.0.0.2"]["v3"].(map[string]any)["authPass"] != "enc:CCCC" {
		t.Errorf("overrides %s", got["targetOverrides"])
	}
	b = a.targetBook()
	if b.GroupOf("10.0.0.3") != "grp-1" || b.Profile("10.0.0.3") != "p-ops1" {
		t.Errorf("the new target: group %s profile %s", b.GroupOf("10.0.0.3"), b.Profile("10.0.0.3"))
	}
	// A duplicate is refused, and nothing is written.
	err = a.changeTargets(func(b *TargetBook) error { return b.Rename("10.0.0.9", "10.0.0.3") })
	var dup *DuplicateTargetError
	if !errors.Is(err, ErrDuplicateTarget) || !errors.As(err, &dup) || dup.Address != "10.0.0.3" {
		t.Errorf("renaming onto another target: %v", err)
	}
	if err := a.changeTargets(func(b *TargetBook) error { return b.Add("10.0.0.2", "", "", "") }); !errors.Is(err, ErrDuplicateTarget) {
		t.Errorf("adding a target twice: %v", err)
	}
	// Removing takes the override and the group with the target.
	_ = a.changeTargets(func(b *TargetBook) error { b.Remove("10.0.0.9", "10.0.0.2"); return nil })
	b = a.targetBook()
	if len(b.List) != 1 || b.override("10.0.0.9") != nil || b.override("10.0.0.2") != nil || b.Assignments["10.0.0.2"] != "" {
		t.Errorf("after removing: %+v %v", b.List, b.overrides)
	}
}

// Assigning a profile drops the target's own credentials and keeps its
// transport; taking it away leaves nothing when nothing else was there.
func TestAProfileReplacesATargetsOwnCredentials(t *testing.T) {
	b := readTargetBook(settingsDoc{})
	b.overrides["10.0.0.1"] = json.RawMessage(`{"community":"enc:X","snmpVersion":"v1","v3":{},"port":1161}`)
	b.AssignProfile("10.0.0.1", "p-ops1")
	if got := string(b.overrides["10.0.0.1"]); got != `{"port":1161,"profile":"p-ops1"}` {
		t.Errorf("given a profile: %s", got)
	}
	b.AssignProfile("10.0.0.1", "")
	if got := string(b.overrides["10.0.0.1"]); got != `{"port":1161}` {
		t.Errorf("profile taken away: %s", got)
	}
	b.overrides["10.0.0.2"] = json.RawMessage(`{"profile":"p-ops1"}`)
	b.AssignProfile("10.0.0.2", "")
	if _, ok := b.overrides["10.0.0.2"]; ok {
		t.Error("an empty override was kept")
	}
}

// Groups: made, renamed, removed with their targets going back to the
// default one, which is neither renamed nor removed; import skips what the
// list holds.
func TestTheGroupsAndTheImport(t *testing.T) {
	b := readTargetBook(settingsDoc{})
	if len(b.List) != 1 || b.List[0].Address != "127.0.0.1" || len(b.Groups) != 1 {
		t.Fatalf("the defaults: %+v %+v", b.List, b.Groups)
	}
	id, err := b.AddGroup(" Lab ", time.UnixMilli(42))
	if err != nil || id != "grp-42" || b.Groups[1].Name != "Lab" {
		t.Fatalf("added %s %v %+v", id, err, b.Groups)
	}
	if _, err := b.AddGroup("  ", time.Now()); err == nil {
		t.Error("a group with no name")
	}
	added, skipped := b.Import("10.0.0.1 # a\n\n127.0.0.1\n10.0.0.2", id)
	if added != 2 || skipped != 1 || b.GroupOf("10.0.0.1") != id || b.List[1].Label != "a" {
		t.Errorf("imported %d skipped %d: %+v", added, skipped, b.List)
	}
	b.RenameGroup(id, "Bench")
	b.RenameGroup(defaultGroup, "Other")
	if b.Groups[1].Name != "Bench" || b.Groups[0].Name != "Default" {
		t.Errorf("renamed %+v", b.Groups)
	}
	b.Move("127.0.0.1", id)
	b.Move("127.0.0.1", "grp-none")
	b.RemoveGroup(defaultGroup)
	b.RemoveGroup(id)
	if len(b.Groups) != 1 || b.GroupOf("10.0.0.1") != defaultGroup || b.GroupOf("127.0.0.1") != defaultGroup {
		t.Errorf("after removing the group: %+v %+v", b.Groups, b.Assignments)
	}
}
