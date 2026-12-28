package kit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gioui.org/font"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/image/math/fixed"
)

// messages are a language's, as the window reads them.
func messages(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, child := range v {
				walk(child)
			}
		case string:
			out = append(out, v)
		}
	}
	// A simulated device that is a file says its words in it, in every language.
	if device, ok := tree.(map[string]any); ok && device["kind"] == "snmplens-simulator-model" {
		tree = device["translations"]
	}
	walk(tree)
	return out
}

// Every word SnmpLens writes is drawn by the faces it carries, whatever fonts
// the system has. Chinese was left to the system's, and was blank in the
// browser, which has none, and full of holes on macOS (#345).
func TestEveryLanguageIsDrawnByTheEmbeddedFaces(t *testing.T) {
	files, err := filepath.Glob("../../../frontend/src/i18n/*.json")
	if err != nil || len(files) < 5 {
		t.Fatalf("the languages: %v, %v", files, err)
	}
	devices, err := filepath.Glob("../../../pkg/simulator/devices/*.json")
	if err != nil || len(devices) == 0 {
		t.Fatalf("the simulated devices: %v, %v", devices, err)
	}
	files = append(files, devices...)
	th := NewTheme()
	for _, f := range files {
		lacking := map[rune]bool{}
		for _, m := range messages(t, f) {
			for _, own := range []font.Typeface{Typeface, Mono} {
				if th.FaceFor(own, m) == own {
					continue
				}
				for _, r := range m {
					if th.FaceFor(own, string(r)) != own {
						lacking[r] = true
					}
				}
			}
		}
		if len(lacking) > 0 {
			var list strings.Builder
			for r := range lacking {
				list.WriteRune(r)
			}
			t.Errorf("%s: no embedded face has %s: run fonts/han.py again (fonts/README.md)", filepath.Base(f), list.String())
		}
	}
}

// drawn lays s out and says which faces drew it, and how many of its glyphs
// are the one that stands for a character no face has.
func drawn(sh *text.Shaper, face font.Typeface, weight font.Weight, s string) (faces map[text.GlyphID]bool, missing int) {
	faces = map[text.GlyphID]bool{}
	sh.LayoutString(text.Parameters{
		Font: font.Font{Typeface: face, Weight: weight}, PxPerEm: fixed.I(14), MaxWidth: 1e6,
	}, s)
	for g, ok := sh.NextGlyph(); ok; g, ok = sh.NextGlyph() {
		if g.Flags&text.FlagParagraphBreak != 0 {
			continue // The end of a line, which is no glyph.
		}
		// A glyph's ID is its size and its face over its number in the face,
		// 0 or all ones for a character the face does not have.
		if n := uint32(g.ID); n == 0 || n == 1<<32-1 {
			missing++
		}
		faces[g.ID>>32] = true
	}
	return faces, missing
}

// The same through Gio, with no font but the embedded ones and in every weight
// the window asks for: what a typeface names is what draws. A message at a time,
// since a space is drawn by the face of the word before it: a face without one
// left a hole as wide as a character there.
func TestChineseNeedsNoFontOfTheSystems(t *testing.T) {
	faces, err := Fonts()
	if err != nil {
		t.Fatal(err)
	}
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	zh := messages(t, "../../../frontend/src/i18n/zh.json")
	for _, own := range []font.Typeface{Typeface, Mono} {
		for _, w := range []font.Weight{font.Normal, font.Medium, font.Bold} {
			var blank int
			var where string
			for _, m := range zh {
				if _, missing := drawn(sh, own, w, m); missing > 0 {
					blank += missing
					where = m
				}
			}
			if blank > 0 {
				t.Errorf("%s, %v: %d characters drawn as nothing, as in %q", own, w, blank, where)
			}
		}
	}
}

// What a device or a person writes goes past the characters embedded, and is
// drawn whole by the system's faces: each Chinese word in one of them, at
// every weight, and none of it blank. On macOS and on Windows, which come with
// the fonts; a Linux may have none.
func TestTheSystemDrawsTheRestInOneFace(t *testing.T) {
	th := NewTheme()
	for _, s := range []string{
		"上海浦东机房核心交换机", "Маршрутизатор", "Δρομολογητής", "서버실", "サーバー室",
		"ห้องเซิร์ฟเวอร์", "שרתים", "الخوادم", "सर्वर",
	} {
		for _, own := range []font.Typeface{Typeface, Mono} {
			face := th.FaceFor(own, s)
			if face == own {
				t.Fatalf("%s is embedded: the test needs a word that is not", s)
			}
			for _, w := range []font.Weight{font.Normal, font.Medium, font.Bold} {
				faces, missing := drawn(th.Shaper, face, w, s)
				if runtime.GOOS != "darwin" && runtime.GOOS != "windows" && missing > 0 {
					t.Logf("%s, %v: this system has no font for it", s, w)
					continue
				}
				if missing > 0 || len(faces) != 1 {
					t.Errorf("%s, %v: %d characters drawn as nothing, %d faces", s, w, missing, len(faces))
				}
			}
		}
	}
}

// A line is as tall whatever is written on it, and its text where Latin's is:
// Chinese embedded, which has Inter's line, a word the system's fonts draw, and
// a field being typed in.
func TestALineKeepsItsHeightWhateverIsWrittenOnIt(t *testing.T) {
	h := newHarness(900)
	theirs := []string{"上海浦东机房", "Маршрут"}
	ours := append([]string{"设置", "Trap 端口："}, theirs...)
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		h.gtx.Metric = unit.Metric{PxPerDp: scale, PxPerSp: scale}
		for _, size := range []unit.Sp{11, 12, 13, 14, 15, 18, 20} {
			for l, texts := range map[LabelStyle][]string{
				h.th.Label(size, h.th.C.Text, ""):        ours,
				h.th.Label(size, h.th.C.Text, "").Bold(): ours,
				h.th.Code(size, h.th.C.Text, ""):         theirs,
			} {
				latin := l
				latin.Text = "Settings"
				want := h.frame(latin.Layout)
				for _, s := range texts {
					l.Text = s
					if got := h.frame(l.Layout); got.Size.Y != want.Size.Y || got.Baseline != want.Baseline {
						t.Errorf("%s in %v at %v sp x%v: %d px high, baseline %d; Latin %d and %d",
							s, l.Face, size, scale, got.Size.Y, got.Baseline, want.Size.Y, want.Baseline)
					}
				}
			}
		}
	}
	h.gtx.Metric = unit.Metric{PxPerDp: 1, PxPerSp: 1}
	var ed widget.Editor
	field := h.th.Field(&ed, "")
	want := h.frame(field.Layout)
	for _, s := range []string{"core-sw-01", "核心交换机", "上海浦东机房"} {
		ed.SetText(s)
		if got := h.frame(field.Layout); got.Size != want.Size {
			t.Errorf("a field holding %s is %v, and empty %v", s, got.Size, want.Size)
		}
	}
}

// Of several lines, the first alone is moved: the rest follow it at the
// distance they always have.
func TestAParagraphInTheSystemsFacesStartsOnItsLine(t *testing.T) {
	h := newHarness(120)
	l := h.th.Body("").Wrapped(0)
	first := func(s string) int {
		l.Text = s
		d := h.frame(l.Layout)
		if d.Size.Y < 30 {
			t.Fatalf("%q took %v, one line", s, d.Size)
		}
		return d.Size.Y - d.Baseline
	}
	want := first(strings.Repeat("switch ", 12))
	if got := first(strings.Repeat("上海浦东机房", 6)); got != want {
		t.Errorf("the first line's baseline is at %d, Latin's at %d", got, want)
	}
}
