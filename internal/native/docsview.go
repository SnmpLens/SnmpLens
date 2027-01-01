package native

import (
	"image"
	"slices"
	"strings"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/guide"
)

// docsPage is a page as it is drawn: made once, when it is opened.
type docsPage struct {
	of    *guide.Page
	items []docsItem
	// heads is the item each section begins at.
	heads map[*guide.Section]int
	links []*docsLink
	codes []*docsCode
}

type docsItemKind int

const (
	docsHead docsItemKind = iota
	docsBlock
	docsLive
	docsFoot
)

type docsItem struct {
	kind docsItemKind
	sec  *guide.Section
	b    *guide.Block
	// part is what the item is of its frame, when it is in one.
	part  int
	spans []kit.Span
	rows  [][][]kit.Span
	code  *docsCode
	// close says that it follows an item of the same list.
	close bool
}

// What an item is of a frame.
const (
	docsBare = iota
	docsWhole
	docsTop
	docsMiddle
	docsBottom
)

type docsLink struct {
	click widget.Clickable
	span  guide.Span
}

type docsCode struct {
	copy widget.Clickable
	text string
}

// at is the section an item is in.
func (p *docsPage) at(i int) *guide.Section {
	if len(p.items) == 0 {
		return nil
	}
	return p.items[min(max(i, 0), len(p.items)-1)].sec
}

// build makes the page shown ready to be drawn.
func (d *docsWindow) build(u *ui) {
	if d.at.page == nil || d.page.of == d.at.page {
		return
	}
	p := docsPage{of: d.at.page, heads: map[*guide.Section]int{}}
	spans := func(from []guide.Span) []kit.Span {
		out := make([]kit.Span, 0, len(from))
		for _, s := range from {
			k := kit.Span{Text: s.Text, Bold: s.Bold, Code: s.Code, Key: s.Key}
			if s.Go != "" && placeNamed(s.Go) != nil || s.Link != "" {
				l := &docsLink{span: s}
				if placeNamed(s.Go) == nil {
					l.span.Go = ""
				}
				p.links = append(p.links, l)
				k.Click = &l.click
				k.Out = l.span.Go != ""
				if k.Click != nil && l.span.Go == "" {
					_, outside := d.book.Follow(d.at.page, s.Link)
					k.Out = outside != ""
				}
			}
			out = append(out, k)
		}
		return out
	}
	for _, s := range d.at.page.Sections {
		p.heads[s] = len(p.items)
		p.items = append(p.items, docsItem{kind: docsHead, sec: s})
		if s.For != "" && placeNamed(s.For) != nil {
			p.links = append(p.links, &docsLink{span: guide.Span{Go: s.For}})
		}
		if s.Here != "" {
			p.items = append(p.items, docsItem{kind: docsLive, sec: s})
		}
		for i := range s.Blocks {
			b := &s.Blocks[i]
			it := docsItem{kind: docsBlock, sec: s, b: b, spans: spans(b.Spans)}
			it.close = i > 0 && b.Kind == guide.Item && s.Blocks[i-1].Kind == guide.Item
			if b.Box != 0 {
				above, below := i > 0 && s.Blocks[i-1].Box == b.Box, i+1 < len(s.Blocks) && s.Blocks[i+1].Box == b.Box
				switch {
				case above && below:
					it.part = docsMiddle
				case above:
					it.part = docsBottom
				case below:
					it.part = docsTop
				default:
					it.part = docsWhole
				}
			}
			for _, r := range b.Rows {
				row := make([][]kit.Span, len(r))
				for j, cell := range r {
					row[j] = spans(cell)
				}
				it.rows = append(it.rows, row)
			}
			if b.Kind == guide.Code {
				it.code = &docsCode{text: b.Code}
				p.codes = append(p.codes, it.code)
			}
			p.items = append(p.items, it)
		}
	}
	p.items = append(p.items, docsItem{kind: docsFoot, sec: d.at.page.Sections[len(d.at.page.Sections)-1]})
	d.page = p
}

// goOf is the link to the place a section is about.
func (p *docsPage) goOf(s *guide.Section) *docsLink {
	i := slices.IndexFunc(p.links, func(l *docsLink) bool { return l.span.Go == s.For && l.span.Text == "" })
	if i < 0 || s.For == "" {
		return nil
	}
	return p.links[i]
}

