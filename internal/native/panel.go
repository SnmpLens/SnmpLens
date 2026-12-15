package native

import (
	"image"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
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
	// open is the person's choice in this class, nil until they made one.
	open *bool
	// drawer is whether the drawer is open, on a narrow window.
	drawer bool

	toggle, scrim widget.Clickable

	// width is what the person dragged the panel to, 0 until they did:
	// panelWidth.
	width unit.Dp
	// resize is the handle on the panel's right edge; drawnAt is the width,
	// in pixels, the panel had when the handle was last drawn, and grab how
	// far right of that edge the pointer took it.
	resize  gesture.Drag
	drawnAt int
	grab    float32
}

// The bounds App.svelte's MIN_PANEL and MAX_PANEL give the handle.
const (
	minPanelWidth unit.Dp = 250
	maxPanelWidth unit.Dp = 800
)

// widthIn is the panel's width in a window max pixels wide: what was dragged
// or the default, never so wide the page beside it has no room.
func (p *panel) widthIn(gtx C, max int) int {
	w := p.width
	if w == 0 {
		w = panelWidth
	}
	return min(gtx.Dp(w), max)
}

// resizeUpdate is App.svelte's handle, read before the panel is measured so
// this frame draws the width it sets: dragged, or moved by the arrows once it
// has the focus (Shift for bigger steps, Home and End to the bounds). limit
// is the widest the window allows.
//
// A pointer's position comes in the panel's coordinates, which do not move
// as the handle does: the width is where the pointer is, less how far right
// of the edge it took the handle. Adding each frame's distance from the press
// to the width instead counts every move again on the next frame, and the
// panel ran to its bounds well ahead of the pointer.
func (u *ui) resizeUpdate(gtx C, limit unit.Dp) {
	p := &u.panel
	set := func(w unit.Dp) {
		p.width = max(minPanelWidth, min(maxPanelWidth, limit, w))
	}
	for {
		ev, ok := p.resize.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			p.grab = ev.Position.X - float32(p.drawnAt)
			gtx.Execute(key.FocusCmd{Tag: &p.resize})
		case pointer.Drag:
			set(unit.Dp((ev.Position.X - p.grab) / gtx.Metric.PxPerDp))
		}
	}
	cur := unit.Dp(float32(p.drawnAt) / gtx.Metric.PxPerDp)
	if p.drawnAt == 0 {
		cur = panelWidth
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: &p.resize},
			key.Filter{Focus: &p.resize, Name: key.NameLeftArrow, Optional: key.ModShift},
			key.Filter{Focus: &p.resize, Name: key.NameRightArrow, Optional: key.ModShift},
			key.Filter{Focus: &p.resize, Name: key.NameHome},
			key.Filter{Focus: &p.resize, Name: key.NameEnd},
		)
		if !ok {
			break
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		step := unit.Dp(10)
		if e.Modifiers.Contain(key.ModShift) {
			step = 50
		}
		switch e.Name {
		case key.NameLeftArrow:
			set(cur - step)
		case key.NameRightArrow:
			set(cur + step)
		case key.NameHome:
			set(minPanelWidth)
		case key.NameEnd:
			set(maxPanelWidth)
		}
		cur = p.width
	}
}

// handleWidth is how much of the panel's right edge takes the pointer.
const handleWidth unit.Dp = 8

// resizeHandle draws .resize-handle on the right edge of a panel of size
// and takes the pointer there.
func (u *ui) resizeHandle(gtx C, size image.Point) {
	p := &u.panel
	c := u.th.C
	p.drawnAt = size.X
	r := image.Rect(size.X-gtx.Dp(handleWidth), 0, size.X, size.Y)
	area := clip.Rect(r).Push(gtx.Ops)
	p.resize.Add(gtx.Ops)
	event.Op(gtx.Ops, &p.resize)
	pointer.CursorColResize.Add(gtx.Ops)
	area.Pop()
	// .resize-handle-inner: a short bar, the border's colour at half, the
	// accent's while it is held or focused.
	col, h := kit.Mix(c.Border, c.Card, 0.5), gtx.Dp(60)
	if p.resize.Dragging() || gtx.Focused(&p.resize) {
		col, h = c.Accent, gtx.Dp(100)
	}
	x := size.X - gtx.Dp(5)
	kit.Fill(gtx, col, image.Rect(x, (size.Y-h)/2, x+gtx.Dp(3), (size.Y+h)/2), gtx.Dp(2))
}

// view is how the panel is drawn in a window of class c.
func (p *panel) view(c widthClass) panelView {
	if c != p.class {
		p.class, p.open, p.drawer = c, nil, false
	}
	if c == narrow {
		return panelHidden
	}
	open := c == wide
	if p.open != nil {
		open = *p.open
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
	u.resizeUpdate(gtx, unit.Dp(float32(limit)/gtx.Metric.PxPerDp))
	size := image.Pt(u.panel.widthIn(gtx, limit), gtx.Constraints.Max.Y)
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
				switch {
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
	u.resizeHandle(gtx, size)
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
