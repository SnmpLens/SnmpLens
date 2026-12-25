package native

import (
	"image"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// What is being read is said on the map, beside the buttons that zoom it. It was
// said in the toolbar and in the legend, where a word that comes and goes moves
// whatever is after it: with the devices asked every ten seconds, the buttons
// moved away from the pointer and the map changed size, over and over.

// busyPatience is how long a reading nobody asked for takes before it is said:
// most are over by then.
const busyPatience = 2 * time.Second

// busyWords is what is being read of the map, or nothing.
func (u *ui) busyWords(gtx C) string {
	p, tr := &u.network.topo, u.tr
	l := &p.layers
	said := func(began time.Time, asked bool) bool {
		due := began.Add(busyPatience)
		if asked || !gtx.Now.Before(due) {
			return true
		}
		gtx.Execute(op.InvalidateCmd{At: due})
		return false
	}
	switch {
	case p.reading != nil && said(p.began, p.byHand):
		switch pr := p.progress; {
		case pr != nil && pr.Tables:
			return tr.T("native.map.readingTables", "done", pr.Walked, "total", pr.Walked+pr.Pending)
		case pr != nil:
			return tr.T("topology.progress", "walked", pr.Walked, "pending", pr.Pending)
		}
		return tr.T("native.map.asking")
	case p.reading == nil && l.stop != nil && said(l.began, l.byHand):
		return tr.T("native.map.layersReading", "done", l.done, "total", l.total)
	}
	return ""
}

// mapBusy says what is being read, after what takes left of the canvas's lower
// edge, and stops it.
func (u *ui) mapBusy(gtx C, size image.Point, left int) {
	p := &u.network.topo
	th, c := u.th, u.th.C
	text := u.busyWords(gtx)
	if text == "" {
		return
	}
	m := op.Record(gtx.Ops)
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(size.X-left-gtx.Dp(mapInset), 0), size.Y)}
	dims := layout.Inset{Top: 3, Bottom: 3, Left: 10, Right: 4}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 14, c.Accent) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-gtx.Dp(100), 0)
				return u.timed(th.Label(13, c.Text, text))(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				if p.reading == nil {
					return D{Size: image.Pt(0, gtx.Dp(24))}
				}
				return th.Button(&p.stop, kit.Tertiary, u.tr.T("topology.cancel")).WithIcon("square").Smaller().Layout(gtx)
			}))
	})
	call := m.Stop()
	defer op.Offset(image.Pt(left, size.Y-dims.Size.Y-gtx.Dp(8))).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Card, r, gtx.Dp(6))
	kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	// Its own handler, so that a press on it is not one on the map beneath.
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &p.busyTag)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &p.busyTag, Kinds: pointer.Press}); !ok {
			break
		}
	}
	call.Add(gtx.Ops)
}

// timed is a line with a time or a count in it, as wide whatever its digits are:
// they are not of one width, and what is after it would move at every reading.
func (u *ui) timed(l kit.LabelStyle) layout.Widget {
	return func(gtx C) D {
		w := 0
		for _, digit := range "048" {
			wide := l
			wide.Text = strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' {
					return digit
				}
				return r
			}, l.Text)
			m := op.Record(gtx.Ops)
			at := gtx
			at.Constraints.Min = image.Point{}
			w = max(w, wide.Layout(at).Size.X)
			m.Stop()
		}
		gtx.Constraints.Min.X = min(max(gtx.Constraints.Min.X, w), gtx.Constraints.Max.X)
		return l.Layout(gtx)
	}
}
