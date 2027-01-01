package gvcode

import (
	"image"
	"image/color"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
	"github.com/oligo/gvcode/textstyle/syntax"
)

// drawnEditor is an editor with a text, and what draws a frame of it.
func drawnEditor(doc string, wrap bool) (*Editor, func()) {
	ed := &Editor{}
	cs := syntax.ColorScheme{}
	cs.Foreground = gvcolor.MakeColor(color.NRGBA{A: 255})
	cs.Background = gvcolor.MakeColor(color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	cs.SelectColor = gvcolor.MakeColor(color.NRGBA{B: 255, A: 80})
	ed.WithOptions(WrapLine(wrap), WithTextSize(unit.Sp(13)), WithColorScheme(cs))
	ed.SetText(doc)
	shaper, ops := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection())), new(op.Ops)
	frame := func() {
		ops.Reset()
		ed.Layout(layout.Context{Ops: ops, Constraints: layout.Exact(image.Pt(400, 300)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}, shaper)
	}
	frame()
	return ed, frame
}

// highlights are the decorations of a source in the whole text, in order.
func highlights(ed *Editor, source string) [][2]int {
	tree := (*decoration.DecorationTree)(reflect.ValueOf(ed.text).Elem().FieldByName("decorations").UnsafePointer())
	var out [][2]int
	for _, d := range tree.QueryRange(0, ed.Len()) {
		if d.Source == source {
			out = append(out, [2]int{d.Start, d.End})
		}
	}
	slices.SortFunc(out, func(a, b [2]int) int { return a[0] - b[0] })
	return out
}

// seen are those of a list with something on the screen.
func seen(ed *Editor, all [][2]int) [][2]int {
	v := ed.text.Visible()
	var out [][2]int
	for _, o := range all {
		if o[0] < v.To && o[1] > v.From {
			out = append(out, o)
		}
	}
	return out
}

// What is highlighted on the screen, wherever it is in the file, is what was found in the whole
// text, and nothing is highlighted where nobody sees it.
func TestWhatIsOnTheScreenIsHighlighted(t *testing.T) {
	mib, err := os.ReadFile("../../mibs/IP-MIB")
	if err != nil {
		t.Skip("this copy of gvcode is not in SnmpLens's repository")
	}
	doc := StripLineEnding(string(mib))
	words := map[string][][2]int{} // each word, where it is in the whole text
	for _, wrap := range []bool{false, true} {
		ed, frame := drawnEditor(doc, wrap)
		whole := 0
		for _, half := range []int{0, 2, 1} {
			ed.text.ScrollRel(0, ed.text.ScrollBounds().Max.Y*half/2-ed.text.ScrollOff().Y+7*half)
			frame()
			v := ed.text.Visible()
			for at := v.From + 1; at < v.To; at += 53 {
				ed.SetCaret(at, at)
				ed.wordHighlighter.MarkActive(true)
				frame()
				from, to := ed.text.WordBoundariesAt(at, false)
				all, known := words[doc[from:to]]
				if !known {
					all = ed.text.FindAllWordOccurrences(from, to, false)
					words[doc[from:to]] = all
				}
				whole = max(whole, len(all))
				if got, want := highlights(ed, wordHighlightSource), seen(ed, all); !slices.Equal(got, want) {
					t.Fatalf("wrapped %v, the word %q at %d: %v highlighted, %v are on the screen", wrap, doc[from:to], at, got, want)
				}
			}
			for at := v.From; at < v.To; at += 113 {
				ed.SetCaret(at+at%4+1, at)
				frame()
				all := ed.text.FindAllTextOccurrences(at, at+at%4+1)
				all = slices.DeleteFunc(all, func(o [2]int) bool { return o[0] == at })
				if got, want := highlights(ed, selectionHighlightSource), seen(ed, all); !slices.Equal(got, want) {
					t.Fatalf("wrapped %v, %q selected at %d: %v highlighted, %v are on the screen", wrap, ed.SelectedText(), at, got, want)
				}
			}
			ed.SetCaret(0, 0)
		}
		if whole < 100 {
			t.Fatalf("no word of the file is there more than %d times: nothing was seen to be left out", whole)
		}
	}
}

// A word longer than the screen, and one that begins before it or ends after it, are highlighted
// as they are in the whole text.
func TestAWordCutByTheScreenIsHighlighted(t *testing.T) {
	long := strings.Repeat("giant", 250)
	ed, frame := drawnEditor(strings.Repeat("giant "+long+" ", 3), true)
	for y := 0; y < ed.text.ScrollBounds().Max.Y; y += 250 {
		ed.text.ScrollRel(0, y-ed.text.ScrollOff().Y)
		for _, at := range []int{2, 20} {
			ed.SetCaret(at, at)
			ed.wordHighlighter.MarkActive(true)
			frame()
			from, to := ed.text.WordBoundariesAt(at, false)
			if got, want := highlights(ed, wordHighlightSource), seen(ed, ed.text.FindAllWordOccurrences(from, to, false)); !slices.Equal(got, want) {
				t.Errorf("at %d of the text, the word of %d letters: %v highlighted, %v are on the screen", y, to-from, got, want)
			}
		}
	}
}

// The highlight follows what the screen shows: scrolled, the word is looked for again wherever
// the caret is; edited, nothing is until the caret moves; and another text has none.
func TestTheHighlightFollowsTheScreen(t *testing.T) {
	ed, frame := drawnEditor(strings.Repeat("name other\n", 400), false)
	ed.SetCaret(2, 2)
	ed.wordHighlighter.MarkActive(true)
	frame()
	check := func(when string, first, size int) {
		t.Helper()
		v := ed.text.Visible()
		var want [][2]int
		for at := first; at < v.To; at += size {
			if at+4 > v.From {
				want = append(want, [2]int{at, at + 4})
			}
		}
		if got := highlights(ed, wordHighlightSource); len(want) == 0 || !slices.Equal(got, want) {
			t.Fatalf("%s: %v highlighted, %v are on the screen", when, got, want)
		}
	}
	check("at the top", 0, 11)
	for range 20 {
		ed.text.ScrollRel(0, 97)
		frame()
		check("scrolled", 0, 11)
	}
	ed.text.Replace(0, 4, "else")
	for range 2 {
		frame()
		if got := highlights(ed, wordHighlightSource); len(got) != 0 {
			t.Fatalf("the text has changed, and the caret has not moved since: %v", got)
		}
		ed.text.ScrollRel(0, 97)
	}
	ed.SetCaret(13, 13)
	ed.wordHighlighter.MarkActive(true)
	frame()
	check("the caret moved", 11, 11)
	ed.SetText("another text, and no name under the caret")
	frame()
	if got := highlights(ed, wordHighlightSource); len(got) != 0 {
		t.Errorf("another text is highlighted as the last one was: %v", got)
	}
}
