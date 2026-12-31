package native

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/theme"
)

// fakeThemes are the themes of a test: the program's, and those it was given.
type fakeThemes struct {
	mine  []*theme.Theme
	gone  []string
	noWay error
}

func (f *fakeThemes) Themes() []*theme.Theme { return append(theme.Embedded(), f.mine...) }

func (f *fakeThemes) ThemeOf(id string) *theme.Theme {
	for _, t := range f.Themes() {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func (f *fakeThemes) ImportThemes(paths []string) []app.ThemeImport {
	var out []app.ThemeImport
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			out = append(out, app.ThemeImport{File: filepath.Base(p), Err: err})
			continue
		}
		t, err := theme.Parse(data)
		if err == nil {
			f.mine = append(f.mine, t)
		}
		out = append(out, app.ThemeImport{File: filepath.Base(p), Theme: t, Err: err})
	}
	return out
}

func (f *fakeThemes) RemoveTheme(id string) error {
	if f.noWay != nil {
		return f.noWay
	}
	f.gone = append(f.gone, id)
	f.mine = slices.DeleteFunc(f.mine, func(t *theme.Theme) bool { return t.ID == id })
	return nil
}

// ownTheme is a theme of a person's.
func ownTheme(t *testing.T, text string) *theme.Theme {
	t.Helper()
	got, err := theme.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

const (
	bothSides = `{"kind":"snmplens-theme","formatVersion":1,"id":"both","name":"Both",
		"dark":{"--bg-color":"#101418","--text-color":"#f0f0f0","--accent-color":"#ffb454"},
		"light":{"--bg-color":"#fffdf5","--text-color":"#222222","--accent-color":"#8a4b00"}}`
	darkOnly = `{"kind":"snmplens-theme","formatVersion":1,"id":"night","name":"Night",
		"dark":{"--bg-color":"#000000","--text-color":"#ffffff","--accent-color":"#00c8ff","--text-muted":"#333333"}}`
)

func (s *shell) openGeneral() {
	s.t.Helper()
	s.u.openSettings()
	s.frame()
}

// Nothing chosen, the window is drawn in the very colours, sizes and room it always had.
func TestTheLookNobodyChoseIsTheOneThereWas(t *testing.T) {
	s := newShell(t, 1300)
	s.u.wear(s.app.general)
	for _, dark := range []bool{true, false} {
		s.u.m.setDesktopDark(dark)
		s.u.dress()
		want := kit.NewTheme()
		want.SetDark(dark)
		if s.u.th.C != want.C {
			t.Errorf("dark %v: not the default colours", dark)
		}
	}
	if s.u.zoom != 1 || s.u.th.Bar() != kit.BarHeight || s.u.th.Pad(7) != 7 {
		t.Errorf("zoom %v, bar %v", s.u.zoom, s.u.th.Bar())
	}
	if g := s.u.zoomed(s.gtx); g.Metric != s.gtx.Metric {
		t.Errorf("the metric is %v", g.Metric)
	}
}

// A theme is seen as it is chosen, kept by Save and forgotten by Cancel.
func TestAThemeIsSeenAsItIsChosen(t *testing.T) {
	s := newShell(t, 1300)
	s.app.mine = []*theme.Theme{ownTheme(t, bothSides)}
	s.u.m.setDesktopDark(true)
	s.u.wear(s.app.general)
	s.u.dress()
	plain := s.u.th.C.Bg
	want := kit.ColoursOf(s.app.mine[0], true).Bg

	s.openGeneral()
	g := &s.u.settings.general
	g.look.id = "custom:both"
	s.u.dress()
	if s.u.th.C.Bg != want {
		t.Errorf("chosen, the ground is %v", s.u.th.C.Bg)
	}
	s.u.settings.open = false
	s.u.dress()
	if s.u.th.C.Bg != plain {
		t.Error("left without saving, the theme stays")
	}

	s.openGeneral()
	g.look.id = "custom:both"
	g.look.density.Selected, g.look.size.Selected = 1, 3
	s.u.saveSettings()
	if got := s.app.general.Look; got != (app.Look{Theme: "custom:both", Density: app.Compact, TextSize: 125}) {
		t.Errorf("kept: %+v", got)
	}
	s.u.settings.open = false
	s.u.dress()
	if s.u.th.C.Bg != want || s.u.zoom != 1.25 || s.u.th.Pad(6) != 3 {
		t.Errorf("saved: ground %v, zoom %v, room %v", s.u.th.C.Bg, s.u.zoom, s.u.th.Pad(6))
	}
}

// A theme with one side is worn on it, whatever the desktop is, and one that is not there
// any more is the default, without its choice being lost.
func TestAThemeWithOneSideAndOneThatIsGone(t *testing.T) {
	s := newShell(t, 1300)
	s.app.mine = []*theme.Theme{ownTheme(t, darkOnly)}
	s.app.general.Theme, s.app.general.Look.Theme = "light", "custom:night"
	s.u.wear(s.app.general)
	s.u.dress()
	if !s.u.th.C.Dark || s.u.th.C.Bg != kit.ColoursOf(s.app.mine[0], true).Bg {
		t.Error("a dark theme asked for light is not worn as it is")
	}
	s.app.general.Look.Theme = "custom:gone"
	s.u.wear(s.app.general)
	s.openGeneral()
	s.u.dress()
	want := kit.NewTheme()
	want.SetDark(false)
	if s.u.th.C != want.C {
		t.Error("a theme that is gone is not the default")
	}
	s.u.saveSettings()
	if s.app.general.Look.Theme != "custom:gone" {
		t.Errorf("saving another setting lost the choice: %q", s.app.general.Look.Theme)
	}
}

// What is wrong with a file is said where it is chosen, and what is right is chosen.
func TestAThemeIsImportedAndRemoved(t *testing.T) {
	s := newShell(t, 1300)
	dir := t.TempDir()
	good, bad := filepath.Join(dir, "good.json"), filepath.Join(dir, "bad.json")
	for name, text := range map[string]string{good: darkOnly, bad: strings.Replace(darkOnly, "#ffffff", "white", 1)} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.u.files = &fakeDialogs{picked: []string{bad, good}}
	s.openGeneral()
	l := &s.u.settings.general.look
	s.u.importThemes()
	s.settle("the import", func() bool { return !l.asking })
	if l.id != "custom:night" {
		t.Errorf("chosen: %q", l.id)
	}
	if len(l.says) != 1 || !strings.Contains(l.says[0], "bad.json") || !strings.Contains(l.says[0], "dark.--text-color: white") {
		t.Errorf("said: %q", l.says)
	}
	s.u.dress()
	if got := s.u.hardToRead(l.worn()); !strings.Contains(got, "--text-muted") {
		t.Errorf("a grey nobody can read: %q", got)
	}

	l.removing = true
	s.frame()
	s.push(&l.removeYes)
	s.frame()
	if !slices.Equal(s.app.gone, []string{"custom:night"}) || l.id != theme.Default || l.removing {
		t.Errorf("removed %q, chosen %q", s.app.gone, l.id)
	}
	s.app.mine = []*theme.Theme{ownTheme(t, darkOnly)}
	s.app.noWay = errors.New("no")
	l.offer(s.app.Themes())
	l.id, l.removing = "custom:night", true
	s.frame()
	s.push(&l.removeYes)
	s.frame()
	if l.id != "custom:night" {
		t.Error("a theme that could not be deleted is no longer chosen")
	}
}

// Every reason a file is refused for has words of its own.
func TestEveryProblemOfAThemeIsSaid(t *testing.T) {
	s := newShell(t, 1300)
	said := map[string]string{}
	for _, code := range theme.Codes() {
		w := s.u.themeWords(theme.Problem{Code: code, Value: "white"})
		if w == "" || strings.Contains(w, "native.") {
			t.Errorf("%s: %q", code, w)
		}
		if other, ok := said[w]; ok {
			t.Errorf("%s and %s are both %q", code, other, w)
		}
		said[w] = code
	}
}

// Whatever the size of the text and the room around it, every page is laid out, and a
// table is as high as the page that gives it its height thinks.
func TestEveryPageAtEverySize(t *testing.T) {
	s := newShell(t, 1300)
	for _, density := range app.Densities {
		for _, size := range app.TextSizes {
			s.app.general.Look.Density, s.app.general.Look.TextSize = density, size
			s.u.wear(s.app.general)
			s.u.dress()
			for i := range tabs {
				s.u.tab.Selected = i
				s.frame()
			}
			s.openGeneral()
			s.u.settings.open = false
		}
	}
	if s.size != image.Pt(1300, 700) {
		t.Error("the window changed size")
	}
}
