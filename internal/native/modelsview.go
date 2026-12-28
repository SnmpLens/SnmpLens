package native

import (
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// How the page of the models is drawn, and what is asked over it.

const (
	modelName = iota
	modelReads
	modelDevicesCol
	modelNext
)

func (u *ui) modelsView(gtx C, f frame) D {
	p := u.watching.library
	u.modelsUpdate(gtx, f)
	if u.watching.library == nil {
		gtx.Execute(op.InvalidateCmd{})
		return D{Size: gtx.Constraints.Max}
	}
	return layout.Inset{Top: 12, Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
		if p.pane == nil {
			return u.modelsList(gtx)
		}
		return u.beside(gtx, u.modelsList, u.modelPaneView)
	})
}

func (u *ui) modelsList(gtx C) D {
	p := u.watching.library
	th, tr := u.th, u.tr
	c := th.C
	space := layout.Rigid(layout.Spacer{Width: 8}.Layout)
	head := func(gtx C) D {
		parts := []layout.FlexChild{
			layout.Rigid(th.Button(&p.back, kit.Tertiary, tr.T("app.tabs.monitor")).WithIcon("chevron-left").Smaller().Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, th.Label(17, c.Text, tr.T("native.models.title")).Bold().Layout),
		}
		switch {
		case !u.m.assist.found:
		case gtx.Constraints.Max.X < gtx.Dp(680):
			parts = append(parts, layout.Rigid(func(gtx C) D { return u.smallIcon(gtx, &p.ask, "message-square", c.TextLight) }), space)
		default:
			parts = append(parts, layout.Rigid(th.Button(&p.ask, kit.Tertiary, tr.T("native.assistant.makeButton")).WithIcon("message-square").Layout), space)
		}
		parts = append(parts,
			layout.Rigid(u.forRole(&p.add, accounts.Operator, th.Button(&p.add, kit.Secondary, tr.T("native.models.import")).WithIcon("upload"))), space,
			layout.Rigid(u.forRole(&p.start, accounts.Operator, th.Button(&p.start, kit.Primary, tr.T("native.models.new")).WithIcon("plus"))))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
	}
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(head), gap,
		layout.Rigid(th.Field(&p.search, tr.T("native.models.search")).WithIcon("search").Layout), gap,
		layout.Flexed(1, u.modelsTable))
}

func (u *ui) modelsTable(gtx C) D {
	p := u.watching.library
	th, tr := u.th, u.tr
	c := th.C
	if len(p.rows) == 0 {
		said := tr.T("common.loading")
		if p.read {
			said = tr.T("native.models.none")
		}
		return layout.Center.Layout(gtx, th.Label(13, c.Muted, said).Layout)
	}
	said := func(row, col int) string {
		r := p.rows[row]
		if r.info == nil {
			return r.title
		}
		switch col {
		case modelName:
			return presetName(u, r.info.Info)
		case modelReads:
			return u.aboutModel(&r.info.Info)
		case modelNext:
			return u.nextSays(r.info.File)
		}
		return strconv.Itoa(r.devices)
	}
	columns := []kit.TableColumn{
		{Title: tr.T("native.watch.new.col.model"), ID: "model", Width: 210, Grow: 1},
		{Title: tr.T("native.watch.new.col.reads"), ID: "reads", Width: 220, Grow: 2},
		{Title: tr.T("native.models.devices"), ID: "devices", Width: 90, End: true},
	}
	if p.pane == nil { // which says it of the one open
		columns = append(columns, kit.TableColumn{Title: tr.T("native.models.nextTitle"), ID: "next", Width: 190})
	}
	return th.Table(&p.table, kit.TableModel{
		Columns: columns,
		Rows:    len(p.rows),
		Version: p.version,
		Key: func(row int) any {
			if r := p.rows[row]; r.info != nil {
				return r.info.File
			}
			return p.rows[row].title
		},
		Text:   said,
		Across: func(row int) bool { return p.rows[row].info == nil },
		Heading: func(gtx C, row int) D {
			return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, th.Label(13, c.Text, p.rows[row].title).Bold().Layout)
		},
		Cell: func(gtx C, row, col int) D {
			r := p.rows[row]
			if col != modelName {
				ink := c.TextLight
				if _, given := p.next[r.info.File]; r.devices == 0 && !(given && col == modelNext) {
					ink = c.Muted
				}
				return th.Label(13, ink, said(row, col)).Layout(gtx)
			}
			parts := []layout.FlexChild{layout.Rigid(th.Label(13, c.Text, said(row, col)).Bold().Layout)}
			badge := func(text string, state kit.State) {
				parts = append(parts, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(th.Badge(text).WithState(state).Layout))
			}
			switch n := p.news[r.info.File]; {
			case r.info.Problems > 0:
				badge(tr.T("preset.problems", "count", r.info.Problems), kit.StateBad)
			case n.devices() > 0:
				badge(tr.T("native.models.changed", "count", max(1, len(n.changes))), kit.StateWarn)
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
		},
	}).Layout(gtx)
}

