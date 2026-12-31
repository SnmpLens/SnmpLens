package native

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/theme"
)

// The parts of the MIB panel around the tree, drawn as MibPanel.svelte and
// the components it holds draw them.

// filterChips are the kinds and the accesses a search narrows to.
func (u *ui) filterChips(gtx C) D {
	t := &u.mib
	group := func(gtx C, label string, names []string, chips []widget.Clickable, on map[string]bool) D {
		ws := []func(C) D{u.th.Label(12, u.th.C.Muted, label).Layout}
		for i, name := range names {
			ws = append(ws, u.th.Button(&chips[i], kit.Tertiary, name).Smaller().On(on[name]).Layout)
		}
		return kit.Flow(gtx, 5, ws...)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return group(gtx, u.tr.T("mib.filterType"), typeFilters, t.typeChips[:], t.types)
		}),
		layout.Rigid(layout.Spacer{Height: 5}.Layout),
		layout.Rigid(func(gtx C) D {
			return group(gtx, u.tr.T("mib.filterAccess"), accessFilters, t.accessChips[:], t.access)
		}),
	)
}

// treeActions are Expand all, Collapse all, the compact view, the tree
// divided by module, the MIB finder and the keyboard's help.
func (u *ui) treeActions(gtx C) D {
	t := &u.mib
	compact := "chevrons-up-down"
	if t.compact {
		compact = "chevrons-down-up"
	}
	return kit.Flow(gtx, 4,
		u.th.Button(&t.expandAll, kit.Tertiary, u.tr.T("mib.expandAll")).Smaller().Layout,
		u.th.Button(&t.collapseAll, kit.Tertiary, u.tr.T("mib.collapseAll")).Smaller().Layout,
		u.th.IconButton(&t.compactBtn, compact).Smaller().On(t.compact).Layout,
		func(gtx C) D {
			return u.th.Tip(&t.modulesTip, u.tr.T("native.mib.byModule")).Layout(gtx, u.th.IconButton(&t.modulesBtn, "layers").Smaller().On(t.byModule).Layout)
		},
		u.th.IconButton(&t.finder, "package").Smaller().Layout,
		u.th.IconButton(&t.helpBtn, "keyboard").Smaller().On(t.help).Layout,
	)
}

// breadcrumb is the chosen node's path from the root, each name above it a
// way back to it.
func (u *ui) breadcrumb(gtx C) D {
	t := &u.mib
	if t.sel == nil {
		return D{}
	}
	path := t.ancestry(t.sel)
	for len(t.crumbs) < len(path) {
		t.crumbs = append(t.crumbs, new(widget.Clickable))
	}
	c := u.th.C
	var ws []func(C) D
	for i, n := range path {
		if i == len(path)-1 {
			ws = append(ws, u.th.Label(12, c.Text, n.Name).Medium().Layout)
			break
		}
		click := t.crumbs[i]
		ws = append(ws, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				col := c.Muted
				if click.Hovered() {
					col = c.Accent
				}
				return u.th.Label(12, col, n.Name).Layout(gtx)
			})
		}, u.th.Label(12, c.Muted, "›").Layout)
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 4, ws...) })
}

// keyboardHelp is KeyboardHelp.svelte: the keys the tree answers once it has
// the focus.
func (u *ui) keyboardHelp(gtx C) D {
	keys := []struct{ k, what string }{
		{"↑", "keyboard.previousNode"}, {"↓", "keyboard.nextNode"},
		{"←", "keyboard.collapseOrParent"}, {"→", "keyboard.expandOrChild"},
		{"Enter", "keyboard.toggleExpand"}, {"Home", "keyboard.goToFirst"},
		{"End", "keyboard.goToLast"}, {"/", "keyboard.focusSearch"}, {"?", "keyboard.toggleHelp"},
	}
	c := u.th.C
	return u.box(gtx, func(gtx C) D {
		rows := []layout.FlexChild{layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "keyboard", 15, c.Text) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(u.th.Label(13, c.Text, u.tr.T("keyboard.title")).Bold().Layout),
			)
		})}
		for _, k := range keys {
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 5}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Dp(52)
							return u.kbd(gtx, k.k)
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, u.th.Label(12, c.TextLight, u.tr.T(k.what)).Layout),
					)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

