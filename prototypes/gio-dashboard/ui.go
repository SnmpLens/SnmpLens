package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// The dark theme's variables in frontend/src/style.css, and the chart palette
// of utils/chartPalette.js.
var (
	colBg     = rgb(0x1e1e1e)
	colCard   = rgb(0x2a2a2a)
	colCell   = rgb(0x333333)
	colBorder = rgb(0x444444)
	colText   = rgb(0xe0e0e0)
	colMuted  = rgb(0x888888)
	colAccent = rgb(0x007acc)
	colGood   = rgb(0x4caf50)
	colBad    = rgb(0xf44336)
	colWarn   = rgb(0xff9800)
	palette   = []color.NRGBA{rgb(0x3987e5), rgb(0xd95926), rgb(0x199e70), rgb(0xc98500),
		rgb(0xd55181), rgb(0x008300), rgb(0x9085e9), rgb(0xe66767)}
)

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

func alpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

func kindColour(k stateKind) color.NRGBA {
	switch k {
	case stateGood:
		return colGood
	case stateBad, stateFailed:
		return colBad
	case stateWarn:
		return colWarn
	case stateValue:
		return colAccent
	}
	return colBorder
}

// names gives OIDs the names the loaded MIBs give them. The window loads the
// MIBs itself, as `SnmpLens ui` would (design/native-ui.md, Decisions).
type names struct {
	mu     sync.Mutex
	loaded bool
	svc    *mib.Service
	cache  map[string]mib.OidName
}

func (n *names) load(dir string, done func()) {
	if dir == "" {
		return
	}
	svc := mib.NewService(dir)
	if _, err := svc.LoadAll(); err != nil {
		return
	}
	n.mu.Lock()
	n.svc, n.loaded, n.cache = svc, true, map[string]mib.OidName{}
	n.mu.Unlock()
	done()
}

// of is the object and instance naming oid, or "" before the MIBs are loaded
// and for an OID none of them names.
func (n *names) of(oid string) (object, instance string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.loaded {
		return "", ""
	}
	name, ok := n.cache[oid]
	if !ok {
		name = n.svc.NameOIDs([]string{oid})[oid]
		n.cache[oid] = name
	}
	return name.Object, name.Instance
}

// label is how a reading is called on screen: the name discovery found (the
// port's own), else the MIB's, else the OID.
func (n *names) label(w preset.Widget, oid string) string {
	// A discovered label that is a bare number is a READING, not a name: the
	// bundled Server preset discovers processors by walking hrProcessorLoad
	// itself, so its labels are the loads at bind time.
	if l := w.OIDLabels[oid]; l != "" {
		if _, err := strconv.ParseFloat(l, 64); err != nil {
			return l
		}
	}
	if obj, inst := n.of(oid); obj != "" {
		if inst != "" {
			return obj + "." + inst
		}
		return obj
	}
	return oid
}

type ui struct {
	th     *material.Theme
	m      *model
	names  *names
	tabs   []widget.Clickable
	sel    int
	list   widget.List
	charts map[string]*chartState
	// forceHover puts every chart's pointer somewhere, for a headless shot.
	forceHover *hoverAt
}

func newUI(m *model, n *names) *ui {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	th.Palette = material.Palette{Bg: colBg, Fg: colText, ContrastBg: colAccent, ContrastFg: rgb(0xffffff)}
	th.TextSize = 13
	u := &ui{th: th, m: m, names: n, charts: map[string]*chartState{}}
	u.list.Axis = layout.Vertical
	return u
}

// frame is what the window draws, from a snapshot of the model taken under
// its lock: the client goroutine appends while the frame is drawn.
type frame struct {
	hello    string
	status   string
	lost     error
	sessions []storage.Session
	series   map[string][]point
}

func (u *ui) snapshot() frame {
	u.m.mu.Lock()
	defer u.m.mu.Unlock()
	f := frame{status: u.m.status, lost: u.m.lost, sessions: append([]storage.Session(nil), u.m.sessions...)}
	if u.m.client != nil {
		h := u.m.hello
		f.hello = fmt.Sprintf("SnmpLens %s · PID %d · protocol %d", h.Version, h.PID, h.Protocol)
	}
	if u.sel >= len(f.sessions) {
		u.sel = 0
	}
	if len(f.sessions) > 0 {
		// The slices are only ever appended to or re-sliced by the client, so
		// their headers, copied now, stay valid for this frame.
		f.series = map[string][]point{}
		for oid, ps := range u.m.series[f.sessions[u.sel].ID] {
			f.series[oid] = ps
		}
	}
	return f
}

