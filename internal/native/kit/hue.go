package kit

import "image/color"

// Hue is the colour an icon says a kind of thing in, where many kinds are
// listed together and are told apart at a glance: the MIB tree. The icon's
// shape says it too, never the colour alone.
type Hue int

const (
	HueNone Hue = iota // muted: what most of the list is
	HueYellow
	HueBlue
	HueGreen
	HueRed
	HueViolet
	HueOrange
)

// hues are the dark theme's and the light's, each at the 3:1 a graphic asks
// for on its background (hue_test.go), and as soft as the palette around them:
// the dark theme's are its accent and status colours. The light theme's are no
// darker than that needs: a line this thin in a colour as dark as text reads
// as grey.
var hues = map[Hue][2]uint32{
	HueYellow: {0xd9b36c, 0xab7a1e},
	HueBlue:   {0x7faad6, 0x3f7fc4},
	HueGreen:  {0x8dbb8f, 0x3f8f55},
	HueRed:    {0xe08a84, 0xc4524b},
	HueViolet: {0xb5a4dc, 0x8263c4},
	HueOrange: {0xdfa07a, 0xc0652c},
}

// Hue is h in the theme.
func (c Colours) Hue(h Hue) color.NRGBA {
	pair, ok := hues[h]
	switch {
	case !ok:
		return c.Muted
	case c.Dark:
		return RGB(pair[0])
	}
	return RGB(pair[1])
}
