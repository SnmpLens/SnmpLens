package kit

import (
	"embed"
	"fmt"

	"gioui.org/font"
	"gioui.org/font/opentype"
	gotext "github.com/go-text/typesetting/font"
)

// The faces the window is drawn in, embedded so that it is drawn alike on
// every system (fonts/README.md). TrueType and OpenType: Gio does not read the
// webview's WOFF2.
//
//go:embed fonts/*.ttf fonts/*.otf
var fontFiles embed.FS

const (
	// Typeface is the interface's: Inter, which is kept to Latin, and for the
	// Chinese interface the characters it is written in.
	Typeface = "Inter, " + han
	// Mono is --font-mono: OIDs, values and identifiers.
	Mono = "JetBrains Mono, " + han
	// han is Noto Sans SC, cut to those characters (fonts/han.py).
	han = "SnmpLens Han"
)

// systemFonts is where every other character is looked for: what a device, a
// MIB or a person writes. Each system's own families, those that are not there
// passed over: Latin's neighbours first, then Chinese, Korean and the scripts
// left, Arial Unicode MS last, since it has something of all of them on macOS.
//
// Named, because the search Gio falls back to goes wrong on its own (v0.10.3,
// with go-text v0.3.5). It takes a character at a time, from the first font
// that has it, Japanese before Chinese: on Windows a Chinese word came out in
// two faces. It looks only among the fonts of one exact weight: on macOS
// Hiragino Sans, which is Japanese, was alone with the interface's Medium, and
// every Chinese character it does without was a blank (#345). And on Linux it
// finds no Thai at all, with Noto Sans Thai there.
//
// Not PingFang SC, macOS's own: go-text finds none on macOS 15, and Hiragino
// Sans GB it does.
const systemFonts = `"Segoe UI", "Helvetica Neue", "Noto Sans", "DejaVu Sans", ` +
	`"Microsoft YaHei UI", "Microsoft YaHei", "Hiragino Sans GB", "Heiti SC", ` +
	`"Noto Sans CJK SC", "Noto Sans SC", "Source Han Sans SC", "WenQuanYi Micro Hei", "WenQuanYi Zen Hei", "Droid Sans Fallback", ` +
	`"Malgun Gothic", "Apple SD Gothic Neo", ` +
	`"Arial", "Tahoma", "Noto Sans Arabic", "Noto Sans Hebrew", "Noto Sans Thai", "Noto Sans Devanagari", "Arial Unicode MS"`

// Fonts parses the embedded faces.
func Fonts() ([]font.FontFace, error) {
	entries, err := fontFiles.ReadDir("fonts")
	if err != nil {
		return nil, err
	}
	var faces []font.FontFace
	for _, e := range entries {
		b, err := fontFiles.ReadFile("fonts/" + e.Name())
		if err != nil {
			return nil, err
		}
		ff, err := opentype.ParseCollection(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		faces = append(faces, ff...)
	}
	return faces, nil
}

// A stack is one of the window's typefaces: its embedded faces, one a family,
// since every weight of a family has the same characters, and what draws a text
// they cannot draw whole, the same Latin with the system's families before han.
type stack struct {
	embedded []*gotext.Font
	theirs   font.Typeface
}

func newStacks(faces []font.FontFace) map[font.Typeface]stack {
	one := map[font.Typeface]*gotext.Font{}
	for _, f := range faces {
		one[f.Font.Typeface] = f.Face.Face().Font
	}
	return map[font.Typeface]stack{
		Typeface: {[]*gotext.Font{one["Inter"], one[han]}, "Inter, " + systemFonts + ", " + han},
		Mono:     {[]*gotext.Font{one["JetBrains Mono"], one[han]}, "JetBrains Mono, " + systemFonts + ", " + han},
	}
}

// FaceFor is the typeface s is drawn in. It is own, Typeface or Mono, when the
// embedded faces have every character of s, as they have of all SnmpLens
// writes. Otherwise it is the system's faces past Latin, for the whole of s: a
// character at a time, a word would change face in its middle.
func (th *Theme) FaceFor(own font.Typeface, s string) font.Typeface {
	st := th.stacks[own]
next:
	for _, r := range s {
		if r < 0x7f {
			continue
		}
		for _, f := range st.embedded {
			if _, ok := f.NominalGlyph(r); ok {
				continue next
			}
		}
		return st.theirs
	}
	return own
}
