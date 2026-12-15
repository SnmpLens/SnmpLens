package main

import (
	"image"

	"gioui.org/op"
)

// recorded is a widget drawn once and placed later, once its size is known.
type recorded struct {
	call op.CallOp
	size image.Point
}

func recordOf(gtx C, w func(C) D) recorded {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	return recorded{m.Stop(), dims.Size}
}

func (r recorded) at(gtx C, pt image.Point) {
	defer op.Offset(pt).Push(gtx.Ops).Pop()
	r.call.Add(gtx.Ops)
}
