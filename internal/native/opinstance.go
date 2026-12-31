package native

import (
	"cmp"
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// A walk an instance at a time: the instances on the left, called by what the device calls
// them, and on the right all that was read of the one chosen, from every table with a row
// for it. Several ticked are laid side by side.

// instanceView is a card's.
type instanceView struct {
	list              kit.Table
	pairs             kit.Pairs
	diff, others      kit.Table
	prev, next, leave widget.Clickable
	scroll            widget.List

	// rows are the instances, at says which each is, and cells where each table has it,
	// by the table's OID; made for madeFor.
	rows    []instanceRow
	at      map[string]int
	cells   map[string]map[string]int
	titles  [2]string
	also    bool
	state   bool
	named   bool // by a column of the table, and not by the index
	widest  [3]int
	madeFor instancesMade
	// lines are the comparison's, and alike how many it leaves out.
	lines   []diffLine
	alike   int
	diffFor string
	diffAt  int
}

type instancesMade struct {
	kin     string
	version int
}

// instanceRow is one instance: what the device calls it, what a person wrote of it, and
// how it is when it is an interface.
type instanceRow struct {
	instance, name, also string
	state                linkState
}

type linkState int

const (
	linkUnsaid linkState = iota
	linkUp
	linkDown
	linkClosed // by whoever configured it
)

// namingColumns are the columns of some tables that say what an instance is, and what is
// said of it besides: of those that tell the rows apart, the one whose name says it is a
// name. A nil one is not to be had.
func namingColumns(tables []*opTable, rowsOf func(*opTable) []conceptRow) (name, also *mib.TableColumn) {
	type candidate struct {
		col            *mib.TableColumn
		rank, distinct int
	}
	var names, others []candidate
	most := 0
	for _, t := range tables {
		for i := range t.info.Columns {
			col := &t.info.Columns[i]
			rank, alias, ok := col.NamesRows()
			if !ok {
				continue
			}
			seen := map[string]bool{}
			for _, r := range rowsOf(t) {
				if v := strings.TrimSpace(r.cells[col.Oid].value); v != "" {
					seen[v] = true
				}
			}
			switch {
			case len(seen) == 0:
			case alias:
				others = append(others, candidate{col, rank, len(seen)})
			default:
				names, most = append(names, candidate{col, rank, len(seen)}), max(most, len(seen))
			}
		}
	}
	slices.SortStableFunc(names, func(a, b candidate) int { return cmp.Compare(a.rank, b.rank) })
	at := slices.IndexFunc(names, func(c candidate) bool { return c.distinct*10 >= most*9 })
	if at >= 0 {
		name = names[at].col
		names = slices.Delete(names, at, at+1)
	}
	switch {
	case len(others) > 0:
		also = others[0].col
	case len(names) > 0:
		also = names[0].col
	}
	return name, also
}

// indexSays is an instance by its index: what is in words or an address first, the numbers
// beside it, or the numbers when there is nothing else.
func (t *opTable) indexSays(r conceptRow) (name, also string) {
	if !t.usable || r.parts == nil {
		return r.instance, ""
	}
	var words, numbers, plain []string
	for _, p := range r.parts {
		if plain = append(plain, p.Display); p.Numeric {
			numbers = append(numbers, p.Name+" "+p.Display)
		} else {
			words = append(words, p.Display)
		}
	}
	if len(words) == 0 {
		return strings.Join(plain, " · "), ""
	}
	return strings.Join(words, " · "), strings.Join(numbers, " · ")
}

// enumNamed is a state as its MIB names it: "up" for up(1).
func enumNamed(col mib.TableColumn, cell conceptCell) string {
	for name, n := range col.EnumValues {
		if strconv.FormatInt(n, 10) == cell.raw {
			return name
		}
	}
	return ""
}

// linkStateOf reads ifOperStatus and ifAdminStatus, or what a vendor calls so.
func linkStateOf(tables []*opTable, cell func(*opTable, string) (conceptCell, bool)) linkState {
	oper, admin := "", ""
	for _, t := range tables {
		for _, col := range t.info.Columns {
			var into *string
			switch {
			case strings.HasSuffix(col.Name, "OperStatus"):
				into = &oper
			case strings.HasSuffix(col.Name, "AdminStatus"):
				into = &admin
			default:
				continue
			}
			if c, ok := cell(t, col.Oid); ok && *into == "" {
				*into = enumNamed(col, c)
			}
		}
	}
	switch {
	case oper == "up":
		return linkUp
	case oper != "" && admin == "down":
		return linkClosed
	case oper == "down", oper == "lowerLayerDown", oper == "notPresent":
		return linkDown
	}
	return linkUnsaid
}

// make works the instances out of the card's rows, when these or the tables looked at are
// others than the last time.
func (v *instanceView) make(s *opShown, c *resultCard) {
	now := instancesMade{s.table.kin, c.version}
	if v.madeFor == now {
		return
	}
	if v.madeFor.kin != now.kin {
		v.list, v.pairs, v.diff = kit.Table{}, kit.Pairs{}, kit.Table{}
	}
	v.madeFor, v.diffFor = now, ""
	tables := s.alike(s.table)
	rowsOf := func(t *opTable) []conceptRow { return c.pivots[t.oid()] }
	name, also := namingColumns(tables, rowsOf)
	v.rows, v.at, v.cells = nil, map[string]int{}, map[string]map[string]int{}
	v.also, v.state, v.widest = false, false, [3]int{}
	for _, t := range tables {
		at := map[string]int{}
		v.cells[t.oid()] = at
		for i, r := range rowsOf(t) {
			at[r.instance] = i
			k, seen := v.at[r.instance]
			if !seen {
				k = len(v.rows)
				v.at[r.instance] = k
				v.rows = append(v.rows, instanceRow{instance: r.instance})
			}
			if v.rows[k].name == "" {
				v.rows[k].name, v.rows[k].also = t.indexSays(r)
			}
		}
	}
	for i := range v.rows {
		r := &v.rows[i]
		cell := func(t *opTable, oid string) (conceptCell, bool) {
			at, ok := v.cells[t.oid()][r.instance]
			if !ok {
				return conceptCell{}, false
			}
			got, ok := rowsOf(t)[at].cells[oid]
			return got, ok
		}
		said := func(col *mib.TableColumn) string {
			for _, t := range tables {
				if col == nil {
					break
				}
				if got, ok := cell(t, col.Oid); ok {
					return strings.TrimSpace(got.value)
				}
			}
			return ""
		}
		if n := said(name); n != "" {
			r.name, r.also = n, ""
		}
		if a := said(also); a != "" && a != r.name {
			r.also = a
		}
		r.state = linkStateOf(tables, cell)
		v.state = v.state || r.state != linkUnsaid
		v.also = v.also || r.also != ""
		for i, text := range []string{r.name, r.also, r.instance} {
			v.widest[i] = max(v.widest[i], len([]rune(text)))
		}
	}
	v.titles = [2]string{indexNamed(s.table.info), ""}
	if v.named = name != nil; v.named {
		v.titles[0] = name.Name
	}
	if also != nil {
		v.titles[1] = also.Name
	}
}

// indexNamed is the names of what a table is indexed by.
func indexNamed(info *mib.TableInfo) string {
	names := make([]string, len(info.Index))
	for i, p := range info.Index {
		names[i] = p.Name
	}
	return cmpOr(strings.Join(names, ", "), info.Name)
}

// The columns of the list of instances.
const (
	instTick = iota
	instName
	instAlso
	instIndex
)

// model is the list of the instances.
func (v *instanceView) model(u *ui, c *resultCard) kit.TableModel {
	th, tr := u.th, u.tr
	cols := []kit.TableColumn{
		instTick:  {ID: "tick", Width: 34, Tick: true, NoSort: true},
		instName:  {ID: "name", Title: v.titles[0], Width: 130, Grow: float32(min(max(v.widest[0], 8), 40))},
		instAlso:  {ID: "also", Title: v.titles[1], Width: 60, Grow: float32(min(max(v.widest[1], 6), 40))},
		instIndex: {ID: "index", Title: tr.T("results.index"), Width: min(fitted(th, tr.T("results.index"), v.widest[2]), 120), Mono: true},
	}
	of := []int{instTick, instName, instAlso, instIndex}
	if !v.also {
		of = slices.Delete(of, 2, 3)
	}
	kept := make([]kit.TableColumn, len(of))
	for i, k := range of {
		kept[i] = cols[k]
	}
	said := func(row, col int) string {
		r := v.rows[row]
		return [...]string{"", r.name, r.also, r.instance}[of[col]]
	}
	return kit.TableModel{
		Columns: kept, Rows: len(v.rows), Version: c.version,
		Key:  func(row int) any { return v.rows[row].instance },
		Text: said,
		Cell: func(gtx C, row, col int) D {
			r := v.rows[row]
			switch of[col] {
			case instName:
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if !v.state {
							return D{}
						}
						return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return u.portMark(gtx, r.state) })
					}),
					layout.Flexed(1, th.Label(13, th.C.Text, r.name).Medium().Layout))
			case instAlso:
				return th.Label(12, th.C.Muted, r.also).Layout(gtx)
			}
			return th.Code(12, th.C.Muted, r.instance).Layout(gtx)
		},
	}
}

