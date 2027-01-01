package native

import (
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

// trapsPage is TrapPanel.svelte: the listener's buttons, who it hears, the
// sender, the filters, and the notifications that arrived.
func (u *ui) trapsPage(gtx C, f frame) D {
	u.trapsUpdate(gtx, f)
	p := &u.traps
	shown := p.filtered(gtx.Now)
	parts := []layout.Widget{
		func(gtx C) D { return u.trapsHead(gtx, f) },
		u.receptionStrip,
	}
	if p.sendOpen {
		parts = append(parts, u.senderCard)
	}
	parts = append(parts, func(gtx C) D { return u.trapFilters(gtx, len(shown)) })
	// The rows are the page's own, so that a thousand of them scroll with it
	// and only those on screen are laid out.
	head := len(parts)
	if len(shown) == 0 {
		parts = append(parts, func(gtx C) D { return u.noTraps(gtx, f) })
	} else {
		parts = append(parts, u.trapHeader)
	}
	p.rows.Axis = layout.Vertical
	n := len(parts) + len(shown)
	if len(shown) == 0 {
		n = len(parts)
	}
	return layout.Inset{Top: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx C) D {
		return u.th.Rows(gtx, &p.rows, n, func(i int) event.Tag {
			if i < len(parts) {
				return nil
			}
			return &shown[i-len(parts)].row
		}, func(gtx C, i int) D {
			switch {
			case i < head:
				return layout.Inset{Bottom: 12}.Layout(gtx, parts[i])
			case i < len(parts):
				return parts[i](gtx)
			}
			return u.trapRow(gtx, shown[i-len(parts)])
		})
	})
}

// trapsHead is the tab's .form-group: where it listens, and its buttons.
func (u *ui) trapsHead(gtx C, f frame) D {
	p := &u.traps
	th, tr := u.th, u.tr
	return th.Card(gtx, 16, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(th.Label(13, th.C.TextLight, tr.T("traps.listeningInfo", "port", f.head.trapPort)).Wrapped(3).Layout),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(func(gtx C) D {
				buttons := []func(C) D{
					func(gtx C) D {
						label, glyph := tr.T("traps.startListening"), "play"
						if f.head.listening {
							label, glyph = tr.T("traps.stopListening"), "square"
						}
						if p.busy {
							glyph = "loader-circle"
						}
						return u.forRole(&p.toggle, accounts.Admin, th.Button(&p.toggle, kit.Primary, label).WithIcon(glyph).Off(p.busy))(gtx)
					},
					func(gtx C) D {
						label := tr.T("traps.sendTrap")
						if p.sendOpen {
							label = tr.T("traps.hideSender")
						}
						return th.Button(&p.sendToggle, kit.Secondary, label).On(p.sendOpen).Layout(gtx)
					},
				}
				if len(p.list) > 0 {
					buttons = append(buttons, func(gtx C) D {
						label := tr.T("traps.clearAll")
						if !p.clearAsked.IsZero() && gtx.Now.Sub(p.clearAsked) < clearConfirmFor {
							label = tr.T("traps.confirmClear")
						}
						return th.Button(&p.clear, kit.Danger, label).WithIcon("trash-2").Layout(gtx)
					})
				}
				return kit.Flow(gtx, 8, buttons...)
			}),
		)
	})
}

