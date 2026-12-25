package native

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"golang.org/x/image/vector"
)

// What is under the devices, the outlines and the links, is most of what a map
// costs, and it is the same from a frame to the next: Gio works every shape out
// again in a picture of its own before it is drawn, which took two thirds of the
// graphics card's time. So the map is cut in tiles, as a road map is. A tile that
// has changed is drawn as the shapes it is made of; once it has stayed the same
// for a frame it is painted, away from the window's goroutine, and what is drawn
// from then on is a picture put where the map is.

// tileSide is the side of a tile, in pixels.
const tileSide = 512

// tilesKept is how many are kept when the last frames have not drawn them all.
const tilesKept = 48

// tilesPainted says that they are painted. A page has one thread, which would draw
// nothing meanwhile.
const tilesPainted = runtime.GOOS != "js"

// mapTiles are the tiles a map was drawn with lately.
type mapTiles struct {
	of    map[tileKey]*mapTile
	frame int

	// This frame's: where the map is, the tiles that are seen, and what is in each
	// of them.
	place mapPlace
	area  image.Rectangle
	now   []tileShapes
	// shade counts what has been added, one colour after the other.
	shade int
	// spare is what the shapes of tiles that are gone were written in.
	spare []*op.Ops

	// last are the tiles of the last frame that was not on the way to another zoom,
	// and next those of where the view is going. One of the two is stretched
	// meanwhile, when it has all there is to see: nothing else is drawn then.
	last, next, stretched *tileSet
}

// tileSet is all the tiles of the map at a zoom, or of the part that was seen.
type tileSet struct {
	unit  float32
	area  image.Rectangle
	at    []image.Point
	tiles []*mapTile
}

type tileKey struct {
	at  image.Point
	sum shapeSum
}

type mapTile struct {
	ops  *op.Ops
	call op.CallOp // its shapes
	used int
	// box is where there is something in it, from its corner.
	box image.Rectangle
	// painted is given by whoever paints it, img is the same for Gio.
	asked   bool
	painted atomic.Pointer[image.RGBA]
	gone    atomic.Bool // before it was painted
	img     paint.ImageOp
}

// tileShapes is what is in a tile: shapes of one colour each, one over the other.
type tileShapes struct {
	parts []tilePart
	runs  []lineRun
	line  []f32.Point
}

// tilePart is a shape: stretches of lines, or the inside of an outline.
type tilePart struct {
	shade    int
	col      color.NRGBA
	inside   bool
	from, to int // in runs, or in line
}

// begin is another frame.
func (t *mapTiles) begin() {
	t.frame++
	t.stretched = nil
	for _, set := range [2]*tileSet{t.last, t.next} {
		if set != nil {
			for _, tile := range set.tiles {
				tile.used = max(tile.used, t.frame-1)
			}
		}
	}
	many := len(t.of) > tilesKept
	for key, tile := range t.of {
		// One that was drawn once, as while the map is zoomed, is not coming back.
		if t.frame-tile.used > 1 && (many || !tile.asked) {
			delete(t.of, key)
			t.free(tile)
		}
	}
}

// over is what is about to be drawn: the map at a place of a canvas.
func (t *mapTiles) over(m mapPlace, canvas image.Point) {
	t.place, t.shade = m, 0
	from := m.from
	t.area = image.Rectangle{
		Min: image.Pt(tileOf(float32(-from.X)), tileOf(float32(-from.Y))),
		Max: image.Pt(tileOf(float32(canvas.X-from.X-1))+1, tileOf(float32(canvas.Y-from.Y-1))+1),
	}
	n := t.area.Dx() * t.area.Dy()
	if n > len(t.now) {
		t.now = append(t.now, make([]tileShapes, n-len(t.now))...)
	}
	for i := range t.now {
		s := &t.now[i]
		s.parts, s.runs, s.line = s.parts[:0], s.runs[:0], s.line[:0]
	}
}

