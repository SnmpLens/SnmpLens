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

	"SnmpLens/internal/accounts"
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
	// assistant opens the Assistant, where there is an agent to run.
	assistant    widget.Clickable
	assistantTip kit.Tip
	// docs opens the documentation.
	docs    widget.Clickable
	docsTip kit.Tip
	// release ends the isolation of targets.
	release    widget.Clickable
	releaseTip kit.Tip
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
	// Three groups, measured first and then placed: the brand and the
	// targets on the left, the settings on the right, and the status between
	// them, centred as the webview's .top-bar centres it.
	row := func(children ...layout.FlexChild) (op.CallOp, image.Point) {
		m := op.Record(gtx.Ops)
		dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		return m.Stop(), dims.Size
	}
	var lead []layout.FlexChild
	if compact {
		lead = append(lead,
			layout.Rigid(u.called("app.panel.show", u.th.IconButton(&u.hdr.drawer, "book-marked").Layout)),
			layout.Rigid(layout.Spacer{Width: 6}.Layout))
	}
	lead = append(lead,
		layout.Rigid(func(gtx C) D { return move(gtx, func(gtx C) D { return u.brand(gtx, compact) }) }),
		layout.Rigid(layout.Spacer{Width: 16}.Layout),
		layout.Rigid(func(gtx C) D { return u.targetsButton(gtx, f.head, compact) }),
		layout.Rigid(func(gtx C) D { return u.teamSign(gtx, compact) }),
	)
	trail := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			p := u.m.assist
			wait := len(p.offers())
			if !p.found && !p.open && !p.hasOffers() {
				return D{}
			}
			button, tip := u.th.IconButton(&u.hdr.assistant, "message-square").On(p.open).Layout, u.tr.T("native.assistant.open")
			if wait > 0 && !p.open {
				button = u.th.Button(&u.hdr.assistant, kit.Primary, strconv.Itoa(wait)).WithIcon("message-square").Smaller().Layout
				tip = u.tr.T("native.assistant.offersWait", "count", wait)
			}
			return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D {
				return u.th.Tip(&u.hdr.assistantTip, tip).Layout(gtx, button)
			})
		}),
		layout.Rigid(func(gtx C) D {
			return u.th.Tip(&u.hdr.docsTip, u.tr.T("native.docs.title")+" (F1)").Layout(gtx, u.th.IconButton(&u.hdr.docs, "circle-help").On(u.docs.open).Layout)
		}),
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
	}
	if u.deco != nil {
		trail = append(trail, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(u.windowButtons))
	}
	leftCall, leftSize := row(lead...)
	rightCall, rightSize := row(trail...)
	statusCall, statusSize := row(layout.Rigid(func(gtx C) D { return u.statusCluster(gtx, f.head, compact) }))

	edge := gtx.Dp(12)
	leftEnd := edge + leftSize.X
	rightAt := width - rightSize.X
	if u.deco == nil {
		rightAt -= edge
	}
	gap := gtx.Dp(16)
	statusAt := centredBetween(width, leftEnd+gap, rightAt-gap, statusSize.X)

	// What is left between the controls moves the window.
	for _, span := range [][2]int{{leftEnd, statusAt}, {statusAt + statusSize.X, rightAt}} {
		if span[1] <= span[0] {
			continue
		}
		st := op.Offset(image.Pt(span[0], 0)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(span[1]-span[0], height))
		move(g, func(gtx C) D { return D{Size: gtx.Constraints.Max} })
		st.Pop()
	}
	place := func(call op.CallOp, x int, size image.Point) {
		st := op.Offset(image.Pt(x, (height-size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
	}
	place(leftCall, edge, leftSize)
	place(statusCall, statusAt, statusSize)
	place(rightCall, rightAt, rightSize)
	return D{Size: image.Pt(width, height)}
}

// centredBetween is where a block w wide goes in a header width wide: centred
// on the window, unless that would put it over the controls on either side,
// from and to; then as near the centre as the room between them allows, and
// against from when there is no room at all.
func centredBetween(width, from, to, w int) int {
	x := (width - w) / 2
	x = min(x, to-w)
	return max(x, from)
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
	if u.isolated.on() {
		return u.isolatedButton(gtx, h, compact)
	}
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
			only(!u.team.now.Joined, layout.Rigid(sep)),
			// The devices simulated answer on this computer, where a server asks nothing.
			only(!u.team.now.Joined, layout.Rigid(func(gtx C) D {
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
			})),
			layout.Rigid(sep),
			layout.Rigid(u.versionSwitch()),
		)
	})
	call := m.Stop()
	kit.Fill(gtx, c.Bg, image.Rectangle{Max: dims.Size}, gtx.Dp(6))
	call.Add(gtx.Ops)
	return dims
}

// versionSwitch is the version the targets on the default identifiers are asked in,
// which on a server is everybody's.
func (u *ui) versionSwitch() layout.Widget {
	if u.may(accounts.Admin) {
		return u.called("app.status.snmpVersionTitle", u.versionChoice(&u.hdr.version, versions, u.off))
	}
	sw := u.th.Segmented(&u.hdr.version, versions...)
	return u.called("app.status.snmpVersionTitle", u.held(&u.hdr.version, accounts.Admin, sw.Layout, sw.Off(true).Layout))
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
	chipFg = c.OnTint(chipFg, chipBg)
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