func (u *ui) layout(gtx C) D {
	f := u.snapshot()
	for len(u.tabs) < len(f.sessions) {
		u.tabs = append(u.tabs, widget.Clickable{})
	}
	for i := range f.sessions {
		if u.tabs[i].Clicked(gtx) {
			u.sel = i
			f = u.snapshot()
		}
	}
	// paint.Fill would cover the whole window, title bar included: a Flex
	// child is not clipped to its own area.
	paint.FillShape(gtx.Ops, colBg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.header(gtx, f) }),
		layout.Rigid(func(gtx C) D { return u.tabBar(gtx, f) }),
		layout.Flexed(1, func(gtx C) D {
			if len(f.sessions) == 0 {
				return layout.Center.Layout(gtx, func(gtx C) D {
					msg := "No dashboard: no session was bound from a preset."
					if f.hello == "" {
						msg = "Connecting to the supervision…"
					}
					return u.label(gtx, 14, colMuted, msg, font.Normal, text.Middle)
				})
			}
			s := f.sessions[u.sel]
			return material.List(u.th, &u.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx C) D {
					return u.dashboard(gtx, s, f.series)
				})
			})
		}),
	)
}

func (u *ui) header(gtx C, f frame) D {
	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(10), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.label(gtx, 17, colText, "SnmpLens", font.SemiBold, text.Start) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					return u.label(gtx, 12, colMuted, "Dashboard — drawn with Gio, no webview", font.Normal, text.Start)
				})
			}),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(func(gtx C) D {
				dot, msg := colGood, "connected to "+f.hello
				switch {
				case f.lost != nil:
					dot, msg = colBad, "connection lost: "+f.lost.Error()
				case f.hello == "":
					dot, msg = colWarn, "connecting…"
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(8)
						paint.FillShape(gtx.Ops, dot, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
						return D{Size: image.Pt(d+gtx.Dp(6), d)}
					}),
					layout.Rigid(func(gtx C) D { return u.label(gtx, 12, colMuted, msg, font.Normal, text.Start) }),
				)
			}),
		)
	})
}

func (u *ui) tabBar(gtx C, f frame) D {
	dims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
		children := make([]layout.FlexChild, 0, len(f.sessions))
		for i, s := range f.sessions {
			children = append(children, layout.Rigid(func(gtx C) D {
				return u.tab(gtx, &u.tabs[i], i == u.sel, s)
			}))
		}
		return layout.Flex{}.Layout(gtx, children...)
	})
	// The line under the tabs.
	paint.FillShape(gtx.Ops, colBorder, clip.Rect{Min: image.Pt(0, dims.Size.Y-1), Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}.Op())
	return D{Size: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}
}

func (u *ui) tab(gtx C, click *widget.Clickable, active bool, s storage.Session) D {
	return click.Layout(gtx, func(gtx C) D {
		pointer.CursorPointer.Add(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(8), Bottom: unit.Dp(9)}.Layout(gtx, func(gtx C) D {
			name := s.Preset.Name
			if name == "" {
				name = s.Name
			}
			col := colMuted
			if active || click.Hovered() {
				col = colText
			}
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return u.label(gtx, 13, col, name, font.Medium, text.Start) }),
				layout.Rigid(func(gtx C) D {
					target := ""
					if len(s.Targets) > 0 {
						target = s.Targets[0]
					}
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
						return u.label(gtx, 11, colMuted, target, font.Normal, text.Start)
					})
				}),
			)
		})
		if active {
			h := gtx.Dp(2)
			paint.FillShape(gtx.Ops, colAccent, clip.Rect{Min: image.Pt(0, dims.Size.Y-h), Max: dims.Size}.Op())
		}
		return dims
	})
}

// label draws one line of text.
func (u *ui) label(gtx C, size unit.Sp, col color.NRGBA, s string, weight font.Weight, align text.Alignment) D {
	l := material.Label(u.th, size, s)
	l.Color = col
	l.MaxLines = 1
	l.Font.Weight = weight
	l.Alignment = align
	return l.Layout(gtx)
}

// labelAt draws one line of text in a box of the given width at (x, y).
func (u *ui) labelAt(gtx C, x, y, w int, size unit.Sp, col color.NRGBA, s string, weight font.Weight, align text.Alignment) D {
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(w, gtx.Dp(400))}
	if align != text.Start {
		// Centred or right-aligned text needs the whole width to align in;
		// text from the start measures itself, which a legend relies on.
		g.Constraints.Min.X = w
	}
	return u.label(g, size, col, s, weight, align)
}

