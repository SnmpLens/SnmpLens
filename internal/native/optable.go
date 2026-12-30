package native

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// A walk of a conceptual table, drawn as the table (ResultsDisplay.svelte's
// table view, operations/tableRows.js): one row per instance, its INDEX
// decoded in Go into the values it is made of, one column per column of the
// table; sorted, searched and transposed by the kit's table. A table with a
// RowStatus column has rows created and destroyed, one target at a time.

// tableTransposedKey is the webview's document saying whether a table is
// drawn transposed: the two windows keep one choice.
const tableTransposedKey = "snmplens_table_transposed"

// opTable is the conceptual table a walk is of.
type opTable struct {
	info *mib.TableInfo
	// usable says the index is drawn decoded, one column per INDEX object:
	// the table declares one, and some instance decoded.
	usable bool
	// widest is the longest text of each column, in characters, over every
	// target: their tables line up under one another.
	widest []int
}

// conceptRow is one instance of the table, as one target answered it.
type conceptRow struct {
	instance string
	// parts is the instance decoded, nil when it did not decode; err says
	// why.
	parts []mib.IndexValue
	err   string
	cells map[string]conceptCell
}

// conceptCell is one varbind of the walk, under its column.
type conceptCell struct {
	oid, value, raw, typ string
}

// tableNode is the node whose table the walk is of, as effectiveTableNode
// finds it: the node the fields came from when it is a table or a row, else,
// for a WALK, the table the first varbind answered belongs to.
func tableNode(n *mib.Node, shown *opShown) string {
	if n != nil && (n.MibType == "Table" || n.MibType == "Row") {
		return n.Oid
	}
	if shown.kind != opWalk {
		return ""
	}
	for _, c := range shown.cards {
		if c.walk && c.res.Result.Type == "WalkResponse" && len(c.walked) > 0 {
			return c.walked[0].oid
		}
	}
	return ""
}

// columnAlone is info with the one column asked is, or is under, and info
// itself when asked is more than a column: the rest of the table was not read,
// and would be drawn empty. Nor is a row created or destroyed from there.
func columnAlone(info *mib.TableInfo, asked string) *mib.TableInfo {
	asked = strings.TrimPrefix(asked, ".")
	for _, col := range info.Columns {
		oid := strings.TrimPrefix(col.Oid, ".")
		if asked == oid || strings.HasPrefix(asked, oid+".") {
			one := *info
			one.Columns, one.RowStatusOid = []mib.TableColumn{col}, ""
			return &one
		}
	}
	return info
}

// pivot is buildTableData: each varbind under the first column whose OID
// prefixes it, the rows by instance in the order the walk met them.
func pivot(walked []walkRow, columns []mib.TableColumn) []conceptRow {
	var rows []conceptRow
	at := map[string]int{}
	for _, w := range walked {
		oid := strings.TrimPrefix(w.oid, ".")
		for _, col := range columns {
			inst, ok := strings.CutPrefix(oid, strings.TrimPrefix(col.Oid, ".")+".")
			if !ok {
				continue
			}
			i, seen := at[inst]
			if !seen {
				i = len(rows)
				at[inst] = i
				rows = append(rows, conceptRow{instance: inst, cells: map[string]conceptCell{}})
			}
			rows[i].cells[col.Oid] = conceptCell{oid: w.oid, value: w.value, raw: w.raw, typ: w.typ}
			break
		}
	}
	return rows
}