// stretch looks for tiles that can stand for the map while it is zoomed. of is how
// large the map is, in its units.
func (t *mapTiles) stretch(canvas image.Point, of topoPoint) {
	for _, set := range [2]*tileSet{t.next, t.last} {
		if set.covers(t.place, canvas, of) {
			t.stretched = set
			return
		}
	}
}

// covers says that all there is to see is in the set, and painted.
func (s *tileSet) covers(m mapPlace, canvas image.Point, of topoPoint) bool {
	if s == nil || m.unit <= 0 || m.unit > stretchMost*s.unit || s.unit > stretchMost*m.unit {
		return false
	}
	k := s.unit / m.unit
	const room = 80 // what an outline goes out of the drawing by
	// The tiles are those of a map at whole pixels, and this one is where it is: at the
	// edge of a tile the two are apart by what was rounded, and nobody sees a pixel of
	// the canvas's edge missing for a sixth of a second.
	const rounded = 1
	in := func(from, size int, left float32, whole float64, low, high int) bool {
		a := max((-float32(from)-left)*k, -room*s.unit)
		b := min((float32(size-from)-left)*k, float32(whole+room)*s.unit)
		return a >= b || a >= float32(low*tileSide)-rounded && b <= float32(high*tileSide)+rounded
	}
	if !in(m.from.X, canvas.X, m.left.X, of.X, s.area.Min.X, s.area.Max.X) || !in(m.from.Y, canvas.Y, m.left.Y, of.Y, s.area.Min.Y, s.area.Max.Y) {
		return false
	}
	return !slices.ContainsFunc(s.tiles, func(t *mapTile) bool { return !t.ready() })
}

// stretchMost is how many times larger or smaller than it is a tile is drawn.
const stretchMost = 4

// free takes back what a tile's shapes are written in, which the last frame has not
// drawn.
func (t *mapTiles) free(tile *mapTile) {
	if tile.ops != nil && len(t.spare) < tilesKept {
		tile.ops.Reset()
		t.spare = append(t.spare, tile.ops)
	}
	tile.ops, tile.call = nil, op.CallOp{}
	tile.gone.Store(true)
}

func tileOf(px float32) int { return int(math.Floor(float64(px / tileSide))) }

// seen is how far there is something to draw, from the corner of the map: to the
// end of the last tile, or a line that goes out of the canvas would be another one
// at every pixel the map is moved by.
func (t *mapTiles) seen() (low, high f32.Point) {
	return f32.Pt(float32(t.area.Min.X*tileSide), float32(t.area.Min.Y*tileSide)),
		f32.Pt(float32(t.area.Max.X*tileSide), float32(t.area.Max.Y*tileSide))
}

// each has do called for the tiles something is in, with the shape of the last
// colour begun.
func (t *mapTiles) each(low, high f32.Point, col color.NRGBA, inside bool, do func(at image.Point, s *tileShapes, p *tilePart)) {
	// A pixel more, which the edge of it is in for a part.
	in := image.Rect(tileOf(low.X-1), tileOf(low.Y-1), tileOf(high.X+1)+1, tileOf(high.Y+1)+1).Intersect(t.area)
	for y := in.Min.Y; y < in.Max.Y; y++ {
		for x := in.Min.X; x < in.Max.X; x++ {
			s := &t.now[(y-t.area.Min.Y)*t.area.Dx()+x-t.area.Min.X]
			if n := len(s.parts); n == 0 || s.parts[n-1].shade != t.shade {
				p := tilePart{shade: t.shade, col: col, inside: inside, from: len(s.runs)}
				if inside {
					p.from = len(s.line)
				}
				p.to = p.from
				s.parts = append(s.parts, p)
			}
			do(image.Pt(x, y), s, &s.parts[len(s.parts)-1])
		}
	}
}

