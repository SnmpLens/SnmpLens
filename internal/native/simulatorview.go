package native

import (
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// simulatorOverlay reads and draws the simulator's dialog.
func (u *ui) simulatorOverlay(gtx C) {
	u.updateSimulator(gtx)
	d := &u.sim
	if !d.open {
		return
	}
	title := u.tr.T("simulator.title")
	if e := d.editor; e != nil {
		u.th.Dialog(&d.dlg, title).WithIcon("server-cog").Wide(760).Layout(gtx, u.simEditorBody, u.simEditorActions)
		return
	}
	if p := d.page; p != nil {
		if p.form != nil {
			u.th.Dialog(&d.dlg, u.tr.T("native.simbreak.title")).WithIcon("zap").Wide(800).Layout(gtx, u.breakFormBody, u.breakFormActions)
			return
		}
		if p.shaping != nil {
			u.th.Dialog(&d.dlg, u.tr.T("native.simshape.title")).WithIcon("activity").Wide(1080).Layout(gtx, u.shapeFormBody, u.shapeFormActions)
			return
		}
		u.th.Dialog(&d.dlg, title).WithIcon("server-cog").Wide(1180).Layout(gtx, u.simPageBody, nil)
		return
	}
	if d.network != nil {
		u.th.Dialog(&d.dlg, u.tr.T("native.simnet.formTitle")).WithIcon("workflow").Wide(760).Layout(gtx, u.netFormBody, u.netFormActions)
		return
	}
	u.th.Dialog(&d.dlg, title).WithIcon("server-cog").Wide(760).Layout(gtx, u.simulatorBody, u.simulatorActions)
}

func (u *ui) simulatorBody(gtx C) D {
	d := &u.sim
	th, tr := u.th, u.tr
	c := th.C
	var parts []layout.Widget
	if d.asking {
		parts = append(parts, u.exportChoice)
	}
	parts = append(parts, th.Label(13, c.TextLight, tr.T("simulator.intro")).Wrapped(8).Layout)
	switch {
	case !d.read:
	case len(d.devices) == 0 && len(u.nets.jobs) == 0:
		parts = append(parts, func(gtx C) D {
			return layout.Inset{Top: 24, Bottom: 24}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Center.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "server-cog", 32, c.Muted) })
					}),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(th.Label(13, c.Muted, tr.T("simulator.empty")).Layout),
				)
			})
		})
	default:
		if len(d.devices) > pickMany {
			parts = append(parts, th.Field(&d.find, tr.T("native.simnet.find")).Layout)
		}
		nets, others := networksOf(d.devices)
		parts = append(parts, u.networkParts(nets)...)
		others = slices.DeleteFunc(others, func(dev app.SimulatedDevice) bool { return !u.simFound(&dev) })
		for _, g := range deviceGroups(others, d.models) {
			parts = append(parts, u.categoryTitle(categoryIcon(g.category), u.categoryName(g.category)))
			for _, dev := range g.devices {
				parts = append(parts, func(gtx C) D { return u.simDeviceRow(gtx, dev) })
			}
		}
		if len(d.devices) > 1 {
			parts = append(parts, func(gtx C) D { return layout.Inset{Top: 10}.Layout(gtx, u.cablingView) })
		}
	}
	parts = append(parts, func(gtx C) D { return layout.Inset{Top: 10}.Layout(gtx, u.serveView) })
	return material.List(th.Material(), &d.list).Layout(gtx, len(parts), func(gtx C, i int) D {
		return layout.Inset{Left: 20, Right: 20, Top: 8, Bottom: 8}.Layout(gtx, parts[i])
	})
}

func (u *ui) simulatorActions(gtx C) D {
	d := &u.sim
	th, tr := u.th, u.tr
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(th.Button(&d.importDevices, kit.Tertiary, tr.T("simulator.importDevices")).WithIcon("upload").Off(d.benchBusy).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Button(&d.exportAll, kit.Tertiary, tr.T("simulator.exportAll")).WithIcon("download").
			Off(d.benchBusy || len(d.devices) == 0).Layout),
		layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
		layout.Rigid(th.Button(&d.generate, kit.Secondary, tr.T("native.simnet.generate")).WithIcon("workflow").Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Button(&d.newDevice, kit.Primary, tr.T("simulator.new")).WithIcon("plus").Layout),
	)
}

