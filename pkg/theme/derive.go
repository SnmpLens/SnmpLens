package theme

import "strconv"

// The colours a theme may give, by the names frontend/src/style.css gives them.
var stylesheet = []string{
	"--bg-color", "--bg-light-color", "--bg-lighter-color", "--bg-disabled", "--bg-disabled-hover",
	"--border-color", "--border-hover",
	"--text-color", "--text-light", "--text-dimmed", "--text-muted",
	"--accent-color", "--accent-hover-color", "--accent-fill", "--accent-fill-hover", "--text-on-accent",
	"--success-color", "--error-color", "--error-dark", "--error-hover", "--warning-color", "--text-on-status",
	"--oid-color", "--name-color", "--favorites-color",
}

// Series is how many curves a chart tells apart by their colour.
const Series = 8

// Hues are what a list tells kinds of things apart by: the MIB tree's icons.
var Hues = []string{"yellow", "blue", "green", "red", "violet", "orange"}

// own are the colours the stylesheet has no name for: the native window's.
var own = func() []string {
	var out []string
	for _, h := range Hues {
		out = append(out, "--hue-"+h)
	}
	for i := range Series {
		out = append(out, SeriesToken(i))
	}
	return out
}()

// SeriesToken is the name of a chart's curve, counted from 0.
func SeriesToken(i int) string { return "--series-" + strconv.Itoa(i+1) }

// Stylesheet are the tokens that are style.css's; Tokens are all of them, in the order a
// file is written in.
func Stylesheet() []string { return append([]string(nil), stylesheet...) }
func Tokens() []string     { return append(Stylesheet(), own...) }

// required are what a side cannot do without: everything else follows from them.
var required = []string{"--bg-color", "--text-color", "--accent-color"}

// Reading text asks for 4.5:1, WCAG's AA; a graphic that says something for 3:1.
const (
	TextRatio    = 4.5
	GraphicRatio = 3
)

// Pair is a colour drawn on another, and the contrast that asks for.
type Pair struct {
	Of, On string
	Least  float64
}

var (
	grounds = []string{"--bg-color", "--bg-light-color", "--bg-lighter-color"}
	// panels are what a chart, a tree and a star are drawn on.
	panels = grounds[:2]
	texts  = []string{"--text-color", "--text-light", "--text-dimmed", "--text-muted", "--accent-color", "--oid-color",
		"--name-color", "--success-color", "--error-color", "--warning-color"}
	statuses = []string{"--success-color", "--error-color", "--warning-color"}
	fills    = []string{"--accent-fill", "--accent-fill-hover", "--error-dark", "--error-hover"}
)

// Pairs are the ones that are held to a contrast: those of
// frontend/tests/contrast.test.mjs, then what is drawn and not written.
func Pairs() []Pair {
	var out []Pair
	for _, t := range texts {
		for _, g := range grounds {
			out = append(out, Pair{t, g, TextRatio})
		}
	}
	for _, f := range fills {
		out = append(out, Pair{"--text-on-accent", f, TextRatio})
	}
	for _, s := range statuses {
		out = append(out, Pair{"--text-on-status", s, TextRatio})
	}
	for _, d := range append([]string{"--favorites-color"}, own...) {
		for _, g := range panels {
			out = append(out, Pair{d, g, GraphicRatio})
		}
	}
	return out
}

