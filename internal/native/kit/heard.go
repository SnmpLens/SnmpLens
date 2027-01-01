package kit

import (
	"image"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"SnmpLens/internal/native/a11y"
)

// Hear has the components say what they are, for a screen reader: off, and none is
// running nearly always, they draw as they did and say nothing.
func (th *Theme) Hear(on bool) { th.used.hears = on }

// Hears says whether they do.
func (th *Theme) Hears() bool { return th.used.hears }

// Heard is what they said in the frame that was just laid out.
func (th *Theme) Heard() []a11y.Said { return th.heard }

// As lays w out and says what it is. A page says so of what it draws itself, and of the
// parts it is made of; what it asks the kit for says it already.
func (th *Theme) As(gtx C, s a11y.Said, w layout.Widget) D {
	if !th.used.hears {
		return w(gtx)
	}
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()
	th.say(gtx, s, dims.Size, call)
	return dims
}

// Is is w that says what it is, to be laid out later.
func (th *Theme) Is(s a11y.Said, w layout.Widget) layout.Widget {
	return func(gtx C) D { return th.As(gtx, s, w) }
}

func (th *Theme) say(gtx C, s a11y.Said, size image.Point, call op.CallOp) {
	th.heard = append(th.heard, s.Sized(size))
	area := clip.Rect(image.Rectangle{Max: size}.Inset(-a11y.Margin)).Push(gtx.Ops)
	semantic.DescriptionOp(a11y.Mark(len(th.heard) - 1)).Add(gtx.Ops)
	call.Add(gtx.Ops)
	area.Pop()
}

// saying is As for a component, which works out what it says only when it is heard.
func (th *Theme) saying(gtx C, s func() a11y.Said, w layout.Widget) D {
	if !th.used.hears {
		return w(gtx)
	}
	return th.As(gtx, s(), w)
}

// Named gives w a name, for what is only a picture: a button with an icon and no tip.
func (th *Theme) Named(gtx C, name string, w layout.Widget) D {
	return th.As(gtx, a11y.Said{Role: a11y.Nothing, Name: name}, w)
}

// Pictured is a button that has nothing but a picture, named by what the picture means
// (Glyph) unless a tip says more.
func (th *Theme) Pictured(gtx C, icon string, click *widget.Clickable, w layout.Widget) D {
	return th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Button, Key: click, Picture: th.picture(icon), State: active(gtx.Focused(click))}
	}, w)
}

// Folding lays w out as the head of something that click opens and closes, whose name is
// what is written in it.
func (th *Theme) Folding(gtx C, click *widget.Clickable, open bool, w layout.Widget) D {
	return th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Button, Key: click, State: a11y.Opens | a11y.Open.When(open) | active(gtx.Focused(click))}
	}, func(gtx C) D { return click.Layout(gtx, w) })
}

// Among lays w out in click as one of several that are drawn by a page, of which one is
// chosen. name is what it is called when what is written in it does not say it, and of
// what they all are of, which makes one stop of the keyboard of them: nil in a Rows, whose
// lines are one already.
func (th *Theme) Among(gtx C, of event.Tag, click *widget.Clickable, name string, chosen bool, w layout.Widget) D {
	th.keyboard.among(of, click, chosen)
	return th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Option, Key: click, Name: name, State: a11y.Selects | a11y.Selected.When(chosen) | active(gtx.Focused(click))}
	}, func(gtx C) D { return click.Layout(gtx, w) })
}

// Written is a text of several lines that is no field of ours, with what is in it.
func (th *Theme) Written(gtx C, tag event.Tag, name string, in func() a11y.Typed, w layout.Widget) D {
	return th.saying(gtx, func() a11y.Said {
		typed := in()
		return a11y.Said{Role: a11y.Entry, Key: tag, Takes: tag, Name: name, State: a11y.Lines | active(gtx.Focused(tag)), Typed: &typed}
	}, w)
}

// Ticked is a box drawn by a page, ticked or not, and what it is the box of.
func (th *Theme) Ticked(gtx C, click *widget.Clickable, on bool, name string, w layout.Widget) D {
	return th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Checkbox, Key: click, Name: name, State: a11y.Ticks | a11y.Ticked.When(on) | active(gtx.Focused(click))}
	}, w)
}

// Grip is the edge of a part of the window, which the arrows move once it has the
// keyboard: glyph is what it changes, and now how much there is between least and most.
// area is where it is, and add what takes its presses there.
func (th *Theme) Grip(gtx C, tag event.Tag, glyph string, least, most, now float64, area image.Rectangle, add func()) {
	if !th.used.hears {
		add()
		return
	}
	defer op.Offset(area.Min).Push(gtx.Ops).Pop()
	s := a11y.Said{Role: a11y.Slider, Key: tag, Takes: tag, Picture: th.picture(glyph), State: active(gtx.Focused(tag)),
		Range: &a11y.Range{Min: least, Max: max(most, now), Step: 10, At: now}}
	th.As(gtx, s, func(gtx C) D {
		defer op.Offset(area.Min.Mul(-1)).Push(gtx.Ops).Pop() // what it is dragged by is where it was
		add()
		return D{Size: area.Size()}
	})
}

// Region is a part of the window with a name: the toolbar, the panel at its side. F6 goes
// from one to the next (KeepKeyboard).
func (th *Theme) Region(gtx C, name string, w layout.Widget) D {
	th.Part(gtx)
	return th.As(gtx, a11y.Said{Role: a11y.Group, Name: name}, w)
}

// Tell has a screen reader say something at once: what came of something asked for, which
// whoever sees the window sees come. What a toast says is said already.
func (th *Theme) Tell(text string) {
	if th.used.hears && text != "" {
		th.told = append(th.told, text)
	}
}

// Offer is what a list opened by a field is on, while the keyboard stays in the field: the
// list is not gone to, and whoever does not see it would choose in it without knowing what.
type Offer struct {
	what, told string
	since      time.Time
}

// offerPause is for how long nothing changes before it is said: each letter typed is said
// too, and would be cut short.
const offerPause = 700 * time.Millisecond

// Offers has what the list is on said, "" for a list that is closed: at once when an arrow
// went there, and once the typing pauses otherwise.
func (th *Theme) Offers(gtx C, o *Offer, what string, moved bool) {
	if !th.used.hears || what == "" {
		*o = Offer{}
		return
	}
	if o.what != what {
		o.what, o.since = what, gtx.Now
	}
	if o.what == o.told {
		return
	}
	if left := offerPause - gtx.Now.Sub(o.since); left > 0 && !moved {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left)})
		return
	}
	o.told = what
	th.Tell(what)
}

// Told is what there is to say since it was last asked.
func (th *Theme) Told() []string {
	t := th.told
	th.told = nil
	return t
}

func (th *Theme) picture(icon string) string {
	if th.Glyph == nil || icon == "" {
		return ""
	}
	return th.Glyph(icon)
}

// active is the state of what the keyboard is on.
func active(on bool) a11y.State { return a11y.Active.When(on) }
