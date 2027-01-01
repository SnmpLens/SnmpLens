package native

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// What the window draws around the page, and that a webview could not:
// design/visual-identity.md, "What comes with the native window".

// windowButtons are minimise, maximise and close, drawn as thin strokes in the
// muted colour; close turns to the error colour under the pointer.
func (u *ui) windowButtons(gtx C) D {
	actions := []system.Action{system.ActionMinimize, system.ActionMaximize, system.ActionClose}
	children := make([]layout.FlexChild, 0, len(actions))
	for _, a := range actions {
		children = append(children, layout.Rigid(func(gtx C) D {
			click := u.deco.Clickable(a)
			return u.th.Named(gtx, u.actionName(a), func(gtx C) D {
				return click.Layout(gtx, func(gtx C) D {
					size := image.Pt(gtx.Dp(46), gtx.Constraints.Max.Y)
					fg := u.th.C.Muted
					if click.Hovered() {
						bg := u.th.C.Cell
						fg = u.th.C.Text
						if a == system.ActionClose {
							bg, fg = u.th.C.Bad, u.th.C.OnStatus
						}
						paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
					}
					system.ActionInputOp(a).Add(gtx.Ops)
					pointer.CursorPointer.Add(gtx.Ops)
					s := gtx.Dp(10)
					defer op.Offset(image.Pt((size.X-s)/2, (size.Y-s)/2)).Push(gtx.Ops).Pop()
					u.windowGlyph(gtx, a, s, fg)
					return D{Size: size}
				})
			})
		}))
	}
	return layout.Flex{}.Layout(gtx, children...)
}

func (u *ui) actionName(a system.Action) string {
	switch {
	case a == system.ActionMinimize:
		return u.tr.T("native.heard.minimize")
	case a == system.ActionClose:
		return u.tr.T("common.close")
	case u.deco.Maximized:
		return u.tr.T("native.heard.restore")
	}
	return u.tr.T("native.heard.maximize")
}

// windowGlyph draws an action's glyph in a square of side s.
func (u *ui) windowGlyph(gtx C, a system.Action, s int, col color.NRGBA) {
	w := float32(gtx.Dp(1)) * 1.2
	side := float32(s)
	var p clip.Path
	p.Begin(gtx.Ops)
	switch a {
	case system.ActionMinimize:
		p.MoveTo(f32.Pt(0, side/2))
		p.LineTo(f32.Pt(side, side/2))
	case system.ActionMaximize:
		if u.deco.Maximized {
			// Two windows, one behind the other.
			o := side / 4
			p.MoveTo(f32.Pt(o, o))
			p.LineTo(f32.Pt(o, 0))
			p.LineTo(f32.Pt(side, 0))
			p.LineTo(f32.Pt(side, side-o))
			p.LineTo(f32.Pt(side-o, side-o))
			p.MoveTo(f32.Pt(0, o))
			p.LineTo(f32.Pt(side-o, o))
			p.LineTo(f32.Pt(side-o, side))
			p.LineTo(f32.Pt(0, side))
			p.Close()
		} else {
			p.MoveTo(f32.Pt(0, 0))
			p.LineTo(f32.Pt(side, 0))
			p.LineTo(f32.Pt(side, side))
			p.LineTo(f32.Pt(0, side))
			p.Close()
		}
	case system.ActionClose:
		p.MoveTo(f32.Pt(0, 0))
		p.LineTo(f32.Pt(side, side))
		p.MoveTo(f32.Pt(side, 0))
		p.LineTo(f32.Pt(0, side))
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: w}.Op())
}

// mark is a state's square mark, like the LED beside a switch's port: square,
// so that it reads as an indicator and not as a bullet.
func (u *ui) mark(gtx C, col color.NRGBA, side unit.Dp) D {
	return u.th.Mark(gtx, col, side)
}