// conceptTable finds the table the walk is of and pivots every target's
// varbinds into it, the instances of all of them decoded at once: two
// switches rarely number their interfaces alike. Nil when the walk is of no
// table the loaded MIBs describe. asked is the OID walked, "" for no matter:
// one column's is drawn as the index and that column.
func conceptTable(src operationSource, n *mib.Node, asked string, shown *opShown) *opTable {
	oid := tableNode(n, shown)
	if oid == "" {
		return nil
	}
	info, err := src.MibTable(strings.TrimPrefix(oid, "."))
	if err != nil || info == nil || len(info.Columns) == 0 {
		return nil
	}
	info = columnAlone(info, asked)
	var instances []string
	seen := map[string]bool{}
	for _, c := range shown.cards {
		if !c.walk {
			continue
		}
		c.rows = pivot(c.walked, info.Columns)
		for _, r := range c.rows {
			if !seen[r.instance] {
				seen[r.instance] = true
				instances = append(instances, r.instance)
			}
		}
	}
	t := &opTable{info: info}
	decoded := map[string]mib.DecodedIndex{}
	if len(instances) > 0 {
		for _, d := range src.MibDecodeIndexes(info.Oid, instances) {
			decoded[d.Raw] = d
			t.usable = t.usable || (d.Error == "" && len(d.Parts) > 0)
		}
	}
	t.usable = t.usable && len(info.Index) > 0
	for _, c := range shown.cards {
		for i := range c.rows {
			r := &c.rows[i]
			if d, ok := decoded[r.instance]; ok {
				r.err = d.Error
				if t.usable && d.Error == "" && len(d.Parts) > 0 {
					r.parts = d.Parts
				}
			}
		}
	}
	t.measure(shown.cards)
	return t
}

// measure finds the longest text of each column, once: a frame reads what it
// found.
func (t *opTable) measure(cards []*resultCard) {
	ni := len(t.indexTitles(""))
	t.widest = make([]int, ni+len(t.info.Columns))
	for _, c := range cards {
		for _, r := range c.rows {
			for i := range ni {
				t.widest[i] = max(t.widest[i], utf8.RuneCountInString(t.indexText(r, i)))
			}
			for i, col := range t.info.Columns {
				t.widest[ni+i] = max(t.widest[ni+i], utf8.RuneCountInString(r.cells[col.Oid].value))
			}
		}
	}
}

// noNarrower keeps the columns at least as wide as those of the table read
// before: one read again by itself would have them come and go with a digit.
func (t *opTable) noNarrower(was *opTable) {
	if was == nil || len(was.widest) != len(t.widest) {
		return
	}
	for i, w := range was.widest {
		t.widest[i] = max(t.widest[i], w)
	}
}

// fitted is how wide a monospace column of the results is drawn: its longest
// text or its title, whichever is wider, up to a bound past which the text is
// cut, or one description would push every other column off the screen.
func fitted(th *kit.Theme, title string, longest int) unit.Dp {
	const (
		padding = 16 + 2 // both sides of a cell, and what rounding takes
		chevron = 16     // which way a sorted column is sorted
		widest  = 320
	)
	// Every character of the monospace is 0.6 of its size; the title, two
	// points under the body's size in Inter's SemiBold, about as much more.
	cell := float32(longest) * 0.6 * (th.TextSize - 1)
	head := float32(utf8.RuneCountInString(title))*0.62*(th.TextSize-2) + chevron
	return unit.Dp(min(max(cell, head)+padding, widest))
}

// indexTitles are the index's columns: the INDEX objects once decoded, else
// one column for the instance.
func (t *opTable) indexTitles(index string) []string {
	if !t.usable {
		return []string{index}
	}
	out := make([]string, len(t.info.Index))
	for i, p := range t.info.Index {
		out[i] = p.Name
	}
	return out
}

// indexText is index column i of row r as tableGrid writes it: a part, or
// the raw instance in the first column of a row that did not decode.
func (t *opTable) indexText(r conceptRow, i int) string {
	switch {
	case !t.usable:
		return r.instance
	case r.parts != nil && i < len(r.parts):
		return r.parts[i].Display
	case r.parts == nil && i == 0:
		return r.instance
	}
	return ""
}

