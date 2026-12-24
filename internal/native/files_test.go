package native

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/app"
)

// The cells are csv.js's escapeCSV, case for case: these exports carry text a
// device wrote, and a spreadsheet runs a cell starting = + - @ as a formula.
func TestACSVCellIsTheWebviews(t *testing.T) {
	for _, lead := range []string{"=", "+", "-", "@", "\t", "\r"} {
		got := csvCell(lead + `cmd|'/c calc'!A1`)
		if !strings.HasPrefix(got, "'") && !strings.HasPrefix(got, `"'`) {
			t.Errorf("a cell starting %q: %q", lead, got)
		}
	}
	for _, n := range []string{"-42", "-3.5", "+7", "1e-3", "0", ".5", "5.", "-1E+10"} {
		if got := csvCell(n); got != n {
			t.Errorf("the number %s: %q", n, got)
		}
	}
	for _, s := range []string{"-2+3+cmd|x", "+1;=1", "- 5", "-", "+.", "-1e", "--1"} {
		if got := csvCell(s); !strings.HasPrefix(got, "'") && !strings.HasPrefix(got, `"'`) {
			t.Errorf("%q taken for a number: %q", s, got)
		}
	}
	for _, s := range []string{"a,b", "a;b", "a\nb", "a\rb"} {
		if got := csvCell(s); got != `"`+s+`"` {
			t.Errorf("%q: %q", s, got)
		}
	}
	if got := csvCell(`a"b`); got != `"a""b"` {
		t.Errorf("a quote: %q", got)
	}
	if csvCell("sysDescr") != "sysDescr" || csvCell("") != "" || csvCell("0x10") != "0x10" {
		t.Error("a plain cell is left as it is")
	}
	if got := csvRow("a", "=1", "b,c"); got != `a,'=1,"b,c"` {
		t.Errorf("a row: %q", got)
	}
}

// A file is named as the webview names it: toISOString, its colons and its
// dot as dashes, to the second.
func TestAFileIsStampedAsTheWebviewStampsIt(t *testing.T) {
	at := time.Date(2026, 12, 15, 19, 4, 5, 678e6, time.FixedZone("CET", 3600))
	if got := fileStamp(at); got != "2026-12-15T18-04-05" {
		t.Errorf("stamped %q", got)
	}
}

// A value is written as JSON.stringify writes it, a string as it is.
func TestAnExportWritesValuesAsTheWebview(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{"a<b>&", "a<b>&"},
		{int64(42), "42"},
		{3.5, "3.5"},
		{nil, "null"},
		{[]any{"x", 1}, `["x",1]`},
		{map[string]any{"a": "<b>"}, `{"a":"<b>"}`},
	} {
		if got := exportText(c.v); got != c.want {
			t.Errorf("%v: %q, want %q", c.v, got, c.want)
		}
	}
	b, _ := marshalJS(map[string]any{"a": 1}, "  ")
	if string(b) != "{\n  \"a\": 1\n}" {
		t.Errorf("indented %q", b)
	}
}

// Windows reads "HTML Format" by the offsets its header gives: each must
// land on what it names.
func TestTheHTMLClipboardFormatPointsAtItsFragment(t *testing.T) {
	fragment := "<table><tr><td>é &amp; 中</td></tr></table>"
	data := string(cfHTML(fragment))
	var start, end, from, to int
	if _, err := fmt.Sscanf(data, "Version:0.9\r\nStartHTML:%d\r\nEndHTML:%d\r\nStartFragment:%d\r\nEndFragment:%d\r\n", &start, &end, &from, &to); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(data[start:], "<html>") || end != len(data) || !strings.HasSuffix(data[:end], "</html>") {
		t.Errorf("the document: %d to %d of %d", start, end, len(data))
	}
	if data[from:to] != fragment {
		t.Errorf("the fragment: %q", data[from:to])
	}
}