// docsBody is the window under its title.
func (u *ui) docsBody(gtx C) D {
	d, th := &u.docs, u.th
	size := gtx.Constraints.Max
	shape := docsShapeOf(gtx.Metric.PxToDp(size.X))
	u.docsUpdate(gtx, shape)
	pad := unit.Dp(16)
	if shape == docsGuide {
		pad = 10
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: pad, Right: pad, Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D { return u.docsBar(gtx, shape) })
		}),
		layout.Rigid(th.Rule),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			switch {
			case d.failed != "":
				return layout.UniformInset(pad).Layout(gtx, u.note(d.failed, true))
			case d.book == nil:
				return layout.UniformInset(pad).Layout(gtx, th.Label(13, th.C.Muted, u.tr.T("native.docs.reading")).Layout)
			}
			side := layout.Widget(nil)
			switch {
			case d.query != "":
				side = u.docsResults
			case shape == docsBook || d.aside:
				side = u.docsContents
			}
			if side == nil {
				return u.docsMain(gtx)
			}
			if shape == docsGuide {
				return side(gtx)
			}
			width := gtx.Dp(272)
			if d.query != "" {
				width = min(gtx.Dp(360), size.X/2)
			}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(width, gtx.Constraints.Max.Y))
					paint.FillShape(gtx.Ops, th.C.Card, clip.Rect{Max: gtx.Constraints.Max}.Op())
					return side(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					r := image.Rect(0, 0, gtx.Dp(1), gtx.Constraints.Max.Y)
					paint.FillShape(gtx.Ops, th.C.Border, clip.Rect(r).Op())
					return D{Size: r.Max}
				}),
				layout.Flexed(1, u.docsMain))
		}))
	return D{Size: size}
}

// docsBar has the arrows, what is looked for, and whether the pages follow the person.
func (u *ui) docsBar(gtx C, shape docsShape) D {
	d, th, tr := &u.docs, u.th, u.tr
	children := []layout.FlexChild{}
	add := func(w layout.Widget) {
		children = append(children, layout.Rigid(w), layout.Rigid(layout.Spacer{Width: 4}.Layout))
	}
	if shape != docsBook {
		add(u.tipped(&d.menuTip, tr.T("native.docs.contents"), th.IconButton(&d.menu, "book-marked").On(d.aside && d.query == "").Layout))
	}
	add(u.tipped(&d.backTip, tr.T("native.docs.back"), th.IconButton(&d.goBack, "chevron-left").Off(len(d.back) == 0 && d.answer == 0).Layout))
	add(u.tipped(&d.aheadTip, tr.T("native.docs.ahead"), th.IconButton(&d.goAhead, "chevron-right").Off(len(d.ahead) == 0).Layout))
	children = append(children,
		layout.Flexed(1, func(gtx C) D {
			if shape == docsBook {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(560))
			}
			return th.Field(&d.find, tr.T("native.docs.search")).WithIcon("search").Layout(gtx)
		}),
		layout.Rigid(func(gtx C) D {
			if d.find.Len() == 0 {
				return D{}
			}
			return u.called("native.heard.clear", th.IconButton(&d.clear, "x").Layout)(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			if d.over {
				return D{} // there is nowhere to follow them to: SnmpLens is under it
			}
			said := tr.T("native.docs.follow")
			if shape == docsGuide {
				said = tr.T("native.docs.followShort")
			}
			return th.Tip(&d.followTip, tr.T("native.docs.followHint")).Layout(gtx, th.Checkbox(&d.follow, said).Layout)
		}))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// tipped is a button with what it does said under the pointer.
func (u *ui) tipped(t *kit.Tip, says string, w layout.Widget) layout.Widget {
	return func(gtx C) D { return u.th.Tip(t, says).Layout(gtx, w) }
}

// docsContents are the pages by their groups, with the parts of the one open.
func (u *ui) docsContents(gtx C) D {
	d, th, c := &u.docs, u.th, u.th.C
	type row struct {
		group string
		page  *guide.Page
		sec   *guide.Section
	}
	rows := []row{{}}
	for _, g := range d.book.Groups {
		rows = append(rows, row{group: g.Name})
		for _, p := range g.Pages {
			rows = append(rows, row{page: p})
			if p == d.at.page && d.answer == 0 {
				for _, s := range p.Sections {
					if s.Level == 2 {
						rows = append(rows, row{sec: s})
					}
				}
			}
		}
	}
	if d.shown != d.at.page {
		d.shown = d.at.page
		for i, r := range rows {
			if p := &d.contents.Position; r.page == d.at.page && r.page != nil && (i < p.First || i >= p.First+p.Count-2) {
				*p = layout.Position{First: max(i-1, 0), BeforeEnd: true}
			}
		}
	}
	here := d.section()
	for here != nil && here.Level > 2 {
		i := slices.Index(here.Page.Sections, here)
		here = here.Page.Sections[max(i-1, 0)]
	}
	return layout.Inset{Left: 8, Right: 4, Top: 8}.Layout(gtx, func(gtx C) D {
		return material.List(th.Material(), &d.contents).Layout(gtx, len(rows), func(gtx C, i int) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			r := rows[i]
			switch {
			case r.group != "":
				return layout.Inset{Left: 8, Top: 14, Bottom: 4}.Layout(gtx, th.Label(11, c.Muted, r.group).Bold().Layout)
			case r.page != nil:
				return th.Entry(d.chapter(r.page.File), "", r.page.Title).Here(r.page == d.at.page && d.answer == 0).Layout(gtx)
			case r.sec != nil:
				return layout.Inset{Left: 14}.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					col := c.TextLight
					if r.sec == here {
						col = c.Accent
					}
					return u.docsRow(gtx, d.chapter(r.sec.Page.File+"#"+r.sec.ID), th.Label(12.5, col, r.sec.Title).Wrapped(2).Layout)
				})
			}
			return u.docsWhere(gtx)
		})
	})
}

