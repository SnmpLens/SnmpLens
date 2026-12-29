package app

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// Where a target is goes with it: through a change that says nothing of it, to
// its new address, and away when it is removed, so that the next target at that
// address is not said to be there.
func TestAPlaceLivesAsLongAsItsTarget(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	saveSettings(t, a, map[string]any{
		"theme": "dark", "targets": "10.0.0.1 # core\n10.0.0.2\n10.0.0.3",
		"targetLocations": map[string]any{
			"10.0.0.1": map[string]any{"site": " HQ ", "rack": "4", "unit": "38", "notes": "a\r\nb"},
			"10.0.0.2": "not a place",
			"10.0.0.9": map[string]any{"site": "Gone"},
		},
	})
	b := a.targetBook()
	want := TargetPlace{Site: "HQ", Rack: "4", Unit: "38", Notes: "a\nb"}
	if got := b.Place("10.0.0.1"); got != want {
		t.Errorf("read %+v, want %+v", got, want)
	}
	if !b.Place("10.0.0.2").Empty() || !b.Place("10.0.0.9").Empty() {
		t.Error("a place was read from what is none, or for a target the list does not hold")
	}
	change := func(f func(*TargetBook) error) {
		t.Helper()
		if err := a.changeTargets(f); err != nil {
			t.Fatal(err)
		}
	}
	change(func(b *TargetBook) error { b.SetLabel("10.0.0.1", "core-1"); return b.Rename("10.0.0.1", "10.0.0.10") })
	b = a.targetBook()
	if b.Place("10.0.0.10") != want || !b.Place("10.0.0.1").Empty() {
		t.Errorf("renamed: %+v and %+v", b.Place("10.0.0.10"), b.Place("10.0.0.1"))
	}
	change(func(b *TargetBook) error {
		b.SetPlace("10.0.0.3", TargetPlace{Site: "x\ny\x07", Notes: strings.Repeat("é", MaxPlaceNotes+5)})
		b.SetPlace("10.0.0.4", TargetPlace{Site: "nowhere"})
		return nil
	})
	b = a.targetBook()
	if p := b.Place("10.0.0.3"); p.Site != "x y" || len([]rune(p.Notes)) != MaxPlaceNotes {
		t.Errorf("kept %q and notes of %d", p.Site, len([]rune(p.Notes)))
	}
	if !b.Place("10.0.0.4").Empty() {
		t.Error("a place kept for no target")
	}
	change(func(b *TargetBook) error { b.Remove("10.0.0.10"); b.SetPlace("10.0.0.3", TargetPlace{}); return nil })
	change(func(b *TargetBook) error { return b.Add("10.0.0.10", "", "", "") })
	if p := a.targetBook().Place("10.0.0.10"); !p.Empty() {
		t.Errorf("a target added again is said to be at %+v", p)
	}
	docs, _ := a.StateLoad()
	if !strings.Contains(docs["settings"], `"theme":"dark"`) || strings.Contains(docs["settings"], "HQ") {
		t.Errorf("written %s", docs["settings"])
	}
}

