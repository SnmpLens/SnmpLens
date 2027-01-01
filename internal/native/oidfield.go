package native

import (
	"cmp"
	"image"
	"image/color"
	"slices"
	"strings"
	"sync/atomic"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/theme"
)

// The field of an operation's OID, and what it proposes under it (oidhints.go).

// oidField is what is proposed, for the operation chosen.
type oidField struct {
	open  bool
	typed oidTyped
	at    *mib.Node // what all of it is directly below, nil for a name
	list  []oidHints
	// none is a name no loaded MIB has; asked counts the texts typed, for what reads the
	// descriptions to know that it is still waited for.
	none  string
	asked atomic.Int64
	// hot is the one the arrows are on, -1 for none; shows asks for it to be in sight.
	hot     int
	shows   bool
	focused bool
	put     string // what SnmpLens itself wrote in the field, which nobody typed
	rows    []*widget.Clickable
	sources widget.Clickable
	outside int
	scroll  layout.List
	offer   kit.Offer
}

// hintSaid is what the list is on, in a sentence, and "" while it is on nothing.
func (u *ui) hintSaid() string {
	h := &u.ops.hints
	if !h.open {
		return ""
	}
	if h.none != "" {
		return u.tr.T("native.hints.none", "name", h.none)
	}
	at, all := h.hot, len(h.flat())
	for _, g := range h.list {
		if at >= 0 && at < len(g.hints) {
			title := u.tr.T(g.title)
			if h.at != nil {
				title = u.tr.T(g.title, "name", h.at.Name)
			}
			return u.tr.T("native.hints.on", "name", g.hints[at].n.Name, "group", title, "at", h.hot+1, "count", all)
		}
		at -= len(g.hints)
	}
	return ""
}

func (h *oidField) flat() []oidHint {
	var out []oidHint
	for _, g := range h.list {
		out = append(out, g.hints...)
	}
	return out
}

func (h *oidField) row(i int) *widget.Clickable {
	for len(h.rows) <= i {
		h.rows = append(h.rows, new(widget.Clickable))
	}
	return h.rows[i]
}

// pressed says that the pointer is on something of the list, which takes the keyboard from
// the field as it is pressed, before it is let go of.
func (h *oidField) pressed(gtx C) bool {
	return h.sources.Pressed() || gtx.Focused(&h.sources) || slices.ContainsFunc(h.rows, func(c *widget.Clickable) bool { return c.Pressed() || gtx.Focused(c) })
}

// shut closes the list, and lets go of whatever was still being read for it.
func (h *oidField) shut() {
	h.open = false
	h.asked.Add(1)
}

// hintsUpdate reads the keys that are the list's while it is open, and is called before the
// field reads its own.
func (u *ui) hintsUpdate(gtx C) {
	h, ed := &u.ops.hints, &u.ops.oid[u.ops.tab.Selected]
	for i, x := range h.flat() {
		if h.row(i).Clicked(gtx) {
			u.takeHint(gtx, x)
			return
		}
	}
	if h.sources.Clicked(gtx) {
		on := true
		u.openInLibrary("", h.none, "", &on)
		h.shut()
	}
	was := h.focused
	if h.focused = gtx.Focused(ed); !h.focused {
		if h.open && !h.pressed(gtx) {
			h.shut()
		}
		return
	}
	if !was && strings.TrimSpace(ed.Text()) == "" {
		u.propose(ed)
	}
	for {
		filters := []event.Filter{key.Filter{Focus: ed, Name: key.NameDownArrow}}
		if h.open {
			for _, name := range []key.Name{key.NameUpArrow, key.NameTab, key.NameReturn, key.NameEnter, key.NameEscape} {
				if h.hot < 0 && (name == key.NameReturn || name == key.NameEnter) {
					continue // what is typed is asked for as it is
				}
				filters = append(filters, key.Filter{Focus: ed, Name: name})
			}
		}
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			u.hintKey(gtx, ed, e.Name)
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &h.outside, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok && h.open {
			h.shut()
		}
	}
}

func (u *ui) hintKey(gtx C, ed *widget.Editor, name key.Name) {
	h := &u.ops.hints
	if !h.open {
		if name == key.NameDownArrow {
			u.propose(ed)
		}
		return
	}
	all := h.flat()
	switch name {
	case key.NameEscape:
		h.shut()
	case key.NameDownArrow:
		if len(all) > 0 {
			h.hot, h.shows = (h.hot+1)%len(all), true
		}
	case key.NameUpArrow:
		if h.shows = true; h.hot < 0 {
			h.hot = 0
		}
		if len(all) > 0 {
			h.hot = (h.hot + len(all) - 1) % len(all)
		}
	case key.NameTab:
		if len(all) == 0 {
			h.shut()
			return
		}
		x := all[max(h.hot, 0)]
		if x.oid != "" || leaf(x.n) || len(x.n.Children) == 0 {
			u.takeHint(gtx, x)
			return
		}
		// Into the branch: its OID, and what is below it.
		h.replaceTyped(ed, x.n.Oid+".")
		u.propose(ed)
	default:
		if h.hot >= 0 && h.hot < len(all) {
			u.takeHint(gtx, all[h.hot])
		}
	}
}

