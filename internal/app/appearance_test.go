package app

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The native window opens in the theme the settings name, read from the
// document the webview writes; anything it cannot use is the default the
// webview starts from.
func TestTheKeptThemeIsTheSettings(t *testing.T) {
	for _, c := range []struct {
		doc, want string
	}{
		{"", "system"},
		{`{"theme":"dark","community":"enc:abc"}`, "dark"},
		{`{"theme":"light"}`, "light"},
		{`{"theme":"system"}`, "system"},
		{`{"theme":"sepia"}`, "system"},
		{`{"locale":"fr"}`, "system"},
		{`not json`, "system"},
	} {
		a := &App{configDir: t.TempDir()}
		if c.doc != "" {
			if err := a.StateSave("settings", c.doc); err != nil {
				t.Fatal(err)
			}
		}
		if got := a.keptTheme(); got != c.want {
			t.Errorf("settings %q: theme %q, want %q", c.doc, got, c.want)
		}
	}
}

// And it speaks the language they name, empty when they name none, for the
// window to take the system's.
func TestTheKeptLocaleIsTheSettings(t *testing.T) {
	for _, c := range []struct {
		doc, want string
	}{
		{"", ""},
		{`{"locale":"fr","theme":"dark"}`, "fr"},
		{`{"locale":""}`, ""},
		{`not json`, ""},
	} {
		a := &App{configDir: t.TempDir()}
		if c.doc != "" {
			if err := a.StateSave("settings", c.doc); err != nil {
				t.Fatal(err)
			}
		}
		if got := (&Lifecycle{a: a}).Locale(); got != c.want {
			t.Errorf("settings %q: locale %q, want %q", c.doc, got, c.want)
		}
	}
}

// The header shows what the webview's would: the document's values, the
// defaults settingsStore starts from where it says nothing or says something
// of the wrong type.
func TestTheWindowSettingsAreTheWebviews(t *testing.T) {
	for _, c := range []struct {
		doc     string
		targets []string
		version string
		port    int
	}{
		{"", []string{"127.0.0.1"}, "v2c", 162},
		{`{"targets":"10.0.0.1\n\n 10.0.0.2 \n","snmpVersion":"v3","trapPort":1162}`, []string{"10.0.0.1", "10.0.0.2"}, "v3", 1162},
		{`{"targets":"","trapPort":"162"}`, nil, "v2c", 162},
		{`{"snmpVersion":3,"trapPort":70000}`, []string{"127.0.0.1"}, "v2c", 162},
	} {
		a := &App{configDir: t.TempDir()}
		if c.doc != "" {
			if err := a.StateSave("settings", c.doc); err != nil {
				t.Fatal(err)
			}
		}
		s := (&Lifecycle{a: a}).Settings()
		if !reflect.DeepEqual(s.TargetList(), c.targets) || s.SnmpVersion != c.version || s.TrapPort != c.port {
			t.Errorf("settings %q: %v %q %d", c.doc, s.TargetList(), s.SnmpVersion, s.TrapPort)
		}
	}
}

// Switching the version writes that field and keeps every other one as it was
// written: the document holds the sealed credentials too.
func TestSwitchingTheVersionKeepsTheRestOfTheSettings(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	doc := `{"community":"enc:AAAA","snmpVersion":"v2c","targetOverrides":{"10.0.0.1":{"profile":"p1"}}}`
	if err := a.StateSave("settings", doc); err != nil {
		t.Fatal(err)
	}
	l := &Lifecycle{a: a}
	if err := l.SetSnmpVersion("v3"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetSnmpVersion("v4"); err == nil {
		t.Error("v4 was accepted")
	}
	docs, err := a.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(docs["settings"]), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"community": "enc:AAAA", "snmpVersion": "v3",
		"targetOverrides": map[string]any{"10.0.0.1": map[string]any{"profile": "p1"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("settings %v, want %v", got, want)
	}
	// A document that cannot be read is not written over.
	if err := a.StateSave("settings", "not json"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetSnmpVersion("v1"); err == nil {
		t.Error("a document that cannot be read was written over")
	}
}
