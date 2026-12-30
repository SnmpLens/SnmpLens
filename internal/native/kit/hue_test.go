package kit

import "testing"

func TestTheHuesReadOnTheBackground(t *testing.T) {
	for _, c := range []Colours{coloursOf(darkTokens, true), coloursOf(lightTokens, false)} {
		ground := luminance(c.Bg)
		for h := range hues {
			own := luminance(c.Hue(h))
			if got := (max(own, ground) + 0.05) / (min(own, ground) + 0.05); got < 3 {
				t.Errorf("dark %v: hue %d is %.2f:1", c.Dark, h, got)
			}
		}
	}
}
