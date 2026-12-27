package guide

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Index finds things by the words said of them, as one asks somebody: not the right word
// but one that means the same, a letter wrong, a message pasted whole. It holds the
// documentation's sections, and the places of a window beside them.
type Index struct {
	lex  *lexicon
	docs []doc
	// where are the docs a word is in, with how much it weighs there.
	where map[string][]weight
	words []string
	mean  float64
	// ids number the words, for telling several in a row.
	ids map[string]int32
}

type doc struct {
	seq  []int32
	size float64
	// head are the words of its name.
	head map[string]bool
}

type weight struct {
	doc int
	w   float64
}

// Field is a text said of something, and how much a word of it counts.
type Field struct {
	Text   string
	Weight float64
	// Name says that it is what the thing is called.
	Name bool
}

// Hit is something found.
type Hit struct {
	Doc   int
	Score float64
	// Share is how much of what was asked it answers, from 0 to 1.
	Share float64
	// Words are those of its text that made it be found, the common ones left out.
	Words map[string]bool
	// Read is what a word was taken for, when it was not found as typed.
	Read []Reading
}

// Reading is a word typed and the one it was read as.
type Reading struct {
	Typed, As string
	// Same says that the two mean the same, and otherwise that the first was taken for a
	// slip.
	Same bool
}

// NewIndex is an index with nothing in it.
func NewIndex() *Index {
	return &Index{lex: spoken(), where: map[string][]weight{}, ids: map[string]int32{"": 0}}
}

// Add puts in the thing numbered as many as there were before it.
func (x *Index) Add(fields ...Field) {
	n := len(x.docs)
	in := map[string]float64{}
	d := doc{head: map[string]bool{}}
	for _, f := range fields {
		for _, w := range Words(f.Text) {
			d.seq = append(d.seq, x.id(w.Text))
			if f.Name {
				d.head[w.Text] = true
			}
			in[w.Text] += f.Weight
			d.size += f.Weight
			for _, part := range w.parts {
				in[part] += f.Weight * 0.6
			}
		}
		d.seq = append(d.seq, 0) // no phrase goes from one field to the next
	}
	x.docs = append(x.docs, d)
	for w, much := range in {
		x.where[w] = append(x.where[w], weight{n, much})
	}
	x.words, x.mean = nil, 0
}

func (x *Index) ready() {
	if x.words != nil {
		return
	}
	for w := range x.where {
		x.words = append(x.words, w)
	}
	slices.Sort(x.words)
	for _, d := range x.docs {
		x.mean += d.size
	}
	x.mean /= float64(max(len(x.docs), 1))
}

func (x *Index) id(w string) int32 {
	n, ok := x.ids[w]
	if !ok {
		n = int32(len(x.ids))
		x.ids[w] = n
	}
	return n
}

// rare is how much is said by something that so many of the docs have.
func (x *Index) rare(n int) float64 {
	all, in := float64(len(x.docs)), float64(n)
	return math.Log(1 + (all-in+0.5)/(in+0.5))
}

// as is a word of the index that a typed one may be, and how surely.
type as struct {
	word string
	sure float64
	read Reading
}

// Search is what the words of a query find, the likeliest first.
func (x *Index) Search(query string) []Hit {
	x.ready()
	asked := x.lex.read(query)
	if len(asked) == 0 || len(x.docs) == 0 {
		return nil
	}
	hits := map[int]*Hit{}
	total, most := 0.0, 0.0
	type telling struct {
		word string
		rare float64
	}
	told := map[int][]telling{}
	have, named := map[int]float64{}, map[int]float64{}
	for _, q := range asked {
		// All that a word may stand for is one thing looked for: how rare that is goes by
		// what has any of it, or the rarest of its words would win over the right one.
		type got struct {
			much, sure float64
			head       bool
			read       Reading
			words      []string
		}
		by := map[int]*got{}
		for _, f := range x.expand(q) {
			for _, at := range x.where[f.word] {
				g := by[at.doc]
				if g == nil {
					g = &got{}
					by[at.doc] = g
				}
				g.much += f.sure * at.w
				g.head = g.head || x.docs[at.doc].head[f.word]
				if f.sure > g.sure {
					g.sure, g.read = f.sure, f.read
				}
				g.words = append(g.words, f.word)
				if hits[at.doc] == nil {
					hits[at.doc] = &Hit{Doc: at.doc, Words: map[string]bool{}}
				}
			}
		}
		rare := x.rare(len(by))
		if len(by) == 0 {
			// Said nowhere: it says little against what has the others, since it may be a
			// name of somebody's own.
			rare = 1
		}
		total, most = total+rare, max(most, rare)
		for d, g := range by {
			for _, w := range g.words {
				told[d] = append(told[d], telling{w, rare})
			}
			hits[d].Score += rare * g.much / (g.much + 1.2*(0.4+0.6*x.docs[d].size/x.mean))
			have[d] += rare * g.sure
			if g.head {
				named[d] += rare * g.sure
			}
			if g.read.Typed != "" && !slices.Contains(hits[d].Read, g.read) {
				hits[d].Read = append(hits[d].Read, g.read)
			}
		}
	}
	runs := x.inARow(query)
	var out []Hit
	for d, h := range hits {
		for _, t := range told[d] {
			if t.rare >= most*0.45 { // what half the pages say tells nothing apart
				h.Words[t.word] = true
			}
		}
		h.Share = have[d] / total
		h.Score *= math.Pow(h.Share, 1.5) * (1 + named[d]/total) * (1 + 3*runs[d])
		out = append(out, *h)
	}
	slices.SortFunc(out, func(a, b Hit) int {
		if c := cmp.Compare(b.Score, a.Score); c != 0 {
			return c
		}
		return cmp.Compare(a.Doc, b.Doc)
	})
	// What is far below the first is noise.
	for i, h := range out {
		if h.Score < out[0].Score*0.12 {
			return out[:i]
		}
	}
	return out
}