// What a register of assets calls a target goes with it as its place does, and stays when a
// version that knows nothing of it writes the places, whole.
func TestAnAssetIDLivesAsLongAsItsTarget(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	saveSettings(t, a, map[string]any{
		"targets":         "10.0.0.1\n10.0.0.2\n10.0.0.3",
		"targetLocations": map[string]any{"10.0.0.1": map[string]any{"site": "HQ"}},
		"targetAssets":    map[string]any{"10.0.0.1": " INV-001 ", "10.0.0.2": 12, "10.0.0.9": "INV-009"},
	})
	b := a.targetBook()
	if b.Asset("10.0.0.1") != "INV-001" || b.Asset("10.0.0.2")+b.Asset("10.0.0.9") != "" || !b.Assets() {
		t.Errorf("read %v", b.assets)
	}
	if !b.Place("10.0.0.3").Empty() {
		t.Error("placed")
	}
	change := func(f func(*TargetBook)) *TargetBook {
		t.Helper()
		if err := a.changeTargets(func(b *TargetBook) error { f(b); return nil }); err != nil {
			t.Fatal(err)
		}
		return a.targetBook()
	}
	b = change(func(b *TargetBook) {
		if err := b.Rename("10.0.0.1", "10.0.0.10"); err != nil {
			t.Error(err)
		}
		b.SetAsset("10.0.0.3", strings.Repeat("9", MaxPlaceField+5)+"\n")
		b.SetAsset("10.0.0.4", "of no target")
	})
	if b.Asset("10.0.0.10") != "INV-001" || b.Asset("10.0.0.1")+b.Asset("10.0.0.4") != "" || len(b.Asset("10.0.0.3")) != MaxPlaceField {
		t.Errorf("after its other address: %v", b.assets)
	}
	// As a window of an earlier version does.
	if err := a.changeSettings(func(d settingsDoc) error {
		return d.set(map[string]any{"10.0.0.10": map[string]any{"site": "Lyon"}}, "targetLocations")
	}); err != nil {
		t.Fatal(err)
	}
	if b = a.targetBook(); b.Asset("10.0.0.10") != "INV-001" || b.Place("10.0.0.10").Site != "Lyon" {
		t.Errorf("%v at %+v", b.assets, b.Place("10.0.0.10"))
	}
	change(func(b *TargetBook) { b.Remove("10.0.0.10"); b.SetAsset("10.0.0.3", " ") })
	if b = change(func(b *TargetBook) { _ = b.Add("10.0.0.10", "", "", "") }); b.Assets() {
		t.Errorf("left: %v", b.assets)
	}
}

// Settings that never held a place are not given an empty list of them.
func TestNoPlaceIsWrittenWhereNoneWasGiven(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.1"})
	if err := a.changeTargets(func(b *TargetBook) error { b.SetEnabled("10.0.0.1", false); return nil }); err != nil {
		t.Fatal(err)
	}
	if docs, _ := a.StateLoad(); strings.Contains(docs["settings"], "targetLocations") || strings.Contains(docs["settings"], assetsField) {
		t.Errorf("written %s", docs["settings"])
	}
}

// A backup carries the places as it does the rest of the settings.
func TestABackupCarriesThePlaces(t *testing.T) {
	src := newBackupApp(t)
	saveSettings(t, src, map[string]any{"targets": "10.0.0.1", "targetLocations": map[string]any{"10.0.0.1": map[string]any{"room": "B12"}}})
	state, secrets, err := src.rendererBackup()
	if err != nil {
		t.Fatal(err)
	}
	dst := newBackupApp(t)
	if problems, failed := dst.applyRendererBackup(state, secrets); len(problems)+len(failed) > 0 {
		t.Fatalf("%v %v", problems, failed)
	}
	if p := dst.targetBook().Place("10.0.0.1"); p.Room != "B12" {
		t.Errorf("restored %+v", p)
	}
}

