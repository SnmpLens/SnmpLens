package native

import (
	"testing"

	"gioui.org/io/key"
)

// clickSave presses the dialog's Save, the rightmost button of its actions,
// 20 dp in from the dialog's edge and some 60 wide: the clicks stay inside
// it, short of Cancel.
func (s *shell) clickSave() {
	s.t.Helper()
	right := (s.size.X + min(880, s.size.X*9/10)) / 2
	bottom := (s.size.Y + s.size.Y*88/100) / 2
	before := len(s.app.saved)
	for x := right - 22; x > right-70 && len(s.app.saved) == before && s.u.settings.open; x -= 6 {
		s.click(x, bottom-28)
		s.frame()
	}
}

// Ctrl+, opens the settings on General, filled from what is written, and
// Escape closes them without writing anything.
func TestTheSettingsOpenAndCloseFromTheKeyboard(t *testing.T) {
	s := newShell(t, 1400)
	s.press(",", key.ModShortcut)
	s.frame()
	if !s.u.settings.open || settingsSections[s.u.settings.nav.Selected].id != "general" {
		t.Fatal("Ctrl+, did not open the settings on General")
	}
	if got := s.u.settings.general.port.Text(); got != "161" {
		t.Errorf("the polling port reads %q", got)
	}
	// Modal: the tabs' shortcuts wait.
	s.press("3", key.ModShortcut)
	s.frame()
	if tabs[s.u.tab.Selected].id != tabOperations {
		t.Error("Ctrl+3 changed the tab under the dialog")
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if s.u.settings.open || len(s.app.saved) != 0 {
		t.Errorf("Escape: open %v, saved %d times", s.u.settings.open, len(s.app.saved))
	}
}

// Save writes what the form holds, and the window takes the theme and the
// language at once.
func TestSavingTheSettingsAppliesThem(t *testing.T) {
	s := newShell(t, 1400)
	s.press(",", key.ModShortcut)
	s.frame()
	g := &s.u.settings.general
	g.port.SetText("1161")
	g.retention.SetText("0")
	g.confirmSet.Value = false
	g.theme.Selected = 2 // light
	g.lang.Selected = 1  // français
	s.frame()
	s.clickSave()
	if len(s.app.saved) != 1 {
		t.Fatalf("saved %d times", len(s.app.saved))
	}
	v := s.app.saved[0]
	if v.Port != 1161 || v.RetentionDays != 0 || !v.SkipSetConfirm || v.Theme != "light" || v.Locale != "fr" {
		t.Errorf("saved %+v", v)
	}
	if s.u.settings.open {
		t.Error("the dialog stayed open")
	}
	if s.u.m.dark() || s.u.tr.Locale() != "fr" {
		t.Errorf("the window is dark %v and speaks %q", s.u.m.dark(), s.u.tr.Locale())
	}
}

// The theme is chosen by pressing it: the switch was drawn and its clicks
// never read, so the theme saved was always the one the dialog opened on.
func TestTheThemeIsChosenByPressingIt(t *testing.T) {
	s := newShell(t, 1400)
	s.press(",", key.ModShortcut)
	s.frame()
	g := &s.u.settings.general
	s.push(g.theme.Option(2)) // light
	if g.theme.Selected != 2 {
		t.Fatalf("pressing Light left the switch on %d", g.theme.Selected)
	}
	s.clickSave()
	if len(s.app.saved) != 1 || s.app.saved[0].Theme != "light" || s.u.m.dark() {
		t.Errorf("saved %+v, the window dark %v", s.app.saved, s.u.m.dark())
	}
}

// A number out of its limits is marked, and Save does nothing until it is
// mended.
func TestSettingsWithABadNumberAreNotSaved(t *testing.T) {
	s := newShell(t, 1400)
	s.press(",", key.ModShortcut)
	s.frame()
	s.u.settings.general.trapPort.SetText("70000")
	s.frame()
	s.clickSave()
	if len(s.app.saved) != 0 || !s.u.settings.open {
		t.Fatalf("saved %d times, open %v", len(s.app.saved), s.u.settings.open)
	}
	s.u.settings.general.trapPort.SetText("1162")
	s.frame()
	s.clickSave()
	if len(s.app.saved) != 1 || s.app.saved[0].TrapPort != 1162 {
		t.Errorf("saved %+v", s.app.saved)
	}
}

// No language named stays none — the system's — unless one is picked, as the
// webview leaves settings.locale alone; one named is written again.
func TestTheLanguageIsWrittenOnlyWhenPicked(t *testing.T) {
	s := newShell(t, 1400)
	s.press(",", key.ModShortcut)
	s.frame()
	if i18nShown := s.u.settings.general.shown; i18nShown != "en" {
		t.Fatalf("the select opened on %q", i18nShown)
	}
	s.clickSave()
	if len(s.app.saved) != 1 || s.app.saved[0].Locale != "" {
		t.Fatalf("saved %+v", s.app.saved)
	}
	s.app.general.Locale = "de"
	s.press(",", key.ModShortcut)
	s.frame()
	s.clickSave()
	if len(s.app.saved) != 2 || s.app.saved[1].Locale != "de" {
		t.Errorf("saved %+v", s.app.saved)
	}
}

// A retention of 0 keeps everything: cleaning up then keeps the default
// month, as the webview's button does, and never deletes every reading.
func TestCleaningUpWithNoRetentionKeepsAMonth(t *testing.T) {
	for days, want := range map[int]int{0: 30, 1: 1, 365: 365} {
		if got := cleanupDays(days); got != want {
			t.Errorf("a retention of %d cleans up to %d days, want %d", days, got, want)
		}
	}
}
