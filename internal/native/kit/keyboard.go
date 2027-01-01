package kit

import (
	"image"
	"image/color"
	"slices"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"SnmpLens/internal/native/a11y"
)

// Where the keyboard goes. Gio's Tab goes through everything that can be pressed, in the
// order it is drawn: each of the lines of a list, each tab of a row of them, and what a
// dialog covers. Here it goes from one thing to the next as in any window: a choice among
// several is one stop, whose options the arrows go through; a list is one, which has keys
// of its own; F6 goes from one part of the window to the next; and a dialog keeps the
// keyboard until it closes, which gives it back where it was.
//
// Gio gives its order to nobody (a11y.Order). Were it no longer found, its own Tab is what
// there would be again.

type keyboard struct {
	// at is what had the keyboard at the end of the last frame.
	at event.Tag
	// over are the dialogs that are open, each with what had it before. unsure says that
	// the one on top was not drawn long enough to know what is in it.
	over   []keyboardUnder
	unsure bool
	// parts are where each part of the window begins, of which drawn are in this frame.
	parts [8]part
	drawn int
	// covers are where what something covers begins and ends, two for each.
	covers  [4]part
	covered int
	// inner are what is reached another way than by Tab, and groups what is one stop.
	inner  []event.Tag
	groups []keyGroup
	// was is what the keyboard went through, and lost what had it, when that went from
	// under it: a button that became another for as long as something runs.
	was  []event.Tag
	lost event.Tag
	// part is the one it was in, and stood where it was put for whoever does not see that
	// the page has become another.
	part  int
	stood event.Tag
	// panel is the Popover drawn in this frame, and opened the one before, by opener: what
	// Tab comes from and goes back to, and what has the keyboard again once it closes.
	panel, opened, opener event.Tag
	inPanel               bool
	// reveal asks for what has it now to be scrolled to.
	reveal bool
}

type part struct{ _ byte } // of some size, or two would be at one address

type keyboardUnder struct {
	d    *Dialog
	back event.Tag
}

// keyGroup is several things among which the arrows go: stop is the one Tab goes to, and
// across how many there are on a line, 0 for one line or one column of them.
type keyGroup struct {
	tags         []event.Tag
	stop, across int
	// rows is the list they are the lines of, where they are, and of what they were added by.
	rows *Rows
	of   event.Tag
}

// begin is the start of a frame.
func (k *keyboard) begin() {
	k.drawn, k.covered, k.inner, k.groups, k.panel = 0, 0, k.inner[:0], k.groups[:0], nil
}

// inner says that what is pressed there has its keys from what it is in.
func (th *Theme) inner(tag event.Tag) { th.keyboard.inner = append(th.keyboard.inner, tag) }

// group makes one stop of the options of a choice.
func (th *Theme) group(c *Choice, from, n, across int) {
	g := keyGroup{tags: make([]event.Tag, n), across: across}
	for i := range n {
		g.tags[i] = c.click(from + i)
		if c.Selected == from+i {
			g.stop = i
		}
	}
	th.keyboard.groups = append(th.keyboard.groups, g)
}

// together makes one stop of tags, the first of them.
func (th *Theme) together(tags []event.Tag) {
	if len(tags) > 1 {
		th.keyboard.groups = append(th.keyboard.groups, keyGroup{tags: tags})
	}
}

// among adds one to the group of what they are of, as they are drawn.
func (k *keyboard) among(of, tag event.Tag, chosen bool) {
	if of == nil {
		return
	}
	i := slices.IndexFunc(k.groups, func(g keyGroup) bool { return g.of == of })
	if i < 0 {
		i = len(k.groups)
		k.groups = append(k.groups, keyGroup{of: of})
	}
	g := &k.groups[i]
	if g.tags = append(g.tags, tag); chosen {
		g.stop = len(g.tags) - 1
	}
}

// menuKey is the key that opens the menu of what the keyboard is on, for whoever has no
// pointer to press it with.
func menuKey(of event.Tag) key.Filter {
	return key.Filter{Focus: of, Name: key.NameF10, Required: key.ModShift}
}

// pressUnder has a menu that is opened next be under what has that tag, as if it had been
// pressed there.
func (th *Theme) pressUnder(gtx C, tag event.Tag) {
	if at, ok := a11y.Where(gtx.Source, tag); ok {
		th.pressAt = image.Pt(at.Min.X+min(gtx.Dp(24), at.Dx()/2), at.Max.Y)
	}
}

