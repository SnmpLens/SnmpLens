package kit

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/pkg/theme"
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
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "frontend", "src", "style.css"))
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
	// The backdrop is black at an alpha, which the hexadecimal tokens cannot
	// carry.
	for _, theme := range []struct {
		sel  string
		dark bool
	}{{":root", true}, {`[data-theme="light"]`, false}} {
		m := regexp.MustCompile(`--backdrop-color:\s*rgba\(0, 0, 0, ([0-9.]+)\)`).FindStringSubmatch(block(t, css, theme.sel))
		if m == nil {
			t.Errorf("%s: no --backdrop-color in black", theme.sel)
			continue
		}
		alpha, _ := strconv.ParseFloat(m[1], 64)
		if got, want := backdrop(theme.dark), Wash(RGB(0), alpha); got != want {
			t.Errorf("%s: the backdrop is %v here and %v in style.css", theme.sel, got, want)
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
	_ = coloursOf(darkTokens, true)
	_ = coloursOf(lightTokens, false)
}

// The weights the window draws in: Inter in Normal, Medium and SemiBold, the
// monospace in Normal, and the Chinese in each weight the search for Inter's
// may ask of it.
func TestTheEmbeddedFacesAreTheWindows(t *testing.T) {
	faces, err := Fonts()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, f := range faces {
		got[string(f.Font.Typeface)] = append(got[string(f.Font.Typeface)], f.Font.Weight.String())
	}
	for family := range got {
		slices.Sort(got[family])
	}
	want := map[string][]string{
		"Inter":          {"Medium", "Normal", "SemiBold"},
		"JetBrains Mono": {"Normal"},
		han:              {"Bold", "Medium", "Normal"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the embedded faces are %v, want %v", got, want)
	}
}

// A page that gives a table its height asks the theme for it: whatever the density and the
// size of the text, the rows are all there, with no more than a line's room left under them.
func TestATableIsAsHighAsItsRows(t *testing.T) {
	const rows = 12
	for _, compact := range []bool{false, true} {
		for _, zoom := range []float32{0.9, 1, 1.1, 1.25, 1.5, 2} {
			h := newHarness(500)
			h.th.Compact(compact)
			h.gtx.Metric = unit.Metric{PxPerDp: zoom, PxPerSp: zoom}
			var tb Table
			fits := func(high int) bool {
				h.gtx.Reset()
				h.gtx.Constraints = layout.Exact(image.Pt(h.gtx.Dp(500), high)) // no bar to scroll it across
				h.th.Table(&tb, walkOf(rows).model()).Layout(h.gtx)
				h.r.Frame(h.gtx.Ops)
				p := tb.list.Position
				return p.First == 0 && p.Count == rows && !p.BeforeEnd && p.OffsetLast >= 0
			}
			high := h.th.TableHeight(h.gtx, rows)
			line := h.th.TableHeight(h.gtx, 1) - h.th.TableHeight(h.gtx, 0)
			if !fits(high + h.gtx.Dp(2)) {
				t.Errorf("compact %v at %v: %d px do not hold %d rows, %d too few", compact, zoom, high, rows, -tb.list.Position.OffsetLast)
			}
			if fits(high - line) {
				t.Errorf("compact %v at %v: %d px are a line more than %d rows need", compact, zoom, high, rows)
			}
		}
	}
}

// Compact, everything keeps its text whole and takes less room, and nothing else changes.
func TestCompactTakesLessRoom(t *testing.T) {
	var click widget.Clickable
	var choice Choice
	var list Select
	var text widget.Editor
	text.SingleLine = true
	size := func(compact bool, w func(*Theme) layout.Widget) image.Point {
		h := newHarness(400)
		h.th.Compact(compact)
		return h.frame(w(h.th)).Size
	}
	for name, w := range map[string]func(*Theme) layout.Widget{
		"a button":        func(th *Theme) layout.Widget { return th.Button(&click, Secondary, "Execute").Layout },
		"a small button":  func(th *Theme) layout.Widget { return th.Button(&click, Secondary, "Execute").Smaller().Layout },
		"a panel's":       func(th *Theme) layout.Widget { return th.PanelButton(&click, "eye", "View").Layout },
		"a choice":        func(th *Theme) layout.Widget { return th.Segmented(&choice, "GET", "WALK").Layout },
		"a list":          func(th *Theme) layout.Widget { return th.Select(&list, "public", "private").Layout },
		"a field":         func(th *Theme) layout.Widget { return th.Field(&text, "OID").Layout },
		"a panel's entry": func(th *Theme) layout.Widget { return th.Entry(&click, "eye", "A line").Layout },
	} {
		wide, tight := size(false, w), size(true, w)
		if tight.Y >= wide.Y || tight.Y < 18 {
			t.Errorf("%s is %d px high, and compact %d", name, wide.Y, tight.Y)
		}
		if tight.X != wide.X {
			t.Errorf("%s is %d px wide, and compact %d", name, wide.X, tight.X)
		}
	}
}

// A word on a tint of its own colour, and what says something of its own, are
// read in every theme but the default, which is drawn as it always was.
func TestATagIsReadInEveryTheme(t *testing.T) {
	th := NewTheme()
	for _, x := range theme.Embedded() {
		for _, dark := range []bool{true, false} {
			th.Wear(x)
			th.SetDark(dark)
			c := th.C
			for name, col := range map[string]color.NRGBA{"muted": c.Muted, "good": c.Good, "bad": c.Bad, "warn": c.Warn, "accent": c.Accent, "oid": c.OID, "red": RGB(0xd03b3b)} {
				tint := Wash(col, 0.2)
				got := c.OnTint(col, tint)
				if x.ID == theme.Default {
					if got != col || c.Reads(col, theme.TextRatio) != col {
						t.Errorf("the default theme's %s is %v, not %v", name, got, col)
					}
					continue
				}
				for _, ground := range []color.NRGBA{c.Bg, c.Card, c.Cell} {
					if n := theme.Contrast(hex(got), theme.Over(hex(tint), hex(ground), 0.2)); n < theme.TextRatio {
						t.Errorf("%s, dark %v: a %s tag is %.2f:1", x.Name, dark, name, n)
					}
					if n := theme.Contrast(hex(c.Reads(col, theme.TextRatio)), hex(ground)); n < theme.TextRatio {
						t.Errorf("%s, dark %v: %s is %.2f:1", x.Name, dark, name, n)
					}
				}
			}
		}
	}
}
