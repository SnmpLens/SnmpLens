package theme

import (
	"math"
	"strconv"
)

// Contrast is WCAG's ratio between two colours, from 1 to 21.
func Contrast(a, b uint32) float64 {
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func channels(c uint32) [3]float64 {
	return [3]float64{float64(c>>16&0xff) / 255, float64(c>>8&0xff) / 255, float64(c&0xff) / 255}
}

func linear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func encoded(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func luminance(c uint32) float64 {
	v := channels(c)
	return 0.2126*linear(v[0]) + 0.7152*linear(v[1]) + 0.0722*linear(v[2])
}

// least is the lowest contrast c has with any of on.
func least(c uint32, on []uint32) float64 {
	n := math.Inf(1)
	for _, g := range on {
		n = min(n, Contrast(c, g))
	}
	return n
}

// mix is a over b by the fraction f of a, as the stylesheet mixes: in the values written.
func mix(a, b uint32, f float64) uint32 {
	x, y := channels(a), channels(b)
	var out uint32
	for i := range x {
		out = out<<8 | uint32((x[i]*f+y[i]*(1-f))*255+0.5)
	}
	return out
}

// Over is a over b by the fraction f of a, as the window blends what is translucent: in light,
// where a tint of a fifth is near a half to the eye.
func Over(a, b uint32, f float64) uint32 {
	x, y := channels(a), channels(b)
	var out uint32
	for i := range x {
		out = out<<8 | uint32(encoded(linear(x[i])*f+linear(y[i])*(1-f))*255+0.5)
	}
	return out
}

// Fit is the colour nearest to c that has the contrast asked with every one of on: c itself
// when it has it, else c lighter or darker, whichever is the smaller change, its hue kept.
// Where neither has it, it is the better of black and white.
func Fit(c uint32, ratio float64, on ...uint32) uint32 {
	if least(c, on) >= ratio {
		return c
	}
	l, a, b := oklab(c)
	best, moved := uint32(0), math.Inf(1)
	for _, end := range []float64{0, 1} {
		if least(atLightness(end, a, b), on) < ratio {
			continue
		}
		// The contrast only rises on the way to the end once the grounds are behind: the
		// first place that has it is looked for from the end.
		far, near := end, l
		for range 16 {
			if m := (far + near) / 2; least(atLightness(m, a, b), on) >= ratio {
				far = m
			} else {
				near = m
			}
		}
		if d := math.Abs(far - l); d < moved {
			best, moved = atLightness(far, a, b), d
		}
	}
	if math.IsInf(moved, 1) {
		if least(0xffffff, on) > least(0, on) {
			return 0xffffff
		}
		return 0
	}
	return best
}

// oklab is c in Oklab (Björn Ottosson's), where a colour keeps its hue as it is made lighter
// or darker, which it does not in HSL: a blue there turns purple.
func oklab(c uint32) (l, a, b float64) {
	v := channels(c)
	r, g, bl := linear(v[0]), linear(v[1]), linear(v[2])
	x := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*bl)
	y := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*bl)
	z := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*bl)
	return 0.2104542553*x + 0.7936177850*y - 0.0040720468*z,
		1.9779984951*x - 2.4285922050*y + 0.4505937099*z,
		0.0259040371*x + 0.7827717662*y - 0.8086757660*z
}

// atLightness is the colour of that lightness and hue, with as much of its strength as a
// screen can show.
func atLightness(l, a, b float64) uint32 {
	if l <= 0 {
		return 0
	}
	if l >= 1 {
		return 0xffffff
	}
	if out, ok := shown(l, a, b); ok {
		return out
	}
	lo, hi := 0.0, 1.0
	for range 12 {
		if m := (lo + hi) / 2; inScreen(l, a*m, b*m) {
			lo = m
		} else {
			hi = m
		}
	}
	out, _ := shown(l, a*lo, b*lo)
	return out
}

func inScreen(l, a, b float64) bool { _, ok := shown(l, a, b); return ok }

func shown(l, a, b float64) (uint32, bool) {
	cube := func(v float64) float64 { return v * v * v }
	x := cube(l + 0.3963377774*a + 0.2158037573*b)
	y := cube(l - 0.1055613458*a - 0.0638541728*b)
	z := cube(l - 0.0894841775*a - 1.2914855480*b)
	ok, out := true, uint32(0)
	for _, v := range []float64{
		4.0767416621*x - 3.3077115913*y + 0.2309699292*z,
		-1.2684380046*x + 2.6097574011*y - 0.3413193965*z,
		-0.0041960863*x - 0.7034186147*y + 1.7076147010*z,
	} {
		if v < -0.0005 || v > 1.0005 {
			ok = false
		}
		out = out<<8 | uint32(encoded(min(max(v, 0), 1))*255+0.5)
	}
	return out, ok
}

// Hex is a colour as a theme's file writes it.
func Hex(c uint32) string {
	s := strconv.FormatUint(uint64(c&0xffffff|1<<24), 16)
	return "#" + s[1:]
}

// parseHex reads #rrggbb and nothing else: no name, no short form, no alpha.
func parseHex(s string) (uint32, bool) {
	if len(s) != 7 || s[0] != '#' {
		return 0, false
	}
	for _, c := range []byte(s[1:]) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	return uint32(v), err == nil
}