// What the dialog says a target is asked with is what it is asked with: the
// table of cases targetIdentity is held to.
func TestWhatATargetIsAskedWithIsSaidAsItIs(t *testing.T) {
	raw, err := os.ReadFile("testdata/effective.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Base  settingsDoc `json:"base"`
		Cases []struct{ Name, Address string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	b := readTargetBook(table.Base)
	named := 0
	for _, c := range table.Cases {
		id, got := targetIdentity(table.Base, c.Address), b.Access(c.Address)
		if got.Ref != id.Ref || got.Version != id.SnmpVersion || got.Port != id.Port || got.Timeout != id.Timeout || got.Retries != id.Retries {
			t.Errorf("%s: said %+v, asked with %+v", c.Name, got, id)
		}
		if got.Name != "" {
			named++
		}
	}
	if named == 0 {
		t.Error("no case has a profile")
	}
	if got := (&TargetBook{}).Access("10.0.0.1"); got.Port != 161 || got.Ref != "default" || got.Own {
		t.Errorf("over nothing: %+v", got)
	}
	if got := (&TargetBook{}).Access("10.0.0.1:1161"); got.Port != 1161 || !got.PortInAddress || got.Own {
		t.Errorf("a port in the address: %+v", got)
	}
}

// One change is written to every target chosen, what it leaves empty being each
// one's own; and to none when it cannot be.
func TestOneChangeForSeveralTargets(t *testing.T) {
	b := readTargetBook(settingsDoc{
		"targets":            json.RawMessage(`"10.0.0.1\n10.0.0.2:1161\n10.0.0.3"`),
		"targetGroups":       json.RawMessage(`[{"id":"default","name":"Default"},{"id":"g","name":"G"}]`),
		"targetOverrides":    json.RawMessage(`{"10.0.0.1":{"community":"enc:X","timeout":9},"10.0.0.3":{"community":"enc:Y"}}`),
		"targetLocations":    json.RawMessage(`{"10.0.0.1":{"site":"Old","rack":"4"}}`),
		"credentialProfiles": json.RawMessage(`[{"id":"p-ops1","name":"Ops","version":"v2c","community":"enc:Z"}]`),
	})
	ptr := func(n int) *int { return &n }
	group, profile, none, unknown := "g", "p-ops1", "", "p-none1"
	at := []string{"10.0.0.1", "10.0.0.2:1161", "10.0.0.7"}
	for what, c := range map[string]TargetsChange{
		"a port":    {Group: &group, Port: ptr(70000)},
		"a profile": {Group: &group, Profile: &unknown},
	} {
		if b.Change(c, at...) == nil || b.GroupOf("10.0.0.1") != "default" {
			t.Errorf("%s nothing takes was taken, or a part of the change was", what)
		}
	}
	if err := b.Change(TargetsChange{Group: &group, Profile: &profile, Port: ptr(162), Retries: ptr(0), Repetitions: ptr(10), Place: TargetPlace{Site: "HQ", Floor: "2"}}, at...); err != nil {
		t.Fatal(err)
	}
	if got := string(b.overrides["10.0.0.1"]); got != `{"port":162,"profile":"p-ops1","retries":0,"timeout":9,"walkRepetitions":10}` {
		t.Errorf("the first: %s", got)
	}
	if got := string(b.overrides["10.0.0.2:1161"]); got != `{"profile":"p-ops1","retries":0,"walkRepetitions":10}` {
		t.Errorf("one whose address names its port: %s", got)
	}
	if p := b.Place("10.0.0.1"); p != (TargetPlace{Site: "HQ", Floor: "2", Rack: "4"}) || b.GroupOf("10.0.0.2:1161") != "g" {
		t.Errorf("place %+v, group %s", p, b.GroupOf("10.0.0.2:1161"))
	}
	if string(b.overrides["10.0.0.3"]) != `{"community":"enc:Y"}` || b.GroupOf("10.0.0.3") != "default" || len(b.List) != 3 {
		t.Error("a target that was not chosen changed")
	}
	// The default identifiers: what it had of its own goes with its profile.
	if err := b.Change(TargetsChange{Profile: &none}, "10.0.0.1", "10.0.0.3"); err != nil {
		t.Fatal(err)
	}
	if got := string(b.overrides["10.0.0.1"]); got != `{"port":162,"retries":0,"timeout":9,"walkRepetitions":10}` || b.overrides["10.0.0.3"] != nil {
		t.Errorf("back to the defaults: %s and %s", got, b.overrides["10.0.0.3"])
	}
}

// A list is read however it was written: this application's own, a
// spreadsheet's, or addresses with a name after them.
func TestAListOfTargetsIsReadHoweverItWasWritten(t *testing.T) {
	for _, c := range []struct {
		what, text string
		want       []NewTarget
	}{
		{"addresses", "10.0.0.1\n\n 10.0.0.2 \r\n10.0.0.1", []NewTarget{{Address: "10.0.0.1"}, {Address: "10.0.0.2"}}},
		{"this list's", "10.0.0.1 # core # x\n//10.0.0.2 # off\n# a comment", []NewTarget{{Address: "10.0.0.1", Label: "core"}}},
		{"a name after a space", "10.0.0.1 Switch, ground floor\n[2001:db8::5]:1161\tedge", []NewTarget{
			{Address: "10.0.0.1", Label: "Switch, ground floor"}, {Address: "[2001:db8::5]:1161", Label: "edge"}}},
		{"a spreadsheet's", "\ufeffIP;Name;Site\n10.0.0.1;core;HQ\n\"10.0.0.2\";\"edge\";", []NewTarget{
			{Address: "10.0.0.1", Label: "core"}, {Address: "10.0.0.2", Label: "edge"}}},
		{"commas", "sw1.example.com,Core switch,x\nhost , spaced", []NewTarget{
			{Address: "sw1.example.com", Label: "Core switch"}, {Address: "host", Label: "spaced"}}},
		{"nothing", " \n# x\n", nil},
	} {
		if got := ParseNewTargets(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.what, got, c.want)
		}
	}
	for address, want := range map[string]bool{"10.0.0.1": true, "[2001:db8::5]:1161": true, "sw1": true, "-h": false, "a b": false, "": false} {
		if ValidTargetAddress(address) != want {
			t.Errorf("%q: %v", address, !want)
		}
	}
	b := readTargetBook(settingsDoc{"targets": json.RawMessage(`"10.0.0.1"`)})
	added := b.AddAll([]NewTarget{{Address: "10.0.0.1"}, {Address: "10.0.0.2", Label: "edge"}}, "", TargetPlace{Site: "HQ"})
	if !slices.Equal(added, []string{"10.0.0.2"}) || b.Place("10.0.0.2").Site != "HQ" || !b.Place("10.0.0.1").Empty() {
		t.Errorf("added %v, places %v", added, b.places)
	}
}

// Addresses are asked what they are with every set of identifiers the person
// keeps, each told which it answered to; then a target says whether it answers
// and where it says it is.
func TestAddressesAreAskedWhatTheyAre(t *testing.T) {
	l := newLiveApp(t)
	l.dataDir = t.TempDir()
	sealed, err := l.SettingsSeal([]string{"s3cr3t-lab"})
	if err != nil {
		t.Fatal(err)
	}
	byDefault := simtest.Start(t, simulator.Device{Name: "sw-a", Location: "Paris,  room 2"})
	byProfile := simtest.Start(t, simulator.Device{Name: "sw-b", Community: "s3cr3t-lab"})
	refused := simtest.Start(t, simulator.Device{Name: "sw-c", Community: "another"})
	saveSettings(t, l.App, map[string]any{"targets": byDefault.Target() + "\n" + refused.Target(), "timeout": 1,
		"credentialProfiles": []any{map[string]any{"id": "p-lab1", "name": "Lab", "version": "v2c", "community": sealed[0]}}})
	life := &Lifecycle{a: l.App}

	var mu sync.Mutex
	ask := func(profile *string) map[string]FoundTarget {
		t.Helper()
		got := map[string]FoundTarget{}
		err := life.DetectTargets(context.Background(), []string{byDefault.Target(), byProfile.Target(), refused.Target()}, profile, func(f FoundTarget) {
			mu.Lock()
			defer mu.Unlock()
			got[f.IP] = f
		})
		if err != nil || len(got) != 3 {
			t.Fatalf("%v: %v", err, got)
		}
		return got
	}
	got := ask(nil)
	if f := got[byDefault.Target()]; !f.Reachable || f.Credential != "" || f.SysName != "sw-a" {
		t.Errorf("answering to the defaults: %+v", f)
	}
	if f := got[byProfile.Target()]; !f.Reachable || f.Credential != "p-lab1" || f.SysName != "sw-b" {
		t.Errorf("answering to the profile: %+v", f)
	}
	if f := got[refused.Target()]; f.Reachable || f.Error == "" {
		t.Errorf("answering to neither: %+v", f)
	}
	one := "p-lab1"
	if got = ask(&one); got[byDefault.Target()].Reachable || !got[byProfile.Target()].Reachable {
		t.Errorf("asked with one profile: %+v", got)
	}

	if c := life.CheckTarget(context.Background(), byDefault.Target()); c.Error != "" || c.Name != "sw-a" || c.Location != "Paris, room 2" || c.At.IsZero() {
		t.Errorf("checked %+v", c)
	}
	if c := life.CheckTarget(context.Background(), refused.Target()); c.Error == "" {
		t.Errorf("one that refuses is said to answer: %+v", c)
	}
}
