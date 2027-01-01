package native

import (
	"image"
	"strings"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

const (
	assistantWidth    unit.Dp = 380
	minAssistantWidth unit.Dp = 300
	maxAssistantWidth unit.Dp = 720
	// besideAssistant is what the page keeps for the panel to be beside it;
	// with less, the panel is over it.
	besideAssistant unit.Dp = 560
)

// withAssistant puts the panel at the right of what w draws.
func (u *ui) withAssistant(gtx C, w layout.Widget) D {
	p := u.m.assist
	if !p.open {
		return w(gtx)
	}
	size := gtx.Constraints.Max
	u.resizeAssistant(gtx)
	width := p.width
	if width == 0 {
		width = assistantWidth
	}
	// Beside the page it gives way to it, as far as its own least width; over
	// it, it is as wide as it was dragged.
	room := size.X - gtx.Dp(besideAssistant)
	p.over = room < gtx.Dp(minAssistantWidth)
	at := size.X - min(gtx.Dp(width), room)
	if p.over {
		at = max(size.X-gtx.Dp(width), 0)
	}
	page := gtx
	if !p.over {
		page.Constraints = layout.Exact(image.Pt(at, size.Y))
	}
	w(page)
	st := op.Offset(image.Pt(at, 0)).Push(gtx.Ops)
	g := gtx
	g.Constraints = layout.Exact(image.Pt(size.X-at, size.Y))
	u.assistantView(g)
	st.Pop()
	return D{Size: size}
}

// resizeAssistant is the handle on the panel's left edge. Its place is read
// against the width last drawn: the panel's own coordinates move with it.
func (u *ui) resizeAssistant(gtx C) {
	p := u.m.assist
	set := func(px float32) {
		p.width = max(minAssistantWidth, min(maxAssistantWidth, unit.Dp(px/gtx.Metric.PxPerDp)))
	}
	for {
		ev, ok := p.resize.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			p.grab = ev.Position.X
			gtx.Execute(key.FocusCmd{Tag: &p.resize})
		case pointer.Drag:
			set(float32(p.drawnAt) - (ev.Position.X - p.grab))
		}
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: &p.resize},
			key.Filter{Focus: &p.resize, Name: key.NameLeftArrow},
			key.Filter{Focus: &p.resize, Name: key.NameRightArrow},
		)
		if !ok {
			break
		}
		if e, is := ev.(key.Event); is && e.State == key.Press {
			step := float32(gtx.Dp(20))
			if e.Name == key.NameRightArrow {
				step = -step
			}
			set(float32(p.drawnAt) + step)
		}
	}
}