func (h *oidField) replaceTyped(ed *widget.Editor, text string) {
	ed.SetCaret(h.typed.from, h.typed.to)
	ed.Insert(text)
	h.put = ed.Text()
}

// propose looks for what the field may mean, where its caret is.
func (u *ui) propose(ed *widget.Editor) {
	o := &u.ops
	h, k := &o.hints, o.tab.Selected
	caret, _ := ed.Selection()
	h.typed = typedAt(ed.Text(), caret)
	h.at, h.list, h.none, h.hot, h.shows = nil, nil, "", -1, false
	h.scroll.Position = layout.Position{}
	asked := h.asked.Add(1)
	if h.typed.text == "" {
		if h.typed.alone {
			h.list = u.hintsUsed(k)
		}
		h.open = len(h.list) > 0
		return
	}
	h.at, h.list = u.mib.hintsFor(h.typed.text, k)
	h.open = len(h.list) > 0
	// A whole OID is asked for as it is, unless an arrow chooses; a name cannot be.
	if h.open && !app.IsOID(h.typed.text) {
		h.hot = 0
	}
	if h.at != nil || byFigures(h.typed.text) || len(u.mib.whole) == 0 {
		return
	}
	_, name := scopeOf(h.typed.text)
	if !readsDescriptions(h.typed.text, h.list) {
		if len(h.list) == 0 && len(name) >= hintsWord {
			h.none, h.open = h.typed.text, true
		}
		return
	}
	names, text := u.mib.hintNames(), h.typed.text
	go func() {
		said, whole := describedAs(names, text, k, func() bool { return h.asked.Load() == asked })
		if !whole {
			return
		}
		u.m.post(func() {
			if h.asked.Load() != asked {
				return
			}
			if len(said.hints) > 0 {
				if h.list = append(h.list, said); h.hot < 0 {
					h.hot = 0
				}
			} else if len(h.list) == 0 {
				h.none = text
			}
			h.open = true
		})
	}()
}

// takeHint has the field hold the OID of what was chosen, and the tree go to it.
func (u *ui) takeHint(gtx C, x oidHint) {
	o := &u.ops
	h, k := &o.hints, o.tab.Selected
	typed := h.typed
	h.shut()
	u.mib.choose(x.n, true)
	if !typed.alone {
		// Several are asked for: this one takes the place of what was typed.
		oid := x.oid
		if oid == "" {
			oid = instanced(x.n, k, "0")
		}
		h.replaceTyped(&o.oid[k], oid)
		return
	}
	// Alone, it fills the form as a click in the tree does: a table under GET is walked.
	o.oid[k].SetText(o.filled[k])
	u.follow(u.mib.sel)
	if k != opGet || x.n.MibType != "Table" && x.n.MibType != "Row" {
		o.tab.Selected = k
	}
	k = o.tab.Selected
	o.fill(k, cmp.Or(x.oid, instanced(x.n, k, o.inst)))
	ed := &o.oid[k]
	ed.SetCaret(ed.Len(), ed.Len())
	if x.oid == "" && u.asksInstance() {
		// Which row of the table is all that is left to say.
		o.instance.SetCaret(0, o.instance.Len())
		ed = &o.instance
	}
	gtx.Execute(key.FocusCmd{Tag: ed})
}

// instanced is n's OID as operation k is asked of it: what reads one object names the
// instance too, what reads below one does not.
func instanced(n *mib.Node, k int, inst string) string {
	if k == opGet || k == opSet || k == opGetNext {
		return withInstance(n, inst)
	}
	return n.Oid
}

// inFigures has the field of operation k hold OIDs where it holds names, as they are sent.
// It says false when the loaded MIBs do not have one of them, or when what was named is
// another object than the one the form of a SET is for, which is then to be looked at.
func (u *ui) inFigures(k int) bool {
	o := &u.ops
	names := app.SplitOIDs(o.oid[k].Text())
	if !slices.ContainsFunc(names, func(s string) bool { return s != "" && !byFigures(strings.TrimPrefix(s, ".")) }) {
		return true
	}
	o.hints.shut()
	was := o.node
	for i, name := range names {
		if byFigures(strings.TrimPrefix(name, ".")) {
			continue
		}
		oid, n, ok := u.oidNamed(name, k)
		if !ok {
			u.m.tell(message{key: "native.hints.none", args: []any{"name", name}}, kit.StateBad)
			return false
		}
		if names[i] = oid; len(names) == 1 {
			u.mib.choose(n, true)
			o.oid[k].SetText(o.filled[k])
			u.follow(u.mib.sel)
			o.tab.Selected = k
		}
	}
	o.fill(k, strings.Join(names, ", "))
	return k != opSet || o.node == was
}