func (d *docsWindow) chapter(address string) *widget.Clickable {
	c := d.chapters[address]
	if c == nil {
		c = new(widget.Clickable)
		d.chapters[address] = c
	}
	return c
}

// docsWhere is the way to what the person is doing.
func (u *ui) docsWhere(gtx C) D {
	p := placeNamed(u.placeNow())
	if p == nil {
		return D{}
	}
	return u.th.Entry(&u.docs.where, "map-pin", u.tr.T("native.docs.where")).Saying(u.placePath(p)).Layout(gtx)
}

// docsRow is a line that is pressed as a whole.
func (u *ui) docsRow(gtx C, click *widget.Clickable, w layout.Widget) D {
	return u.docsPressed(gtx, click, false, layout.Inset{Left: 8, Right: 8, Top: 4, Bottom: 4}, w)
}

func (u *ui) docsPressed(gtx C, click *widget.Clickable, lit bool, in layout.Inset, w layout.Widget) D {
	return click.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := in.Layout(gtx, w)
		call := m.Stop()
		r := image.Rectangle{Max: image.Pt(max(dims.Size.X, gtx.Constraints.Min.X), dims.Size.Y)}
		switch {
		case lit:
			kit.Fill(gtx, kit.Wash(u.th.C.Accent, 0.06), r, gtx.Dp(6))
		case click.Hovered():
			kit.Fill(gtx, u.th.C.Hover(), r, gtx.Dp(6))
		}
		if gtx.Focused(click) {
			kit.FocusRing(gtx, u.th, r.Max, gtx.Dp(6))
		}
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return D{Size: r.Max}
	})
}

// docsResults are what was found, the likeliest first.
func (u *ui) docsResults(gtx C) D {
	d, th, tr, c := &u.docs, u.th, u.tr, u.th.C
	if len(d.hits) == 0 || len(d.hits) == 1 && d.hits[0].ask {
		return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
			rows := []layout.Widget{th.Label(13, c.TextLight, tr.T("native.docs.nothing", "text", d.query)).Wrapped(4).Layout}
			if len(d.hits) > 0 {
				rows = append(rows, func(gtx C) D { return u.docsHitView(gtx, 0) })
			}
			return u.rows(gtx, 8, rows...)
		})
	}
	return layout.Inset{Left: 8, Right: 4, Top: 8}.Layout(gtx, func(gtx C) D {
		return material.List(th.Material(), &d.results).Layout(gtx, len(d.hits), func(gtx C, i int) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			if i > 0 {
				return u.docsHitView(gtx, i)
			}
			var read []layout.Widget
			for _, r := range d.read {
				if !r.Same { // a slip; two words for one thing need no saying
					read = append(read, th.Label(12, c.Muted, tr.T("native.docs.readAs", "typed", r.Typed, "word", r.As)).Layout)
				}
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if len(read) == 0 {
						return D{}
					}
					return layout.Inset{Left: 8, Bottom: 4}.Layout(gtx, func(gtx C) D { return u.rows(gtx, 2, read...) })
				}),
				layout.Rigid(func(gtx C) D { return u.docsHitView(gtx, i) }))
		})
	})
}