// receptionStrip is .reception: who the listener hears. A device whose v3
// traps never arrive otherwise looks exactly like one that sends nothing.
func (u *ui) receptionStrip(gtx C) D {
	p := &u.traps
	th, tr := u.th, u.tr
	c := th.C
	if p.userTips == nil {
		p.userTips = map[string]*kit.Tip{}
	}
	group := func(label string, items ...func(C) D) func(C) D {
		return func(gtx C) D {
			all := append([]func(C) D{th.Label(11, c.Muted, label).Bold().Layout}, items...)
			return kit.Flow(gtx, 6, all...)
		}
	}
	var accepted, excluded []receptionUser
	for _, r := range p.users {
		if r.accepted {
			accepted = append(accepted, r)
		} else {
			excluded = append(excluded, r)
		}
	}
	var v3 []func(C) D
	for _, r := range accepted {
		tip := p.userTips[r.ref]
		if tip == nil {
			tip = new(kit.Tip)
			p.userTips[r.ref] = tip
		}
		v3 = append(v3, func(gtx C) D { return u.userChip(gtx, r, tip) })
	}
	if len(accepted) == 0 {
		v3 = append(v3, th.Label(12, c.Muted, tr.T("traps.reception.v3None")).Layout)
	}
	if len(excluded) > 0 {
		names := ""
		for i, r := range excluded {
			if i > 0 {
				names += ", "
			}
			if r.ref == "default" {
				names += tr.T("traps.reception.defaultUser")
			} else {
				names += r.name
			}
		}
		v3 = append(v3, func(gtx C) D {
			return th.Tip(&p.excludedTip, tr.T("traps.reception.excludedTitle", "names", names)).Layout(gtx,
				th.Label(12, c.Muted, tr.T("traps.reception.excluded", "count", len(excluded))).Layout)
		})
	}
	items := []func(C) D{
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "radio", 13, c.TextLight) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Label(12, c.TextLight, tr.T("traps.reception.title")).Bold().Layout),
			)
		},
	}
	// What is refused whoever sends it, then who is heard.
	if refused := refusedAs(u.refuses); refused != "" {
		items = append(items, func(gtx C) D {
			return th.Tip(&p.offTip, tr.T("native.versions.notHeardTip")).Layout(gtx,
				group(refused, th.Label(12, c.Warn, tr.T("native.versions.notHeard")).Layout))
		})
	}
	if !u.refuses.Has("v3") {
		items = append(items, group("SNMPv3", v3...))
	}
	if heard := refusedAs((snmp.VersionsOf([]string{"v1", "v2c"})) &^ u.refuses); heard != "" {
		items = append(items, func(gtx C) D {
			return th.Tip(&p.anyTip, tr.T("traps.reception.anyCommunityTitle")).Layout(gtx,
				group(heard, th.Label(12, c.Muted, tr.T("traps.reception.anyCommunity")).Layout))
		})
	}
	if p.engineID != "" {
		items = append(items, func(gtx C) D {
			return th.Tip(&p.engineTip, tr.T("traps.reception.engineIdTitle")).Layout(gtx,
				group(tr.T("traps.reception.engineId"), th.Code(unit.Sp(12), c.OID, u.anon.shownSecret(p.engineID)).Layout))
		})
	}
	if u.may(accounts.Admin) {
		items = append(items, th.Button(&p.manage, kit.Ghost, tr.T("traps.reception.manage")).WithIcon("key-round").Smaller().Layout)
	}
	return th.Card(gtx, 12, func(gtx C) D {
		dims := kit.Flow(gtx, 18, items...)
		dims.Size.X = gtx.Constraints.Max.X
		return dims
	})
}

// userChip is .rx-chip: a user the listener accepts, marked when it refused
// it, with its level and the refusal on hover.
func (u *ui) userChip(gtx C, r receptionUser, tip *kit.Tip) D {
	th, tr := u.th, u.tr
	c := th.C
	var refusal string
	for _, x := range u.traps.refused {
		if x.User == r.user {
			refusal = x.Reason
		}
	}
	name := r.name
	if r.ref == "default" {
		name = tr.T("traps.reception.defaultUser")
	}
	title := tr.T("traps.reception.userTitle", "user", u.anon.shownSecret(r.user), "level", r.level)
	fg, edge := c.Text, c.Border
	if refusal != "" {
		title += "\n" + tr.T("traps.reception.refused", "reason", refusal)
		fg, edge = c.Warn, kit.Mix(c.Warn, c.Card, 0.5)
	}
	return th.Tip(tip, title).Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if refusal == "" {
						return D{}
					}
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 11, c.Warn) })
				}),
				layout.Rigid(th.Label(12, fg, name).Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Code(unit.Sp(11), c.Muted, u.anon.shownSecret(r.user)).Layout),
			)
		})
		call := m.Stop()
		rect := image.Rectangle{Max: dims.Size}
		kit.Fill(gtx, c.Bg, rect, gtx.Dp(10))
		kit.Outline(gtx, edge, rect, gtx.Dp(10), gtx.Dp(1))
		call.Add(gtx.Ops)
		return dims
	})
}