// portMark says how an interface is by its shape as well as by its colour.
func (u *ui) portMark(gtx C, s linkState) D {
	c, d := u.th.C, gtx.Dp(8)
	size := image.Pt(d, d)
	switch s {
	case linkUp:
		kit.Fill(gtx, c.Good, image.Rectangle{Max: size}, d/2)
	case linkDown:
		kit.Outline(gtx, c.Bad, image.Rectangle{Max: size}, gtx.Dp(1), gtx.Dp(2))
	case linkClosed:
		kit.Outline(gtx, c.Muted, image.Rectangle{Max: size}, d/2, gtx.Dp(1))
	}
	return D{Size: size}
}

// chosen is the instance looked at.
func (v *instanceView) chosen() (instanceRow, bool) {
	if at := v.list.Cursor(); at >= 0 && at < len(v.rows) {
		return v.rows[at], true
	}
	return instanceRow{}, false
}

// ticked are the instances ticked, in the order listed.
func (v *instanceView) ticked() []instanceRow {
	if v.list.Ticks() < 2 {
		return nil
	}
	var out []instanceRow
	for _, r := range v.list.Rows() {
		if v.list.Ticked(v.rows[r].instance) {
			out = append(out, v.rows[r])
		}
	}
	return out
}

// goTo has the instance steps further down the list be the one looked at.
func (v *instanceView) goTo(steps int) {
	rows := v.list.Rows()
	at := slices.Index(rows, v.list.Cursor()) + steps
	if at < 0 || at >= len(rows) {
		return
	}
	v.list.Select(v.rows[rows[at]].instance)
	v.list.Show(at)
}

