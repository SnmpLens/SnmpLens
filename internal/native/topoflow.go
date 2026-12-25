package native

import (
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/op"
)

// What goes along a line is shown going along it: a light that runs down it
// with its trail behind it, the same distance after another.

// flowFrame is how often what runs along the lines is drawn: thirty times a
// second is smooth, and half the work of the screen's own pace.
const flowFrame = 33 * time.Millisecond

var flowBegan = time.Now()

// runner is what runs along a line, in pixels: so far from one another, so long,
// so wide at its head, and how far the first is from the beginning.
type runner struct {
	every, long, width, at float32
	col                    color.NRGBA
	trail                  int // how many parts its trail fades in, 0 for one that narrows
}

// flowAt is how far something that goes so fast has gone.
func flowAt(now time.Time, speed, every float32) float32 {
	return float32(math.Mod(now.Sub(flowBegan).Seconds()*float64(speed), float64(max(every, 1))))
}

// run draws what runs along a line, from its first place to its last.
func (l *topoLines) run(line []f32.Point, r runner) {
	whole := float32(0)
	for i := 1; i < len(line); i++ {
		whole += length(line[i].Sub(line[i-1]))
	}
	if whole < r.width || r.every <= 0 {
		return
	}
	for at := r.at - r.every*float32(math.Floor(float64(r.at/r.every))); at < whole+r.long; at += r.every {
		if r.trail > 0 {
			// From its end to its head, each part more there than the last.
			for i := range r.trail {
				k, n := float32(i+1)/float32(r.trail), float32(r.trail)
				l.streak(line, whole, at-r.long*(1-k)-r.long/n, at-r.long*(1-k), r.width*(k-0.8/n), r.width*k, faded(r.col, math.Round(float64(k*k)*16)/16))
			}
			if at <= whole {
				l.dot(partWay(line, at), r.width/2, r.col)
			}
			continue
		}
		// It narrows to nothing behind: the same to the eye when it is small, and
		// a tenth of the drawing, for a map with hundreds of them.
		l.streak(line, whole, at-r.long, at, 0, r.width, r.col)
	}
}

// streak is a stretch of a line, straight from its beginning to its end.
func (l *topoLines) streak(line []f32.Point, whole, from, to, first, last float32, col color.NRGBA) {
	if from, to := max(from, 0), min(to, whole); from < to {
		l.taper(partWay(line, from), partWay(line, to), first, last, col, 0, 0)
	}
}

// dot is a small disc among the lines of its colour.
func (l *topoLines) dot(o f32.Point, r float32, col color.NRGBA) {
	if o.X < -r || o.Y < -r || o.X > l.seen.X+r || o.Y > l.seen.Y+r {
		return
	}
	// Three bands across it, the wide one in the middle.
	for _, band := range [][3]float32{{-1, -0.55, 0.62}, {-0.55, 0.55, 0.92}, {0.55, 1, 0.62}} {
		l.add(o.Add(f32.Pt(0, band[0]*r)), o.Add(f32.Pt(0, band[1]*r)), 2*band[2]*r, col, 0, 0)
	}
}

// flows asks for the next frame of what runs along the lines.
func flows(gtx C) { gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(flowFrame)}) }
