package app

import "testing"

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