// cellRef is a line of the sheet: which table's, by its OID, and which column of it. It
// says nothing of the instance, so the one chosen stays from one instance to the next and
// from one reading to the next.
type cellRef struct {
	table string
	col   int
}

// tableOf is the table of that OID, and the row it has the instance chosen in.
func (v *instanceView) tableOf(s *opShown, oid string) (t *opTable, row int) {
	at, ok := v.chosen()
	i := slices.IndexFunc(s.tables, func(t *opTable) bool { return t.oid() == oid })
	if !ok || i < 0 {
		return nil, -1
	}
	if row, ok = v.cells[oid][at.instance]; !ok {
		return nil, -1
	}
	return s.tables[i], row
}

// cellIn is what t has on a row, under a column.
func (c *resultCard) cellIn(t *opTable, row, col int) (conceptCell, bool) {
	rows := c.pivots[t.oid()]
	if row < 0 || row >= len(rows) || col >= len(t.info.Columns) {
		return conceptCell{}, false
	}
	cell, ok := rows[row].cells[t.info.Columns[col].Oid]
	return cell, ok
}

// dull says that a value is empty or zero, which is most of what an interface says of
// itself. A state numbered zero is not.
func dull(col mib.TableColumn, cell conceptCell) bool {
	return cell.value == "" || cell.value == ".0.0" || cell.raw == "0" && col.EnumValues == nil
}

