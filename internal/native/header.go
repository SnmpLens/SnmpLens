package native

import (
	"image"
	"image/color"
	"strconv"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The header is App.svelte's top bar, in the same order: the targets, the
// trap listener, the simulator, the SNMP version, the settings. GNOME gives
// Gio no decorations, so it is the title bar too: what is not a control moves
// the window, and the window's buttons end it.

// versions are the switcher's, in its order.
var versions = []string{"v1", "v2c", "v3"}

type header struct {
	targets, simulator, settings, drawer widget.Clickable
	version                              kit.Choice
	// report opens the issue form for the new window, while there is a
	// classic one to go back to.
	report    widget.Clickable
	reportTip kit.Tip
}

const headerHeight = 48 // dp

func (u *ui) header(gtx C, f frame, class widthClass) D {
	height := gtx.Dp(headerHeight)
	width := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, u.th.C.Cell, clip.Rect{Max: image.Pt(width, height)}.Op())
	paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect{Min: image.Pt(0, height-gtx.Dp(1)), Max: image.Pt(width, height)}.Op())
	// The controls keep their own height, centred: only the area that moves
	// the window takes the whole of it.
	gtx.Constraints = layout.Constraints{Max: image.Pt(width, height)}
	compact := class == narrow

	move := func(gtx C, w layout.Widget) D {
		if u.deco == nil {
			return w(gtx)
		}
		return u.deco.LayoutMove(gtx, w)
	}
	children := []layout.FlexChild{layout.Rigid(layout.Spacer{Width: 12}.Layout)}
	if compact {
		children = append(children,
			layout.Rigid(u.th.IconButton(&u.hdr.drawer, "book-marked").Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout))
	}
	children = append(children,
		layout.Rigid(func(gtx C) D { return move(gtx, func(gtx C) D { return u.brand(gtx, compact) }) }),
		layout.Rigid(layout.Spacer{Width: 16}.Layout),
		layout.Rigid(func(gtx C) D { return u.targetsButton(gtx, f.head, compact) }),
		// What is left between the controls moves the window.
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return move(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Max} })
		}),
		layout.Rigid(func(gtx C) D { return u.statusCluster(gtx, f.head, compact) }),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			return u.th.Tip(&u.hdr.reportTip, u.tr.T("native.report")).Layout(gtx, u.th.IconButton(&u.hdr.report, "message-square-warning").Layout)
		}),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			label := u.tr.T("app.settings")
			if compact {
				label = ""
			}
			return u.th.Button(&u.hdr.settings, kit.Primary, label).WithIcon("settings").Layout(gtx)
		}),
	)
	if u.deco != nil {
		children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(u.windowButtons))
	} else {
		children = append(children, layout.Rigid(layout.Spacer{Width: 12}.Layout))
	}
	layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	return D{Size: image.Pt(width, height)}
}

// brand is the mark and the name, which the webview's window title says.
func (u *ui) brand(gtx C, compact bool) D {
	return layout.Center.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.th.Mark(gtx, u.th.C.Accent, 10) }),
			layout.Rigid(func(gtx C) D {
				if compact {
					return D{}
				}
				return layout.Inset{Left: 8}.Layout(gtx, u.th.Label(14, u.th.C.Text, "SnmpLens").Bold().Layout)
			}),
		)
	})
}

