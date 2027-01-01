package native

import (
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
)

// The head of the MIB panel: the search and, behind one button, what is done to the whole
// tree. What is under it is the tree's room, so nothing else stands there.

type treeMore struct {
	btn  widget.Clickable
	tip  kit.Tip
	menu kit.Menu
	acts []func()
}

func (u *ui) panelHead(gtx C, closable bool) D {
	t := &u.mib
	th, tr := u.th, u.tr
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Field(&t.search, tr.T("mib.searchPlaceholder")).WithIcon("search").Layout),
				layout.Rigid(layout.Spacer{Width: 4}.Layout),
				layout.Rigid(func(gtx C) D {
					return th.Tip(&t.more.tip, tr.T("native.mib.actions")).Layout(gtx, th.IconButton(&t.more.btn, "ellipsis").On(t.more.menu.IsOpen()).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					if !closable {
						return D{}
					}
					return u.called("app.panel.hide", th.IconButton(&u.panel.toggle, "chevron-left").Layout)(gtx)
				}))
		}),
		layout.Rigid(func(gtx C) D {
			if !t.filtering() {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, u.filterChips)
		}))
}

// treeMoreItems are what the button opens, and what each does.
func (u *ui) treeMoreItems() []kit.MenuItem {
	t, tr := &u.mib, u.tr
	ticked := func(on bool, glyph string) string {
		if on {
			return "check"
		}
		return glyph
	}
	var items []kit.MenuItem
	t.more.acts = t.more.acts[:0]
	add := func(it kit.MenuItem, do func()) { items, t.more.acts = append(items, it), append(t.more.acts, do) }
	line := func() { add(kit.MenuItem{Line: true}, func() {}) }
	none := len(t.whole) == 0
	add(kit.MenuItem{Label: tr.T("mib.expandAll"), Icon: "folder-open", Off: none}, func() { t.setAll(true) })
	add(kit.MenuItem{Label: tr.T("mib.collapseAll"), Icon: "folder", Off: none}, func() { t.setAll(false) })
	line()
	add(kit.MenuItem{Label: tr.T("native.mib.compact"), Icon: ticked(t.compact, "chevrons-down-up")}, func() { t.compact, t.dirty = !t.compact, true })
	add(kit.MenuItem{Label: tr.T("native.mib.byModule"), Icon: ticked(t.byModule, "layers")}, func() { u.setByModule(!t.byModule) })
	line()
	add(kit.MenuItem{Label: tr.T("native.mib.finder"), Icon: "package"}, func() { u.openFinder("") })
	add(kit.MenuItem{Label: tr.T("keyboard.title"), Icon: ticked(t.help, "keyboard"), Hint: "?"}, func() { t.help = !t.help })
	return items
}

// treeMoreUpdate is before the tree reads its keys: open, the menu has the arrows.
func (u *ui) treeMoreUpdate(gtx C) {
	m := &u.mib.more
	items := u.treeMoreItems()
	if m.menu.IsOpen() {
		// Before the button, which has the keyboard still, takes Enter for itself.
		m.menu.Update(gtx, items)
	}
	if m.btn.Clicked(gtx) {
		m.menu.Open(u.th)
	}
	if i, ok := m.menu.Chosen(); ok && i < len(m.acts) {
		m.acts[i]()
	}
}

// treeMoreMenu draws it, over the panel and what is beside it.
func (u *ui) treeMoreMenu(gtx C) {
	if m := &u.mib.more; m.menu.IsOpen() {
		u.th.Menu(&m.menu, u.treeMoreItems()).Layout(gtx)
	}
}