func (u *ui) assistantView(gtx C) D {
	p, th, tr, c := u.m.assist, u.th, u.tr, u.th.C
	size := gtx.Constraints.Max
	p.drawnAt = size.X
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, c.Card)
	// The panel takes the pointer: over the page, a click in it is not the
	// page's.
	event.Op(gtx.Ops, p)
	line := image.Rect(0, 0, gtx.Dp(1), size.Y)
	paint.FillShape(gtx.Ops, c.Border, clip.Rect(line).Op())

	layout.Inset{Left: 14, Right: 10, Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "message-square", 16, c.Accent) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, th.Label(13, c.Text, tr.T("native.assistant.title")).Bold().Layout),
					layout.Rigid(func(gtx C) D {
						if len(p.entries) == 0 || !p.found {
							return D{}
						}
						return th.Tip(&p.freshTip, tr.T("native.assistant.fresh")).Layout(gtx, th.IconButton(&p.fresh, "plus").Layout)
					}),
					layout.Rigid(th.IconButton(&p.hide, "x").Layout),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min = gtx.Constraints.Max
				if len(p.entries) == 0 {
					if !p.found {
						return D{Size: gtx.Constraints.Max}
					}
					return u.assistantWelcome(gtx)
				}
				waiting := p.answering && u.assistantWaits()
				n := len(p.entries)
				if waiting {
					n++
				}
				return material.List(th.Material(), &p.list).Layout(gtx, n, func(gtx C, i int) D {
					if i == len(p.entries) {
						return u.assistantWaiting(gtx)
					}
					return u.chatView(gtx, i)
				})
			}),
			layout.Rigid(func(gtx C) D {
				if !p.found { // there is nobody to ask: only what came from outside
					return layout.Inset{Top: 8}.Layout(gtx, th.Label(12, c.Muted, tr.T("native.assistant.outsideOnly")).Wrapped(4).Layout)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.assistantAccess),
					layout.Rigid(u.screenView),
					layout.Rigid(u.attachedView),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(u.assistantQuestion),
				)
			}),
		)
	})

	// The handle, over the edge.
	area := image.Rect(0, 0, gtx.Dp(handleWidth), size.Y)
	th.Grip(gtx, &p.resize, "move-horizontal", float64(minAssistantWidth), float64(maxAssistantWidth), float64(gtx.Metric.PxToDp(size.X)), area, func() {
		defer clip.Rect(area).Push(gtx.Ops).Pop()
		p.resize.Add(gtx.Ops)
		event.Op(gtx.Ops, &p.resize)
		pointer.CursorColResize.Add(gtx.Ops)
	})
	if p.resize.Dragging() || gtx.Focused(&p.resize) {
		h := gtx.Dp(100)
		kit.Fill(gtx, c.Accent, image.Rect(gtx.Dp(2), (size.Y-h)/2, gtx.Dp(5), (size.Y+h)/2), gtx.Dp(2))
	}
	return D{Size: size}
}

// assistantWaits says nothing on screen shows the agent at work: no answer
// growing, no call under way.
func (u *ui) assistantWaits() bool {
	p := u.m.assist
	last := p.entries[len(p.entries)-1]
	return last.kind != chatAnswer && (last.kind != chatCall || last.done)
}

func (u *ui) assistantWaiting(gtx C) D {
	p, tr := u.m.assist, u.tr
	said := tr.T("native.assistant.thinking")
	if p.starting {
		said = tr.T("native.assistant.starting", "name", p.program.Name)
	}
	return layout.Inset{Top: 10}.Layout(gtx, u.th.Label(12.5, u.th.C.Muted, said).Layout)
}

// assistantWelcome is the panel before a question: what it is, who answers,
// what leaves the computer, and questions to start with.
func (u *ui) assistantWelcome(gtx C) D {
	p, th, tr, c := u.m.assist, u.th, u.tr, u.th.C
	rows := []layout.Widget{
		th.Label(13, c.Text, tr.T("native.assistant.intro")).Wrapped(6).Layout,
		th.Label(12, c.Muted, tr.T("native.assistant.runs", "name", p.program.Name)).Wrapped(8).Layout,
		layout.Spacer{Height: 4}.Layout,
	}
	for i, q := range u.readyQuestions() {
		rows = append(rows, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			click := &p.ready[i]
			return click.Layout(gtx, func(gtx C) D {
				m := op.Record(gtx.Ops)
				dims := layout.UniformInset(9).Layout(gtx, th.Label(12.5, c.TextLight, q).Wrapped(3).Layout)
				call := m.Stop()
				r := image.Rectangle{Max: dims.Size}
				if click.Hovered() {
					kit.Fill(gtx, c.Hover(), r, gtx.Dp(6))
				}
				kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
				call.Add(gtx.Ops)
				if gtx.Focused(click) {
					kit.FocusRing(gtx, th, dims.Size, gtx.Dp(6))
				}
				pointer.CursorPointer.Add(gtx.Ops)
				return dims
			})
		})
	}
	p.welcome.Axis = layout.Vertical
	return material.List(th.Material(), &p.welcome).Layout(gtx, 1, func(gtx C, _ int) D { return u.rows(gtx, 8, rows...) })
}

