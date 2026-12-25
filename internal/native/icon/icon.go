// Package icon draws the interface's icons in the native window: the very
// icons the webview draws (frontend/src/icons.js, Lucide's), read from the same
// SVG, so that a button moving from one window to the other keeps its glyph.
package icon

import (
	"image"
	"image/color"
	"math"
	"sort"
	"sync"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	gioop "gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

var (
	mu     sync.Mutex
	parsed = map[string][]figure{}
)

// figures is the icon's outline, read once.
func figures(name string) []figure {
	mu.Lock()
	defer mu.Unlock()
	if f, ok := parsed[name]; ok {
		return f
	}
	src, ok := sources[name]
	if !ok {
		parsed[name] = nil
		return nil
	}
	f, err := parseSVG(src)
	if err != nil {
		// Every icon is read by a test: this is one icons.js changed since.
		f = nil
	}
	parsed[name] = f
	return f
}

// Has says whether the webview has an icon of that name.
func Has(name string) bool {
	_, ok := sources[name]
	return ok
}

// stroke is the webview's stroke-width for an icon (Icon.svelte), in the
// 24-unit square the icons are drawn on.
const stroke = 1.75

// Spinner is the icon the webview turns wherever it draws it (.icon-spin in
// styles/shared.css): what says something is under way. Drawn still, it reads
// as a mark that stays, and a button working looks like one that has stopped.
const Spinner = "loader-circle"

// spinTurn is .icon-spin's: a turn every 0.8 s, at a steady speed.
const spinTurn = 800 * time.Millisecond

// spinAngle is where the spinner is at t, in radians.
func spinAngle(t time.Time) float32 {
	return float32(t.UnixNano()%int64(spinTurn)) / float32(spinTurn) * 2 * math.Pi
}

// Layout draws the icon in a square of side size, in col, and takes that
// square. An unknown name takes the square and draws nothing, as the webview's
// Icon does. The Spinner turns, and asks for the frame after while it is
// drawn: a window shows one only while something is under way.
func Layout(gtx layout.Context, name string, size unit.Dp, col color.NRGBA) layout.Dimensions {
	side := gtx.Dp(size)
	if name == Spinner {
		mid := float32(side) / 2
		defer gioop.Affine(f32.Affine2D{}.Rotate(f32.Pt(mid, mid), spinAngle(gtx.Now))).Push(gtx.Ops).Pop()
		gtx.Execute(gioop.InvalidateCmd{})
	}
	paint.ColorOp{Color: col}.Add(gtx.Ops)
	shapeOf(name, side).Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(side, side)}
}

// shape is an icon at a size, in operations of its own: Gio knows what it has
// drawn by where it was recorded, and an icon recorded again at every frame was
// worked out again at every frame, each of its strokes.
type shape struct {
	name string
	side int
}

var (
	shapesMu sync.Mutex
	shapes   = map[shape]gioop.CallOp{}
)

// shapesKept bounds the sizes kept: a map that is zoomed goes through hundreds.
const shapesKept = 1024

func shapeOf(name string, side int) gioop.CallOp {
	shapesMu.Lock()
	defer shapesMu.Unlock()
	key := shape{name, side}
	if call, ok := shapes[key]; ok {
		return call
	}
	if len(shapes) >= shapesKept {
		clear(shapes)
	}
	ops, scale := new(gioop.Ops), float32(side)/24
	m := gioop.Record(ops)
	fill := func(o clip.Op) {
		defer o.Push(ops).Pop()
		paint.PaintOp{}.Add(ops)
	}
	for _, f := range figures(name) {
		var p clip.Path
		p.Begin(ops)
		at := func(q pt) f32.Point { return f32.Pt(float32(q.x)*scale, float32(q.y)*scale) }
		for _, o := range f.ops {
			switch o.kind {
			case opMove:
				p.MoveTo(at(o.to))
			case opLine:
				p.LineTo(at(o.to))
			case opCubic:
				p.CubeTo(at(o.c1), at(o.c2), at(o.to))
			case opClose:
				p.Close()
			}
		}
		spec := p.End()
		if f.filled {
			fill(clip.Outline{Path: spec}.Op())
		}
		fill(clip.Stroke{Path: spec, Width: stroke * scale}.Op())
	}
	call := m.Stop()
	shapes[key] = call
	return call
}

// Names are the icons there are, in alphabetical order: the gallery shows
// them all.
func Names() []string {
	names := make([]string, 0, len(sources))
	for n := range sources {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// SVG is an icon's inner SVG as Lucide writes it, for a drawing exported as
// SVG: drawn in a 24-unit box with stroke="currentColor".
func SVG(name string) (string, bool) {
	s, ok := sources[name]
	return s, ok
}
