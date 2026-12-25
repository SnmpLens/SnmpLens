package app

import (
	"encoding/json"
	"reflect"
	"testing"

	"SnmpLens/internal/windowpref"
)

// The classic window opens at last, after the native one was used: both sets
// of targets are there, with their credentials, and what was chosen since wins.
func TestWhatAnEarlierVersionKeptJoinsWhatWasSetSince(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	a.window.webview = true
	if err := windowpref.Owe(a.configDir); err != nil {
		t.Fatal(err)
	}
	save := func(key, doc string) {
		t.Helper()
		if err := a.StateSave(key, doc); err != nil {
			t.Fatal(err)
		}
	}
	save("settings", `{"theme":"light","targets":"10.0.0.9 # new\n10.0.0.1 # renamed",
		"targetOverrides":{"10.0.0.9":{"community":"enc:new"}},
		"credentialProfiles":[{"id":"b","name":"since"}],"traps":{"persist":true}}`)
	save("snmplens_favorites", `[{"oid":"1.3.6.1.2.1.1.1","name":"sysDescr","addedAt":1766640000001}]`)
	save("snmplens_mib_view", "library")

	before := map[string]string{
		"settings": `{"theme":"dark","community":"enc:old","targets":"10.0.0.1 # core\n//10.0.0.2",
			"targetOverrides":{"10.0.0.1":{"profile":"a"}},
			"credentialProfiles":[{"id":"a","name":"ops","community":"enc:a"},{"id":"b","name":"before"}],
			"traps":{"persist":false,"maxCount":50}}`,
		"snmplens_favorites": `[{"oid":"1.3.6.1.2.1.1.5","name":"sysName","addedAt":1766640000000}]`,
		"snmpMonitorView":    `{"layout":"grid"}`,
	}
	done, err := a.InterfaceBringOver(before)
	if err != nil || !done {
		t.Fatalf("brought over: %v, %v", done, err)
	}
	docs, err := a.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal([]byte(docs["settings"]), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"theme":"light","community":"enc:old",
		"targets":"10.0.0.1 # renamed\n//10.0.0.2\n10.0.0.9 # new",
		"targetOverrides":{"10.0.0.1":{"profile":"a"},"10.0.0.9":{"community":"enc:new"}},
		"credentialProfiles":[{"id":"a","name":"ops","community":"enc:a"},{"id":"b","name":"since"}],
		"traps":{"persist":true,"maxCount":50}}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("settings: %s", docs["settings"])
	}
	if want := `[{"addedAt":1766640000000,"name":"sysName","oid":"1.3.6.1.2.1.1.5"},{"addedAt":1766640000001,"name":"sysDescr","oid":"1.3.6.1.2.1.1.1"}]`; docs["snmplens_favorites"] != want {
		t.Errorf("favourites: %s", docs["snmplens_favorites"])
	}
	if docs["snmpMonitorView"] != `{"layout":"grid"}` || docs["snmplens_mib_view"] != "library" {
		t.Errorf("the others: %v", docs)
	}
	if HandOverDue(a.configDir) {
		t.Error("brought over, and still owed")
	}

	// Once is all: the webview's storage is a copy from here on, and an older
	// one must not bring back a target deleted since.
	save("settings", `{"targets":"10.0.0.9"}`)
	if done, err := a.InterfaceBringOver(before); done || err != nil {
		t.Fatalf("a second time: %v, %v", done, err)
	}
	if docs, _ := a.StateLoad(); docs["settings"] != `{"targets":"10.0.0.9"}` {
		t.Errorf("an ordinary start changed the settings: %s", docs["settings"])
	}
}

// A document that is none is not laid over: Go's stays, and it is still owed.
func TestADamagedEarlierDocumentReplacesNothing(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	if err := windowpref.Owe(a.configDir); err != nil {
		t.Fatal(err)
	}
	if err := a.StateSave("settings", `{"theme":"light"}`); err != nil {
		t.Fatal(err)
	}
	done, err := a.InterfaceBringOver(map[string]string{"settings": `{"theme":`, "snmplens_favorites": "[]"})
	if done || err == nil {
		t.Fatalf("%v, %v", done, err)
	}
	docs, _ := a.StateLoad()
	if docs["settings"] != `{"theme":"light"}` || docs["snmplens_favorites"] != "[]" {
		t.Errorf("%v", docs)
	}
	if !HandOverDue(a.configDir) {
		t.Error("what could not be read is no longer owed")
	}
}
