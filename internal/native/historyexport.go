package native

import (
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

// historyExport is HistoryExportModal.svelte: which entries, in which format,
// shown before it is copied or saved.
type historyExport struct {
	dlg           kit.Dialog
	scope, format kit.Choice
	preview       widget.Editor
	// text is the export as it stands, made again when what it is made
	// from changes (made).
	text string
	made string
	// reading says that what the entries answered is being read, as JSON has it.
	reading               bool
	copy, download, close widget.Clickable
}

// The scopes and formats, in the order the dialog offers them.
const (
	scopeAll = iota
	scopeFiltered
	scopeSelected
)

const (
	formatJSON = iota
	formatCSV
)

// openHistoryExport opens the dialog on a scope, as openExport does.
func (u *ui) openHistoryExport(scope int) {
	p := &u.history
	p.export = &historyExport{}
	p.export.scope.Selected = scope
	p.export.preview.ReadOnly = true
}

// exportEntries are the entries of a scope, entriesForScope's: every one,
// those the filters leave, or those selected, in the history's order.
func (p *historyPage) exportEntries(scope int) []*histEntry {
	switch scope {
	case scopeFiltered:
		return p.filtered()
	case scopeSelected:
		var out []*histEntry
		for _, e := range p.entries {
			if p.selected[e.id] {
				out = append(out, e)
			}
		}
		return out
	}
	return p.entries
}

// anonEntries are the entries as an export in Anonymous Mode writes them,
// anonymizeEntry's: the targets masked, the entry's own and each result's,
// so an export never leaks an address the window is hiding.
func (u *ui) anonEntries(entries []*histEntry) []*histEntry {
	out := make([]*histEntry, len(entries))
	for i, e := range entries {
		c := &histEntry{id: e.id, op: e.op, oid: e.oid, ts: e.ts, version: e.version, err: e.err,
			value: e.value, valueType: e.valueType, duration: e.duration, success: e.success, total: e.total, first: e.first}
		raw := make(map[string]any, len(e.raw)+1)
		for k, v := range e.raw {
			raw[k] = v
		}
		targets := make([]any, len(e.targets))
		for j, t := range e.targets {
			c.targets = append(c.targets, u.anon.ip(t))
			targets[j] = c.targets[j]
		}
		raw["targets"] = targets
		if e.by != "" {
			// Who ran it is in its ID as well.
			c.by = u.anon.shownSecret(e.by)
			raw["by"], raw["id"] = c.by, strings.TrimPrefix(e.id, e.by+"/")
		}
		if results, ok := e.raw["results"].([]any); ok {
			masked := make([]any, len(results))
			for j, r := range results {
				if m, ok := r.(map[string]any); ok {
					if t, _ := m["target"].(string); t != "" {
						mm := make(map[string]any, len(m))
						for k, v := range m {
							mm[k] = v
						}
						mm["target"] = u.anon.ip(t)
						r = mm
					}
				}
				masked[j] = r
			}
			raw["results"] = masked
		}
		c.raw = raw
		out[i] = c
	}
	return out
}

// historyJSON is historyStore.export: the entries as the history keeps them,
// indented by two.
func historyJSON(entries []*histEntry) string {
	raw := make([]map[string]any, len(entries))
	for i, e := range entries {
		raw[i] = e.raw
	}
	b, err := marshalJS(raw, "  ")
	if err != nil {
		return ""
	}
	return string(b)
}

// historyCSV is toCsv: an entry a line, the OID named as the MIBs name it and
// a value as the badge shows it, lines ended as a spreadsheet on Windows
// expects.
func (u *ui) historyCSV(entries []*histEntry) string {
	lines := []string{"timestamp,operation,targets,oid,name,value,version,durationMs,success,error"}
	if u.team.now.Joined {
		lines[0] += ",by"
	}
	for _, e := range entries {
		name, _ := u.historyName(e.oid)
		duration := ""
		if d, ok := e.raw["duration"]; ok && d != nil {
			duration = exportText(d)
		}
		cells := []string{e.ts, e.op, strings.Join(e.targets, "; "), e.oid, name,
			u.exportValueCell(e), e.version, duration, strconv.FormatBool(e.success), e.err}
		if u.team.now.Joined {
			cells = append(cells, e.by)
		}
		lines = append(lines, csvRow(cells...))
	}
	return strings.Join(lines, "\r\n")
}

// exportValueCell is the value column: nothing for an error, a GET's, a
// SET's or a GETNEXT's value as the MIB writes it, else how many came back.
func (u *ui) exportValueCell(e *histEntry) string {
	if e.err != "" {
		return ""
	}
	if e.first != nil {
		_, n := u.historyName(e.oid)
		var info mib.OidInfo
		if n != nil {
			info = mib.OidInfo{Name: n.Name, Syntax: n.Syntax, EnumValues: n.EnumValues}
		}
		return valueText(e.first, info, "", u.tr.Locale())
	}
	if e.total > 0 {
		return strconv.Itoa(e.total)
	}
	return ""
}

// historyExportUpdate reads the dialog.
func (u *ui) historyExportUpdate(gtx C) {
	p := &u.history
	x := p.export
	if x.dlg.Dismissed(gtx) || x.close.Clicked(gtx) {
		p.export = nil
		return
	}
	x.scope.Update(gtx)
	x.format.Update(gtx)
	if x.scope.Selected == scopeSelected && len(p.selected) == 0 {
		x.scope.Selected = scopeAll
	}
	entries := p.exportEntries(x.scope.Selected)
	if x.format.Selected == formatJSON && !x.reading && slices.ContainsFunc(entries, func(e *histEntry) bool { return e.cut }) {
		x.reading, x.made, x.text = true, "", ""
		x.preview.SetText(u.tr.T("common.loading"))
		u.withResults(entries, func() {
			// What could not be read is written as it was listed, and was said.
			for _, e := range entries {
				e.cut = false
			}
			x.reading = false
		})
	}
	if x.reading {
		return
	}
	made := strconv.Itoa(x.scope.Selected) + "/" + strconv.Itoa(x.format.Selected) + "/" + strconv.Itoa(len(entries)) +
		"/" + strconv.Itoa(len(p.entries)) + "/" + p.search.Text() + "/" + strconv.FormatBool(u.anon.on)
	if u.anon.on {
		entries = u.anonEntries(entries)
	}
	if made != x.made {
		x.made = made
		if x.format.Selected == formatCSV {
			x.text = u.historyCSV(entries)
		} else {
			x.text = historyJSON(entries)
		}
		x.preview.SetText(x.text)
	}
	if x.copy.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(x.text))})
		u.toasts.Add(u.tr.T("history.exportedClipboard"), kit.StateGood, gtx.Now)
		p.export = nil
		return
	}
	if x.download.Clicked(gtx) {
		ext, filter := "json", jsonFilter
		if x.format.Selected == formatCSV {
			ext, filter = "csv", csvFilter
		}
		u.saveExport(export{name: "snmp-history-" + time.Now().UTC().Format("2006-01-02") + "." + ext, filter: filter,
			data: []byte(x.text), saved: message{key: "history.downloaded"}})
		p.export = nil
	}
}