// cell is a widget's place on the twelve-column grid, in cells.
type cell struct{ x, y, w, h int }

// place is the CSS grid's placement as the stylesheet asks for it: a widget the
// preset places goes where it says, the others to the first room in reading
// order.
func place(ws []preset.Widget) []cell {
	taken := map[[2]int]bool{}
	mark := func(c cell) {
		for y := c.y; y < c.y+c.h; y++ {
			for x := c.x; x < c.x+c.w; x++ {
				taken[[2]int{x, y}] = true
			}
		}
	}
	free := func(c cell) bool {
		for y := c.y; y < c.y+c.h; y++ {
			for x := c.x; x < c.x+c.w; x++ {
				if taken[[2]int{x, y}] {
					return false
				}
			}
		}
		return true
	}
	out := make([]cell, len(ws))
	placed := make([]bool, len(ws))
	for i, w := range ws {
		if w.Layout != nil && w.Layout.W > 0 {
			out[i] = cell{w.Layout.X, w.Layout.Y, w.Layout.W, w.Layout.Height()}
			placed[i] = true
			mark(out[i])
		}
	}
	for i, w := range ws {
		if placed[i] {
			continue
		}
		c := cell{w: 6, h: 1}
		if w.Kind == preset.KindChart {
			c.w = 12
		}
	search:
		for y := 0; ; y++ {
			for x := 0; x+c.w <= 12; x++ {
				if free(cell{x, y, c.w, c.h}) {
					c.x, c.y = x, y
					break search
				}
			}
		}
		out[i] = c
		mark(c)
	}
	return out
}

const (
	cardPad   = 10 // dp
	titleH    = 22 // dp
	minRowH   = 92 // dp
	gridGap   = 12 // dp
	cellMinW  = 66 // dp
	cellH     = 40 // dp
	cellGap   = 6  // dp
	chartH    = 190
	statusH   = 52
	valueLine = 22
)

// natural is the height a widget's content needs at a width, in pixels: rows
// size themselves to their content, the preset's h being a minimum.
func (u *ui) natural(gtx C, w preset.Widget, width int) int {
	inner := width - 2*gtx.Dp(cardPad)
	head := gtx.Dp(cardPad*2 + titleH)
	switch w.Kind {
	case preset.KindValue, preset.KindRate:
		if len(w.OIDs) == 1 {
			return head + gtx.Dp(46)
		}
		return head + len(w.OIDs)*gtx.Dp(valueLine)
	case preset.KindStatus:
		return head + len(w.OIDs)*(gtx.Dp(statusH)+gtx.Dp(cellGap))
	case preset.KindGrid:
		per := max(1, (inner+gtx.Dp(cellGap))/(gtx.Dp(cellMinW)+gtx.Dp(cellGap)))
		rows := (len(w.OIDs) + per - 1) / per
		return head + rows*gtx.Dp(cellH) + max(0, rows-1)*gtx.Dp(cellGap)
	case preset.KindChart:
		return head + gtx.Dp(chartH)
	case preset.KindMap:
		aspect := 4.0 / 3
		if w.Map != nil {
			aspect = w.Map.AspectOr()
		}
		return head + int(float64(inner)/aspect)
	}
	return head + gtx.Dp(40)
}

func (u *ui) dashboard(gtx C, s storage.Session, series map[string][]point) D {
	ws := s.Preset.Widgets
	cells := place(ws)
	W := gtx.Constraints.Max.X
	gap := gtx.Dp(gridGap)
	colW := float64(W-11*gap) / 12
	widthOf := func(c cell) int { return int(math.Round(colW*float64(c.w))) + (c.w-1)*gap }

	rows := 0
	for _, c := range cells {
		rows = max(rows, c.y+c.h)
	}
	rowH := make([]int, rows)
	for i := range rowH {
		rowH[i] = gtx.Dp(minRowH)
	}
	// One-row widgets first, then taller ones grow their last row if what
	// they span is not enough — roughly what a CSS grid's auto rows do.
	order := make([]int, len(ws))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return cells[order[a]].h < cells[order[b]].h })
	for _, i := range order {
		c := cells[i]
		need := u.natural(gtx, ws[i], widthOf(c))
		have := (c.h - 1) * gap
		for r := c.y; r < c.y+c.h; r++ {
			have += rowH[r]
		}
		if need > have {
			rowH[c.y+c.h-1] += need - have
		}
	}
	tops := make([]int, rows+1)
	for r := 0; r < rows; r++ {
		tops[r+1] = tops[r] + rowH[r] + gap
	}

	for i, w := range ws {
		c := cells[i]
		x := int(math.Round(float64(c.x) * (colW + float64(gap))))
		y := tops[c.y]
		h := tops[c.y+c.h] - gap - y
		stack := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(widthOf(c), h))
		u.card(g, fmt.Sprintf("%s/%d", s.ID, i), w, s, series)
		stack.Pop()
	}
	return D{Size: image.Pt(W, max(0, tops[rows]-gap))}
}

