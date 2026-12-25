package native

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
)

// painted waits for the tiles of the map to be pictures.
func (s *shell) painted(p *topoPage) {
	s.t.Helper()
	s.settle("the tiles painted", func() bool {
		if p.tiles.last == nil || len(p.tiles.last.tiles) == 0 {
			return false
		}
		for _, tile := range p.tiles.last.tiles {
			if !tile.ready() {
				return false
			}
		}
		return true
	})
}

// A map moved is drawn with the tiles it had, whatever it is moved by; a device that
// is elsewhere changes those its links are in.
func TestAMapMovedKeepsItsTiles(t *testing.T) {
	s, p := openLarge(t)
	s.painted(p)
	was := map[*mapTile]bool{}
	for _, tile := range p.tiles.of {
		was[tile] = true
	}
	news := func() (n int) {
		for _, tile := range p.tiles.last.tiles {
			if !was[tile] {
				n++
			}
		}
		return n
	}
	for _, by := range []float64{3, -7.3, 0.31} {
		p.view.x += by / float64(p.fit)
		p.view.y -= by / float64(p.fit)
		s.frame()
		// What comes in at an edge is new.
		if n := news(); n > p.tiles.area.Dx()+p.tiles.area.Dy() {
			t.Errorf("moved by %v pixels, %d of %d tiles are others", by, n, len(p.tiles.last.tiles))
		}
	}
	p.view = topoView{scale: 1}
	s.frame()
	if n := news(); n != 0 {
		t.Errorf("back where it was, %d tiles are others", n)
	}
	for id, q := range p.pos {
		if len(topoLinksOf(p.graph, id)) > 0 {
			q.X += 5
			break
		}
	}
	s.frame()
	if n := news(); n == 0 || n == len(p.tiles.last.tiles) && n > 4 {
		t.Errorf("a device moved changed %d of %d tiles", n, len(p.tiles.last.tiles))
	}
}

// A turn of the wheel takes the map to where every notch of it asked, the place under
// the pointer staying there; what is under the devices is stretched meanwhile, and as
// sharp as ever at the end.
func TestTheWheelZoomsByDegrees(t *testing.T) {
	s, p := openLarge(t)
	s.painted(p)
	p.doc.Still = false
	at := topoPoint{p.w / 3, p.h / 2}
	under := func() topoPoint { return topoPoint{(at.X - p.view.x) / p.view.scale, (at.Y - p.view.y) / p.view.scale} }
	was := under()
	p.zoomBy(s.gtx, at, 1.1)
	p.zoomBy(s.gtx, at, 1.1)
	f := p.motion.flight
	if f == nil || p.view.scale != 1 || math.Abs(f.to.scale-1.21) > 1e-9 {
		t.Fatalf("two notches: at %v, going to %+v", p.view.scale, f)
	}
	for i := range 5 {
		s.frameAt(f.began.Add(time.Duration(i) * wheelLasts / 5))
		if now := under(); math.Hypot(now.X-was.X, now.Y-was.Y) > 0.01 {
			t.Fatalf("zoomed to %v, the place under the pointer went from %v to %v", p.view.scale, was, now)
		}
		if p.tiles.stretched == nil {
			t.Errorf("nothing is stretched at %v", p.view.scale)
		}
	}
	if p.view.scale <= 1.1 || p.view.scale >= f.to.scale {
		t.Errorf("nearly there, at %v", p.view.scale)
	}
	s.frameAt(f.began.Add(wheelLasts))
	if p.motion.flight != nil {
		t.Error("still on its way")
	}
	if p.tiles.stretched != nil || p.view != f.to || p.tiles.last.unit != p.place.unit {
		t.Errorf("at the end of it: at %+v, stretched %v, tiles of %v for %v", p.view, p.tiles.stretched != nil, p.tiles.last.unit, p.place.unit)
	}

	// Where motion is not wanted it is there at once.
	p.doc.Still = true
	p.zoomBy(s.gtx, at, 1/1.21)
	if p.motion.flight != nil || math.Abs(p.view.scale-1) > 1e-9 {
		t.Errorf("without motion: at %v, going to %+v", p.view.scale, p.motion.flight)
	}
}

// A map as large as the canvas is at its corner but for the last bit of a float, on one
// side of it or the other: the tiles there are cover it all the same.
func TestTilesCoverAMapAtTheEdgeOfOne(t *testing.T) {
	set := &tileSet{unit: 1, area: image.Rect(0, 0, 2, 1)}
	canvas, whole := image.Pt(2*tileSide, tileSide), topoPoint{2 * tileSide, tileSide}
	for _, off := range []float32{0, 4e-5, -4e-5, 0.5, -0.5} {
		if !set.covers(mapPlace{unit: 1, left: f32.Pt(off, -off)}, canvas, whole) {
			t.Errorf("%v pixels off, they do not cover it", off)
		}
	}
	if set.covers(mapPlace{unit: 1, from: image.Pt(3, 0)}, canvas, whole) || set.covers(mapPlace{unit: 0.9}, canvas, topoPoint{4 * tileSide, tileSide}) {
		t.Error("they cover what they have not")
	}
}