// exportChoice is .export-choice: with the passwords or without them,
// asked every time.
func (u *ui) exportChoice(gtx C) D {
	d := &u.sim
	th, tr := u.th, u.tr
	c := th.C
	count := len(d.export)
	if count == 0 {
		count = len(d.devices)
	}
	return th.Card(gtx, 12, func(gtx C) D {
		return u.rows(gtx, 8,
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "download", 16, c.Text) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Label(14, c.Text, tr.T("simulator.export.title", "count", count)).Bold().Layout),
				)
			},
			u.iconNote("key-round", tr.T("simulator.export.hint")),
			func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
					layout.Rigid(func(gtx C) D {
						return kit.Flow(gtx, 8,
							th.Button(&d.exportCancel, kit.Secondary, tr.T("common.cancel")).Smaller().Layout,
							th.Button(&d.exportWith, kit.Secondary, tr.T("simulator.export.with")).WithIcon("triangle-alert").Smaller().Layout,
							th.Button(&d.exportWithout, kit.Primary, tr.T("simulator.export.without")).Smaller().Layout,
						)
					}),
				)
			},
		)
	})
}

// modelIcon is ModelIcon.svelte: the icon a custom model came with, or its
// category's on the category's tint.
func (u *ui) modelIcon(gtx C, category, model string, size unit.Dp) D {
	c := u.th.C
	px := gtx.Dp(size)
	r := image.Rectangle{Max: image.Pt(px, px)}
	radius := gtx.Dp(8)
	if img, ok := u.sim.icons[model]; ok {
		kit.Fill(gtx, c.Bg, r, radius)
		kit.Outline(gtx, c.Border, r, radius, gtx.Dp(1))
		cut := clip.UniformRRect(r, radius).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(r.Max)
		widget.Image{Src: img, Fit: widget.Contain, Position: layout.Center}.Layout(g)
		cut.Pop()
		return D{Size: r.Max}
	}
	fg := c.Accent
	switch category {
	case "network", "wireless":
		fg = c.OID
	case "security":
		fg = c.Name
	case "power":
		fg = c.Warn
	case "environment":
		fg = c.Good
	case "printing", "other":
		fg = c.Muted
	}
	kit.Fill(gtx, kit.Mix(fg, c.Card, 0.14), r, radius)
	g := gtx
	g.Constraints = layout.Exact(r.Max)
	layout.Center.Layout(g, func(gtx C) D { return icon.Layout(gtx, categoryIcon(category), unit.Dp(float32(size)*0.52), fg) })
	return D{Size: r.Max}
}

// simChip is .chip: a word on a wash.
func (u *ui) simChip(gtx C, s string, warn bool) D {
	c := u.th.C
	fg, bg := c.Muted, kit.Wash(blackOrWhite(c.Dark), 0.1)
	if warn {
		fg, bg = c.Warn, kit.Mix(c.Warn, c.Card, 0.14)
	}
	fg = c.OnTint(fg, bg)
	m := op.Record(gtx.Ops)
	d := layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, u.th.Label(11, fg, s).Medium().Layout)
	call := m.Stop()
	kit.Fill(gtx, bg, image.Rectangle{Max: d.Size}, gtx.Dp(4))
	call.Add(gtx.Ops)
	return d
}

