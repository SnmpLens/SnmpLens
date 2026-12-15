package portal

import (
	"errors"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestAnAnswerIsNotYetAYes(t *testing.T) {
	cases := []struct {
		name    string
		code    uint32
		results map[string]dbus.Variant
		want    Background
		wantErr error
	}{
		{"granted", 0, map[string]dbus.Variant{"background": dbus.MakeVariant(true), "autostart": dbus.MakeVariant(true)},
			Background{Background: true, Autostart: true}, nil},
		{"background only", 0, map[string]dbus.Variant{"background": dbus.MakeVariant(true), "autostart": dbus.MakeVariant(false)},
			Background{Background: true}, nil},
		// Answered with nothing: kept out of the background.
		{"answered with nothing", 0, nil, Background{}, nil},
		{"dismissed", 1, nil, Background{}, ErrDismissed},
		{"refused", 2, nil, Background{}, ErrRefused},
	}
	for _, c := range cases {
		got, err := backgroundAnswer(c.code, c.results)
		if got != c.want || !errors.Is(err, c.wantErr) {
			t.Errorf("%s: got (%+v, %v), want (%+v, %v)", c.name, got, err, c.want, c.wantErr)
		}
	}
}

// Read answers the value inside one more variant than ReadOne, and a value the
// specification does not name must change nothing.
func TestTheColorSchemeIsReadThroughAnyNumberOfVariants(t *testing.T) {
	cases := []struct {
		name  string
		value dbus.Variant
		want  ColorScheme
	}{
		{"ReadOne", dbus.MakeVariant(uint32(1)), PreferDark},
		{"Read", dbus.MakeVariant(dbus.MakeVariant(uint32(2))), PreferLight},
		{"no preference", dbus.MakeVariant(uint32(0)), NoPreference},
		{"unknown value", dbus.MakeVariant(uint32(7)), NoPreference},
		{"wrong type", dbus.MakeVariant("dark"), NoPreference},
	}
	for _, c := range cases {
		if got := colorSchemeOf(c.value); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestOnlyTheColorSchemeChangeIsAColorSchemeChange(t *testing.T) {
	signal := func(namespace, key string, value interface{}) *dbus.Signal {
		return &dbus.Signal{
			Path: objectPath,
			Name: settingsInterface + ".SettingChanged",
			Body: []interface{}{namespace, key, dbus.MakeVariant(value)},
		}
	}
	if got, ok := colorSchemeChange(signal(appearanceNamespace, colorSchemeKey, uint32(1))); !ok || got != PreferDark {
		t.Errorf("a change to dark read as (%d, %v)", got, ok)
	}
	if _, ok := colorSchemeChange(signal(appearanceNamespace, "accent-color", uint32(1))); ok {
		t.Error("the accent colour was taken for the colour scheme")
	}
	if _, ok := colorSchemeChange(signal("org.gnome.desktop.interface", colorSchemeKey, "prefer-dark")); ok {
		t.Error("GNOME's own key was taken for the portal's")
	}
}

// The FileChooser is asked with its filters as the portal's a(sa(us)) reads
// them, globs, the first chosen; a folder is asked without them, and a save
// with the name it proposes.
func TestTheFileChooserIsAskedAsThePortalReadsIt(t *testing.T) {
	opts := chooserOptions(FileChoice{Title: "Export", Name: "traps.csv", Save: true, Multiple: true,
		Filters: []FileFilter{{Name: "CSV", Patterns: []string{"*.csv", " "}}, {Name: "Empty"}}})
	if opts["current_name"].Value() != "traps.csv" || opts["multiple"].Value() != nil {
		t.Errorf("a save: %v", opts)
	}
	if got := dbus.SignatureOf(opts["filters"].Value()).String(); got != "a(sa(us))" {
		t.Errorf("filters signed %s", got)
	}
	filters := opts["filters"].Value().([]filterSpec)
	if len(filters) != 1 || filters[0].Name != "CSV" || len(filters[0].Patterns) != 1 || filters[0].Patterns[0] != (filterPattern{0, "*.csv"}) {
		t.Errorf("filters %+v", filters)
	}
	if got := dbus.SignatureOf(opts["current_filter"].Value()).String(); got != "(sa(us))" {
		t.Errorf("the filter chosen signed %s", got)
	}

	folder := chooserOptions(FileChoice{Directory: true, Multiple: true, Filters: []FileFilter{{Name: "CSV", Patterns: []string{"*.csv"}}}})
	if folder["directory"].Value() != true || folder["multiple"].Value() != true || folder["filters"].Value() != nil {
		t.Errorf("a folder: %v", folder)
	}
}

// What the portal answers is URIs; a path is what the application opens.
func TestTheChosenURIsArePaths(t *testing.T) {
	got := pathsOf([]string{"file:///home/me/My%20MIBs/IF-MIB.txt", "https://example.com/x", "file:///run/user/1000/doc/ab12/x.csv", "%zz"})
	want := []string{"/home/me/My MIBs/IF-MIB.txt", "/run/user/1000/doc/ab12/x.csv"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("paths %q", got)
	}
}
