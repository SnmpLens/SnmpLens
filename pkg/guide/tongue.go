package guide

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Tongue is the language the documentation is given in.
//
// The pages are written in English, which is all there is of them so far. Two things come
// in another language: what SnmpLens calls its own buttons, tabs and settings, which a page
// marks with data-ui; and the pages themselves, for each part that is translated.
type Tongue struct {
	// Code is its two letters, and the folder its pages are in beside the English ones.
	Code string
	// Say is what the interface has for a key of its own in that language, "" for none.
	Say func(key string) string
}

// English is the documentation as it is written.
var English = Tongue{Code: "en"}

// A translation is a page of the same name in the folder of its language, made of the same
// parts: each has the id its section has in English, and in data-from the Sum of the words it
// was made from. A part that is not there, or whose English has changed since, is given in
// English: what is late is not shown, and a page can be translated a part at a time.
//
// Only words are taken from it. Which pages and sections there are, what each explains and
// what it is found by are the English page's.
func (p *Page) translate(fsys fs.FS, code string) error {
	from := &Page{File: p.File}
	switch err := from.read(fsys, code); {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	}
	for _, s := range p.Sections {
		t := from.Section(s.ID)
		if t == nil || t.from != s.Sum() {
			continue
		}
		s.english = &Section{Page: p, Title: s.Title, Blocks: s.Blocks}
		s.Title, s.Blocks, s.Lang = t.Title, t.Blocks, code
		if s.Level == 1 {
			p.Title = s.Title
		}
	}
	return nil
}

// Sum tells the words of a section from any others: a translation keeps that of the English
// it was made from. How they are marked is no part of it.
func (s *Section) Sum() string {
	words := []string{s.Title}
	for i := range s.Blocks {
		words = append(words, s.Blocks[i].Text())
	}
	return sum(strings.Join(words, "\n"))
}

func sum(words string) string {
	h := sha256.Sum256([]byte(words))
	return hex.EncodeToString(h[:4])
}

// hubWords are what the contents say in a language, by the Sum of the English.
func hubWords(fsys fs.FS, code string) (map[string]string, error) {
	out := map[string]string{}
	root, err := parse(fsys, code+"/"+hub)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, n := range all(root, func(n *html.Node) bool { return hasAttr(n, "data-from") }) {
		out[attr(n, "data-from")] = plain(n)
	}
	return out, nil
}

// name puts what the interface calls its things in the place of what a page in English does.
func (t Tongue) name(p *Page) {
	if t.Say == nil {
		return
	}
	for _, s := range p.Sections {
		for i := range s.Blocks {
			b := &s.Blocks[i]
			t.names(b.Spans)
			for _, r := range b.Rows {
				for _, c := range r {
					t.names(c)
				}
			}
		}
	}
}

func (t Tongue) names(spans []Span) {
	for i := range spans {
		s := &spans[i]
		if s.UI == "" {
			continue
		}
		if name := t.called(s.UI, s.Text); name != s.Text {
			s.English, s.Text = s.Text, name
		}
	}
}

// called is a name in the interface's words. keys are those of its parts, "Settings › SNMP"
// having two; what is around it in the page, a full stop or an arrow, stays.
func (t Tongue) called(keys, text string) string {
	parts, seps := Path(text)
	ks := strings.Fields(keys)
	if len(ks) != len(parts) {
		return text
	}
	var b strings.Builder
	for i, part := range parts {
		name := bare(t.Say(ks[i]))
		if name == "" {
			return text
		}
		before, after, _ := strings.Cut(part, bare(part))
		b.WriteString(before + name + after + seps[i])
	}
	return b.String()
}

// arrows are what a page writes between the parts of a path.
var arrows = []string{" › ", " → ", " > "}

// Path cuts the name of a place of the interface into its parts, with what comes after each.
func Path(text string) (parts, seps []string) {
	for {
		at, arrow := -1, ""
		for _, a := range arrows {
			if i := strings.Index(text, a); i >= 0 && (at < 0 || i < at) {
				at, arrow = i, a
			}
		}
		if at < 0 {
			return append(parts, text), append(seps, "")
		}
		parts, seps = append(parts, text[:at]), append(seps, arrow)
		text = text[at+len(arrow):]
	}
}

// bare is a name without what the interface puts after it: "Theme :" is a field's.
func bare(s string) string { return strings.Trim(s, " \u00a0\u202f.…:：") }

// SameName says that a page calls something as the interface does.
func SameName(page, interfaces string) bool {
	quotes := strings.NewReplacer("’", "'", "“", `"`, "”", `"`)
	return strings.EqualFold(quotes.Replace(bare(page)), quotes.Replace(bare(interfaces)))
}

// Translated says whether any of the documentation is in the language it was asked in.
func (b *Book) Translated() bool {
	return b.Lang != English.Code && slices.ContainsFunc(b.Sections(), func(s *Section) bool { return s.Lang == b.Lang })
}

// bold is what a page puts forward.
func bold(n *html.Node) bool {
	return n.DataAtom == atom.Strong || n.DataAtom == atom.B || hasAttr(n, "data-ui")
}

// State is how far the translation of a section is.
type State int

const (
	// Missing is not begun, Late made from an English that has changed since.
	Missing State = iota
	Late
	Translated
)

// Part is a section of the English pages, with the state of its translation.
type Part struct {
	*Section
	State State
}

// Parts are all there is to translate into a language, and where each is. What is translated
// and is part of no page is an error: its id was changed, and nobody would see it.
func Parts(fsys fs.FS, code string) ([]Part, error) {
	b, err := Load(fsys, English)
	if err != nil {
		return nil, err
	}
	var out []Part
	var astray []error
	for _, p := range b.Pages {
		from := &Page{File: p.File}
		if err := from.read(fsys, code); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, s := range p.Sections {
			is := Part{Section: s}
			if t := from.Section(s.ID); t != nil && (t.Title != "" || len(t.Blocks) > 0) {
				if is.State = Late; t.from == s.Sum() {
					is.State = Translated
				}
			}
			out = append(out, is)
		}
		for _, t := range from.Sections {
			if p.Section(t.ID) == nil {
				astray = append(astray, fmt.Errorf("%s/%s has a part #%s, and %s none", code, p.File, t.ID, p.File))
			}
		}
	}
	return out, errors.Join(astray...)
}