// Part says that a part of the window begins here: where F6 goes, to the first of what
// the keyboard goes through from there.
func (th *Theme) Part(gtx C) {
	k := &th.keyboard
	if k.drawn < len(k.parts) {
		mark(gtx, &k.parts[k.drawn])
		k.drawn++
	}
}

// Covered lays out w, which what is drawn next covers though it is no dialog: a list that
// drops over the page. Neither the keyboard nor a screen reader goes in it.
func (th *Theme) Covered(gtx C, w layout.Widget) D {
	k := &th.keyboard
	if k.covered+2 > len(k.covers) {
		return w(gtx)
	}
	edge := func() {
		mark(gtx, &k.covers[k.covered])
		k.covered++
	}
	edge()
	dims := th.As(gtx, a11y.Said{Role: a11y.Hidden}, w)
	edge()
	return dims
}

// Scrim is over what something open covers, and closes it when it is pressed: for whoever
// has a pointer, since Escape does the same.
func (th *Theme) Scrim(gtx C, click *widget.Clickable, wash color.NRGBA) D {
	th.inner(click)
	return th.As(gtx, a11y.Said{Role: a11y.Hidden}, func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			paint.FillShape(gtx.Ops, wash, clip.Rect{Max: gtx.Constraints.Max}.Op())
			return D{Size: gtx.Constraints.Max}
		})
	})
}

// order is what the keyboard goes through, or what of it is drawn in over or after it,
// less what something covers.
func (k *keyboard) order(gtx C, over event.Tag) ([]event.Tag, bool) {
	all, known := a11y.Order(gtx.Source, over)
	for i := 0; i+1 < k.covered; i += 2 {
		under := a11y.Between(gtx.Source, &k.covers[i], &k.covers[i+1])
		all = slices.DeleteFunc(all, func(t event.Tag) bool { return under[t] })
	}
	return all, known
}