// lines adds lines of one colour over what is there.
func (t *mapTiles) lines(runs []lineRun, col color.NRGBA) {
	t.shade++
	for _, r := range runs {
		wide := f32.Pt(max(abs32(r.side.X), abs32(r.end.X)), max(abs32(r.side.Y), abs32(r.end.Y)))
		low := f32.Pt(min(r.a.X, r.b.X), min(r.a.Y, r.b.Y)).Sub(wide)
		high := f32.Pt(max(r.a.X, r.b.X), max(r.a.Y, r.b.Y)).Add(wide)
		t.each(low, high, col, false, func(_ image.Point, s *tileShapes, p *tilePart) {
			s.runs = append(s.runs, r)
			p.to++
		})
	}
}

// fill adds the inside of an outline over what is there.
func (t *mapTiles) fill(line []f32.Point, col color.NRGBA) {
	if len(line) < 3 || col.A == 0 || t.stretched != nil {
		return
	}
	t.shade++
	low, high := line[0], line[0]
	for _, q := range line {
		low, high = f32.Pt(min(low.X, q.X), min(low.Y, q.Y)), f32.Pt(max(high.X, q.X), max(high.Y, q.Y))
	}
	t.each(low, high, col, true, func(at image.Point, s *tileShapes, p *tilePart) {
		corner := f32.Pt(float32(at.X*tileSide), float32(at.Y*tileSide))
		s.line = cutTo(s.line, line, corner.Sub(f32.Pt(2, 2)), corner.Add(f32.Pt(tileSide+2, tileSide+2)))
		if p.to = len(s.line); p.to == p.from {
			s.parts = s.parts[:len(s.parts)-1] // round a corner of the tile
		}
	})
}

// cutTo adds to out what of an outline is in a rectangle.
func cutTo(out, line []f32.Point, low, high f32.Point) []f32.Point {
	in := line
	for _, side := range [4]func(q f32.Point) float32{
		func(q f32.Point) float32 { return q.X - low.X },
		func(q f32.Point) float32 { return high.X - q.X },
		func(q f32.Point) float32 { return q.Y - low.Y },
		func(q f32.Point) float32 { return high.Y - q.Y },
	} {
		if !slices.ContainsFunc(in, func(q f32.Point) bool { return side(q) < 0 }) {
			continue
		}
		var left []f32.Point
		for i, b := range in {
			a := in[(i+len(in)-1)%len(in)]
			ka, kb := side(a), side(b)
			if (ka < 0) != (kb < 0) {
				left = append(left, a.Add(b.Sub(a).Mul(ka/(ka-kb))))
			}
			if kb >= 0 {
				left = append(left, b)
			}
		}
		if in = left; len(in) == 0 {
			return out
		}
	}
	return append(out, in...)
}

// draw draws the tiles.
func (t *mapTiles) draw(gtx C, zooming bool) {
	if t.stretched != nil {
		t.stretched.put(gtx, t.place)
		return
	}
	set := t.set(gtx, false)
	for i, tile := range set.tiles {
		tile.put(gtx, t.place.from.Add(set.at[i].Mul(tileSide)))
	}
	if zooming {
		return
	}
	t.last, t.next = set, nil
	if tilesPainted && slices.ContainsFunc(set.tiles, func(t *mapTile) bool { return !t.asked && !t.box.Empty() }) {
		// Painted at the next frame, which may be the first of a movement.
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}
}