// assistantAccess says what is missing for the agent to answer about the
// devices, with the way to it.
func (u *ui) assistantAccess(gtx C) D {
	p, th, tr := u.m.assist, u.th, u.tr
	said := ""
	switch {
	case !p.accessRead:
	case !p.access.Enabled:
		said = tr.T("native.assistant.accessOff")
	case grantedTargets(p.access) == 0:
		said = tr.T("native.assistant.noTarget")
	}
	if said == "" {
		return D{}
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
		return u.rows(gtx, 6, u.note(said, true),
			th.Button(&p.allow, kit.Secondary, tr.T("native.assistant.openAccess")).WithIcon("plug").Smaller().Layout)
	})
}

func (u *ui) assistantQuestion(gtx C) D {
	p, th, tr := u.m.assist, u.th, u.tr
	off := p.accessRead && !p.access.Enabled
	return layout.Flex{Alignment: layout.End}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(160))
			return th.Field(&p.question, tr.T("native.assistant.placeholder")).Called(tr.T("native.assistant.title")).Rows(2).Off(off).Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			if p.answering {
				return th.Button(&p.stop, kit.Secondary, "").WithIcon("square").Off(p.stopping || p.session == nil).Layout(gtx)
			}
			return th.Button(&p.send, kit.Primary, "").WithIcon("arrow-up").Off(off || strings.TrimSpace(p.question.Text()) == "").Layout(gtx)
		}),
	)
}

// chatView is one entry of the conversation.
func (u *ui) chatView(gtx C, i int) D {
	p, th, tr, c := u.m.assist, u.th, u.tr, u.th.C
	e := p.entries[i]
	top := unit.Dp(12)
	if i == 0 {
		top = 0
	} else if e.kind == chatCall && p.entries[i-1].kind == chatCall && e.proposal == nil && p.entries[i-1].proposal == nil {
		top = 3
	}
	return layout.Inset{Top: top, Right: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		switch e.kind {
		case chatQuestion:
			m := op.Record(gtx.Ops)
			dims := layout.UniformInset(9).Layout(gtx, func(gtx C) D {
				said := th.Label(13, c.Text, u.anon.shownText(e.text)).Wrapped(0).Layout
				var over []layout.Widget
				if e.screen != "" {
					over = append(over, func(gtx C) D { return u.aboutLine(gtx, "eye", c.Muted, e.screen) })
				}
				if e.about != "" {
					over = append(over, func(gtx C) D { return u.aboutLine(gtx, "clipboard-list", c.Accent, e.about) })
				}
				return u.rows(gtx, 4, append(over, said)...)
			})
			call := m.Stop()
			kit.Fill(gtx, c.Cell, image.Rectangle{Max: dims.Size}, gtx.Dp(6))
			call.Add(gtx.Ops)
			return dims
		case chatCall:
			if e.proposal != nil && e.proposal.state != proposalChecking {
				return u.proposalView(gtx, e.proposal)
			}
			glyph, col := "loader-circle", c.Muted
			switch {
			case e.failed:
				glyph, col = "circle-x", c.Warn
			case e.done:
				glyph, col = "check", c.Good
			}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 2, Right: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 12, col) })
				}),
				layout.Flexed(1, th.Code(11, c.Muted, u.anon.shownText(e.text)).Wrapped(3).Layout),
			)
		case chatProblem:
			return u.note(u.anon.shownText(e.text), true)(gtx)
		case chatStopped:
			return th.Label(12, c.Muted, e.text).Layout(gtx)
		}
		shown := u.anon.shownText(e.text)
		if e.readFrom != shown {
			e.blocks, e.readFrom = parseNotes(shown), shown
			e.pages = pageLinks(e.blocks)
		}
		rows := make([]layout.FlexChild, 0, len(e.blocks)+1)
		for j := range e.blocks {
			rows = append(rows, layout.Rigid(func(gtx C) D { return u.noteView(gtx, e.blocks, j) }))
		}
		if !p.answering || i < len(p.entries)-1 {
			rows = append(rows, layout.Rigid(func(gtx C) D { return u.namesView(gtx, e) }))
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 6}.Layout(gtx, th.Button(&e.copy, kit.Tertiary, tr.T("common.copy")).WithIcon("copy").Smaller().Layout)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}