// KeepKeyboard is called at the end of a frame, once everything read its keys.
func (th *Theme) KeepKeyboard(gtx C) {
	k := &th.keyboard
	all, known := k.order(gtx, nil)
	if !known {
		return
	}
	now := k.dialogs(gtx, th.dialogs, all, focusOf(gtx, all))
	switch {
	case now != nil && now == k.stood && k.lost != nil:
		if len(th.dialogs) == 0 && slices.Contains(all, k.lost) {
			now, k.stood = k.lost, nil
			gtx.Execute(key.FocusCmd{Tag: now})
		}
	case now != nil:
		k.lost, k.stood = nil, nil
	case k.at != nil && !slices.Contains(all, k.at):
		if k.lost = k.at; k.inPanel && slices.Contains(all, k.opener) {
			k.lost = k.opener
		}
		if th.used.hears {
			gtx.Execute(op.InvalidateCmd{}) // what gives it to something in this frame is seen in the next
		}
	case k.at != nil: // taken from it by a press elsewhere
		k.lost = nil
	case k.lost != nil && th.used.hears && len(th.dialogs) == 0:
		// Somebody who sees the window sees where they were.
		if slices.Contains(all, k.lost) {
			now = k.lost // it is back
		} else if k.turned(all) {
			now = k.beside(gtx, all, false)
			k.stood, k.reveal = now, now != nil
		}
		if now != nil {
			gtx.Execute(key.FocusCmd{Tag: now})
		}
	}
	top := event.Tag(nil)
	if n := len(th.dialogs); n > 0 {
		top = th.dialogs[n-1]
	}
	if k.panel != k.opened {
		if k.opened = k.panel; k.panel != nil {
			k.opener, k.inPanel = now, false
		}
	}
	var panel []event.Tag
	if k.panel != nil && top == nil {
		panel, _ = k.order(gtx, k.panel)
		if now != nil && now != k.at && !slices.Contains(panel, now) {
			k.opener = now // another button of the bar, pressed: the panel is that one's
		}
	}
	filters := []event.Filter{key.Filter{Name: key.NameTab, Optional: key.ModShift}, key.Filter{Name: key.NameF6, Optional: key.ModShift}}
	for i := range k.groups { // a line that had to be scrolled to
		if r := k.groups[i].rows; r != nil && r.want > 0 {
			if to := r.wanted(&k.groups[i], all); to != nil {
				now, k.reveal, k.lost = to, true, nil
				gtx.Execute(key.FocusCmd{Tag: to})
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	g := k.groupOf(now)
	if g != nil {
		names := []key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow, key.NameHome, key.NameEnd}
		if r := g.rows; r != nil {
			names, r.last = rowKeys, r.lines[slices.Index(g.tags, now)].at
		}
		for _, name := range names {
			filters = append(filters, key.Filter{Focus: now, Name: name})
		}
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		var to event.Tag
		back := e.Modifiers.Contain(key.ModShift)
		switch {
		case e.Name == key.NameTab:
			in := all
			if top != nil {
				in, _ = k.order(gtx, top)
			}
			switch to = k.next(gtx, in, now, back); {
			case now == nil && k.lost != nil:
				to = k.beside(gtx, in, back)
			case len(panel) == 0 || k.opener == nil:
			case now == k.opener && !back:
				to = k.next(gtx, panel, nil, false)
			case back && slices.Contains(panel, now) && !slices.Contains(panel, to):
				to = k.opener
			}
		case e.Name == key.NameF6 && top == nil:
			to = k.nextPart(gtx, all, now, back)
		case g != nil:
			if g.rows == nil {
				to = g.arrow(all, now, e.Name)
			} else if to = g.rows.arrow(g, all, now, e.Name); to == nil {
				gtx.Execute(op.InvalidateCmd{})
			}
		}
		if to != nil {
			now, k.reveal = to, true
			gtx.Execute(key.FocusCmd{Tag: to})
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if now != nil && (k.panel != nil || now != k.at) {
		k.inPanel = slices.Contains(panel, now)
	}
	if now != nil {
		if k.was = all; now != k.at {
			k.part = k.partOf(gtx, now)
		}
	}
	k.at = now
}

// turned says that the page has become another, and not only what had the keyboard: what
// was beside it is gone too.
func (k *keyboard) turned(all []event.Tag) bool {
	at := slices.Index(k.was, k.lost)
	return at > 0 && !slices.Contains(all, k.was[at-1]) || at >= 0 && at+1 < len(k.was) && !slices.Contains(all, k.was[at+1])
}

// within is what the keyboard goes through in a part of the window, up to whichever is drawn
// next: a row lays out what has a size of its own first, so they are not in the order they
// were said.
func (k *keyboard) within(gtx C, part int) []event.Tag {
	if part < 0 || part >= k.drawn {
		return nil
	}
	from, _ := k.order(gtx, &k.parts[part])
	in := slices.Clone(from)
	for i := range k.drawn {
		if after, _ := k.order(gtx, &k.parts[i]); len(after) < len(from) {
			in = slices.DeleteFunc(in, func(t event.Tag) bool { return slices.Contains(after, t) })
		}
	}
	return in
}

// partOf is the part of the window something is in, -1 for none.
func (k *keyboard) partOf(gtx C, tag event.Tag) int {
	for i := range k.drawn {
		if slices.Contains(k.within(gtx, i), tag) {
			return i
		}
	}
	return -1
}

// beside is where Tab goes from what is no longer there, or is again.
func (k *keyboard) beside(gtx C, in []event.Tag, back bool) event.Tag {
	if slices.Contains(in, k.lost) {
		return k.next(gtx, in, k.lost, back)
	}
	step, page := 1, k.within(gtx, k.part)
	if back {
		step = -1
	}
	for at := slices.Index(k.was, k.lost) + step; at > 0 && at < len(k.was); at += step {
		if t := k.was[at]; slices.Contains(in, t) {
			if len(page) > 0 && !slices.Contains(page, t) {
				break // in another part: this one has become another page
			}
			return k.next(gtx, in, in[(slices.Index(in, t)-step+len(in))%len(in)], back)
		}
	}
	if len(page) > 0 && slices.Contains(in, page[0]) {
		return k.next(gtx, page, nil, back)
	}
	return k.next(gtx, in, nil, back)
}

// Writes says that the keyboard is on something text is typed in, whose letters are not
// for the window.
func (th *Theme) Writes() bool {
	switch th.keyboard.at.(type) {
	case nil, *widget.Clickable, *widget.Bool, *Table, *Tree, *Pairs, *Slider:
		return false
	}
	return true
}

// dialogs takes the keyboard from what a dialog covers, and gives it back once it closes.
func (k *keyboard) dialogs(gtx C, open []*Dialog, all []event.Tag, now event.Tag) event.Tag {
	for n := len(k.over) - 1; n >= 0 && !slices.Contains(open, k.over[n].d); n-- {
		gone := k.over[n]
		k.over = k.over[:n]
		in, _ := a11y.Order(gtx.Source, gone.d)
		if gone.back != nil && (now == nil || slices.Contains(in, now)) {
			gtx.Execute(key.FocusCmd{Tag: gone.back})
			now = gone.back
		}
	}
	if len(open) == 0 {
		return now
	}
	top := open[len(open)-1]
	if !slices.ContainsFunc(k.over, func(u keyboardUnder) bool { return u.d == top }) {
		k.over, k.unsure = append(k.over, keyboardUnder{top, k.at}), true
	}
	if now == nil || now == k.at && !k.unsure {
		return now
	}
	in, known := a11y.Order(gtx.Source, top)
	k.unsure = !known
	if known && !slices.Contains(in, now) {
		gtx.Execute(key.FocusCmd{})
		return nil
	}
	return now
}

func (k *keyboard) groupOf(tag event.Tag) *keyGroup {
	if tag == nil {
		return nil
	}
	for i := range k.groups {
		if slices.Contains(k.groups[i].tags, tag) {
			return &k.groups[i]
		}
	}
	return nil
}

// next is where Tab goes from now among in, what the keyboard may go to.
func (k *keyboard) next(gtx C, in []event.Tag, now event.Tag, back bool) event.Tag {
	passed := map[event.Tag]bool{}
	for _, t := range k.inner {
		passed[t] = true
	}
	for _, g := range k.groups {
		stop := g.stop
		if g.rows != nil {
			g.rows.aside(gtx, now, in, passed)
			continue
		}
		if i := slices.Index(g.tags, now); i >= 0 {
			stop = i
		} else if !slices.Contains(in, g.tags[stop]) { // scrolled away
			stop = max(0, slices.IndexFunc(g.tags, func(t event.Tag) bool { return slices.Contains(in, t) }))
		}
		for i, t := range g.tags {
			passed[t] = passed[t] || i != stop
		}
	}
	passed[now] = false
	at, step := slices.Index(in, now), 1
	if back {
		step = -1
		if at < 0 {
			at = 0
		}
	}
	for range in {
		if at = (at + step + len(in)) % len(in); !passed[in[at]] {
			return in[at]
		}
	}
	return nil
}

// arrow is where one goes from now.
func (g *keyGroup) arrow(all []event.Tag, now event.Tag, name key.Name) event.Tag {
	at, line := slices.Index(g.tags, now), max(g.across, 1)
	step := 1
	switch name {
	case key.NameLeftArrow:
		step = -1
	case key.NameUpArrow:
		step = -line
	case key.NameDownArrow:
		step = line
	case key.NameHome:
		at, step = -1, 1
	case key.NameEnd:
		at, step = len(g.tags), -1
	}
	for at += step; at >= 0 && at < len(g.tags); at += step {
		if slices.Contains(all, g.tags[at]) { // one that takes no input is stepped over
			return g.tags[at]
		}
	}
	return nil
}

// nextPart is where F6 goes from what has the keyboard now.
func (k *keyboard) nextPart(gtx C, all []event.Tag, now event.Tag, back bool) event.Tag {
	var first []event.Tag // of each part with something in it
	at := -1
	for i := range k.drawn {
		in, known := k.order(gtx, &k.parts[i])
		if !known || len(in) == 0 {
			continue
		}
		begins := slices.Index(all, in[0])
		to := k.next(gtx, in, nil, false)
		if to == nil || slices.Contains(first, to) {
			continue
		}
		first = append(first, to)
		if now != nil && slices.Index(all, now) >= begins {
			at = len(first) - 1
		}
	}
	switch {
	case len(first) == 0:
		return nil
	case !back:
		return first[(at+1)%len(first)]
	case at <= 0:
		return first[len(first)-1]
	}
	return first[at-1]
}

func focusOf(gtx C, order []event.Tag) event.Tag {
	for _, t := range order {
		if gtx.Focused(t) {
			return t
		}
	}
	return nil
}

// revealFocus scrolls to what the keyboard was given, as Gio's own Tab does.
func (th *Theme) revealFocus(gtx C) {
	if !th.keyboard.reveal {
		return
	}
	th.keyboard.reveal = false
	all, _ := a11y.Order(gtx.Source, nil)
	if r := a11y.Router(gtx.Source); r != nil && focusOf(gtx, all) != nil {
		r.RevealFocus(image.Rectangle{Max: gtx.Constraints.Max})
	}
}