// modelPaneView is the model chosen.
func (u *ui) modelPaneView(gtx C) D {
	p := u.watching.library
	m := p.pane
	th := u.th
	gtx.Constraints.Min = gtx.Constraints.Max
	items := u.modelPaneItems(m)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.modelPaneHead(gtx, m) }),
		layout.Rigid(layout.Spacer{Height: 12}.Layout),
		layout.Flexed(1, func(gtx C) D {
			return material.List(th.Material(), &m.scroll).Layout(gtx, len(items), func(gtx C, i int) D {
				return layout.Inset{Right: 8, Bottom: 12}.Layout(gtx, items[i])
			})
		}))
}

func (u *ui) modelPaneHead(gtx C, m *modelPane) D {
	p := u.watching.library
	th, tr := u.th, u.tr
	c := th.C
	info := p.info(m.file)
	if info == nil {
		return D{}
	}
	devices := 0
	for _, r := range p.rows {
		if r.info != nil && r.info.File == m.file {
			devices = r.devices
		}
	}
	small := func(click *widget.Clickable, name string, least bool) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			if least && !u.may(accounts.Operator) {
				return D{}
			}
			return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, click, name, c.Muted) })
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "layers", 17, c.Text) }),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(17, c.Text, presetName(u, info.Info)).Bold().Layout),
				small(&m.edit, "pencil", true), small(&m.copy, "copy", true), small(&m.export, "download", false), small(&m.remove, "trash-2", true),
				layout.Rigid(th.Button(&m.close, kit.Tertiary, tr.T("common.close")).WithIcon("x").Smaller().Layout))
		}),
		layout.Rigid(layout.Spacer{Height: 4}.Layout),
		layout.Rigid(func(gtx C) D {
			parts := []layout.FlexChild{layout.Rigid(th.Label(12, c.Muted, tr.T("native.watch.new.every", "time", cadence(info.IntervalSec*1000))).Layout)}
			if devices > 0 {
				parts = append(parts, layout.Rigid(th.Label(12, c.Muted, " · ").Layout),
					layout.Rigid(th.Button(&m.devices, kit.Ghost, tr.T("native.watch.devices", "count", devices)).Smaller().Layout))
			} else {
				parts = append(parts, layout.Rigid(th.Label(12, c.Muted, " · "+tr.T("native.models.followedByNone")).Layout))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
		}))
}

func (u *ui) modelPaneItems(m *modelPane) (items []layout.Widget) {
	p := u.watching.library
	th, tr := u.th, u.tr
	c := th.C
	if m.why != "" {
		items = append(items, u.note(m.why, true))
	}
	if !m.ready {
		return append(items, u.sub(tr.T("common.loading")))
	}
	if len(m.is.Errors) > 0 {
		return append(items, u.presetProblems(m.is.Errors))
	}
	if _, ours := modelNames[m.file]; !ours && m.is.Preset.Description != "" {
		items = append(items, th.Label(13, c.TextLight, m.is.Preset.Description).Wrapped(6).Layout)
	}
	n := p.news[m.file]
	if n.devices() > 0 || n != nil && (n.applying > 0 || len(n.failed) > 0) {
		items = append(items, func(gtx C) D { return u.modelChange(gtx, m, n) })
	}
	items = append(items, u.modelCard(m, n))
	items = append(items, u.nextCard(m))
	if u.watching.book.follows(m.file) {
		items = append(items, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(12, c.Muted, tr.T("native.models.draws")).Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Button(&m.board, kit.Ghost, tr.T("native.models.seeBoard")).Smaller().Layout))
		})
	}
	return items
}

