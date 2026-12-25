package native

import (
	"image"
	"image/color"
	"math"
	"sync"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/paint"

	"SnmpLens/internal/native/icon"
)

// A map has hundreds of devices, each a disc, a ring and an icon, and Gio
// draws each stroke of them on its own: 300 devices took 145 ms a frame. They
// look alike, so what a device looks like is drawn once, as a picture, and the
// picture is what is drawn three hundred times.

// topoLook is what makes a device's picture another one. Lengths are in
// quarters of a pixel, and how much of it is there in sixteenths, or every
// frame of a zoom or of an appearance would have pictures of its own for each.
type topoLook struct {
	icon                     string
	shape                    deviceShape
	radius, width, dash, box int
	there                    int
	ring, inside, ink        color.NRGBA
}

type topoPicture struct {
	img  paint.ImageOp
	side int
	used int
}

// topoPictures are the pictures drawn lately.
type topoPictures struct {
	of    map[topoLook]*topoPicture
	frame int
}

// topoKept is how many pictures are kept when a frame has not drawn them all.
const topoKept = 256

// topoLarge is the radius, in pixels, past which a device is no picture.
const topoLarge = 48

// next begins a frame: the pictures not drawn for a while go once there are
// many.
func (s *topoPictures) next() {
	s.frame++
	if len(s.of) <= topoKept {
		return
	}
	for look, pic := range s.of {
		if s.frame-pic.used > 1 {
			delete(s.of, look)
		}
	}
}

func quarters(px float32) int { return int(math.Round(float64(px) * 4)) }