func (u *ui) docsHitView(gtx C, i int) D {
	d, th, tr, c := &u.docs, u.th, u.tr, u.th.C
	h := d.hits[i]
	line := func(glyph, title, says string) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 1, Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 14, c.Accent) })
				}),
				layout.Flexed(1, func(gtx C) D {
					return u.rows(gtx, 1, th.Label(13, c.Text, title).Medium().Wrapped(2).Layout, th.Label(11.5, c.Muted, says).Wrapped(2).Layout)
				}))
		}
	}
	var w layout.Widget
	switch {
	case h.place != nil:
		w = line("arrow-up-right", u.placePath(h.place), tr.T("native.docs.goThere"))
	case h.node != nil:
		w = line("book-marked", h.node.Name, tr.T("native.docs.inMibs", "oid", h.node.Oid))
	case h.ask:
		w = line("message-square", tr.T("native.docs.ask"), d.query)
	default:
		f := h.found
		w = func(gtx C) D {
			over := f.Page.Title
			if f.Level == 1 {
				over = f.Page.Group
			}
			return u.rows(gtx, 2,
				th.Label(11, c.Muted, over).Layout,
				th.Rich(13.5, c.Text, kit.Span{Text: f.Title, Bold: true}).Seeing(d.seen(f.Words)).Layout,
				th.Rich(12, c.TextLight, kit.Span{Text: f.Says}).Seeing(d.seen(f.Words)).Layout)
		}
	}
	return layout.Inset{Bottom: 2}.Layout(gtx, func(gtx C) D {
		return u.docsPressed(gtx, &h.click, i == d.on, layout.UniformInset(8), w)
	})
}

// seen says whether a word is one of those that were looked for, nil for none.
func (d *docsWindow) seen(words map[string]bool) func(string) bool {
	if len(words) == 0 {
		return nil
	}
	return func(s string) bool {
		return slices.ContainsFunc(guide.Words(s), func(w guide.Word) bool { return words[w.Text] })
	}
}

// docsMain is the page, the start, or what the Assistant answers.
func (u *ui) docsMain(gtx C) D {
	d := &u.docs
	switch {
	case d.answer != 0 && !u.closed():
		return u.docsTalk(gtx)
	case d.at.page == nil:
		return u.docsHome(gtx)
	}
	d.build(u)
	return material.List(u.th.Material(), &d.list).Layout(gtx, len(d.page.items), func(gtx C, i int) D {
		return u.docsColumn(gtx, func(gtx C) D { return u.docsItemView(gtx, i) })
	})
}

// docsColumn holds the text to a width that is easy to read.
func (u *ui) docsColumn(gtx C, w layout.Widget) D {
	size := gtx.Constraints.Max.X
	pad := gtx.Dp(28)
	if size < gtx.Dp(560) {
		pad = gtx.Dp(14)
	}
	width := min(size-2*pad, gtx.Dp(740))
	x := max(pad, min((size-width)/2, gtx.Dp(80)))
	defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = width, width
	d := w(gtx)
	d.Size.X = size
	return d
}

func (u *ui) docsItemView(gtx C, i int) D {
	d, th, tr, c := &u.docs, u.th, u.tr, u.th.C
	it := &d.page.items[i]
	switch it.kind {
	case docsHead:
		return u.docsHeadView(gtx, it.sec)
	case docsLive:
		return layout.Inset{Top: 4, Bottom: 6}.Layout(gtx, func(gtx C) D { return u.docsHereView(gtx, it.sec.Here) })
	case docsFoot:
		return layout.Inset{Top: 28, Bottom: 40}.Layout(gtx, func(gtx C) D {
			return kit.Flow(gtx, 8,
				func(gtx C) D {
					if !u.m.assist.found || u.closed() {
						return D{}
					}
					return th.Button(&d.ask, kit.Secondary, tr.T("native.docs.askPage")).WithIcon("message-square").Smaller().Layout(gtx)
				},
				th.Button(&d.site, kit.Tertiary, tr.T("native.docs.site")).WithIcon("globe").Smaller().Layout)
		})
	}
	w := func(gtx C) D { return u.docsBlockView(gtx, it) }
	top := unit.Dp(10)
	if it.close {
		top = 5
	}
	if it.part == docsBare {
		return layout.Inset{Top: top}.Layout(gtx, w)
	}
	framed := func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		switch it.part {
		case docsTop:
			return th.CardPart(gtx, 14, kit.CardTop, w)
		case docsMiddle, docsBottom:
			piece := kit.CardMiddle
			if it.part == docsBottom {
				piece = kit.CardBottom
			}
			return th.CardPart(gtx, 14, piece, func(gtx C) D { return layout.Inset{Top: top}.Layout(gtx, w) })
		}
		return th.Card(gtx, 14, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return w(gtx)
		})
	}
	if it.part == docsMiddle || it.part == docsBottom {
		top = 0
	}
	return layout.Inset{Top: top}.Layout(gtx, func(gtx C) D {
		dims := framed(gtx)
		if it.b.Warn {
			r := image.Rect(0, 0, gtx.Dp(3), dims.Size.Y)
			if it.part == docsTop || it.part == docsWhole {
				r.Min.Y = gtx.Dp(5)
			}
			if it.part == docsBottom || it.part == docsWhole {
				r.Max.Y -= gtx.Dp(5)
			}
			paint.FillShape(gtx.Ops, c.Warn, clip.Rect(r).Op())
		}
		return dims
	})
}

