package native

import (
	"image"
	"time"

	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The MIB panel folds with the window's width (design/native-ui.md, step 4b):
// docked beside the page on a wide window, a rail of one button on a medium
// one, and on a narrow one a drawer over the page, opened from the header.
// Ctrl+B and the panel's own button switch it, as they do in the webview; a
// choice holds until the window changes class, which starts it afresh.

// widthClass is a window's width as the panel reads it.
type widthClass int

const (
	narrow widthClass = iota // below 900 dp
	medium                   // 900 to 1200 dp
	wide                     // 1200 dp and more
)

func classOf(widthDp float32) widthClass {
	switch {
	case widthDp >= 1200:
		return wide
	case widthDp >= 900:
		return medium
	}
	return narrow
}

// panelView is how the panel is drawn.
type panelView int

const (
	panelHidden panelView = iota // narrow: the drawer, closed or open over the page
	panelRail
	panelDocked
)

// panel is the MIB panel's state.
type panel struct {
	class widthClass
	// open is the person's choice in this class, nil until they made one, and there
	// theirs on the Network tab, whose tools do not start from the tree: folded on it
	// unless they unfolded it there.
	open, there *bool
	network     bool
	// drawer is whether the drawer is open, on a narrow window.
	drawer bool

	toggle, scrim widget.Clickable

	// Its width, panelWidth until it is dragged, and the handle on its right
	// edge.
	edged
}

// The bounds App.svelte's MIN_PANEL and MAX_PANEL give the handle.
const (
	minPanelWidth unit.Dp = 250
	maxPanelWidth unit.Dp = 800
)

// view is how the panel is drawn in a window of class c.
func (p *panel) view(c widthClass) panelView {
	if c != p.class {
		p.class, p.open, p.there, p.drawer = c, nil, nil, false
	}
	if c == narrow {
		return panelHidden
	}
	open, chosen := c == wide, p.open
	if p.network {
		open, chosen = false, p.there
	}
	if chosen != nil {
		open = *chosen
	}
	if open {
		return panelDocked
	}
	return panelRail
}

// switchIt is Ctrl+B, the rail's button and the panel's own: it opens what is
// closed and closes what is open.
func (p *panel) switchIt(c widthClass) {
	if p.view(c) == panelHidden {
		p.drawer = !p.drawer
		return
	}
	open := p.view(c) != panelDocked
	if p.network {
		p.there = &open
		return
	}
	p.open = &open
}

// panelWidth is the panel's width until it is dragged: the webview's default
// is 350 px with its own padding.
const panelWidth unit.Dp = 320

const railWidth = 44 // dp

// rail is the folded panel: one button that unfolds it.
func (u *ui) rail(gtx C) D {
	size := image.Pt(gtx.Dp(railWidth), gtx.Constraints.Max.Y)
	paint.FillShape(gtx.Ops, u.th.C.Card, clip.Rect{Max: size}.Op())
	paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect{Min: image.Pt(size.X-gtx.Dp(1), 0), Max: size}.Op())
	layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = size.X
		return layout.N.Layout(gtx, u.th.IconButton(&u.panel.toggle, "book-marked").Layout)
	})
	return D{Size: size}
}

// mibPanel is the unfolded panel: MibPanel.svelte's search, filters,
// actions, breadcrumb, favourites, tree and details, top to bottom.
func (u *ui) mibPanel(gtx C, f frame, closable bool) D {
	// Beside the page, the page keeps 500 dp; over it, as a drawer, the
	// panel leaves some of it showing.
	limit := gtx.Constraints.Max.X - gtx.Dp(500)
	if u.panel.view(u.panel.class) == panelHidden {
		limit = gtx.Constraints.Max.X * 85 / 100
	}
	limit = max(gtx.Dp(minPanelWidth), limit)
	u.panel.update(gtx, panelWidth, minPanelWidth, maxPanelWidth, gtx.Metric.PxToDp(limit), false)
	size := image.Pt(u.panel.widthIn(gtx, panelWidth, limit), gtx.Constraints.Max.Y)
	gtx.Constraints = layout.Exact(size)
	paint.FillShape(gtx.Ops, u.th.C.Card, clip.Rect{Max: size}.Op())
	paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect{Min: image.Pt(size.X-gtx.Dp(1), 0), Max: size}.Op())
	// The panel takes the pointer: a click in it does not reach the drawer's
	// scrim beneath, which would close it.
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.panel)
	area.Pop()
	u.updateTree(gtx)
	t := &u.mib
	t.height = size.Y
	gap := layout.Rigid(layout.Spacer{Height: 8}.Layout)
	layout.UniformInset(10).Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "book-marked", 16, u.th.C.Accent) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, u.th.Label(13, u.th.C.Text, u.tr.T("app.tabs.mib")).Bold().Layout),
					layout.Rigid(func(gtx C) D {
						if !closable {
							return D{}
						}
						return u.th.IconButton(&u.panel.toggle, "chevron-left").Layout(gtx)
					}),
				)
			}),
			gap,
			layout.Rigid(u.th.Field(&t.search, u.tr.T("mib.searchPlaceholder")).WithIcon("search").Layout),
			layout.Rigid(func(gtx C) D {
				if !t.filtering() {
					return D{}
				}
				return layout.Inset{Top: 8}.Layout(gtx, u.filterChips)
			}),
			gap,
			layout.Rigid(u.treeActions),
			layout.Rigid(u.breadcrumb),
			layout.Rigid(func(gtx C) D {
				if !t.help {
					return D{}
				}
				return layout.Inset{Top: 8}.Layout(gtx, u.keyboardHelp)
			}),
			layout.Rigid(u.favourites),
			gap,
			layout.Flexed(1, func(gtx C) D {
				var said string
				st := u.app.SharedFiles()
				switch {
				case len(t.rows) == 0 && t.term == "" && st.All > 0:
					said = u.tr.T("native.files.mibsComing", "coming", st.Coming, "all", st.All)
					gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(200 * time.Millisecond)})
				case f.mibs < 0:
					said = u.tr.T("mib.loadingMibs")
				case len(t.rows) == 0 && t.term != "":
					said = u.tr.T("mib.noMibsFilter")
				case len(t.rows) == 0:
					said = u.tr.T("mib.noMibsLoaded")
				}
				if said != "" {
					return u.th.Label(13, u.th.C.Muted, said).Wrapped(4).Layout(gtx)
				}
				gtx.Constraints.Min = gtx.Constraints.Max
				return u.th.Tree(&t.tree, t.rows).Layout(gtx)
			}),
			layout.Rigid(u.nodeDetails),
		)
	})
	u.panel.handle(gtx, u.th, image.Rect(size.X-gtx.Dp(handleWidth), 0, size.X, size.Y), size.X-gtx.Dp(5), size.X)
	return D{Size: size}
}

// drawer is the panel over the page on a narrow window, with a scrim that
// closes it when clicked.
func (u *ui) drawer(gtx C, f frame) {
	size := gtx.Constraints.Max
	u.panel.scrim.Layout(gtx, func(gtx C) D {
		paint.FillShape(gtx.Ops, kit.Wash(kit.RGB(0), 0.45), clip.Rect{Max: size}.Op())
		return D{Size: size}
	})
	g := gtx
	g.Constraints = layout.Constraints{Max: size}
	u.mibPanel(g, f, true)
}