// targetsButton is .targets-btn: the accent washed in, its border, and the
// count of targets on a badge.
func (u *ui) targetsButton(gtx C, h head, compact bool) D {
	c := u.th.C
	click := &u.hdr.targets
	return click.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			row := []layout.FlexChild{
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "target", 15, c.Text) }),
			}
			if !compact {
				row = append(row, layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 8}.Layout(gtx, u.th.Label(13, c.Text, u.tr.T("common.target")).Medium().Layout)
				}))
			}
			count := "…"
			if h.targets >= 0 {
				count = strconv.Itoa(h.targets)
			}
			row = append(row, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 8}.Layout(gtx, u.th.Badge(count).Layout)
			}))
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
		})
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		bg, border := kit.Wash(c.Accent, 0.15), kit.Wash(c.Accent, 0.4)
		if click.Hovered() {
			bg, border = kit.Wash(c.Accent, 0.3), c.Accent
		}
		kit.Fill(gtx, bg, r, gtx.Dp(6))
		kit.Outline(gtx, border, r, gtx.Dp(6), gtx.Dp(1))
		call.Add(gtx.Ops)
		if gtx.Focused(click) {
			kit.FocusRing(gtx, u.th, dims.Size, gtx.Dp(6))
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// statusCluster is .status-bar: the trap listener, the simulator and the
// version switcher on the page's background.
func (u *ui) statusCluster(gtx C, h head, compact bool) D {
	c := u.th.C
	sep := func(gtx C) D {
		return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
			size := image.Pt(gtx.Dp(1), gtx.Dp(20))
			paint.FillShape(gtx.Ops, c.Border, clip.Rect{Max: size}.Op())
			return D{Size: size}
		})
	}
	trapWord := u.tr.T("app.status.trapOff")
	if h.listening {
		trapWord = strconv.Itoa(h.trapPort)
	}
	m := op.Record(gtx.Ops)
	pad := unit.Dp(12)
	if compact {
		pad = 8
	}
	dims := layout.Inset{Left: pad, Right: pad, Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return u.statusItem(gtx, "radio", u.tr.T("app.status.trap"), trapWord, h.listening, compact)
			}),
			layout.Rigid(sep),
			layout.Rigid(func(gtx C) D {
				click := &u.hdr.simulator
				return click.Layout(gtx, func(gtx C) D {
					m := op.Record(gtx.Ops)
					dims := layout.Inset{Left: 5, Right: 5, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
						running := h.simulated.running
						return u.statusItem(gtx, "server-cog", u.tr.T("app.status.simulator"), strconv.Itoa(running), running > 0, compact)
					})
					call := m.Stop()
					if click.Hovered() {
						kit.Fill(gtx, c.Hover(), image.Rectangle{Max: dims.Size}, gtx.Dp(4))
					}
					call.Add(gtx.Ops)
					if gtx.Focused(click) {
						kit.FocusRing(gtx, u.th, dims.Size, gtx.Dp(4))
					}
					pointer.CursorPointer.Add(gtx.Ops)
					return dims
				})
			}),
			layout.Rigid(sep),
			layout.Rigid(u.th.Segmented(&u.hdr.version, versions...).Layout),
		)
	})
	call := m.Stop()
	kit.Fill(gtx, c.Bg, image.Rectangle{Max: dims.Size}, gtx.Dp(6))
	call.Add(gtx.Ops)
	return dims
}

// statusItem is .status-item: an icon, a label, and what it says on a chip,
// in the success colour while it is on.
func (u *ui) statusItem(gtx C, glyph, label, word string, on, compact bool) D {
	c := u.th.C
	fg := c.Muted
	chipBg, chipFg := kit.Wash(blackOrWhite(c.Dark), 0.1), c.Muted
	if on {
		fg = c.Good
		chipBg, chipFg = kit.Wash(c.Good, 0.2), c.Good
	}
	row := []layout.FlexChild{
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 14, fg) }),
	}
	if !compact {
		row = append(row, layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 5}.Layout(gtx, u.th.Label(12, c.Muted, label).Layout)
		}))
	}
	row = append(row, layout.Rigid(func(gtx C) D {
		return layout.Inset{Left: 5}.Layout(gtx, func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Left: 6, Right: 6, Top: 2, Bottom: 2}.Layout(gtx, u.th.Label(11, chipFg, word).Bold().Layout)
			call := m.Stop()
			kit.Fill(gtx, chipBg, image.Rectangle{Max: dims.Size}, gtx.Dp(4))
			call.Add(gtx.Ops)
			return dims
		})
	}))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
}

// blackOrWhite is --hover-overlay-medium's colour: white over the dark theme,
// black over the light.
func blackOrWhite(dark bool) color.NRGBA {
	if dark {
		return kit.RGB(0xffffff)
	}
	return kit.RGB(0)
}
