package guide

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// interfaceIn is what the interface has for each key in a language.
func interfaceIn(t *testing.T, code string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("../../frontend/src/i18n/" + code + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	var walk func(string, any)
	walk = func(at string, v any) {
		switch v := v.(type) {
		case string:
			out[strings.TrimPrefix(at, ".")] = v
		case map[string]any:
			for k, c := range v {
				walk(at+"."+k, c)
			}
		}
	}
	walk("", tree)
	return out
}

// eachText goes through all there is to read in a book, a line of spans at a time.
func eachText(b *Book, do func(*Section, []Span)) {
	for _, s := range b.Sections() {
		for _, bl := range s.Blocks {
			do(s, bl.Spans)
			for _, r := range bl.Rows {
				for _, c := range r {
					do(s, c)
				}
			}
		}
	}
}

// What a page says is a button, a tab or a setting is one, called so by the interface: one
// that is renamed there is renamed here, or this fails.
func TestWhatAPageNamesIsInTheInterface(t *testing.T) {
	english := interfaceIn(t, "en")
	marked := 0
	eachText(book(t), func(s *Section, spans []Span) {
		for _, sp := range spans {
			if sp.UI == "" {
				continue
			}
			marked++
			parts, _ := Path(sp.Text)
			keys := strings.Fields(sp.UI)
			if len(parts) != len(keys) {
				t.Errorf("%s: %q has %d parts and data-ui %d keys", s.Address(), sp.Text, len(parts), len(keys))
				continue
			}
			for i, k := range keys {
				switch is, there := english[k]; {
				case !there:
					t.Errorf("%s: data-ui=%q is no key of en.json", s.Address(), k)
				case strings.Contains(is, "{"):
					t.Errorf("%s: %q has values in it, %q", s.Address(), k, is)
				case !SameName(parts[i], is):
					t.Errorf("%s: the page says %q, and the interface %q (%s)", s.Address(), parts[i], is, k)
				}
			}
		}
	})
	if marked < 200 {
		t.Errorf("%d names are marked", marked)
	}
}

// A tab or a section of the settings is looked for by somebody whose window may be in
// another language.
func TestATabThatIsNamedIsMarked(t *testing.T) {
	name := regexp.MustCompile(`(^|[^›m] )(Settings|Network|Accounts) [›→>] \p{Lu}|\b(Operations|Traps|History|Monitor|Dashboard|Network|Events|MIB) tabs?\b`)
	eachText(book(t), func(s *Section, spans []Span) {
		var plain strings.Builder
		for _, sp := range spans {
			if sp.UI == "" {
				plain.WriteString(sp.Text)
			} else {
				plain.WriteString("#")
			}
		}
		if is := name.FindString(plain.String()); is != "" {
			t.Errorf("%s: %q has no data-ui", s.Address(), is)
		}
	})
	// The name of a section is what it is found by, and is translated with it.
	heading := regexp.MustCompile(`(?s)<h[1-4]\b[^>]*>(.*?)</h[1-4]>`)
	files, err := fs.Glob(docsDir(), "*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		text, err := fs.ReadFile(docsDir(), f)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range heading.FindAllSubmatch(text, -1) {
			if strings.Contains(string(h[1]), "data-ui") {
				t.Errorf("%s: data-ui in the heading %s", f, h[1])
			}
		}
	}
}

func french() Tongue {
	return Tongue{Code: "fr", Say: func(key string) string {
		return map[string]string{"settings": "Paramètres", "snmp": "SNMP", "theme": "Thème\u00a0:", "save": "Enregistrer…"}[key]
	}}
}

