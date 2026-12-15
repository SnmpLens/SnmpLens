package icon

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// What the icons are made of, read from the SVG the webview draws: the subset
// Lucide uses — path, line, polyline, polygon, circle, ellipse, rect — on a
// 24-unit square, stroked round, and filled where an element says
// fill="currentColor". Every icon is read by a test.

type opKind uint8

const (
	opMove opKind = iota
	opLine
	opCubic
	opClose
)

type pt struct{ x, y float64 }

type op struct {
	kind   opKind
	c1, c2 pt // a cubic's control points
	to     pt
}

// figure is one element: its outline and whether it is filled or stroked.
type figure struct {
	ops    []op
	filled bool
}

var (
	element   = regexp.MustCompile(`<([a-z]+)((?:\s+[a-z][a-z0-9-]*="[^"]*")*)\s*/>`)
	attribute = regexp.MustCompile(`([a-z][a-z0-9-]*)="([^"]*)"`)
)

// parseSVG reads an icon's inner SVG.
func parseSVG(src string) ([]figure, error) {
	rest := element.ReplaceAllString(src, "")
	if strings.TrimSpace(rest) != "" {
		return nil, fmt.Errorf("markup this does not read: %q", rest)
	}
	var out []figure
	for _, m := range element.FindAllStringSubmatch(src, -1) {
		attrs := map[string]string{}
		for _, a := range attribute.FindAllStringSubmatch(m[2], -1) {
			attrs[a[1]] = a[2]
		}
		num := func(name string) float64 {
			f, err := strconv.ParseFloat(attrs[name], 64)
			if err != nil {
				return 0
			}
			return f
		}
		var f figure
		switch m[1] {
		case "path":
			ops, err := parsePath(attrs["d"])
			if err != nil {
				return nil, err
			}
			f.ops = ops
		case "line":
			f.ops = []op{{kind: opMove, to: pt{num("x1"), num("y1")}}, {kind: opLine, to: pt{num("x2"), num("y2")}}}
		case "polyline", "polygon":
			ps, err := numbers(attrs["points"])
			if err != nil || len(ps)%2 != 0 || len(ps) < 4 {
				return nil, fmt.Errorf("%s points %q", m[1], attrs["points"])
			}
			for i := 0; i < len(ps); i += 2 {
				k := opLine
				if i == 0 {
					k = opMove
				}
				f.ops = append(f.ops, op{kind: k, to: pt{ps[i], ps[i+1]}})
			}
			if m[1] == "polygon" {
				f.ops = append(f.ops, op{kind: opClose})
			}
		case "circle":
			f.ops = ellipse(num("cx"), num("cy"), num("r"), num("r"))
		case "ellipse":
			f.ops = ellipse(num("cx"), num("cy"), num("rx"), num("ry"))
		case "rect":
			rx, ry := num("rx"), num("ry")
			if _, ok := attrs["ry"]; !ok {
				ry = rx
			}
			if _, ok := attrs["rx"]; !ok {
				rx = ry
			}
			f.ops = rect(num("x"), num("y"), num("width"), num("height"), rx, ry)
		default:
			return nil, fmt.Errorf("an element this does not draw: %s", m[1])
		}
		switch attrs["fill"] {
		case "":
		case "currentColor":
			f.filled = true
		default:
			return nil, fmt.Errorf("a fill this does not draw: %q", attrs["fill"])
		}
		out = append(out, f)
	}
	return out, nil
}

// kappa places a cubic's control points to draw a quarter circle.
const kappa = 0.5522847498307936

func ellipse(cx, cy, rx, ry float64) []op {
	kx, ky := rx*kappa, ry*kappa
	return []op{
		{kind: opMove, to: pt{cx + rx, cy}},
		{kind: opCubic, c1: pt{cx + rx, cy + ky}, c2: pt{cx + kx, cy + ry}, to: pt{cx, cy + ry}},
		{kind: opCubic, c1: pt{cx - kx, cy + ry}, c2: pt{cx - rx, cy + ky}, to: pt{cx - rx, cy}},
		{kind: opCubic, c1: pt{cx - rx, cy - ky}, c2: pt{cx - kx, cy - ry}, to: pt{cx, cy - ry}},
		{kind: opCubic, c1: pt{cx + kx, cy - ry}, c2: pt{cx + rx, cy - ky}, to: pt{cx + rx, cy}},
		{kind: opClose},
	}
}

