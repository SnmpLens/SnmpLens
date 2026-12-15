package native

import (
	"fmt"
	"io"
	"strings"

	"SnmpLens/internal/native/kit"

	"gioui.org/io/clipboard"
)

// copyRich puts a table on the clipboard as HTML, which Word, Outlook and
// LibreOffice paste as a table, with plain text beside it for everything
// else: utils/clipboard.js's copyRich. Gio's clipboard carries text alone, so
// the HTML is written through the system's (writeRich); where that cannot be,
// the text is copied as before.
func (u *ui) copyRich(gtx C, markup, plain, label string) {
	if err := writeRich(markup, plain); err != nil {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(plain))})
	}
	u.toasts.Add(u.tr.T("clipboard.copied", "label", label), kit.StateGood, gtx.Now)
}

// htmlTable is ResultsDisplay.svelte's copyTableForWord: a bordered table, the
// grid's first row its head and, transposed, each row's first cell a heading.
func htmlTable(grid [][]string, transposed bool) string {
	var b strings.Builder
	b.WriteString(`<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse">`)
	if len(grid) > 0 {
		b.WriteString("<thead><tr>")
		for _, h := range grid[0] {
			b.WriteString("<th>" + escapeHTML(h) + "</th>")
		}
		b.WriteString("</tr></thead><tbody>")
		for _, row := range grid[1:] {
			b.WriteString("<tr>")
			for j, c := range row {
				if transposed && j == 0 {
					b.WriteString("<th>" + escapeHTML(c) + "</th>")
				} else {
					b.WriteString("<td>" + escapeHTML(c) + "</td>")
				}
			}
			b.WriteString("</tr>")
		}
	}
	b.WriteString("</tbody></table>")
	return b.String()
}

// escapeHTML is the webview's htmlEscape: &, < and >, which is all a cell's
// text needs.
func escapeHTML(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// tsv is the grid as tab-separated lines: the plain text beside the HTML.
func tsv(grid [][]string) string {
	lines := make([]string, len(grid))
	for i, row := range grid {
		lines[i] = strings.Join(row, "\t")
	}
	return strings.Join(lines, "\n")
}

// cfHTML is a fragment of HTML in Windows' clipboard format, "HTML Format":
// a header giving, in bytes from its start, where the document and the
// fragment begin and end.
func cfHTML(fragment string) []byte {
	const header = "Version:0.9\r\nStartHTML:%010d\r\nEndHTML:%010d\r\nStartFragment:%010d\r\nEndFragment:%010d\r\n"
	const before = "<html><body>\r\n<!--StartFragment-->"
	const after = "<!--EndFragment-->\r\n</body></html>"
	start := len(fmt.Sprintf(header, 0, 0, 0, 0))
	startFragment := start + len(before)
	endFragment := startFragment + len(fragment)
	end := endFragment + len(after)
	return []byte(fmt.Sprintf(header, start, end, startFragment, endFragment) + before + fragment + after)
}
