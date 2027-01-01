package native

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
)

// The MIB editor's rules over what it shows, ported from mibeditor/problems.js,
// utils/mibVerdict.js and mibeditor/Outline.svelte, and held to their cases by
// mibproblems_test.go.

// problemSeverities is SEVERITIES: what stops a module loading first.
var problemSeverities = []string{"error", "warning", "info"}

// problemColumns is the problem table's columns, which it sorts by.
var problemColumns = []string{"severity", "line", "message", "code"}

// fixableRules is FIXABLE, in order: what pkg/mib/quickfix.go writes a fix for.
// What may be muted is pkg/mib's own (mib.Mutable): the webview's MUTABLE is
// held to it by problems.test.mjs, this window reads it.
var fixableRules = slices.Sorted(maps.Keys(mib.QuickFixable))

// repairableRules is the panel's REPAIRABLE: what SnmpLens reads leniently
// and other tools refuse, which "Repair" writes in.
var repairableRules = map[string]bool{"escaped-quote": true, "bad-date": true, "import-alias": true}

func severityRank(s string) int {
	switch s {
	case "error":
		return 0
	case "warning":
		return 1
	}
	return 2
}

// normalSeverity is a severity the table knows, info otherwise.
func normalSeverity(s string) string { return problemSeverities[severityRank(s)] }

// withoutMuted is withoutMuted: the diagnostics once the muted rules are taken
// out, an error never.
func withoutMuted(list []mib.Diagnostic, muted map[string]bool) []mib.Diagnostic {
	if len(muted) == 0 {
		return list
	}
	var out []mib.Diagnostic
	for _, d := range list {
		if d.Severity == "error" || !mib.Mutable(d.Code) || !muted[d.Code] {
			out = append(out, d)
		}
	}
	return out
}

// filterProblems is filterProblems: those of a visible severity.
func filterProblems(list []mib.Diagnostic, visible map[string]bool) []mib.Diagnostic {
	var out []mib.Diagnostic
	for _, d := range list {
		if visible[normalSeverity(d.Severity)] {
			out = append(out, d)
		}
	}
	return out
}

func bySeverity(a, b mib.Diagnostic) int {
	return severityRank(normalSeverity(a.Severity)) - severityRank(normalSeverity(b.Severity))
}

// byPosition orders by line, one with none last, then by column.
func byPosition(a, b mib.Diagnostic) int {
	la, lb := a.Line, b.Line
	if la <= 0 {
		la = int(^uint(0) >> 1)
	}
	if lb <= 0 {
		lb = int(^uint(0) >> 1)
	}
	if la != lb {
		return cmp.Compare(la, lb)
	}
	return cmp.Compare(a.Column, b.Column)
}

// textOrder stands for localeCompare: letters before case, then the bytes.
func textOrder(a, b string) int {
	return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
}

// sortProblems is sortProblems: by a column, then by severity and position;
// sorted by line, those with none stay last whichever way.
func sortProblems(list []mib.Diagnostic, key string, desc bool) []mib.Diagnostic {
	sign := 1
	if desc {
		sign = -1
	}
	primary := map[string]func(a, b mib.Diagnostic) int{
		"severity": bySeverity,
		"line":     byPosition,
		"message":  func(a, b mib.Diagnostic) int { return textOrder(a.Message, b.Message) },
		"code":     func(a, b mib.Diagnostic) int { return textOrder(a.Code, b.Code) },
	}[key]
	if primary == nil {
		primary = bySeverity
	}
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b mib.Diagnostic) int {
		if key == "line" {
			if na, nb := a.Line <= 0, b.Line <= 0; na != nb {
				if na {
					return 1
				}
				return -1
			}
		}
		return cmp.Or(sign*primary(a, b), bySeverity(a, b), byPosition(a, b))
	})
	return out
}

// countBySeverity is countBySeverity, for the filter's labels.
func countBySeverity(list []mib.Diagnostic) map[string]int {
	out := map[string]int{"error": 0, "warning": 0, "info": 0}
	for _, d := range list {
		out[normalSeverity(d.Severity)]++
	}
	return out
}

// problemPosition is positionOf: "12:5", "12" without a column, "—" without a
// line.
func problemPosition(d mib.Diagnostic) string {
	switch {
	case d.Line <= 0:
		return "—"
	case d.Column > 0:
		return fmt.Sprintf("%d:%d", d.Line, d.Column)
	}
	return fmt.Sprint(d.Line)
}

// problemsText is problemsText: the problems shown, as text to paste, under
// the label saying how many; sevWord is a severity in the window's language.
func problemsText(name, label string, list []mib.Diagnostic, sevWord func(string) string) string {
	lines := []string{name + " — " + label}
	for _, d := range list {
		lines = append(lines, fmt.Sprintf("%s %s %s [%s]",
			padEnd(sevWord(d.Severity), 14), padEnd(problemPosition(d), 9), d.Message, d.Code))
	}
	return strings.Join(lines, "\n")
}