// set are the tiles of what has been added. Those that were there at the last frame
// are painted, or all of them at once.
func (t *mapTiles) set(gtx C, all bool) *tileSet {
	if t.of == nil {
		t.of = map[tileKey]*mapTile{}
	}
	set := &tileSet{unit: t.place.unit, area: t.area}
	i := 0
	for y := t.area.Min.Y; y < t.area.Max.Y; y++ {
		for x := t.area.Min.X; x < t.area.Max.X; x++ {
			s := &t.now[i]
			if i++; len(s.parts) == 0 {
				continue
			}
			key := tileKey{image.Pt(x, y), s.sum()}
			corner := key.at.Mul(tileSide)
			tile := t.of[key]
			known := tile != nil
			if !known {
				tile = &mapTile{}
				if tile.box = s.box(corner); !tile.box.Empty() {
					if n := len(t.spare); n > 0 {
						tile.ops, t.spare = t.spare[n-1], t.spare[:n-1]
					} else {
						tile.ops = new(op.Ops)
					}
					m := op.Record(tile.ops)
					s.write(tile.ops, corner)
					tile.call = m.Stop()
				}
				t.of[key] = tile
			}
			if tilesPainted && (known || all) && !tile.asked && !tile.box.Empty() {
				tile.asked = true
				of := tileShapes{slices.Clone(s.parts), slices.Clone(s.runs), slices.Clone(s.line)}
				go func() {
					painting <- struct{}{}
					if !tile.gone.Load() {
						tile.painted.Store(of.paint(tile.box.Add(corner)))
					}
					<-painting
				}()
			}
			tile.used = t.frame
			set.at, set.tiles = append(set.at, key.at), append(set.tiles, tile)
		}
	}
	return set
}

// painting is how many tiles are painted at once: the window has its own work.
var painting = make(chan struct{}, max(runtime.GOMAXPROCS(0)/3, 1))

// ready says that a tile is a picture.
func (t *mapTile) ready() bool {
	if t.img.Size() == (image.Point{}) && !t.box.Empty() {
		pic := t.painted.Load()
		if pic == nil {
			return false
		}
		t.img = paint.NewImageOp(pic)
	}
	return true
}