// kbd is a key as <kbd> draws it.
func (u *ui) kbd(gtx C, k string) D {
	c := u.th.C
	return layout.W.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, u.th.Code(11, c.Text, k).Layout)
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		kit.Fill(gtx, c.Bg, r, gtx.Dp(3))
		kit.Outline(gtx, c.Border, r, gtx.Dp(3), gtx.Dp(1))
		call.Add(gtx.Ops)
		return dims
	})
}

// box is a part of the panel on the lighter background with a border.
func (u *ui) box(gtx C, w layout.Widget) D {
	c := u.th.C
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(10).Layout(gtx, w)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Cell, r, gtx.Dp(4))
	kit.Outline(gtx, c.Border, r, gtx.Dp(4), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// favourites is FavoritesPanel.svelte: shown when there are any, each a way
// to its node, removed by its ×, all of them by the bin once confirmed.
func (u *ui) favourites(gtx C) D {
	t := &u.mib
	if len(t.favs) == 0 {
		return D{}
	}
	c := u.th.C
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
		return u.box(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "star", 14, c.Warn) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, u.th.Label(13, c.Text, u.tr.T("favorites.title", "count", len(t.favs))).Medium().Layout),
						layout.Rigid(u.th.IconButton(&t.favClear, "trash-2").Layout),
					)
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(150))
					return material.List(u.th.Material(), &t.favList).Layout(gtx, len(t.favs), func(gtx C, i int) D {
						fav := t.favs[i]
						goTo, rm := clickOf(t.favGo, fav.OID), clickOf(t.favRm, fav.OID)
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								return goTo.Layout(gtx, func(gtx C) D {
									col := c.Text
									if goTo.Hovered() {
										col = c.Accent
									}
									return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
										return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx C) D { return icon.Layout(gtx, kindIcon(fav.Type), 14, c.Muted) }),
											layout.Rigid(layout.Spacer{Width: 6}.Layout),
											layout.Flexed(1, u.th.Label(12, col, fav.Name).Layout),
										)
									})
								})
							}),
							layout.Rigid(u.th.IconButton(rm, "x").Layout),
						)
					})
				}),
			)
		})
	})
}

// kindColour is the colour of a kind's tag, NodeDetails.svelte's.
func (u *ui) kindColour(kind string) color.NRGBA {
	c := u.th.C
	switch strings.ToLower(kind) {
	case "scalar":
		return c.OID
	case "table":
		return c.Reads(kit.RGB(0x9b59b6), theme.TextRatio)
	case "column":
		return c.Good
	case "notification":
		return c.Warn
	}
	return c.Muted
}

// accessColour is the colour of an access's tag.
func (u *ui) accessColour(access string) color.NRGBA {
	c := u.th.C
	switch strings.ReplaceAll(strings.ToLower(access), "-", "") {
	case "readonly":
		return c.OID
	case "readwrite":
		return c.Bad
	case "writeonly":
		return c.Warn
	}
	return c.Muted
}

// detailRow is one line of the details: a label, and a value as text, as an
// OID or as a tag.
type detailRow struct {
	label, value string
	oid, long    bool
	tag          *color.NRGBA
}

// detailRows is what NodeDetails.svelte lists of a node, the fields the MIB
// leaves empty left out, and two it does not list: the modules that define the
// node, and whether a column is in its row's INDEX.
func (u *ui) detailRows(n *mib.Node) []detailRow {
	rows := []detailRow{{label: "nodeDetails.name", value: n.Name}}
	add := func(r detailRow) {
		if r.value != "" {
			rows = append(rows, r)
		}
	}
	add(detailRow{label: "nodeDetails.oid", value: n.Oid, oid: true})
	kind, access := u.kindColour(n.MibType), u.accessColour(n.Access)
	add(detailRow{label: "nodeDetails.type", value: n.MibType, tag: &kind})
	add(detailRow{label: "nodeDetails.syntax", value: n.Syntax})
	add(detailRow{label: "nodeDetails.access", value: n.Access, tag: &access})
	add(detailRow{label: "nodeDetails.status", value: n.Status})
	add(detailRow{label: "nodeDetails.units", value: n.Units})
	add(detailRow{label: "nodeDetails.parent", value: n.Parent})
	add(detailRow{label: "nodeDetails.modules", value: strings.Join(n.Modules, ", ")})
	if n.IsIndex {
		add(detailRow{label: "nodeDetails.index", value: u.tr.T("nodeDetails.inIndex")})
	}
	if len(n.Children) > 0 {
		add(detailRow{label: "nodeDetails.children", value: u.tr.T("nodeDetails.nNodes", "count", len(n.Children))})
	}
	// Its lines run together, as HTML runs them: a MIB breaks its text where
	// its author's editor did.
	add(detailRow{label: "nodeDetails.description", value: strings.Join(strings.Fields(n.Description), " "), long: true})
	return rows
}