// historyExportDialog draws it.
func (u *ui) historyExportDialog(gtx C) {
	p := &u.history
	x := p.export
	th, tr := u.th, u.tr
	c := th.C
	opt := func(label string, w layout.Widget) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.TextLight, label).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(w),
			)
		})
	}
	th.Dialog(&x.dlg, tr.T("history.exportTitle")).Wide(760).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return kit.Flow(gtx, 20,
							func(gtx C) D {
								return layout.Flex{}.Layout(gtx, opt(tr.T("history.exportScope"), th.Segmented(&x.scope,
									tr.T("history.scopeAll"), tr.T("history.scopeFiltered"), tr.T("history.scopeSelected")).Layout))
							},
							func(gtx C) D {
								return layout.Flex{}.Layout(gtx, opt(tr.T("history.exportFormat"), th.Segmented(&x.format, "JSON", "CSV").Layout))
							},
						)
					}),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(unit.Dp(320)))
						return th.Field(&x.preview, "").Code().Rows(14).Layout(gtx)
					}),
				)
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&x.copy, kit.Primary, tr.T("history.copyClipboard")).Off(x.reading).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&x.download, kit.Primary, tr.T("history.downloadFile")).Off(x.reading).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&x.close, kit.Tertiary, tr.T("common.close")).Layout),
			)
		})
}