// oidEntry is the field, with what it proposes over the page.
func (u *ui) oidEntry(k int) layout.Widget {
	o := &u.ops
	return func(gtx C) D {
		field := u.th.Field(&o.oid[k], u.opPlaceholder(k)).Code().Tall()
		if !o.hints.open && gtx.Constraints.Max.X >= gtx.Dp(namedWidth) {
			field = field.Saying(u.mib.nameOfOID(o.oid[k].Text()))
		}
		room := gtx.Constraints.Max
		dims := field.Layout(gtx)
		if o.hints.open {
			m := op.Record(gtx.Ops)
			u.hintList(gtx, dims.Size, room.Y)
			op.Defer(gtx.Ops, m.Stop())
		}
		return dims
	}
}

const (
	namedWidth  = 380 // from which the field has room for the name of its OID, in dp
	hintsWidth  = 520 // the least the list is wide
	hintsHeight = 520 // and the most it is high
)

// hintList is drawn under the field, over the page, which stays within reach: a click beside
// it closes it and does what it was for.
func (u *ui) hintList(gtx C, field image.Point, room int) {
	h := &u.ops.hints
	th, c := u.th, u.th.C
	far := 1 << 20
	pass := pointer.PassOp{}.Push(gtx.Ops)
	for _, r := range []image.Rectangle{image.Rect(-far, -far, far, 0), image.Rect(-far, field.Y, far, far), image.Rect(-far, 0, 0, field.Y), image.Rect(field.X, 0, far, field.Y)} {
		area := clip.Rect(r).Push(gtx.Ops)
		event.Op(gtx.Ops, &h.outside)
		area.Pop()
	}
	pass.Pop()

	rows, at := u.hintRows()
	wide := max(field.X, min(gtx.Dp(hintsWidth), th.Window().X-gtx.Dp(40)))
	gap := gtx.Dp(3)
	high := min(gtx.Dp(hintsHeight), max(room-field.Y-gap, gtx.Dp(160)))
	if h.shows && h.hot >= 0 && h.hot < len(at) {
		h.shows = false
		showRow(&h.scroll, at[h.hot])
	}
	gtx.Constraints = layout.Constraints{Min: image.Pt(wide, 0), Max: image.Pt(wide, high)}
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(4).Layout(gtx, func(gtx C) D {
		foot := th.Label(11, c.Muted, u.tr.T("native.hints.keys"))
		h.scroll.Axis = layout.Vertical
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.Y = 0
				return h.scroll.Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
			}),
			layout.Rigid(func(gtx C) D { return layout.Inset{Top: 4}.Layout(gtx, th.Rule) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 10, Right: 10, Top: 6, Bottom: 4}.Layout(gtx, foot.Layout)
			}))
	})
	call := m.Stop()
	defer op.Offset(image.Pt(min(0, field.X-wide), field.Y+gap)).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Wash(kit.RGB(0), 0.18), r.Add(image.Pt(0, gtx.Dp(3))), gtx.Dp(6))
	kit.Fill(gtx, c.Card, r, gtx.Dp(6))
	kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, h)
	area.Pop()
	call.Add(gtx.Ops)
}

// showRow scrolls a list as little as it takes for row i to be in sight, its group's title
// with it when it is the first.
func showRow(l *layout.List, i int) {
	p := &l.Position
	switch {
	case i <= p.First:
		p.First, p.Offset = max(i-1, 0), 0
	case p.Count > 1 && i >= p.First+p.Count-1:
		p.First, p.Offset = i-p.Count+2, 0
	}
}