// nodeDetails is NodeDetails.svelte: what the MIB says of the node chosen,
// folded away by its header's button.
func (u *ui) nodeDetails(gtx C) D {
	t := &u.mib
	if t.sel == nil {
		return D{}
	}
	c := u.th.C
	rows := u.detailRows(t.sel)
	fold := "chevron-down"
	if t.details {
		fold = "chevron-up"
	}
	// The tree keeps most of the panel: the details scroll in a quarter of
	// it, never more than the webview's 400, and leave the tree ten rows
	// whatever is open above it.
	most := min(gtx.Dp(400), t.height/4, gtx.Constraints.Max.Y-gtx.Dp(10*24+60))
	return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D {
		return u.box(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "clipboard-list", 15, c.Text) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, u.th.Label(13, c.Text, u.tr.T("nodeDetails.title")).Bold().Layout),
						layout.Rigid(u.th.IconButton(&t.detailsBtn, fold).Layout),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if t.details {
						return D{}
					}
					if most < gtx.Dp(40) {
						return D{}
					}
					gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, most)
					return material.List(u.th.Material(), &t.detailsList).Layout(gtx, len(rows), func(gtx C, i int) D {
						return layout.Inset{Top: 6, Right: 8}.Layout(gtx, func(gtx C) D { return u.detailRow(gtx, rows[i]) })
					})
				}),
			)
		})
	})
}

func (u *ui) detailRow(gtx C, r detailRow) D {
	c := u.th.C
	label := u.th.Label(12, c.Muted, u.tr.T(r.label))
	if r.long {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(label.Layout),
			layout.Rigid(layout.Spacer{Height: 3}.Layout),
			layout.Rigid(u.th.Label(12, c.TextLight, r.value).Wrapped(0).Layout),
		)
	}
	value := func(gtx C) D {
		switch {
		case r.tag != nil:
			return layout.W.Layout(gtx, func(gtx C) D { return u.th.Tag(gtx, *r.tag, r.value) })
		case r.oid:
			return u.th.Code(12, c.OID, r.value).Wrapped(3).Layout(gtx)
		}
		return u.th.Label(12, c.Text, r.value).Wrapped(3).Layout(gtx)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(90)
			gtx.Constraints.Max.X = gtx.Dp(90)
			return label.Layout(gtx)
		}),
		layout.Flexed(1, value),
		layout.Rigid(func(gtx C) D {
			if !r.oid {
				return D{}
			}
			return u.th.IconButton(&u.mib.copyOID, "copy").Layout(gtx)
		}),
	)
}

// mibOverlays are what the panel opens over the whole window: the context
// menu and the question before the favourites are cleared.
func (u *ui) mibOverlays(gtx C) {
	t := &u.mib
	if t.clearing {
		if t.clearDlg.Dismissed(gtx) || t.clearNo.Clicked(gtx) {
			t.clearing = false
		}
		if t.clearYes.Clicked(gtx) {
			t.clearing, t.favs = false, nil
			u.saveFavourites()
			u.toasts.Add(u.tr.T("favorites.cleared"), kit.StateValue, gtx.Now)
		}
	}
	if t.clearing {
		u.th.Dialog(&t.clearDlg, u.tr.T("common.confirm")).WithIcon("trash-2").Wide(440).Fitted().Layout(gtx,
			func(gtx C) D {
				return layout.UniformInset(20).Layout(gtx, u.th.Label(14, u.th.C.Text, u.tr.T("favorites.clearConfirm")).Wrapped(4).Layout)
			},
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
					layout.Rigid(u.th.Button(&t.clearNo, kit.Secondary, u.tr.T("common.cancel")).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(u.th.Button(&t.clearYes, kit.Danger, u.tr.T("common.clear")).WithIcon("trash-2").Layout),
				)
			})
	}
	if t.menuFor != nil {
		items, acts := u.menuItems(t.menuFor)
		u.th.Menu(&t.menu, items).Layout(gtx)
		if i, ok := t.menu.Chosen(); ok && i < len(acts) {
			u.act(gtx, acts[i], t.menuFor)
		}
		if !t.menu.IsOpen() {
			t.menuFor = nil
		}
	}
}