func rect(x, y, w, h, rx, ry float64) []op {
	rx, ry = math.Min(rx, w/2), math.Min(ry, h/2)
	if rx <= 0 || ry <= 0 {
		return []op{
			{kind: opMove, to: pt{x, y}}, {kind: opLine, to: pt{x + w, y}},
			{kind: opLine, to: pt{x + w, y + h}}, {kind: opLine, to: pt{x, y + h}}, {kind: opClose},
		}
	}
	kx, ky := rx*(1-kappa), ry*(1-kappa)
	return []op{
		{kind: opMove, to: pt{x + rx, y}},
		{kind: opLine, to: pt{x + w - rx, y}},
		{kind: opCubic, c1: pt{x + w - kx, y}, c2: pt{x + w, y + ky}, to: pt{x + w, y + ry}},
		{kind: opLine, to: pt{x + w, y + h - ry}},
		{kind: opCubic, c1: pt{x + w, y + h - ky}, c2: pt{x + w - kx, y + h}, to: pt{x + w - rx, y + h}},
		{kind: opLine, to: pt{x + rx, y + h}},
		{kind: opCubic, c1: pt{x + kx, y + h}, c2: pt{x, y + h - ky}, to: pt{x, y + h - ry}},
		{kind: opLine, to: pt{x, y + ry}},
		{kind: opCubic, c1: pt{x, y + ky}, c2: pt{x + kx, y}, to: pt{x + rx, y}},
		{kind: opClose},
	}
}

