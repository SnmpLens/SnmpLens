package guide

import (
	"strings"
	"unicode/utf8"
)

// Found is a section that a search finds.
type Found struct {
	*Section
	Score float64
	// Words are those of its text that made it be found, as Words cuts them.
	Words map[string]bool
	Read  []Reading
	// Says is the part of it that has the most of them, Marks where they are in it.
	Says  string
	Marks [][2]int
}

// Finder looks into the documentation.
type Finder struct {
	sections []*Section
	index    *Index
}

// Finder reads the book's words, once.
func (b *Book) Finder() *Finder {
	f := &Finder{sections: b.Sections(), index: NewIndex()}
	for _, s := range f.sections {
		title := 7.0
		if s.Level == 1 {
			title = 9
		}
		fields := []Field{{s.Title, title, true}, {s.Page.Title, 2.5, false}, {s.Page.Group, 1, false}, {s.Find, 5, false}}
		if s.Level == 1 {
			fields = append(fields, Field{s.Page.Says, 1.5, false})
		}
		for i := range s.Blocks {
			fields = append(fields, s.Blocks[i].fields()...)
		}
		if e := s.english; e != nil { // what other people and the messages say
			fields = append(fields, Field{e.Title, 4, true})
			for i := range e.Blocks {
				fields = append(fields, Field{e.Blocks[i].Text(), 0.5, false})
			}
		}
		f.index.Add(fields...)
	}
	return f
}

func (b *Block) fields() []Field {
	if b.Kind == Code {
		return []Field{{b.Code, 0.7, false}}
	}
	out := []Field{{b.Text(), 1, false}}
	// What is in bold or in code is what the paragraph is about.
	each := func(spans []Span) {
		for _, s := range spans {
			if s.Bold || s.Code {
				out = append(out, Field{s.Text, 1, false})
			}
			if s.English != "" {
				out = append(out, Field{s.English, 1.5, false})
			}
		}
	}
	each(b.Spans)
	for _, r := range b.Rows {
		for _, c := range r {
			each(c)
		}
	}
	return out
}

// Text is all that a block says, a table's cells apart.
func (b *Block) Text() string {
	switch b.Kind {
	case Code:
		return b.Code
	case Table:
		var rows []string
		for _, r := range b.Rows {
			var cells []string
			for _, c := range r {
				cells = append(cells, Text(c))
			}
			rows = append(rows, strings.Join(cells, " | "))
		}
		return strings.Join(rows, "\n")
	}
	return Text(b.Spans)
}

// Search is at most so many sections that a question finds, the likeliest first.
func (f *Finder) Search(query string, most int) []Found {
	var out []Found
	for _, h := range f.index.Search(query) {
		if len(out) == most {
			break
		}
		s := f.sections[h.Doc]
		d := Found{Section: s, Score: h.Score, Words: h.Words, Read: h.Read}
		d.Says, d.Marks = s.part(h.Words)
		out = append(out, d)
	}
	return out
}

const partLen = 190

// part is what to show of a section for the words that found it.
func (s *Section) part(words map[string]bool) (string, [][2]int) {
	best, most := "", -1
	for i := range s.Blocks {
		for _, line := range strings.Split(s.Blocks[i].Text(), "\n") {
			seen := map[string]bool{}
			for _, w := range Words(line) {
				if words[w.Text] {
					seen[w.Text] = true
				}
			}
			if len(seen) > most && strings.TrimSpace(line) != "" {
				best, most = line, len(seen)
			}
		}
	}
	if best == "" {
		best = s.Page.Says
	}
	best = around(best, words)
	return best, Marks(best, words)
}

// Marks are where the words are in a text.
func Marks(text string, words map[string]bool) [][2]int {
	var out [][2]int
	for _, w := range Words(text) {
		if words[w.Text] {
			out = append(out, [2]int{w.Start, w.End})
		}
	}
	return out
}

// around cuts a long text to what is about the first of the words.
func around(text string, words map[string]bool) string {
	if utf8.RuneCountInString(text) <= partLen {
		return text
	}
	from := 0
	if m := Marks(text, words); len(m) > 0 && utf8.RuneCountInString(text[:m[0][0]]) > partLen/3 {
		from = m[0][0]
		for n := 0; from > 0 && n < partLen/3; n++ {
			_, size := utf8.DecodeLastRuneInString(text[:from])
			from -= size
		}
		if i := strings.IndexByte(text[from:], ' '); i >= 0 && i < 40 {
			from += i + 1
		}
	}
	cut := text[from:]
	if utf8.RuneCountInString(cut) > partLen {
		cut = string([]rune(cut)[:partLen])
		if i := strings.LastIndexByte(cut, ' '); i > partLen/2 {
			cut = cut[:i]
		}
		cut += "…"
	}
	if from > 0 {
		cut = "…" + cut
	}
	return cut
}
