package icon

import "gioui.org/f32"

// Stroke is how wide an icon's lines are, in the 24-unit box they are drawn in.
const Stroke = stroke

// Lines are an icon's strokes as points a line joins, in the 24-unit box, for a
// drawing that is not made of Gio's paths.
func Lines(name string) [][]f32.Point {
	var out [][]f32.Point
	for _, f := range figures(name) {
		var line []f32.Point
		at := func(q pt) f32.Point { return f32.Pt(float32(q.x), float32(q.y)) }
		end := func() {
			if len(line) > 1 {
				out = append(out, line)
			}
			line = nil
		}
		for _, o := range f.ops {
			switch o.kind {
			case opMove:
				end()
				line = []f32.Point{at(o.to)}
			case opLine:
				line = append(line, at(o.to))
			case opCubic:
				if len(line) == 0 {
					continue
				}
				const steps = 8
				a, b, c, d := line[len(line)-1], at(o.c1), at(o.c2), at(o.to)
				for i := 1; i <= steps; i++ {
					t := float32(i) / steps
					u := 1 - t
					line = append(line, a.Mul(u*u*u).Add(b.Mul(3*u*u*t)).Add(c.Mul(3*u*t*t)).Add(d.Mul(t*t*t)))
				}
			case opClose:
				if len(line) > 1 {
					line = append(line, line[0])
				}
			}
		}
		end()
	}
	return out
}
