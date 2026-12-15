// Package icon draws the interface's icons in the native window: the very
// icons the webview draws (frontend/src/icons.js, Lucide's), read from the same
// SVG, so that a button moving from one window to the other keeps its glyph.
package icon

import (
	"image"
	"image/color"
	"sort"
	"sync"

	"gioui.org/f32"
	"gioui.org/layout"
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

// Layout draws the icon in a square of side size, in col, and takes that
// square. An unknown name takes the square and draws nothing, as the webview's
// Icon does.
func Layout(gtx layout.Context, name string, size unit.Dp, col color.NRGBA) layout.Dimensions {
	side := gtx.Dp(size)
	scale := float32(side) / 24
	for _, f := range figures(name) {
		var p clip.Path
		p.Begin(gtx.Ops)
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
			paint.FillShape(gtx.Ops, col, clip.Outline{Path: spec}.Op())
		}
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: spec, Width: stroke * scale}.Op())
	}
	return layout.Dimensions{Size: image.Pt(side, side)}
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