// sheet is what was read of an instance, a title for each table when it is in several, and
// how much of it is left out as empty or zero.
func (v *instanceView) sheet(u *ui, c *resultCard, inst string) (pairs []kit.Pair, hidden int) {
	s := u.ops.shown
	tables := s.alike(s.table)
	for _, t := range tables {
		row, ok := v.cells[t.oid()][inst]
		if !ok {
			continue
		}
		titled := len(tables) == 1
		for col, info := range t.info.Columns {
			cell, ok := c.cellIn(t, row, col)
			if !ok {
				continue
			}
			// What can be written is what somebody may be here for, empty or not.
			if !u.ops.zeros.Value && dull(info, cell) && !u.mayWriteAt(c, cell.oid) {
				hidden++
				continue
			}
			if !titled {
				pairs, titled = append(pairs, kit.Pair{Title: true, Name: t.info.Name}), true
			}
			pairs = append(pairs, kit.Pair{Key: cellRef{t.oid(), col}, Name: info.Name, Value: func(gtx C) D {
				return u.writable(gtx, c, cell.oid, func() { u.writeCell(c, t, row, col) }, func(gtx C) D { return u.valueCell(gtx, c, info, cell) })
			}})
		}
	}
	return pairs, hidden
}

// valueCell is a value in the monospace, a link's state in its colour, washed when the
// last reading changed it.
func (u *ui) valueCell(gtx C, c *resultCard, col mib.TableColumn, cell conceptCell) D {
	th := u.th
	ink := th.C.Text
	if strings.HasSuffix(col.Name, "OperStatus") {
		switch enumNamed(col, cell) {
		case "up":
			ink = th.C.Good
		case "down":
			ink = th.C.Bad
		}
	}
	return u.marked(gtx, c.changed[cell.oid], th.Code(unit.Sp(th.TextSize-1), ink, cell.value).Wrapped(6).Layout)
}

// diffLine is a line of the comparison: a table's title, or a column and whether the
// instances differ by it.
type diffLine struct {
	table *opTable
	title bool
	col   int
	name  string
	cells []conceptCell
	apart bool
}

// compare works the comparison out of the instances ticked.
func (v *instanceView) compare(s *opShown, c *resultCard, of []instanceRow, same bool) {
	var key strings.Builder
	key.WriteString(strconv.FormatBool(same))
	for _, r := range of {
		key.WriteString(" " + r.instance)
	}
	if v.diffFor == key.String() {
		return
	}
	v.diffFor, v.lines, v.alike = key.String(), nil, 0
	v.diffAt++
	tables := s.alike(s.table)
	for _, t := range tables {
		titled := len(tables) == 1
		for i, col := range t.info.Columns {
			line := diffLine{table: t, col: i, name: col.Name}
			some := false
			for k, r := range of {
				var cell conceptCell
				if row, ok := v.cells[t.oid()][r.instance]; ok {
					cell, ok = c.cellIn(t, row, i)
					some = some || ok
				}
				line.cells = append(line.cells, cell)
				line.apart = line.apart || k > 0 && cell.raw != line.cells[0].raw
			}
			if !some {
				continue
			}
			if !line.apart {
				if v.alike++; !same {
					continue
				}
			}
			if !titled {
				v.lines, titled = append(v.lines, diffLine{table: t, title: true, name: t.info.Name}), true
			}
			v.lines = append(v.lines, line)
		}
	}
}

// diffModel is the comparison: a line an object, a column an instance.
func (v *instanceView) diffModel(u *ui, c *resultCard, of []instanceRow) kit.TableModel {
	th, tr := u.th, u.tr
	cols := []kit.TableColumn{{ID: "object", Title: tr.T("native.results.object"), Width: 160, NoSort: true}}
	for i, r := range of {
		wide := 0
		for _, l := range v.lines {
			if !l.title {
				wide = max(wide, len([]rune(l.cells[i].value)))
			}
		}
		cols = append(cols, kit.TableColumn{ID: r.instance, Title: r.name, Width: fitted(th, r.name, wide), Grow: 1, Mono: true, NoSort: true})
	}
	text := func(row, col int) string {
		if l := v.lines[row]; col == 0 {
			return l.name
		} else if !l.title {
			return l.cells[col-1].value
		}
		return ""
	}
	return kit.TableModel{
		Columns: cols, Rows: len(v.lines), Version: c.version<<16 + v.diffAt,
		Key:    func(row int) any { return v.lines[row].table.oid() + " " + v.lines[row].name },
		Text:   text,
		Across: func(row int) bool { return v.lines[row].title },
		Heading: func(gtx C, row int) D {
			return layout.Inset{Left: 8, Top: 6, Bottom: 6}.Layout(gtx, th.Label(12, th.C.Muted, v.lines[row].name).Bold().Layout)
		},
		Tint: func(row int) (color.NRGBA, bool) {
			return kit.Mix(th.C.Warn, th.C.Bg, 0.12), u.ops.same.Value && v.lines[row].apart
		},
		Cell: func(gtx C, row, col int) D {
			l := v.lines[row]
			if col == 0 {
				return th.Label(13, th.C.Name, l.name).Layout(gtx)
			}
			if cell := l.cells[col-1]; cell.oid != "" {
				return u.valueCell(gtx, c, l.table.info.Columns[l.col], cell)
			}
			return th.Code(13, th.C.Muted, "-").Layout(gtx)
		},
	}
}