// draw puts a device's picture at o: its shape, of radius r, in the colours
// given, its ring dashed when dash is not zero, and the icon in a box of side
// box when that is not zero.
func (s *topoPictures) draw(gtx C, o f32.Point, shape deviceShape, r, width, dash, box float32, name string, ring, inside, ink color.NRGBA, there float64) {
	look := topoLook{
		icon: name, shape: shape, radius: quarters(r), width: max(quarters(width), 1), dash: quarters(dash), box: quarters(box),
		there: int(math.Round(min(max(there, 0), 1) * 16)), ring: ring, inside: inside, ink: ink,
	}
	if look.box == 0 {
		look.icon, look.ink = "", color.NRGBA{}
	}
	if look.there == 0 || look.radius <= 0 {
		return
	}
	if r > topoLarge {
		// Seen from so near there are few of them, and a picture that size takes
		// longer to draw than they do.
		topoShape(gtx, o, shape, r, width, dash, dash, faded(ring, there), faded(inside, there))
		if side := int(box); look.box > 0 {
			defer op.Offset(image.Pt(int(o.X)-side/2, int(o.Y)-side/2)).Push(gtx.Ops).Pop()
			icon.Layout(gtx, name, unit2dp(gtx, box), faded(ink, there))
		}
		return
	}
	pic := s.of[look]
	if pic == nil {
		img := look.paint()
		pic = &topoPicture{img: paint.NewImageOp(img), side: img.Rect.Dx()}
		if s.of == nil {
			s.of = map[topoLook]*topoPicture{}
		}
		s.of[look] = pic
	}
	pic.used = s.frame
	at := image.Pt(int(math.Round(float64(o.X)-float64(pic.side)/2)), int(math.Round(float64(o.Y)-float64(pic.side)/2)))
	defer op.Offset(at).Push(gtx.Ops).Pop()
	pic.img.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// paint draws the picture.
func (l topoLook) paint() *image.RGBA {
	r, width := float32(l.radius)/4, float32(l.width)/4
	reach := r
	if l.shape == shapeDiamond {
		reach *= diamondReach
	}
	side := 2 * (int(math.Ceil(float64(reach+width/2))) + 1)
	mid := f32.Pt(float32(side)/2, float32(side)/2)
	there := float32(l.there) / 16
	c := newPicture(side)

	c.cover(func(p f32.Point) float32 { return inShape(l.shape, p.Sub(mid), r) }, l.inside, there)

	if l.dash == 0 {
		c.cover(func(p f32.Point) float32 {
			return width/2 - float32(math.Abs(float64(inShape(l.shape, p.Sub(mid), r))))
		}, l.ring, there)
	} else {
		c.stroke(dashesOf(shapeLine(l.shape, mid, r), float32(l.dash)/4, float32(l.dash)/4), width, l.ring, there)
	}

	if l.icon != "" {
		box := float32(l.box) / 4
		scale := box / 24
		corner := mid.Sub(f32.Pt(box/2, box/2))
		lines := icon.Lines(l.icon)
		for _, line := range lines {
			for i, p := range line {
				line[i] = corner.Add(p.Mul(scale))
			}
		}
		c.stroke(lines, icon.Stroke*scale, l.ink, there)
	}
	return c.image()
}

func length(p f32.Point) float32 { return float32(math.Hypot(float64(p.X), float64(p.Y))) }

// picture is a rectangle being painted, its colours linear and multiplied by how
// opaque they are, as Gio blends what is on a window.
type picture struct {
	wide, high int
	px         [][4]float32
}

func newPicture(side int) *picture { return newCanvas(side, side) }

func newCanvas(wide, high int) *picture {
	return &picture{wide: wide, high: high, px: make([][4]float32, wide*high)}
}

// over lays a colour over a pixel, of which it covers a part.
func (c *picture) over(i int, col [3]float32, a float32) {
	p := &c.px[i]
	for k := range 3 {
		p[k] = col[k]*a + p[k]*(1-a)
	}
	p[3] = a + p[3]*(1-a)
}

// cover paints what is inside a shape, given how far inside it a point is.
func (c *picture) cover(inside func(f32.Point) float32, col color.NRGBA, there float32) {
	lin, a := linear(col), float32(col.A)/255*there
	for y := range c.high {
		for x := range c.wide {
			if k := min(max(inside(f32.Pt(float32(x)+0.5, float32(y)+0.5))+0.5, 0), 1); k > 0 {
				c.over(y*c.wide+x, lin, a*k)
			}
		}
	}
}

// stroke paints lines with round ends, each pixel once however many of them
// cross it.
func (c *picture) stroke(lines [][]f32.Point, width float32, col color.NRGBA, there float32) {
	covered := make([]float32, len(c.px))
	// A line thinner than a pixel is a pixel wide, and fainter.
	faint := min(width, 1)
	half := max(width, 1) / 2
	for _, line := range lines {
		for i := 1; i < len(line); i++ {
			a, b := line[i-1], line[i]
			d := b.Sub(a)
			square := d.X*d.X + d.Y*d.Y
			reach := half + 1
			x0, x1 := max(int(min(a.X, b.X)-reach), 0), min(int(max(a.X, b.X)+reach), c.wide-1)
			y0, y1 := max(int(min(a.Y, b.Y)-reach), 0), min(int(max(a.Y, b.Y)+reach), c.high-1)
			for y := y0; y <= y1; y++ {
				for x := x0; x <= x1; x++ {
					p := f32.Pt(float32(x)+0.5, float32(y)+0.5).Sub(a)
					if square > 0 {
						p = p.Sub(d.Mul(min(max((p.X*d.X+p.Y*d.Y)/square, 0), 1)))
					}
					k := &covered[y*c.wide+x]
					*k = max(*k, min(half-length(p)+0.5, 1)*faint)
				}
			}
		}
	}
	lin, alpha := linear(col), float32(col.A)/255*there
	for i, k := range covered {
		if k > 0 {
			c.over(i, lin, alpha*k)
		}
	}
}

// image is the picture as Gio takes one: sRGB of the multiplied colours.
func (c *picture) image() *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, c.wide, c.high))
	bytes := srgb8()
	var was [4]float32
	var is [4]uint8
	for i, p := range c.px {
		if p[3] == 0 {
			continue
		}
		if p != was { // most are as the one before
			was = p
			for k := range 3 {
				is[k] = bytes[int(min(max(p[k], 0), 1)*(srgbSteps-1)+0.5)]
			}
			is[3] = uint8(p[3]*255 + 0.5)
		}
		copy(out.Pix[4*i:4*i+4], is[:])
	}
	return out
}

func linear(c color.NRGBA) [3]float32 {
	f := func(v uint8) float32 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return float32(x / 12.92)
		}
		return float32(math.Pow((x+0.055)/1.055, 2.4))
	}
	return [3]float32{f(c.R), f(c.G), f(c.B)}
}

const srgbSteps = 1 << 14

// srgb8 is toSRGB in bytes, read from a table: a picture has as many as four times its
// pixels, and a power takes long.
var srgb8 = sync.OnceValue(func() *[srgbSteps]uint8 {
	var t [srgbSteps]uint8
	for i := range t {
		t[i] = uint8(toSRGB(float32(i)/(srgbSteps-1))*255 + 0.5)
	}
	return &t
})

func toSRGB(v float32) float32 {
	switch {
	case v <= 0:
		return 0
	case v < 0.0031308:
		return 12.92 * v
	case v < 1:
		return float32(1.055*math.Pow(float64(v), 1/2.4) - 0.055)
	}
	return 1
}
