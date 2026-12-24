package native

import (
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// The two comparisons of operations/ResultsComparison.svelte. Compare is the
// delta view: one row an OID, one column a target, and how far apart they
// are. Comparison is the matrix of a walk or a GETBULK, drawn in place of
// each target's answer, the rows whose values differ marked.

// How a row of the delta view compares.
const (
	compareIdentical = iota
	compareDifferent
	compareMissing
)

// comparison is the delta view of every target that answered.
type comparison struct {
	targets []string
	labels  []string
	rows    []compareRow
	version int
	table   kit.Table
	export  widget.Clickable
}

// compareRow is one OID across the targets.
type compareRow struct {
	oid, name string
	// values is each target's value as String(value) writes it, nil where
	// the target did not answer the OID.
	values []*string
	// delta and pct are how far apart the numbers are; has says there are
	// numbers to compare.
	delta, pct float64
	has        bool
	status     int
}

// compareNumber is a value read as a number, the whole of it: an address
// such as 10.0.0.1 is not the number 10, which parseFloat made of it, and
// two different addresses were then "identical".
func compareNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n)
	case string:
		if strings.TrimSpace(n) == "" {
			return 0, false
		}
	}
	return numberOf(v)
}

// compareItems is what a target answered: a walk's varbinds, or the one
// result.
func compareItems(r *snmp.BulkResult) []*snmp.Result {
	if vbs, ok := varbindsOf(r.Result); ok {
		if r.Result.Type != "GetResponse" {
			return vbs
		}
		// An OID of several in error is one the target did not answer.
		return slices.DeleteFunc(slices.Clone(vbs), func(vb *snmp.Result) bool { return vb.Type == "Error" })
	}
	if r.Result != nil {
		return []*snmp.Result{r.Result}
	}
	return nil
}

// buildComparison is buildEnhancedComparisonData: nil with fewer than two
// targets that answered, whole: what a walk that was cut did not reach would
// read as what the device has not.
func buildComparison(results []*snmp.BulkResult, info map[string]mib.OidInfo, labels map[string]string) *comparison {
	cmp := &comparison{}
	at := map[string]int{}
	for _, r := range results {
		if r == nil || r.Error != "" || r.Partial != "" {
			continue
		}
		if _, seen := at[r.Target]; !seen {
			at[r.Target] = len(cmp.targets)
			cmp.targets = append(cmp.targets, r.Target)
			cmp.labels = append(cmp.labels, cmpOr(labels[r.Target], r.Target))
		}
	}
	if len(cmp.targets) < 2 {
		return nil
	}
	raw := map[string][]any{}
	present := map[string][]bool{}
	var oids []string
	for _, r := range results {
		if r == nil || r.Error != "" || r.Partial != "" {
			continue
		}
		t := at[r.Target]
		for _, item := range compareItems(r) {
			if _, ok := raw[item.Oid]; !ok {
				oids = append(oids, item.Oid)
				raw[item.Oid] = make([]any, len(cmp.targets))
				present[item.Oid] = make([]bool, len(cmp.targets))
			}
			raw[item.Oid][t], present[item.Oid][t] = item.Value, true
		}
	}
	for _, oid := range oids {
		row := compareRow{oid: oid, name: info[oid].Name, values: make([]*string, len(cmp.targets))}
		numeric := true
		var nums []float64
		for t := range cmp.targets {
			if !present[oid][t] {
				continue
			}
			text := ""
			if v := raw[oid][t]; v != nil {
				text = rawText(v)
			}
			row.values[t] = &text
			if n, ok := compareNumber(raw[oid][t]); ok {
				nums = append(nums, n)
			} else {
				numeric = false
			}
		}
		if len(cmp.targets) == 2 {
			a, b := row.values[0], row.values[1]
			switch {
			case a == nil || b == nil:
				row.status = compareMissing
			case numeric && len(nums) == 2:
				row.delta, row.has = math.Abs(nums[0]-nums[1]), true
				row.pct = percentApart(row.delta, nums[0], nums[1])
				if row.delta != 0 {
					row.status = compareDifferent
				}
			case *a != *b:
				row.status = compareDifferent
			}
		} else {
			var values []string
			for _, v := range row.values {
				if v != nil {
					values = append(values, *v)
				}
			}
			switch {
			case len(values) < len(cmp.targets):
				row.status = compareMissing
			case slices.ContainsFunc(values, func(v string) bool { return v != values[0] }):
				row.status = compareDifferent
			}
			if numeric && len(nums) >= 2 {
				lo, hi := slices.Min(nums), slices.Max(nums)
				row.delta, row.has = hi-lo, true
				row.pct = percentApart(row.delta, lo, hi)
			}
		}
		cmp.rows = append(cmp.rows, row)
	}
	cmp.table.Sort = kit.TableSort{On: true}
	return cmp
}