// expand is what a word asked for may be, among those there are.
func (x *Index) expand(q asked) []as {
	best := map[string]as{}
	take := func(w string, sure float64, r Reading) {
		if _, there := x.where[w]; there && sure > best[w].sure {
			best[w] = as{w, sure, r}
		}
	}
	near := func(w string, sure float64, r Reading) {
		take(w, sure, r)
		root := stem(w)
		n := utf8.RuneCountInString(w)
		from, _ := slices.BinarySearch(x.words, string([]rune(w)[:min(n, 2)]))
		for _, v := range x.words[from:] {
			if !strings.HasPrefix(v, string([]rune(w)[:min(n, 2)])) {
				break
			}
			switch {
			case stem(v) == root:
				take(v, sure*0.92, r)
			case n >= 3 && strings.HasPrefix(v, w):
				take(v, sure*(0.4+0.45*float64(n)/float64(utf8.RuneCountInString(v))), r)
			}
		}
	}
	if q.word != "" {
		near(q.word, 1, Reading{})
	}
	own := len(best) > 0
	for _, s := range q.same {
		r := Reading{Typed: q.typed, As: s, Same: true}
		if q.slip != "" {
			r.Same = false
			r.As = q.slip
		}
		sure := 0.8
		if own {
			sure = 0.6
		}
		near(s, sure, r)
	}
	// A slip is thought of when nothing else was found.
	if len(best) == 0 && q.word != "" {
		n := utf8.RuneCountInString(q.word)
		if n < 4 || strings.ContainsFunc(q.word, unicode.IsDigit) {
			return nil
		}
		for _, v := range x.words {
			if d := apart(q.word, v, slips(n)); d > 0 {
				take(v, 0.75-0.2*float64(d), Reading{Typed: q.typed, As: v})
			}
		}
	}
	out := make([]as, 0, len(best))
	for _, a := range best {
		out = append(out, a)
	}
	return out
}

// slips is how many letters may be wrong in a word of n.
func slips(n int) int {
	if n >= 8 {
		return 2
	}
	return 1
}

// inARow is how much of the query each doc has word after word, from 0 to 1: what tells a
// message pasted whole from a few words.
func (x *Index) inARow(query string) map[int]float64 {
	var q []int32
	for _, w := range Words(query) {
		n, ok := x.ids[w.Text]
		if !ok {
			n = -1
		}
		q = append(q, n)
	}
	out := map[int]float64{}
	n := min(len(q), 3)
	if n < 2 {
		return out
	}
	type run [3]int32
	wanted := map[run]bool{}
	for i := 0; i+n <= len(q); i++ {
		var r run
		copy(r[:], q[i:i+n])
		wanted[r] = true
	}
	for d := range x.docs {
		seq := x.docs[d].seq
		seen := map[run]bool{}
		for i := 0; i+n <= len(seq); i++ {
			var r run
			copy(r[:], seq[i:i+n])
			if wanted[r] {
				seen[r] = true
			}
		}
		if len(seen) > 0 {
			out[d] = float64(len(seen)) / float64(len(wanted))
		}
	}
	return out
}

