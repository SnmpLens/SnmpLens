package kit

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"gioui.org/widget"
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

// The words of a link answer as one, the space between them included, on each of the lines
// they take.
func TestALinkIsPressedOnAnyOfItsWords(t *testing.T) {
	h := newHarness(400)
	var click widget.Clickable
	w := h.th.Rich(14, h.th.C.Text, Span{Text: "see"}, Span{Text: " the event journal", Click: &click}).Layout
	d := h.frame(w)
	pressed := func(x int) bool {
		h.click(image.Pt(x, d.Size.Y/2))
		hit := click.Clicked(h.gtx)
		h.frame(w)
		return hit
	}
	if pressed(4) {
		t.Error("the word before it answers")
	}
	for x := d.Size.X / 3; x < d.Size.X-2; x += 6 {
		if !pressed(x) {
			t.Errorf("nothing at %d of %d", x, d.Size.X)
		}
	}
	h.gtx.Constraints.Max.X = 80
	if d = h.frame(w); d.Size.X > 80 || d.Size.Y < 30 {
		t.Errorf("in 80: %v", d.Size)
	}
}

// Code longer than the line goes on the next one, and never past the edge.
func TestLongCodeStaysInTheLine(t *testing.T) {
	h := newHarness(200)
	for _, text := range []string{"snmpwalk -v2c -c public 192.0.2.1 1.3.6.1.2.1.31.1.1", strings.Repeat("x", 90)} {
		if d := h.frame(h.th.Rich(14, h.th.C.Text, Span{Text: text, Code: true}).Layout); d.Size.X > 200 || d.Size.Y < 30 {
			t.Errorf("%q takes %v", text, d.Size)
		}
	}
}
