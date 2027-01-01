//go:build linux || (windows && amd64)

package a11y

import "testing"

func TestATextIsGoneThroughByItsUnits(t *testing.T) {
	const text = "un deux\n\ntrois  quatre\n"
	for _, tc := range []struct {
		name     string
		from, to int
		do       func(s *stretch) int
		want     string
		went, at int
	}{
		{"the character at the caret", 3, 3, func(s *stretch) int { s.expand(byCharacter); return 0 }, "d", 0, 3},
		{"no character after the last", 23, 23, func(s *stretch) int { s.expand(byCharacter); return 0 }, "", 0, 23},
		{"the word it is in, with its space", 1, 1, func(s *stretch) int { s.expand(byWord); return 0 }, "un ", 0, 0},
		{"the space belongs to the word before", 2, 2, func(s *stretch) int { s.expand(byWord); return 0 }, "un ", 0, 0},
		{"its line", 5, 5, func(s *stretch) int { s.expand(byLine); return 0 }, "un deux\n", 0, 0},
		{"an empty line", 8, 8, func(s *stretch) int { s.expand(byLine); return 0 }, "\n", 0, 8},
		{"the empty line at the end", 23, 23, func(s *stretch) int { s.expand(byLine); return 0 }, "", 0, 23},
		{"all of it", 5, 5, func(s *stretch) int { s.expand(6); return 0 }, text, 0, 0},
		{"the next word", 0, 3, func(s *stretch) int { return s.move(byWord, 1) }, "deux", 1, 3},
		{"two lines on", 0, 8, func(s *stretch) int { return s.move(byLine, 2) }, "trois  quatre\n", 2, 9},
		{"no further than the last", 0, 8, func(s *stretch) int { return s.move(byLine, 9) }, "", 3, 23},
		{"no further than the last character", 21, 22, func(s *stretch) int { return s.move(byCharacter, 9) }, "\n", 1, 22},
		{"back to the first", 9, 23, func(s *stretch) int { return s.move(byLine, -9) }, "un deux\n", -2, 0},
		{"a caret back to the start of its word", 5, 5, func(s *stretch) int { return s.move(byWord, -1) }, "", -1, 3},
		{"a caret to the end", 9, 9, func(s *stretch) int { return s.move(byCharacter, 99) }, "", 14, 23},
		{"its end further", 3, 3, func(s *stretch) int { return s.moveEnd(true, byCharacter, 4) }, "deux", 4, 3},
		{"its start past its end", 0, 2, func(s *stretch) int { return s.moveEnd(false, byLine, 1) }, "", 1, 8},
		{"its end before its start", 9, 14, func(s *stretch) int { return s.moveEnd(true, byLine, -2) }, "", -2, 8},
	} {
		s := stretch{[]rune(text), tc.from, tc.to}
		went := tc.do(&s)
		if got := string(s.all[s.from:s.to]); got != tc.want || went != tc.went || s.from != tc.at {
			t.Errorf("%s: %q at %d after %d, want %q at %d after %d", tc.name, got, s.from, went, tc.want, tc.at, tc.went)
		}
	}
	// A reader goes through all of it once, and comes back, whatever the unit.
	for _, u := range []unit{byCharacter, byWord, byLine, byParagraph, 1, 5, 6} {
		s, read := stretch{all: []rune(text)}, ""
		for s.expand(u); ; {
			read += string(s.all[s.from:s.to])
			if s.move(u, 1) == 0 {
				break
			}
		}
		if read != text {
			t.Errorf("by %d: read %q", u, read)
		}
		if s.move(u, -1000); s.from != 0 {
			t.Errorf("by %d: came back to %d", u, s.from)
		}
	}
	empty := stretch{}
	if empty.expand(byWord); empty.move(byLine, 1) != 0 || empty.move(byWord, -1) != 0 || empty.moveEnd(true, byLine, 3) != 0 || empty.to != 0 {
		t.Errorf("an empty text: %+v", empty)
	}
}

// page is a window made by hand, each node with the number it is given.
func page(focus uint32, root *Node) *Page {
	p := &Page{Root: root, byID: map[uint32]*Node{}}
	root.each(func(n *Node) {
		p.byID[n.ID] = n
		for _, k := range n.Kids {
			k.Up = n
		}
	})
	p.Focus = p.byID[focus]
	return p
}