// conceptModel is the card's table: the index, then each column of the
// table, a value as the results write it. A missing cell is empty, drawn
// "-"; the index sorts by its numbers where it has them, a value by what was
// read rather than what is shown.
func (u *ui) conceptModel(c *resultCard, t *opTable) kit.TableModel {
	th := u.th
	idx := t.indexTitles(u.tr.T("results.index"))
	ni := len(idx)
	cols := make([]kit.TableColumn, 0, ni+len(t.info.Columns))
	for i, name := range idx {
		cols = append(cols, kit.TableColumn{Title: name, Width: fitted(th, name, t.widest[i]), Mono: true})
	}
	for i, col := range t.info.Columns {
		cols = append(cols, kit.TableColumn{Title: col.Name, Width: fitted(th, col.Name, t.widest[ni+i]), Grow: 1, Mono: true})
	}
	text := func(r, col int) string {
		row := c.rows[r]
		if col < ni {
			return t.indexText(row, col)
		}
		return row.cells[t.info.Columns[col-ni].Oid].value
	}
	return kit.TableModel{
		Columns: cols,
		Rows:    len(c.rows),
		Version: c.version,
		Key:     func(r int) any { return c.rows[r].instance },
		Text:    text,
		SortKey: func(r, col int) string {
			row := c.rows[r]
			if col >= ni {
				return row.cells[t.info.Columns[col-ni].Oid].raw
			}
			if row.parts != nil && col < len(row.parts) && row.parts[col].Numeric {
				return strconv.FormatFloat(row.parts[col].Sort, 'f', -1, 64)
			}
			return text(r, col)
		},
		// What filterTableRows finds that the cells do not show.
		Also: func(r int) []string {
			row := c.rows[r]
			also := []string{row.instance, row.err}
			for _, p := range row.parts {
				also = append(also, p.Name)
			}
			for _, col := range t.info.Columns {
				if cell, ok := row.cells[col.Oid]; ok {
					also = append(also, col.Name, cell.oid, cell.raw)
				}
			}
			return also
		},
		Cell: func(gtx C, r, col int) D {
			size := unit.Sp(th.TextSize - 1)
			row := c.rows[r]
			if col < ni {
				if t.usable && row.parts == nil {
					return th.Code(size, th.C.Muted, t.indexText(row, col)).Layout(gtx)
				}
				return th.Code(size, th.C.Accent, t.indexText(row, col)).Medium().Layout(gtx)
			}
			cell, ok := row.cells[t.info.Columns[col-ni].Oid]
			if !ok {
				return th.Code(size, th.C.Muted, "-").Layout(gtx)
			}
			return u.marked(gtx, c.changed[cell.oid], th.Code(size, th.C.Text, cell.value).Layout)
		},
	}
}

// writable says rows of the table can be created and destroyed: it has a
// RowStatus, and there is a device behind it.
func (s *opShown) writable() bool { return s.file == "" && s.table.info.RowStatusOid != "" }

// mayWriteRows says that whoever is here may do it.
func (u *ui) mayWriteRows() bool { return u.ops.shown.writable() && u.team.now.MayWrite() }

// cellAt is the varbind under column col of row r, and whether there is one.
func (t *opTable) cellAt(c *resultCard, r, col int) (conceptCell, bool) {
	ni := len(t.indexTitles(""))
	if r < 0 || r >= len(c.rows) || col < ni || col-ni >= len(t.info.Columns) {
		return conceptCell{}, false
	}
	cell, ok := c.rows[r].cells[t.info.Columns[col-ni].Oid]
	return cell, ok
}

// columnName is the title of column col.
func (t *opTable) columnName(col int, index string) string {
	idx := t.indexTitles(index)
	if col < len(idx) {
		return idx[max(col, 0)]
	}
	return t.info.Columns[col-len(idx)].Name
}

// rowText is a row as Copy row writes it: the raw instance, then each column
// as shown, tab-separated.
func (t *opTable) rowText(r conceptRow) string {
	cells := []string{r.instance}
	for _, col := range t.info.Columns {
		cells = append(cells, r.cells[col.Oid].value)
	}
	return strings.Join(cells, "\t")
}