// numbers reads a list of numbers as SVG writes them: separated by spaces or
// commas, or by nothing where a sign or a second point makes it unambiguous.
func numbers(s string) ([]float64, error) {
	var out []float64
	sc := scanner{s: s}
	for {
		sc.skip()
		if sc.done() {
			return out, nil
		}
		f, err := sc.number()
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
}

type scanner struct {
	s string
	i int
}

func (s *scanner) done() bool { return s.i >= len(s.s) }

func (s *scanner) skip() {
	for s.i < len(s.s) && (s.s[s.i] == ' ' || s.s[s.i] == ',' || s.s[s.i] == '\n' || s.s[s.i] == '\t') {
		s.i++
	}
}

func (s *scanner) number() (float64, error) {
	s.skip()
	start := s.i
	if s.i < len(s.s) && (s.s[s.i] == '-' || s.s[s.i] == '+') {
		s.i++
	}
	dot, digits := false, false
	for s.i < len(s.s) {
		c := s.s[s.i]
		switch {
		case c >= '0' && c <= '9':
			digits = true
		case c == '.' && !dot:
			dot = true
		case (c == 'e' || c == 'E') && digits:
			s.i++
			if s.i < len(s.s) && (s.s[s.i] == '-' || s.s[s.i] == '+') {
				s.i++
			}
			continue
		default:
			goto end
		}
		s.i++
	}
end:
	if !digits {
		return 0, fmt.Errorf("a number expected at %d of %q", start, s.s)
	}
	return strconv.ParseFloat(s.s[start:s.i], 64)
}

// flag reads an arc's flag, a single 0 or 1 which may touch what follows.
func (s *scanner) flag() (bool, error) {
	s.skip()
	if s.i < len(s.s) && (s.s[s.i] == '0' || s.s[s.i] == '1') {
		s.i++
		return s.s[s.i-1] == '1', nil
	}
	return false, fmt.Errorf("an arc flag expected at %d of %q", s.i, s.s)
}

// parsePath reads a path's d attribute into absolute moves, lines and cubics.
func parsePath(d string) ([]op, error) {
	sc := scanner{s: d}
	var out []op
	var cur, start, lastCtrl pt
	var cmd byte
	prevCubic := false
	for {
		sc.skip()
		if sc.done() {
			return out, nil
		}
		c := sc.s[sc.i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			cmd = c
			sc.i++
		} else if cmd == 0 {
			return nil, fmt.Errorf("a path that does not start with a command: %q", d)
		}
		rel := cmd >= 'a'
		abs := func(p pt) pt {
			if rel {
				return pt{cur.x + p.x, cur.y + p.y}
			}
			return p
		}
		readPt := func() (pt, error) {
			x, err := sc.number()
			if err != nil {
				return pt{}, err
			}
			y, err := sc.number()
			return pt{x, y}, err
		}
		isCubic := false
		switch cmd | 0x20 {
		case 'm':
			p, err := readPt()
			if err != nil {
				return nil, err
			}
			cur = abs(p)
			start = cur
			out = append(out, op{kind: opMove, to: cur})
			// Numbers after a move are lines.
			if rel {
				cmd = 'l'
			} else {
				cmd = 'L'
			}
		case 'l':
			p, err := readPt()
			if err != nil {
				return nil, err
			}
			cur = abs(p)
			out = append(out, op{kind: opLine, to: cur})
		case 'h':
			x, err := sc.number()
			if err != nil {
				return nil, err
			}
			if rel {
				x += cur.x
			}
			cur = pt{x, cur.y}
			out = append(out, op{kind: opLine, to: cur})
		case 'v':
			y, err := sc.number()
			if err != nil {
				return nil, err
			}
			if rel {
				y += cur.y
			}
			cur = pt{cur.x, y}
			out = append(out, op{kind: opLine, to: cur})
		case 'c':
			c1, err := readPt()
			if err != nil {
				return nil, err
			}
			c2, err := readPt()
			if err != nil {
				return nil, err
			}
			to, err := readPt()
			if err != nil {
				return nil, err
			}
			c1, c2, to = abs(c1), abs(c2), abs(to)
			out = append(out, op{kind: opCubic, c1: c1, c2: c2, to: to})
			cur, lastCtrl, isCubic = to, c2, true
		case 's':
			c2, err := readPt()
			if err != nil {
				return nil, err
			}
			to, err := readPt()
			if err != nil {
				return nil, err
			}
			c1 := cur
			if prevCubic {
				c1 = pt{2*cur.x - lastCtrl.x, 2*cur.y - lastCtrl.y}
			}
			c2, to = abs(c2), abs(to)
			out = append(out, op{kind: opCubic, c1: c1, c2: c2, to: to})
			cur, lastCtrl, isCubic = to, c2, true
		case 'a':
			rx, err := sc.number()
			if err != nil {
				return nil, err
			}
			ry, err := sc.number()
			if err != nil {
				return nil, err
			}
			rot, err := sc.number()
			if err != nil {
				return nil, err
			}
			large, err := sc.flag()
			if err != nil {
				return nil, err
			}
			sweep, err := sc.flag()
			if err != nil {
				return nil, err
			}
			to, err := readPt()
			if err != nil {
				return nil, err
			}
			to = abs(to)
			out = append(out, arc(cur, to, rx, ry, rot, large, sweep)...)
			cur = to
		case 'z':
			out = append(out, op{kind: opClose})
			cur = start
		default:
			return nil, fmt.Errorf("a path command this does not read: %c", cmd)
		}
		// A number after the command's own repeats it, the loop's next turn.
		prevCubic = isCubic
	}
}

// arc is an elliptical arc as cubics, by SVG's endpoint-to-centre conversion
// (SVG 1.1, appendix F.6), in segments of a quarter turn at most.
func arc(from, to pt, rx, ry, rotDeg float64, large, sweep bool) []op {
	if from == to {
		return nil
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		return []op{{kind: opLine, to: to}}
	}
	phi := rotDeg * math.Pi / 180
	cos, sin := math.Cos(phi), math.Sin(phi)
	dx, dy := (from.x-to.x)/2, (from.y-to.y)/2
	x1 := cos*dx + sin*dy
	y1 := -sin*dx + cos*dy
	// Radii too small to reach are scaled up until they do.
	if l := x1*x1/(rx*rx) + y1*y1/(ry*ry); l > 1 {
		s := math.Sqrt(l)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	co := 0.0
	if den != 0 && num > 0 {
		co = math.Sqrt(num / den)
	}
	if large == sweep {
		co = -co
	}
	cx1, cy1 := co*rx*y1/ry, -co*ry*x1/rx
	cx := cos*cx1 - sin*cy1 + (from.x+to.x)/2
	cy := sin*cx1 + cos*cy1 + (from.y+to.y)/2
	angle := func(ux, uy, vx, vy float64) float64 {
		a := math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
		return a
	}
	theta := angle(1, 0, (x1-cx1)/rx, (y1-cy1)/ry)
	delta := angle((x1-cx1)/rx, (y1-cy1)/ry, (-x1-cx1)/rx, (-y1-cy1)/ry)
	if !sweep && delta > 0 {
		delta -= 2 * math.Pi
	} else if sweep && delta < 0 {
		delta += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(delta) / (math.Pi / 2)))
	step := delta / float64(n)
	k := 4.0 / 3 * math.Tan(step/4)
	point := func(t float64) (pt, pt) {
		ct, st := math.Cos(t), math.Sin(t)
		// The point and its derivative, on the rotated ellipse.
		px := cx + rx*ct*cos - ry*st*sin
		py := cy + rx*ct*sin + ry*st*cos
		dx := -rx*st*cos - ry*ct*sin
		dy := -rx*st*sin + ry*ct*cos
		return pt{px, py}, pt{dx, dy}
	}
	var out []op
	t := theta
	p0, d0 := point(t)
	for i := 0; i < n; i++ {
		t1 := t + step
		p1, d1 := point(t1)
		if i == n-1 {
			p1 = to
		}
		out = append(out, op{
			kind: opCubic,
			c1:   pt{p0.x + k*d0.x, p0.y + k*d0.y},
			c2:   pt{p1.x - k*d1.x, p1.y - k*d1.y},
			to:   p1,
		})
		t, p0, d0 = t1, p1, d1
	}
	return out
}
