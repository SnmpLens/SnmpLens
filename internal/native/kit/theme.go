// Package kit is the native window's components: the theme and the controls
// every page is built from, drawn in the look both windows wear
// (design/visual-identity.md). A page asks for a button, a field or a tree,
// never draws one itself, so that the look is decided once.
package kit

import (
	"image"
	"image/color"
	"slices"
	"sync"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/pkg/theme"
)

// The colours of the default theme are the webview's: the variables of
// frontend/src/style.css, one set per theme, by the names that file gives them.
// They are read from the file of the default theme (pkg/theme/themes), and
// theme_test.go holds them to the stylesheet, so the two windows cannot drift
// apart.
var (
	darkTokens  = stylesheet(true)
	lightTokens = stylesheet(false)
)

func stylesheet(dark bool) map[string]uint32 {
	all, out := theme.Get(theme.Default).Colours(dark), map[string]uint32{}
	for _, name := range theme.Stylesheet() {
		out[name] = all[name]
	}
	return out
}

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

	// series are a chart's curves and hues the kinds a list tells apart, the
	// theme's own or the default's.
	series [theme.Series]color.NRGBA
	hues   [HueOrange + 1]color.NRGBA
	// fits is what Reads has worked out over this theme, nil in the default
	// one, over which every colour was chosen.
	fits *fits
}

func coloursOf(tokens map[string]uint32, dark bool) Colours {
	c := func(name string) color.NRGBA {
		v, ok := tokens[name]
		if !ok {
			panic("kit: no colour " + name)
		}
		return RGB(v)
	}
	out := Colours{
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
	// The stylesheet has no name for these.
	own := theme.Get(theme.Default).Colours(dark)
	pick := func(name string) color.NRGBA {
		if v, ok := tokens[name]; ok {
			return RGB(v)
		}
		return RGB(own[name])
	}
	for i := range out.series {
		out.series[i] = pick(theme.SeriesToken(i))
	}
	out.hues[HueNone] = out.Muted
	for i, name := range theme.Hues {
		out.hues[HueNone+1+Hue(i)] = pick("--hue-" + name)
	}
	return out
}

// Series is the colour of a chart's curve, the last for anything past it.
func (c Colours) Series(i int) color.NRGBA { return c.series[min(i, len(c.series)-1)] }

// Reads is a colour that says something of its own, an operation, a VLAN, how
// serious an alert is, as it is to be drawn over this theme: itself in the
// default one, over which it was chosen, and in another as much lighter or
// darker as it takes to have the contrast asked (3 for what is drawn, 4.5 for
// what is written). Its hue is kept, since that is what says it.
func (c Colours) Reads(col color.NRGBA, ratio float64) color.NRGBA {
	if c.fits == nil {
		return col
	}
	return c.fits.of(fitted{col: col, ratio: ratio})
}

// OnTint is what is written on a tint laid over the page or a card, in the same
// way: as it is in the default theme, and else as much further from the tint as
// it takes to be read. A word on a tint of its own colour is the usual one.
func (c Colours) OnTint(col, tint color.NRGBA) color.NRGBA {
	if c.fits == nil {
		return col
	}
	return c.fits.of(fitted{col: col, ratio: theme.TextRatio, tint: tint})
}

// Own is such a colour that was chosen for each side, drawn and not written.
func (c Colours) Own(dark, light uint32) color.NRGBA {
	if c.Dark {
		return c.Reads(RGB(dark), theme.GraphicRatio)
	}
	return c.Reads(RGB(light), theme.GraphicRatio)
}

// fits remembers what each colour came to over a page and its cards: it is
// asked for at every frame, for every line of a map.
type fits struct {
	on  []uint32
	mu  sync.Mutex
	was map[fitted]color.NRGBA
}

type fitted struct {
	col   color.NRGBA
	ratio float64
	tint  color.NRGBA // what is laid over the page first, nothing when it is not visible
}

func (f *fits) of(k fitted) color.NRGBA {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, ok := f.was[k]
	if !ok {
		on := slices.Clone(f.on)
		for i := range on {
			on[i] = theme.Over(hex(k.tint), on[i], float64(k.tint.A)/255)
		}
		out = RGB(theme.Fit(hex(k.col), k.ratio, on...))
		out.A = k.col.A
		f.was[k] = out
	}
	return out
}

func hex(c color.NRGBA) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }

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

// Theme is what every component draws with: the shaper and the faces, and the
// colours of the theme in use.
type Theme struct {
	Shaper *text.Shaper
	C      Colours
	stacks map[font.Typeface]stack
	// TextSize is the body's, in sp.
	TextSize float32
	// mat is Gio's material theme, for the parts of Gio drawn through it: an
	// editor's selection, a list's scrollbar.
	mat *material.Theme
	// window is the window's size, pressAt where the pointer last pressed
	// in it and pointerAt where it last was, all from Root: what an overlay
	// needs to open where there is room.
	window image.Point
	// dialogs are those drawn in this frame.
	dialogs []*Dialog
	// menu is the one drawn last, and menuItems what was in it.
	menu      *Menu
	menuItems []MenuItem
	pressAt   image.Point
	pointerAt image.Point
	root      int
	used      *use
	// worn is the theme drawn in, and sides its colours, dark then light: those
	// of the default theme for a side it does not give.
	worn  *theme.Theme
	sides [2]Colours
	// compact is the density.
	compact bool
	// heard is what the components said in this frame, for a screen reader (heard.go).
	heard    []a11y.Said
	told     []string
	keyboard keyboard
	// Glyph is what a button with an icon and no word is called, in the window's
	// language: a page that means something else by one says so (Named).
	Glyph func(icon string) string
}