// cellMenuItems is a table cell's menu: the copies, and with a RowStatus
// column the destruction of the row.
func (u *ui) cellMenuItems(hasCell, rowStatus bool) []kit.MenuItem {
	tr := u.tr
	items := []kit.MenuItem{
		{Label: tr.T("native.operations.addToGet"), Icon: "plus", Off: !hasCell},
		{Line: true},
		{Label: tr.T("common.copyValue"), Icon: "copy", Off: !hasCell},
		{Label: tr.T("common.copyOid"), Icon: "route", Off: !hasCell},
		{Label: tr.T("results.copyOidValue"), Icon: "copy", Off: !hasCell},
		{Line: true},
		{Label: tr.T("results.copyRow"), Icon: "table"},
		{Label: tr.T("results.copyIndex"), Icon: "copy"},
		{Label: tr.T("results.copyColumn"), Icon: "columns-3"},
	}
	if rowStatus {
		items = append(items, kit.MenuItem{Line: true}, kit.MenuItem{Label: tr.T("results.deleteRow"), Icon: "trash-2"})
	}
	return items
}

// The menu's actions, by their place in cellMenuItems.
const (
	cellAddToGet     = 0
	cellCopyValue    = 2
	cellCopyOID      = 3
	cellCopyOIDValue = 4
	cellCopyRow      = 6
	cellCopyIndex    = 7
	cellCopyColumn   = 8
	cellDeleteRow    = 10
)

// cellAsk is the cell the menu was opened on.
type cellAsk struct{ card, row, col int }

// rowWrite is a row about to be written: created through newRowForm, or
// destroyed once confirmed.
type rowWrite struct {
	target string
	// instance is the row destroyed.
	instance string
}

// newRowForm is the dialog creating a row: one field per INDEX object, one
// per writable column, and the RowStatus asked for.
type newRowForm struct {
	target  string
	index   []widget.Editor
	columns []mib.TableColumn
	values  []widget.Editor
	enums   []kit.Select
	status  kit.Select
	err     string
	busy    bool
	dlg     kit.Dialog
	cancel  widget.Clickable
	create  widget.Clickable
	list    widget.List
}

// enumOptions are a column's enumeration as the dialog offers it: the
// names in order, as encoding/json hands them to the webview, and the
// numbers they stand for.
func enumOptions(col mib.TableColumn) (labels []string, values []int64) {
	names := make([]string, 0, len(col.EnumValues))
	for n := range col.EnumValues {
		names = append(names, n)
	}
	slices.Sort(names)
	labels = []string{"—"}
	for _, n := range names {
		labels = append(labels, n+" ("+strconv.FormatInt(col.EnumValues[n], 10)+")")
		values = append(values, col.EnumValues[n])
	}
	return labels, values
}

// startNewRow opens the dialog for a row of the table on target.
func (u *ui) startNewRow(t *opTable, target string) {
	f := &newRowForm{target: target, index: make([]widget.Editor, len(t.info.Index))}
	for i := range f.index {
		single(&f.index[i], "")
	}
	for _, col := range t.info.Columns {
		if col.Writable && !col.IsIndex && col.Oid != t.info.RowStatusOid {
			f.columns = append(f.columns, col)
		}
	}
	f.values = make([]widget.Editor, len(f.columns))
	f.enums = make([]kit.Select, len(f.columns))
	for i := range f.values {
		single(&f.values[i], "")
	}
	u.ops.newRow = f
}

