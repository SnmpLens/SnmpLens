package native

import (
	"image"
	"image/color"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
)

// A table widget: a line per instance, a column per object. The table is
// kit's, whose headers sort it.

// tableCell is one cell: what it says, how it is, and the figure behind it.
type tableCell struct {
	word  string
	kind  kit.State
	state bool // a state's word, with its mark
	value *float64
	part  float64 // how much of its column's bar it fills
}

// tableLine is one line: an instance of a device.
type tableLine struct {
	key          string
	device, name string
	cells        []tableCell
	worst        int
}

// tableLines are a table's, kept while nothing they are made of has moved: a
// switch of forty-eight ports is hundreds of cells to write.
type tableLines struct {
	rows    []tableLine
	version int
	asked   time.Time
	until   time.Time
	held    int
}

// tableRows are how many lines are on screen before the table scrolls.
var tableRows = map[string]int{preset.SizeSmall: 6, preset.SizeNormal: 12, preset.SizeLarge: 24}

const (
	tableHead = unit.Dp(28)
	tableRow  = unit.Dp(29)
)

// ofColumn is the drawing of a column's cells: its unit, its words and its
// limits in the place of a widget's.
func (d drawing) ofColumn(c preset.Column) drawing {
	of := d
	of.w = preset.Widget{Kind: preset.KindTable, Title: d.w.Title, Unit: c.Unit, Labels: c.Labels, States: c.States, Threshold: c.Threshold}
	of.view.Decimals = c.Decimals
	return of
}

// cellIn is what a table's cell says of its reading.
func (u *ui) cellIn(d drawing, r reading) tableCell {
	p := r.latest()
	if len(d.w.Labels) > 0 || len(d.w.States) > 0 {
		word, kind := cellOf(p, d.w, d.bandOf(r), d.view.Decimals)
		out := tableCell{word: word, kind: kind, state: true}
		if p != nil && p.err == "" {
			out.value = p.value
		}
		return out
	}
	switch {
	case p == nil || p.absent():
		return tableCell{word: "—", kind: kit.StateUnknown}
	case p.err != "":
		return tableCell{word: p.why(), kind: kit.StateFailed}
	}
	v := figureOf(*p, d.isRate(r))
	if v == nil {
		return tableCell{word: "—", kind: kit.StateUnknown}
	}
	out := tableCell{word: u.formatOf(d, r)(*v), kind: kit.StateValue, value: v}
	if !d.isRate(r) {
		out.kind = levelOf(v, d.bandOf(r), d.w.Threshold)
	}
	return out
}

// tableLinesOf are the lines a table shows, in the order it asks for.
func (u *ui) tableLinesOf(d drawing) *tableLines {
	t := &d.card.lines
	held := 0
	for _, r := range d.readings {
		held += len(r.points)
	}
	if !d.trial && t.version > 0 && t.held == held && t.until.Equal(d.until) && time.Since(t.asked) < time.Second {
		return t
	}
	t.held, t.until, t.asked = held, d.until, time.Now()
	t.version++
	t.rows = t.rows[:0]
	columns := make([]drawing, len(d.w.Columns))
	for i, c := range d.w.Columns {
		columns[i] = d.ofColumn(c)
	}
	highest := make([]float64, len(columns))
	percent := make([]bool, len(columns))
	at := 0
	for at < len(d.readings) {
		w := d.readings[at].widget
		device := u.deviceOf(d.readings[at])
		for i, row := range w.Rows {
			line := tableLine{device: device, name: cmpOr(shortPort(row.Label), row.Suffix), worst: badness[kit.StateUnknown]}
			line.key = d.readings[at].session.ID + "/" + row.Suffix
			for k := range columns {
				n := at + i*len(w.Columns) + k
				if n >= len(d.readings) || k >= len(w.Columns) || d.readings[n].widget != w {
					line.cells = append(line.cells, tableCell{word: "—", kind: kit.StateUnknown})
					continue
				}
				cell := u.cellIn(columns[k], d.readings[n])
				if cell.value != nil {
					highest[k] = max(highest[k], math.Abs(*cell.value))
					percent[k] = u.isPercent(columns[k], d.readings[n])
				}
				line.worst = min(line.worst, badness[cell.kind])
				line.cells = append(line.cells, cell)
			}
			t.rows = append(t.rows, line)
		}
		at += max(1, len(w.OIDs))
	}
	for _, l := range t.rows {
		for k := range l.cells {
			full := highest[k]
			if percent[k] && full <= 100 {
				full = 100
			}
			if v := l.cells[k].value; v != nil && full > 0 {
				l.cells[k].part = math.Abs(*v) / full
			}
		}
	}
	if d.view.Problems {
		t.rows = slices.DeleteFunc(t.rows, func(l tableLine) bool { return l.worst > badness[kit.StateWarn] })
	}
	switch d.view.Sort {
	case preset.SortName:
		sort.SliceStable(t.rows, func(i, j int) bool { return kit.NaturalCompare(t.rows[i].name, t.rows[j].name) < 0 })
	case preset.SortWorst:
		sort.SliceStable(t.rows, func(i, j int) bool { return t.rows[i].worst < t.rows[j].worst })
	}
	if n := d.view.Top; n > 0 && n < len(t.rows) {
		t.rows = t.rows[:n]
	}
	return t
}

