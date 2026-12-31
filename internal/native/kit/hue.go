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

// Hue is h in the theme, which may give its own (--hue-…). The default's are at
// the 3:1 a graphic asks for on its background (hue_test.go), and as soft as the
// palette around them: the dark side's are its accent and status colours. The
// light side's are no darker than that needs: a line this thin in a colour as
// dark as text reads as grey.
func (c Colours) Hue(h Hue) color.NRGBA {
	if h < HueNone || h > HueOrange {
		return c.Muted
	}
	return c.hues[h]
}
