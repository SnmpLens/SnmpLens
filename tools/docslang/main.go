// Command docslang says how far the documentation is translated into a language, and keeps
// from which English each part was made (pkg/guide, tongue.go).
//
//	go run ./tools/docslang fr                                 what is missing, late or done
//	go run ./tools/docslang fr snmp-alerting.html#pace …       says that these are up to date
//
// A translation is docs/fr/snmp-alerting.html: a page with an element of class doc-body, and
// in it the parts that are translated, each with the id it has in English. A part is shown
// once it is said here to be up to date, and until its English changes.
package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"SnmpLens/pkg/guide"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/docslang LANGUAGE [PAGE.html#PART ...]")
		os.Exit(2)
	}
	if err := run("docs", os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "docslang:", err)
		os.Exit(1)
	}
}

func run(docs, code string, done []string) error {
	parts, err := guide.Parts(os.DirFS(docs), code)
	if err != nil {
		return err
	}
	for _, name := range done {
		if err := settle(docs, code, name, parts); err != nil {
			return err
		}
	}
	if len(done) > 0 {
		return nil
	}
	count, words := map[guide.State]int{}, map[guide.State]int{}
	for _, p := range parts {
		n := len(strings.Fields(p.Title))
		for i := range p.Blocks {
			n += len(strings.Fields(p.Blocks[i].Text()))
		}
		count[p.State]++
		words[p.State] += n
		if p.State != guide.Translated {
			fmt.Printf("%-8s %s (%d words)\n", map[guide.State]string{guide.Missing: "missing", guide.Late: "late"}[p.State], nameOf(p.Section), n)
		}
	}
	fmt.Printf("%s: %d parts translated (%d words), %d late (%d), %d missing (%d)\n", code, count[guide.Translated], words[guide.Translated],
		count[guide.Late], words[guide.Late], count[guide.Missing], words[guide.Missing])
	return nil
}

func nameOf(s *guide.Section) string {
	if s.ID == "" {
		return s.Page.File
	}
	return s.Page.File + "#" + s.ID
}

// settle writes in a translated part the sum of the English it was made from.
func settle(docs, code, name string, parts []guide.Part) error {
	for _, p := range parts {
		if nameOf(p.Section) != name {
			continue
		}
		if p.State == guide.Missing {
			return fmt.Errorf("%s is not translated: docs/%s has no such part", name, code)
		}
		file := filepath.Join(docs, code, p.Page.File)
		text, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		out, ok := mark(string(text), p.ID, p.Sum())
		if !ok {
			return fmt.Errorf("%s: no tag has the id %q", file, p.ID)
		}
		return os.WriteFile(file, []byte(out), fs.FileMode(0o644))
	}
	return fmt.Errorf("the documentation has no %s", name)
}

var from = regexp.MustCompile(`\s+data-from="[^"]*"`)

// mark puts the sum in the tag a part begins with: the one that has its id, or the page's h1.
func mark(text, id, sum string) (string, bool) {
	tag := regexp.MustCompile(`<h1\b[^>]*>`)
	if id != "" {
		tag = regexp.MustCompile(`<(?:section|h[2-4])\b[^>]*\sid="` + regexp.QuoteMeta(id) + `"[^>]*>`)
	}
	at := tag.FindStringIndex(text)
	if at == nil {
		return text, false
	}
	is := from.ReplaceAllString(text[at[0]:at[1]], "")
	return text[:at[0]] + strings.TrimSuffix(is, ">") + ` data-from="` + sum + `">` + text[at[1]:], true
}