// simDeviceRow is .device: its state, its icon and who it is, then what
// can be done with it on a line of its own.
func (u *ui) simDeviceRow(gtx C, dev app.SimulatedDevice) D {
	d := &u.sim
	r := d.row(dev.ID)
	th, tr := u.th, u.tr
	c := th.C
	model := u.modelOf(dev.Model)
	category := "other"
	if model != nil {
		category = model.Category
	}
	busy := d.busy[dev.ID]
	meta := []func(C) D{
		func(gtx C) D { return th.Label(12, c.Muted, u.modelName(model, dev.Model)+" ·").Layout(gtx) },
		th.Code(12, c.Text, dev.Address+":"+strconv.Itoa(dev.Port)).Layout,
	}
	second := []func(C) D{}
	for _, v := range dev.Versions {
		second = append(second, func(gtx C) D { return u.simChip(gtx, v, false) })
	}
	if len(dev.Users) > 0 {
		names := make([]string, len(dev.Users))
		for i, x := range dev.Users {
			names[i] = x.Name
		}
		// The first user alone, masked, as the webview's list reads then.
		if u.anon.on {
			names = []string{maskString(dev.Users[0].Name)}
		}
		second = append(second, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "key-round", 12, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 3}.Layout),
				layout.Rigid(th.Label(12, c.Muted, strings.Join(names, ", ")).Layout),
			)
		})
	}
	activity := tr.T("simulator.stopped")
	activityCol := c.Muted
	if dev.Running {
		activity, activityCol = tr.T("simulator.packets", "count", dev.Packets), c.Good
	}
	second = append(second, th.Label(12, activityCol, activity).Layout)
	if dev.Running && len(dev.Traps.Destinations) > 0 {
		sent, failed, _ := trapActivity(dev.Traps)
		text := tr.T("simulator.traps.activity", "sent", sent)
		second = append(second, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "radio", 12, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 3}.Layout),
				layout.Rigid(th.Label(12, c.Muted, text).Layout),
				layout.Rigid(func(gtx C) D {
					if failed == 0 {
						return D{}
					}
					return th.Label(12, c.Bad, " · "+tr.T("simulator.traps.activityFailed", "failed", failed)).Layout(gtx)
				}),
			)
		})
	}
	for _, f := range faultChips(dev.Faults) {
		text := tr.T(faultChipKeys[f.kind], f.args...)
		second = append(second, func(gtx C) D { return u.simChip(gtx, text, true) })
	}
	for _, b := range dev.Breakdowns {
		text := u.simNamed(model, b.Name, b.Spot)
		second = append(second, func(gtx C) D { return u.simChip(gtx, text, true) })
	}
	if dev.Adjusted > 0 {
		second = append(second, func(gtx C) D { return u.simChip(gtx, tr.T("native.simpage.adjusted", "count", dev.Adjusted), false) })
	}
	if dev.Pilot {
		second = append(second, func(gtx C) D { return u.simChip(gtx, tr.T("native.simpilot.title"), false) })
	}
	if dev.Quiet {
		second = append(second, func(gtx C) D { return u.simChip(gtx, tr.T("native.simnet.quietChip"), false) })
	}
	if dev.VPN != "" {
		second = append(second, func(gtx C) D { return u.simChip(gtx, "VPN", false) })
	}
	if dev.AutoStart {
		second = append(second, func(gtx C) D { return u.simChip(gtx, tr.T("simulator.autoStartChip"), false) })
	}

	left := []func(C) D{}
	if dev.Running {
		left = append(left, th.Button(&r.stop, kit.Secondary, tr.T("common.stop")).WithIcon("square").Smaller().Off(busy).Layout)
	} else {
		left = append(left, th.Button(&r.start, kit.Primary, tr.T("common.start")).WithIcon("play").Smaller().Off(busy).Layout)
	}
	if notes := notificationsOf(d.models, dev.Model); dev.Running && len(dev.Traps.Destinations) > 0 && len(notes) > 0 {
		opts := []string{tr.T("simulator.traps.send")}
		for _, n := range notes {
			opts = append(opts, n.Name)
		}
		left = append(left, th.Select(&r.send, opts...).Wide(170).Called(tr.T("simulator.traps.notification")).Off(busy).Layout)
	}
	left = append(left, th.Button(&r.target, kit.Tertiary, tr.T("simulator.addAsTarget")).WithIcon("target").Smaller().Layout)
	left = append(left, th.Button(&r.page, kit.Tertiary, tr.T("native.simpage.open")).WithIcon("sliders-horizontal").Smaller().Layout)
	right := []func(C) D{}
	if dev.Running {
		right = append(right, th.IconButton(&r.restart, "refresh-cw").Off(busy).Layout)
	}
	right = append(right,
		th.IconButton(&r.duplicate, "copy").Off(busy).Layout,
		th.IconButton(&r.export, "download").Layout,
		th.IconButton(&r.edit, "pencil").Layout,
	)
	if d.confirmDelete == dev.ID {
		right = append(right, th.Button(&r.del, kit.Danger, tr.T("simulator.confirmDelete")).Smaller().Layout)
	} else {
		right = append(right, th.IconButton(&r.del, "trash-2").Layout)
	}

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(12).Layout(gtx, func(gtx C) D {
		parts := []layout.Widget{
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						px := gtx.Dp(9)
						col := c.Muted
						if dev.Running {
							col = c.Good
							e := gtx.Dp(3)
							kit.Fill(gtx, kit.Mix(c.Good, c.Cell, 0.3), image.Rect(-e, -e, px+e, px+e), px/2+e)
						}
						kit.Fill(gtx, col, image.Rectangle{Max: image.Pt(px, px)}, px/2)
						return D{Size: image.Pt(px, px)}
					}),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(func(gtx C) D { return u.modelIcon(gtx, category, dev.Model, 30) }),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Flexed(1, func(gtx C) D {
						return u.rows(gtx, 3,
							th.Label(14, c.Text, dev.Name).Bold().Layout,
							func(gtx C) D { return kit.Flow(gtx, 6, meta...) },
							func(gtx C) D { return kit.Flow(gtx, 6, second...) },
						)
					}),
				)
			},
			func(gtx C) D {
				return layout.Inset{Left: 63}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 6, left...) }),
						layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
						layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 4, right...) }),
					)
				})
			},
		}
		return u.rows(gtx, 8, parts...)
	})
	call := m.Stop()
	rr := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Cell, rr, gtx.Dp(6))
	kit.Outline(gtx, c.Border, rr, gtx.Dp(6), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}
