package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/pkg/theme"
)

const inkTheme = `{"kind":"snmplens-theme","formatVersion":1,"id":"ink","name":"Ink","author":"Someone",
	"dark":{"--bg-color":"#101820","--text-color":"#e8e8e8","--accent-color":"#ffb454"}}`

func themeFile(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A theme is added under the name its own ID gives, listed after those SnmpLens comes with,
// replaced by one of the same ID, and taken away.
func TestAThemeOfOnesOwn(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	l := &Lifecycle{a: a}
	if n := len(l.Themes()); n != len(theme.Embedded()) || l.Themes()[0].ID != theme.Default {
		t.Fatalf("%d themes, the first %s", n, l.Themes()[0].ID)
	}
	res := l.ImportThemes([]string{
		themeFile(t, "whatever it is called.json", inkTheme),
		themeFile(t, "again.json", strings.Replace(inkTheme, `"Ink"`, `"Ink 2"`, 1)),
		themeFile(t, "notes.txt", "a password"),
		themeFile(t, "large.json", inkTheme+strings.Repeat(" ", theme.MaxFileBytes)),
		filepath.Join(t.TempDir(), "gone.json"),
	})
	if len(res) != 5 || res[0].Err != nil || res[0].Replaced || res[1].Err != nil || !res[1].Replaced {
		t.Fatalf("imported: %+v", res)
	}
	if p := theme.Problems(res[2].Err); len(p) != 1 || p[0].Code != theme.NotATheme {
		t.Errorf("a file of notes: %v", res[2].Err)
	}
	if p := theme.Problems(res[3].Err); len(p) != 1 || p[0].Code != theme.TooLarge {
		t.Errorf("a file of 64 KB: %v", res[3].Err)
	}
	if !errors.Is(res[4].Err, os.ErrNotExist) {
		t.Errorf("a file that is gone: %v", res[4].Err)
	}
	entries, _ := os.ReadDir(filepath.Join(a.dataDir, "themes"))
	if len(entries) != 1 || entries[0].Name() != "ink.json" {
		t.Errorf("kept: %v", entries)
	}
	all := l.Themes()
	if last := all[len(all)-1]; last.ID != "custom:ink" || last.Name != "Ink 2" || !last.Has(true) || last.Has(false) {
		t.Errorf("the last is %+v", last)
	}
	if got := l.ThemeOf("custom:ink"); got == nil || got.Author != "Someone" {
		t.Errorf("by its ID: %+v", got)
	}
	for _, id := range []string{"ink", "custom:../ink", "custom:nope", ""} {
		if l.ThemeOf(id) != nil {
			t.Errorf("%q is a theme", id)
		}
	}
	for _, id := range []string{theme.Default, "custom:../../monitoring", "custom:"} {
		if l.RemoveTheme(id) == nil {
			t.Errorf("%q was taken away", id)
		}
	}
	if err := l.RemoveTheme("custom:ink"); err != nil || l.ThemeOf("custom:ink") != nil {
		t.Errorf("taken away: %v", err)
	}
	// Changed by hand into something else: left out, and the others stay.
	os.WriteFile(filepath.Join(a.dataDir, "themes", "bad.json"), []byte("{}"), 0o600)
	os.WriteFile(filepath.Join(a.dataDir, "themes", "other.json"), []byte(inkTheme), 0o600)
	if n := len(l.Themes()); n != len(theme.Embedded()) {
		t.Errorf("%d themes with two files that are none", n)
	}
}

// The look is written field by field beside the rest, a field that is none of the choices is
// the default, and what cannot be chosen is not saved.
func TestTheLookIsKept(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	l := &Lifecycle{a: a}
	was := l.GeneralSettings()
	if was.Look != (Look{Theme: "lagune", Density: "comfortable", TextSize: 100}) {
		t.Errorf("with nothing chosen: %+v", was.Look)
	}
	is := was
	is.Look = Look{Theme: "custom:ink", Density: Compact, TextSize: 125}
	if err := l.SaveGeneralSettings(was, is); err != nil {
		t.Fatal(err)
	}
	docs, _ := a.StateLoad()
	if docs["settings"] != `{"look":{"density":"compact","textSize":125,"theme":"custom:ink"}}` {
		t.Errorf("written: %s", docs["settings"])
	}
	if got := l.GeneralSettings(); got != is {
		t.Errorf("read back: %+v", got.Look)
	}
	for _, bad := range []Look{{Theme: "../x", Density: Compact, TextSize: 100}, {Theme: "ink", Density: "tight", TextSize: 100},
		{Theme: "ink", Density: Compact, TextSize: 400}} {
		g := is
		if g.Look = bad; l.SaveGeneralSettings(is, g) == nil {
			t.Errorf("%+v was saved", bad)
		}
	}
	a.StateSave("settings", `{"look":{"theme":"C:\\x","density":7,"textSize":125}}`)
	if got := l.GeneralSettings().Look; got != (Look{Theme: "lagune", Density: "comfortable", TextSize: 125}) {
		t.Errorf("a document with other things in it: %+v", got)
	}
	a.StateSave("settings", `{"look":"dark"}`)
	if got := l.GeneralSettings().Look; got != lookDefault {
		t.Errorf("a look that is a text: %+v", got)
	}
}

// What a window looks like is its person's, on this computer, and no server's.
func TestTheLookIsNotATeams(t *testing.T) {
	p := splitSettings(map[string]any{"look": map[string]any{"theme": "nord"}, "theme": "dark", "port": 161.0})
	if _, ok := p.team["look"]; ok || p.own["look"] == nil {
		t.Errorf("the team's %v, one's own %v", p.team, p.own)
	}
}

// A backup carries the themes a person added, and a restore holds them to what an import is
// held to.
func TestABackupCarriesOnesOwnThemes(t *testing.T) {
	src := newBackupApp(t)
	if r := (&Lifecycle{a: src}).ImportThemes([]string{themeFile(t, "ink.json", inkTheme)}); r[0].Err != nil {
		t.Fatal(r[0].Err)
	}
	dst := newBackupApp(t)
	sum, err := dst.holdBackup("x.snmplens", exportFrom(t, src, true), "")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Contents.Themes != 1 {
		t.Errorf("it says it holds %+v", sum.Contents)
	}
	res, err := dst.BackupRestore(BackupRestoreRequest{Token: sum.Token, Passphrase: backupPassphrase,
		CurrentRenderer: json.RawMessage(`{"settings":{}}`)})
	if err != nil || res.Restored.Themes != 1 || len(res.Problems) > 0 {
		t.Fatalf("restored: %+v, %v", res, err)
	}
	if (&Lifecycle{a: dst}).ThemeOf("custom:ink") == nil {
		t.Error("the theme is not there")
	}
}