// rowVarbinds is buildRowVarbinds: every column given a value, by its wire
// type, then the RowStatus last; the index is carried by the instance.
func rowVarbinds(info *mib.TableInfo, instance string, values map[string]string, status int) []snmp.SetVar {
	var vars []snmp.SetVar
	for _, col := range info.Columns {
		if col.IsIndex || col.Oid == info.RowStatusOid {
			continue
		}
		v := values[col.Oid]
		if v == "" {
			continue
		}
		vars = append(vars, snmp.SetVar{Oid: col.Oid + "." + instance, Value: v, Type: cmpOr(col.WireType, col.Syntax)})
	}
	return append(vars, snmp.SetVar{Oid: info.RowStatusOid + "." + instance, Value: strconv.Itoa(status), Type: "RowStatus"})
}

// newRowValues is what the dialog's columns say, by OID.
func (f *newRowForm) newRowValues() map[string]string {
	out := map[string]string{}
	for i, col := range f.columns {
		if col.EnumValues != nil {
			if _, values := enumOptions(col); f.enums[i].Selected > 0 {
				out[col.Oid] = strconv.FormatInt(values[f.enums[i].Selected-1], 10)
			}
			continue
		}
		out[col.Oid] = f.values[i].Text()
	}
	return out
}

// submitNewRow encodes the index in Go, then writes the row and closes the
// dialog; an index that does not encode is said in it.
func (u *ui) submitNewRow(t *opTable) {
	f := u.ops.newRow
	if f == nil || f.busy {
		return
	}
	f.busy, f.err = true, ""
	values := make([]string, len(f.index))
	for i := range f.index {
		values[i] = f.index[i].Text()
	}
	columns, status := f.newRowValues(), []int{4, 5}[max(0, min(1, f.status.Selected))]
	src := u.app
	go func() {
		instance, err := src.MibEncodeIndex(t.info.Oid, values)
		u.m.post(func() {
			f.busy = false
			if err != nil {
				f.err = u.reason(err)
				return
			}
			if u.ops.newRow == f {
				u.ops.newRow = nil
			}
			label := t.info.Name + " [" + strings.Join(values, ", ") + "]"
			u.writeRow(f.target, rowVarbinds(t.info, instance, columns, status), label, false)
		})
	}()
}

// writeRow sends a row's varbinds to its target alone, says how it went,
// and walks again what was walked once it worked.
func (u *ui) writeRow(target string, vars []snmp.SetVar, label string, destroy bool) {
	o := &u.ops
	if o.busy {
		return
	}
	o.busy = true
	src := u.app
	again := -1
	if o.shown != nil && (o.shown.kind == opWalk || o.shown.kind == opGetBulk) {
		again = o.shown.kind
	}
	go func() {
		res, err := src.WriteRow(target, vars)
		ok := false
		switch {
		case err != nil:
			u.failed(err)
		case res.Error != "":
			u.m.tell(message{key: "results.rowWriteFailed", args: []any{"label", label, "error", res.Error}}, kit.StateBad)
		default:
			ok = true
			key := "results.rowCreated"
			if destroy {
				key = "results.rowDestroyed"
			}
			u.m.tell(message{key: key, args: []any{"label", label}}, kit.StateGood)
		}
		u.m.post(func() {
			o.busy = false
			switch {
			case !ok:
			case o.shown != nil && o.shown.refresh.period > 0:
				// It reads itself again: now, and not in a while.
				o.shown.refresh.next = time.Time{}
			case again >= 0:
				u.send(again, u.operation(again))
			}
		})
	}()
}