// percentApart is the delta as a share of base, the first value or the
// lowest: 100% from nothing to something, 0 from nothing to nothing.
func percentApart(delta, base, other float64) float64 {
	switch {
	case base != 0:
		return delta / math.Abs(base) * 100
	case other != 0:
		return 100
	}
	return 0
}

// model is the delta view as a table: the OID, its name, each target, the
// delta and the share, the row washed in what the comparison found.
func (cmp *comparison) model(th *kit.Theme, tr *i18n.Catalog, a *anonymizer) kit.TableModel {
	nt := len(cmp.targets)
	cols := []kit.TableColumn{{Title: tr.T("common.oid"), Width: 200, Mono: true}, {Title: tr.T("common.name"), Width: 140}}
	for i, l := range cmp.labels {
		cols = append(cols, kit.TableColumn{Title: a.shownAs(cmp.targets[i], l), Width: 130, Grow: 1, Mono: true})
	}
	cols = append(cols, kit.TableColumn{Title: tr.T("results.delta"), Width: 80, Mono: true},
		kit.TableColumn{Title: tr.T("results.percentDiff"), Width: 80, Mono: true})
	text := func(r, col int) string {
		row := cmp.rows[r]
		switch {
		case col == 0:
			return row.oid
		case col == 1:
			return row.name
		case col < 2+nt:
			if v := row.values[col-2]; v != nil {
				return *v
			}
			return "—"
		case !row.has:
			return "—"
		case col == 2+nt:
			return strconv.FormatFloat(row.delta, 'f', 2, 64)
		}
		return strconv.FormatFloat(row.pct, 'f', 1, 64) + "%"
	}
	size := unit.Sp(th.TextSize - 1)
	return kit.TableModel{
		Columns: cols,
		Rows:    len(cmp.rows),
		Version: cmp.version,
		Key:     func(r int) any { return cmp.rows[r].oid },
		Text:    text,
		SortKey: func(r, col int) string {
			row := cmp.rows[r]
			switch {
			case col < 2+nt:
				return text(r, col)
			case !row.has:
				return "-1"
			case col == 2+nt:
				return strconv.FormatFloat(row.delta, 'f', 6, 64)
			}
			return strconv.FormatFloat(row.pct, 'f', 6, 64)
		},
		Cell: func(gtx C, r, col int) D {
			row := cmp.rows[r]
			switch {
			case col == 0:
				return th.Code(size, th.C.Accent, row.oid).Layout(gtx)
			case col == 1:
				return th.Label(size, th.C.Text, row.name).Layout(gtx)
			case col < 2+nt && row.values[col-2] == nil:
				return th.Code(size, th.C.Muted, "—").Layout(gtx)
			case col >= 2+nt:
				return layout.E.Layout(gtx, th.Code(size, th.C.Text, text(r, col)).Layout)
			}
			return th.Code(size, th.C.Text, text(r, col)).Layout(gtx)
		},
		// The stylesheet's -subtle colours are its status colours over the
		// page at a tenth or so; mixed here as they are mixed there, since
		// Gio blends a translucent fill in linear light, where a tenth of the
		// warning is a third of it to the eye.
		Tint: func(r int) (color.NRGBA, bool) {
			switch cmp.rows[r].status {
			case compareIdentical:
				return kit.Mix(th.C.Good, th.C.Bg, 0.08), true
			case compareDifferent:
				return kit.Mix(th.C.Warn, th.C.Bg, 0.1), true
			}
			return kit.Mix(th.C.Text, th.C.Bg, 0.05), true
		},
	}
}

// matrix is the matrix of a walk or a GETBULK across its targets.
type matrix struct {
	// targets are the targets that answered, labels as the list names them.
	targets []string
	labels  []string
	oids    []string
	names   []string
	// cells are the values as the results write them; present says which
	// target answered which OID; differ marks a row whose values are not
	// all the same, an OID a target did not answer included.
	cells   [][]string
	present [][]bool
	differ  []bool
	version int
	table   kit.Table
	export  widget.Clickable
}

