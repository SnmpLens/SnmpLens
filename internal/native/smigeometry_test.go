package native

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"SnmpLens/pkg/mib"
)

// geometryMib is scenes.js's: a MIB written to make underlines hard to place
// — tabs, accented and CJK characters before the word on its line, and a
// problem two hundred lines down — its problems located by searching the
// text.
func geometryMib() (string, []mib.Diagnostic) {
	lines := []string{
		"GEOMETRY-MIB DEFINITIONS ::= BEGIN",
		"IMPORTS",
		"\tOBJECT-TYPE, Integer32, enterprises",
		"\t\tFROM SNMPv2-SMI;",
		"",
		"geoRoot OBJECT IDENTIFIER ::= { enterprises 99979 }",
		"",
		"geoTabbed OBJECT-TYPE",
		"\tSYNTAX\tIntegerr32",
		"\tMAX-ACCESS\tread-only",
		"\tSTATUS\tcurrent",
		"\tDESCRIPTION\t\"Température — 温度 ±\" ::= { geoRot 1 }",
		"",
	}
	for i := 2; i <= 32; i++ {
		lines = append(lines,
			fmt.Sprintf("geoFiller%d OBJECT-TYPE", i),
			"    SYNTAX      Integer32",
			"    MAX-ACCESS  read-only",
			"    STATUS      current",
			fmt.Sprintf("    DESCRIPTION \"Filler %d, so that the last problem is far down.\"", i),
			fmt.Sprintf("    ::= { geoRoot %d }", i),
			"",
		)
	}
	lines = append(lines,
		"geoLast OBJECT-TYPE",
		"\t\tSYNTAX\t\tUnknownType",
		"    MAX-ACCESS  read-only",
		"    STATUS      current",
		"    DESCRIPTION \"The last one.\"",
		"    ::= { geoRoot 99 }",
		"END",
		"",
	)
	find := func(needle, severity, code string) mib.Diagnostic {
		for i, l := range lines {
			if at := strings.Index(l, needle); at >= 0 {
				return mib.Diagnostic{
					Line: i + 1, Column: utf8.RuneCountInString(l[:at]) + 1,
					Severity: severity, Code: code, Symbol: needle, Message: needle + " is placed here for the geometry check",
				}
			}
		}
		panic(needle)
	}
	return strings.Join(lines, "\n"), []mib.Diagnostic{
		find("geoTabbed", "warning", "no-description"),
		find("Integerr32", "error", "unknown-type"),
		find("geoRot", "error", "unknown-parent"),
		find("UnknownType", "error", "unknown-type"),
	}
}

// editorcheck.mjs for the Gio surface: every problem's underline holds
// exactly its word — the runes it covers are the word, and the squiggle drawn
// on screen runs under those runes' glyphs on their line — near the top, then
// after scrolling to the bottom. Drawn off screen, so skipped where there is
// no GPU to draw with.
func TestTheUnderlinesHoldTheirWordOnScreen(t *testing.T) {
	offScreen(t)
	content, diags := geometryMib()
	s, e := editorShell(t)
	s.size.Y = 900
	// Under a name the list already shows: what is read is the content.
	s.app.edFiles["ACME-MIB"] = content
	s.openFile(e, "ACME-MIB")
	s.settle("the analysis", func() bool { return !e.checking })
	sf := e.surface
	sf.setDiagnostics(diags, s.u.th.C)

	// Where the surface is in the window, from where a pointer over it is.
	s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(1000, 300)})
	s.frame()
	if !sf.hover.over {
		t.Fatal("the pointer is not over the editor")
	}
	origin := sf.hover.origin
	runes := []rune(sf.text())
	spans := underlineSpans(sf.text(), diags)
	if len(spans) != len(diags) {
		t.Fatalf("%d underlines for %d problems", len(spans), len(diags))
	}

	check := func(sp underlineSpan) {
		d := diags[sp.diag]
		if got := string(runes[sp.from:sp.to]); got != d.Symbol {
			t.Errorf("%s: the underline holds %q", d.Symbol, got)
			return
		}
		s.frame()
		png, err := renderPNG(s.gtx.Ops, s.size)
		if err != nil {
			noGPU(t, err)
		}
		img := decodePNG(t, png)
		tv := sf.ed.TextView()
		from, to := tv.RuneCoords(sp.from).Round(), tv.RuneCoords(sp.to).Round()
		if from.Y != to.Y {
			t.Errorf("%s spans two lines on screen", d.Symbol)
			return
		}
		box, _ := tv.TextLayout().ClosestToRune(sp.from)
		gutter := sf.ed.GutterWidth()
		want := s.u.th.C.Bad
		if sp.warning {
			want = s.u.th.C.Warn
		}
		// The squiggle's pixels in the band under the line, across the
		// surface.
		top, bottom := origin.Y+from.Y-2, origin.Y+from.Y+box.Descent.Ceil()+4
		lo, hi := -1, -1
		for y := top; y <= bottom; y++ {
			for x := origin.X + gutter; x < s.size.X; x++ {
				if nearColour(img.At(x, y), want) {
					if lo < 0 || x < lo {
						lo = x
					}
					hi = max(hi, x)
				}
			}
		}
		wantLo, wantHi := origin.X+gutter+from.X, origin.X+gutter+to.X
		if lo < 0 {
			t.Errorf("%s (line %d): no underline drawn under its line", d.Symbol, d.Line)
			return
		}
		if abs(lo-wantLo) > 3 || abs(hi-wantHi) > 3 {
			t.Errorf("%s (line %d): the underline runs over x %d to %d, the word over %d to %d", d.Symbol, d.Line, lo, hi, wantLo, wantHi)
		}
	}
	for _, sp := range spans[:3] {
		check(sp)
	}
	// Scrolled to the bottom.
	sf.jumpTo(strings.Count(content, "\n"), 1)
	s.frame()
	s.frame()
	if sf.ed.TextView().ScrollOff().Y == 0 {
		t.Fatal("the editor did not scroll")
	}
	check(spans[3])
}

func nearColour(c color.Color, want color.NRGBA) bool {
	r, g, b, _ := c.RGBA()
	d := func(a uint32, w uint8) int { return abs(int(a>>8) - int(w)) }
	return d(r, want.R)+d(g, want.G)+d(b, want.B) < 60
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func decodePNG(t *testing.T, b []byte) image.Image {
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// offScreen lets a test draw with no display at all, as on a CI runner: Mesa
// takes X11 for its default platform there, and eglInitialize fails without a
// server to talk to. Its surfaceless platform needs none, and draws with
// llvmpipe where there is no GPU.
func offScreen(t *testing.T) {
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("EGL_PLATFORM") == "" {
		t.Setenv("EGL_PLATFORM", "surfaceless")
	}
}

// noGPU skips a test that draws off screen where there is nothing to draw
// with, except on Linux in CI, where Mesa comes with WebKit's packages and a
// skip would be the check quietly gone.
func noGPU(t *testing.T, err error) {
	t.Helper()
	if os.Getenv("CI") != "" && runtime.GOOS == "linux" {
		t.Fatalf("no headless window in CI: %v", err)
	}
	t.Skipf("no headless window: %v", err)
}
