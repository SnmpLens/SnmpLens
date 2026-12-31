package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// What the native window reads where the document says nothing is what the
// webview starts from: frontend/src/stores/settingsStore.js's defaults, read
// out of the file.
func TestTheWindowReadsTheWebviewsDefaults(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "src", "stores", "settingsStore.js"))
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)\nconst defaults = (\{.*?\n\});`).FindSubmatch(src)
	if block == nil {
		t.Fatal("no `const defaults = {...};` in settingsStore.js")
	}
	// The literal as JSON: comments out, keys and strings in double quotes,
	// no trailing commas. Enough for the literals it holds.
	js := regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAllString(string(block[1]), "")
	js = regexp.MustCompile(`(?m)([{,\s])([A-Za-z_][A-Za-z0-9_]*):`).ReplaceAllString(js, `$1"$2":`)
	js = strings.ReplaceAll(js, `'`, `"`)
	js = regexp.MustCompile(`,(\s*[}\]])`).ReplaceAllString(js, "$1")
	var doc map[string]any
	if err := json.Unmarshal([]byte(js), &doc); err != nil {
		t.Fatalf("the defaults do not read as JSON: %v\n%s", err, js)
	}
	// A document holding exactly the defaults reads as the documents with
	// nothing in them.
	full := &App{dataDir: t.TempDir()}
	raw, _ := json.Marshal(doc)
	if err := full.StateSave("settings", string(raw)); err != nil {
		t.Fatal(err)
	}
	empty := &App{dataDir: t.TempDir()}
	if got, want := empty.generalSettings(), full.generalSettings(); got != want {
		t.Errorf("General with nothing written:\n %+v\nwith settingsStore's defaults written:\n %+v", got, want)
	}
	if got, want := empty.windowSettings(), full.windowSettings(); got != want {
		t.Errorf("the header with nothing written:\n %+v\nwith settingsStore's defaults written:\n %+v", got, want)
	}
	if got, want := targetIdentity(empty.loadSettings(), "192.0.2.1"), targetIdentity(full.loadSettings(), "192.0.2.1"); got != want {
		t.Errorf("a target's identifiers with nothing written:\n %+v\nwith settingsStore's defaults written:\n %+v", got, want)
	}
	eb, fb := empty.targetBook(), full.targetBook()
	if !reflect.DeepEqual(eb.List, fb.List) || !reflect.DeepEqual(eb.Groups, fb.Groups) {
		t.Errorf("the targets with nothing written:\n %+v %+v\nwith settingsStore's defaults written:\n %+v %+v", eb.List, eb.Groups, fb.List, fb.Groups)
	}
}

// Each field is read where the webview writes it, and one of the wrong type is
// the default while the others are kept.
func TestTheGeneralSectionIsReadFieldByField(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	doc := `{"port":1161,"trapPort":"x","timeout":9,"retries":3,"skipSetConfirm":true,
		"polling":{"retentionDays":0,"autoResume":true},"traps":"broken",
		"monitor":{"systemNotifications":true,"alertSound":true},"updates":{"autoCheck":false},
		"theme":"light","locale":"de"}`
	if err := a.StateSave("settings", doc); err != nil {
		t.Fatal(err)
	}
	want := GeneralSettings{
		Port: 1161, TrapPort: 162, Timeout: 9, Retries: 3, WalkRepetitions: 50, TimeWatch: timeWatchDefaults, SkipSetConfirm: true,
		RetentionDays: 0, TrapNotifications: true, MonitorNotifications: true,
		Theme: "light", Look: lookDefault, Locale: "de",
	}
	if got := (&Lifecycle{a: a}).GeneralSettings(); got != want {
		t.Errorf("read\n %+v\nwant\n %+v", got, want)
	}
}

