package mcpserver

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/pkg/guide"
)

// An agent finds a page in the words of whoever asks, reads it, and has an address to cite.
func TestTheDocumentationIsSearchedAndRead(t *testing.T) { onBoth(t, testTheDocumentation) }

func testTheDocumentation(t *testing.T, b *bench) {
	var found docsSearchOut
	for question, want := range map[string]string{
		"comment regrouper les alertes en un seul mail": "snmp-alerting.html#pace",
		"Unsupported security level (wrongDigests)":     "snmpv3-errors.html",
		"why does my switch not answer":                 "network-tools.html#snmp",
	} {
		b.must("docs_search", map[string]any{"question": question}, &found)
		near := false
		for _, h := range found.Found[:min(3, len(found.Found))] {
			near = near || strings.HasPrefix(h.Section, want)
		}
		if !near {
			t.Errorf("%q finds %+v", question, found.Found)
		}
	}
	h := found.Found[0]
	if !strings.HasPrefix(h.Address, guide.Site) || h.Title == "" || h.Page == "" || h.Says == "" {
		t.Errorf("%+v", h)
	}

	var read docsReadOut
	b.must("docs_read", map[string]any{"section": h.Section}, &read)
	if read.Title != h.Title || read.Address != h.Address || !strings.HasPrefix(read.Text, "#") {
		t.Errorf("%+v", read)
	}
	// By the address it was cited by too.
	b.must("docs_read", map[string]any{"section": guide.Site + "snmp-alerting.html#pace"}, &read)
	if !strings.HasPrefix(read.Text, "## ") || strings.Count(read.Text, "\n## ") != 0 {
		t.Errorf("more than the section: %.200s", read.Text)
	}

	// Every page, whole, however long it is.
	b.must("docs_read", nil, &read)
	if len(read.Pages) < 20 || read.Pages[0].Title == "" {
		t.Fatalf("%+v", read.Pages)
	}
	for _, p := range read.Pages {
		var page docsReadOut
		after, heads := "", 0
		for range 20 {
			args := map[string]any{"section": p.Section}
			if after != "" {
				args["after"] = after
			}
			b.must("docs_read", args, &page)
			if page.Text == "" || page.More && page.Next == after {
				t.Fatalf("%s after %q: %+v", p.Section, after, page)
			}
			for _, line := range strings.Split(page.Text, "\n") {
				if strings.HasPrefix(line, "#") {
					heads++
				}
			}
			if after = page.Next; !page.More {
				break
			}
		}
		if page.More || heads < 2 {
			t.Errorf("%s: %d headings, more %v", p.Section, heads, page.More)
		}
	}

	// What is in SnmpLens is called there as whoever asks sees it, as soon as they change it.
	for locale, want := range map[string]string{"fr": "**Paramètres > Général**", "de": "**Einstellungen > Allgemein**", "en": "**Settings > General**"} {
		b.speaks(locale)
		b.must("docs_read", map[string]any{"section": "snmp-operations.html#progress"}, &read)
		if !strings.Contains(read.Text, want) {
			t.Errorf("in %s, no %s: %.400s", locale, want, read.Text)
		}
	}

	for _, args := range []map[string]any{{"section": "../main.go"}, {"section": "snmp-alerting.html#nothing"}, {"section": "snmp-alerting.html", "after": "x"}} {
		if msg := b.call("docs_read", args, nil); msg == "" {
			t.Errorf("%v was read", args)
		}
	}
	if msg := b.call("docs_search", map[string]any{"question": " "}, nil); msg == "" {
		t.Error("nothing was looked for, and found")
	}
}

// speaks has the person choose the language of their window.
func (b *bench) speaks(locale string) {
	b.t.Helper()
	path := filepath.Join(b.dir, "state", "settings.state")
	doc := map[string]any{}
	text, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(text, &doc)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		b.t.Fatal(err)
	}
	doc["locale"] = locale
	if text, err = json.Marshal(doc); err != nil {
		b.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, text, 0o600); err != nil {
		b.t.Fatal(err)
	}
}
