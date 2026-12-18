package kit

import (
	"fmt"
	"strings"
	"testing"
)

// A paragraph breaks where its text has a space, and nowhere else: a word
// that runs from one span into the next stays one, and a code span is never
// broken.
func TestAParagraphBreaksWhereItsTextHasASpace(t *testing.T) {
	words := richWords([]Span{
		{Text: "IP scanner.", Bold: true},
		{Text: " Reads spans ("},
		{Text: "10.0.0.10 - 50", Code: true},
		{Text: ") and "},
		{Text: "lists", Bold: true},
		{Text: ",  twice."},
	})
	var got []string
	for _, w := range words {
		s := w.text
		switch {
		case w.code:
			s = "`" + s + "`"
		case w.bold:
			s = "*" + s + "*"
		}
		if w.spaceBefore {
			s = "_" + s
		}
		got = append(got, s)
	}
	want := "*IP* _*scanner.* _Reads _spans _( `10.0.0.10 - 50` ) _and _*lists* , _twice."
	if g := strings.Join(got, " "); g != want {
		t.Errorf("words %s\nwant  %s", g, want)
	}
}

// The words fill a line and go on to the next, so a narrower paragraph is
// taller, and every line is within the width.
func TestAParagraphWrapsAtItsWidth(t *testing.T) {
	var spans []Span
	for i := range 30 {
		spans = append(spans, Span{Text: fmt.Sprintf("word%d ", i), Bold: i%3 == 0}, Span{Text: "id", Code: i%5 == 0})
	}
	heights := map[int]int{}
	for _, width := range []int{2000, 300, 120} {
		h := newHarness(width)
		dims := h.frame(h.th.Rich(13, h.th.C.Text, spans...).Layout)
		if dims.Size.X > width {
			t.Errorf("at %d px the paragraph is %d px wide", width, dims.Size.X)
		}
		heights[width] = dims.Size.Y
	}
	if !(heights[2000] < heights[300] && heights[300] < heights[120]) {
		t.Errorf("heights by width: %v", heights)
	}
	h := newHarness(400)
	if d := h.frame(h.th.Rich(13, h.th.C.Text).Layout); d.Size.Y != 0 {
		t.Errorf("an empty paragraph is %v", d.Size)
	}
}
