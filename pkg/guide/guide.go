// Package guide is SnmpLens's documentation as SnmpLens reads it: the pages of
// snmplens.com themselves, embedded, so that the site, the window and an agent are given
// one text (design/offline-docs.md). It draws nothing and asks nobody anything.
//
// A page is cut at its headings. What a browser ignores and SnmpLens reads is in
// attributes: data-for, the place a section explains; data-go and data-with, a place some
// words open; data-here, what is shown of this computer under a heading; data-find, words
// to be found by; data-ui, the name of something in the interface, by its key in the
// interface's language files; data-next, what a version not released yet has; data-old, what
// it takes the place of. A translated page has data-from (tongue.go).
package guide

import (
	"cmp"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Site is where the pages are read by a browser.
const Site = "https://snmplens.com/"

const hub = "documentation.html"

// Book is the documentation.
type Book struct {
	// Lang is the language it was asked in: what is not translated is in English.
	Lang   string
	Groups []Group
	Pages  []*Page
	files  map[string]*Page
}

// Group is a part of the contents.
type Group struct {
	Name  string
	Pages []*Page
}

// Page is a page of the site.
type Page struct {
	File  string
	Title string
	// Says is what the contents say of it.
	Says     string
	Group    string
	Sections []*Section
}

// Section is a page's text from a heading to the next one.
type Section struct {
	Page *Page
	// ID is its anchor, "" for what comes before the first heading; anchor is the one the
	// site has, which is that of what the section is in when its heading has none.
	ID     string
	anchor string
	Title  string
	// Lang is the language it is in.
	Lang string
	// Level is 1 for the page's own heading, 2 and 3 below.
	Level int
	For   string
	Here  string
	Find  string
	// Blocks are what it says, its heading left out.
	Blocks []Block
	// english is what it says there, when it is given in another language, and from what a
	// translation was made from.
	english *Section
	from    string
}

// Kind is what a block is.
type Kind int

const (
	Para Kind = iota
	Item
	Code
	Table
	Caption
)

// Block is a paragraph, an item of a list, some code or a table.
type Block struct {
	Kind Kind
	// Indent is how deep it is in lists, and Mark an item's: a bullet or its number.
	Indent int
	Mark   string
	Spans  []Span
	Code   string
	// Rows are a table's; the first is its header when Head says so.
	Rows [][]Cell
	Head bool
	// Box is the frame it is in with the blocks beside it that have the same, 0 for
	// none, and Warn that the frame warns.
	Box  int
	Warn bool
}

// Cell is a cell of a table.
type Cell []Span

// Span is some words of a block.
type Span struct {
	Text            string
	Bold, Code, Key bool
	// Link is where it leads, as the page writes it.
	Link string
	// Go is the place of SnmpLens it opens, and With what that is filled in with.
	Go, With string
	// UI are the keys of the name it is, in the interface's language files, and English what
	// the page has when Text is what the interface has in another language.
	UI, English string
}

// Address is where a browser reads the section: in English, which the site always has.
func (s *Section) Address() string {
	if s.anchor == "" {
		return Site + s.Page.File
	}
	return Site + s.Page.File + "#" + s.anchor
}

// Load reads the pages that the contents name, in a language. fsys holds them side by side,
// as docs/ does.
func Load(fsys fs.FS, in Tongue) (*Book, error) {
	root, err := parse(fsys, hub)
	if err != nil {
		return nil, err
	}
	said := map[string]string{}
	if in.Code != English.Code {
		if said, err = hubWords(fsys, in.Code); err != nil {
			return nil, err
		}
	}
	say := func(n *html.Node) string {
		words := plain(n)
		return cmp.Or(said[sum(words)], words)
	}
	b := &Book{Lang: in.Code, files: map[string]*Page{}}
	for _, sec := range all(root, func(n *html.Node) bool { return n.DataAtom == atom.Section && has(n, "doc-group") }) {
		g := Group{}
		if h := first(sec, atom.H2); h != nil {
			g.Name = say(h)
		}
		for _, li := range all(sec, func(n *html.Node) bool { return n.DataAtom == atom.Li && !left(n) }) {
			a := first(li, atom.A)
			if a == nil {
				continue
			}
			p := &Page{File: attr(a, "href"), Group: g.Name}
			if s := first(li, atom.Span); s != nil {
				p.Says = say(s)
			}
			if err := p.read(fsys, ""); err != nil {
				return nil, err
			}
			if p.Title == "" {
				return nil, fmt.Errorf("%s: no h1", p.File)
			}
			if in.Code != English.Code {
				if err := p.translate(fsys, in.Code); err != nil {
					return nil, err
				}
			}
			in.name(p)
			g.Pages, b.Pages = append(g.Pages, p), append(b.Pages, p)
			b.files[p.File] = p
		}
		if len(g.Pages) > 0 {
			b.Groups = append(b.Groups, g)
		}
	}
	if len(b.Pages) == 0 {
		return nil, fmt.Errorf("%s names no page", hub)
	}
	return b, nil
}

// Page is a page by its file.
func (b *Book) Page(file string) *Page { return b.files[file] }

// Sections are all of them, in the order of the contents.
func (b *Book) Sections() []*Section {
	var out []*Section
	for _, p := range b.Pages {
		out = append(out, p.Sections...)
	}
	return out
}

// Section is a page's section by its anchor, the page's first one for none.
func (p *Page) Section(id string) *Section {
	for _, s := range p.Sections {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// Follow is the section a link of a page leads to, or the address of what is not in the
// book. from is nil for a link of nobody's: an agent's, a result's.
func (b *Book) Follow(from *Page, link string) (*Section, string) {
	at := strings.TrimPrefix(link, Site)
	if b.Lang != "" { // of a translated page, to one that is not or that is
		at = strings.TrimPrefix(strings.TrimPrefix(at, "../"), b.Lang+"/")
	}
	if strings.Contains(at, "://") || strings.HasPrefix(at, "mailto:") {
		return nil, link
	}
	file, id, _ := strings.Cut(at, "#")
	p := from
	if file != "" {
		p = b.files[file]
	}
	if p == nil {
		return nil, Site + at
	}
	if s := p.Section(id); s != nil {
		return s, ""
	}
	return p.Sections[0], ""
}

// About is the section that explains a place.
func (b *Book) About(place string) *Section {
	for _, p := range b.Pages {
		for _, s := range p.Sections {
			if slices.Contains(strings.Fields(s.For), place) {
				return s
			}
		}
	}
	return nil
}

func parse(fsys fs.FS, name string) (*html.Node, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	n, err := html.Parse(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return n, nil
}

// read takes a page from a folder.
func (p *Page) read(fsys fs.FS, folder string) error {
	root, err := parse(fsys, path.Join(folder, p.File))
	if err != nil {
		return err
	}
	bodies := all(root, func(n *html.Node) bool { return has(n, "doc-body") })
	if len(bodies) != 1 {
		return fmt.Errorf("%s: %d elements of class doc-body, wanted one", p.File, len(bodies))
	}
	r := &reader{page: p}
	r.children(bodies[0], state{})
	return nil
}

// reader cuts a page into sections and blocks.
type reader struct {
	page  *Page
	boxes int
	// open is a <section> whose heading has not come yet: its attributes are its
	// heading's.
	open *html.Node
}

// state is what the blocks being read are in.
type state struct {
	indent, box int
	warn        bool
	// item is a list's item whose first words are still to come.
	item string
}

func (r *reader) section() *Section {
	if len(r.page.Sections) == 0 {
		r.page.Sections = append(r.page.Sections, &Section{Page: r.page, Lang: English.Code, Level: 1})
	}
	return r.page.Sections[len(r.page.Sections)-1]
}

func (r *reader) add(b Block, st *state) {
	b.Indent, b.Box, b.Warn = st.indent, st.box, st.warn
	if st.item != "" && (b.Kind == Para || b.Kind == Code) {
		if b.Kind == Code {
			// Code alone in an item: the mark is a line of its own.
			r.section().Blocks = append(r.section().Blocks, Block{Kind: Item, Indent: st.indent - 1, Mark: st.item, Box: st.box, Warn: st.warn})
		} else {
			b.Kind, b.Mark, b.Indent = Item, st.item, st.indent-1
		}
		st.item = ""
	}
	s := r.section()
	s.Blocks = append(s.Blocks, b)
}

// inline says that a node is some of the words of a line.
func inline(n *html.Node) bool {
	if n.Type == html.TextNode {
		return true
	}
	switch n.DataAtom {
	case atom.A, atom.Abbr, atom.B, atom.Br, atom.Code, atom.Em, atom.I, atom.Kbd, atom.Q, atom.Samp, atom.Small, atom.Span, atom.Strong, atom.Sub, atom.Sup, atom.Time, atom.Var:
		return true
	}
	return false
}

// left says that a node is not for SnmpLens: a picture, what a browser alone shows.
func left(n *html.Node) bool {
	if n.Type == html.CommentNode {
		return true
	}
	if n.Type != html.ElementNode {
		return false
	}
	if hasAttr(n, "data-old") {
		return true
	}
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Nav, atom.Hr, atom.Img, atom.Video, atom.Button:
		return true
	case atom.Figure:
		return !has(n, "schema")
	}
	return has(n, "eyebrow") || has(n, "visually-hidden") || has(n, "doc-group")
}

func (r *reader) children(n *html.Node, st state) state {
	var line []*html.Node
	end := func() {
		var spans []Span
		for _, x := range line {
			words(x, Span{}, &spans)
		}
		line = nil
		if spans = tidy(spans); len(spans) > 0 {
			r.add(Block{Kind: Para, Spans: spans}, &st)
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case left(c):
		case inline(c):
			line = append(line, c)
		default:
			end()
			st = r.element(c, st)
		}
	}
	end()
	return st
}

// element reads what is no line of its own, and gives back what is so after it: an item
// whose words came is one no more.
func (r *reader) element(n *html.Node, st state) state {
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4:
		r.heading(n)
		return state{}
	case atom.Section:
		if attr(n, "id") != "" || attr(n, "data-for") != "" {
			r.open = n
		}
		r.children(n, st)
	case atom.Ul, atom.Ol:
		n0 := 0
		for li := n.FirstChild; li != nil; li = li.NextSibling {
			if li.DataAtom != atom.Li || left(li) {
				continue
			}
			n0++
			mark := "•"
			if n.DataAtom == atom.Ol {
				mark = fmt.Sprintf("%d.", n0)
			}
			r.children(li, state{indent: st.indent + 1, box: st.box, warn: st.warn, item: mark})
		}
	case atom.Pre:
		r.add(Block{Kind: Code, Code: strings.Trim(raw(n), "\n")}, &st)
	case atom.Table:
		r.table(n, &st)
	case atom.Figure:
		// A diagram is given by its description.
		for _, d := range all(n, func(x *html.Node) bool { return x.Data == "desc" }) {
			r.add(Block{Kind: Para, Spans: []Span{{Text: plain(d)}}}, &st)
		}
		if c := first(n, atom.Figcaption); c != nil {
			var spans []Span
			words(c, Span{}, &spans)
			r.add(Block{Kind: Caption, Spans: tidy(spans)}, &st)
		}
	case atom.Div:
		if has(n, "note") {
			r.boxes++
			r.children(n, state{indent: st.indent, box: r.boxes, warn: has(n, "note-warn")})
			return st
		}
		return r.children(n, st)
	default:
		return r.children(n, st)
	}
	return st
}

func (r *reader) heading(n *html.Node) {
	title := plain(n)
	if n.DataAtom == atom.H1 {
		r.page.Title = title
		s := r.section()
		s.Title = title
		take(s, n)
		return
	}
	level := 2
	if n.DataAtom != atom.H2 {
		level = 3
	}
	s := &Section{Page: r.page, Title: title, Lang: English.Code, Level: level, ID: attr(n, "id")}
	r.section() // what comes before is there, empty or not
	r.page.Sections = append(r.page.Sections, s)
	if r.open != nil {
		if s.ID == "" {
			s.ID = attr(r.open, "id")
		}
		take(s, r.open)
		r.open = nil
	}
	take(s, n)
	s.anchor = s.ID
	if s.ID != "" {
		return
	}
	s.anchor = r.page.Sections[len(r.page.Sections)-2].anchor
	s.ID = strings.TrimPrefix(s.anchor+"."+slug(title), ".")
}

func take(s *Section, n *html.Node) {
	for _, a := range n.Attr {
		switch a.Key {
		case "data-for":
			s.For = a.Val
		case "data-here":
			s.Here = a.Val
		case "data-find":
			s.Find = strings.TrimSpace(s.Find + " " + a.Val)
		case "data-from":
			s.from = a.Val
		}
	}
}

func (r *reader) table(n *html.Node, st *state) {
	b := Block{Kind: Table}
	for i, tr := range all(n, func(x *html.Node) bool { return x.DataAtom == atom.Tr && !left(x) }) {
		var row []Cell
		heads := 0
		for c := tr.FirstChild; c != nil; c = c.NextSibling {
			if c.DataAtom != atom.Td && c.DataAtom != atom.Th {
				continue
			}
			if c.DataAtom == atom.Th {
				heads++
			}
			var spans []Span
			words(c, Span{}, &spans)
			row = append(row, tidy(spans))
		}
		if i == 0 && heads == len(row) {
			b.Head = true
		}
		b.Rows = append(b.Rows, row)
	}
	r.add(b, st)
}

// words are the spans of a node, each with what the elements around it make of it.
func words(n *html.Node, as Span, out *[]Span) {
	if left(n) {
		return
	}
	if n.Type == html.TextNode {
		as.Text = n.Data
		*out = append(*out, as)
		return
	}
	as.Bold = as.Bold || bold(n)
	switch n.DataAtom {
	case atom.Code, atom.Samp, atom.Var:
		as.Code = true
	case atom.Kbd:
		as.Key = true
	case atom.A:
		as.Link = attr(n, "href")
	case atom.Br, atom.Li, atom.P, atom.Div:
		*out = append(*out, Span{Text: " "})
	}
	if g := attr(n, "data-go"); g != "" {
		as.Go, as.With = g, attr(n, "data-with")
	}
	if k := attr(n, "data-ui"); k != "" {
		as.UI = k
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		words(c, as, out)
	}
}

// tidy folds white space as a browser does, across the spans, and puts together those
// that are alike.
func tidy(in []Span) []Span {
	var out []Span
	space := true // at the start of a line, none is kept
	for _, s := range in {
		var b strings.Builder
		for _, c := range s.Text {
			if c == ' ' || c == '\n' || c == '\t' || c == '\r' {
				if !space {
					b.WriteByte(' ')
				}
				space = true
				continue
			}
			space = false
			b.WriteRune(c)
		}
		if s.Text = b.String(); s.Text == "" {
			continue
		}
		if n := len(out); n > 0 {
			last := out[n-1]
			last.Text = s.Text
			if last == s {
				out[n-1].Text += s.Text
				continue
			}
		}
		out = append(out, s)
	}
	for n := len(out); n > 0; n = len(out) {
		if out[n-1].Text = strings.TrimRight(out[n-1].Text, " "); out[n-1].Text != "" {
			break
		}
		out = out[:n-1]
	}
	return out
}

func plain(n *html.Node) string {
	var spans []Span
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		words(c, Span{}, &spans)
	}
	return Text(tidy(spans))
}

// Text is what spans say.
func Text(spans []Span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

func raw(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(raw(c))
	}
	return b.String()
}

func all(n *html.Node, is func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if is(n) {
			out = append(out, n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}

func first(n *html.Node, a atom.Atom) *html.Node {
	if a == 0 {
		return nil
	}
	if f := all(n, func(x *html.Node) bool { return x.DataAtom == a }); len(f) > 0 {
		return f[0]
	}
	return nil
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func has(n *html.Node, class string) bool {
	for _, c := range strings.Fields(attr(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}

func slug(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}), "-")
}