// statusBar is the line under everything: on the Dashboard what is being asked, how and when it last answered, and
// elsewhere how many devices are watched; and what names the answers.
func (u *ui) statusBar(gtx C, f frame) D {
	height := gtx.Dp(26)
	width := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, u.th.C.Card, clip.Rect{Max: image.Pt(width, height)}.Op())
	paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect{Max: image.Pt(width, 1)}.Op())
	gtx.Constraints = layout.Exact(image.Pt(width, height))

	var left []string
	var kind kit.State
	var state string
	switch {
	case tabs[u.tab.Selected].id == tabDashboard:
		kind, state, left = u.dashboardStatus(f)
	default:
		kind = kit.StateUnknown
		if u.drawn.watched > 0 {
			kind = kit.StateGood
		}
		state = u.tr.T("native.status.watched", "count", u.drawn.watched)
	}
	right := u.tr.T("native.status.mibsLoading")
	if f.mibs >= 0 {
		right = u.tr.T("native.status.mibsLoaded", "count", f.mibs)
	}
	// Which build this is, which the title bar said before the header took
	// its place.
	right += "  ·  " + u.version
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
		// Centred as a row: a Flex hands its height down to the labels as a
		// minimum, and a label draws at the top of what it is given.
		return layout.Center.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return u.statusRow(gtx, kind, state, left, right)
		})
	})
}

// dashboardStatus is what the status bar says of the session shown.
func (u *ui) dashboardStatus(f frame) (kit.State, string, []string) {
	if len(f.board.sessions) == 0 {
		return kit.StateUnknown, u.tr.T("dashboard.empty"), nil
	}
	var left []string
	s := f.board.sessions[0]
	kind, state := kit.StateGood, u.tr.T("monitor.running")
	if !slices.ContainsFunc(f.board.sessions, func(s storage.Session) bool { return s.Active }) {
		kind, state = kit.StateUnknown, u.tr.T("monitor.stopped")
	}
	var targets []string
	for _, s := range f.board.sessions {
		for _, t := range s.Targets {
			targets = append(targets, u.anon.shownAddr(t))
		}
	}
	if len(targets) > 0 {
		left = append(left, strings.Join(targets, ", "))
	}
	if s.SnmpVersion != "" {
		left = append(left, s.SnmpVersion)
	}
	if s.IntervalMs > 0 {
		left = append(left, u.tr.T("native.status.every", "interval", (time.Duration(s.IntervalMs)*time.Millisecond).String()))
	}
	var at time.Time
	for _, byOID := range f.series {
		if t := lastReading(byOID); t.After(at) {
			at = t
		}
	}
	if !at.IsZero() {
		left = append(left, u.tr.T("native.status.lastReading", "time", at.Local().Format("15:04:05")))
	}
	return kind, state, left
}

func (u *ui) statusRow(gtx C, kind kit.State, state string, left []string, right string) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.mark(gtx, u.th.C.Kind(kind), 7) }),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
				return u.label(gtx, 11, u.th.C.Text, state, font.Medium, text.Start)
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			return u.label(gtx, 11, u.th.C.Muted, strings.Join(left, "  ·  "), font.Normal, text.Start)
		}),
		layout.Rigid(func(gtx C) D { return u.label(gtx, 11, u.th.C.Muted, right, font.Normal, text.End) }),
	)
}

// lastReading is when the latest of the readings drawn arrived.
func lastReading(series map[string][]point) time.Time {
	var at time.Time
	for _, ps := range series {
		if n := len(ps); n > 0 && ps[n-1].at.After(at) {
			at = ps[n-1].at
		}
	}
	return at
}

// reference draws what names a reading in a box of width w at (x, y): a name
// discovery found as it is, a name the MIBs give typeset — the object, then
// the instance in the accent, in the monospace — and an OID nobody names in
// the monospace, dimmed.
func (u *ui) reference(gtx C, x, y, w int, size unit.Sp, wg preset.Widget, oid string) {
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(w, gtx.Dp(100))}
	if l := discovered(wg, oid); l != "" {
		u.label(g, size, u.th.C.Muted, l, font.Normal, text.Start)
		return
	}
	obj, inst := u.names.of(oid)
	if obj == "" {
		u.monoLabel(g, size, u.th.C.Muted, oid)
		return
	}
	d := u.monoLabel(g, size, u.th.C.Muted, obj)
	if inst == "" || d.Size.X >= w {
		return
	}
	defer op.Offset(image.Pt(d.Size.X, 0)).Push(gtx.Ops).Pop()
	g.Constraints.Max.X = w - d.Size.X
	u.monoLabel(g, size, u.th.C.Accent, "."+inst)
}

// monoLabel is one line in the monospace.
func (u *ui) monoLabel(gtx C, size unit.Sp, col color.NRGBA, s string) D {
	return u.th.Code(size, col, s).Layout(gtx)
}