// padEnd is String.padEnd with spaces, counting UTF-16 units as JavaScript
// does: what a sentence in Chinese pads to differs from what it shows.
func padEnd(s string, n int) string {
	units := 0
	for _, r := range s {
		units++
		if r > 0xffff {
			units++
		}
	}
	if units >= n {
		return s
	}
	return s + strings.Repeat(" ", n-units)
}

// fixAllCodes is the table's "fix every one": a fixable rule with more than one
// finding listed.
func fixAllCodes(listed []mib.Diagnostic) []struct {
	code  string
	count int
} {
	var out []struct {
		code  string
		count int
	}
	for _, code := range fixableRules {
		n := 0
		for _, d := range listed {
			if d.Code == code {
				n++
			}
		}
		if n > 1 {
			out = append(out, struct {
				code  string
				count int
			}{code, n})
		}
	}
	return out
}

// fileVerdict is one file's mark in the editor's list: verdictMap's entry.
type fileVerdict struct {
	level  string
	count  int
	detail string
	live   bool
	loaded bool
}

var verdictLevels4 = []string{"failed", "error", "warning", "ok"}

func verdictRankOf(level string) int {
	if i := slices.Index(verdictLevels4, level); i >= 0 {
		return i
	}
	return len(verdictLevels4)
}

// verdictMap is verdictMap: every file's verdict as Go gave it, the open one
// judged as it is typed while it has unsaved changes.
func verdictMap(statuses []app.MibFileStatus, openName string, live *mib.Verdict) map[string]fileVerdict {
	out := map[string]fileVerdict{}
	for _, s := range statuses {
		if s.Name == "" || verdictRankOf(s.Verdict.Level) == len(verdictLevels4) {
			continue
		}
		out[s.Name] = fileVerdict{level: s.Verdict.Level, count: s.Verdict.Count, detail: s.Verdict.Detail, loaded: s.Loaded}
	}
	if openName != "" && live != nil && verdictRankOf(live.Level) < len(verdictLevels4) {
		out[openName] = fileVerdict{level: live.Level, count: live.Count, detail: live.Detail, live: true, loaded: out[openName].loaded}
	}
	return out
}

// isProblem is isProblem: a level worth looking at.
func isProblem(level string) bool { return level == "failed" || level == "error" || level == "warning" }

// countFileVerdicts is countVerdicts: how many files at each level.
func countFileVerdicts(m map[string]fileVerdict) map[string]int {
	out := map[string]int{"failed": 0, "error": 0, "warning": 0, "ok": 0}
	for _, v := range m {
		if _, ok := out[v.level]; ok {
			out[v.level]++
		}
	}
	return out
}

// shownFiles is the file list's: the files whose name holds the filter, those
// with something to look at alone when asked.
func shownFiles(files []mib.FileInfo, filter string, onlyProblems bool, verdicts map[string]fileVerdict) []mib.FileInfo {
	q := strings.ToLower(filter)
	if q == "" && !onlyProblems {
		return files
	}
	var out []mib.FileInfo
	for _, f := range files {
		if (q == "" || strings.Contains(strings.ToLower(f.Name), q)) && (!onlyProblems || isProblem(verdicts[f.Name].level)) {
			out = append(out, f)
		}
	}
	return out
}

// outlineBadges is Outline.svelte's: one letter a kind.
var outlineBadges = map[string]string{
	"module": "M", "object": "o", "table": "T", "row": "R", "identity": "i",
	"notification": "N", "group": "G", "compliance": "C", "capabilities": "A",
	"trap": "N", "node": "·", "type": "t", "macro": "m",
}

func outlineBadge(kind string) string { return cmp.Or(outlineBadges[kind], "·") }

// filterOutline is filterOutline: the entries whose name or syntax holds the
// filter.
func filterOutline(items []mib.OutlineItem, needle string) []mib.OutlineItem {
	q := strings.ToLower(strings.TrimSpace(needle))
	if q == "" {
		return items
	}
	var out []mib.OutlineItem
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.Name), q) || strings.Contains(strings.ToLower(it.Syntax), q) {
			out = append(out, it)
		}
	}
	return out
}

// draftKey is mibEditorStore's: the name a source's draft is filed under. A
// file from outside the MIB folder is filed by its path, or one called IF-MIB
// would recover the folder's IF-MIB's draft.
func draftKey(s *mib.Source) string {
	if s == nil {
		return ""
	}
	if !s.External {
		return s.Name
	}
	var b strings.Builder
	b.WriteString("ext_")
	run := false
	for _, r := range cmp.Or(s.Path, s.Name) {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
			run = false
		} else if !run {
			b.WriteByte('_')
			run = true
		}
	}
	return b.String()
}

// changedSpan is CodeEditor.replaceAll's: the part of current that next
// replaces, as rune offsets into current and the text to put there, so that a
// fix written into the buffer changes what it changes and the caret and the
// scroll stay where they were.
func changedSpan(current, next string) (from, to int, insert string) {
	a, b := []rune(current), []rune(next)
	n := min(len(a), len(b))
	head := 0
	for head < n && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < n-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	return head, len(a) - tail, string(b[head : len(b)-tail])
}
