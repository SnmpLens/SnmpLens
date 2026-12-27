package native

import (
	"context"
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/finding"
)

// What the tools of the Network tab that end with a report have in common: a form, what
// goes on until it is stopped, a verdict above the details, and the report copied or saved.

// toolRun is one thing a tool asks, and what came of it: R is its report.
type toolRun[R any] struct {
	port      widget.Editor
	run, stop widget.Clickable
	copy      widget.Clickable
	save, csv widget.Clickable
	list      widget.List

	// gen numbers what is asked, so that what one that was given up says is not taken for
	// another's.
	gen     int
	cancel  context.CancelFunc
	from    int
	report  *R
	failed  string
	version int
	shown   toolShown
}

// toolShown are the sections drawn, made again when what they are made of has changed.
type toolShown struct {
	version  int
	anon     bool
	locale   string
	sections []toolSection
}

// wants says that the form asks to go, and stops what goes on when that is asked.
func (r *toolRun[R]) wants(gtx C, fields ...*widget.Editor) bool {
	entered := submitted(gtx, fields...)
	if r.stop.Clicked(gtx) && r.cancel != nil {
		r.cancel()
	}
	return r.run.Clicked(gtx) || entered && r.cancel == nil
}

// toolExports gives what a page found: as a text, or whole as JSON.
func toolExports[R any](u *ui, gtx C, r *toolRun[R], sections []toolSection, name string) {
	if r.copy.Clicked(gtx) && r.report != nil {
		u.copyAs(gtx, sectionsText(sections), u.tr.T("native.tool.report"))
	}
	if r.save.Clicked(gtx) && r.report != nil {
		u.saveJSON(name, gtx.Now, r.report)
	}
}

func (u *ui) saveJSON(name string, at time.Time, report any) {
	body, err := marshalJS(report, "", "  ")
	if err != nil {
		u.failed(err)
		return
	}
	u.saveExport(export{name: "snmplens-" + name + "-" + fileStamp(at) + ".json", filter: jsonFilter, data: body})
}

// pasted is the machine a text names: a page's address is often what is at hand, and its host
// is what is meant. A password in it goes no further.
func pasted(text string) string {
	text = strings.TrimSpace(text)
	if _, page, ok := strings.Cut(text, "://"); ok {
		if text = page; strings.ContainsAny(page, "/?#") {
			text = page[:strings.IndexAny(page, "/?#")]
		}
		text = text[strings.LastIndex(text, "@")+1:]
	}
	return text
}

// begin has a page ask: do is given where to say what it has so far.
func begin[R any](u *ui, r *toolRun[R], do func(ctx context.Context, tools app.NetTools, said func(R)) (R, error)) {
	if r.cancel != nil {
		r.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.gen++
	gen := r.gen
	r.cancel, r.from, r.report, r.failed = cancel, u.leaves(), nil, ""
	r.version++
	tools := u.netTools()
	take := func(rep R) {
		r.report = &rep
		r.version++
	}
	go func() {
		defer cancel()
		rep, err := do(ctx, tools, func(rep R) {
			u.m.post(func() {
				if r.gen == gen {
					take(rep)
				}
			})
		})
		stopped := ctx.Err() != nil // by the time the window reads this, it is over
		u.m.post(func() {
			if r.gen != gen {
				return
			}
			r.cancel = nil
			r.version++
			switch {
			case err == nil:
				take(rep)
			case !stopped:
				r.failed = u.reason(err)
			}
		})
	}()
}

// numberTyped is what a field holds, usual when it is empty.
func (u *ui) numberTyped(ed *widget.Editor, usual, least, most int) (int, bool) {
	text := strings.TrimSpace(ed.Text())
	if text == "" && usual >= 0 {
		return usual, true
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < least || n > most {
		u.m.tell(message{key: "native.tool.number", args: []any{"text", text, "min", least, "max", most}}, kit.StateBad)
		return 0, false
	}
	return n, true
}

// toolRunButton starts a page, or stops what goes on.
func toolRunButton[R any](u *ui, r *toolRun[R], why, label, glyph string) func(C) D {
	if r.cancel != nil {
		return u.th.Button(&r.stop, kit.Secondary, u.tr.T("common.stop")).WithIcon("square").Layout
	}
	return u.toolButton(&r.run, why, u.th.Button(&r.run, kit.Primary, label).WithIcon(glyph))
}

// pemHeight is how low a field stays where a certificate is pasted, the rest scrolled: nobody
// reads one, and it would push what the server answers off the window.
const pemHeight = unit.Dp(80)

// pemField is where a certificate is pasted.
func (u *ui) pemField(ed *widget.Editor) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(pemHeight))
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(620))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return u.th.Field(ed, "-----BEGIN CERTIFICATE-----").Code().Rows(4).Layout(gtx)
	}
}