// The table copied for Word is ResultsDisplay.svelte's, transposed or not.
func TestATableIsCopiedForWordAsTheWebviewCopiesIt(t *testing.T) {
	grid := [][]string{{"Index", "ifDescr"}, {"1", "<eth0> & co"}}
	want := `<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse"><thead><tr><th>Index</th><th>ifDescr</th></tr></thead><tbody><tr><td>1</td><td>&lt;eth0&gt; &amp; co</td></tr></tbody></table>`
	if got := htmlTable(grid, false); got != want {
		t.Errorf("copied\n%s\nwant\n%s", got, want)
	}
	if got := htmlTable(grid, true); !strings.Contains(got, "<tr><th>1</th><td>") {
		t.Errorf("transposed, a row's first cell heads it: %s", got)
	}
	if got := tsv(grid); got != "Index\tifDescr\n1\t<eth0> & co" {
		t.Errorf("the text beside it: %q", got)
	}
}

// What a filter names, as each dialog takes it.
func TestAFiltersPatternsAndExtensions(t *testing.T) {
	f := app.FileFilter{DisplayName: "MIB", Pattern: "*.mib; *.txt;;*;*.*;*.my"}
	if got := patternsOf(f); strings.Join(got, "|") != "*.mib|*.txt|*|*.*|*.my" {
		t.Errorf("patterns %q", got)
	}
	if got := extensionsOf(f); strings.Join(got, "|") != "mib|txt|my" {
		t.Errorf("extensions %q", got)
	}
	if got := typesOf([]app.FileFilter{f}); got != nil {
		t.Errorf("types %q for a filter that takes any file", got)
	}
	if got := typesOf([]app.FileFilter{{Pattern: "*.png;*.jpg"}, {Pattern: "*.gif"}}); strings.Join(got, "|") != "png|jpg|gif" {
		t.Errorf("types %q", got)
	}
}

// fakeDialogs answers a save with a path it chose, and remembers what it was
// asked.
type fakeDialogs struct {
	mu    sync.Mutex
	path  string
	asked []app.FileDialog
	err   error
	// picked is what OpenFiles answers.
	picked []string
}

func (f *fakeDialogs) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

func (f *fakeDialogs) OpenFile(d app.FileDialog) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.picked) == 0 {
		return "", f.err
	}
	return f.picked[0], f.err
}
func (f *fakeDialogs) OpenFiles(d app.FileDialog) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, d)
	return f.picked, f.err
}
func (f *fakeDialogs) OpenDirectory(d app.FileDialog) (string, error) { return "", nil }
func (f *fakeDialogs) SaveFile(d app.FileDialog) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, d)
	return f.path, f.err
}

// An export is written where the person chose, once they chose, and said.
func TestAnExportIsWrittenWhereThePersonChose(t *testing.T) {
	s := newShell(t, 1400)
	dir := t.TempDir()
	fd := &fakeDialogs{path: filepath.Join(dir, "out.csv")}
	s.u.files = fd
	s.u.saveExport(export{name: "x.csv", filter: csvFilter, data: []byte("a,b"), saved: message{key: "results.exportedCsv"}})
	s.settle("the export", func() bool { return slices.Contains(s.said, "Results exported as CSV") })
	if b, err := os.ReadFile(fd.path); err != nil || string(b) != "a,b" {
		t.Fatalf("written %q, %v", b, err)
	}
	if fd.calls() != 1 || fd.asked[0].DefaultFilename != "x.csv" || fd.asked[0].Filters[0] != csvFilter {
		t.Errorf("asked %+v", fd.asked)
	}

	// Dismissed, nothing is written and nothing said.
	fd.mu.Lock()
	fd.path = ""
	fd.mu.Unlock()
	s.u.saveExport(export{name: "y.csv", filter: csvFilter, data: []byte("c"), saved: message{text: "second"}})
	s.settle("the second dialog", func() bool { return fd.calls() == 2 })
	s.frame()
	if slices.Contains(s.said, "second") {
		t.Error("a dismissed dialog said it saved")
	}
}
