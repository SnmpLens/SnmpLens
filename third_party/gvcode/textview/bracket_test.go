package textview

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/text"
)

func TestNearestMatchingBrackets(t *testing.T) {
	view := NewTextView()
	gtx := layout.Context{}
	shaper := text.NewShaper()

	setup := func(input string, caret int) func() {
		return func() {
			view.SetText(input)
			view.Layout(gtx, shaper)
			view.SetCaret(caret, caret)
		}
	}

	cases := []struct {
		setup func()
		want  []int
	}{
		{
			setup: setup("{abc}", 0),
			want:  []int{0, 4},
		},

		{
			setup: setup("{abc}", 4),
			want:  []int{0, 4},
		},

		{
			setup: setup("{abc}", 1),
			want:  []int{0, 4},
		},

		{
			setup: setup("{a[b]c}", 0),
			want:  []int{0, 6},
		},

		{
			setup: setup("{a[b]c}", 2),
			want:  []int{2, 4},
		},
		{
			setup: setup("{a[b]c}", 3),
			want:  []int{2, 4},
		},
		{
			setup: setup("{a[b]cde}", 6),
			want:  []int{0, 8},
		},
		{
			setup: setup("{ab)c}", 3),
			want:  []int{-1, 3},
		},
		{
			setup: setup("{ab(c}", 3),
			want:  []int{3, -1},
		},
	}

	for i, tc := range cases {
		t.Run(fmt.Sprintf("case %d", i), func(t *testing.T) {
			tc.setup()
			left, right := view.NearestMatchingBrackets()
			if left != tc.want[0] || right != tc.want[1] {
				t.Logf("expected [%d, %d], got [%d, %d]", tc.want[0], tc.want[1], left, right)
				t.Fail()
			}
		})
	}

	// Test self-paired brackets (e.g. $$).
	selfPairedCases := []struct {
		input string
		caret int
		want  []int
	}{
		// $$ with caret between them — the right $ is the closing bracket.
		{"$$", 1, []int{0, 1}},
		// $$ with caret before both — finds the pair to the right.
		{"$$", 0, []int{0, 1}},
		// $$ with caret after both — finds the pair to the left.
		{"$$", 2, []int{0, 1}},
		// $abc$ with caret inside content — finds enclosing pair.
		{"$abc$", 0, []int{0, 4}},
		{"$abc$", 2, []int{0, 4}},
	}

	for i, tc := range selfPairedCases {
		t.Run(fmt.Sprintf("selfPaired_%d", i), func(t *testing.T) {
			view.BracketsQuotes.SetBrackets(map[rune]rune{'$': '$'})
			view.SetText(tc.input)
			view.Layout(gtx, shaper)
			view.SetCaret(tc.caret, tc.caret)
			left, right := view.NearestMatchingBrackets()
			if left != tc.want[0] || right != tc.want[1] {
				t.Logf("input=%q caret=%d: expected [%d, %d], got [%d, %d]",
					tc.input, tc.caret, tc.want[0], tc.want[1], left, right)
				t.Fail()
			}
		})
	}
}

// SnmpLens's patch: at the end of a large text the search reads a window
// round the caret, not the whole text, and still finds the brackets there,
// whatever the text before them holds. The bound is held by what it finds —
// nothing past the window — and not by a clock, which the race detector or a
// busy runner stretches.
func TestNearestMatchingBracketsAtTheEndOfALargeText(t *testing.T) {
	view := NewTextView()
	gtx := layout.Context{}
	shaper := text.NewShaper()
	var b strings.Builder
	for b.Len() < 1<<20 {
		b.WriteString("ipAddressTable OBJECT-TYPE -- é漢字\n    ::= { ip 34 }\n")
	}
	head := utf8.RuneCountInString(b.String())
	b.WriteString("{ abc }")
	view.SetText(b.String())
	view.Layout(gtx, shaper)
	view.SetCaret(head+3, head+3)

	start := time.Now()
	left, right := view.NearestMatchingBrackets()
	t.Logf("found in %v", time.Since(start))
	if left != head || right != head+6 {
		t.Errorf("found %d and %d, want %d and %d", left, right, head, head+6)
	}

	// Further from the caret than the window, nothing is matched.
	view.SetText("{" + strings.Repeat("x", 3*bracketWindow) + "}")
	view.Layout(gtx, shaper)
	view.SetCaret(3*bracketWindow/2, 3*bracketWindow/2)
	if left, right := view.NearestMatchingBrackets(); left != -1 || right != -1 {
		t.Errorf("past the window: %d and %d", left, right)
	}
}
