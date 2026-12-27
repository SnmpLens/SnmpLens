package guide

import (
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func docsDir() fs.FS { return os.DirFS("../../docs") }

func book(t *testing.T) *Book {
	t.Helper()
	b, err := Load(docsDir(), English)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The site's own pages: every one the hub names is read, says what it is about and has
// something in each of its sections.
func TestThePagesOfTheSiteAreRead(t *testing.T) {
	b := book(t)
	if len(b.Pages) < 25 || len(b.Groups) < 8 {
		t.Fatalf("%d pages in %d groups", len(b.Pages), len(b.Groups))
	}
	seen, html := map[string]bool{}, map[string]string{}
	for _, p := range b.Pages {
		text, err := fs.ReadFile(docsDir(), p.File)
		if err != nil {
			t.Fatal(err)
		}
		html[p.File] = string(text)
	}
	for _, p := range b.Pages {
		if p.Title == "" || p.Says == "" || len(p.Sections) == 0 {
			t.Errorf("%s: %q says %q, %d sections", p.File, p.Title, p.Says, len(p.Sections))
		}
		for _, s := range p.Sections {
			if s.Title == "" {
				t.Errorf("%s#%s has no title", p.File, s.ID)
			}
			if at := p.File + "#" + s.ID; seen[at] {
				t.Errorf("%s twice", at)
			} else {
				seen[at] = true
			}
			if _, id, _ := strings.Cut(s.Address(), "#"); id != "" && !strings.Contains(html[p.File], `id="`+id+`"`) {
				t.Errorf("the site has no %s", s.Address())
			}
			for _, bl := range s.Blocks {
				if strings.Contains(bl.Text(), "<") && strings.Contains(bl.Text(), "</") {
					t.Errorf("%s: a tag is left in %q", s.Address(), bl.Text())
				}
			}
		}
	}
}

// A link of a page to another, or to a part of one, leads to it.
func TestEveryLinkBetweenThePagesLeadsSomewhere(t *testing.T) {
	b := book(t)
	for _, s := range b.Sections() {
		for _, bl := range s.Blocks {
			all := bl.Spans
			for _, r := range bl.Rows {
				for _, c := range r {
					all = append(all[:len(all):len(all)], c...)
				}
			}
			for _, sp := range all {
				if sp.Link == "" {
					continue
				}
				to, outside := b.Follow(s.Page, sp.Link)
				if to == nil && outside == "" {
					t.Errorf("%s: %q leads nowhere (%s)", s.Address(), sp.Text, sp.Link)
				}
				if file, id, _ := strings.Cut(sp.Link, "#"); id != "" && to != nil && to.ID != id && b.Page(file) != nil {
					t.Errorf("%s: no part of %s is called %s", s.Address(), file, id)
				}
			}
		}
	}
}

const testHub = `<main><section class="doc-group"><h2>One</h2><ul>
<li><a href="a.html">A</a><span>what A is</span></li></ul></section></main>`

func small(t *testing.T, body string) *Page {
	t.Helper()
	b, err := Load(fstest.MapFS{
		"documentation.html": {Data: []byte(testHub)},
		"a.html":             {Data: []byte(`<main><div class="doc-body"><h1>A</h1><p class="lede">First.</p>` + body + `</div></main>`)},
	}, English)
	if err != nil {
		t.Fatal(err)
	}
	return b.Pages[0]
}

func said(s *Section) string {
	var out []string
	for i := range s.Blocks {
		out = append(out, s.Blocks[i].Text())
	}
	return strings.Join(out, "\n")
}

// What the next version brings is SnmpLens's, and what it replaces the site's.
func TestTheNextVersionIsReadAndTheOldIsNot(t *testing.T) {
	p := small(t, `<section id="x"><h2>X</h2><p data-old>before</p><p data-next hidden>after</p><p>both <span data-old>old</span></p></section>`)
	if got := said(p.Section("x")); got != "after\nboth" {
		t.Errorf("%q", got)
	}
}

func TestWhatAPageIsMadeOf(t *testing.T) {
	p := small(t, `<section id="x" data-for="traps network/ping" data-here="traps"><h2>X</h2>
		<p>Press <kbd>F1</kbd>, <strong>then</strong> <a href="#y">see</a> <span data-go="walk" data-with="ifTable">a walk</span>.</p>
		<ul><li>one<ul><li>in it</li></ul></li><li>two</li></ul>
		<div class="note note-warn"><p>careful</p></div>
		<pre><code>snmpwalk
  -v2c</code></pre>
		<table><thead><tr><th>K</th></tr></thead><tbody><tr><td><code>v</code></td></tr></tbody></table>
		</section><section id="y"><h2>Y</h2><p>there</p></section>`)
	x := p.Section("x")
	if x.Here != "traps" {
		t.Errorf("here %q", x.Here)
	}
	var kinds []Kind
	for _, b := range x.Blocks {
		kinds = append(kinds, b.Kind)
	}
	if len(kinds) != 7 || kinds[1] != Item || kinds[4] != Para || kinds[5] != Code || kinds[6] != Table {
		t.Fatalf("%v", kinds)
	}
	if x.Blocks[2].Indent <= x.Blocks[1].Indent {
		t.Error("the inner list is not further in")
	}
	if !x.Blocks[4].Warn || x.Blocks[4].Box == 0 {
		t.Error("the warning is not framed")
	}
	if x.Blocks[5].Code != "snmpwalk\n  -v2c" {
		t.Errorf("%q", x.Blocks[5].Code)
	}
	if !x.Blocks[6].Head || len(x.Blocks[6].Rows) != 2 {
		t.Errorf("%+v", x.Blocks[6])
	}
	var link, place *Span
	for i, s := range x.Blocks[0].Spans {
		if s.Link != "" {
			link = &x.Blocks[0].Spans[i]
		}
		if s.Go != "" {
			place = &x.Blocks[0].Spans[i]
		}
	}
	if link == nil || place == nil || place.Go != "walk" || place.With != "ifTable" {
		t.Fatalf("%+v", x.Blocks[0].Spans)
	}
	b := &Book{files: map[string]*Page{"a.html": p}, Pages: []*Page{p}}
	if to, _ := b.Follow(p, link.Link); to != p.Section("y") {
		t.Errorf("the link leads to %v", to)
	}
	if b.About("network/ping") != x || b.About("network/ping2") != nil {
		t.Error("a section is about each place it names, and no other")
	}
}

// What an agent reads has the emphasis, the tables and the addresses of the page.
func TestASectionAsMarkdown(t *testing.T) {
	b := book(t)
	p := small(t, `<section id="x"><h2>X</h2><p>Read <strong>this</strong> with <code>snmpget</code>, or <a href="snmp-alerting.html#pace">wait</a>.</p>
<ul><li>one <a href="https://example.com/x">far</a></li><li>two<ol><li>deep</li></ol></li></ul>
<pre>a  b
c</pre><table><tr><th>A</th><th>B</th></tr><tr><td>1|2</td><td><span data-go="traps">Traps</span></td></tr></table></section>`)
	want := "Read **this** with `snmpget`, or [wait](https://snmplens.com/snmp-alerting.html#pace).\n\n" +
		"- one [far](https://example.com/x)\n- two\n  1. deep\n\n```\na  b\nc\n```\n\n| A | B |\n| --- | --- |\n| 1\\|2 | Traps |"
	if got := b.Markdown(p.Section("x")); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	for _, s := range b.Sections() {
		if md := b.Markdown(s); strings.Contains(md, "](.") || strings.Contains(md, "]()") {
			t.Errorf("%s: %s", s.Address(), md)
		}
	}
}
