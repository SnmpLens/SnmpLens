//go:build linux || (windows && amd64)

package a11y

import "unicode"

// pieceAt is the character, the word, the sentence or the line a place is in.
func pieceAt(all []rune, at int, kind uint32) (from, to int) {
	switch kind {
	case 0:
		return at, min(at+1, len(all))
	case 1:
		word := func(r rune) bool { return !unicode.IsSpace(r) }
		from, to = at, at
		for from > 0 && word(all[from-1]) && (at >= len(all) || word(all[min(at, len(all)-1)])) {
			from--
		}
		for to < len(all) && word(all[to]) {
			to++
		}
		for to < len(all) && !word(all[to]) && all[to] != '\n' {
			to++ // a word goes to the start of the next one
		}
		return from, to
	}
	from, to = at, at
	for from > 0 && all[from-1] != '\n' {
		from--
	}
	for to < len(all) && all[to] != '\n' {
		to++
	}
	if to < len(all) {
		to++
	}
	return from, to
}

// stretch is a part of a text a reader goes through a character, a word or a line at a
// time. Empty, it is a place between two characters, as the caret is.
type stretch struct {
	all      []rune
	from, to int
}

// unit is how much at a time, by the numbers of Windows' TextUnit.
type unit int32

const (
	byCharacter unit = 0
	byWord      unit = 2
	byLine      unit = 3
	byParagraph unit = 4
)

// begins says whether a unit begins at i. Any other than those above is all of the text.
func (s stretch) begins(u unit, i int) bool {
	after := i > 0 && s.all[i-1] == '\n'
	switch {
	case i == 0:
		return true
	case u == byCharacter:
		return true
	case u == byLine || u == byParagraph:
		return after
	case u == byWord:
		return after || i < len(s.all) && (s.all[i] == '\n' || !unicode.IsSpace(s.all[i]) && unicode.IsSpace(s.all[i-1]))
	}
	return false
}

func (s stretch) next(u unit, i int) int {
	for i++; i < len(s.all) && !s.begins(u, i); i++ {
	}
	return min(i, len(s.all))
}

func (s stretch) before(u unit, i int) int {
	for i--; i > 0 && !s.begins(u, i); i-- {
	}
	return max(i, 0)
}

// start is where the unit that i is in begins.
func (s stretch) start(u unit, i int) int {
	if s.begins(u, i) {
		return i
	}
	return s.before(u, i)
}

// expand makes it the unit it begins in.
func (s *stretch) expand(u unit) {
	s.from = s.start(u, s.from)
	s.to = s.next(u, s.from)
}

// move goes count units on, or back, and says how many it went: one that was empty stays
// so, and any other becomes the unit it comes to.
func (s *stretch) move(u unit, count int) int {
	if count == 0 {
		return 0
	}
	empty, at, went := s.from == s.to, s.from, 0
	if !empty || count < 0 {
		if b := s.start(u, at); b != at && empty {
			at, went = b, -1 // back to the start of the one it is in
		} else {
			at = b
		}
	}
	for went < count {
		n := s.next(u, at)
		if n == at || n == len(s.all) && !empty && !(u != byCharacter && s.begins(u, n)) {
			break
		}
		at, went = n, went+1
	}
	for went > count && at > 0 {
		at, went = s.before(u, at), went-1
	}
	s.from, s.to = at, at
	if !empty {
		s.to = s.next(u, at)
	}
	return went
}

// moveEnd moves one of its ends by count units, and the other with it where they would
// cross.
func (s *stretch) moveEnd(end bool, u unit, count int) int {
	at, went := s.from, 0
	if end {
		at = s.to
	}
	for ; went < count && at < len(s.all); went++ {
		at = s.next(u, at)
	}
	for ; went > count && at > 0; went-- {
		at = s.before(u, at)
	}
	s.put(end, at)
	return went
}

func (s *stretch) put(end bool, at int) {
	if end {
		s.to, s.from = at, min(s.from, at)
	} else {
		s.from, s.to = at, max(s.to, at)
	}
}
