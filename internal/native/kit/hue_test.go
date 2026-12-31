package kit

import (
	"image/color"
	"math"
	"testing"
)

// contrast is WCAG's ratio between two opaque colours.
func contrast(a, b color.NRGBA) float64 {
	light := func(c color.NRGBA) float64 {
		of := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*of(c.R) + 0.7152*of(c.G) + 0.0722*of(c.B)
	}
	x, y := light(a), light(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// The tree is drawn on the MIB panel, which is a card, and on a page.
func TestTheHuesReadOnTheBackground(t *testing.T) {
	for _, c := range []Colours{coloursOf(darkTokens, true), coloursOf(lightTokens, false)} {
		for h := HueNone; h <= HueOrange; h++ {
			for where, ground := range map[string]color.NRGBA{"page": c.Bg, "panel": c.Card} {
				if got := contrast(c.Hue(h), ground); got < 3 {
					t.Errorf("dark %v: hue %d is %.2f:1 on a %s", c.Dark, h, got, where)
				}
			}
		}
	}
}
