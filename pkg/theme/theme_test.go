package theme

import (
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strings"
	"testing"
)

// short is a theme with nothing in it but what it cannot do without.
const short = `{
  "kind": "snmplens-theme", "formatVersion": 1, "id": "ink", "name": "Ink",
  "dark": {"--bg-color": "#101820", "--text-color": "#e8e8e8", "--accent-color": "#ffb454"},
  "light": {"--bg-color": "#fffdf5", "--text-color": "#202020", "--accent-color": "#8a4b00"}
}`

// A theme that says three colours has every one, and everything written in it can be read:
// what is left out is worked out so as to be, and what is given is as it was given.
func TestAShortThemeIsWhole(t *testing.T) {
	th, err := Parse([]byte(short))
	if err != nil {
		t.Fatal(err)
	}
	if th.ID != "custom:ink" || !th.IsCustom() || th.Slug() != "ink" {
		t.Errorf("its ID is %q", th.ID)
	}
	for _, dark := range []bool{true, false} {
		c := th.Colours(dark)
		for _, name := range Tokens() {
			if _, ok := c[name]; !ok {
				t.Errorf("dark %v: no %s", dark, name)
			}
		}
		if weak := th.Weak(dark); len(weak) > 0 {
			t.Errorf("dark %v: worked out, and too weak: %+v", dark, weak)
		}
	}
	if c := th.Colours(true); c["--bg-color"] != 0x101820 || c["--accent-fill"] != 0xffb454 || c["--text-on-accent"] != 0x101820 {
		t.Errorf("the page %s, a button %s with %s on it", Hex(c["--bg-color"]), Hex(c["--accent-fill"]), Hex(c["--text-on-accent"]))
	}
	// The greys are its own and not the default's: between its page and its text, in order.
	c := th.Colours(true)
	last := 0.0
	for _, name := range []string{"--bg-color", "--bg-light-color", "--bg-lighter-color", "--border-color", "--bg-disabled",
		"--border-hover", "--text-muted", "--text-dimmed", "--text-light", "--text-color"} {
		if l := luminance(c[name]); l < last {
			t.Errorf("%s is darker than what comes before it", name)
		} else {
			last = l
		}
	}
}

