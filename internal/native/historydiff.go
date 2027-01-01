package native

import (
	"encoding/json"
	"fmt"
	"image/color"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// diffRow is one OID of DiffModal.svelte's table.
type diffRow struct {
	oid, a, b string
	status    string // added, removed, modified, identical
	// shownA and shownB are the values as they are drawn.
	shownA, shownB string
}

// historyDiff is DiffModal.svelte: two walks, OID by OID.
type historyDiff struct {
	a, b *histEntry
	rows []diffRow
	// cut says one of the two is a walk that did not reach its end.
	cut       bool
	identical widget.Bool
	table     kit.Table
	dlg       kit.Dialog
	done      widget.Clickable
	export    widget.Clickable
}

// diffValue is how DiffModal compares a value: a string as it is, anything
// else as JSON writes it.
func diffValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}

// oidMap is buildOidMap: every varbind an entry's targets answered, by OID,
// the last target's where two answered one.
func oidMap(rs []*snmp.BulkResult) map[string]*snmp.Result {
	m := map[string]*snmp.Result{}
	for _, r := range rs {
		if r == nil || r.Error != "" || r.Result == nil {
			continue
		}
		if vbs, ok := varbindsOf(r.Result); ok {
			for _, vb := range vbs {
				m[vb.Oid] = vb
			}
			continue
		}
		m[r.Result.Oid] = r.Result
	}
	return m
}

// diffRows compares two maps, in the OIDs' numeric order.
func diffRows(a, b map[string]*snmp.Result) []diffRow {
	seen := map[string]bool{}
	var oids []string
	for _, m := range []map[string]*snmp.Result{a, b} {
		for o := range m {
			if !seen[o] {
				seen[o] = true
				oids = append(oids, o)
			}
		}
	}
	sort.Slice(oids, func(i, j int) bool { return oidLess(oids[i], oids[j]) })
	rows := make([]diffRow, 0, len(oids))
	for _, o := range oids {
		va, inA := a[o]
		vb, inB := b[o]
		r := diffRow{oid: o}
		if inA {
			r.a = diffValue(va.Value)
		}
		if inB {
			r.b = diffValue(vb.Value)
		}
		switch {
		case inA && inB && r.a == r.b:
			r.status = "identical"
		case inA && inB:
			r.status = "modified"
		case inA:
			r.status = "removed"
		default:
			r.status = "added"
		}
		rows = append(rows, r)
	}
	return rows
}

// oidLess orders two OIDs arc by arc, as numbers, a shorter one first
// where one continues the other.
func oidLess(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "."), "."), strings.Split(strings.TrimPrefix(b, "."), ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		na, nb := int64(-1), int64(-1)
		if i < len(pa) {
			na, _ = strconv.ParseInt(pa[i], 10, 64)
		}
		if i < len(pb) {
			nb, _ = strconv.ParseInt(pb[i], 10, 64)
		}
		if na != nb {
			return na < nb
		}
	}
	return false
}

func newHistoryDiff(a, b *histEntry, resolve func([]string) map[string]mib.OidInfo, locale string) *historyDiff {
	ra, rb := resultsOf(a.raw), resultsOf(b.raw)
	ma, mb := oidMap(ra), oidMap(rb)
	d := &historyDiff{a: a, b: b, rows: diffRows(ma, mb), cut: app.Ran{Results: slices.Concat(ra, rb)}.Cut()}
	oids := make([]string, len(d.rows))
	for i, r := range d.rows {
		oids[i] = r.oid
	}
	info := resolve(oids)
	for i := range d.rows {
		r := &d.rows[i]
		if x := ma[r.oid]; x != nil && x.Value != nil {
			r.shownA = resultText(x, info[r.oid], locale)
		}
		if x := mb[r.oid]; x != nil && x.Value != nil {
			r.shownB = resultText(x, info[r.oid], locale)
		}
	}
	return d
}

// visible are the rows shown: the identical ones only when asked for.
func (d *historyDiff) visible() []diffRow {
	if d.identical.Value {
		return d.rows
	}
	var out []diffRow
	for _, r := range d.rows {
		if r.status != "identical" {
			out = append(out, r)
		}
	}
	return out
}

// count is how many rows have a status.
func (d *historyDiff) count(status string) int {
	n := 0
	for _, r := range d.rows {
		if r.status == status {
			n++
		}
	}
	return n
}