// follows says whether a device is watched by a model.
func (b *watchBook) follows(file string) bool {
	return slices.ContainsFunc(b.devices, func(d *watchedDevice) bool {
		return slices.ContainsFunc(d.sessions, func(s *storage.Session) bool { return s.Follows() && s.Preset.File == file })
	})
}

// madeFor are whom a model is for: the makes, the kinds of devices.
func (u *ui) madeFor(m preset.Match) (to []string) {
	put := func(s string) {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(to, s) {
			to = append(to, s)
		}
	}
	for _, k := range m.Kinds {
		if key := topoKindKey(k); key != "" {
			put(u.tr.T(key))
		}
	}
	for _, oid := range m.SysObjectIDPrefix {
		put(enterprise.Vendor(oid))
	}
	if len(to) == 0 {
		put(m.Vendor)
	}
	return to
}

// modelChange says what the model's devices would be watched otherwise for, and gives it to
// them.
func (u *ui) modelChange(gtx C, m *modelPane, n *modelNews) D {
	p := u.watching.library
	th, tr := u.th, u.tr
	c := th.C
	return u.boxed(gtx, kit.Mix(c.Warn, c.Card, 0.06), kit.Mix(c.Warn, c.Border, 0.5), 12, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		var rows []layout.Widget
		for i, ch := range n.changes {
			if i == 6 && len(n.changes) > 7 {
				rows = append(rows, u.sub(tr.T("native.models.changesMore", "count", len(n.changes)-i)))
				break
			}
			rows = append(rows, th.Label(13, c.Text, u.changeSays(m, ch)).Bold().Wrapped(3).Layout)
		}
		var said []string
		if len(n.updates) > 0 {
			said = append(said, tr.T("native.models.willFollow", "count", len(n.updates)))
		}
		if len(n.ask) > 0 {
			said = append(said, tr.T("native.models.willAsk", "count", len(n.ask)))
		}
		if n.own > 0 {
			said = append(said, tr.T("native.models.keepOwn", "count", n.own))
		}
		if len(n.more) > 0 {
			said = append(said, tr.T("native.models.inAlert", "count", len(n.more)))
		}
		if len(said) > 0 {
			rows = append(rows, th.Label(13, c.TextLight, strings.Join(said, " ")).Wrapped(8).Layout)
		}
		if m.seen {
			rows = append(rows, u.toBeInAlert(m, n)...)
		}
		for i, why := range n.failed {
			if i == 5 {
				break
			}
			rows = append(rows, th.Label(12, c.Bad, u.anon.shownText(why)).Wrapped(2).Layout)
		}
		if n.applying > 0 {
			rows = append(rows, th.Label(13, c.Text, tr.T("native.models.applying", "count", n.applied, "of", n.applying)).Layout)
		} else if n.devices() > 0 {
			buttons := []func(C) D{u.forRole(&m.apply, accounts.Operator, th.Button(&m.apply, kit.Primary, tr.T("native.models.apply", "count", n.devices())).WithIcon("check"))}
			if len(n.more) > 0 {
				see := tr.T("native.models.see", "count", len(n.more))
				if m.seen {
					see = tr.T("native.watch.fewer")
				}
				buttons = append(buttons, th.Button(&m.see, kit.Tertiary, see).Layout)
			}
			if len(p.undo[m.file]) > 0 {
				buttons = append(buttons, th.Button(&m.undo, kit.Tertiary, tr.T("native.models.undo")).WithIcon("undo-2").Layout)
			}
			rows = append(rows, func(gtx C) D { return kit.Flow(gtx, 8, buttons...) })
		}
		return u.rows(gtx, 8, rows...)
	})
}

// toBeInAlert are what would be in alert at once, each leading to its device.
func (u *ui) toBeInAlert(m *modelPane, n *modelNews) (rows []layout.Widget) {
	for i, a := range n.more {
		if i == 12 {
			return append(rows, u.sub(u.tr.T("native.models.moreAlerts", "count", len(n.more)-i)))
		}
		text := u.deviceName(a.device.address) + " · " + u.anon.shownText(a.part.name) + " : " + u.valueNow(a.value)
		rows = append(rows, u.th.Button(clickFor(m.alerts, a.device.address+" "+a.part.key), kit.Ghost, text).Smaller().Layout)
	}
	return rows
}