// complete is a side with every colour: those the file gives as it gives them, and each of
// the others worked out from them by one rule, a colour's place in the default theme.
//
//   - a grey is mixed from the background and the text, as far from the one to the other as
//     the default's is;
//   - what goes with the accent follows it: what it becomes under the pointer, the fill of a
//     button, an OID;
//   - a colour that means something (good, bad, a kind, a curve) is the default's own;
//
// and what is written or drawn in it is then made as much lighter or darker as reading it
// asks for. What the file gives is never changed.
func complete(given, base map[string]uint32) map[string]uint32 {
	c := make(map[string]uint32, len(stylesheet)+len(own))
	for k, v := range given {
		c[k] = v
	}
	put := func(name string, of func() uint32) {
		if _, ok := c[name]; !ok {
			c[name] = of()
		}
	}
	all := func(names []string) []uint32 {
		out := make([]uint32, len(names))
		for i, n := range names {
			out[i] = c[n]
		}
		return out
	}
	grey := func(name string) uint32 {
		return mix(c["--text-color"], c["--bg-color"], place(base[name], base["--bg-color"], base["--text-color"]))
	}
	for _, name := range []string{"--bg-light-color", "--bg-lighter-color", "--bg-disabled", "--bg-disabled-hover",
		"--border-color", "--border-hover"} {
		put(name, func() uint32 { return grey(name) })
	}
	page, card := all(grounds), all(panels)
	for _, name := range []string{"--text-light", "--text-dimmed", "--text-muted"} {
		put(name, func() uint32 { return Fit(grey(name), TextRatio, page...) })
	}

	accent := c["--accent-color"]
	put("--accent-hover-color", func() uint32 { return Fit(mix(c["--text-color"], accent, 0.25), TextRatio, page...) })
	put("--oid-color", func() uint32 { return Fit(mix(c["--text-color"], accent, 0.2), TextRatio, page...) })
	for _, name := range append([]string{"--name-color"}, statuses...) {
		put(name, func() uint32 { return Fit(base[name], TextRatio, page...) })
	}
	inks := []uint32{c["--bg-color"], c["--text-color"], 0xffffff, 0x000000}
	put("--text-on-status", func() uint32 { return ink(inks, all(statuses)) })

	put("--accent-fill", func() uint32 {
		if on, ok := c["--text-on-accent"]; ok {
			return Fit(accent, TextRatio, on)
		}
		return accent
	})
	put("--text-on-accent", func() uint32 {
		on := []uint32{c["--accent-fill"]}
		for _, f := range fills[1:] {
			if v, ok := c[f]; ok {
				on = append(on, v)
			}
		}
		return ink(inks, on)
	})
	on := c["--text-on-accent"]
	// away is a fill under the pointer: further from what is written on it.
	away := func(fill uint32) uint32 {
		if luminance(on) > luminance(fill) {
			return mix(0x000000, fill, 0.14)
		}
		return mix(0xffffff, fill, 0.2)
	}
	put("--accent-fill-hover", func() uint32 { return away(c["--accent-fill"]) })
	put("--error-dark", func() uint32 { return Fit(c["--error-color"], TextRatio, on) })
	put("--error-hover", func() uint32 { return away(c["--error-dark"]) })

	for _, name := range append([]string{"--favorites-color"}, own...) {
		put(name, func() uint32 { return Fit(base[name], GraphicRatio, card...) })
	}
	return c
}

// place is how far a grey is from the background to the text: 0 is the one, 1 the other.
func place(grey, bg, text uint32) float64 {
	g, b, t := channels(grey), channels(bg), channels(text)
	var sum float64
	for i := range g {
		sum += (g[i] - b[i]) / (t[i] - b[i])
	}
	return sum / 3
}

// ink is the first of inks that reads on every one of on, else the one that reads best.
func ink(inks, on []uint32) uint32 {
	best := inks[0]
	for _, i := range inks {
		n := least(i, on)
		if n >= TextRatio {
			return i
		}
		if n > least(best, on) {
			best = i
		}
	}
	return best
}

// Weak is a pair that has less contrast than it asks for.
type Weak struct {
	Pair
	Ratio float64
}

// Weak are the pairs of a side that have too little contrast, in the order of Pairs. Only a
// colour the file gives can be: the others are worked out so as to have it, unless what
// they are drawn on leaves no such colour.
func (t *Theme) Weak(dark bool) []Weak {
	c := t.Colours(dark)
	if c == nil {
		return nil
	}
	var out []Weak
	for _, p := range Pairs() {
		if n := Contrast(c[p.Of], c[p.On]); n < p.Least {
			out = append(out, Weak{p, n})
		}
	}
	return out
}