func TestAnOutlineIsCutToATile(t *testing.T) {
	square := []f32.Point{{X: -10, Y: -10}, {X: 10, Y: -10}, {X: 10, Y: 10}, {X: -10, Y: 10}}
	area := func(line []f32.Point) (a float32) {
		for i, q := range line {
			n := line[(i+1)%len(line)]
			a += (q.X*n.Y - n.X*q.Y) / 2
		}
		return a
	}
	for _, c := range []struct {
		low, high f32.Point
		want      float32
	}{
		{f32.Pt(-20, -20), f32.Pt(20, 20), 400},
		{f32.Pt(-5, -5), f32.Pt(5, 5), 100}, // all inside
		{f32.Pt(0, 0), f32.Pt(20, 20), 100},
		{f32.Pt(-20, 4), f32.Pt(20, 20), 120},
		{f32.Pt(11, 0), f32.Pt(20, 20), 0},
	} {
		if got := area(cutTo(nil, square, c.low, c.high)); abs32(got-c.want) > 0.001 {
			t.Errorf("cut to %v %v: %v of it, want %v", c.low, c.high, got, c.want)
		}
	}
	// A corner of the tile beside a slope, whose rectangle it is in.
	if got := cutTo(nil, []f32.Point{{}, {X: 10}, {Y: 10}}, f32.Pt(8, 8), f32.Pt(9, 9)); len(got) != 0 {
		t.Errorf("beside a slope: %v", got)
	}
}

// pixelsApart is how far apart two pictures are: the most a pixel of them is, and how many
// are by more than a little.
func pixelsApart(a, b image.Image) (worst, many int) {
	for y := range a.Bounds().Dy() {
		for x := range a.Bounds().Dx() {
			p, q := color.NRGBAModel.Convert(a.At(x, y)).(color.NRGBA), color.NRGBAModel.Convert(b.At(x, y)).(color.NRGBA)
			d := 0
			for _, v := range [3][2]uint8{{p.R, q.R}, {p.G, q.G}, {p.B, q.B}} {
				d = max(d, int(v[0])-int(v[1]), int(v[1])-int(v[0]))
			}
			if worst = max(worst, d); d > 8 {
				many++
			}
		}
	}
	return worst, many
}

// drawnOff is what is drawn on a window of a size.
func drawnOff(t *testing.T, size image.Point, draw func(gtx C)) image.Image {
	t.Helper()
	gtx := C{Ops: new(op.Ops), Constraints: layout.Exact(size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Now: time.Now()}
	paint.Fill(gtx.Ops, color.NRGBA{R: 0x20, G: 0x22, B: 0x24, A: 0xff})
	draw(gtx)
	b, err := renderPNG(gtx.Ops, size)
	if err != nil {
		noGPU(t, err)
	}
	return decodePNG(t, b)
}

// A tile painted is the shapes Gio draws, blended as it blends them; and a rounded
// rectangle drawn by its corners is the rounded rectangle.
func TestWhatIsPaintedIsWhatGioDraws(t *testing.T) {
	offScreen(t)
	size := image.Pt(400, 300)
	var m mapTiles
	m.over(mapPlace{unit: 1}, size)
	m.fill([]f32.Point{{X: 30, Y: 20}, {X: 370, Y: 60}, {X: 330, Y: 280}, {X: 60, Y: 240}}, color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0x30})
	l := topoLines{seen: layout.FPt(size), tiles: &m}
	l.add(f32.Pt(40, 40), f32.Pt(350, 250), 3, color.NRGBA{R: 0xf0, G: 0xa0, B: 0x40, A: 0xff}, 0, 0)
	l.taper(f32.Pt(40, 250), f32.Pt(350, 50), 8, 2, color.NRGBA{R: 0x40, G: 0xd0, B: 0xa0, A: 0x90}, 14, 9)
	l.draw(C{})
	tile := &m.now[0]
	box := tile.box(image.Point{})
	if box.Empty() || !box.In(image.Rectangle{Max: size}) {
		t.Fatalf("what is in the tile is in %v", box)
	}
	shapes := drawnOff(t, size, func(gtx C) { tile.write(gtx.Ops, image.Point{}) })
	pic := drawnOff(t, size, func(gtx C) {
		defer op.Offset(box.Min).Push(gtx.Ops).Pop()
		paint.NewImageOp(tile.paint(box)).Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	})
	// The two work out how much of a pixel at an edge is covered in ways of their own.
	if worst, many := pixelsApart(shapes, pic); worst > 60 || many > 1500 {
		t.Errorf("painted, a pixel is up to %d away from the shapes, and %d are by more than a little", worst, many)
	}

	r := image.Rect(12, 9, 380, 290)
	col := color.NRGBA{R: 0x90, G: 0xc0, B: 0xff, A: 0xc0}
	for _, width := range []int{1, 2, 3} {
		whole := drawnOff(t, size, func(gtx C) {
			rr := clip.UniformRRect(r, 8)
			paint.FillShape(gtx.Ops, col, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, color.NRGBA{R: 0xff, A: 0xff}, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(width)}.Op())
		})
		corners := drawnOff(t, size, func(gtx C) {
			kit.Fill(gtx, col, r, 8)
			kit.Outline(gtx, color.NRGBA{R: 0xff, A: 0xff}, r, 8, width)
		})
		if worst, many := pixelsApart(whole, corners); worst > 40 || many > 60 {
			t.Errorf("by its corners, with an edge of %d: a pixel is up to %d away, and %d are by more than a little", width, worst, many)
		}
	}
}
