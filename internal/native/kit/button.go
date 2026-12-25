package kit

import (
	"image"
	"image/color"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
)

// ButtonKind is shared.css's .btn and its variants.
type ButtonKind int

const (
	// Primary is .btn: the accent fill, for the action a screen is for.
	Primary ButtonKind = iota
	// Secondary is .btn.secondary: a neutral fill.
	Secondary
	// Tertiary is .btn.tertiary: a border and no fill.
	Tertiary
	// Danger is .btn.danger: a destructive action.
	Danger
	// Ghost has neither fill nor border until pointed at: an icon in a bar.
	Ghost
)

// ButtonStyle is a button: a label, an icon, or both.
type ButtonStyle struct {
	th       *Theme
	click    *widget.Clickable
	Kind     ButtonKind
	Label    string
	Icon     string
	Small    bool
	Disabled bool
	// Active draws a toggle's on state, as .active does.
	Active bool
	// InBar is as high as what stands in a bar of one line, and Halved the first
	// half of a button whose other half is a Select.
	InBar, Halved bool
}

// Button is a button of the kind given.
func (th *Theme) Button(click *widget.Clickable, kind ButtonKind, label string) ButtonStyle {
	return ButtonStyle{th: th, click: click, Kind: kind, Label: label}
}

// IconButton is a square ghost button holding an icon.
func (th *Theme) IconButton(click *widget.Clickable, name string) ButtonStyle {
	return ButtonStyle{th: th, click: click, Kind: Ghost, Icon: name}
}

func (b ButtonStyle) WithIcon(name string) ButtonStyle { b.Icon = name; return b }
func (b ButtonStyle) Smaller() ButtonStyle             { b.Small = true; return b }
func (b ButtonStyle) Off(disabled bool) ButtonStyle    { b.Disabled = disabled; return b }
func (b ButtonStyle) On(active bool) ButtonStyle       { b.Active = active; return b }
func (b ButtonStyle) Tall() ButtonStyle                { b.InBar = true; return b }
func (b ButtonStyle) Half() ButtonStyle                { b.Halved = true; return b }

// colours are the fill, the border and the text, as the pointer finds it.
func (b ButtonStyle) colours() (bg, border, fg color.NRGBA) {
	c := b.th.C
	hover := b.click.Hovered() && !b.Disabled
	switch b.Kind {
	case Primary:
		bg, fg = c.Fill, c.OnFill
		if hover {
			bg = c.FillHover
		}
	case Secondary:
		bg, fg = c.Control, c.Text
		if hover {
			bg = c.ControlHover
		}
	case Tertiary:
		border, fg = c.Border, c.Text
		if hover {
			bg, border = c.Cell, c.BorderHover
		}
	case Danger:
		bg, fg = c.BadFill, c.OnFill
		if hover {
			bg = c.BadFillHover
		}
	case Ghost:
		fg = c.Muted
		if hover {
			bg, fg = c.Hover(), c.Text
		}
	}
	if b.Active {
		bg, border, fg = c.Fill, color.NRGBA{}, c.OnFill
	}
	return bg, border, fg
}

// Layout draws the button. A disabled one is drawn and nothing more: it
// takes no pointer and no focus, so no click can be read off it, whoever
// asks.
func (b ButtonStyle) Layout(gtx C) D {
	if b.Disabled {
		return b.draw(gtx.Disabled())
	}
	return b.click.Layout(gtx, b.draw)
}

func (b ButtonStyle) draw(gtx C) D {
	bg, border, fg := b.colours()
	if b.Disabled {
		// .btn:disabled: the neutral fill, the whole button at 0.7.
		bg = b.th.C.Control
		fade := func(c color.NRGBA) color.NRGBA { c.A = uint8(float32(c.A)*0.7 + 0.5); return c }
		bg, border, fg = fade(bg), fade(border), fade(fg)
	}
	padX, padY, size, iconSize := unit.Dp(14), unit.Dp(8), unit.Sp(b.th.TextSize), unit.Dp(15)
	if b.Small {
		padX, padY, size, iconSize = 10, 4, 12, 13
	}
	if b.Label == "" {
		padX = padY
	}
	m := op.Record(gtx.Ops)
	gtx.Constraints.Min = image.Point{}
	dims := layout.Inset{Left: padX, Right: padX, Top: padY, Bottom: padY}.Layout(gtx, func(gtx C) D {
		var children []layout.FlexChild
		if b.Icon != "" {
			children = append(children, layout.Rigid(func(gtx C) D { return icon.Layout(gtx, b.Icon, iconSize, fg) }))
		}
		if b.Icon != "" && b.Label != "" {
			children = append(children, layout.Rigid(layout.Spacer{Width: 6}.Layout))
		}
		if b.Label != "" {
			children = append(children, layout.Rigid(b.th.Label(size, fg, b.Label).Medium().Layout))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	})
	call := m.Stop()
	inner := dims.Size
	if high := gtx.Dp(BarHeight); b.InBar && inner.Y < high {
		if dims.Size.Y = high; b.Label == "" {
			dims.Size.X = max(inner.X, high)
		}
	}
	r := image.Rectangle{Max: dims.Size}
	radius := gtx.Dp(4)
	switch {
	case bg.A > 0 && b.Halved:
		fillHalf(gtx, bg, r, radius, true)
	case bg.A > 0:
		Fill(gtx, bg, r, radius)
	}
	if border.A > 0 {
		Outline(gtx, border, r, radius, gtx.Dp(1))
	}
	middle(gtx, call, inner, dims.Size)
	if gtx.Focused(b.click) {
		FocusRing(gtx, b.th, dims.Size, radius)
	}
	if !b.Disabled {
		pointer.CursorPointer.Add(gtx.Ops)
	}
	return dims
}