func (u *ui) docsHeadView(gtx C, s *guide.Section) D {
	d, th, tr, c := &u.docs, u.th, u.tr, u.th.C
	size, top := unit.Sp(24), unit.Dp(20)
	switch s.Level {
	case 2:
		size, top = 18, 30
	case 3:
		size, top = 15, 20
	}
	title := layout.Widget(func(gtx C) D {
		return th.Rich(size, c.Text, kit.Span{Text: s.Title, Bold: true}).Heading(s.Level).Seeing(d.seen(d.lit)).Layout(gtx)
	})
	return layout.Inset{Top: top, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if s.Level != 1 {
					return D{}
				}
				return layout.Inset{Bottom: 6}.Layout(gtx, th.Label(12, c.Muted, s.Page.Group).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				l := d.page.goOf(s)
				if l == nil {
					return title(gtx)
				}
				open := th.Button(&l.click, kit.Secondary, tr.T("native.docs.open")).WithIcon("arrow-up-right").Smaller().Layout
				if gtx.Constraints.Max.X < gtx.Dp(420) {
					return u.rows(gtx, 6, title, open)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, title), layout.Rigid(layout.Spacer{Width: 12}.Layout), layout.Rigid(open))
			}),
			layout.Rigid(func(gtx C) D {
				said := u.docsCalled(s)
				if said == "" {
					return D{}
				}
				return layout.Inset{Top: 3}.Layout(gtx, th.Label(12, c.Muted, said).Layout)
			}))
	})
}

// docsCalled is what to say under a heading that is not in the window's language: where
// what it is about is, by the names the window has, and that the text is in English when
// others are not.
func (u *ui) docsCalled(s *guide.Section) string {
	if s.Lang == u.tr.Locale() {
		return ""
	}
	var out []string
	if l := u.docs.page.goOf(s); l != nil {
		out = append(out, u.placePath(placeNamed(l.span.Go)))
	}
	if u.docs.translated {
		out = append(out, i18n.Names[s.Lang])
	}
	return strings.Join(out, " · ")
}

func (u *ui) docsBlockView(gtx C, it *docsItem) D {
	d, th, c := &u.docs, u.th, u.th.C
	seen := d.seen(d.lit)
	switch it.b.Kind {
	case guide.Item:
		return layout.Inset{Left: unit.Dp(18 * max(it.b.Indent-1, 0))}.Layout(gtx, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					m := th.Label(14, c.Muted, it.b.Mark).Layout(gtx)
					m.Size.X = max(m.Size.X+gtx.Dp(8), gtx.Dp(18))
					return m
				}),
				layout.Flexed(1, th.Rich(14, c.Text, it.spans...).Seeing(seen).Layout))
		})
	case guide.Code:
		return u.docsCodeView(gtx, it.code)
	case guide.Table:
		return u.spanTable(gtx, 13, it.rows, it.b.Head, seen)
	case guide.Caption:
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 2, Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "workflow", 14, c.Muted) })
			}),
			layout.Flexed(1, th.Rich(13, c.TextLight, it.spans...).Seeing(seen).Layout))
	}
	return th.Rich(14, c.Text, it.spans...).Seeing(seen).Layout(gtx)
}