// put draws a tile, its corner at a place.
func (t *mapTile) put(gtx C, at image.Point) {
	if t.box.Empty() {
		return
	}
	if !t.ready() {
		defer op.Offset(at).Push(gtx.Ops).Pop()
		defer clip.Rect(t.box).Push(gtx.Ops).Pop()
		t.call.Add(gtx.Ops)
		return
	}
	defer op.Offset(at.Add(t.box.Min)).Push(gtx.Ops).Pop()
	t.img.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// put draws the tiles as large as the map is.
func (s *tileSet) put(gtx C, m mapPlace) {
	k := m.unit / s.unit
	at := f32.AffineId().Scale(f32.Point{}, f32.Pt(k, k)).Offset(layout.FPt(m.from).Add(m.left))
	defer op.Affine(at).Push(gtx.Ops).Pop()
	for i, tile := range s.tiles {
		if !tile.box.Empty() {
			tile.put(gtx, s.at[i].Mul(tileSide))
		}
	}
}

// sum tells what is in a tile from anything else.
func (s *tileShapes) sum() shapeSum {
	sum := newSum()
	for _, p := range s.parts {
		sum = sum.add(uint64(p.col.R)<<24 | uint64(p.col.G)<<16 | uint64(p.col.B)<<8 | uint64(p.col.A)).add(uint64(p.to - p.from))
		if p.inside {
			for _, q := range s.line[p.from:p.to] {
				sum = sum.point(q)
			}
			continue
		}
		for _, r := range s.runs[p.from:p.to] {
			sum = sum.point(r.a).point(r.b).point(r.side).point(r.end)
		}
	}
	return sum
}

// reach is where a shape is.
func (s *tileShapes) reach(p tilePart) image.Rectangle {
	low, high := f32.Pt(math.MaxFloat32, math.MaxFloat32), f32.Pt(-math.MaxFloat32, -math.MaxFloat32)
	s.outlines(p, func(line []f32.Point) {
		for _, q := range line {
			low, high = f32.Pt(min(low.X, q.X), min(low.Y, q.Y)), f32.Pt(max(high.X, q.X), max(high.Y, q.Y))
		}
	})
	if low.X > high.X {
		return image.Rectangle{}
	}
	return image.Rect(int(floor32(low.X)), int(floor32(low.Y)), int(floor32(high.X))+1, int(floor32(high.Y))+1)
}

// box is where there is something in a tile, from its corner.
func (s *tileShapes) box(corner image.Point) image.Rectangle {
	var all image.Rectangle
	for _, p := range s.parts {
		all = all.Union(s.reach(p))
	}
	return all.Sub(corner).Intersect(image.Rect(0, 0, tileSide, tileSide))
}

// outlines are the closed lines a shape is made of.
func (s *tileShapes) outlines(p tilePart, do func(line []f32.Point)) {
	if p.inside {
		do(s.line[p.from:p.to])
		return
	}
	var line [4]f32.Point
	for _, r := range s.runs[p.from:p.to] {
		line = [4]f32.Point{r.a.Add(r.side), r.b.Add(r.end), r.b.Sub(r.end), r.a.Sub(r.side)}
		do(line[:])
	}
}

// write has the shapes drawn by Gio, from the corner of the tile.
func (s *tileShapes) write(ops *op.Ops, corner image.Point) {
	off := f32.Pt(float32(corner.X), float32(corner.Y))
	for _, p := range s.parts {
		var path clip.Path
		path.Begin(ops)
		s.outlines(p, func(line []f32.Point) {
			path.MoveTo(line[0].Sub(off))
			for _, q := range line[1:] {
				path.LineTo(q.Sub(off))
			}
			path.Close()
		})
		paint.FillShape(ops, p.col, clip.Outline{Path: path.End()}.Op())
	}
}

// paint is the picture of what is in a rectangle of the map, as Gio draws it.
func (s *tileShapes) paint(box image.Rectangle) *image.RGBA {
	c := canvases.Get().(*picture)
	defer canvases.Put(c)
	n := box.Dx() * box.Dy()
	if cap(c.px) < n {
		c.px = make([][4]float32, max(n, tileSide*tileSide))
	}
	c.wide, c.high, c.px = box.Dx(), box.Dy(), c.px[:n]
	clear(c.px)
	var z vector.Rasterizer
	mask := &image.Alpha{}
	for _, p := range s.parts {
		in := s.reach(p).Intersect(box)
		if in.Empty() {
			continue
		}
		z.Reset(in.Dx(), in.Dy())
		z.DrawOp = draw.Src
		off := f32.Pt(float32(in.Min.X), float32(in.Min.Y))
		s.outlines(p, func(line []f32.Point) {
			q := line[0].Sub(off)
			z.MoveTo(q.X, q.Y)
			for _, q := range line[1:] {
				q = q.Sub(off)
				z.LineTo(q.X, q.Y)
			}
			z.ClosePath()
		})
		if n := in.Dx() * in.Dy(); cap(mask.Pix) < n {
			mask.Pix = make([]uint8, n)
		}
		mask.Pix, mask.Stride, mask.Rect = mask.Pix[:in.Dx()*in.Dy()], in.Dx(), z.Bounds()
		z.Draw(mask, mask.Rect, image.Opaque, image.Point{})
		lin, a := linear(p.col), float32(p.col.A)/255/255
		for y := range in.Dy() {
			row := mask.Pix[y*mask.Stride:][:in.Dx()]
			at := (in.Min.Y-box.Min.Y+y)*c.wide + in.Min.X - box.Min.X
			for x, k := range row {
				if k > 0 {
					c.over(at+x, lin, a*float32(k))
				}
			}
		}
	}
	return c.image()
}

// canvases are what tiles are painted on: 4 MB each.
var canvases = sync.Pool{New: func() any { return new(picture) }}

// shapeSum tells two shapes apart: 128 bits of all they are made of.
type shapeSum struct{ a, b uint64 }

func newSum() shapeSum { return shapeSum{14695981039346656037, 0x9e3779b97f4a7c15} }

func (s shapeSum) add(v uint64) shapeSum {
	s.a = (s.a ^ v) * 0x100000001b3
	s.a ^= s.a >> 29
	s.b = (s.b + v) * 0xff51afd7ed558ccd
	s.b ^= s.b >> 32
	return s
}

func (s shapeSum) point(p f32.Point) shapeSum {
	return s.add(uint64(math.Float32bits(p.X))<<32 | uint64(math.Float32bits(p.Y)))
}
