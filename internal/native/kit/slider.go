package kit

import (
	"image"
	"math"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"SnmpLens/internal/native/a11y"
)

// Slider is the state of a level set by drawing it along: pressed where it
// should be, drawn, or moved by the arrows once it has the keyboard.
type Slider struct {
	// Value is where a person puts it, and Held that they have not let go.
	Value float64
	Held  bool
	// pointer says that it is the pointer that holds it, and not a key.
	pointer     bool
	moved, done bool
	hover       bool
	put         *float64
	// width is the way the knob goes and half its own half, at the last frame.
	width, half int
}

// Range is what a level goes between, and by.
type Range struct{ Min, Max, Step float64 }

func (r Range) round(v float64) float64 {
	step := r.Step
	if step <= 0 {
		step = (r.Max - r.Min) / 1000
	}
	if step > 0 {
		v = r.Min + math.Round((v-r.Min)/step)*step
	}
	return min(max(v, r.Min), r.Max)
}

// Update reads what was done since the last frame: whether the level moved, and
// whether whoever moved it let go. at is where it is now, which the arrows move
// it from.
func (s *Slider) Update(gtx C, r Range, at float64) (moved, done bool) {
	s.moved, s.done = false, false
	if !s.Held {
		s.Value = at
	}
	to := func(v float64) {
		if v = r.round(v); v != s.Value {
			s.Value, s.moved = v, true
		}
	}
	if s.put != nil {
		to(*s.put)
		s.put, s.done = nil, true
	}
	for {
		ev, ok := gtx.Event(
			pointer.Filter{Target: s, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Enter | pointer.Leave},
			key.FocusFilter{Target: s},
			key.Filter{Focus: s, Name: key.NameLeftArrow}, key.Filter{Focus: s, Name: key.NameRightArrow},
			key.Filter{Focus: s, Name: key.NameUpArrow}, key.Filter{Focus: s, Name: key.NameDownArrow},
			key.Filter{Focus: s, Name: key.NamePageUp}, key.Filter{Focus: s, Name: key.NamePageDown},
			key.Filter{Focus: s, Name: key.NameHome}, key.Filter{Focus: s, Name: key.NameEnd},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			switch e.Kind {
			case pointer.Enter:
				s.hover = true
			case pointer.Leave:
				s.hover = false
			case pointer.Press:
				if e.Buttons != pointer.ButtonPrimary && e.Source == pointer.Mouse {
					continue
				}
				gtx.Execute(key.FocusCmd{Tag: s})
				s.Held, s.pointer = true, true
				to(s.under(e.Position.X, r))
			case pointer.Drag:
				if s.pointer {
					to(s.under(e.Position.X, r))
				}
			case pointer.Release, pointer.Cancel:
				if s.pointer {
					s.Held, s.pointer, s.done = false, false, true
				}
			}
		case key.FocusEvent:
			if !e.Focus && s.Held && !s.pointer {
				s.Held, s.done = false, true
			}
		case key.Event:
			step := r.Step
			if step <= 0 {
				step = (r.Max - r.Min) / 100
			}
			if e.State == key.Release {
				if s.Held && !s.pointer {
					s.Held, s.done = false, true
				}
				continue
			}
			s.Held = true
			switch e.Name {
			case key.NameLeftArrow, key.NameDownArrow:
				to(s.Value - step)
			case key.NameRightArrow, key.NameUpArrow:
				to(s.Value + step)
			case key.NamePageDown:
				to(s.Value - 10*step)
			case key.NamePageUp:
				to(s.Value + 10*step)
			case key.NameHome:
				to(r.Min)
			case key.NameEnd:
				to(r.Max)
			}
		}
	}
	return s.moved, s.done
}

// Put moves it as the pointer would, for whoever moves it otherwise: heard at its next Update.
func (s *Slider) Put(v float64) { s.put = &v }

// under is the level at x of what the last frame drew.
func (s *Slider) under(x float32, r Range) float64 {
	if s.width <= 0 {
		return s.Value
	}
	return r.Min + (r.Max-r.Min)*float64(min(max((x-float32(s.half))/float32(s.width), 0), 1))
}

// SliderStyle is a slider drawn over the width it is given.
type SliderStyle struct {
	name  string
	th    *Theme
	s     *Slider
	r     Range
	State State
	// Marks are the levels past which it is something else, a line each.
	Marks    []float64
	Disabled bool
}

func (th *Theme) Slider(s *Slider, r Range) SliderStyle { return SliderStyle{th: th, s: s, r: r} }

// As has it say how the level is: good or a value, too much, or worse.
func (s SliderStyle) As(state State) SliderStyle       { s.State = state; return s }
func (s SliderStyle) Called(name string) SliderStyle   { s.name = name; return s }
func (s SliderStyle) Marked(at ...float64) SliderStyle { s.Marks = at; return s }
func (s SliderStyle) Off(disabled bool) SliderStyle    { s.Disabled = disabled; return s }
func (s SliderStyle) share(v float64) float64 {
	return min(max((v-s.r.Min)/max(s.r.Max-s.r.Min, 1e-9), 0), 1)
}

func (s SliderStyle) Layout(gtx C) D {
	return s.th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Slider, Key: s.s, Takes: s.s, Name: s.name, State: active(gtx.Focused(s.s)) | a11y.Off.When(s.Disabled),
			Range: &a11y.Range{Min: s.r.Min, Max: s.r.Max, Step: s.r.Step, At: s.s.Value}}
	}, s.laid)
}

func (s SliderStyle) laid(gtx C) D {
	if s.Disabled {
		defer paint.PushOpacity(gtx.Ops, 0.5).Pop()
	}
	c := s.th.C
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(20))
	half, track := gtx.Dp(7), gtx.Dp(4)
	s.s.half, s.s.width = half, max(size.X-2*half, 1)
	at := func(v float64) int { return half + int(math.Round(s.share(v)*float64(s.s.width))) }
	mid := size.Y / 2
	x := at(s.s.Value)
	col := c.Accent
	switch s.State {
	case StateWarn:
		col = c.Warn
	case StateBad:
		col = c.Bad
	}
	Fill(gtx, c.Border, image.Rect(half, mid-track/2, size.X-half, mid-track/2+track), track/2)
	Fill(gtx, col, image.Rect(half, mid-track/2, x, mid-track/2+track), track/2)
	for _, m := range s.Marks {
		if m > s.r.Min && m < s.r.Max {
			mx := at(m)
			paint.FillShape(gtx.Ops, c.Muted, clip.Rect{Min: image.Pt(mx, mid-gtx.Dp(6)), Max: image.Pt(mx+gtx.Dp(1), mid+gtx.Dp(6))}.Op())
		}
	}
	knob := image.Rect(x-half, mid-half, x+half, mid+half)
	if gtx.Focused(s.s) && !s.Disabled {
		ring := knob.Inset(-gtx.Dp(3))
		Fill(gtx, Mix(c.Accent, c.Card, 0.35), ring, ring.Dx()/2)
	} else if s.s.hover && !s.Disabled {
		ring := knob.Inset(-gtx.Dp(2))
		Fill(gtx, Mix(col, c.Card, 0.25), ring, ring.Dx()/2)
	}
	Fill(gtx, col, knob, half)
	Fill(gtx, c.Card, knob.Inset(gtx.Dp(3)), half-gtx.Dp(3))
	if !s.Disabled {
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, s.s)
		pointer.CursorPointer.Add(gtx.Ops)
		area.Pop()
	}
	return D{Size: size}
}