// changeSays is a change in words.
func (u *ui) changeSays(m *modelPane, ch preset.Change) string {
	said := u.saidBy(m.file)
	name, column := said(ch.Title), columnOf(ch.Title, ch.Column)
	if column != "" {
		name += ", " + said(column)
	}
	switch ch.What {
	case preset.ChangedReading:
		return u.tr.T("native.models.is.read", "name", name)
	case preset.ChangedDrawing:
		return u.tr.T("native.models.is.drawn", "name", name)
	case preset.WidgetAdded:
		return u.tr.T("native.models.is.added", "name", name)
	case preset.WidgetGone:
		return u.tr.T("native.models.is.gone", "name", name)
	}
	h := heldPart{}
	for _, l := range m.lines {
		for _, part := range l.parts {
			if l.title == ch.Title && part.column == column {
				h = part
			}
		}
	}
	was, is := u.figureOfLimit(h, ch.Was), u.figureOfLimit(h, ch.Is)
	if was == is {
		was, is = u.wholeLimit(h, ch.Was), u.wholeLimit(h, ch.Is)
	}
	return u.tr.T("native.models.is.limit", "name", name, "was", was, "is", is)
}

// figureOfLimit is a limit in a few characters: "90 %", "< 30 %", or the states that are
// wrong; "no limit" for none.
func (u *ui) figureOfLimit(h heldPart, t *preset.Threshold) string {
	if t == nil {
		return u.tr.T("native.watch.limit.none")
	}
	write := u.writesLimit(h.asValue(t))
	switch {
	case len(t.Is) > 0:
		words := make([]string, len(t.Is))
		for i, state := range t.Is {
			words[i] = u.word(state)
		}
		return strings.Join(words, ", ")
	case t.Min != nil && t.Max != nil:
		return "< " + write(*t.Min) + ", > " + write(*t.Max)
	case t.Min != nil:
		return "< " + write(*t.Min)
	case t.Max != nil:
		return "> " + write(*t.Max)
	}
	return u.tr.T("native.watch.limit.none")
}

// wholeLimit says for how long as well, and whether it raises an alert.
func (u *ui) wholeLimit(h heldPart, t *preset.Threshold) string {
	said := u.figureOfLimit(h, t)
	if t != nil && t.ForSeconds > 0 {
		said = u.tr.T("native.watch.limit.for", "what", said, "time", lengthShort(time.Duration(t.ForSeconds)*time.Second))
	}
	if t != nil && !t.Alerts() {
		said = u.tr.T("native.watch.limit.quiet", "what", said)
	}
	return said
}

