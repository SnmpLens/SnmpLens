package native

import (
	"strconv"
	"testing"
)

func TestTheThemeIsTheSettingsThenTheDesktops(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		theme   string
		desktop *bool
		dark    bool
	}{
		{"dark", &no, true},
		{"light", &yes, false},
		{"system", &yes, true},
		{"system", &no, false},
		// No desktop has said: Windows and macOS for now, and Linux before
		// the portal answers.
		{"system", nil, true},
		{"", nil, true},
	} {
		m := newModel(func() {})
		m.setTheme(c.theme)
		if c.desktop != nil {
			m.setDesktopDark(*c.desktop)
		}
		if got := m.dark(); got != c.dark {
			desk := "nothing"
			if c.desktop != nil {
				desk = strconv.FormatBool(*c.desktop)
			}
			t.Errorf("theme %q, desktop dark %s: dark %v, want %v", c.theme, desk, got, c.dark)
		}
	}
}