// offered puts beside a server's field those the settings refer to, to choose from: nothing
// when there are none.
func (u *ui) offered(pick *kit.Select, field func(C) D, refs []string) func(C) D {
	if len(refs) == 0 {
		return field
	}
	names := []string{u.tr.T("native.tool.references")}
	for _, r := range refs {
		names = append(names, u.dnsText(r))
	}
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(field), layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(u.th.Select(pick, names...).Wide(130).Layout))
	}
}

// offeredUpdate writes in the field the one chosen.
func offeredUpdate(gtx C, pick *kit.Select, ed *widget.Editor, refs []string) {
	if pick.Update(gtx, len(refs)+1) && pick.Selected > 0 {
		ed.SetText(refs[pick.Selected-1])
	}
	pick.Selected = 0
}

// firstOr is the first of those the settings refer to, for a field left empty.
func firstOr(refs []string, other string) string {
	if len(refs) > 0 {
		return refs[0]
	}
	return other
}

// toolPage is what a tool shows: its form, what is under it, what it does while nothing was
// asked yet, and its report.
type toolPage struct {
	fields   []func(C) D
	under    []layout.Widget
	hint     string
	sections []toolSection
	// csv says that the report can be saved as a table too, and more are what else it can be
	// saved as.
	csv  bool
	more []func(C) D
}

// toolView draws it, with what came of what was asked.
func toolView[R any](u *ui, gtx C, r *toolRun[R], page toolPage) D {
	form := u.toolForm(page.fields, page.under...)
	if r.failed != "" || r.report == nil {
		return u.toolCard(gtx, form, gapped(12, u.toolState(page.hint, r.cancel != nil, r.failed)))
	}
	return u.toolCard(gtx, form, gapped(10, u.toolBar(r.from, r.cancel != nil, append(toolSaves(u, r, page.csv), page.more...)...)),
		layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Flexed(1, u.toolList(&r.list, page.sections)))
}

// toolForm is a tool's form: its fields on as many lines as they take, and what is under
// them.
func (u *ui) toolForm(fields []func(C) D, under ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		lines := []layout.FlexChild{layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 12, fields...) })}
		for _, w := range under {
			lines = append(lines, gapped(10, w))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
	}
}

// toolState is what a tool that has no report says: that it asks, why it failed, or what it
// is for.
func (u *ui) toolState(hint string, asking bool, failed string) layout.Widget {
	th, tr := u.th, u.tr
	switch {
	case failed != "":
		return th.Label(13, th.C.Bad, tr.T("native.tool.failed", "error", u.anon.shownSaid(failed))).Wrapped(4).Layout
	case asking:
		return th.Label(13, th.C.Muted, tr.T("native.tool.asking")).Layout
	}
	return th.Label(12, th.C.Muted, hint).Wrapped(9).Layout
}

// toolSaves are the buttons that take a report away.
func toolSaves[R any](u *ui, r *toolRun[R], csv bool) []func(C) D {
	th := u.th
	out := []func(C) D{th.Button(&r.copy, kit.Tertiary, u.tr.T("common.copy")).WithIcon("copy").Smaller().Layout,
		th.Button(&r.save, kit.Tertiary, "JSON").WithIcon("download").Smaller().Layout}
	if csv {
		out = append(out, th.Button(&r.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout)
	}
	return out
}

// toolBar is the line above a report.
func (u *ui) toolBar(from int, asking bool, items ...func(C) D) layout.Widget {
	if asking {
		items = append(items, u.toolState("", true, ""))
	}
	return func(gtx C) D { return kit.Flow(gtx, 10, u.saysFrom(from, items...)...) }
}

func (u *ui) toolList(list *widget.List, sections []toolSection) layout.Widget {
	list.Axis = layout.Vertical
	return func(gtx C) D {
		return material.List(u.th.Material(), list).Layout(gtx, len(sections), func(gtx C, i int) D {
			if s := &sections[i]; len(s.found)+len(s.facts)+len(s.rows) == 0 && s.chart == nil && s.note == "" {
				return D{} // a verdict there is none of yet, or that a stop left without one
			}
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D { return u.sectionCard(gtx, sections[i]) })
		})
	}
}