// Root is the window's first layout, under everything else: it gives the
// theme the window's size, and registers a handler over the whole window,
// which every press reaches — Gio delivers a press to the handlers of the
// areas enclosing the one it hit — so that a select knows where it is.
// What it returns is popped once the window is laid out.
func (th *Theme) Root(gtx C) clip.Stack {
	th.revealFocus(gtx)
	th.dialogs, th.heard = th.dialogs[:0], nil
	th.keyboard.begin()
	th.menuFirst(gtx)
	th.window = gtx.Constraints.Max
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &th.root, Kinds: pointer.Press | pointer.Move | pointer.Enter | pointer.Drag})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			th.pointerAt = e.Position.Round()
			th.Use(gtx.Now)
			if e.Kind == pointer.Press {
				th.pressAt = th.pointerAt
			}
		}
	}
	st := clip.Rect{Max: th.window}.Push(gtx.Ops)
	event.Op(gtx.Ops, &th.root)
	return st
}

// PressedAt is where the pointer last pressed in the window: what is opened by it opens there.
func (th *Theme) PressedAt() image.Point { return th.pressAt }

// Dialogs are those drawn since the frame began, the one on top last.
func (th *Theme) Dialogs() []*Dialog { return th.dialogs }

// NewTheme is the theme in its dark colours; SetDark switches them.
func NewTheme() *Theme {
	faces, err := Fonts()
	if err != nil {
		// Built into the executable: this is a broken build, not a machine.
		panic("kit: " + err.Error())
	}
	return newTheme(text.NewShaper(text.WithCollection(faces)), newStacks(faces))
}

// Twin is a theme for a second window, whose text is shaped by the first one's shaper:
// the two are never laid out at once, and the shapes kept are the same.
func (th *Theme) Twin() *Theme {
	twin := newTheme(th.Shaper, th.stacks)
	twin.used, twin.Glyph = th.used, th.Glyph
	return twin
}

func newTheme(shaper *text.Shaper, s map[font.Typeface]stack) *Theme {
	th := &Theme{Shaper: shaper, stacks: s, TextSize: 14, used: &use{}}
	th.mat = material.NewTheme()
	th.mat.Shaper = th.Shaper
	th.mat.Face = Typeface
	th.Wear(nil)
	th.SetDark(true)
	return th
}

// Wear takes a theme, the default one when it is nil. Its side is SetDark's to
// say.
func (th *Theme) Wear(t *theme.Theme) {
	if t == nil {
		t = theme.Get(theme.Default)
	}
	if t == th.worn {
		return
	}
	th.worn = t
	th.sides = [2]Colours{sideOf(t, true), sideOf(t, false)}
	th.SetDark(th.C.Dark)
}

// Worn is the theme drawn in.
func (th *Theme) Worn() *theme.Theme { return th.worn }

func sideOf(t *theme.Theme, dark bool) Colours {
	base := theme.Get(theme.Default)
	if t == base || !t.Has(dark) {
		return coloursOf(base.Colours(dark), dark)
	}
	tokens := t.Colours(dark)
	c := coloursOf(tokens, dark)
	c.fits = &fits{on: []uint32{tokens["--bg-color"], tokens["--bg-light-color"], tokens["--bg-lighter-color"]}, was: map[fitted]color.NRGBA{}}
	return c
}

// Compact has the components keep less room above and below what they hold: more
// rows on a page, and nothing smaller to read.
func (th *Theme) Compact(on bool) { th.compact = on }

// Pad is the room a component keeps above and below what it holds, half of it when
// the window is compact. A page's own rows ask it too.
func (th *Theme) Pad(room unit.Dp) unit.Dp {
	if th.compact {
		return room / 2
	}
	return room
}

// TableHeight is how high a table of so many rows is, its header with them: what a
// page that gives one its own height asks for. A line of text is as high as it is drawn,
// which is not to the pixel what its size says.
func (th *Theme) TableHeight(gtx C, rows int) int {
	line := func(l LabelStyle, pad unit.Dp) int {
		defer op.Record(gtx.Ops).Stop()
		gtx.Constraints = layout.Constraints{Max: image.Pt(1000, 1000)}
		return l.Layout(gtx).Size.Y + 2*gtx.Dp(th.Pad(pad))
	}
	head := line(th.Label(unit.Sp(th.TextSize-2), th.C.Text, "0").Bold(), 6)
	size := unit.Sp(th.TextSize - 1)
	row := max(line(th.Code(size, th.C.Text, "0"), 5), line(th.Label(size, th.C.Text, "0"), 5))
	return head + rows*(row+gtx.Dp(1))
}

// High is the same of this one.
func (s TableStyle) High(gtx C, rows int) int { return s.th.TableHeight(gtx, rows) }

// ColoursOf is a side of a theme as it is drawn in, for a picture of it.
func ColoursOf(t *theme.Theme, dark bool) Colours { return sideOf(t, dark) }

// SetDark takes the dark side's colours or the light one's.
func (th *Theme) SetDark(dark bool) {
	th.C = th.sides[1]
	if dark {
		th.C = th.sides[0]
	}
	th.mat.Palette = material.Palette{Bg: th.C.Bg, Fg: th.C.Text, ContrastBg: th.C.Fill, ContrastFg: th.C.OnFill}
	th.mat.TextSize = 14
}

// Material is Gio's material theme in the kit's colours and faces, for what
// is drawn through Gio's own styles.
func (th *Theme) Material() *material.Theme { return th.mat }