func (u *ui) card(gtx C, key string, w preset.Widget, s storage.Session, series map[string][]point) {
	size := gtx.Constraints.Min
	rr := clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6))
	paint.FillShape(gtx.Ops, colCard, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, colBorder, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())

	pad := gtx.Dp(cardPad)
	inner := image.Pt(size.X-2*pad, size.Y-2*pad-gtx.Dp(titleH))
	u.labelAt(gtx, pad, pad, inner.X, 12, colMuted, strings.ToUpper(w.Title), font.SemiBold, text.Start)

	defer op.Offset(image.Pt(pad, pad+gtx.Dp(titleH))).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Exact(inner)
	switch w.Kind {
	case preset.KindValue, preset.KindRate:
		u.values(g, w, series)
	case preset.KindStatus:
		u.statuses(g, w, series)
	case preset.KindGrid:
		u.grid(g, w, series)
	case preset.KindChart:
		st := u.charts[key]
		if st == nil {
			st = &chartState{}
			u.charts[key] = st
		}
		u.chart(g, st, w, s, series)
	case preset.KindMap:
		u.drawMap(g, w, series)
	default:
		u.labelAt(g, 0, 0, inner.X, 12, colMuted, "This prototype does not draw “"+w.Kind+"”.", font.Normal, text.Start)
	}
}

// reading is what a value or rate tile shows for one OID.
func (u *ui) reading(w preset.Widget, oid string, series map[string][]point) (string, color.NRGBA) {
	p := latest(series, oid)
	if p == nil {
		return "—", colMuted
	}
	if p.err != "" {
		return p.err, colBad
	}
	obj, _ := u.names.of(oid)
	if w.Kind == preset.KindRate {
		if p.rate == nil {
			return "—", colMuted
		}
		return formatter(obj, p.typ, w.Unit, true)(*p.rate), colText
	}
	if p.value == nil {
		return "—", colMuted
	}
	return formatter(obj, p.typ, w.Unit, false)(*p.value), colText
}

func (u *ui) values(gtx C, w preset.Widget, series map[string][]point) {
	width := gtx.Constraints.Max.X
	if len(w.OIDs) == 1 {
		v, col := u.reading(w, w.OIDs[0], series)
		u.labelAt(gtx, 0, 0, width, 26, col, v, font.SemiBold, text.Start)
		u.labelAt(gtx, 0, gtx.Dp(32), width, 11, colMuted, u.names.label(w, w.OIDs[0]), font.Normal, text.Start)
		return
	}
	for i, oid := range w.OIDs {
		y := i * gtx.Dp(valueLine)
		v, col := u.reading(w, oid, series)
		u.labelAt(gtx, 0, y, width*6/10, 12, colMuted, u.names.label(w, oid), font.Normal, text.Start)
		u.labelAt(gtx, width*6/10, y, width*4/10, 13, col, v, font.SemiBold, text.End)
	}
}

func (u *ui) statuses(gtx C, w preset.Widget, series map[string][]point) {
	width := gtx.Constraints.Max.X
	for i, oid := range w.OIDs {
		y := i * (gtx.Dp(statusH) + gtx.Dp(cellGap))
		word, kind := stateOf(latest(series, oid), w.Labels)
		u.stateCell(gtx, image.Rect(0, y, width, y+gtx.Dp(statusH)), u.names.label(w, oid), word, kind, 18)
	}
}

