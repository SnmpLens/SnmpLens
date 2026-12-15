package native

import (
	"image"
	"slices"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/storage"
)

// channelsDialog is ChannelsModal: which series of a session are plotted,
// which statistics its tiles show, and over what.
type channelsDialog struct {
	id             string
	dlg            kit.Dialog
	toggles, only  map[string]*widget.Clickable
	stats          map[string]*widget.Clickable
	scope          kit.Choice
	showAll, close widget.Clickable
	list           widget.List
}

func newChannelsDialog(id string, c *sessionCard) *channelsDialog {
	d := &channelsDialog{id: id, toggles: map[string]*widget.Clickable{}, only: map[string]*widget.Clickable{},
		stats: map[string]*widget.Clickable{}}
	d.list.Axis = layout.Vertical
	if c.scopeAll {
		d.scope.Selected = 1
	}
	return d
}

// channelsUpdate reads the dialog: a series switched, kept alone or every one
// shown; a statistic added at the end or taken out, since the first is the
// tile's big figure; the scope.
func (u *ui) channelsUpdate(gtx C, f frame) {
	p := &u.monitor
	d := p.channels
	if d == nil {
		return
	}
	c := p.cards[d.id]
	s, ok := sessionOf(f, d.id)
	if c == nil || !ok || d.dlg.Dismissed(gtx) || d.close.Clicked(gtx) {
		p.channels = nil
		return
	}
	plan := seriesPlan(s, f.all[s.ID], sessionOIDs(s), c.layout.Selected == 1)
	for _, it := range plan {
		k := it.key()
		if clickOf(d.toggles, k).Clicked(gtx) {
			c.hidden[k] = !c.hidden[k]
		}
		if clickOf(d.only, k).Clicked(gtx) {
			c.hidden = map[string]bool{}
			for _, other := range plan {
				if other.key() != k {
					c.hidden[other.key()] = true
				}
			}
		}
	}
	if d.showAll.Clicked(gtx) {
		c.hidden = map[string]bool{}
	}
	for _, k := range statKeys {
		if clickOf(d.stats, k).Clicked(gtx) {
			if i := slices.Index(c.statSel, k); i >= 0 {
				c.statSel = slices.Delete(c.statSel, i, i+1)
			} else {
				c.statSel = append(c.statSel, k)
			}
		}
	}
	if d.scope.Update(gtx) {
		c.scopeAll = d.scope.Selected == 1
	}
}

// sessionOf is the session id among those the frame holds.
func sessionOf(f frame, id string) (storage.Session, bool) {
	for _, s := range f.monitor {
		if s.ID == id {
			return s, true
		}
	}
	return storage.Session{}, false
}

// channelsView draws the dialog over the page.
func (u *ui) channelsView(gtx C, f frame) {
	p := &u.monitor
	d := p.channels
	if d == nil {
		return
	}
	c := p.cards[d.id]
	s, ok := sessionOf(f, d.id)
	if c == nil || !ok {
		return
	}
	th, tr := u.th, u.tr
	col := th.C
	dark := u.m.dark()
	oids := sessionOIDs(s)
	plan := seriesPlan(s, f.all[s.ID], oids, c.layout.Selected == 1)
	labels := targetLabels(p.book)
	shown := 0
	for _, it := range plan {
		if !c.hidden[it.key()] {
			shown++
		}
	}
	th.Dialog(&d.dlg, tr.T("monitor.channelsTitle")).WithIcon("activity").Wide(560).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(12, col.Muted, tr.T("monitor.channelsHint", "visible", shown, "total", len(plan))).Layout),
					layout.Rigid(layout.Spacer{Height: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(300))
						return material.List(th.Material(), &d.list).Layout(gtx, len(plan), func(gtx C, i int) D {
							it := plan[i]
							on := !c.hidden[it.key()]
							swatch := seriesColour(it.slot, dark)
							textCol := col.Text
							if !on {
								textCol = col.Muted
							}
							return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D { return u.checkBox(gtx, clickOf(d.toggles, it.key()), on) }),
									layout.Rigid(layout.Spacer{Width: 8}.Layout),
									layout.Rigid(func(gtx C) D {
										sz := gtx.Dp(12)
										rr := clip.UniformRRect(image.Rect(0, 0, sz, sz), gtx.Dp(2))
										if on {
											paint.FillShape(gtx.Ops, swatch, rr.Op(gtx.Ops))
										}
										paint.FillShape(gtx.Ops, swatch, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
										return D{Size: image.Pt(sz, sz)}
									}),
									layout.Rigid(layout.Spacer{Width: 8}.Layout),
									layout.Flexed(1, func(gtx C) D {
										parts := []func(C) D{th.Label(13, textCol, u.anon.shownTarget(labels, it.target)).Layout}
										if len(oids) > 1 {
											parts = append(parts, th.Code(11, col.OID, u.oidShownFor(it.oid).name).Layout)
										}
										if it.capped {
											parts = append(parts, th.Label(11, col.Warn, tr.T("monitor.channelCapped")).Layout)
										}
										d := kit.Flow(gtx, 8, parts...)
										d.Size.X = gtx.Constraints.Max.X
										return d
									}),
									layout.Rigid(th.Button(clickOf(d.only, it.key()), kit.Tertiary, tr.T("monitor.channelOnly")).Smaller().Layout),
								)
							})
						})
					}),
					layout.Rigid(layout.Spacer{Height: 14}.Layout),
					layout.Rigid(th.Label(13, col.Text, tr.T("monitor.statsTitle")).Bold().Layout),
					layout.Rigid(layout.Spacer{Height: 4}.Layout),
					layout.Rigid(th.Label(12, col.Muted, tr.T("monitor.statsHint")).Layout),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(func(gtx C) D {
						var chips []func(C) D
						for _, k := range statKeys {
							k := k
							on := slices.Contains(c.statSel, k)
							chips = append(chips, func(gtx C) D {
								b := th.Button(clickOf(d.stats, k), kit.Secondary, tr.T(statKeyOf[k])).Smaller().On(on)
								if on {
									b = b.WithIcon("check")
								}
								return b.Layout(gtx)
							})
						}
						return kit.Flow(gtx, 6, chips...)
					}),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(th.Label(12, col.TextLight, tr.T("monitor.statsScope")).Layout),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(th.Segmented(&d.scope, tr.T("monitor.scopeWindow"), tr.T("monitor.scopeAllData")).Layout),
						)
					}),
				)
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&d.showAll, kit.Tertiary, tr.T("monitor.channelAll")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&d.close, kit.Secondary, tr.T("common.close")).Layout),
			)
		})
}

// checkBox is .chk: a box ticked when on.
func (u *ui) checkBox(gtx C, click *widget.Clickable, on bool) D {
	c := u.th.C
	return click.Layout(gtx, func(gtx C) D {
		sz := gtx.Dp(18)
		rr := clip.UniformRRect(image.Rect(0, 0, sz, sz), gtx.Dp(4))
		if on {
			paint.FillShape(gtx.Ops, c.Fill, rr.Op(gtx.Ops))
			off := (sz - gtx.Dp(13)) / 2
			stack := op.Offset(image.Pt(off, off)).Push(gtx.Ops)
			icon.Layout(gtx, "check", 13, c.OnFill)
			stack.Pop()
		} else {
			paint.FillShape(gtx.Ops, c.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1)) * 1.5}.Op())
		}
		return D{Size: image.Pt(sz, sz)}
	})
}
