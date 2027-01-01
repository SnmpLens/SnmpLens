package kit

import (
	"image"
	"image/color"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/a11y"
)

// Toasts are the notifications the webview shows at the bottom right
// (Notifications.svelte): each for five seconds, six at most, the oldest
// leaving first, gone when clicked.
type Toasts struct {
	list []toast
}

type toast struct {
	text  string
	state State
	until time.Time
	click *widget.Clickable
}

const (
	toastFor  = 5 * time.Second
	maxToasts = 6
)

// Add shows text from now, in the colour of state: StateValue for what is
// said, StateGood, StateBad or StateWarn for how something went.
func (t *Toasts) Add(text string, state State, now time.Time) {
	t.list = append(t.list, toast{text: text, state: state, until: now.Add(toastFor), click: new(widget.Clickable)})
	if n := len(t.list); n > maxToasts {
		t.list = t.list[n-maxToasts:]
	}
}

// Len is how many are shown.
func (t *Toasts) Len() int { return len(t.list) }

// ToastsStyle draws them over the window's bottom right corner.
type ToastsStyle struct {
	th *Theme
	t  *Toasts
}

func (th *Theme) Toasts(t *Toasts) ToastsStyle { return ToastsStyle{th: th, t: t} }

func (ts ToastsStyle) Layout(gtx C) D {
	t := ts.t
	kept := t.list[:0]
	var next time.Time
	for _, n := range t.list {
		if n.click.Clicked(gtx) || !gtx.Now.Before(n.until) {
			continue
		}
		kept = append(kept, n)
		if next.IsZero() || n.until.Before(next) {
			next = n.until
		}
	}
	t.list = kept
	if !next.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: next})
	}
	win := gtx.Constraints.Max
	margin, gap := gtx.Dp(10), gtx.Dp(10)
	y := win.Y - margin
	// The newest at the bottom, as column-reverse stacks them.
	for i := len(t.list) - 1; i >= 0; i-- {
		n := t.list[i]
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(min(gtx.Dp(420), win.X-2*margin), win.Y)}
		m := op.Record(gtx.Ops)
		dims := ts.th.As(g, a11y.Said{Role: a11y.Alert, Key: n.click, Name: n.text}, func(gtx C) D {
			return n.click.Layout(gtx, func(gtx C) D {
				bg, fg := ts.colours(n.state)
				m := op.Record(gtx.Ops)
				dims := layout.Inset{Left: 18, Right: 18, Top: 10, Bottom: 10}.Layout(gtx, ts.th.Label(13, fg, n.text).Wrapped(4).Layout)
				call := m.Stop()
				r := image.Rectangle{Max: dims.Size}
				Fill(gtx, Wash(RGB(0), 0.2), r.Add(image.Pt(0, gtx.Dp(2))), gtx.Dp(5))
				Fill(gtx, bg, r, gtx.Dp(5))
				call.Add(gtx.Ops)
				pointer.CursorPointer.Add(gtx.Ops)
				return dims
			})
		})
		call := m.Stop()
		y -= dims.Size.Y
		st := op.Offset(image.Pt(win.X-margin-dims.Size.X, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		y -= gap
	}
	return D{}
}

func (ts ToastsStyle) colours(s State) (bg, fg color.NRGBA) {
	c := ts.th.C
	switch s {
	case StateGood:
		return Wash(c.Good, 0.95), c.OnStatus
	case StateBad, StateFailed:
		return Wash(c.Bad, 0.95), c.OnStatus
	case StateWarn:
		return Wash(c.Warn, 0.95), c.OnStatus
	}
	return Wash(c.Fill, 0.95), c.OnFill
}