// senderCard is .send-trap-section.
func (u *ui) senderCard(gtx C) D {
	s := &u.traps.send
	th, tr := u.th, u.tr
	versions := []string{"v1", "v2c"}
	inform := sendKinds[s.kind.Selected] == "inform"
	rows := []layout.Widget{
		th.Label(14, th.C.Text, tr.T("traps.sendTrap")).Bold().Layout,
		func(gtx C) D {
			return u.formGrid(gtx,
				u.labelledField(tr.T("traps.targetLabel"), th.Field(&s.target, "192.168.1.1").Code().Layout),
				u.labelledField(tr.T("traps.portLabel"), th.Field(&s.port, "").Wide(100).Layout))
		},
		func(gtx C) D {
			return u.formGrid(gtx,
				u.labelledField(tr.T("traps.versionLabel"), u.versionList(&s.version, versions).Off(inform).Layout),
				u.labelledField(tr.T("traps.kindLabel"), th.Select(&s.kind, tr.T("traps.kindTrap"), tr.T("traps.kindInform")).Layout),
				u.labelledField(tr.T("traps.communityLabel"), th.Field(&s.community, u.anon.shownSecret(s.defaultCommunity)).Code().Layout))
		},
		u.labelledField(tr.T("traps.trapOidLabel"), th.Field(&s.oid, "1.3.6.1.4.1.99999.1").Code().Layout),
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, th.C.TextLight, tr.T("traps.varbinds", "count", len(s.vars))).Medium().Layout),
				layout.Rigid(th.Button(&s.add, kit.Secondary, tr.T("traps.addVarbind")).Smaller().Layout),
			)
		},
	}
	for _, v := range s.vars {
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(2, th.Field(&v.oid, tr.T("common.oid")).Code().Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Select(&v.typ, sendTypes...).Wide(140).Called(tr.T("common.type")).Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Flexed(2, th.Field(&v.value, tr.T("common.value")).Code().Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(u.called("common.remove", th.IconButton(&v.remove, "x").Layout)),
			)
		})
	}
	rows = append(rows, func(gtx C) D {
		b := th.Button(&s.send, kit.Primary, tr.T("traps.send"))
		if s.sending {
			b = th.Button(&s.send, kit.Primary, tr.T("traps.sending")).WithIcon("loader-circle").Off(true)
		}
		return b.Layout(gtx)
	})
	return th.Card(gtx, 16, func(gtx C) D { return u.rows(gtx, 10, rows...) })
}

// labelledField is a field of a form grid, its label over it.
func (u *ui) labelledField(label string, w layout.Widget) layout.Widget {
	return func(gtx C) D { return u.labelled(gtx, label, w) }
}

// trapFilters is .filter-bar: the search, the version, the type and the time
// range, and how many of the notifications they leave.
func (u *ui) trapFilters(gtx C, shown int) D {
	p := &u.traps
	th, tr := u.th, u.tr
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, th.Field(&p.search, tr.T("traps.filterPlaceholder")).WithIcon("search").Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Select(&p.version, tr.T("traps.allVersions"), "v1", "v2c", "v3").Wide(150).Called(tr.T("common.version")).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Select(&p.pdu, tr.T("traps.allTypes"), "Trap", "Inform").Wide(130).Called(tr.T("common.type")).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Select(&p.span, tr.T("traps.allTime"), tr.T("traps.last5min"), tr.T("traps.last15min"),
			tr.T("traps.last30min"), tr.T("traps.lastHour")).Wide(140).Called(tr.T("native.dash.period")).Layout),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(th.Label(12, th.C.Muted, tr.T("traps.count", "filtered", shown, "total", len(p.list))).Layout),
		layout.Rigid(func(gtx C) D {
			if shown == 0 {
				return D{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
				return kit.Flow(gtx, 6,
					th.Button(&p.exportCSV, kit.Tertiary, tr.T("traps.exportCsv")).Smaller().Layout,
					th.Button(&p.exportJSON, kit.Tertiary, tr.T("traps.exportJson")).Smaller().Layout)
			})
		}),
	)
}