// hintRows are the list's rows, and which of them each object proposed is.
func (u *ui) hintRows() (rows []layout.Widget, at []int) {
	h := &u.ops.hints
	th, tr := u.th, u.tr
	c := th.C
	if h.at != nil {
		rows = append(rows, u.hintPath)
	}
	if h.none != "" {
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Left: 10, Right: 10, Top: 9, Bottom: 6}.Layout(gtx, th.Label(13, c.Text, tr.T("native.hints.none", "name", h.none)).Wrapped(2).Layout)
		}, func(gtx C) D {
			return layout.Inset{Left: 6, Right: 10, Bottom: 4}.Layout(gtx, th.Button(&h.sources, kit.Ghost, tr.T("native.hints.lookSources")).WithIcon("package").Layout)
		})
	}
	for _, g := range h.list {
		if title := g.title; h.at == nil {
			rows = append(rows, func(gtx C) D {
				said := tr.T(title)
				if g.more > 0 {
					said += "  ·  " + tr.T("native.hints.more", "count", g.more)
				}
				return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 3}.Layout(gtx, th.Label(11, c.Muted, said).Bold().Layout)
			})
		}
		for _, x := range g.hints {
			i := len(at)
			at = append(at, len(rows))
			rows = append(rows, func(gtx C) D { return u.hintRow(gtx, x, h.row(i), i == h.hot) })
		}
		if h.at != nil && g.more > 0 {
			rows = append(rows, func(gtx C) D {
				return layout.Inset{Left: 10, Right: 10, Top: 4, Bottom: 4}.Layout(gtx, th.Label(11, c.Muted, tr.T("native.hints.more", "count", g.more)).Layout)
			})
		}
	}
	return rows, at
}

// hintPath is where what is typed is, from the root.
func (u *ui) hintPath(gtx C) D {
	th, c := u.th, u.th.C
	var ws []func(C) D
	path := u.mib.ancestry(u.ops.hints.at)
	for i, n := range path {
		if i == len(path)-1 {
			ws = append(ws, th.Label(12, c.Text, n.Name).Layout)
			break
		}
		ws = append(ws, th.Label(12, c.Muted, n.Name).Layout, th.Label(12, c.Muted, "›").Layout)
	}
	return layout.Inset{Left: 10, Right: 10, Top: 7, Bottom: 5}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 5, ws...) })
}

// hintRow is an object: what it is, its figure below its parent, its name with what was
// typed of it, its module, the beginning of its description, its OID.
func (u *ui) hintRow(gtx C, x oidHint, click *widget.Clickable, hot bool) D {
	th, c := u.th, u.th.C
	n := x.n
	return click.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 10, Right: 10, Top: th.Pad(5), Bottom: th.Pad(5)}.Layout(gtx, func(gtx C) D {
			var name []layout.FlexChild
			put := func(s string, col color.NRGBA, bold bool) {
				l := th.Label(13, col, s)
				if bold {
					l = l.Bold()
				}
				if s != "" {
					name = append(name, layout.Rigid(l.Layout))
				}
			}
			put(n.Name[:x.from], c.Text, false)
			put(n.Name[x.from:x.to], c.Accent, true)
			put(n.Name[x.to:], c.Text, false)
			module := ""
			if len(n.Modules) > 0 {
				module = n.Modules[0]
			}
			glyph, hue := rowIcon(n, false)
			gap := func(w unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: w}.Layout) }
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 14, c.Hue(hue)) }), gap(8),
				layout.Rigid(func(gtx C) D {
					if x.arc == "" {
						return D{}
					}
					gtx.Constraints.Min.X = gtx.Dp(34)
					return th.Code(13, c.OID, x.arc).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D { return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, name...) }), gap(10),
				layout.Rigid(th.Label(11, c.Muted, module).Layout), gap(12),
				layout.Flexed(1, th.Label(12, c.Muted, firstWords(n.Description)).Layout), gap(12),
				layout.Rigid(th.Code(12, c.OID, cmp.Or(x.oid, n.Oid)).Layout))
		})
		call := m.Stop()
		switch r := (image.Rectangle{Max: dims.Size}); {
		case hot:
			kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.22), r, gtx.Dp(4))
		case click.Hovered():
			kit.Fill(gtx, c.Hover(), r, gtx.Dp(4))
		}
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// firstWords is the beginning of a description on one line: a MIB's is broken where its
// author's screen ended, and may be pages long.
func firstWords(s string) string {
	if len(s) > 400 {
		s = strings.ToValidUTF8(s[:400], "")
	}
	return strings.Join(strings.Fields(s), " ")
}

// opFill is what is behind an operation's name where it is the one chosen: the colour the
// history has for it, as much darker or lighter as it takes for the name to be read on it.
func (u *ui) opFill(name string) color.NRGBA {
	col, on := opColours[name], u.th.C.OnFill
	rgb := func(c color.NRGBA) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }
	away := kit.RGB(0xffffff)
	if theme.Contrast(rgb(on), 0) > theme.Contrast(rgb(on), 0xffffff) {
		away = kit.RGB(0)
	}
	for f := 1.0; f > 0.05; f -= 0.05 {
		if m := kit.Mix(col, away, f); theme.Contrast(rgb(on), rgb(m)) >= theme.TextRatio {
			return m
		}
	}
	return u.th.C.Fill
}