// toolMore is a line of a form that is folded: what is seldom changed.
type toolMore struct {
	click widget.Clickable
	open  bool
}

func (m *toolMore) update(gtx C) {
	if m.click.Clicked(gtx) {
		m.open = !m.open
	}
}

func (m *toolMore) button(u *ui) func(C) D {
	glyph := "chevron-down"
	if m.open {
		glyph = "chevron-up"
	}
	return u.th.Button(&m.click, kit.Tertiary, u.tr.T("native.tool.more")).WithIcon(glyph).Layout
}

// line is the fields themselves, nothing while they are folded.
func (m *toolMore) line(fields ...func(C) D) []layout.Widget {
	if !m.open {
		return nil
	}
	return []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 12, fields...) }}
}

// sectionCard is a section in its card.
func (u *ui) sectionCard(gtx C, s toolSection) D {
	th := u.th
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return th.Card(gtx, 14, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		parts := []layout.Widget{th.Label(14, th.C.Text, s.title).Bold().Layout}
		for _, f := range s.found {
			parts = append(parts, func(gtx C) D { return u.foundLine(gtx, f) })
		}
		if len(s.facts) > 0 {
			parts = append(parts, func(gtx C) D { return u.factLines(gtx, s.facts) })
		}
		if len(s.rows) > 0 {
			parts = append(parts, func(gtx C) D { return u.sectionGrid(gtx, s) })
		}
		if s.chart != nil {
			parts = append(parts, s.chart)
		}
		if s.note != "" {
			parts = append(parts, u.sub(s.note))
		}
		lines := make([]layout.FlexChild, len(parts))
		for i, w := range parts {
			gap := unit.Dp(8)
			if i == 0 {
				gap = 0
			}
			lines[i] = gapped(gap, w)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
	})
}

func (u *ui) foundLine(gtx C, f toolFound) D {
	glyph := map[kit.State]string{kit.StateGood: "circle-check", kit.StateWarn: "triangle-alert", kit.StateBad: "circle-x"}[f.state]
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 2, Right: 8}.Layout(gtx, func(gtx C) D {
				return icon.Layout(gtx, cmpOr(glyph, "circle-alert"), 15, u.gradeColour(f.state))
			})
		}),
		layout.Flexed(1, u.th.Label(13, u.th.C.Text, f.text).Wrapped(5).Layout))
}

// sectionGrid is a small table that takes the width there is, a column by its weight.
func (u *ui) sectionGrid(gtx C, s toolSection) D {
	th, c := u.th, u.th.C
	line := func(cells []string, cell func(int, string) kit.LabelStyle) layout.Widget {
		return func(gtx C) D {
			out := make([]layout.FlexChild, len(cells))
			for i, text := range cells {
				out[i] = layout.Flexed(s.weights[i], func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Right: 10, Top: 3, Bottom: 3}.Layout(gtx, cell(i, text).Layout)
				})
			}
			align := layout.Middle
			if s.wrap > 1 {
				align = layout.Start
			}
			return layout.Flex{Alignment: align}.Layout(gtx, out...)
		}
	}
	rows := []layout.Widget{line(s.head, func(_ int, t string) kit.LabelStyle { return th.Label(12, c.Muted, t) }), th.Rule}
	for i, r := range s.rows {
		rows = append(rows, line(r, func(col int, t string) kit.LabelStyle {
			if col == 1 && i < len(s.marks) && s.marks[i] != kit.StateUnknown {
				return th.Label(12, u.gradeColour(s.marks[i]), t)
			}
			return th.Code(12, c.Text, t).Wrapped(max(1, s.wrap))
		}))
	}
	return u.rows(gtx, 0, rows...)
}

// toolSection is a part of a report: what is found, facts, or a grid.
type toolSection struct {
	title string
	found []toolFound
	facts []fact
	// head is a grid's columns, weights how wide each is among the others.
	head    []string
	weights []float32
	rows    [][]string
	// wrap is how many lines a cell of the grid may take, one when it is not said.
	wrap int
	note string
	// marks say how good what the second cell of each row says is, for a grid that says so.
	marks []kit.State
	// chart is drawn in place of all that, and written nowhere.
	chart func(gtx C) D
}

type toolFound struct {
	state kit.State
	text  string
}