// modelCard is what the model reads and what it holds it to.
func (u *ui) modelCard(m *modelPane, n *modelNews) layout.Widget {
	p := u.watching.library
	th, tr := u.th, u.tr
	c := th.C
	said := u.saidBy(m.file)
	may := u.may(accounts.Operator)
	limit := func(i, k int, title string, h heldPart) layout.Widget {
		return func(gtx C) D {
			parts := []layout.FlexChild{layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, 0)} })}
			ink := c.TextLight
			if h.limit == nil {
				ink = c.Muted
			}
			if n != nil {
				for _, ch := range n.changes {
					if ch.What == preset.ChangedLimit && ch.Title == title && columnOf(title, ch.Column) == h.column {
						was := u.figureOfLimit(h, ch.Was)
						ink = c.Warn
						parts = append(parts, layout.Rigid(func(gtx C) D { return u.struck(gtx, was) }), layout.Rigid(layout.Spacer{Width: 6}.Layout))
						break
					}
				}
			}
			parts = append(parts, layout.Rigid(th.Label(13, ink, u.wholeLimit(h, h.limit)).Wrapped(3).Layout))
			if may {
				parts = append(parts, layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D { return u.smallIcon(gtx, clickFor(m.limits, held(i, k)), "pencil", c.Muted) }))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
		}
	}
	nothing := func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, 0)} }
	line := func(name layout.Widget, end layout.Widget, drop *widget.Clickable) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Top: 7, Bottom: 7, Left: 12, Right: 8}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				parts := []layout.FlexChild{layout.Flexed(0.42, func(gtx C) D { gtx.Constraints.Min.X = gtx.Constraints.Max.X; return name(gtx) }),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(0.58, func(gtx C) D { gtx.Constraints.Min.X = gtx.Constraints.Max.X; return end(gtx) })}
				if may {
					parts = append(parts, column(gtx.Dp(26), func(gtx C) D {
						if drop == nil {
							return nothing(gtx)
						}
						return layout.E.Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, drop, "trash-2", c.Muted) })
					}))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
			})
		}
	}
	return func(gtx C) D {
		return u.boxed(gtx, c.Card, c.Border, 0, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			parts := []layout.FlexChild{layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 9, Bottom: 9, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(13, c.Text, tr.T("native.watch.new.col.reads")).Bold().Layout),
						layout.Rigid(th.Label(12, c.Muted, tr.T("native.models.alertsWhen")).Layout))
				})
			})}
			for i, l := range m.lines {
				var about []string
				if l.each && l.ways == 1 {
					about = append(about, tr.T("native.models.each"))
				}
				if l.ways > 1 {
					about = append(about, tr.T("native.models.ways", "count", l.ways))
				}
				name := func(gtx C) D {
					rows := []layout.Widget{th.Label(13, c.Text, cmpOr(said(l.title), "—")).Bold().Layout}
					if len(about) > 0 {
						rows = append(rows, th.Label(12, c.Muted, strings.Join(about, " · ")).Wrapped(2).Layout)
					}
					return clickFor(m.names, l.title).Layout(gtx, func(gtx C) D {
						pointer.CursorPointer.Add(gtx.Ops)
						return u.rows(gtx, 1, rows...)
					})
				}
				var drop *widget.Clickable
				if len(m.lines) > 1 {
					drop = clickFor(m.drops, l.title)
				}
				own := slices.IndexFunc(l.parts, func(h heldPart) bool { return h.column == "" })
				var end layout.Widget = nothing
				if own >= 0 {
					end = limit(i, own, l.title, l.parts[own])
				}
				parts = append(parts, layout.Rigid(th.Rule), layout.Rigid(line(name, end, drop)))
				if m.told[l.title] {
					parts = append(parts, layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 12, Right: 12, Bottom: 8}.Layout(gtx, func(gtx C) D { return u.readsView(gtx, l.reads) })
					}))
				}
				for k, h := range l.parts {
					if k == own {
						continue
					}
					word := func(gtx C) D {
						return layout.Inset{Left: 14}.Layout(gtx, th.Label(12, c.TextLight, cmpOr(said(h.column), "—")).Layout)
					}
					parts = append(parts, layout.Rigid(line(word, limit(i, k, l.title, h), nil)))
				}
			}
			parts = append(parts, layout.Rigid(th.Rule), layout.Rigid(func(gtx C) D {
				buttons := []func(C) D{u.forRole(&m.addValue, accounts.Operator, th.Button(&m.addValue, kit.Tertiary, tr.T("native.models.addValue")).WithIcon("plus").Smaller())}
				if len(p.undo[m.file]) > 0 && n.devices() == 0 {
					buttons = append(buttons, th.Button(&m.undo, kit.Tertiary, tr.T("native.models.undo")).WithIcon("undo-2").Smaller().Layout)
				}
				if m.is.Provided && m.is.Changed && may {
					buttons = append(buttons, th.Button(&m.provided, kit.Tertiary, tr.T("native.models.asProvided")).Smaller().Layout)
				}
				return layout.UniformInset(10).Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 8, buttons...) })
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
		})
	}
}

// readsView is what a line of a model asks for, by the names the MIBs give.
func (u *ui) readsView(gtx C, reads []string) D {
	const most = 24
	var rows []layout.Widget
	for i, of := range reads {
		if i == most && len(reads) > most+1 {
			rows = append(rows, u.sub(u.tr.T("native.models.moreAlerts", "count", len(reads)-i)))
			break
		}
		rows = append(rows, u.th.Code(11, u.th.C.TextLight, u.formulaShown(of)).Wrapped(4).Layout)
	}
	return u.rows(gtx, 3, rows...)
}

// struck is what is no longer so.
func (u *ui) struck(gtx C, text string) D {
	c := u.th.C
	dims := u.th.Label(13, c.Muted, text).Layout(gtx)
	at := dims.Size.Y*9/16 - gtx.Dp(1)/2
	kit.Fill(gtx, c.Muted, image.Rect(0, at, dims.Size.X, at+max(1, gtx.Dp(1))), 0)
	return dims
}