// Saving writes the section's fields and keeps everything else as written:
// the sealed credentials, the profiles, the other fields of the objects it
// writes into. An object that was something else becomes one.
func TestSavingTheGeneralSectionKeepsTheRest(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	doc := `{"community":"enc:AAAA","credentialProfiles":[{"id":"p1","name":"core"}],
		"traps":{"maxCount":500,"acceptDefaultUser":false},"monitor":"broken","snmpVersion":"v3"}`
	if err := a.StateSave("settings", doc); err != nil {
		t.Fatal(err)
	}
	l := &Lifecycle{a: a}
	was := l.GeneralSettings()
	g := was
	g.Port, g.TrapPort, g.Timeout, g.Retries, g.WalkRepetitions = 1161, 1162, 2, 0, 10
	g.SkipSetConfirm, g.RetentionDays = true, 7
	g.TrapNotifications, g.MonitorNotifications, g.AutoCheckUpdates = false, true, false
	g.Theme, g.Locale = "dark", "zh"
	if err := l.SaveGeneralSettings(was, g); err != nil {
		t.Fatal(err)
	}
	if got := l.GeneralSettings(); got != g {
		t.Errorf("read back\n %+v\nwant\n %+v", got, g)
	}
	docs, err := a.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(docs["settings"]), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"community":          "enc:AAAA",
		"credentialProfiles": []any{map[string]any{"id": "p1", "name": "core"}},
		"snmpVersion":        "v3",
		"port":               1161.0, "trapPort": 1162.0, "timeout": 2.0, "retries": 0.0, "walkRepetitions": 10.0, "skipSetConfirm": true,
		"polling": map[string]any{"retentionDays": 7.0},
		"traps":   map[string]any{"maxCount": 500.0, "acceptDefaultUser": false, "nativeNotifications": false},
		"monitor": map[string]any{"systemNotifications": true},
		"updates": map[string]any{"autoCheck": false},
		"theme":   "dark", "locale": "zh",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("saved\n %v\nwant\n %v", got, want)
	}
}

// What the dialog would not let through is not written.
func TestSavingRefusesWhatIsOutOfBounds(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	l := &Lifecycle{a: a}
	for _, bad := range []func(*GeneralSettings){
		func(g *GeneralSettings) { g.Port = 0 },
		func(g *GeneralSettings) { g.TrapPort = 65536 },
		func(g *GeneralSettings) { g.Timeout = 0 },
		func(g *GeneralSettings) { g.Retries = -1 },
		func(g *GeneralSettings) { g.RetentionDays = 366 },
		func(g *GeneralSettings) { g.Theme = "sepia" },
		func(g *GeneralSettings) { g.Locale = "it" },
	} {
		was := l.GeneralSettings()
		g := was
		bad(&g)
		if err := l.SaveGeneralSettings(was, g); err == nil {
			t.Errorf("%+v was saved", g)
		}
	}
	if docs, _ := a.StateLoad(); docs["settings"] != "" {
		t.Errorf("something was written: %q", docs["settings"])
	}
	// No language is the system's, and is saved.
	was := l.GeneralSettings()
	was.Locale = "fr"
	g := was
	g.Locale = ""
	if err := l.SaveGeneralSettings(was, g); err != nil {
		t.Error(err)
	}
	if docs, _ := a.StateLoad(); docs["settings"] != `{"locale":""}` {
		t.Errorf("written: %q", docs["settings"])
	}
}

// Two people have the dialog open: each writes what they changed, and not what the
// other had changed meanwhile back to what they were shown.
func TestSavingTheGeneralSectionLeavesWhatOthersChanged(t *testing.T) {
	l := &Lifecycle{a: &App{dataDir: t.TempDir()}}
	shown := l.GeneralSettings()
	theirs, mine := shown, shown
	theirs.Timeout, theirs.Theme = 20, "dark"
	mine.Retries, mine.Theme = 4, "light"
	for _, is := range []GeneralSettings{theirs, mine} {
		if err := l.SaveGeneralSettings(shown, is); err != nil {
			t.Fatal(err)
		}
	}
	want := shown
	want.Timeout, want.Retries, want.Theme = 20, 4, "light"
	if got := l.GeneralSettings(); got != want {
		t.Errorf("read back\n %+v\nwant\n %+v", got, want)
	}
}

// The Monitor form's two switches write their field of "monitor" and keep
// the other, and the window reads the three notification settings back.
func TestTheNotificationSwitchesAreWrittenAlone(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	if err := a.StateSave("settings", `{"community":"enc:AAAA","traps":{"nativeNotifications":false},"monitor":{"alertSound":true}}`); err != nil {
		t.Fatal(err)
	}
	l := &Lifecycle{a: a}
	if s := l.Settings(); s.TrapNotifications || s.MonitorNotifications || !s.AlertSound {
		t.Errorf("read %+v", s)
	}
	if err := l.SetMonitorNotifications(true); err != nil {
		t.Fatal(err)
	}
	if err := l.SetAlertSound(false); err != nil {
		t.Fatal(err)
	}
	if s := l.Settings(); !s.MonitorNotifications || s.AlertSound {
		t.Errorf("read back %+v", s)
	}
	docs, err := a.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(docs["settings"]), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"community": "enc:AAAA", "traps": map[string]any{"nativeNotifications": false},
		"monitor": map[string]any{"alertSound": false, "systemNotifications": true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("settings %v, want %v", got, want)
	}
}