// instanceUpdate reads the list, the sheet and what goes with them.
func (u *ui) instanceUpdate(gtx C, ci int, c *resultCard) {
	o := &u.ops
	s, v := o.shown, &c.inst
	v.make(s, c)
	o.same.Update(gtx)
	for _, ev := range v.list.Update(gtx) {
		if ev.Kind == kit.TableKey && ev.Name == "C" {
			u.copyAs(gtx, v.list.Copy(v.model(u, c)), u.tr.T("native.results.byInstance"))
		}
	}
	if v.prev.Clicked(gtx) {
		v.goTo(-1)
	}
	if v.next.Clicked(gtx) {
		v.goTo(1)
	}
	if v.leave.Clicked(gtx) {
		v.list.Release()
	}
	if o.bar.menu.IsOpen() {
		// Its keys are its own, before the button it was opened with reads them.
		o.bar.menu.Update(gtx, u.sheetItems(s))
	}
	if o.bar.sheet.Clicked(gtx) {
		o.bar.menu.Open(u.th)
	}
	for _, ev := range v.diff.Update(gtx) {
		if ev.Kind == kit.TableKey && ev.Name == "C" {
			u.copyAs(gtx, v.diff.Copy(v.diffModel(u, c, v.ticked())), u.tr.T("native.results.byInstance"))
		}
	}
	for _, ev := range v.pairs.Update(gtx) {
		ref, ok := ev.Key.(cellRef)
		if !ok {
			continue
		}
		t, row := v.tableOf(s, ref.table)
		if t == nil {
			continue
		}
		cell, ok := c.cellIn(t, row, ref.col)
		switch {
		case ev.Kind == kit.TreeMenu:
			o.cell = cellAsk{card: ci, table: t, row: row, col: len(t.indexTitles("")) + ref.col}
			o.cellMenu.Open(u.th)
		case !ok:
		case ev.Kind == kit.TreeKey && ev.Name == "C":
			u.copyAs(gtx, cell.value, u.tr.T("common.value"))
		case ev.Kind != kit.TreeDouble && ev.Kind != kit.TreeKey:
		case u.mayWriteAt(c, cell.oid):
			u.writeCell(c, t, row, ref.col)
		default:
			u.useOID(cell.oid)
		}
	}
}

// twoSides is the width, in dp, from which the instances are beside what is read of one.
const twoSides = 700

// instanceView draws them.
func (u *ui) instanceView(gtx C, c *resultCard) D {
	s, v := u.ops.shown, &c.inst
	v.make(s, c)
	th := u.th
	table := th.Table(&v.list, v.model(u, c))
	if _, ok := v.chosen(); !ok && v.list.Shown() > 0 && v.list.Ticks() == 0 {
		// The first, or the first of those the search keeps.
		v.list.Select(v.rows[v.list.Rows()[0]].instance)
	}
	list := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return table.SearchField(gtx, u.tr.T("native.results.findInstance")) }),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, table.Layout))
	}
	side := func(gtx C) D {
		if of := v.ticked(); len(of) > 1 {
			return u.instancesCompared(gtx, c, of)
		}
		return u.instanceSheet(gtx, c)
	}
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < twoSides {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(0.4, list),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Flexed(0.6, side))
	}
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			w := min(gtx.Dp(330), gtx.Constraints.Max.X*2/5)
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
			return list(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 20}.Layout),
		layout.Flexed(1, side),
	)
}