// findingArgs are a finding's as its sentence shows them: what is counted grouped as the
// window's language groups it, and a length of time in a unit that shows it. "count" is left a
// number: a sentence in the plural needs one, and any other writes {count, number}. A number
// that came from a server came as JSON has them.
func (u *ui) findingArgs(f finding.Finding) []any {
	args := make([]any, len(f.Args))
	for i, a := range f.Args {
		switch v := a.(type) {
		case float64:
			if v == math.Trunc(v) {
				a = int64(v)
			}
		case int:
			a = int64(v)
		}
		if n, whole := a.(int64); whole && i%2 == 1 {
			switch f.Args[i-1] {
			case "ms":
				a = lengthText(time.Duration(n) * time.Millisecond)
			case "seconds":
				if a = lengthText(time.Duration(n) * time.Second); n < 60 {
					a = strconv.FormatInt(n, 10) + " s"
				}
			case "held", "broke", "lost", "of", "octets": // "count" is left a number, which a plural is chosen by
				a = counted(int(n), u.tr.Locale())
			}
		}
		args[i] = a
	}
	return args
}

// verdict is what was found, first in every report: words says a finding in the window's
// language.
func (u *ui) verdict(list []finding.Finding, words func(finding.Finding) string) toolSection {
	s := toolSection{title: u.tr.T("native.tool.verdict")}
	for _, f := range list {
		s.found = append(s.found, toolFound{gradeOf(f.Grade), words(f)})
	}
	return s
}

// kept makes a page's sections when what they are made of has changed.
func (s *toolShown) kept(u *ui, version int, make func() []toolSection) []toolSection {
	if s.sections == nil || s.version != version || s.anon != u.anon.on || s.locale != u.tr.Locale() {
		s.version, s.anon, s.locale = version, u.anon.on, u.tr.Locale()
		s.sections = make()
	}
	return s.sections
}

// sectionsText is a report as a text, each part under its title.
func sectionsText(list []toolSection) string {
	var b strings.Builder
	for _, s := range list {
		if len(s.found)+len(s.facts)+len(s.rows) == 0 {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(s.title + "\n")
		for _, f := range s.found {
			mark := map[kit.State]string{kit.StateGood: "[ok]", kit.StateWarn: "[!]", kit.StateBad: "[X]"}[f.state]
			b.WriteString(fmt.Sprintf("  %-4s %s\n", cmpOr(mark, "[-]"), f.text))
		}
		for _, f := range s.facts {
			b.WriteString("  " + f.name + ": " + f.value + "\n")
		}
		if len(s.rows) > 0 {
			b.WriteString("  " + strings.Join(s.head, "\t") + "\n")
			for _, r := range s.rows {
				b.WriteString("  " + strings.Join(r, "\t") + "\n")
			}
		}
	}
	return b.String()
}

// gradeOf is how a finding is drawn.
func gradeOf(g finding.Grade) kit.State {
	switch g {
	case finding.Good:
		return kit.StateGood
	case finding.Warn:
		return kit.StateWarn
	case finding.Bad:
		return kit.StateBad
	}
	return kit.StateValue
}

func (u *ui) gradeColour(g kit.State) color.NRGBA {
	switch g {
	case kit.StateGood:
		return u.th.C.Good
	case kit.StateWarn:
		return u.th.C.Warn
	case kit.StateBad:
		return u.th.C.Bad
	}
	return u.th.C.TextLight
}

// lengthText is a length of time in a unit that shows it.
func lengthText(d time.Duration) string {
	sign := ""
	if d < 0 {
		sign, d = "-", -d
	}
	in := func(unit time.Duration, digits int, name string) string {
		return sign + strconv.FormatFloat(float64(d)/float64(unit), 'f', digits, 64) + " " + name
	}
	switch {
	case d >= time.Minute:
		text := duration(float64(d.Round(time.Second)) / float64(10*time.Millisecond))
		for _, none := range []string{" 0s", " 0m", " 0h"} {
			text = strings.TrimSuffix(text, none)
		}
		return sign + text
	case d >= time.Second:
		return in(time.Second, 3, "s")
	case d >= time.Millisecond:
		return in(time.Millisecond, 3, "ms")
	case d >= time.Microsecond:
		return in(time.Microsecond, 1, "µs")
	}
	return in(time.Nanosecond, 0, "ns")
}

func counted(n int, locale string) string { return grouped(int64(n), 0, locale) }
