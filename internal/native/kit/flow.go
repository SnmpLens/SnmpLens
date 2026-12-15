package kit

import (
	"image"

	"gioui.org/op"
	"gioui.org/unit"
)

// Flow lays children out left to right, onto as many rows as they need, each
// centred on its row's height: chips, a breadcrumb, a row of buttons.
func Flow(gtx C, gap unit.Dp, children ...func(C) D) D {
	width, sp := gtx.Constraints.Max.X, gtx.Dp(gap)
	type placed struct {
		call op.CallOp
		size image.Point
	}
	var rows [][]placed
	var row []placed
	x := 0
	for _, w := range children {
		g := gtx
		g.Constraints.Min = image.Point{}
		m := op.Record(gtx.Ops)
		dims := w(g)
		p := placed{m.Stop(), dims.Size}
		if len(row) > 0 && x+p.size.X > width {
			rows, row, x = append(rows, row), nil, 0
		}
		row = append(row, p)
		x += p.size.X + sp
	}
	rows = append(rows, row)
	y, maxX := 0, 0
	for i, row := range rows {
		h := 0
		for _, p := range row {
			h = max(h, p.size.Y)
		}
		x := 0
		for _, p := range row {
			st := op.Offset(image.Pt(x, y+(h-p.size.Y)/2)).Push(gtx.Ops)
			p.call.Add(gtx.Ops)
			st.Pop()
			x += p.size.X + sp
		}
		maxX = max(maxX, x-sp)
		y += h
		if i < len(rows)-1 {
			y += sp
		}
	}
	return D{Size: image.Pt(max(maxX, 0), y)}
}
