package native

import (
	"bytes"
	"image"
	"image/png"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"SnmpLens/internal/native/kit"
)

// chartPicture saves a chart as the PNG exportPng makes of the canvas: the
// chart as it is shown, drawn again off screen.
//
// The drawing is recorded here, on the window's goroutine, since the shaper
// is the window's; what it records is read and nothing else, so the GPU work
// and the encoding go to a goroutine of their own. A system with no GPU the
// renderer can use says so rather than saving nothing.
func (u *ui) chartPicture(gtx C, drawn *chartState, ch shownChart) {
	size := drawn.size
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	ops := new(op.Ops)
	g := layout.Context{Ops: ops, Now: gtx.Now, Metric: gtx.Metric, Constraints: layout.Exact(size), Locale: gtx.Locale}
	paint.FillShape(ops, u.th.C.Card, clip.Rect{Max: size}.Op())
	spec := ch.spec
	spec.still = true
	st := chartState{}
	u.plotWith(g, &st, ch.lines, spec)
	name := "snmp-monitor-" + ch.mode + "-" + fileStamp(time.Now()) + ".png"
	go func() {
		data, err := renderPNG(ops, size)
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		u.saveExport(export{name: name, filter: pngFilter, data: data, saved: message{key: "monitor.pngExported"}})
	}()
}

// renderPNG draws ops into an image of size and encodes it.
func renderPNG(ops *op.Ops, size image.Point) ([]byte, error) {
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		return nil, err
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := win.Screenshot(img); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
