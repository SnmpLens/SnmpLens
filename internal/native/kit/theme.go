// Package kit is the native window's components: the theme and the controls
// every page is built from, drawn in the look both windows wear
// (design/visual-identity.md). A page asks for a button, a field or a tree,
// never draws one itself, so that the look is decided once.
package kit

import (
	"embed"
	"fmt"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/text"
	"gioui.org/widget/material"
)

// The colours are the webview's: the variables of frontend/src/style.css, one
// set per theme, by the names that file gives them. theme_test.go reads the
// file and holds these to it, so the two windows cannot drift apart.
var (
	darkTokens = map[string]uint32{
		"--bg-color":           0x171a19,
		"--bg-light-color":     0x1c1f1e,
		"--bg-lighter-color":   0x242827,
		"--bg-disabled":        0x3a3f3d,
		"--bg-disabled-hover":  0x474d4b,
		"--border-color":       0x303533,
		"--border-hover":       0x4e5552,
		"--text-color":         0xeceae4,
		"--text-light":         0xd4d2cc,
		"--text-muted":         0x8e928d,
		"--accent-color":       0x63b3d1,
		"--accent-hover-color": 0x85c6de,
		"--accent-fill":        0x2e7a9c,
		"--accent-fill-hover":  0x286c8a,
		"--text-on-accent":     0xffffff,
		"--success-color":      0x4cc98b,
		"--error-color":        0xef6f68,
		"--error-dark":         0xc8433c,
		"--error-hover":        0xb13a33,
		"--warning-color":      0xe6b450,
		"--text-on-status":     0x111413,
		"--oid-color":          0x7cc0da,
		"--name-color":         0xe2c07e,
		"--text-dimmed":        0xa8aba5,
		"--favorites-color":    0xffd700,
	}
	lightTokens = map[string]uint32{
		"--bg-color":           0xfaf9f6,
		"--bg-light-color":     0xf1efe9,
		"--bg-lighter-color":   0xe7e4dc,
		"--bg-disabled":        0xc9c5bb,
		"--bg-disabled-hover":  0xb3aea3,
		"--border-color":       0xdad6cc,
		"--border-hover":       0xa9a49a,
		"--text-color":         0x1b1d21,
		"--text-light":         0x33363b,
		"--text-muted":         0x62656b,
		"--accent-color":       0x1a6688,
		"--accent-hover-color": 0x145470,
		"--accent-fill":        0x1a6688,
		"--accent-fill-hover":  0x145470,
		"--text-on-accent":     0xffffff,
		"--success-color":      0x126b36,
		"--error-color":        0xae2f25,
		"--error-dark":         0x8f2219,
		"--error-hover":        0xc2362b,
		"--warning-color":      0x865706,
		"--text-on-status":     0xffffff,
		"--oid-color":          0x1a6283,
		"--name-color":         0x7c4d00,
		"--text-dimmed":        0x4e5157,
		"--favorites-color":    0xb8860b,
	}
)

// Colours are one theme's, under the names the components use.
type Colours struct {
	Bg, Card, Cell         color.NRGBA // --bg-color, --bg-light-color, --bg-lighter-color
	Control, ControlHover  color.NRGBA // --bg-disabled and its hover: a secondary button
	Border, BorderHover    color.NRGBA
	Text, TextLight, Muted color.NRGBA
	Accent, AccentHover    color.NRGBA // links, borders, indicators: never a fill under text
	Fill, FillHover        color.NRGBA // a filled control, which carries OnFill
	OnFill                 color.NRGBA
	Good, Bad, Warn        color.NRGBA
	BadFill, BadFillHover  color.NRGBA // --error-dark and --error-hover: a danger button
	OnStatus               color.NRGBA // text on Good, Bad or Warn
	OID, Name              color.NRGBA
	// Dimmed is --text-dimmed, a comment's colour; Favourite is
	// --favorites-color, the star's and the MIB editor's ::=.
	Dimmed, Favourite color.NRGBA
	// Backdrop is --backdrop-color, under a modal dialog.
	Backdrop color.NRGBA
	Dark     bool
}

func coloursOf(tokens map[string]uint32, dark bool) Colours {
	c := func(name string) color.NRGBA {
		v, ok := tokens[name]
		if !ok {
			panic("kit: no colour " + name)
		}
		return RGB(v)
	}
	return Colours{
		Bg: c("--bg-color"), Card: c("--bg-light-color"), Cell: c("--bg-lighter-color"),
		Control: c("--bg-disabled"), ControlHover: c("--bg-disabled-hover"),
		Border: c("--border-color"), BorderHover: c("--border-hover"),
		Text: c("--text-color"), TextLight: c("--text-light"), Muted: c("--text-muted"),
		Accent: c("--accent-color"), AccentHover: c("--accent-hover-color"),
		Fill: c("--accent-fill"), FillHover: c("--accent-fill-hover"), OnFill: c("--text-on-accent"),
		Good: c("--success-color"), Bad: c("--error-color"), Warn: c("--warning-color"),
		BadFill: c("--error-dark"), BadFillHover: c("--error-hover"),
		OnStatus: c("--text-on-status"),
		OID:      c("--oid-color"), Name: c("--name-color"),
		Dimmed: c("--text-dimmed"), Favourite: c("--favorites-color"),
		Backdrop: backdrop(dark),
		Dark:     dark,
	}
}

