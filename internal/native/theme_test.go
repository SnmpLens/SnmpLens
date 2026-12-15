package native

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// block is the declarations of the rule whose selector is sel, as the
// stylesheet writes it: the selector at the start of a line, the block up to
// the first closing brace at the start of one.
func block(t *testing.T, css, sel string) string {
	t.Helper()
	at := strings.Index(css, "\n"+sel+" {\n")
	if at < 0 {
		t.Fatalf("style.css has no %s block", sel)
	}
	body := css[at+len(sel)+4:]
	end := strings.Index(body, "\n}")
	if end < 0 {
		t.Fatalf("the %s block does not end", sel)
	}
	return body[:end]
}

var hexDecl = regexp.MustCompile(`(?m)^\s*(--[a-z0-9-]+):\s*#([0-9a-fA-F]{6}|[0-9a-fA-F]{3})\s*;`)

// The two windows are one application: every colour this window draws by a
// variable's name is that variable's value in the stylesheet, in each theme.
// Lagune moved every one of them; a copy here that nobody holds to the file is
// how the native window would have kept the old palette without a word.
func TestTheColoursAreTheStylesheets(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "style.css"))
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout has CRLF line endings, and the blocks are found by
	// their lines.
	css := strings.ReplaceAll(string(raw), "\r\n", "\n")
	for _, theme := range []struct {
		sel    string
		tokens map[string]uint32
	}{
		{":root", darkTokens},
		{`[data-theme="light"]`, lightTokens},
	} {
		declared := map[string]uint32{}
		for _, m := range hexDecl.FindAllStringSubmatch(block(t, css, theme.sel), -1) {
			h := m[2]
			if len(h) == 3 { // #fff is #ffffff
				h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
			}
			v, _ := strconv.ParseUint(h, 16, 32)
			declared[m[1]] = uint32(v)
		}
		for name, want := range theme.tokens {
			got, ok := declared[name]
			switch {
			case !ok:
				t.Errorf("%s: style.css declares no %s as a colour", theme.sel, name)
			case got != want:
				t.Errorf("%s: %s is #%06x in style.css and #%06x here", theme.sel, name, got, want)
			}
		}
	}
	// Both themes give every colour the drawing asks for.
	for name := range darkTokens {
		if _, ok := lightTokens[name]; !ok {
			t.Errorf("the light theme has no %s", name)
		}
	}
	for name := range lightTokens {
		if _, ok := darkTokens[name]; !ok {
			t.Errorf("the dark theme has no %s", name)
		}
	}
	_ = themeColours(true)
	_ = themeColours(false)
}

func TestTheWindowIsSetInInter(t *testing.T) {
	faces, err := fonts()
	if err != nil {
		t.Fatal(err)
	}
	weights := map[string]map[string]bool{typeface: {}, mono: {}}
	for _, f := range faces {
		w, ok := weights[string(f.Font.Typeface)]
		if !ok {
			t.Errorf("a face of %q among the embedded fonts", f.Font.Typeface)
			continue
		}
		w[fmt.Sprint(f.Font.Weight)] = true
	}
	// The weights the window draws in: Inter in Normal, Medium and SemiBold,
	// the monospace in Normal.
	if len(weights[typeface]) != 3 || len(weights[mono]) != 1 {
		t.Errorf("weights %v, want Inter's three and the monospace's one", weights)
	}
}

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
