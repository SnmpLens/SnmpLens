package native

import (
	"image"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// withPane is a table with the details of the row pressed at its right, of a width a person
// sets, or under it where there is no room.
func (u *ui) withPane(gtx C, side *edged, table, pane func(C) D) D {
	size := gtx.Constraints.Max
	if size.X < gtx.Dp(vpnRows+minVPNPane) {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(0.5, table),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(0.5, pane))
	}
	room := size.X - gtx.Dp(vpnRows)
	side.update(gtx, vpnPane, minVPNPane, maxVPNPane, gtx.Metric.PxToDp(room), true)
	right := side.widthIn(gtx, vpnPane, room)
	gap := gtx.Dp(12)
	d := layout.Flex{}.Layout(gtx,
		layout.Flexed(1, table),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(right-gap, size.Y))
			return pane(gtx)
		}))
	side.between(gtx, u.th, size.X-right+gap/2, size.Y, right)
	return d
}

// paneCard is what such a pane shows: its title with the button that closes it, then its
// parts, which scroll.
func (u *ui) paneCard(gtx C, title string, close *widget.Clickable, list *widget.List, parts []layout.Widget) D {
	th := u.th
	list.Axis = layout.Vertical
	return th.Card(gtx, 0, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 10, Left: 14, Right: 8, Bottom: 6}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(13, th.C.TextLight, title).Layout),
						layout.Rigid(th.IconButton(close, "x").Layout))
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				return material.List(th.Material(), list).Layout(gtx, len(parts), func(gtx C, i int) D {
					return layout.Inset{Left: 14, Right: 14, Bottom: 8}.Layout(gtx, parts[i])
				})
			}))
	})
}
