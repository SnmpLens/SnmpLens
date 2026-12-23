package native

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// choice is what a file dialog is asked for: a file or several to open, a
// folder, or a file to save to under a name it proposes.
type choice struct {
	title     string
	name      string
	filters   []app.FileFilter
	multiple  bool
	directory bool
	save      bool
}

// fileDialogs is what the window asks of the system's file dialogs; a dialog
// the person dismissed is no path and no error. The pages ask it from a
// goroutine, never from the frame: the dialog waits for the person.
type fileDialogs interface {
	OpenFile(app.FileDialog) (string, error)
	OpenFiles(app.FileDialog) ([]string, error)
	OpenDirectory(app.FileDialog) (string, error)
	SaveFile(app.FileDialog) (string, error)
}

// systemDialogs is fileDialogs over the dialogs of the system the window runs
// on: the desktop's FileChooser portal on Linux, the common item dialog on
// Windows, AppleScript's on macOS (chooseFiles, per platform).
type systemDialogs struct{}

var _ fileDialogs = systemDialogs{}

func (systemDialogs) OpenFile(d app.FileDialog) (string, error) {
	return first(chooseFiles(choiceOf(d)))
}

func (systemDialogs) OpenFiles(d app.FileDialog) ([]string, error) {
	c := choiceOf(d)
	c.multiple = true
	return chooseFiles(c)
}

func (systemDialogs) OpenDirectory(d app.FileDialog) (string, error) {
	c := choiceOf(d)
	c.directory = true
	return first(chooseFiles(c))
}

func (systemDialogs) SaveFile(d app.FileDialog) (string, error) {
	c := choiceOf(d)
	c.save = true
	return first(chooseFiles(c))
}

func choiceOf(d app.FileDialog) choice {
	return choice{title: d.Title, name: d.DefaultFilename, filters: d.Filters}
}

func first(paths []string, err error) (string, error) {
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// patternsOf is a filter's pattern as the webview's dialogs take it,
// "*.mib;*.txt", as a list.
func patternsOf(f app.FileFilter) []string {
	var out []string
	for _, p := range strings.Split(f.Pattern, ";") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// extensionsOf is the extensions a filter names, without the dot: "csv" for
// "*.csv". A pattern that names no extension ("*", "*.*") names none.
func extensionsOf(f app.FileFilter) []string {
	var out []string
	for _, p := range patternsOf(f) {
		ext, ok := strings.CutPrefix(p, "*.")
		if !ok || ext == "" || strings.ContainsAny(ext, "*?[]./\\") {
			continue
		}
		out = append(out, ext)
	}
	return out
}

// typesOf is every extension the filters name, for a system whose dialog is
// given one list of them: none when a filter takes any file, "*" among its
// patterns, or a file with no extension, as most MIBs, could not be chosen.
func typesOf(filters []app.FileFilter) []string {
	var out []string
	for _, f := range filters {
		ps, ext := patternsOf(f), extensionsOf(f)
		if len(ext) == 0 || slices.Contains(ps, "*") || slices.Contains(ps, "*.*") {
			return nil
		}
		out = append(out, ext...)
	}
	return out
}

// export is a file the window offers to save: what the webview downloads.
type export struct {
	// name is the file name proposed, and filter the type the dialog shows.
	name   string
	filter app.FileFilter
	data   []byte
	// saved is what is said once it is written; where it was, when it is
	// left empty.
	saved message
}

// Filters of the exports, as the dialogs show them.
var (
	csvFilter  = app.FileFilter{DisplayName: "CSV", Pattern: "*.csv"}
	jsonFilter = app.FileFilter{DisplayName: "JSON", Pattern: "*.json"}
	textFilter = app.FileFilter{DisplayName: "Text", Pattern: "*.txt"}
	pngFilter  = app.FileFilter{DisplayName: "PNG", Pattern: "*.png"}
)

// errNoDialogs is what saving answers in a window given no dialogs.
var errNoDialogs = errors.New("no file dialogs")

// downloader is the dialogs of a window that cannot write a file where the
// person chooses, a browser's: an export is handed to it whole, and it is the
// browser that asks where to keep it.
type downloader interface {
	Download(name string, filter app.FileFilter, data []byte) error
}

// saveExport asks where to save e and writes it there, off the frame: the
// dialog waits for the person. Nothing is written when they dismiss it.
func (u *ui) saveExport(e export) {
	dialogs := u.files
	if dialogs == nil {
		u.m.tell(message{text: errNoDialogs.Error()}, kit.StateBad)
		return
	}
	if d, ok := dialogs.(downloader); ok {
		if err := d.Download(e.name, e.filter, e.data); err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		saved := e.saved
		if saved.key == "" && saved.text == "" {
			saved = message{key: "common.savedTo", args: []any{"path", e.name}}
		}
		u.m.tell(saved, kit.StateGood)
		return
	}
	go func() {
		path, err := dialogs.SaveFile(app.FileDialog{
			Title:           u.tr.T("common.export"),
			DefaultFilename: e.name,
			Filters:         []app.FileFilter{e.filter},
		})
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		if path == "" {
			return
		}
		if err := os.WriteFile(path, e.data, 0o600); err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		saved := e.saved
		if saved.key == "" && saved.text == "" {
			saved = message{key: "common.savedTo", args: []any{"path", path}}
		}
		u.m.tell(saved, kit.StateGood)
	}()
}

// fileStamp is the moment in a file name as the webview writes it:
// new Date().toISOString() with its colons and dot as dashes, to the second.
func fileStamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15-04-05")
}

// csvFormulaLead is what a spreadsheet reads a cell starting with as a
// formula; csv.js's FORMULA_LEAD.
const csvFormulaLead = "=+-@\t\r"

// csvCell is csv.js's escapeCSV: a cell a spreadsheet does not run as a
// formula — these exports carry text devices wrote, CWE-1236 — quoted when
// it holds a separator of any locale, a quote or a line break.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune(csvFormulaLead, rune(s[0])) && !strictNumber(s) {
		s = "'" + s
	}
	if strings.ContainsAny(s, "\",;\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// strictNumber is csv.js's STRICT_NUMBER: /^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$/.
func strictNumber(s string) bool {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := func() int {
		n := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			n++
		}
		return n
	}
	if digits() > 0 {
		if i < len(s) && s[i] == '.' {
			i++
			digits()
		}
	} else {
		if i >= len(s) || s[i] != '.' {
			return false
		}
		i++
		if digits() == 0 {
			return false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if digits() == 0 {
			return false
		}
	}
	return i == len(s)
}

// csvRow is a line of cells, each escaped.
func csvRow(cells ...string) string {
	for i, c := range cells {
		cells[i] = csvCell(c)
	}
	return strings.Join(cells, ",")
}

// exportText is a value as the webview's exports write it: a string as it is,
// anything else as JSON.stringify writes it.
func exportText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsonText(v)
}

// jsonText is JSON.stringify of a value the bridge carried.
func jsonText(v any) string {
	if v == nil {
		return "null"
	}
	b, err := marshalJS(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// marshalJS is JSON.stringify: no escaping of <, > and &, which
// encoding/json does by default and the webview's exports never did. indent
// is JSON.stringify's third argument, "" for none.
func marshalJS(v any, indent ...string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if len(indent) > 0 {
		enc.SetIndent("", indent[0])
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