// backdrop is style.css's --backdrop-color, black at 0.6 over the dark theme
// and 0.4 over the light: an alpha the hexadecimal tokens above cannot carry.
func backdrop(dark bool) color.NRGBA {
	if dark {
		return Wash(RGB(0), 0.6)
	}
	return Wash(RGB(0), 0.4)
}

// Hover is --hover-overlay: white over the dark theme, black over the light.
func (c Colours) Hover() color.NRGBA {
	if c.Dark {
		return color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 13}
	}
	return color.NRGBA{A: 10}
}

// Wash is a colour washed into a background, as the stylesheet's -subtle
// variables do: an accent row selected, an error cell.
func Wash(c color.NRGBA, f float64) color.NRGBA {
	c.A = uint8(f*255 + 0.5)
	return c
}

// State is what a mark's colour says.
type State int

const (
	StateUnknown State = iota
	StateValue
	StateGood
	StateWarn
	StateBad
	StateFailed
)

// Kind is the colour a state is drawn in.
func (c Colours) Kind(k State) color.NRGBA {
	switch k {
	case StateGood:
		return c.Good
	case StateBad, StateFailed:
		return c.Bad
	case StateWarn:
		return c.Warn
	case StateValue:
		return c.Accent
	}
	return c.Muted
}

// RGB is an opaque colour from its hexadecimal value.
func RGB(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

// Mix is a over b by the fraction f of a.
func Mix(a, b color.NRGBA, f float64) color.NRGBA {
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
	// Typeface is the interface's: Inter.
	Typeface = "Inter"
	// Mono is --font-mono: OIDs, values and identifiers.
	Mono = "JetBrains Mono"
)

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

// Theme is what every component draws with: the shaper and the faces, and the
// colours of the theme in use.
type Theme struct {
	Shaper *text.Shaper
	C      Colours
	// TextSize is the body's, in sp.
	TextSize float32
	// mat is Gio's material theme, for the parts of Gio drawn through it: an
	// editor's selection, a list's scrollbar.
	mat *material.Theme
	// window is the window's size, pressAt where the pointer last pressed
	// in it and pointerAt where it last was, all from Root: what an overlay
	// needs to open where there is room.
	window    image.Point
	pressAt   image.Point
	pointerAt image.Point
	root      int
}

// Root is the window's first layout, under everything else: it gives the
// theme the window's size, and registers a handler over the whole window,
// which every press reaches — Gio delivers a press to the handlers of the
// areas enclosing the one it hit — so that a select knows where it is.
// What it returns is popped once the window is laid out.
func (th *Theme) Root(gtx C) clip.Stack {
	th.window = gtx.Constraints.Max
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &th.root, Kinds: pointer.Press | pointer.Move | pointer.Enter})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			th.pointerAt = e.Position.Round()
			if e.Kind == pointer.Press {
				th.pressAt = th.pointerAt
			}
		}
	}
	st := clip.Rect{Max: th.window}.Push(gtx.Ops)
	event.Op(gtx.Ops, &th.root)
	return st
}

// NewTheme is the theme in its dark colours; SetDark switches them.
func NewTheme() *Theme {
	faces, err := Fonts()
	if err != nil {
		// Built into the executable: this is a broken build, not a machine.
		panic("kit: " + err.Error())
	}
	th := &Theme{Shaper: text.NewShaper(text.WithCollection(faces)), TextSize: 14}
	th.mat = material.NewTheme()
	th.mat.Shaper = th.Shaper
	th.mat.Face = Typeface
	th.SetDark(true)
	return th
}

// SetDark takes the dark theme's colours or the light one's.
func (th *Theme) SetDark(dark bool) {
	if dark {
		th.C = coloursOf(darkTokens, true)
	} else {
		th.C = coloursOf(lightTokens, false)
	}
	th.mat.Palette = material.Palette{Bg: th.C.Bg, Fg: th.C.Text, ContrastBg: th.C.Fill, ContrastFg: th.C.OnFill}
	th.mat.TextSize = 14
}

// Material is Gio's material theme in the kit's colours and faces, for what
// is drawn through Gio's own styles.
func (th *Theme) Material() *material.Theme { return th.mat }