func (u *ui) grid(gtx C, w preset.Widget, series map[string][]point) {
	width := gtx.Constraints.Max.X
	gap := gtx.Dp(cellGap)
	per := max(1, (width+gap)/(gtx.Dp(cellMinW)+gap))
	cw := (width - (per-1)*gap) / per
	for i, oid := range w.OIDs {
		x := (i % per) * (cw + gap)
		y := (i / per) * (gtx.Dp(cellH) + gap)
		name := shortPort(w.OIDLabels[oid])
		if name == "" {
			name = instanceOf(oid)
		}
		word, kind := stateOf(latest(series, oid), w.Labels)
		u.stateCell(gtx, image.Rect(x, y, x+cw, y+gtx.Dp(cellH)), name, word, kind, 12)
	}
}

// stateCell is StatusTile's cell: the colour on the left border only, "a
// wall of forty-eight filled cells is a wall of colour, and the one that is
// down has to be the thing you see".
func (u *ui) stateCell(gtx C, r image.Rectangle, name, word string, kind stateKind, size unit.Sp) {
	rr := clip.UniformRRect(r, gtx.Dp(3))
	bg := colCell
	if kind == stateBad {
		bg = rgb(0x3a2523)
	}
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, kindColour(kind), clip.Rect{Min: r.Min, Max: image.Pt(r.Min.X+gtx.Dp(3), r.Max.Y)}.Op())
	pad := gtx.Dp(7)
	w := r.Dx() - pad - gtx.Dp(4)
	u.labelAt(gtx, r.Min.X+pad, r.Min.Y+gtx.Dp(3), w, 10, colMuted, name, font.Normal, text.Start)
	col := colText
	if kind == stateFailed {
		col = colBad
	}
	u.labelAt(gtx, r.Min.X+pad, r.Max.Y-gtx.Dp(4)-gtx.Sp(size)-gtx.Dp(3), w, size, col, word, font.Medium, text.Start)
}

// drawMap draws a map widget's shapes, placed in percentages of a box of the
// drawing's own aspect, coloured as the cells are.
func (u *ui) drawMap(gtx C, w preset.Widget, series map[string][]point) {
	if w.Map == nil {
		return
	}
	width := gtx.Constraints.Max.X
	height := int(float64(width) / w.Map.AspectOr())
	if height > gtx.Constraints.Max.Y {
		height = gtx.Constraints.Max.Y
	}
	px := func(xp, yp float64) image.Point {
		return image.Pt(int(xp/100*float64(width)), int(yp/100*float64(height)))
	}
	paint.FillShape(gtx.Ops, rgb(0x242424), clip.UniformRRect(image.Rect(0, 0, width, height), gtx.Dp(4)).Op(gtx.Ops))
	for _, sh := range w.Map.Shapes {
		var kind stateKind = -1
		if sh.OID != "" {
			_, kind = stateOf(latest(series, sh.OID), w.Labels)
		}
		switch sh.Type {
		case "rect":
			r := image.Rectangle{Min: px(sh.X, sh.Y), Max: px(sh.X+sh.W, sh.Y+sh.H)}
			rr := clip.UniformRRect(r, gtx.Dp(2))
			fill := colCell
			if kind >= 0 {
				fill = alpha(kindColour(kind), 0x70)
			}
			paint.FillShape(gtx.Ops, fill, rr.Op(gtx.Ops))
			border := colBorder
			if kind >= 0 {
				border = kindColour(kind)
			}
			paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
			if sh.Text != "" {
				u.labelAt(gtx, r.Min.X, r.Min.Y+(r.Dy()-gtx.Sp(10))/2-gtx.Dp(2), r.Dx(), 10, colText, sh.Text, font.Medium, text.Middle)
			}
		case "line":
			var p clip.Path
			p.Begin(gtx.Ops)
			a, b := px(sh.X, sh.Y), px(sh.X2, sh.Y2)
			p.MoveTo(layoutPt(a))
			p.LineTo(layoutPt(b))
			col := colMuted
			if kind >= 0 {
				col = kindColour(kind)
			}
			paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(2))}.Op())
		case "dot":
			c := px(sh.X, sh.Y)
			r := gtx.Dp(6)
			col := colMuted
			if kind >= 0 {
				col = kindColour(kind)
			}
			paint.FillShape(gtx.Ops, col, clip.Ellipse{Min: c.Sub(image.Pt(r, r)), Max: c.Add(image.Pt(r, r))}.Op(gtx.Ops))
		case "label":
			c := px(sh.X, sh.Y)
			bw := gtx.Dp(260)
			u.labelAt(gtx, c.X-bw/2, c.Y-gtx.Sp(11)/2-gtx.Dp(2), bw, 11, colMuted, sh.Text, font.Normal, text.Middle)
		}
	}
}