// The columns of the list, .trap-header's.
var trapColumns = struct{ chevron, time, source, version, pdu unit.Dp }{22, 96, 170, 64, 78}

// noTraps is .no-traps: why the list is empty.
func (u *ui) noTraps(gtx C, f frame) D {
	th := u.th
	key := "traps.listenerStopped"
	switch {
	case len(u.traps.list) > 0:
		key = "traps.noMatch"
	case f.head.listening:
		key = "traps.waitingForTraps"
	}
	return th.Card(gtx, 24, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Center.Layout(gtx, th.Label(13, th.C.Muted, u.tr.T(key)).Layout)
	})
}

// trapHeader is .trap-header.
func (u *ui) trapHeader(gtx C) D {
	th, tr := u.th, u.tr
	c := th.C
	head := func(w unit.Dp, s string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
			return th.Label(12, c.Muted, s).Bold().Layout(gtx)
		})
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{}.Layout(gtx,
			head(trapColumns.chevron, ""),
			head(trapColumns.time, tr.T("traps.tableTime")),
			head(trapColumns.source, tr.T("traps.tableSource")),
			head(trapColumns.version, tr.T("traps.tableVersion")),
			head(trapColumns.pdu, tr.T("traps.tableType")),
			layout.Flexed(1, th.Label(12, c.Muted, tr.T("traps.tableMessage")).Bold().Layout),
		)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Cell, r, 0)
	kit.Fill(gtx, c.Border, image.Rect(0, r.Max.Y-gtx.Dp(1), r.Max.X, r.Max.Y), 0)
	call.Add(gtx.Ops)
	return dims
}

// trapRow is Trap.svelte: the summary, and the varbinds once opened.
func (u *ui) trapRow(gtx C, t *trapItem) D {
	th := u.th
	c := th.C
	source := u.anon.shownTarget(u.traps.labels, t.source)
	message := u.trapMessage(t)
	summary := func(gtx C) D {
		cell := func(w unit.Dp, wg layout.Widget) layout.FlexChild {
			return layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
				return wg(gtx)
			})
		}
		return th.Folding(gtx, &t.row, t.open, func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Left: 10, Right: 10, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					cell(trapColumns.chevron, func(gtx C) D {
						glyph := "chevron-right"
						if t.open {
							glyph = "chevron-down"
						}
						return icon.Layout(gtx, glyph, 14, c.Muted)
					}),
					cell(trapColumns.time, th.Code(unit.Sp(12), c.TextLight, clockText(t.at, u.tr.Locale())).Layout),
					cell(trapColumns.source, func(gtx C) D {
						// The copy button follows the address, as .btn-copy-small
						// does, and the address gives way to it.
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								gtx.Constraints.Max.X -= gtx.Dp(22)
								return th.Tip(&t.sourceTip, u.anon.shownAddr(t.source)).Layout(gtx, th.Code(unit.Sp(12), c.Text, source).Layout)
							}),
							layout.Rigid(func(gtx C) D { return u.copyButton(gtx, &t.copySource) }),
						)
					}),
					cell(trapColumns.version, th.Label(12, c.TextLight, "v"+t.version).Layout),
					cell(trapColumns.pdu, func(gtx C) D { return u.pduBadge(gtx, t.pdu) }),
					layout.Flexed(1, func(gtx C) D {
						return th.Tip(&t.messageTip, message).Layout(gtx, th.Label(13, c.Text, message).Layout)
					}),
					layout.Rigid(func(gtx C) D { return u.askButton(gtx, &t.ask, &t.askTip) }),
				)
			})
			call := m.Stop()
			kit.Fill(gtx, c.Card, image.Rectangle{Max: dims.Size}, 0)
			if t.row.Hovered() {
				kit.Fill(gtx, c.Hover(), image.Rectangle{Max: dims.Size}, 0)
			}
			call.Add(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			return dims
		})
	}
	rows := []layout.FlexChild{layout.Rigid(summary)}
	if t.open {
		rows = append(rows, layout.Rigid(func(gtx C) D { return u.trapDetails(gtx, t) }))
	}
	rows = append(rows, layout.Rigid(func(gtx C) D {
		size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))
		kit.Fill(gtx, c.Border, image.Rectangle{Max: size}, 0)
		return D{Size: size}
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// pduBadge is .pdu-type-badge, an INFORM in the accent colour.
func (u *ui) pduBadge(gtx C, pdu string) D {
	c := u.th.C
	col := c.Muted
	if pdu == "Inform" {
		col = c.Accent
	}
	tint := kit.Mix(col, c.Card, 0.12)
	return layout.W.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, u.th.Label(11, c.OnTint(col, tint), pdu).Bold().Layout)
		call := m.Stop()
		rect := image.Rectangle{Max: dims.Size}
		kit.Fill(gtx, tint, rect, gtx.Dp(4))
		call.Add(gtx.Ops)
		return dims
	})
}