// Word is a word of a text as it is compared: in small letters, with no accent.
type Word struct {
	Text string
	// Start and End are where it is in the text, in bytes.
	Start, End int
	// parts are the words of a name written as one, usmStatsWrongDigests.
	parts []string
}

// Words cuts a text. An OID is a word, and so is a name written as one, which gives its
// parts too; Chinese, that puts no space between words, is cut two characters at a time.
func Words(s string) []Word {
	var out []Word
	rs := []rune(s)
	at := make([]int, len(rs)+1)
	for i, r := range rs {
		at[i+1] = at[i] + utf8.RuneLen(r)
		if r == utf8.RuneError {
			at[i+1] = at[i] + 1
		}
	}
	is := func(i int) bool { return i < len(rs) && (unicode.IsLetter(rs[i]) || unicode.IsDigit(rs[i])) }
	for i := 0; i < len(rs); {
		if !is(i) {
			i++
			continue
		}
		j := i
		if unicode.Is(unicode.Han, rs[i]) {
			for j < len(rs) && unicode.Is(unicode.Han, rs[j]) {
				j++
			}
			for k := i; k < j; k++ {
				end := min(k+2, j)
				if k > i && end-k < 2 {
					break
				}
				out = append(out, Word{Text: string(rs[k:end]), Start: at[k], End: at[end]})
			}
			i = j
			continue
		}
		digits := true
		for j < len(rs) {
			if is(j) && !unicode.Is(unicode.Han, rs[j]) {
				digits = digits && unicode.IsDigit(rs[j])
				j++
				continue
			}
			// The points of an OID, an address or a version are in it.
			if digits && rs[j] == '.' && j+1 < len(rs) && unicode.IsDigit(rs[j+1]) {
				j++
				continue
			}
			break
		}
		w := Word{Text: fold(string(rs[i:j])), Start: at[i], End: at[j]}
		if p := split(rs[i:j]); len(p) > 1 {
			w.parts = p
		}
		out = append(out, w)
		i = j
	}
	return out
}

// split is the words of a name written as one.
func split(rs []rune) []string {
	var out []string
	from := 0
	for i := 1; i < len(rs); i++ {
		if unicode.IsUpper(rs[i]) && (unicode.IsLower(rs[i-1]) || i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(rs[i-1])) {
			out = append(out, fold(string(rs[from:i])))
			from = i
		}
	}
	if from == 0 {
		return nil
	}
	return append(out, fold(string(rs[from:])))
}

// fold is a text in small letters, with no accent.
func fold(s string) string {
	plain := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			plain = false
			break
		}
	}
	if plain {
		return strings.ToLower(s)
	}
	var b strings.Builder
	for _, r := range norm.NFKD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r == 'ß':
			b.WriteString("ss")
		case r == 'œ':
			b.WriteString("oe")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// stem is an English word without what is put at its end, as far as telling the forms of
// one takes: traps and trap, polling and poll, received and receive.
func stem(w string) string {
	if len(w) < 4 {
		return w
	}
	cut := func(end, by string) bool {
		if r, ok := strings.CutSuffix(w, end); ok && len(r) >= 3 {
			w = r + by
			return true
		}
		return false
	}
	if !cut("ies", "y") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is") {
		cut("s", "")
	}
	if cut("ing", "") || cut("ed", "") {
		if n := len(w); n > 3 && w[n-1] == w[n-2] && w[n-1] != 'l' && w[n-1] != 's' {
			w = w[:n-1]
		}
	}
	cut("e", "")
	return w
}

// apart is how many slips are between two words, a letter wrong, missing, added or
// exchanged with the next one: 0 when they are the same or are further than most.
func apart(a, b string, most int) int {
	x, y := []rune(a), []rune(b)
	if d := len(x) - len(y); d > most || -d > most || len(x) == 0 || len(y) == 0 {
		return 0
	}
	// The first letter is seldom the one that is wrong.
	if x[0] != y[0] && !(len(x) > 1 && len(y) > 1 && x[0] == y[1] && x[1] == y[0]) {
		return 0
	}
	prev2, prev := make([]int, len(y)+1), make([]int, len(y)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(x); i++ {
		cur := make([]int, len(y)+1)
		cur[0] = i
		low := i
		for j := 1; j <= len(y); j++ {
			c := 1
			if x[i-1] == y[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
			if i > 1 && j > 1 && x[i-1] == y[j-2] && x[i-2] == y[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
			low = min(low, cur[j])
		}
		if low > most {
			return 0
		}
		prev2, prev = prev, cur
	}
	if d := prev[len(y)]; d <= most {
		return d
	}
	return 0
}