// spoken is a book of one page, and what else there is beside it.
func inFrench(t *testing.T, body string, more fstest.MapFS) *Book {
	t.Helper()
	files := fstest.MapFS{
		"documentation.html": {Data: []byte(testHub)},
		"a.html":             {Data: []byte(`<main><div class="doc-body"><h1>A</h1>` + body + `</div></main>`)},
	}
	for name, f := range more {
		files[name] = f
	}
	b, err := Load(files, french())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A page in English calls what is in SnmpLens as the person sees it, and is found by both.
func TestNamesAreTheWindows(t *testing.T) {
	b := inFrench(t, `<section id="x"><h2>X</h2><p>In <em data-ui="settings snmp">Settings &rsaquo; SNMP</em>, pick a
		<strong data-ui="theme">Theme</strong>. <strong data-ui="save">Save.</strong> <em data-ui="nothing">Else</em></p>
		<table><tr><td><span data-ui="settings">Settings</span></td></tr></table></section>`, nil)
	x := b.Pages[0].Section("x")
	if got := said(x); got != "In Paramètres › SNMP, pick a Thème. Enregistrer. Else\nParamètres" {
		t.Errorf("%q", got)
	}
	if md := b.Markdown(x); !strings.HasPrefix(md, "In **Paramètres › SNMP**, pick a **Thème**.") {
		t.Errorf("%q", md)
	}
	f := b.Finder()
	for _, q := range []string{"Thème", "theme", "enregistrer", "save"} {
		if h := f.Search(q, 3); len(h) != 1 || h[0].ID != "x" {
			t.Errorf("%q finds %d", q, len(h))
		}
	}
	if b.Translated() {
		t.Error("names alone are no translation")
	}
}

// A part that is translated is given so until its English says something else, and what is
// not is given in English, on one page.
func TestATranslationIsGivenUntilItsEnglishChanges(t *testing.T) {
	const page = `<section id="x" data-for="traps" data-find="nowhere"><h2>Listening</h2><p>It listens. <em data-ui="save">Save</em></p></section>
		<section id="y"><h2>Sending</h2><p>It sends.</p></section><section id="z"><h2>Closing</h2><p>It closes.</p></section>`
	english := inFrench(t, page, nil).Pages[0]
	sums := map[string]string{}
	en, err := Load(fstest.MapFS{"documentation.html": {Data: []byte(testHub)},
		"a.html": {Data: []byte(`<main><div class="doc-body"><h1>A</h1>` + page + `</div></main>`)}}, English)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range en.Pages[0].Sections {
		sums[s.ID] = s.Sum()
	}
	if english.Section("x").Lang != "en" {
		t.Error("translated by nobody")
	}
	b := inFrench(t, page, fstest.MapFS{
		"fr/documentation.html": {Data: []byte(`<h2 data-from="` + sum("One") + `">Un</h2><span data-from="` + sum("what A is") + `">ce qu’est A</span>`)},
		"fr/a.html": {Data: []byte(`<main><div class="doc-body"><h1 data-from="` + sums[""] + `">Le A</h1>
			<section id="x" data-from="` + sums["x"] + `"><h2>Écouter</h2><p>Il <a href="../a.html#y">écoute</a>. <em data-ui="save">Enregistrer</em></p></section>
			<section id="y" data-from="00000000"><h2>Envoyer</h2><p>Il envoyait.</p></section></div></main>`)},
	})
	p := b.Pages[0]
	if p.Title != "Le A" || p.Says != "ce qu’est A" || b.Groups[0].Name != "Un" {
		t.Errorf("%q says %q in %q", p.Title, p.Says, b.Groups[0].Name)
	}
	x := p.Section("x")
	if x.Lang != "fr" || x.Title != "Écouter" || said(x) != "Il écoute. Enregistrer" || x.For != "traps" || x.Find != "nowhere" {
		t.Errorf("%+v: %q", x, said(x))
	}
	if to, _ := b.Follow(p, "../a.html#y"); to != p.Section("y") {
		t.Errorf("the link leads to %v", to)
	}
	for id, title := range map[string]string{"y": "Sending", "z": "Closing"} {
		if s := p.Section(id); s.Lang != "en" || s.Title != title {
			t.Errorf("%s is %q in %s", id, s.Title, s.Lang)
		}
	}
	if !b.Translated() {
		t.Error("nothing is said to be translated")
	}
	if h := b.Finder().Search("listens", 3); len(h) != 1 || h[0].ID != "x" {
		t.Errorf("the English of it finds %d", len(h))
	}
	if h := b.Finder().Search("écouter", 3); len(h) == 0 || h[0].ID != "x" {
		t.Error("its own words find nothing")
	}
	got := map[string]State{}
	parts, err := Parts(fstest.MapFS{"a.html": {Data: []byte(`<div class="doc-body"><h1>A</h1>` + page + `</div>`)},
		"documentation.html": {Data: []byte(testHub)},
		"fr/a.html":          {Data: []byte(`<div class="doc-body"><section id="x" data-from="` + sums["x"] + `"><h2>E</h2></section><section id="y"><h2>E</h2></section></div>`)}}, "fr")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range parts {
		got[p.ID] = p.State
	}
	if got["x"] != Translated || got["y"] != Late || got["z"] != Missing || got[""] != Missing {
		t.Errorf("%v", got)
	}
	if _, err := Parts(fstest.MapFS{"a.html": {Data: []byte(`<div class="doc-body"><h1>A</h1></div>`)}, "documentation.html": {Data: []byte(testHub)},
		"fr/a.html": {Data: []byte(`<div class="doc-body"><section id="gone"><h2>E</h2></section></div>`)}}, "fr"); err == nil {
		t.Error("a part of no page is translated, and nothing says so")
	}
}

// A language is a folder of docs/ named after it, which the binary embeds, and all of its
// parts are parts of the English pages.
func TestTheTranslationsAreRead(t *testing.T) {
	folders, err := filepath.Glob("../../docs/[a-z][a-z]")
	if err != nil {
		t.Fatal(err)
	}
	embeds, err := os.ReadFile("../../embeds.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		code := filepath.Base(f)
		if !slices.Contains([]string{"fr", "de", "es", "zh"}, code) {
			t.Errorf("docs/%s is no language of the interface", code)
			continue
		}
		if !strings.Contains(string(embeds), "docs/"+code+"/*.html") {
			t.Errorf("embeds.go does not embed docs/%s/*.html", code)
		}
		if _, err := Parts(docsDir(), code); err != nil {
			t.Error(err)
		}
	}
}