// buildMatrix is buildComparisonData: nil unless it is a walk, a GETBULK or a
// GET of several OIDs that more than one target answered.
func buildMatrix(k int, results []*snmp.BulkResult, info map[string]mib.OidInfo, labels map[string]string, locale string) *matrix {
	if !severalIn(k, results) {
		return nil
	}
	mx := &matrix{}
	data := []map[string]any{}
	seen := map[string]bool{}
	for _, r := range results {
		if r == nil || r.Error != "" || r.Partial != "" {
			continue
		}
		if _, ok := varbindsOf(r.Result); !ok {
			continue
		}
		vbs := compareItems(r)
		values := map[string]any{}
		for _, vb := range vbs {
			values[vb.Oid] = vb.Value
			if !seen[vb.Oid] {
				seen[vb.Oid] = true
				mx.oids = append(mx.oids, vb.Oid)
			}
		}
		data = append(data, values)
		mx.targets = append(mx.targets, r.Target)
		mx.labels = append(mx.labels, cmpOr(labels[r.Target], r.Target))
	}
	if len(data) < 2 {
		return nil
	}
	slices.SortFunc(mx.oids, kit.NaturalCompare)
	for _, oid := range mx.oids {
		mx.names = append(mx.names, info[oid].Name)
		cells, present := make([]string, len(data)), make([]bool, len(data))
		differ := false
		for t, values := range data {
			v, ok := values[oid]
			present[t] = ok
			if ok {
				cells[t] = valueText(v, info[oid], "", locale)
			}
			_, firstOK := data[0][oid]
			differ = differ || ok != firstOK || (ok && rawText(v) != rawText(data[0][oid]))
		}
		mx.cells, mx.present, mx.differ = append(mx.cells, cells), append(mx.present, present), append(mx.differ, differ)
	}
	return mx
}

// model is the matrix as a table: the OID, its name, each target; a row
// that differs washed in the warning's colour and its values in it.
func (mx *matrix) model(th *kit.Theme, tr *i18n.Catalog, a *anonymizer) kit.TableModel {
	cols := []kit.TableColumn{{Title: tr.T("common.oid"), Width: 200, Mono: true}, {Title: tr.T("common.name"), Width: 140}}
	for i, l := range mx.labels {
		cols = append(cols, kit.TableColumn{Title: a.shownAs(mx.targets[i], l), Width: 130, Grow: 1, Mono: true})
	}
	text := func(r, col int) string {
		switch col {
		case 0:
			return mx.oids[r]
		case 1:
			return mx.names[r]
		}
		if !mx.present[r][col-2] {
			return "-"
		}
		return mx.cells[r][col-2]
	}
	size := unit.Sp(th.TextSize - 1)
	return kit.TableModel{
		Columns: cols,
		Rows:    len(mx.oids),
		Version: mx.version,
		Key:     func(r int) any { return mx.oids[r] },
		Text:    text,
		Cell: func(gtx C, r, col int) D {
			switch {
			case col == 0:
				return th.Code(size, th.C.Accent, mx.oids[r]).Layout(gtx)
			case col == 1:
				return th.Label(size, th.C.Text, mx.names[r]).Layout(gtx)
			case !mx.present[r][col-2]:
				return th.Code(size, th.C.Muted, "-").Layout(gtx)
			case mx.differ[r]:
				return th.Code(size, th.C.Warn, text(r, col)).Medium().Layout(gtx)
			}
			return th.Code(size, th.C.Text, text(r, col)).Layout(gtx)
		},
		Tint: func(r int) (color.NRGBA, bool) {
			return kit.Mix(th.C.Warn, th.C.Bg, 0.1), mx.differ[r]
		},
	}
}

// boundedTable is a table as tall as its rows, up to most: past that, it
// scrolls.
func boundedTable(gtx C, t kit.TableStyle, rows int, most unit.Dp) D {
	h := min(gtx.Dp(28)+rows*gtx.Dp(29)+gtx.Dp(2), gtx.Dp(most))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	return t.Layout(gtx)
}

// compareView is .comparison-section: its title and the delta view.
func (u *ui) compareView(gtx C, cmp *comparison) D {
	th, tr := u.th, u.tr
	m := cmp.model(th, tr, &u.anon)
	return u.rows(gtx, 8,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(15, th.C.Text, tr.T("results.compareTitle")+" ("+strconv.Itoa(len(cmp.rows))+" OIDs)").Bold().Layout),
				layout.Rigid(th.Button(&cmp.export, kit.Secondary, tr.T("results.exportComparison")).Smaller().Layout),
			)
		},
		func(gtx C) D { return boundedTable(gtx, th.Table(&cmp.table, m), len(cmp.rows), 500) },
	)
}

// matrixView is .comparison-view: the matrix and what it holds.
func (u *ui) matrixView(gtx C, mx *matrix) D {
	th, tr := u.th, u.tr
	m := mx.model(th, tr, &u.anon)
	return u.rows(gtx, 8,
		func(gtx C) D { return boundedTable(gtx, th.Table(&mx.table, m), len(mx.oids), 500) },
		func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return th.Label(13, th.C.Muted, tr.T("results.compInfo", "oids", len(mx.oids), "targets", len(mx.labels))).Aligned(text.Middle).Layout(gtx)
		},
		func(gtx C) D {
			return layout.E.Layout(gtx, th.Button(&mx.export, kit.Tertiary, tr.T("results.compCsv")).Smaller().Layout)
		},
	)
}

