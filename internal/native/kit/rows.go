package kit

import (
	"image"
	"slices"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/a11y"
)

// Rows is a list whose lines a page draws, each with something that is pressed. It is one
// stop of the keyboard: the arrows, Home, End and the pages go from line to line, drawn or
// not, and Tab through what else there is on the line they are on, then out of the list.
type Rows struct {
	widget.List
	// lines are those drawn, and was those of the frame before, which is the one that says
	// what each has: from where it begins to where the next one does, or to end.
	lines, was []rowLine
	areas      []*rowArea
	end        rowArea
	count      int
	key        func(i int) event.Tag
	// last is the line the keyboard was on, want the one it goes to once it is drawn,
	// counted from 1, and waited for how many frames that was waited for.
	last, want, waited int
}

type rowLine struct {
	at    int
	tag   event.Tag
	begin *rowArea
}

type rowArea struct{ _ byte }

// mark is a place in the order things are drawn, where nothing is pressed.
func mark(gtx C, tag event.Tag) {
	defer clip.Rect{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}

// Rows draws n lines. key is what is pressed on line i, nil where there is nothing: what is
// drawn above the lines and scrolls with them.
func (th *Theme) Rows(gtx C, r *Rows, n int, key func(i int) event.Tag, line layout.ListElement) D {
	for _, l := range r.was {
		r.areas = append(r.areas, l.begin)
	}
	r.lines, r.was, r.count, r.key = r.was[:0], r.lines, n, key
	g := keyGroup{rows: r}
	dims := material.List(th.Material(), &r.List).Layout(gtx, n, func(gtx C, i int) D {
		tag := key(i)
		if tag == nil {
			return line(gtx, i)
		}
		if len(r.areas) == 0 {
			r.areas = append(r.areas, new(rowArea))
		}
		l := rowLine{i, tag, r.areas[len(r.areas)-1]}
		r.areas, r.lines = r.areas[:len(r.areas)-1], append(r.lines, l)
		mark(gtx, l.begin)
		return line(gtx, i)
	})
	mark(gtx, &r.end)
	// Gio lays out a line above the others last, and some it does not draw: of those out of
	// sight, it draws the one before and the one after, for the keyboard to go to.
	slices.SortFunc(r.lines, func(a, b rowLine) int { return a.at - b.at })
	r.lines = slices.DeleteFunc(r.lines, func(l rowLine) bool {
		out := l.at < r.Position.First-1 || l.at > r.Position.First+r.Position.Count
		if out {
			r.areas = append(r.areas, l.begin)
		}
		return out
	})
	for _, l := range r.lines {
		g.tags = append(g.tags, l.tag)
	}
	if len(g.tags) > 0 {
		th.keyboard.groups = append(th.keyboard.groups, g)
	}
	return dims
}

// aside has Tab pass over what the lines have, but the one the keyboard is on, or comes to.
func (r *Rows) aside(gtx C, now event.Tag, in []event.Tag, passed map[event.Tag]bool) {
	on, has := -1, make([]map[event.Tag]bool, len(r.was))
	for i := range r.was {
		to := &r.end
		if i+1 < len(r.was) {
			to = r.was[i+1].begin
		}
		if has[i] = a11y.Between(gtx.Source, r.was[i].begin, to); now != nil && has[i][now] {
			on = i
		}
	}
	for i, tags := range has {
		for t := range tags {
			passed[t] = passed[t] || i != on
		}
	}
	if on >= 0 {
		return
	}
	for i, l := range r.was {
		if slices.Contains(in, l.tag) && (on < 0 || l.at == r.last) {
			on = i
		}
	}
	if on >= 0 {
		passed[r.was[on].tag] = false
	}
}

// drawn is where in the lines drawn that one is.
func (r *Rows) drawn(line int) int {
	return slices.IndexFunc(r.lines, func(l rowLine) bool { return l.at == line })
}

var rowKeys = []key.Name{key.NameUpArrow, key.NameDownArrow, key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown}

// arrow is where one goes from now, or nothing yet when that line is to be scrolled to.
func (r *Rows) arrow(g *keyGroup, all []event.Tag, now event.Tag, name key.Name) event.Tag {
	line, step, page := r.lines[slices.Index(g.tags, now)].at, 1, max(1, r.Position.Count-2)
	switch name {
	case key.NameUpArrow:
		line, step = line-1, -1
	case key.NameDownArrow:
		line++
	case key.NameHome:
		line = 0
	case key.NameEnd:
		line, step = r.count-1, -1
	case key.NamePageUp:
		line = max(0, line-page)
	case key.NamePageDown:
		line, step = min(r.count-1, line+page), -1
	}
	for ; line >= 0 && line < r.count && r.key(line) == nil; line += step {
	}
	if line < 0 { // what is above the lines is seen again
		r.ScrollTo(0)
	}
	if line < 0 || line >= r.count {
		return nil
	}
	if i := r.drawn(line); i >= 0 && slices.Contains(all, g.tags[i]) {
		return g.tags[i]
	}
	if first := r.Position.First; line < first {
		r.ScrollTo(line)
	} else if line >= first+r.Position.Count {
		r.ScrollBy(float32(line - first - r.Position.Count + 1))
	}
	r.want, r.waited = line+1, 0
	return nil
}

// wanted is what is on the line asked for, once the keyboard can go to it.
func (r *Rows) wanted(g *keyGroup, all []event.Tag) event.Tag {
	i := r.drawn(r.want - 1)
	if i >= 0 && slices.Contains(all, g.tags[i]) {
		r.want = 0
		return g.tags[i]
	}
	if r.waited++; r.waited > 4 { // it takes no input
		r.want = 0
	}
	return nil
}

// Stop is a line with nothing to press that the keyboard goes to all the same, to be read.
type Stop struct{ _ byte }

// Stop draws w as one, said as name.
func (th *Theme) Stop(gtx C, s *Stop, name string, w layout.Widget) D {
	for { // it takes the keyboard, and no key
		if _, ok := gtx.Event(key.FocusFilter{Target: s}); !ok {
			break
		}
	}
	on := gtx.Focused(s)
	return th.As(gtx, a11y.Said{Role: a11y.Text, Key: s, Takes: s, Name: name, State: active(on)}, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := w(gtx)
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		defer clip.Rect(r).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, s)
		call.Add(gtx.Ops)
		if on {
			Outline(gtx, th.C.Accent, r, gtx.Dp(4), gtx.Dp(1))
		}
		return dims
	})
}