// presetProblems are what is wrong with a file, and where.
func (u *ui) presetProblems(errs []preset.Error) layout.Widget {
	th, tr := u.th, u.tr
	c := th.C
	problems := []layout.Widget{th.Label(13, c.Warn, tr.T("preset.problems", "count", len(errs))).Bold().Layout}
	for _, e := range errs {
		field, text := cmpOr(e.Field, "—"), tr.T(e.Message, presetArgs(e.Args)...)
		problems = append(problems, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(th.Code(12, c.Text, field).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, th.Label(12, c.Text, text).Wrapped(4).Layout))
		})
	}
	return func(gtx C) D { return u.rows(gtx, 6, problems...) }
}

// modelNaming names a model: a new one, made from another or from nothing, or the one open,
// with how often it is read.
type modelNaming struct {
	dlg        kit.Dialog
	of         *modelPane // nil for a new one
	name       widget.Editor
	from       kit.Select // nothing, then the models
	every      kit.Select
	cadences   []int // in seconds
	ok, cancel widget.Clickable
	busy       bool
	why        string
}

func newModelNaming(of *modelPane) *modelNaming {
	n := &modelNaming{of: of}
	n.name.SingleLine, n.name.Submit = true, true
	return n
}

// setEvery offers the cadences, the model's own among them.
func (n *modelNaming) setEvery(seconds int) {
	n.cadences = []int{10, 30, 60, 120, 300, 600, 900, 1800, 3600}
	if !slices.Contains(n.cadences, seconds) {
		n.cadences = append(n.cadences, seconds)
		slices.Sort(n.cadences)
	}
	n.every.Selected = slices.Index(n.cadences, seconds)
}

func (u *ui) modelNamingView(gtx C, n *modelNaming) {
	p := u.watching.library
	th, tr := u.th, u.tr
	if n.dlg.Dismissed(gtx) || n.cancel.Clicked(gtx) {
		p.naming = nil
		return
	}
	models := p.bindable()
	n.from.Update(gtx, len(models)+1)
	n.every.Update(gtx, len(n.cadences))
	name := strings.TrimSpace(n.name.Text())
	if (submitted(gtx, &n.name) || n.ok.Clicked(gtx)) && name != "" && !n.busy {
		switch {
		case n.of != nil:
			u.renameModel(n, name)
		case n.from.Selected == 0:
			p.naming = nil
			u.addValueTo("", name)
			return
		default:
			u.copyModel(n, models[min(n.from.Selected, len(models))-1].File, name)
		}
	}
	title, yes := tr.T("native.models.new"), tr.T("native.models.create")
	if n.of != nil {
		title, yes = tr.T("native.models.edit"), tr.T("common.save")
	}
	th.Dialog(&n.dlg, title).WithIcon("layers").Wide(480).Fitted().Layout(gtx,
		func(gtx C) D {
			rows := []layout.Widget{u.fld(tr.T("native.watch.object.name"), th.Field(&n.name, "").Layout, "")}
			if n.of != nil {
				words := make([]string, len(n.cadences))
				for i, s := range n.cadences {
					words[i] = tr.T("native.watch.new.every", "time", cadence(s*1000))
				}
				rows = append(rows, u.fld(tr.T("native.watch.new.read"), th.Select(&n.every, words...).Layout, ""))
			} else {
				words := []string{tr.T("native.models.fromNothing")}
				for _, m := range models {
					words = append(words, presetName(u, m.Info))
				}
				rows = append(rows, u.fld(tr.T("native.models.from"), th.Select(&n.from, words...).Layout, ""))
			}
			if n.why != "" {
				rows = append(rows, th.Label(12, th.C.Bad, n.why).Wrapped(3).Layout)
			}
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D { return u.rows(gtx, 14, rows...) })
		},
		func(gtx C) D {
			return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
				layout.Rigid(th.Button(&n.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(th.Button(&n.ok, kit.Primary, yes).Off(name == "" || n.busy).Layout))
		})
}

// renameModel gives the model open its name and how often it is read. A name SnmpLens gives
// is said in the window's language, and stays as it is written unless it was changed.
func (u *ui) renameModel(n *modelNaming, name string) {
	p := u.watching.library
	m := n.of
	p.naming = nil
	every := n.cadences[min(n.every.Selected, len(n.cadences)-1)]
	was := presetName(u, preset.Info{File: m.file, Name: m.is.Preset.Name})
	if every == m.is.Preset.IntervalSec && name == was {
		return
	}
	u.changeModel(m, func(is *preset.Preset) {
		if is.IntervalSec = every; name != was {
			is.Name = name
		}
	})
}

