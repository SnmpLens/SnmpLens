package native

import (
	"embed"
	"fmt"
	"image/color"

	"gioui.org/font"
	"gioui.org/font/opentype"
)

// The window's colours are the webview's: the variables of
// frontend/src/style.css, one set per theme, by the names that file gives them
// (design/visual-identity.md). theme_test.go reads the file and holds these to
// it, so the two windows cannot drift apart.
var (
	darkTokens = map[string]uint32{
		"--bg-color":         0x171a19,
		"--bg-light-color":   0x1c1f1e,
		"--bg-lighter-color": 0x242827,
		"--border-color":     0x303533,
		"--text-color":       0xeceae4,
		"--text-muted":       0x8e928d,
		"--accent-color":     0x63b3d1,
		"--accent-fill":      0x2e7a9c,
		"--text-on-accent":   0xffffff,
		"--success-color":    0x4cc98b,
		"--error-color":      0xef6f68,
		"--warning-color":    0xe6b450,
		"--text-on-status":   0x111413,
	}
	lightTokens = map[string]uint32{
		"--bg-color":         0xfaf9f6,
		"--bg-light-color":   0xf1efe9,
		"--bg-lighter-color": 0xe7e4dc,
		"--border-color":     0xdad6cc,
		"--text-color":       0x1b1d21,
		"--text-muted":       0x62656b,
		"--accent-color":     0x1a6688,
		"--accent-fill":      0x1a6688,
		"--text-on-accent":   0xffffff,
		"--success-color":    0x126b36,
		"--error-color":      0xae2f25,
		"--warning-color":    0x865706,
		"--text-on-status":   0xffffff,
	}
)

// colours are one theme's, under the names the drawing uses.
type colours struct {
	bg, card, cell, border color.NRGBA
	text, muted            color.NRGBA
	accent, fill, onFill   color.NRGBA
	good, bad, warn        color.NRGBA
	onStatus               color.NRGBA
	dark                   bool
}

func coloursOf(tokens map[string]uint32, dark bool) colours {
	c := func(name string) color.NRGBA {
		v, ok := tokens[name]
		if !ok {
			panic("native: no colour " + name)
		}
		return rgb(v)
	}
	return colours{
		bg: c("--bg-color"), card: c("--bg-light-color"), cell: c("--bg-lighter-color"), border: c("--border-color"),
		text: c("--text-color"), muted: c("--text-muted"),
		accent: c("--accent-color"), fill: c("--accent-fill"), onFill: c("--text-on-accent"),
		good: c("--success-color"), bad: c("--error-color"), warn: c("--warning-color"),
		onStatus: c("--text-on-status"),
		dark:     dark,
	}
}

// themeColours are the dark theme's or the light one's.
func themeColours(dark bool) colours {
	if dark {
		return coloursOf(darkTokens, true)
	}
	return coloursOf(lightTokens, false)
}

// kind is the colour a state is drawn in.
func (c colours) kind(k stateKind) color.NRGBA {
	switch k {
	case stateGood:
		return c.good
	case stateBad, stateFailed:
		return c.bad
	case stateWarn:
		return c.warn
	case stateValue:
		return c.accent
	}
	return c.border
}

// mix is a over b by the fraction f of a, for a tint: a state's colour washed
// into the card it sits on.
func mix(a, b color.NRGBA, f float64) color.NRGBA {
	m := func(x, y uint8) uint8 { return uint8(float64(x)*f + float64(y)*(1-f) + 0.5) }
	return color.NRGBA{R: m(a.R, b.R), G: m(a.G, b.G), B: m(a.B, b.B), A: 0xff}
}

// The interface's faces, in the weights the window draws in (fonts/README.md).
// TrueType: Gio does not read the webview's WOFF2. Kept to the Latin the five
// languages need; Chinese falls back to the system's fonts, which the shaper
// loads.
//
//go:embed fonts/*.ttf
var fontFiles embed.FS

const (
	typeface = "Inter"
	// mono is --font-mono: OIDs and the names the MIBs give them.
	mono = "JetBrains Mono"
)

// fonts parses the embedded faces.
func fonts() ([]font.FontFace, error) {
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