// diffUpdate reads the dialog.
func (u *ui) diffUpdate(gtx C) {
	p := &u.history
	d := p.diff
	if d.dlg.Dismissed(gtx) || d.done.Clicked(gtx) {
		p.diff = nil
		return
	}
	d.identical.Update(gtx)
	if d.export.Clicked(gtx) {
		u.saveExport(export{name: "snmp-diff-" + fileStamp(time.Now()) + ".csv", filter: csvFilter,
			data: []byte(diffCSV(d.visible())), saved: message{key: "results.exportedComparison"}})
	}
	for _, ev := range d.table.Update(gtx) {
		if ev.Kind == kit.TableKey && ev.Name == "C" {
			u.copyAs(gtx, d.table.Copy(u.diffModel(d, d.visible())), u.tr.T("diff.title"))
		}
	}
}

// diffMarks are the status column's: what changed, at a glance.
var diffMarks = map[string]string{"added": "+", "removed": "-", "modified": "~", "identical": "="}

// diffModel is the table of the rows shown, each washed in what happened
// to it.
func (u *ui) diffModel(d *historyDiff, rows []diffRow) kit.TableModel {
	tr := u.tr
	c := u.th.C
	return kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("diff.statusHeader"), Width: 70},
			{Title: tr.T("diff.oidHeader"), Width: 260, Mono: true},
			{Title: tr.T("diff.valueAHeader"), Width: 220, Grow: 1, Mono: true},
			{Title: tr.T("diff.valueBHeader"), Width: 220, Grow: 1, Mono: true},
		},
		Rows: len(rows),
		Key:  func(i int) any { return rows[i].oid },
		Text: func(i, col int) string {
			r := rows[i]
			return [4]string{diffMarks[r.status], r.oid, cmpOr(r.shownA, "-"), cmpOr(r.shownB, "-")}[col]
		},
		SortKey: func(i, col int) string {
			r := rows[i]
			return [4]string{r.status, r.oid, r.a, r.b}[col]
		},
		Tint: func(i int) (color.NRGBA, bool) {
			switch rows[i].status {
			case "added":
				return kit.Mix(c.Good, c.Card, 0.12), true
			case "removed":
				return kit.Mix(c.Bad, c.Card, 0.12), true
			case "modified":
				return kit.Mix(c.Warn, c.Card, 0.12), true
			}
			return color.NRGBA{}, false
		},
	}
}

// entryLabel is formatLabel: the operation, the OID and the time.
func entryLabel(e *histEntry) string {
	at := e.ts
	if t, err := time.Parse(time.RFC3339Nano, e.ts); err == nil {
		at = t.Local().Format("15:04:05")
	}
	return e.op + " " + e.oid + " @ " + at
}

// diffDialog draws the comparison.
func (u *ui) diffDialog(gtx C) {
	d := u.history.diff
	th, tr := u.th, u.tr
	c := th.C
	rows := d.visible()
	th.Dialog(&d.dlg, tr.T("diff.title")).Wide(900).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				stat := func(key string, n int, col color.NRGBA) func(C) D {
					return th.Label(13, col, tr.T(key, "count", n)).Bold().Layout
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Code(12, c.Accent, "A: "+entryLabel(d.a)).Layout),
					layout.Rigid(layout.Spacer{Height: 4}.Layout),
					layout.Rigid(th.Code(12, c.Warn, "B: "+entryLabel(d.b)).Layout),
					layout.Rigid(func(gtx C) D {
						if !d.cut {
							return D{}
						}
						return layout.Inset{Top: 8}.Layout(gtx, th.Label(13, c.Warn, tr.T("native.operations.cutCompared")).Wrapped(3).Layout)
					}),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								dims := kit.Flow(gtx, 16,
									stat("diff.added", d.count("added"), c.Good),
									stat("diff.removed", d.count("removed"), c.Bad),
									stat("diff.modified", d.count("modified"), c.Warn),
									stat("diff.identical", d.count("identical"), c.Muted))
								dims.Size.X = gtx.Constraints.Max.X
								return dims
							}),
							layout.Rigid(th.Checkbox(&d.identical, tr.T("diff.showIdentical")).Layout),
						)
					}),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Flexed(1, th.Table(&d.table, u.diffModel(d, rows)).Layout),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("diff.rowsShown", "visible", len(rows), "total", len(d.rows))).Layout),
				)
			})
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(th.Button(&d.export, kit.Tertiary, tr.T("diff.exportCsv")).Layout),
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&d.done, kit.Tertiary, tr.T("common.close")).Layout),
			)
		})
}

// diffCSV is exportDiffCSV: the rows shown, each value as it was compared.
func diffCSV(rows []diffRow) string {
	lines := []string{"Status,OID,Value A,Value B"}
	for _, r := range rows {
		lines = append(lines, r.status+","+csvRow(r.oid, r.a, r.b))
	}
	return strings.Join(lines, "\n")
}