// resultsHeader is .results-header: the title, then the comparisons the
// results allow, each on or off, then the exports.
func (u *ui) resultsHeader(gtx C) D {
	o := &u.ops
	th, tr := u.th, u.tr
	var toggles []func(C) D
	if o.shown.mx != nil {
		toggles = append(toggles, th.Button(&o.matrixBtn, kit.Secondary, tr.T("results.comparison")).Smaller().On(o.matrixOn).Layout)
	}
	if o.shown.cmp != nil {
		toggles = append(toggles, th.Button(&o.compareBtn, kit.Secondary, tr.T("results.compare")).Smaller().On(o.compareOn).Layout)
	}
	toggles = append(toggles, u.opExportButtons()...)
	if o.shown.refreshable() {
		toggles = append(toggles, u.refreshView)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, th.Label(15, th.C.Text, tr.T("results.title")).Bold().Layout),
		layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 6, toggles...) }),
	)
}

// compareUpdate reads the toggles and the comparisons' tables.
func (u *ui) compareUpdate(gtx C) {
	o := &u.ops
	if o.matrixBtn.Clicked(gtx) {
		o.matrixOn = !o.matrixOn
	}
	if o.compareBtn.Clicked(gtx) {
		o.compareOn = !o.compareOn
	}
	read := func(t *kit.Table, m kit.TableModel, what string) {
		for _, ev := range t.Update(gtx) {
			if ev.Kind == kit.TableKey && ev.Name == "C" {
				u.copyAs(gtx, t.Copy(m), what)
			}
		}
	}
	if c := o.shown.cmp; c != nil && o.compareOn {
		read(&c.table, c.model(u.th, u.tr, &u.anon), u.tr.T("results.compareTitle"))
		if c.export.Clicked(gtx) {
			u.saveExport(export{name: "comparison.csv", filter: csvFilter, data: []byte(c.csv()),
				saved: message{key: "results.exportedComparison"}})
		}
	}
	if mx := o.shown.mx; mx != nil && o.matrixOn {
		read(&mx.table, mx.model(u.th, u.tr, &u.anon), u.tr.T("results.comparison"))
		if mx.export.Clicked(gtx) {
			u.saveExport(export{name: "snmp-comparison-" + fileStamp(time.Now()) + ".csv", filter: csvFilter,
				data: []byte(mx.csv()), saved: message{key: "results.exportedComparison"}})
		}
	}
}

// shownRows are the rows a table shows, in its order; every row in its own
// before it is first drawn.
func shownRows(t *kit.Table, n int) []int {
	if rows := t.Rows(); rows != nil {
		return rows
	}
	rows := make([]int, n)
	for i := range rows {
		rows[i] = i
	}
	return rows
}

// compareStatus names a row's status as the webview's CSV writes it.
var compareStatus = [...]string{compareIdentical: "identical", compareDifferent: "different", compareMissing: "missing"}

// csv is exportEnhancedComparisonCSV: the rows in the order shown, each
// target's value as it was read, the delta to two places and the share to
// one.
func (cmp *comparison) csv() string {
	head := append([]string{"OID", "Name"}, cmp.targets...)
	lines := []string{csvRow(append(head, "Delta", "% Diff", "Status")...)}
	for _, r := range shownRows(&cmp.table, len(cmp.rows)) {
		row := cmp.rows[r]
		cells := []string{csvCell(row.oid), csvCell(row.name)}
		for _, v := range row.values {
			if v == nil {
				cells = append(cells, "")
			} else {
				cells = append(cells, csvCell(*v))
			}
		}
		delta, pct := "", ""
		if row.has {
			delta = strconv.FormatFloat(row.delta, 'f', 2, 64)
			pct = strconv.FormatFloat(row.pct, 'f', 1, 64) + "%"
		}
		lines = append(lines, strings.Join(append(cells, delta, pct, compareStatus[row.status]), ","))
	}
	return strings.Join(lines, "\n")
}

// csv is exportComparisonCSV: an OID a line, each target's value as the
// results show it, empty where it did not answer.
func (mx *matrix) csv() string {
	lines := []string{csvRow(append([]string{"OID", "Name"}, mx.targets...)...)}
	for _, r := range shownRows(&mx.table, len(mx.oids)) {
		cells := []string{mx.oids[r], mx.names[r]}
		for t := range mx.targets {
			if mx.present[r][t] {
				cells = append(cells, mx.cells[r][t])
			} else {
				cells = append(cells, "")
			}
		}
		lines = append(lines, csvRow(cells...))
	}
	return strings.Join(lines, "\n")
}