// One side is enough, and the other is not made up.
func TestAThemeMayHaveOneSide(t *testing.T) {
	th, err := Parse([]byte(`{"kind":"snmplens-theme","formatVersion":1,"id":"a","name":"A",
		"dark":{"--bg-color":"#000000","--text-color":"#ffffff","--accent-color":"#00ff00"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !th.Has(true) || th.Has(false) || th.Colours(false) != nil || th.Weak(false) != nil {
		t.Error("it gives a dark side and no other")
	}
}

// A file is somebody else's: what is not in the format is refused and named where it is, and
// everything that is wrong is said at once.
func TestAThemeIsReadStrictly(t *testing.T) {
	side := `"dark": {"--bg-color": "#101820", "--text-color": "#e8e8e8", "--accent-color": "#ffb454"}`
	head := `"kind": "snmplens-theme", "formatVersion": 1, "id": "ink", "name": "Ink"`
	for _, c := range []struct {
		name, file string
		want       []Problem
	}{
		{"nothing", ``, []Problem{{"", NotATheme, ""}}},
		{"a picture", "\x89PNG\r\n", []Problem{{"", NotATheme, ""}}},
		{"null", `null`, []Problem{{"", NotATheme, ""}}},
		{"a list", `[]`, []Problem{{"", NotATheme, ""}}},
		{"something after it", `{` + head + `,` + side + `} {}`, []Problem{{"", NotATheme, ""}}},
		{"a preset", `{"formatVersion": 2, "name": "x"}`, []Problem{{"kind", NotATheme, ""}}},
		{"a later format", `{"kind": "snmplens-theme", "formatVersion": 2}`, []Problem{{"formatVersion", NewFormat, "2"}}},
		{"no side", `{` + head + `}`, []Problem{{"", NoSide, ""}}},
		{"another field", `{` + head + `, "font": "Comic Sans", ` + side + `}`, []Problem{{"font", Unknown, ""}}},
		{"another colour", `{` + head + `, "dark": {"--bg-color": "#101820", "--text-color": "#e8e8e8", "--accent-color": "#ffb454", "--accent-colour": "#ffb454"}}`,
			[]Problem{{"dark.--accent-colour", Unknown, ""}}},
		{"no accent", `{` + head + `, "dark": {"--bg-color": "#101820", "--text-color": "#e8e8e8"}}`,
			[]Problem{{"dark.--accent-color", Missing, ""}}},
		{"not colours", `{` + head + `, "dark": {"--bg-color": "#123", "--text-color": "red", "--accent-color": 7, "--oid-color": "#ffffff80"}}`,
			[]Problem{{"dark.--accent-color", NotColour, "7"}, {"dark.--bg-color", NotColour, "#123"},
				{"dark.--oid-color", NotColour, "#ffffff80"}, {"dark.--text-color", NotColour, "red"}}},
		{"a side that is a text", `{` + head + `, "light": "white"}`, []Problem{{"light", WrongType, ""}}},
		{"an ID that is a path", `{"kind": "snmplens-theme", "formatVersion": 1, "id": "../presets/x", "name": "Ink", ` + side + `}`,
			[]Problem{{"id", BadID, "../presets/x"}}},
		{"an ID that is a device", `{"kind": "snmplens-theme", "formatVersion": 1, "id": "con", "name": "Ink", ` + side + `}`,
			[]Problem{{"id", BadID, "con"}}},
		{"no ID and no name", `{"kind": "snmplens-theme", "formatVersion": 1, ` + side + `}`,
			[]Problem{{"name", Missing, ""}, {"id", Missing, ""}}},
		{"a name that turns the line around", `{"kind": "snmplens-theme", "formatVersion": 1, "id": "ink", "name": "In\u202ek", ` + side + `}`,
			[]Problem{{"name", NotText, "Ink"}}},
		{"a long name", `{"kind": "snmplens-theme", "formatVersion": 1, "id": "ink", "name": "` + strings.Repeat("a", 41) + `", ` + side + `}`,
			[]Problem{{"name", NotText, strings.Repeat("a", 41)}}},
		{"moved elsewhere", `{` + head + `, ` + side + `, "moved": {"grey": {}, "dark": {"--x": "#000000"}}}`,
			[]Problem{{"moved.dark.--x", Unknown, ""}, {"moved.grey", Unknown, ""}}},
	} {
		_, err := Parse([]byte(c.file))
		if got := Problems(err); !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if err != nil && err.Error() == "" {
			t.Errorf("%s: refused without a word", c.name)
		}
	}
	if _, err := Parse(append([]byte(short), make([]byte, MaxFileBytes)...)); !slices.Equal(Problems(err), []Problem{{Code: TooLarge}}) {
		t.Errorf("a file of 64 KB: %v", err)
	}
	// Notepad writes a mark before the first character.
	if _, err := Parse([]byte("\xef\xbb\xbf" + short)); err != nil {
		t.Errorf("with a byte order mark: %v", err)
	}
}

// What is exported can be read, holds every colour and looks the same; and it is another
// theme, so that importing it takes the place of nothing.
func TestACopyIsAThemeOfItsOwn(t *testing.T) {
	th, _ := Parse([]byte(short))
	for _, from := range append(Embedded(), th) {
		copied, err := Parse(from.Copy())
		if err != nil {
			t.Fatalf("%s: %v\n%s", from.Name, err, from.Copy())
		}
		if copied.ID == from.ID || copied.Name == from.Name || copied.Author != from.Author || copied.Licence != from.Licence {
			t.Errorf("%s: its copy is %q, %q by %q", from.Name, copied.ID, copied.Name, copied.Author)
		}
		for _, dark := range []bool{true, false} {
			if from.Has(dark) != copied.Has(dark) || !maps.Equal(from.Colours(dark), copied.Colours(dark)) {
				t.Errorf("%s, dark %v: the copy has other colours", from.Name, dark)
			}
			if copied.Has(dark) && len(copied.given[side(dark)]) != len(Tokens()) {
				t.Errorf("%s, dark %v: the copy says %d colours of %d", from.Name, dark, len(copied.given[side(dark)]), len(Tokens()))
			}
		}
	}
}

// lagunesOwn are the pairs of the default theme that ask for more than it has: the star and
// the curves of its light side, validated together (frontend/src/utils/chartPalette.js) and
// left as they are, since that look is not to change by a pixel.
func lagunesOwn(w Weak) bool {
	return w.Of == "--favorites-color" || strings.HasPrefix(w.Of, "--series-")
}

// Every theme SnmpLens comes with can be read: the pairs the stylesheet's own test holds the
// default to, at 4.5:1, and what is drawn at 3:1.
func TestEveryThemeReads(t *testing.T) {
	seen := map[string]bool{}
	for _, th := range Embedded() {
		if th.IsCustom() || !IsSlug(th.ID) || seen[th.ID] || seen[th.Name] {
			t.Errorf("%q: %q is taken, or no ID", th.Name, th.ID)
		}
		seen[th.ID], seen[th.Name] = true, true
		if th.Author == "" || th.Licence == "" || !strings.HasPrefix(th.Source, "https://") {
			t.Errorf("%s: whose it is, where it comes from and its licence are to be said: %q, %q, %q", th.Name, th.Author, th.Source, th.Licence)
		}
		for _, dark := range []bool{true, false} {
			for _, w := range th.Weak(dark) {
				if th.ID == Default && !dark && lagunesOwn(w) {
					continue
				}
				t.Errorf("%s, dark %v: %s on %s is %.2f:1, under %g:1", th.Name, dark, w.Of, w.On, w.Ratio, w.Least)
			}
			if c := th.Colours(dark); c != nil && (luminance(c["--bg-color"]) < luminance(c["--text-color"])) != dark {
				t.Errorf("%s: its side for dark %v is not", th.Name, dark)
			}
		}
	}
	if Embedded()[0].ID != Default {
		t.Errorf("the first is %s", Embedded()[0].Name)
	}
}

// A palette is somebody's, and a colour that is not theirs is said to be moved, with what it
// is there: one that was moved for nothing, or by more than reading it took, is not theirs
// any more.
func TestAColourIsMovedOnlyToBeRead(t *testing.T) {
	for _, th := range Embedded() {
		for _, dark := range []bool{true, false} {
			now := th.Colours(dark)
			for name, was := range th.Moved(dark) {
				got, given := th.given[side(dark)][name]
				if !given || got == was {
					t.Errorf("%s, dark %v: %s is said to be moved and is not", th.Name, dark, name)
					continue
				}
				before := maps.Clone(now)
				before[name] = was
				weak := false
				for _, p := range Pairs() {
					weak = weak || (p.Of == name || p.On == name) && Contrast(before[p.Of], before[p.On]) < p.Least
				}
				if !weak {
					t.Errorf("%s, dark %v: %s reads at %s, and was moved to %s", th.Name, dark, name, Hex(was), Hex(got))
				}
			}
		}
	}
}

func TestTheNearestColourThatReads(t *testing.T) {
	for _, c := range []struct {
		of  uint32
		on  []uint32
		why string
	}{
		{0x62656b, []uint32{0xffffff}, "one that reads is left alone"},
		{0x4c566a, []uint32{0x2e3440}, "Nord's comments, on its page"},
		{0xd79921, []uint32{0xfbf1c7}, "Gruvbox's yellow, on its light page"},
		{0x7f7f7f, []uint32{0x101010, 0x303030}, "a grey, on two"},
	} {
		got := Fit(c.of, TextRatio, c.on...)
		n := least(got, c.on)
		if n < TextRatio || got != c.of && n > TextRatio+0.12 {
			t.Errorf("%s: %s, %.2f:1", c.why, Hex(got), n)
		}
		_, a, b := oklab(c.of)
		if _, x, y := oklab(got); math.Hypot(a, b) > 0.03 && math.Abs(math.Remainder(math.Atan2(b, a)-math.Atan2(y, x), 2*math.Pi)) > 0.06 {
			t.Errorf("%s: another hue, %s from %s", c.why, Hex(got), Hex(c.of))
		}
	}
	// There and back is the same colour.
	for _, c := range []uint32{0, 0xffffff, 0xd79921, 0x2e7a9c, 0xff0000, 0x00ff00, 0x0000ff} {
		if got := atLightness(oklab(c)); got != c {
			t.Errorf("%s comes back as %s", Hex(c), Hex(got))
		}
	}
	// Nothing reads on both black and white: the better of the two ends.
	if got := Fit(0x808080, TextRatio, 0x000000, 0xffffff); got != 0xffffff && got != 0 {
		t.Errorf("on black and on white: %s", Hex(got))
	}
	if Contrast(0, 0xffffff) != 21 {
		t.Errorf("black on white is %v:1", Contrast(0, 0xffffff))
	}
}

// The files are named after their IDs and written as File writes them, so that a change of
// one shows as what was changed.
func TestTheFilesAreInOneForm(t *testing.T) {
	entries, err := files.ReadDir("themes")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, _ := files.ReadFile("themes/" + e.Name())
		th, err := parse(data)
		if err != nil {
			t.Errorf("%s: %v", e.Name(), err)
			continue
		}
		if e.Name() != th.ID+path.Ext(e.Name()) || path.Ext(e.Name()) != ".json" {
			t.Errorf("%s holds %q", e.Name(), th.ID)
		}
		if want := strings.ReplaceAll(string(data), "\r\n", "\n"); string(th.File()) != want {
			t.Errorf("%s: written otherwise than SnmpLens writes a theme", e.Name())
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(short))
	f.Add(Get(Default).File())
	f.Add([]byte(`{"kind":"snmplens-theme","formatVersion":1,"id":"a","name":"A","dark":{},"moved":{"dark":null}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		th, err := Parse(data)
		if err != nil {
			if len(Problems(err)) == 0 {
				t.Fatalf("refused, and nothing said: %v", err)
			}
			return
		}
		if !IsSlug(th.Slug()) || !legible(th.Name, 40) {
			t.Fatalf("read: %q, %q", th.ID, th.Name)
		}
		again, err := Parse(th.Copy())
		if err != nil {
			t.Fatalf("its copy is refused: %v", err)
		}
		if fmt.Sprint(again.Colours(true), again.Colours(false)) != fmt.Sprint(th.Colours(true), th.Colours(false)) {
			t.Fatal("its copy has other colours")
		}
	})
}

// Eight curves are told apart by their colour alone, so no two of a theme's are nearer to each
// other than those of the default nearly are.
func TestTheCurvesAreToldApart(t *testing.T) {
	for _, th := range Embedded() {
		for _, dark := range []bool{true, false} {
			c := th.Colours(dark)
			for i := range Series {
				for j := range i {
					a, b := c[SeriesToken(j)], c[SeriesToken(i)]
					if c != nil && apart(a, b) < 0.055 {
						t.Errorf("%s, dark %v: curves %d and %d are %s and %s", th.Name, dark, j+1, i+1, Hex(a), Hex(b))
					}
				}
			}
			for _, p := range [][2]string{{"--success-color", "--warning-color"}, {"--warning-color", "--error-color"}, {"--success-color", "--error-color"}} {
				if a, b := c[p[0]], c[p[1]]; c != nil && apart(a, b) < 0.065 {
					t.Errorf("%s, dark %v: %s and %s are %s and %s, %.3f apart", th.Name, dark, p[0], p[1], Hex(a), Hex(b), apart(a, b))
				}
			}
		}
	}
}

// The one for whom reading is hard asks for more: 7:1, WCAG's AAA, and lines that are seen.
func TestHighContrastIsHigh(t *testing.T) {
	th := Get("contrast")
	if th == nil {
		t.Skip("it is not among them")
	}
	for _, dark := range []bool{true, false} {
		c := th.Colours(dark)
		for _, p := range Pairs() {
			most := 7.0
			if p.Least == GraphicRatio {
				most = TextRatio
			}
			if n := Contrast(c[p.Of], c[p.On]); n < most {
				t.Errorf("dark %v: %s on %s is %.2f:1", dark, p.Of, p.On, n)
			}
		}
		for _, line := range []string{"--border-color", "--border-hover"} {
			if n := least(c[line], []uint32{c["--bg-color"], c["--bg-light-color"], c["--bg-lighter-color"]}); n < GraphicRatio {
				t.Errorf("dark %v: %s is %.2f:1", dark, line, n)
			}
		}
	}
}

// apart is how far one colour is from another in Oklab, where the same distance is as easily
// seen anywhere.
func apart(a, b uint32) float64 {
	l, m, n := oklab(a)
	x, y, z := oklab(b)
	return math.Sqrt((l-x)*(l-x) + (m-y)*(m-y) + (n-z)*(n-z))
}