// copyButton is .btn-copy-small.
func (u *ui) copyButton(gtx C, click *widget.Clickable) D {
	return u.th.Pictured(gtx, "copy", click, func(gtx C) D { return u.copyLaid(gtx, click) })
}

func (u *ui) copyLaid(gtx C, click *widget.Clickable) D {
	return click.Layout(gtx, func(gtx C) D {
		col := u.th.C.Muted
		if click.Hovered() {
			col = u.th.C.Accent
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.UniformInset(3).Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "copy", 13, col) })
	})
}

// trapDetails is .trap-details: an SNMPv1 trap's header, then every varbind
// by its name, OID, type and value.
func (u *ui) trapDetails(gtx C, t *trapItem) D {
	th, tr := u.th, u.tr
	c := th.C
	widths := []float32{0.26, 0.34, 0.12, 0.28}
	line := func(gtx C, cells ...layout.Widget) D {
		children := make([]layout.FlexChild, len(cells))
		for i, w := range cells {
			children[i] = layout.Flexed(widths[i], func(gtx C) D {
				return layout.Inset{Right: 8}.Layout(gtx, w)
			})
		}
		return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		})
	}
	withCopy := func(w layout.Widget, click *widget.Clickable) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, w),
				layout.Rigid(func(gtx C) D { return u.copyButton(gtx, click) }),
			)
		}
	}
	rows := []layout.FlexChild{}
	if t.v1 != nil {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, th.Label(12, c.TextLight,
				tr.T("traps.v1Header", "generic", fmt.Sprint(t.v1["genericTrap"]), "specific", fmt.Sprint(t.v1["specificTrap"]))).Layout)
		}))
	}
	rows = append(rows, layout.Rigid(func(gtx C) D {
		h := func(s string) layout.Widget { return th.Label(12, c.Muted, s).Bold().Layout }
		return line(gtx, h(tr.T("common.name")), h(tr.T("common.oid")), h(tr.T("common.type")), h(tr.T("common.value")))
	}))
	for _, v := range t.vars {
		name := oidLabel(u.traps.details(u.app, v.OID))
		if name == "" {
			name = v.OID
		}
		value := v.shown(u.app.ResolveOid(v.OID), u.tr.Locale())
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return line(gtx,
				th.Label(12, c.Name, name).Layout,
				withCopy(th.Code(unit.Sp(12), c.OID, v.OID).Layout, &v.copyOID),
				th.Label(12, c.Muted, v.Type).Layout,
				withCopy(th.Code(unit.Sp(12), c.Text, value).Wrapped(2).Layout, &v.copyValue),
			)
		}))
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 32, Right: 12, Top: 6, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
	call := m.Stop()
	kit.Fill(gtx, kit.Mix(c.Text, c.Card, 0.03), image.Rectangle{Max: dims.Size}, 0)
	call.Add(gtx.Ops)
	return dims
}

// clockText is toLocaleTimeString: the time of day as the window's language
// writes it, twelve hours with AM or PM in English.
func clockText(t time.Time, locale string) string {
	t = t.Local()
	if strings.HasPrefix(locale, "en") {
		return t.Format("3:04:05 PM")
	}
	return t.Format("15:04:05")
}