// tableUpdate reads a card's table view: its toggles, the new row, the
// table's own events.
func (u *ui) tableUpdate(gtx C, ci int, c *resultCard) {
	o := &u.ops
	t := o.shown.table
	if c.rawBtn.Clicked(gtx) {
		o.shown.tableView, o.raw = false, true
	}
	if c.tableBtn.Clicked(gtx) {
		o.shown.tableView, o.raw = true, false
		for _, c := range o.shown.cards {
			c.ctable.Sort = kit.TableSort{}
		}
	}
	if c.transposeBtn.Clicked(gtx) {
		u.setTransposed(!o.transposed)
	}
	if !o.shown.tableView {
		return
	}
	if c.newRowBtn.Clicked(gtx) && u.mayWriteRows() {
		u.startNewRow(t, c.res.Target)
	}
	m := u.conceptModel(c, t)
	for _, ev := range c.ctable.Update(gtx) {
		switch ev.Kind {
		case kit.TableDouble:
			if cell, ok := t.cellAt(c, ev.Row, ev.Col); ok {
				u.useOID(cell.oid)
			}
		case kit.TableMenu:
			o.cell = cellAsk{card: ci, row: ev.Row, col: ev.Col}
			o.cellMenu.Open(u.th)
		case kit.TableKey:
			switch {
			case ev.Name == "C":
				u.copyAs(gtx, c.ctable.Copy(m), u.tr.T("results.tableView"))
			case (ev.Name == key.NameReturn || ev.Name == key.NameEnter) && ev.Row >= 0:
				if cell, ok := t.cellAt(c, ev.Row, ev.Col); ok {
					u.useOID(cell.oid)
				}
			}
		}
	}
}

// setTransposed draws every table the other way round, and remembers it in
// the webview's document.
func (u *ui) setTransposed(on bool) {
	o := &u.ops
	o.transposed = on
	value := "false"
	if on {
		value = "true"
	}
	if err := u.app.StateSave(tableTransposedKey, value); err != nil {
		u.failed(err)
	}
}

// cellChosen does what was chosen in a cell's menu.
func (u *ui) cellChosen(gtx C, i int) {
	o := &u.ops
	t, a := o.shown.table, o.cell
	c := o.shown.cards[a.card]
	row := c.rows[a.row]
	cell, _ := t.cellAt(c, a.row, a.col)
	tr := u.tr
	switch i {
	case cellAddToGet:
		u.addToGet(cell.oid, t.columnName(a.col, "")+"."+row.instance)
	case cellCopyValue:
		u.copyAs(gtx, cell.value, tr.T("common.value"))
	case cellCopyOID:
		u.copyAs(gtx, cell.oid, tr.T("common.oid"))
	case cellCopyOIDValue:
		u.copyAs(gtx, cell.oid+" = "+cell.value, tr.T("common.value"))
	case cellCopyRow:
		u.copyAs(gtx, t.rowText(row), tr.T("results.tableView"))
	case cellCopyIndex:
		u.copyAs(gtx, row.instance, tr.T("results.index"))
	case cellCopyColumn:
		name := t.columnName(a.col, tr.T("results.index"))
		u.copyAs(gtx, name, name)
	case cellDeleteRow:
		if u.mayWriteRows() {
			o.destroying = &rowWrite{target: c.res.Target, instance: row.instance}
		}
	}
}

// tableView is a card's table: the search, the new row when the table has
// a RowStatus, the table, and how many rows and columns it shows.
func (u *ui) tableView(gtx C, c *resultCard) D {
	o := &u.ops
	th, tr := u.th, u.tr
	t := o.shown.table
	c.ctable.Transposed = o.transposed
	m := u.conceptModel(c, t)
	table := th.Table(&c.ctable, m)
	rows, cols := c.ctable.Shown(), len(t.info.Columns)
	if o.transposed {
		rows, cols = cols, rows
	}
	parts := []layout.Widget{
		func(gtx C) D { return table.SearchField(gtx, tr.T("results.filterPlaceholder")) },
	}
	if u.mayWriteRows() {
		parts = append(parts, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Button(&c.newRowBtn, kit.Secondary, tr.T("results.newRow")).WithIcon("plus").Smaller().Off(o.busy).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, th.Label(12, th.C.Muted, tr.T("results.rowStatusHint", "table", t.info.Name)).Wrapped(2).Layout),
			)
		})
	}
	parts = append(parts,
		func(gtx C) D {
			// The header and a line a row, or turned round a line a column
			// with no header, up to a screenful; past that it scrolls.
			h := gtx.Dp(28) + len(c.rows)*gtx.Dp(29)
			if o.transposed {
				h = len(m.Columns) * gtx.Dp(29)
			}
			// The bar that scrolls it across is over the end of the last line.
			h = min(h+gtx.Dp(12), gtx.Dp(460))
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
			return table.Layout(gtx)
		},
		th.Label(12, th.C.Muted, tr.T("results.tableInfo", "rows", rows, "cols", cols)).Wrapped(2).Layout,
	)
	return u.rows(gtx, 8, parts...)
}

