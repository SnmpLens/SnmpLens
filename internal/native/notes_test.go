package native

import (
	"strings"
	"testing"

	"SnmpLens/internal/native/kit"
)

// noteText is a block as a test reads it: its text without the emphasis,
// behind a heading's hashes or an item's mark.
func noteText(b noteBlock) string {
	if b.kind == noteCode {
		return b.code
	}
	if b.kind == noteRule {
		return "---"
	}
	var s strings.Builder
	for _, sp := range b.spans {
		s.WriteString(sp.Text)
	}
	switch b.kind {
	case noteItem:
		return strings.Repeat("  ", b.level) + itemMark(b) + " " + s.String()
	case noteHeading:
		return strings.Repeat("#", b.level) + " " + s.String()
	}
	return s.String()
}

// spanText marks the bold and the code of a block's spans, to say which part
// of a line is which.
func spanText(spans []kit.Span) string {
	var s strings.Builder
	for _, sp := range spans {
		switch {
		case sp.Code:
			s.WriteString("<code>" + sp.Text + "</code>")
		case sp.Bold:
			s.WriteString("<b>" + sp.Text + "</b>")
		default:
			s.WriteString(sp.Text)
		}
	}
	return s.String()
}

// A release's notes, as they are written, are headings, items and
// paragraphs, with nothing of Markdown's left to read.
func TestReleaseNotesAreReadAsTheyAreWritten(t *testing.T) {
	md := "## What's new in v1.13.0\r\n" +
		"\r\n" +
		"### Features\r\n" +
		"\r\n" +
		"- **IP scanner.** A new view of the Network tab finds every host on a range.\r\n" +
		"  - It reads prefixes, spans (`10.0.0.10-50`) and lists.\r\n" +
		"  - Anonymous Mode masks the addresses,\r\n" +
		"    names and MACs.\r\n" +
		"- The MIB editor said that `ipRouteDest` \"resolves to nothing\".\r\n" +
		"\r\n" +
		"A paragraph that runs\r\n" +
		"over two lines, with a [link](https://snmplens.com) and *emphasis*.\r\n" +
		"\r\n" +
		"1. First\r\n" +
		"2) Second\r\n" +
		"\r\n" +
		"---\r\n" +
		"\r\n" +
		"```\r\n" +
		"go run ./tools/mibindex take\r\n" +
		"```\r\n" +
		"**Full Changelog**: https://github.com/SnmpLens/SnmpLens/compare/v1.12.0...v1.13.0"
	want := []string{
		"## What's new in v1.13.0",
		"### Features",
		"• IP scanner. A new view of the Network tab finds every host on a range.",
		"  ◦ It reads prefixes, spans (10.0.0.10-50) and lists.",
		"  ◦ Anonymous Mode masks the addresses, names and MACs.",
		"• The MIB editor said that ipRouteDest \"resolves to nothing\".",
		"A paragraph that runs over two lines, with a link and emphasis.",
		"1. First",
		"2) Second",
		"---",
		"go run ./tools/mibindex take",
		"Full Changelog: https://github.com/SnmpLens/SnmpLens/compare/v1.12.0...v1.13.0",
	}
	var got []string
	for _, b := range parseNotes(md) {
		got = append(got, noteText(b))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the notes read as\n%s\n\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	blocks := parseNotes(md)
	for i, w := range map[int]string{
		2:  "<b>IP scanner.</b> A new view of the Network tab finds every host on a range.",
		3:  "It reads prefixes, spans (<code>10.0.0.10-50</code>) and lists.",
		5:  "The MIB editor said that <code>ipRouteDest</code> \"resolves to nothing\".",
		11: "<b>Full Changelog</b>: https://github.com/SnmpLens/SnmpLens/compare/v1.12.0...v1.13.0",
	} {
		if g := spanText(blocks[i].spans); g != w {
			t.Errorf("block %d: %s, want %s", i, g, w)
		}
	}
}

// What is not emphasis keeps its characters: a name with underscores, a
// product of two numbers, a lone asterisk, a backslash's escape, a backtick
// nothing closes, and two asterisks nothing closes.
func TestWhatIsNotEmphasisIsKept(t *testing.T) {
	for _, c := range []struct{ md, want string }{
		{"snake_case_name and __bold__", "snake_case_name and <b>bold</b>"},
		{"2*3 and a * b", "2*3 and a * b"},
		{`a \*literal\* and \_one\_`, "a *literal* and _one_"},
		{"an ` alone", "an ` alone"},
		{"** not bold", "** not bold"},
		{"``a `tick` inside``", "<code>a `tick` inside</code>"},
		{"[a **bold** link](x) [not a link]", "a bold link [not a link]"},
		{"_emphasis_ said plainly", "emphasis said plainly"},
	} {
		if g := spanText(noteSpans(c.md)); g != c.want {
			t.Errorf("%q: %s, want %s", c.md, g, c.want)
		}
	}
}

// A heading indented as code, or one with closing hashes, is read as
// Markdown reads it.
func TestHeadingsAreReadAsMarkdownReadsThem(t *testing.T) {
	for _, c := range []struct{ md, want string }{
		{"# Title #", "# Title"},
		{"#hashtag", "#hashtag"},
		{"    # not a heading", "# not a heading"},
		{"###### six", "###### six"},
		{"####### seven", "####### seven"},
	} {
		blocks := parseNotes(c.md)
		if len(blocks) != 1 || noteText(blocks[0]) != c.want {
			var got []string
			for _, b := range blocks {
				got = append(got, noteText(b))
			}
			t.Errorf("%q read as %q, want %q", c.md, got, c.want)
		}
	}
}

// A table is read with its cells, and a line of bars alone is text.
func TestATableIsRead(t *testing.T) {
	got := parseNotes("Ports:\n| Port | State |\n|:---|---:|\n| `Gi0/1` | up \\| down |\n| Gi0/2 |\nafter\n\n| alone |")
	if len(got) != 4 || got[1].kind != noteTable || len(got[1].rows) != 3 {
		t.Fatalf("%+v", got)
	}
	r := got[1].rows
	if spanText(r[1][0]) != "<code>Gi0/1</code>" || spanText(r[1][1]) != "up | down" || len(r[2]) != 1 {
		t.Errorf("cells: %+v", r)
	}
	if noteText(got[2]) != "after" || noteText(got[3]) != "| alone |" {
		t.Errorf("around it: %+v", got)
	}
}