func (u *ui) tableHeight(gtx C, d drawing) int {
	n := len(u.tableLinesOf(d).rows)
	if n == 0 {
		return gtx.Dp(noteH)
	}
	return gtx.Dp(tableHead) + min(n, tableRows[d.view.Size])*gtx.Dp(tableRow) + gtx.Dp(2)
}

func (u *ui) tableOf(gtx C, d drawing) {
	th, c := u.th, u.th.C
	lines := u.tableLinesOf(d)
	rows := lines.rows
	if len(rows) == 0 {
		word, col := "—", c.Muted
		if d.view.Problems && len(d.readings) > 0 {
			word, col = u.tr.T("native.dash.allWell"), c.Good
		}
		u.labelAt(gtx, 0, 0, gtx.Constraints.Max.X, 12, col, word, font.Normal, text.Start)
		return
	}
	columns := []kit.TableColumn{{Title: u.tr.T("common.name"), Width: 110, Grow: 1.4}}
	if d.several {
		columns = append([]kit.TableColumn{{Title: u.tr.T("native.dash.device"), Width: 110, Grow: 1.2}}, columns...)
	}
	first := len(columns)
	for i, col := range d.w.Columns {
		columns = append(columns, kit.TableColumn{Title: col.Name, Width: 84, Grow: 1,
			End: !slices.ContainsFunc(rows, func(l tableLine) bool { return l.cells[i].state })})
	}
	name := func(l tableLine, col int) string {
		if first == 2 && col == 0 {
			return l.device
		}
		return l.name
	}
	for _, ev := range d.card.table.Update(gtx) {
		if ev.Kind == kit.TableKey && ev.Name == "C" {
			u.copyAs(gtx, d.card.table.Copy(d.card.model), d.w.Title)
		}
	}
	model := kit.TableModel{
		Columns: columns, Rows: len(rows), Version: lines.version,
		Key: func(i int) any { return rows[i].key },
		Text: func(i, col int) string {
			if col < first {
				return name(rows[i], col)
			}
			return rows[i].cells[col-first].word
		},
		SortKey: func(i, col int) string {
			if col < first {
				return name(rows[i], col)
			}
			// A state by how bad it is, and a figure by itself: 900 kbit/s
			// is less than 1 Mbit/s.
			switch cell := rows[i].cells[col-first]; {
			case cell.state:
				return strconv.Itoa(badness[cell.kind]) + " " + cell.word
			case cell.value != nil:
				return strconv.FormatFloat(*cell.value, 'g', -1, 64)
			}
			return ""
		},
		Cell: func(gtx C, i, col int) D {
			if col < first {
				return th.Label(12, c.Text, name(rows[i], col)).Medium().Layout(gtx)
			}
			return u.tableCellView(gtx, rows[i].cells[col-first], d.w.Columns[col-first].Bar)
		},
	}
	d.card.model = model
	th.Table(&d.card.table, model).Layout(gtx)
}

// tableCellView draws a state with its mark, or a figure over its bar.
func (u *ui) tableCellView(gtx C, cell tableCell, bar bool) D {
	th, c := u.th, u.th.C
	col := c.Text
	switch cell.kind {
	case kit.StateBad, kit.StateFailed, kit.StateWarn:
		col = c.Kind(cell.kind)
	case kit.StateUnknown:
		col = c.Muted
	}
	if cell.state {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.mark(gtx, c.Kind(cell.kind), 7) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Label(12, col, cell.word).Layout),
		)
	}
	if !bar || cell.value == nil {
		return th.Label(12, col, cell.word).Layout(gtx)
	}
	width := gtx.Constraints.Max.X
	dims := u.labelAt(gtx, 0, 0, width, 12, col, cell.word, font.Normal, text.End)
	fill := color.NRGBA(c.Accent)
	if col != c.Text {
		fill = col
	}
	h := gtx.Dp(3)
	defer op.Offset(image.Pt(0, dims.Size.Y)).Push(gtx.Ops).Pop()
	u.bar(gtx, image.Rect(0, 0, width, h), min(1, cell.part), fill)
	return D{Size: image.Pt(width, dims.Size.Y+h)}
}