// viewToggle is .view-toggle: the raw varbinds or the table, and the table
// turned round.
func (u *ui) viewToggle(gtx C, c *resultCard) D {
	o := &u.ops
	th, tr := u.th, u.tr
	on := o.shown.tableView
	buttons := []func(C) D{
		th.Button(&c.rawBtn, kit.Secondary, tr.T("results.rawView")).Smaller().On(!on).Layout,
		th.Button(&c.tableBtn, kit.Secondary, tr.T("results.tableView")).Smaller().On(on).Layout,
	}
	if on {
		buttons = append(buttons, func(gtx C) D {
			return th.Tip(&c.transposeTip, tr.T("results.transposeHint")).Layout(gtx,
				th.Button(&c.transposeBtn, kit.Secondary, tr.T("results.transpose")).Smaller().On(o.transposed).Layout)
		})
	}
	return kit.Flow(gtx, 6, buttons...)
}

// newRowDialog is the row-modal creating a row.
func (u *ui) newRowDialog(gtx C, t *opTable) {
	f := u.ops.newRow
	th, tr := u.th, u.tr
	labelled := func(name, syntax string, w layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(th.Label(13, th.C.TextLight, name).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Code(12, th.C.Muted, syntax).Layout),
					)
				}),
				layout.Rigid(layout.Spacer{Height: 4}.Layout),
				layout.Rigid(w),
			)
		}
	}
	rows := []layout.Widget{th.Label(13, th.C.Muted, tr.T("results.newRowIndexHint")).Wrapped(3).Layout}
	for i, p := range t.info.Index {
		rows = append(rows, labelled(p.Name, p.Syntax, th.Field(&f.index[i], "").Code().Layout))
	}
	if len(f.columns) > 0 {
		rows = append(rows, th.Label(13, th.C.Muted, tr.T("results.newRowColumnsHint")).Wrapped(3).Layout)
	}
	for i, col := range f.columns {
		w := th.Field(&f.values[i], "").Code().Layout
		if col.EnumValues != nil {
			labels, _ := enumOptions(col)
			w = th.Select(&f.enums[i], labels...).Layout
		}
		rows = append(rows, labelled(col.Name, col.Syntax, w))
	}
	rows = append(rows, labelled(tr.T("results.rowStatus"), "", th.Select(&f.status, "createAndGo (4)", "createAndWait (5)").Layout))
	if f.err != "" {
		rows = append(rows, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 1, Right: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "circle-x", 13, th.C.Bad) })
				}),
				layout.Flexed(1, th.Label(13, th.C.Bad, f.err).Wrapped(4).Layout),
			)
		})
	}
	th.Dialog(&f.dlg, tr.T("results.newRowIn", "table", t.info.Name)).WithIcon("plus").Wide(520).Fitted().Layout(gtx,
		func(gtx C) D {
			f.list.Axis = layout.Vertical
			return layout.Inset{Top: 16, Left: 20, Right: 12, Bottom: 4}.Layout(gtx, func(gtx C) D {
				return material.List(th.Material(), &f.list).Layout(gtx, len(rows), func(gtx C, i int) D {
					return layout.Inset{Bottom: 12, Right: 8}.Layout(gtx, rows[i])
				})
			})
		},
		dialogButtons(
			th.Button(&f.cancel, kit.Secondary, tr.T("common.cancel")).Layout,
			th.Button(&f.create, kit.Primary, tr.T("results.createRow")).WithIcon("plus").Off(f.busy).Layout,
		),
	)
}