// instanceSheet is all that was read of the instance chosen.
func (u *ui) instanceSheet(gtx C, c *resultCard) D {
	o := &u.ops
	th, tr, v := u.th, u.tr, &c.inst
	at, ok := v.chosen()
	if !ok {
		return th.Label(13, th.C.Muted, tr.T("common.noResults")).Layout(gtx)
	}
	list := v.list.Rows()
	place := slices.Index(list, v.list.Cursor())
	pairs, hidden := v.sheet(u, c, at.instance)
	head := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(th.Label(18, th.C.Text, at.name).Bold().Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, th.Label(13, th.C.Muted, at.also).Layout))
			}),
			layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.results.place", "at", place+1, "of", len(list))).Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.IconButton(&v.prev, "chevron-up").Smaller().Off(place < 1).Layout),
			layout.Rigid(th.IconButton(&v.next, "chevron-down").Smaller().Off(place < 0 || place+1 >= len(list)).Layout),
			layout.Rigid(th.IconButton(&o.bar.sheet, "ellipsis").Smaller().On(o.bar.menu.IsOpen()).Layout),
		)
	}
	rows := []layout.Widget{th.Pairs(&v.pairs, pairs).Layout}
	switch {
	case hidden > 0:
		rows = append(rows, func(gtx C) D {
			return layout.W.Layout(gtx, th.Button(&o.bar.zeros, kit.Ghost, tr.T("native.results.moreZeros", "count", hidden)).Smaller().Layout)
		})
	case o.zeros.Value:
		rows = append(rows, func(gtx C) D {
			return layout.W.Layout(gtx, th.Button(&o.bar.zeros, kit.Ghost, tr.T("native.results.lessZeros")).Smaller().Layout)
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(head),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Flexed(1, func(gtx C) D { return u.scrolledIn(gtx, &v.scroll, func(gtx C) D { return u.rows(gtx, 6, rows...) }) }),
	)
}

func (u *ui) sheetItems(s *opShown) []kit.MenuItem {
	tr := u.tr
	return []kit.MenuItem{
		{Label: tr.T("native.results.again"), Icon: "refresh-cw", Off: !u.mayReread()},
		{Label: tr.T("native.results.watch"), Icon: "activity", Off: !u.mayWatchOf(s)},
		{Line: true},
		{Label: tr.T("native.results.copySheet"), Icon: "copy"},
		{Label: tr.T("results.copyIndex"), Icon: "copy"},
	}
}

// sheetMenu is what is done with the instance on screen.
func (u *ui) sheetMenu(gtx C) {
	o := &u.ops
	b := &o.bar
	s := o.shown
	c := s.card()
	if c == nil || s.table == nil || s.view != viewInstance || s.alone {
		b.menu.Close()
		return
	}
	at, ok := c.inst.chosen()
	if !ok {
		b.menu.Close()
		return
	}
	tr := u.tr
	u.th.Menu(&b.menu, u.sheetItems(s)).Layout(gtx)
	i, ok := b.menu.Chosen()
	if !ok {
		return
	}
	switch i {
	case 0:
		u.reread(c, at.instance)
	case 1:
		u.watchInstance(c.res.Target, s.table.info.Oid, at.instance)
	case 3:
		u.copyAs(gtx, tsv(c.inst.grid(u, c, false)), at.name)
	case 4:
		u.copyAs(gtx, at.instance, tr.T("results.index"))
	}
}

// instancesCompared is those ticked, side by side.
func (u *ui) instancesCompared(gtx C, c *resultCard, of []instanceRow) D {
	o := &u.ops
	th, tr, v := u.th, u.tr, &c.inst
	v.compare(o.shown, c, of, o.same.Value)
	table := th.Table(&v.diff, v.diffModel(u, c, of))
	body := table.Layout
	if len(v.lines) == 0 {
		body = th.Label(13, th.C.Muted, tr.T("native.results.noDifference")).Wrapped(3).Layout
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(18, th.C.Text, tr.T("native.results.compared", "count", len(of))).Bold().Layout),
				layout.Rigid(th.Checkbox(&o.same, tr.T("native.results.same", "count", v.alike)).Layout),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(th.IconButton(&v.leave, "x").Smaller().Layout),
			)
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Flexed(1, body),
	)
}

// manyValues is how many values in no table are drawn as a sheet. Past it, as what a
// vendor's MIB that is not loaded names makes them, they are listed as the varbinds are:
// searched, and drawn as far as they are on screen.
const manyValues = 60

