package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/theme"
)

// The themes of the native window (pkg/theme, design/themes.md): those SnmpLens comes with,
// and those a person added, kept in themes/ beside mibs/, each under the name its own ID
// gives. They are this computer's, whatever server the window works on, as the choice of one
// is a person's own (Look, ownSettings).

const (
	themeSubdir = "themes"
	// maxThemes is far more than anybody chooses from.
	maxThemes = 100
)

// Look is how the native window is drawn, beside light or dark: it is this window's own,
// which the webview keeps and does not read.
type Look struct {
	// Theme is a theme's ID. One that is not there any more is drawn as the default.
	Theme string
	// Density is comfortable or compact: how much room there is around things.
	Density string
	// TextSize is in percent. Everything grows with the text.
	TextSize int
}

const (
	Comfortable = "comfortable"
	Compact     = "compact"
)

// Densities and TextSizes are the choices, in their order.
var (
	Densities   = []string{Comfortable, Compact}
	TextSizes   = []int{90, 100, 110, 125, 150}
	lookDefault = Look{Theme: theme.Default, Density: Comfortable, TextSize: 100}
)

// lookOf is what the document says of it, each field that is none of the choices being the
// default.
func lookOf(d settingsDoc) Look {
	l := lookDefault
	field(d, &l.Theme, "look", "theme")
	field(d, &l.Density, "look", "density")
	field(d, &l.TextSize, "look", "textSize")
	if !themeID(l.Theme) {
		l.Theme = lookDefault.Theme
	}
	if !slices.Contains(Densities, l.Density) {
		l.Density = lookDefault.Density
	}
	if !slices.Contains(TextSizes, l.TextSize) {
		l.TextSize = lookDefault.TextSize
	}
	return l
}

func themeID(id string) bool { return theme.IsSlug(strings.TrimPrefix(id, theme.Custom)) }

func (l Look) check() error {
	var errs []error
	if !themeID(l.Theme) {
		errs = append(errs, fmt.Errorf("the theme %q is no theme's ID", l.Theme))
	}
	if !slices.Contains(TextSizes, l.TextSize) {
		errs = append(errs, fmt.Errorf("the size of the text is %d %%, which is none of %v", l.TextSize, TextSizes))
	}
	return errors.Join(append(errs, oneOf("the density", l.Density, Densities...))...)
}

func (a *App) themeDir() (string, error) {
	if a.dataDir == "" {
		return "", errors.New("the configuration directory could not be found")
	}
	dir := filepath.Join(a.dataDir, themeSubdir)
	return dir, os.MkdirAll(dir, 0o700)
}

// ownThemes are the person's, by their names. A file that is no theme any more, changed by
// hand, is said in the log and left where it is.
func (a *App) ownThemes() []*theme.Theme {
	entries, err := os.ReadDir(filepath.Join(a.dataDir, themeSubdir))
	if a.dataDir == "" || err != nil {
		return nil
	}
	var out []*theme.Theme
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !e.Type().IsRegular() || len(out) == maxThemes {
			continue
		}
		if t := a.ownTheme(id); t != nil {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b *theme.Theme) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

func (a *App) ownTheme(id string) *theme.Theme {
	if a.dataDir == "" || !theme.IsSlug(id) {
		return nil
	}
	data, err := readAtMost(filepath.Join(a.dataDir, themeSubdir, id+".json"), theme.MaxFileBytes)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logs.Warnf("themes: %v", err)
		}
		return nil
	}
	t, err := theme.Parse(data)
	if err != nil || t.Slug() != id {
		logs.Warnf("themes: %s.json is left out: %v", id, err)
		return nil
	}
	return t
}

// Themes are those SnmpLens comes with, the default first, then the person's own.
func (l *Lifecycle) Themes() []*theme.Theme { return append(theme.Embedded(), l.a.ownThemes()...) }

// ThemeOf is one by its ID, nil when it is not there. It can be asked before Start.
func (l *Lifecycle) ThemeOf(id string) *theme.Theme {
	if own, ok := strings.CutPrefix(id, theme.Custom); ok {
		return l.a.ownTheme(own)
	}
	return theme.Get(id)
}

// ThemeImport is what became of a file: a theme, or why it is none.
type ThemeImport struct {
	File     string
	Theme    *theme.Theme
	Replaced bool
	Err      error
}

// ImportThemes adds the themes of files to the person's own. One whose ID is already there
// takes its place.
func (l *Lifecycle) ImportThemes(paths []string) []ThemeImport {
	out := make([]ThemeImport, 0, len(paths))
	for _, p := range paths {
		r := ThemeImport{File: filepath.Base(p)}
		data, err := readAtMost(p, theme.MaxFileBytes)
		if st, serr := os.Stat(p); err != nil && serr == nil && st.Size() > theme.MaxFileBytes {
			err = theme.Problem{Code: theme.TooLarge}
		}
		if err == nil {
			r.Theme, r.Replaced, err = l.a.importTheme(data)
		}
		r.Err = err
		out = append(out, r)
	}
	return out
}

func (a *App) importTheme(data []byte) (t *theme.Theme, replaced bool, err error) {
	if t, err = theme.Parse(data); err != nil {
		return nil, false, err
	}
	dir, err := a.themeDir()
	if err != nil {
		return nil, false, err
	}
	name := filepath.Join(dir, t.Slug()+".json")
	if _, err := os.Stat(name); err == nil {
		replaced = true
	} else if entries, _ := os.ReadDir(dir); len(entries) >= maxThemes {
		return nil, false, fmt.Errorf("%d themes are kept at most", maxThemes)
	}
	// Written as SnmpLens writes one, and not as it came: nothing is kept of a file but
	// what a theme is.
	if err := writeFileAtomic(name, t.File()); err != nil {
		return nil, false, err
	}
	return t, replaced, nil
}

// RemoveTheme takes one of the person's own away.
func (l *Lifecycle) RemoveTheme(id string) error {
	own, ok := strings.CutPrefix(id, theme.Custom)
	if !ok || !theme.IsSlug(own) {
		return fmt.Errorf("%q is not one of your own themes", id)
	}
	dir, err := l.a.themeDir()
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, own+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