// dialogButtons is a dialog's buttons, to the right.
func dialogButtons(buttons ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		children := []layout.FlexChild{layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} })}
		for i, b := range buttons {
			if i > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Width: 10}.Layout))
			}
			children = append(children, layout.Rigid(b))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	}
}

// newRowUpdate reads the dialog's lists and buttons.
func (u *ui) newRowUpdate(gtx C, t *opTable) {
	o := &u.ops
	f := o.newRow
	for i := range f.enums {
		labels, _ := enumOptions(f.columns[i])
		f.enums[i].Update(gtx, len(labels))
	}
	f.status.Update(gtx, 2)
	if f.dlg.Dismissed(gtx) || f.cancel.Clicked(gtx) {
		o.newRow = nil
		return
	}
	if f.create.Clicked(gtx) {
		u.submitNewRow(t)
	}
}

// destroyDialog asks before a row is destroyed: destroy(6) cannot be taken
// back from here.
func (u *ui) destroyDialog(gtx C, t *opTable) {
	o := &u.ops
	th, tr := u.th, u.tr
	d := o.destroying
	if o.destroyDlg.Dismissed(gtx) || o.destroyNo.Clicked(gtx) {
		o.destroying = nil
		return
	}
	if o.destroyYes.Clicked(gtx) {
		o.destroying = nil
		vars := []snmp.SetVar{{Oid: t.info.RowStatusOid + "." + d.instance, Value: "6", Type: "RowStatus"}}
		u.writeRow(d.target, vars, t.info.Name+" ["+d.instance+"]", true)
		return
	}
	th.Dialog(&o.destroyDlg, tr.T("results.deleteRow")).WithIcon("trash-2").Wide(460).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				return u.rows(gtx, 10,
					th.Label(14, th.C.Text, tr.T("results.deleteRowConfirm", "table", t.info.Name, "index", d.instance)).Wrapped(4).Layout,
					th.Label(13, th.C.Muted, tr.T("results.deleteRowHint")).Wrapped(4).Layout,
				)
			})
		},
		dialogButtons(
			th.Button(&o.destroyNo, kit.Secondary, tr.T("common.cancel")).Layout,
			th.Button(&o.destroyYes, kit.Danger, tr.T("common.delete")).WithIcon("trash-2").Layout,
		),
	)
}

// cellItems is the menu of the cell it was opened on.
func (u *ui) cellItems() []kit.MenuItem {
	o := &u.ops
	if o.shown == nil || o.shown.table == nil || o.cell.card >= len(o.shown.cards) {
		return nil
	}
	c := o.shown.cards[o.cell.card]
	_, has := o.shown.table.cellAt(c, o.cell.row, o.cell.col)
	return u.cellMenuItems(has, u.mayWriteRows())
}

// tableOverlays draws a cell's menu and a row's dialogs over the window, and
// does what was chosen.
func (u *ui) tableOverlays(gtx C) {
	o := &u.ops
	if o.shown == nil || o.shown.table == nil {
		o.cellMenu.Close()
		o.newRow, o.destroying = nil, nil
		return
	}
	t := o.shown.table
	if o.newRow != nil {
		u.newRowUpdate(gtx, t)
	}
	if o.newRow != nil {
		u.newRowDialog(gtx, t)
	}
	if o.destroying != nil {
		u.destroyDialog(gtx, t)
	}
	if tabs[u.tab.Selected].id != tabOperations || o.cell.card >= len(o.shown.cards) ||
		o.cell.row < 0 || o.cell.row >= len(o.shown.cards[o.cell.card].rows) {
		o.cellMenu.Close()
		return
	}
	u.th.Menu(&o.cellMenu, u.cellItems()).Layout(gtx)
	if i, ok := o.cellMenu.Chosen(); ok {
		u.cellChosen(gtx, i)
	}
}