// docsCodeView is what is to be typed or pasted elsewhere, with a button that copies it.
func (u *ui) docsCodeView(gtx C, code *docsCode) D {
	th, c := u.th, u.th.C
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 12, Right: 36, Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = 0
		return th.Code(12.5, c.Text, code.text).Wrapped(200).Aligned(text.Start).Layout(gtx)
	})
	call := m.Stop()
	dims.Size.X = gtx.Constraints.Max.X
	dims.Size.Y = max(dims.Size.Y, gtx.Dp(32))
	kit.Fill(gtx, c.Cell, image.Rectangle{Max: dims.Size}, gtx.Dp(5))
	call.Add(gtx.Ops)
	defer op.Offset(image.Pt(dims.Size.X-gtx.Dp(32), gtx.Dp(4))).Push(gtx.Ops).Pop()
	u.smallIcon(gtx, &code.copy, "copy", c.Muted)
	return dims
}

// docsHome is the start: where the person is, and what there is to read.
func (u *ui) docsHome(gtx C) D {
	d, th, tr, c := &u.docs, u.th, u.tr, u.th.C
	type row struct {
		group string
		page  *guide.Page
	}
	rows := []row{{}}
	for _, g := range d.book.Groups {
		rows = append(rows, row{group: g.Name})
		for _, p := range g.Pages {
			rows = append(rows, row{page: p})
		}
	}
	return material.List(th.Material(), &d.home).Layout(gtx, len(rows), func(gtx C, i int) D {
		return u.docsColumn(gtx, func(gtx C) D {
			r := rows[i]
			switch {
			case r.group != "":
				return layout.Inset{Top: 22, Bottom: 4}.Layout(gtx, th.Label(15, c.Text, r.group).Bold().Layout)
			case r.page != nil:
				return u.docsRow(gtx, d.chapter(r.page.File), func(gtx C) D {
					return u.rows(gtx, 1, th.Label(13.5, c.Accent, r.page.Title).Medium().Layout, th.Label(12.5, c.TextLight, r.page.Says).Wrapped(3).Layout)
				})
			}
			return layout.Inset{Top: 22}.Layout(gtx, func(gtx C) D {
				return u.rows(gtx, 10,
					th.Label(24, c.Text, tr.T("native.docs.title")).Bold().Layout,
					th.Label(14, c.TextLight, tr.T("native.docs.intro")).Wrapped(6).Layout,
					func(gtx C) D {
						return th.Card(gtx, 4, func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return u.docsWhere(gtx)
						})
					})
			})
		})
	})
}

// docsTalk is what the Assistant answers, in the place of the page.
func (u *ui) docsTalk(gtx C) D {
	d, p, th, tr, c := &u.docs, u.m.assist, u.th, u.tr, u.th.C
	first := min(d.answer-1, len(p.entries))
	n := len(p.entries) - first
	waiting := p.answering && n > 0 && u.assistantWaits()
	if waiting {
		n++
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.docsColumn(gtx, func(gtx C) D {
				return layout.Inset{Top: 14, Bottom: 8}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "message-square", 16, c.Accent) }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, th.Label(15, c.Text, tr.T("native.assistant.title")).Bold().Layout),
						layout.Rigid(th.Button(&d.panel, kit.Tertiary, tr.T("native.docs.inPanel")).WithIcon("arrow-up-right").Smaller().Layout),
						layout.Rigid(th.IconButton(&d.leave, "x").Layout))
				})
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return material.List(th.Material(), &d.talk).Layout(gtx, n, func(gtx C, i int) D {
				return u.docsColumn(gtx, func(gtx C) D {
					if first+i >= len(p.entries) {
						return u.assistantWaiting(gtx)
					}
					return u.chatView(gtx, first+i)
				})
			})
		}),
		layout.Rigid(func(gtx C) D {
			return u.docsColumn(gtx, func(gtx C) D {
				return layout.Inset{Top: 8, Bottom: 14}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(u.assistantAccess),
						layout.Rigid(layout.Spacer{Height: 6}.Layout),
						layout.Rigid(func(gtx C) D {
							off := p.accessRead && !p.access.Enabled
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, th.Field(&d.again, tr.T("native.assistant.placeholder")).Off(off).Layout),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Rigid(func(gtx C) D {
									if p.answering {
										return th.Button(&d.stop, kit.Secondary, "").WithIcon("square").Off(p.stopping || p.session == nil).Layout(gtx)
									}
									return th.Button(&d.send, kit.Primary, "").WithIcon("arrow-up").Off(off || d.again.Len() == 0).Layout(gtx)
								}))
						}))
				})
			})
		}))
}
