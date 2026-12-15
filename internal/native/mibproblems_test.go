package native

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
)

// problems.test.mjs's list and cases, as the port must answer them.
var problemList = []mib.Diagnostic{
	{Severity: "info", Code: "tabs", Line: 3, Column: 1, Message: "tabs"},
	{Severity: "warning", Code: "escaped-quote", Line: 40, Column: 9, Message: "quote"},
	{Severity: "info", Code: "unused-import", Line: 2, Column: 5, Message: "unused"},
	{Severity: "error", Code: "syntax", Line: 120, Column: 3, Message: "boom"},
	{Severity: "warning", Code: "bad-date", Line: 12, Column: 20, Message: "date"},
	{Severity: "error", Code: "unknown-module", Message: "no line"},
}

func linesOf(list []mib.Diagnostic) string {
	var out []string
	for _, d := range list {
		out = append(out, fmt.Sprint(d.Line))
	}
	return strings.Join(out, ",")
}

func TestTheProblemRulesAreTheWebviews(t *testing.T) {
	bySev := sortProblems(problemList, "severity", false)
	if bySev[0].Severity != "error" || bySev[1].Severity != "error" || bySev[2].Severity != "warning" || bySev[5].Severity != "info" {
		t.Errorf("severity first: %v", bySev)
	}
	if got := linesOf(bySev); got != "120,0,12,40,2,3" {
		t.Errorf("within a severity, in reading order: %s", got)
	}
	if r := sortProblems(problemList, "severity", true); r[0].Severity != "info" || r[5].Severity != "error" {
		t.Errorf("descending: %v", r)
	}
	if got := linesOf(sortProblems(problemList, "line", false)); got != "2,3,12,40,120,0" {
		t.Errorf("by line: %s", got)
	}
	if got := linesOf(sortProblems(problemList, "line", true)); got != "120,40,12,3,2,0" {
		t.Errorf("by line descending, no line still last: %s", got)
	}
	if c := sortProblems(problemList, "code", false); c[0].Code != "bad-date" || c[5].Code != "unused-import" {
		t.Errorf("by code: %v", c)
	}
	if problemList[0].Code != "tabs" {
		t.Error("the input was reordered")
	}

	if e := filterProblems(problemList, map[string]bool{"error": true}); len(e) != 2 {
		t.Errorf("errors only: %v", e)
	}
	if len(filterProblems([]mib.Diagnostic{{Severity: "hint"}}, map[string]bool{"info": true})) != 1 {
		t.Error("an unknown severity is not info")
	}
	if c := countBySeverity(problemList); c["error"] != 2 || c["warning"] != 2 || c["info"] != 2 {
		t.Errorf("counts: %v", c)
	}
	for _, c := range []struct {
		d    mib.Diagnostic
		want string
	}{{mib.Diagnostic{Line: 12, Column: 5}, "12:5"}, {mib.Diagnostic{Line: 12}, "12"}, {mib.Diagnostic{}, "—"}} {
		if got := problemPosition(c.d); got != c.want {
			t.Errorf("position %+v: %q", c.d, got)
		}
	}

	left := withoutMuted(problemList, map[string]bool{"tabs": true, "bad-date": true, "syntax": true, "unknown-module": true})
	codes := func(l []mib.Diagnostic) (out []string) {
		for _, d := range l {
			out = append(out, d.Code)
		}
		return out
	}
	if c := codes(left); slices.Contains(c, "tabs") || slices.Contains(c, "bad-date") ||
		!slices.Contains(c, "syntax") || !slices.Contains(c, "unknown-module") || !slices.Contains(c, "unused-import") {
		t.Errorf("muted: %v", c)
	}
	if len(withoutMuted(problemList, nil)) != len(problemList) {
		t.Error("nothing muted took something")
	}
	if !slices.Equal(fixableRules, []string{"row-access", "unused-import"}) {
		t.Errorf("the fixes offered: %v", fixableRules)
	}

	text := problemsText("ACME-MIB", "1 problem", sortProblems(problemList, "severity", false)[:1], strings.ToUpper)
	if want := "ACME-MIB — 1 problem\nERROR          120:3     boom [syntax]"; text != want {
		t.Errorf("the copied text:\n%q\nwant\n%q", text, want)
	}
}

func TestTheFileListAndOutlineRulesAreTheWebviews(t *testing.T) {
	statuses := []app.MibFileStatus{
		{Name: "A-MIB", Loaded: true, Verdict: mib.Verdict{Level: "ok"}},
		{Name: "B-MIB", Loaded: true, Verdict: mib.Verdict{Level: "error", Count: 2, Detail: "line 3"}},
		{Name: "C-MIB", Verdict: mib.Verdict{Level: "strange"}},
	}
	m := verdictMap(statuses, "A-MIB", &mib.Verdict{Level: "warning", Count: 1})
	if v := m["A-MIB"]; v.level != "warning" || !v.live || !v.loaded {
		t.Errorf("the open file judged as typed: %+v", v)
	}
	if _, ok := m["C-MIB"]; ok {
		t.Error("an unknown level was kept")
	}
	if c := countFileVerdicts(m); c["warning"] != 1 || c["error"] != 1 || c["ok"] != 0 {
		t.Errorf("counts: %v", c)
	}
	files := []mib.FileInfo{{Name: "A-MIB"}, {Name: "B-MIB"}, {Name: "IF-MIB"}}
	if got := shownFiles(files, "mib", true, m); len(got) != 2 || got[1].Name != "B-MIB" {
		t.Errorf("problems only: %v", got)
	}
	if got := shownFiles(files, "if", false, m); len(got) != 1 {
		t.Errorf("by name: %v", got)
	}

	outline := []mib.OutlineItem{{Name: "ifTable", Kind: "table"}, {Name: "ifIndex", Kind: "object", Syntax: "InterfaceIndex"}}
	if got := filterOutline(outline, " interface "); len(got) != 1 || got[0].Name != "ifIndex" {
		t.Errorf("by syntax: %v", got)
	}
	if outlineBadge("table") != "T" || outlineBadge("nothing") != "·" {
		t.Error("the badges")
	}

	if got := draftKey(&mib.Source{Name: "IF-MIB", External: true, Path: "/home/x/My MIBs/IF-MIB.txt"}); got != "ext__home_x_My_MIBs_IF-MIB.txt" {
		t.Errorf("an outside file's draft: %q", got)
	}
	if got := draftKey(&mib.Source{Name: "IF-MIB"}); got != "IF-MIB" {
		t.Errorf("a folder file's draft: %q", got)
	}

	for _, c := range []struct{ a, b, want string }{
		{"abc", "abXc", "2 2 X"}, {"aé漢b", "aé字b", "2 3 字"}, {"same", "same", "4 4 "}, {"", "new", "0 0 new"},
	} {
		from, to, ins := changedSpan(c.a, c.b)
		if got := fmt.Sprint(from, " ", to, " ", ins); got != c.want {
			t.Errorf("changedSpan(%q, %q) = %q", c.a, c.b, got)
		}
	}
}