// aloneView is what the walk holds in no table.
func (u *ui) aloneView(gtx C, c *resultCard) D {
	if len(c.alone) > manyValues {
		return u.underSearch(gtx, &c.inst.others, u.aloneModel(c), u.tr.T("results.filterPlaceholder"))
	}
	pairs := make([]kit.Pair, 0, len(c.alone))
	for _, i := range c.alone {
		w := c.walked[i]
		name := w.name
		if w.short {
			// The MIBs name it as they do a hundred others.
			name = strings.TrimPrefix(w.oid, ".")
		}
		pairs = append(pairs, kit.Pair{Key: i, Name: name, Value: func(gtx C) D {
			return u.writable(gtx, c, w.oid, func() { u.writeVarbind(c, i) }, func(gtx C) D {
				return u.marked(gtx, c.changed[w.oid], u.th.Code(unit.Sp(u.th.TextSize-1), u.th.C.Text, w.value).Wrapped(6).Layout)
			})
		}})
	}
	return u.scrolledIn(gtx, &c.inst.scroll, u.th.Pairs(&c.inst.pairs, pairs).Layout)
}

// aloneModel lists them as the varbinds are.
func (u *ui) aloneModel(c *resultCard) kit.TableModel {
	v := rawView{lines: c.alone, madeFor: rawMade{flat: true}}
	return v.grouped(u, c, u.varbindModel(c))
}

// aloneUpdate reads it: a value's menu is a varbind's.
func (u *ui) aloneUpdate(gtx C, ci int, c *resultCard) {
	o := &u.ops
	for _, ev := range c.inst.others.Update(gtx) {
		at := -1
		if ev.Row >= 0 && ev.Row < len(c.alone) {
			at = c.alone[ev.Row]
		}
		u.varbindDone(gtx, ci, c, ev, at, func() string { return c.inst.others.Copy(u.aloneModel(c)) })
	}
	for _, ev := range c.inst.pairs.Update(gtx) {
		i, ok := ev.Key.(int)
		if !ok || i >= len(c.walked) {
			continue
		}
		switch {
		case ev.Kind == kit.TreeMenu:
			o.menuCard, o.menuRow = ci, i
			o.menu.Open(u.th)
		case ev.Kind == kit.TreeKey && ev.Name == key.Name("C"):
			u.copyAs(gtx, c.walked[i].value, u.tr.T("common.value"))
		case ev.Kind == kit.TreeDouble, ev.Kind == kit.TreeKey:
			u.writeOrUse(c, i)
		}
	}
}

// grid is what is on screen of the instances, for a file or for Word: the sheet of the one
// chosen, or those compared. read gives each value as it was read.
func (v *instanceView) grid(u *ui, c *resultCard, read bool) [][]string {
	s, tr := u.ops.shown, u.tr
	v.make(s, c)
	said := func(cell conceptCell) string {
		if read {
			return cell.raw
		}
		return cell.value
	}
	head := []string{tr.T("native.results.table"), tr.T("native.results.object")}
	if of := v.ticked(); len(of) > 1 {
		v.compare(s, c, of, u.ops.same.Value)
		for _, r := range of {
			head = append(head, r.name)
		}
		out := [][]string{head}
		for _, l := range v.lines {
			if l.title {
				continue
			}
			row := []string{l.table.info.Name, l.name}
			for _, cell := range l.cells {
				row = append(row, said(cell))
			}
			out = append(out, row)
		}
		return out
	}
	at, ok := v.chosen()
	if !ok {
		return nil
	}
	out := [][]string{append(head, at.name)}
	pairs, _ := v.sheet(u, c, at.instance)
	for _, p := range pairs {
		if ref, ok := p.Key.(cellRef); ok {
			t, row := v.tableOf(s, ref.table)
			cell, _ := c.cellIn(t, row, ref.col)
			out = append(out, []string{t.info.Name, p.Name, said(cell)})
		}
	}
	return out
}

// mayReread says that one instance can be read again: there is a device behind it, and
// nothing is being read of it.
func (u *ui) mayReread() bool {
	s := u.ops.shown
	return s.file == "" && s.op.Kind != "" && !s.refresh.running && !u.ops.busy && !u.away()
}

// mayWatchOf says that what is shown can be watched from here.
func (u *ui) mayWatchOf(s *opShown) bool {
	return s.file == "" && !u.away() && u.may(accounts.Operator)
}