// copyModel makes a model from another, in the window's words when they were SnmpLens's.
func (u *ui) copyModel(n *modelNaming, file, name string) {
	p := u.watching.library
	n.busy, n.why = true, ""
	src := u.app
	go func() {
		is, err := src.ReadModel(file)
		u.m.post(func() {
			if err == nil {
				is.Preset = localPreset(u.saidBy(file), is.Preset)
				is.Preset.Name = name
			}
			go func() {
				made := ""
				if err == nil {
					made, err = src.AddPreset(is.Preset)
				}
				u.m.post(func() {
					n.busy = false
					if err != nil {
						n.why = u.presetProblem(err)
						return
					}
					if p.naming == n {
						p.naming = nil
					}
					u.openModel(made)
					u.readModels()
				})
			}()
		})
	}()
}

// localPreset is a model in the words said gives.
func localPreset(said func(string) string, p preset.Preset) preset.Preset {
	words := func(of map[string]string) map[string]string {
		if len(of) == 0 {
			return of
		}
		is := make(map[string]string, len(of))
		for value, word := range of {
			is[value] = said(word)
		}
		return is
	}
	p.Widgets = slices.Clone(p.Widgets)
	for i := range p.Widgets {
		w := &p.Widgets[i]
		w.Title, w.Labels = said(w.Title), words(w.Labels)
		w.Calcs, w.Columns = slices.Clone(w.Calcs), slices.Clone(w.Columns)
		for k := range w.Calcs {
			w.Calcs[k].Name = said(w.Calcs[k].Name)
		}
		for k := range w.Columns {
			w.Columns[k].Name, w.Columns[k].Labels = said(w.Columns[k].Name), words(w.Columns[k].Labels)
		}
	}
	return p
}

// modelRemoval asks before a model is deleted: the devices that follow it go on as they are.
type modelRemoval struct {
	dlg        kit.Dialog
	file, name string
	devices    int
	yes, no    widget.Clickable
}

func (u *ui) modelRemovalView(gtx C, r *modelRemoval) {
	p := u.watching.library
	th, tr := u.th, u.tr
	if r.dlg.Dismissed(gtx) || r.no.Clicked(gtx) {
		p.removing = nil
		return
	}
	if r.yes.Clicked(gtx) {
		p.removing = nil
		p.open, p.pane = "", nil
		_, given := p.next[r.file]
		src, may := u.app, u.may(accounts.Admin)
		go func() {
			err := src.DeletePreset(r.file)
			if err == nil && given && may {
				err = src.GiveNext(nil, r.file)
			}
			if err != nil {
				u.failed(err)
			}
			u.m.post(u.readModels)
		}()
		return
	}
	th.Dialog(&r.dlg, tr.T("native.models.removeTitle", "model", r.name)).WithIcon("trash-2").Wide(460).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(13, th.C.Text, tr.T("native.models.removeSure", "count", r.devices)).Wrapped(6).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
				layout.Rigid(th.Button(&r.no, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(th.Button(&r.yes, kit.Danger, tr.T("common.delete")).Layout))
		})
}

// importPresets asks for files, and takes those that are models.
func (u *ui) importPresets() {
	files, src := u.files, u.app
	if files == nil {
		u.failed(errNoDialogs)
		return
	}
	go func() {
		paths, err := files.OpenFiles(app.FileDialog{Title: "Add models",
			Filters: []app.FileFilter{{DisplayName: "Models", Pattern: "*.json;*"}}})
		if err != nil {
			u.failed(err)
			return
		}
		last := ""
		for _, r := range src.ImportPresetFiles(paths) {
			switch {
			case !r.Success:
				u.m.tell(message{text: r.FileName + ": " + cmpOr(u.refusal(r.Code), r.Error)}, kit.StateBad)
			case r.Problems > 0:
				last = r.FileName
				u.m.tell(message{key: "preset.importedWithProblems", args: []any{"file", r.FileName, "count", r.Problems}}, kit.StateWarn)
			case !r.Skipped:
				last = r.FileName
				u.m.tell(message{key: "preset.imported", args: []any{"file", r.FileName}}, kit.StateGood)
			}
		}
		u.m.post(func() {
			u.readModels()
			if last != "" && u.watching.library != nil {
				u.openModel(last)
			}
		})
	}()
}
