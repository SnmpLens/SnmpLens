package kit

import (
	"math"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// A slider goes where it is pressed and follows the pointer, by whole steps and
// no further than its ends; it says when it is let go of, and then shows what it
// is told again. The arrows move it once it has the keyboard.
func TestASliderIsDrawnAlongAndMovedByTheKeys(t *testing.T) {
	h := newHarness(214) // the knob goes over 200
	var s Slider
	r := Range{Min: 0, Max: 100, Step: 5}
	at := 40.0
	frame := func() (bool, bool) {
		moved, done := s.Update(h.gtx, r, at)
		h.frame(h.th.Slider(&s, r).Marked(70).Layout)
		return moved, done
	}
	point := func(kind pointer.Kind, x float32) {
		b := pointer.ButtonPrimary
		if kind == pointer.Release {
			b = 0
		}
		h.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: b, Position: f32.Pt(x, 10)})
	}
	frame()
	point(pointer.Press, 7+2*62)
	if moved, done := frame(); !moved || done || s.Value != 60 || !s.Held {
		t.Errorf("pressed at 62: %+v", s)
	}
	point(pointer.Move, 7+2*81)
	if moved, _ := frame(); !moved || s.Value != 80 {
		t.Errorf("drawn to 81: %+v", s)
	}
	point(pointer.Move, 900)
	frame()
	if s.Value != 100 {
		t.Errorf("drawn past its end: %v", s.Value)
	}
	point(pointer.Release, 900)
	if _, done := frame(); !done || s.Held {
		t.Errorf("let go of: %+v", s)
	}
	at = 55
	if frame(); s.Value != 55 {
		t.Errorf("it shows %v, and not what it is told", s.Value)
	}

	if !h.gtx.Focused(&s) {
		t.Fatal("pressed, it has not the keyboard")
	}
	for _, k := range []struct {
		name key.Name
		want float64
	}{{key.NameRightArrow, 60}, {key.NameLeftArrow, 50}, {key.NamePageUp, 100}, {key.NameHome, 0}, {key.NameEnd, 100}} {
		h.r.Queue(key.Event{Name: k.name, State: key.Press})
		if moved, _ := frame(); !moved || s.Value != k.want {
			t.Errorf("%s from %v: %v", k.name, at, s.Value)
		}
		h.r.Queue(key.Event{Name: k.name, State: key.Release})
		if _, done := frame(); !done {
			t.Errorf("%s let go of, and it is not done", k.name)
		}
		frame()
	}

	// One without steps still says round numbers' worth of its range.
	free := Range{Min: 0, Max: 1}
	if v := free.round(0.33333); math.Abs(v-0.333) > 1e-9 {
		t.Errorf("rounded to %v", v)
	}
}
