package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/guide"
	"SnmpLens/pkg/logs"
)

// The documentation, the site's own pages, by the search SnmpLens's window has (pkg/guide):
// how something is done in SnmpLens is read there and not remembered.

const (
	// docsFound is how many sections a search gives, and docsText how much of the pages
	// one answer holds.
	docsFound = 8
	docsText  = 24_000
)

// library is the documentation read, and what searches it.
type library struct {
	*guide.Book
	*guide.Finder
}

// libraryOf reads the pages when an agent first asks for them, and again once the person's
// window speaks another language: what is in it is called there as they see it. locales are
// the interface's language files, of which a server has the English alone.
func libraryOf(pages, locales fs.FS) func(locale string) (*library, error) {
	var mu sync.Mutex
	var is *library
	var in string
	return func(locale string) (*library, error) {
		if pages == nil {
			return nil, errNoDocs
		}
		mu.Lock()
		defer mu.Unlock()
		if is != nil && in == locale {
			return is, nil
		}
		speaks := guide.English
		if tr, err := i18n.Load(locales, i18n.Choose(locale, i18n.System())); err == nil {
			speaks = guide.Tongue{Code: tr.Locale(), Say: tr.Name}
		}
		b, err := guide.Load(pages, speaks)
		if err != nil {
			logs.Warnf("agent: the documentation cannot be read: %v", err)
			return nil, errNoDocs
		}
		is, in = &library{b, b.Finder()}, locale
		return is, nil
	}
}

var errNoDocs = errors.New("this copy of SnmpLens has no documentation in it: it is at " + guide.Site + "documentation.html")

type docsSearchIn struct {
	Question string `json:"question" jsonschema:"what is looked for, in the person's words and language, or an error message as it is written"`
}

type docsHit struct {
	Section string `json:"section" jsonschema:"what docs_read takes to read it"`
	Title   string `json:"title"`
	Page    string `json:"page" jsonschema:"the title of the page it is in"`
	Says    string `json:"says" jsonschema:"the part of it nearest to the question, not all of it"`
	Address string `json:"address" jsonschema:"to cite it: a link to it opens SnmpLens's own copy"`
	Place   string `json:"place,omitempty" jsonschema:"where in SnmpLens it speaks of"`
}

type docsSearchOut struct {
	Found []docsHit `json:"found" jsonschema:"the likeliest first"`
}

type docsReadIn struct {
	Section string `json:"section,omitempty" jsonschema:"as docs_search gives it, or a page (snmp-alerting.html) for all of it; the list of the pages when left out"`
	After   string `json:"after,omitempty" jsonschema:"what next was, for the rest of a long page"`
}

type docsPage struct {
	Section string `json:"section" jsonschema:"what docs_read takes to read it"`
	Title   string `json:"title"`
	Says    string `json:"says,omitempty"`
}

type docsReadOut struct {
	Title   string     `json:"title,omitempty"`
	Address string     `json:"address,omitempty" jsonschema:"to cite it: a link to it opens SnmpLens's own copy"`
	Text    string     `json:"text,omitempty" jsonschema:"what it says, in Markdown"`
	Pages   []docsPage `json:"pages,omitempty" jsonschema:"all the pages, when no section was asked for"`
	More    bool       `json:"more"`
	Next    string     `json:"next,omitempty" jsonschema:"the value to pass as after for the rest"`
}

func addDocs(s *mcp.Server, rs source) {
	add(s, rs, tool[docsSearchIn, docsSearchOut]{
		name: "docs_search", title: "Search the documentation",
		description: "Finds what SnmpLens's documentation says of a question: how something is done in SnmpLens, what a setting or a button does, what an SNMP error means and what to check. The question can be in any of its five languages; the pages are in English, with what is in SnmpLens called as the person sees it, in the language of their window: keep those names as they are. Ask it rather than answer from memory about SnmpLens.",
		asked:       func(in docsSearchIn) (string, string) { return "", in.Question },
		run:         tools.docsSearch,
	})
	add(s, rs, tool[docsReadIn, docsReadOut]{
		name: "docs_read", title: "Read the documentation",
		description: "Reads a section of SnmpLens's documentation, or a whole page, or lists the pages. What docs_search gives of a section is a part of it: read it before explaining it.",
		asked:       func(in docsReadIn) (string, string) { return "", in.Section },
		run:         tools.docsRead,
	})
}

// nameOf is what an agent asks for a section by.
func nameOf(s *guide.Section) string {
	if s.ID == "" {
		return s.Page.File
	}
	return s.Page.File + "#" + s.ID
}

func (t tools) docsSearch(_ context.Context, in docsSearchIn) (docsSearchOut, error) {
	out := docsSearchOut{Found: []docsHit{}}
	if strings.TrimSpace(in.Question) == "" {
		return out, errors.New("question is empty")
	}
	lib, err := t.docs(t.r.Locale())
	if err != nil {
		return out, err
	}
	for _, f := range lib.Search(cut(in.Question, 2000), docsFound) {
		out.Found = append(out.Found, docsHit{Section: nameOf(f.Section), Title: f.Title, Page: f.Page.Title, Says: f.Says,
			Address: f.Address(), Place: strings.Join(strings.Fields(f.For), ", ")})
	}
	return out, nil
}

func (t tools) docsRead(_ context.Context, in docsReadIn) (docsReadOut, error) {
	var out docsReadOut
	lib, err := t.docs(t.r.Locale())
	if err != nil {
		return out, err
	}
	if in.Section == "" {
		for _, p := range lib.Pages {
			out.Pages = append(out.Pages, docsPage{Section: p.File, Title: p.Title, Says: p.Says})
		}
		return out, nil
	}
	file, id, _ := strings.Cut(strings.TrimPrefix(in.Section, guide.Site), "#")
	p := lib.Page(file)
	if p == nil {
		return out, fmt.Errorf("the documentation has no page %q: docs_search finds one, and docs_read with no section lists them", cut(oneLine(file), 80))
	}
	list := p.Sections
	if id != "" {
		s := p.Section(id)
		if s == nil {
			return out, fmt.Errorf("%s has no section %q: docs_read of the page alone gives it whole", p.File, cut(oneLine(id), 80))
		}
		list = under(list, s)
	}
	out.Title, out.Address = list[0].Title, list[0].Address()
	if in.After != "" {
		i := 0
		for i < len(list) && nameOf(list[i]) != in.After {
			i++
		}
		if i == len(list) {
			return out, fmt.Errorf("after is not what next was")
		}
		list = list[i:]
	}
	var text strings.Builder
	for i, s := range list {
		said := lib.Markdown(s)
		if i > 0 && text.Len()+len(said) > docsText {
			out.More, out.Next = true, nameOf(s)
			break
		}
		fmt.Fprintf(&text, "%s %s\n\n%s\n\n", strings.Repeat("#", s.Level), s.Title, said)
	}
	out.Text = strings.TrimSpace(text.String())
	return out, nil
}

// under is a section with those below it.
func under(list []*guide.Section, s *guide.Section) []*guide.Section {
	from := 0
	for list[from] != s {
		from++
	}
	to := from + 1
	for to < len(list) && list[to].Level > s.Level {
		to++
	}
	return list[from:to]
}
