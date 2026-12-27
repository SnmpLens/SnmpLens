package guide

import (
	_ "embed"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// What means the same, a line each: the words the pages use, then what is said of it in
// English, French, German, Spanish and Chinese. An empty first column is a line of words that say
// nothing of what is looked for.
//
//go:embed words.tsv
var wordsFile string

type lexicon struct {
	// same are the words of the pages that a word or several may stand for.
	same map[string][]string
	// long is how many words the longest of them has, and han the Chinese ones.
	long int
	han  []string
	stop map[string]bool
	// forms are the single words, for what is typed with a slip.
	forms []string
}

var spoken = sync.OnceValue(func() *lexicon {
	l := &lexicon{same: map[string][]string{}, stop: map[string]bool{}, long: 1}
	for _, line := range strings.Split(wordsFile, "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		cols := strings.Split(line, "\t")
		var to []string
		for _, w := range strings.Split(cols[0], ",") {
			if w = fold(strings.TrimSpace(w)); w != "" {
				to = append(to, w)
			}
		}
		for _, col := range cols[1:] {
			for _, w := range strings.Split(col, ",") {
				if w = fold(strings.TrimSpace(w)); w == "" {
					continue
				}
				if len(to) == 0 {
					l.stop[w] = true
					continue
				}
				if hasHan(w) {
					l.han = append(l.han, w)
				} else {
					w = joined(w)
					if n := strings.Count(w, " ") + 1; n > 1 {
						l.long = max(l.long, n)
					} else {
						l.forms = append(l.forms, w)
					}
				}
				for _, t := range to {
					if !slices.Contains(l.same[w], t) {
						l.same[w] = append(l.same[w], t)
					}
				}
			}
		}
		// The words of the pages stand for each other.
		for _, w := range to {
			for _, t := range to {
				if t != w && !slices.Contains(l.same[w], t) {
					l.same[w] = append(l.same[w], t)
				}
			}
		}
	}
	slices.SortFunc(l.han, func(a, b string) int { return len(b) - len(a) })
	return l
})

func hasHan(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

func joined(s string) string {
	var out []string
	for _, w := range Words(s) {
		out = append(out, w.Text)
	}
	return strings.Join(out, " ")
}

// asked is a word looked for, or several that mean one thing.
type asked struct {
	// typed is how it was written, and word how it is compared, "" for several.
	typed, word string
	same        []string
	// slip is the word it was read as, when it is one of the lexicon with a slip.
	slip string
}

// read is what a query looks for: its words, without those that say nothing unless there
// is no other, and what they may stand for.
func (l *lexicon) read(query string) []asked {
	var out, empty []asked
	rest := query
	for _, h := range l.han {
		if strings.Contains(rest, h) {
			out = append(out, asked{typed: h, same: l.same[h]})
			rest = strings.ReplaceAll(rest, h, " ")
		}
	}
	ws := Words(rest)
	for i := 0; i < len(ws); {
		if n, same := l.phrase(ws[i:]); n > 0 {
			out = append(out, asked{typed: rest[ws[i].Start:ws[i+n-1].End], same: same})
			i += n
			continue
		}
		w := ws[i]
		i++
		q := asked{typed: rest[w.Start:w.End], word: w.Text, same: l.same[w.Text]}
		if q.same == nil {
			q.same = l.same[stem(w.Text)]
		}
		if l.stop[w.Text] || utf8.RuneCountInString(w.Text) == 1 && !unicode.Is(unicode.Han, []rune(w.Text)[0]) {
			empty = append(empty, q)
			continue
		}
		if q.same == nil {
			q.same, q.slip = l.slip(w.Text)
		}
		if !slices.ContainsFunc(out, func(o asked) bool { return o.word == q.word && q.word != "" }) {
			out = append(out, q)
		}
	}
	if len(out) == 0 {
		return empty
	}
	return out
}

// phrase is how many of the first words mean one thing together.
func (l *lexicon) phrase(ws []Word) (int, []string) {
	for n := min(l.long, len(ws)); n > 1; n-- {
		var s []string
		for _, w := range ws[:n] {
			s = append(s, w.Text)
		}
		if same := l.same[strings.Join(s, " ")]; same != nil {
			return n, same
		}
	}
	return 0, nil
}

// slip is the word of the lexicon that another is with a letter wrong.
func (l *lexicon) slip(w string) ([]string, string) {
	n := utf8.RuneCountInString(w)
	if n < 5 || strings.ContainsFunc(w, unicode.IsDigit) {
		return nil, ""
	}
	best, at := 0, ""
	for _, f := range l.forms {
		if d := apart(w, f, slips(n)); d > 0 && (best == 0 || d < best) {
			best, at = d, f
		}
	}
	return l.same[at], at
}