// reread asks a device again for one instance, in every table shown of it, and puts what it
// says in the place of what it said: the rest of the walk is not asked for. What it has no
// more is taken out.
func (u *ui) reread(c *resultCard, inst string) {
	s := u.ops.shown
	u.reask(c, c.oidsOfInstance(s, s.table, inst))
}

// oidsOfInstance are the values read of an instance of t, in every table indexed alike.
func (c *resultCard) oidsOfInstance(s *opShown, t *opTable, inst string) []string {
	var oids []string
	for _, t := range s.alike(t) {
		rows := c.pivots[t.oid()]
		row := slices.IndexFunc(rows, func(r conceptRow) bool { return r.instance == inst })
		if row < 0 {
			continue
		}
		for _, col := range t.info.Columns {
			if cell, ok := rows[row].cells[col.Oid]; ok {
				oids = append(oids, strings.TrimPrefix(cell.oid, "."))
			}
		}
	}
	return oids
}

// reask asks a device for some of what it said, and puts it in its place.
func (u *ui) reask(c *resultCard, oids []string) {
	o := &u.ops
	s := o.shown
	if len(oids) == 0 || s == nil || !slices.Contains(s.cards, c) || !u.mayReread() {
		return
	}
	run := app.NewOpRun()
	s.refresh.running, s.refresh.run = true, run
	src, locale, loads := u.app, u.tr.Locale(), u.mib.loads
	ran, target := s.ran, c.res.Target
	go func() {
		got, err := src.RunOperation(app.Operation{Kind: app.OpGet, Targets: []string{target}, OID: strings.Join(oids, " "), Quiet: true}, run)
		why := ""
		switch {
		case err != nil:
			why = u.reason(err)
		case len(got.Results) == 0 || got.Results[0] == nil:
			why = u.tr.T("common.noResults")
		case got.Results[0].Error != "":
			why = got.Results[0].Error
		}
		var next *opShown
		if why == "" {
			ran.Results = slices.Clone(ran.Results)
			for i, r := range ran.Results {
				if r != nil && r.Target == target {
					ran.Results[i] = renewed(r, oids, got.Results[0])
				}
			}
			next = shownOf(src, s.kind, s.op, s.node, ran, locale)
		}
		u.m.post(func() {
			r := &s.refresh
			r.running, r.run = false, nil
			r.next = time.Now().Add(r.period)
			if o.shown != s {
				return
			}
			if why != "" {
				if why != snmp.Stopped {
					u.m.tell(message{key: "operations.getFailed", args: []any{"error", why}}, kit.StateBad)
				}
				return
			}
			if o.menuOpen() {
				return
			}
			s.take(next)
			s.loads, s.ran = loads, ran
		})
	}()
}

// renewed is a walk with what was asked again in its place: the value there is now, or
// nothing where the device has none any more.
func renewed(was *snmp.BulkResult, asked []string, got *snmp.BulkResult) *snmp.BulkResult {
	vbs, ok := varbindsOf(was.Result)
	if !ok {
		return was
	}
	now := map[string]*snmp.Result{}
	list, several := varbindsOf(got.Result)
	if !several && got.Result != nil {
		list = []*snmp.Result{got.Result} // one OID is answered by itself
	}
	for _, r := range list {
		if r.Type != "Error" {
			now[strings.TrimPrefix(r.Oid, ".")] = r
		}
	}
	out := make([]*snmp.Result, 0, len(vbs))
	for _, vb := range vbs {
		oid := strings.TrimPrefix(vb.Oid, ".")
		switch r := now[oid]; {
		case r != nil:
			fresh := *r
			fresh.Oid = vb.Oid
			out = append(out, &fresh)
		case !slices.Contains(asked, oid):
			out = append(out, vb)
		}
	}
	again, result := *was, *was.Result
	result.Value = out
	again.Result = &result
	return &again
}

// watchInstance opens what a device is watched for, on one of its instances: the object
// named, or the columns of the table named to choose from.
func (u *ui) watchInstance(target, oid, inst string) {
	a := u.openWatch(target)
	a.object, a.form = true, u.newWatchObject()
	u.addNamed(a.form.addForm, strings.TrimPrefix(oid, "."))
	a.form.rows.Selected, a.form.rowsSet = 1, true
	a.form.ticks[inst] = &widget.Bool{Value: true}
}
