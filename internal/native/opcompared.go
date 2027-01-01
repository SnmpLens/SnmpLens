package native

import (
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/compare"
)

// The devices ticked, compared in the three views there are of one: its instances, each
// beside the same one of the others; the table, with the rows of all of them; and what was
// read as it came, an OID a line.

// sideMost is how many devices are laid side by side. The table has the rows of any number.
const sideMost = 8

// devicesCompared is what the page keeps of it.
type devicesCompared struct {
	list, side, merged, raw kit.Table

	at    []int // the devices, by their place in the results
	cards []*resultCard
	rows  []pairedRow
	// byName says that the instances were put together by what the devices call them, and
	// not by their index: two switches rarely number their ports alike.
	byName  bool
	titles  [2]string
	also    bool
	widest  [2]int
	version int
	sorted  bool
	madeFor comparedMade

	lines   []pairedLine
	linesOf string
	hidden  int
	moves   int

	joined []joinedRow
	values []valueRow
	left   int
}

type comparedMade struct {
	who, table           string
	versions             int
	byIndex, alone, same bool
	view                 resultsView
}

// pairedRow is one thing, and where each device has it: its place in their instances,
// below zero in one that has none.
type pairedRow struct {
	key, name, also string
	in              []int
	missing, apart  int
}

// pairedLine is an object of it: what each device says.
type pairedLine struct {
	table *opTable
	title bool
	col   int
	name  string
	cells []conceptCell
	rows  []int
	apart bool
}

// joinedRow is a row of the table of all of them.
type joinedRow struct{ card, row int }

// valueRow is an OID, and the varbind each device has at it.
type valueRow struct {
	oid, name string
	in        []int
	apart     bool
	delta, pc float64
	numbers   bool
	power     int // what its MIB counts it in
}

// make works out what the view asks for, again once something it is made of changed.
func (d *devicesCompared) make(u *ui, s *opShown) {
	o := &u.ops
	at := s.pickedAt()
	now := comparedMade{byIndex: o.byIndex.Value, alone: s.alone, view: s.view, same: o.same.Value}
	var who strings.Builder
	for _, i := range at {
		who.WriteString(s.cards[i].res.Target + " ")
		now.versions += s.cards[i].version
	}
	now.who = who.String()
	if s.table != nil {
		now.table = s.table.oid()
	}
	if d.madeFor == now {
		return
	}
	if d.madeFor.who != now.who || d.madeFor.table != now.table || d.madeFor.alone != now.alone {
		d.list, d.side, d.merged, d.raw, d.sorted = kit.Table{}, kit.Table{}, kit.Table{}, kit.Table{}, false
	}
	d.madeFor, d.at, d.linesOf = now, at, ""
	d.version++
	d.cards = d.cards[:0]
	for _, i := range at {
		d.cards = append(d.cards, s.cards[i])
	}
	switch {
	case s.table == nil, s.alone, s.view == viewRaw:
		d.makeValues(s, o.same.Value)
	case s.view == viewTable:
		d.joined = d.joined[:0]
		for i, c := range d.cards {
			for r := range c.pivots[s.table.oid()] {
				d.joined = append(d.joined, joinedRow{i, r})
			}
		}
	default:
		d.pair(s, now.byIndex)
	}
}

// pair puts the instances together, by their names where these say which are the same
// (compare.ByName), by their index otherwise.
func (d *devicesCompared) pair(s *opShown, byIndex bool) {
	named, names := !byIndex, make([][]string, len(d.cards))
	for i, c := range d.cards {
		c.inst.make(s, c)
		named = named && c.inst.named
		for _, r := range c.inst.rows {
			names[i] = append(names[i], r.name)
		}
	}
	d.byName = named && compare.ByName(names)
	d.rows, d.also, d.widest, d.titles = nil, false, [2]int{}, [2]string{}
	where := map[string]int{}
	for i, c := range d.cards {
		for r, inst := range c.inst.rows {
			k := inst.instance
			if d.byName {
				k = inst.name
			}
			p, ok := where[k]
			if !ok {
				p = len(d.rows)
				where[k] = p
				in := slices.Repeat([]int{-1}, len(d.cards))
				d.rows = append(d.rows, pairedRow{key: k, name: inst.name, in: in})
			}
			row := &d.rows[p]
			row.in[i] = r
			switch {
			case !d.byName && inst.name != row.name && !strings.Contains(row.also, inst.name):
				row.also = strings.TrimPrefix(row.also+" · "+inst.name, " · ")
			case row.also == "" && d.byName:
				row.also = inst.also
			}
			d.also = d.also || row.also != ""
			d.widest[0], d.widest[1] = max(d.widest[0], len([]rune(row.name))), max(d.widest[1], len([]rune(row.also)))
		}
		for i, t := range c.inst.titles {
			d.titles[i] = cmpOr(d.titles[i], t)
		}
	}
	for i := range d.rows {
		r := &d.rows[i]
		for _, in := range r.in {
			if in < 0 {
				r.missing++
			}
		}
		if r.missing > 0 {
			continue
		}
		for _, l := range d.linesFor(s, *r) {
			if l.apart {
				r.apart++
			}
		}
	}
}

// linesFor is every object said of a thing, by each device.
func (d *devicesCompared) linesFor(s *opShown, r pairedRow) []pairedLine {
	var out []pairedLine
	tables := s.alike(s.table)
	for _, t := range tables {
		titled := len(tables) == 1
		for col, info := range t.info.Columns {
			l := pairedLine{table: t, col: col, name: info.Name, cells: make([]conceptCell, len(d.cards)), rows: slices.Repeat([]int{-1}, len(d.cards))}
			some, first := false, -1
			// Put together by their index, they are not called alike: their names say so.
			named := !d.byName && info.Name == d.titles[0]
			for i, c := range d.cards {
				if r.in[i] < 0 {
					continue
				}
				if row, ok := c.inst.cells[t.oid()][c.inst.rows[r.in[i]].instance]; ok {
					if cell, ok := c.cellIn(t, row, col); ok {
						l.cells[i], l.rows[i], some = cell, row, true
					}
				}
				if first < 0 {
					first = i
				} else if a, b := l.cells[first], l.cells[i]; !info.IsIndex && !named && compare.Differ(a.typ, a.raw, b.typ, b.raw) {
					l.apart = true
				}
			}
			if !some {
				continue
			}
			if !titled {
				out, titled = append(out, pairedLine{table: t, title: true, name: t.info.Name}), true
			}
			out = append(out, l)
		}
	}
	return out
}

// look works out the lines of the thing chosen: those that differ, or all of them.
func (d *devicesCompared) look(s *opShown, r pairedRow, same bool) {
	k := r.key + strconv.FormatBool(same)
	if d.linesOf == k {
		return
	}
	all := d.linesFor(s, r)
	d.linesOf, d.lines, d.hidden = k, d.lines[:0], 0
	d.moves++
	for i, l := range all {
		if l.title {
			// Kept when something follows it.
			rest := all[i+1:]
			if end := slices.IndexFunc(rest, func(l pairedLine) bool { return l.title }); end >= 0 {
				rest = rest[:end]
			}
			if same || slices.ContainsFunc(rest, func(l pairedLine) bool { return l.apart }) {
				d.lines = append(d.lines, l)
			}
			continue
		}
		if !same && !l.apart {
			d.hidden++
			continue
		}
		d.lines = append(d.lines, l)
	}
}

// makeValues lays the varbinds side by side, by their OID: all of them, or those in no
// table when these are what is looked at.
func (d *devicesCompared) makeValues(s *opShown, same bool) {
	where := map[string]int{}
	d.values, d.left = nil, 0
	var rows []valueRow
	add := func(i, at int, w walkRow) {
		p, ok := where[w.oid]
		if !ok {
			p = len(rows)
			where[w.oid] = p
			rows = append(rows, valueRow{oid: w.oid, name: w.name, power: int(w.power), in: slices.Repeat([]int{-1}, len(d.cards))})
		}
		rows[p].in[i] = at
	}
	for i, c := range d.cards {
		if s.alone && s.view != viewRaw {
			for _, at := range c.alone {
				add(i, at, c.walked[at])
			}
			continue
		}
		for at, w := range c.walked {
			add(i, at, w)
		}
	}
	slices.SortFunc(rows, func(a, b valueRow) int { return kit.NaturalCompare(a.oid, b.oid) })
	for _, r := range rows {
		lo, hi, first := math.Inf(1), math.Inf(-1), walkRow{}
		r.numbers = true
		for i, at := range r.in {
			if at < 0 {
				r.apart, r.numbers = true, false
				continue
			}
			w := d.cards[i].walked[at]
			if first.oid == "" {
				first = w
			} else if compare.Differ(first.typ, first.raw, w.typ, w.raw) {
				r.apart = true
			}
			if n, ok := compareNumber(w.raw); ok && w.typ != "OctetString" {
				lo, hi = min(lo, n), max(hi, n)
			} else {
				r.numbers = false
			}
		}
		if r.numbers {
			r.delta, r.pc = hi-lo, percentApart(hi-lo, lo, hi)
		}
		if !r.apart && !same {
			d.left++
			continue
		}
		d.values = append(d.values, r)
	}
}

// chosen is the thing looked at.
func (d *devicesCompared) chosen() (pairedRow, bool) {
	if at := d.list.Cursor(); at >= 0 && at < len(d.rows) {
		return d.rows[at], true
	}
	return pairedRow{}, false
}

// differ is how many things are not the same everywhere, or not there.
func (d *devicesCompared) differ() int {
	n := 0
	for _, r := range d.rows {
		if r.missing > 0 || r.apart > 0 {
			n++
		}
	}
	return n
}

// listModel is the things there are, and by how much they differ.
func (d *devicesCompared) listModel(u *ui) kit.TableModel {
	th, tr := u.th, u.tr
	cols := []kit.TableColumn{
		{ID: "name", Title: d.titles[0], Width: 120, Grow: float32(min(max(d.widest[0], 8), 40))},
		{ID: "also", Title: d.titles[1], Width: 60, Grow: float32(min(max(d.widest[1], 6), 40))},
		{ID: "apart", Title: tr.T("native.compare.differences"), Width: 116},
	}
	if !d.also {
		cols = slices.Delete(cols, 1, 2)
	}
	last := len(cols) - 1
	said := func(row, col int) string {
		r := d.rows[row]
		switch {
		case col == 0:
			return r.name
		case col < last:
			return r.also
		case r.missing > 0:
			return tr.T("native.compare.missing", "count", len(d.cards)-r.missing, "total", len(d.cards))
		case r.apart > 0:
			return count(r.apart)
		}
		return "="
	}
	return kit.TableModel{
		Columns: cols, Rows: len(d.rows), Version: d.version,
		Key:  func(row int) any { return d.rows[row].key },
		Text: said,
		SortKey: func(row, col int) string {
			r := d.rows[row]
			switch {
			case col < last:
				return said(row, col)
			case r.missing > 0:
				return "0.5" // after what differs, before what is the same
			}
			return strconv.Itoa(r.apart)
		},
		Cell: func(gtx C, row, col int) D {
			r, text := d.rows[row], said(row, col)
			switch {
			case col == 0:
				return th.Label(13, th.C.Text, text).Medium().Layout(gtx)
			case col < last:
				return th.Label(12, th.C.Muted, text).Layout(gtx)
			case r.missing > 0:
				return th.Label(12, th.C.Muted, text).Layout(gtx)
			case r.apart > 0:
				return th.Label(13, th.C.Warn, text).Medium().Layout(gtx)
			}
			return th.Label(13, th.C.Muted, text).Layout(gtx)
		},
	}
}

// deviceColumns are a column for each device compared, wide enough for what is under it.
func (d *devicesCompared) deviceColumns(u *ui, longest func(i int) int) []kit.TableColumn {
	out := make([]kit.TableColumn, len(d.cards))
	for i, c := range d.cards {
		name := u.deviceNamed(c)
		out[i] = kit.TableColumn{ID: "device " + strconv.Itoa(i), Title: name, Width: max(130, fitted(u.th, name, longest(i))), Grow: 1, Mono: true}
	}
	return out
}

// sideModel is the one chosen, a line an object and a column a device.
func (d *devicesCompared) sideModel(u *ui) kit.TableModel {
	th, tr := u.th, u.tr
	cols := append([]kit.TableColumn{{ID: "object", Title: tr.T("native.results.object"), Width: 170, NoSort: true}},
		d.deviceColumns(u, func(i int) int {
			wide := 0
			for _, l := range d.lines {
				if !l.title {
					wide = max(wide, len([]rune(l.cells[i].value))+3)
				}
			}
			return wide
		})...)
	for i := range cols {
		cols[i].NoSort = true
	}
	return kit.TableModel{
		Columns: cols, Rows: len(d.lines), Version: d.version<<16 + d.moves,
		Key: func(row int) any { return d.lines[row].table.oid() + " " + d.lines[row].name },
		Text: func(row, col int) string {
			if l := d.lines[row]; col == 0 {
				return l.name
			} else if !l.title {
				return l.cells[col-1].value
			}
			return ""
		},
		Across: func(row int) bool { return d.lines[row].title },
		Heading: func(gtx C, row int) D {
			return layout.Inset{Left: 8, Top: 6, Bottom: 6}.Layout(gtx, th.Label(12, th.C.Muted, d.lines[row].name).Bold().Layout)
		},
		Tint: func(row int) (color.NRGBA, bool) {
			return kit.Mix(th.C.Warn, th.C.Bg, 0.12), u.ops.same.Value && d.lines[row].apart
		},
		Cell: func(gtx C, row, col int) D {
			l := d.lines[row]
			if col == 0 {
				return th.Label(13, th.C.Name, l.name).Layout(gtx)
			}
			cell, c := l.cells[col-1], d.cards[col-1]
			if cell.oid == "" {
				return th.Code(13, th.C.Muted, "-").Layout(gtx)
			}
			return u.writable(gtx, c, cell.oid, func() { u.writeCell(c, l.table, l.rows[col-1], l.col) },
				func(gtx C) D { return u.valueCell(gtx, c, l.table.info.Columns[l.col], cell) })
		},
	}
}

// mergedModel is the table with the rows of every device, whose name comes first.
func (d *devicesCompared) mergedModel(u *ui, t *opTable) kit.TableModel {
	th := u.th
	m := u.rowsModel(t, len(d.joined), d.version, func(r int) (*resultCard, int) { j := d.joined[r]; return d.cards[j.card], j.row })
	wide := 0
	for _, c := range d.cards {
		wide = max(wide, len([]rune(u.deviceNamed(c))))
	}
	title := u.tr.T("native.results.device")
	text, sortKey, cell := m.Text, m.SortKey, m.Cell
	m.Columns = append([]kit.TableColumn{{ID: "device", Title: title, Width: fitted(th, title, wide)}}, m.Columns...)
	name := func(r int) string { return u.deviceNamed(d.cards[d.joined[r].card]) }
	m.Key = func(r int) any {
		c := d.cards[d.joined[r].card]
		return c.res.Target + " " + c.pivots[t.oid()][d.joined[r].row].instance
	}
	m.Text = func(r, col int) string {
		if col == 0 {
			return name(r)
		}
		return text(r, col-1)
	}
	m.SortKey = func(r, col int) string {
		if col == 0 {
			return name(r)
		}
		return sortKey(r, col-1)
	}
	m.Cell = func(gtx C, r, col int) D {
		if col == 0 {
			return th.Label(13, th.C.Text, name(r)).Medium().Layout(gtx)
		}
		return cell(gtx, r, col-1)
	}
	return m
}

// valueModel is the varbinds, an OID a line, and how far apart the numbers are.
func (d *devicesCompared) valueModel(u *ui) kit.TableModel {
	th, tr := u.th, u.tr
	name, oid := 0, 0
	for _, r := range d.values {
		name, oid = max(name, len([]rune(r.name))), max(oid, len(r.oid))
	}
	cols := []kit.TableColumn{
		{ID: "name", Title: tr.T("common.name"), Width: max(170, fitted(th, "", name)), Mono: true},
	}
	cols = append(cols, d.deviceColumns(u, func(int) int { return 24 })...)
	end := len(cols)
	cols = append(cols,
		kit.TableColumn{ID: "delta", Title: tr.T("results.delta"), Width: 90, Mono: true, End: true},
		kit.TableColumn{ID: "percent", Title: tr.T("results.percentDiff"), Width: 80, Mono: true, End: true},
		kit.TableColumn{ID: "oid", Title: tr.T("common.oid"), Width: fitted(th, tr.T("common.oid"), oid), Mono: true})
	text := func(row, col int) string {
		r := d.values[row]
		switch {
		case col == 0:
			return cmpOr(r.name, r.oid)
		case col < end:
			if at := r.in[col-1]; at >= 0 {
				return d.cards[col-1].walked[at].value
			}
			return "-"
		case col == end+2:
			return r.oid
		case !r.numbers || r.delta == 0:
			return ""
		case col == end:
			return howFar(r.delta, r.power, -1)
		}
		return strconv.FormatFloat(r.pc, 'f', 1, 64) + " %"
	}
	return kit.TableModel{
		Columns: cols, Rows: len(d.values), Version: d.version,
		Key:  func(row int) any { return d.values[row].oid },
		Text: text,
		SortKey: func(row, col int) string {
			r := d.values[row]
			switch {
			case col == end && r.numbers:
				return strconv.FormatFloat(r.delta, 'f', 6, 64)
			case col == end+1 && r.numbers:
				return strconv.FormatFloat(r.pc, 'f', 6, 64)
			}
			return text(row, col)
		},
		Blank: func(row, col int) bool { return text(row, col) == "" },
		Tint: func(row int) (color.NRGBA, bool) {
			return kit.Mix(th.C.Warn, th.C.Bg, 0.12), u.ops.same.Value && d.values[row].apart
		},
		Cell: func(gtx C, row, col int) D {
			r, said := d.values[row], text(row, col)
			size := unit.Sp(th.TextSize - 1)
			switch {
			case col == 0:
				return th.Code(size, th.C.Accent, said).Layout(gtx)
			case col >= end:
				return th.Code(size, th.C.Muted, said).Layout(gtx)
			case r.in[col-1] < 0:
				return th.Code(size, th.C.Muted, said).Layout(gtx)
			}
			c, at := d.cards[col-1], r.in[col-1]
			return u.writable(gtx, c, r.oid, func() { u.writeVarbind(c, at) },
				func(gtx C) D { return u.marked(gtx, c.changed[r.oid], th.Code(size, th.C.Text, said).Layout) })
		},
	}
}

// comparedUpdate reads the view on screen.
func (u *ui) comparedUpdate(gtx C, s *opShown) {
	o := &u.ops
	d := &o.compared
	d.make(u, s)
	o.same.Update(gtx)
	o.byIndex.Update(gtx)
	menu := func(card int, t *opTable, row, col int) {
		o.cell = cellAsk{card: card, table: t, row: row, col: col}
		o.cellMenu.Open(u.th)
	}
	copied := func(t *kit.Table, m kit.TableModel, ev kit.TableEvent) {
		if ev.Kind == kit.TableKey && ev.Name == "C" {
			u.copyAs(gtx, t.Copy(m), u.tr.T("results.comparison"))
		}
	}
	for _, ev := range d.list.Update(gtx) {
		copied(&d.list, d.listModel(u), ev)
	}
	for _, ev := range d.side.Update(gtx) {
		copied(&d.side, d.sideModel(u), ev)
		if ev.Row < 0 || ev.Row >= len(d.lines) || ev.Col < 1 || d.lines[ev.Row].title || d.lines[ev.Row].rows[ev.Col-1] < 0 {
			continue
		}
		l, i := d.lines[ev.Row], ev.Col-1
		switch ev.Kind {
		case kit.TableMenu:
			menu(d.at[i], l.table, l.rows[i], len(l.table.indexTitles(""))+l.col)
		case kit.TableDouble:
			u.writeOrUseCell(d.cards[i], l.table, l.rows[i], len(l.table.indexTitles(""))+l.col, l.cells[i])
		}
	}
	for _, ev := range d.merged.Update(gtx) {
		copied(&d.merged, d.mergedModel(u, s.table), ev)
		if ev.Row < 0 || ev.Row >= len(d.joined) || s.table == nil {
			continue
		}
		j := d.joined[ev.Row]
		cell, ok := s.table.cellAt(d.cards[j.card], j.row, ev.Col-1)
		switch {
		case ev.Kind == kit.TableMenu:
			menu(d.at[j.card], s.table, j.row, max(ev.Col-1, 0))
		case ev.Kind == kit.TableDouble && ok:
			u.writeOrUseCell(d.cards[j.card], s.table, j.row, ev.Col-1, cell)
		}
	}
	for _, ev := range d.raw.Update(gtx) {
		copied(&d.raw, d.valueModel(u), ev)
		if ev.Row < 0 || ev.Row >= len(d.values) || ev.Col < 1 || ev.Col > len(d.cards) || ev.Kind == kit.TableKey {
			continue
		}
		if i := ev.Col - 1; d.values[ev.Row].in[i] >= 0 {
			u.varbindDone(gtx, d.at[i], d.cards[i], ev, d.values[ev.Row].in[i], func() string { return "" })
		}
	}
}

// comparedView draws it.
func (u *ui) comparedView(gtx C, s *opShown) D {
	o := &u.ops
	d := &o.compared
	d.make(u, s)
	th, tr := u.th, u.tr
	raw := s.table == nil || s.alone || s.view == viewRaw
	switch {
	case !raw && s.view == viewTable:
		return u.underSearch(gtx, &d.merged, d.mergedModel(u, s.table), tr.T("results.filterPlaceholder"))
	case len(d.cards) > sideMost:
		return layout.Inset{Top: 14}.Layout(gtx, th.Label(14, th.C.Muted, tr.T("native.compare.tooMany", "count", sideMost)).Wrapped(3).Layout)
	case raw:
		table := th.Table(&d.raw, d.valueModel(u))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { return table.SearchField(gtx, tr.T("results.filterPlaceholder")) }),
					layout.Rigid(layout.Spacer{Width: 14}.Layout),
					layout.Rigid(u.sameSwitch(d.left)))
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, func(gtx C) D {
				if len(d.values) == 0 {
					return th.Label(13, th.C.Muted, tr.T("native.compare.identical")).Layout(gtx)
				}
				return table.Layout(gtx)
			}))
	}
	list := d.listModel(u)
	if !d.sorted {
		// What differs first, which is what a comparison is for.
		d.sorted, d.list.Sort = true, kit.TableSort{On: true, Col: len(list.Columns) - 1, Desc: true}
	}
	table := th.Table(&d.list, list)
	if _, ok := d.chosen(); !ok && d.list.Shown() > 0 {
		d.list.Select(d.rows[d.list.Rows()[0]].key)
	}
	things := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return table.SearchField(gtx, tr.T("native.results.findInstance")) }),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, table.Layout))
	}
	side := func(gtx C) D { return u.pairView(gtx, s, d) }
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < twoSides {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(0.4, things), layout.Rigid(layout.Spacer{Height: 12}.Layout), layout.Flexed(0.6, side))
	}
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			w := min(gtx.Dp(400), gtx.Constraints.Max.X*2/5)
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
			return things(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 20}.Layout),
		layout.Flexed(1, side))
}

// sameSwitch shows what is the same everywhere as well.
func (u *ui) sameSwitch(hidden int) layout.Widget {
	label := u.tr.T("native.compare.everything")
	if !u.ops.same.Value && hidden > 0 {
		label = u.tr.T("native.compare.everythingOf", "count", hidden)
	}
	return u.th.Checkbox(&u.ops.same, label).Layout
}

// pairView is the thing chosen, on each device.
func (u *ui) pairView(gtx C, s *opShown, d *devicesCompared) D {
	th, tr := u.th, u.tr
	r, ok := d.chosen()
	if !ok {
		return th.Label(13, th.C.Muted, tr.T("common.noResults")).Layout(gtx)
	}
	// What one device alone has is shown whole.
	d.look(s, r, u.ops.same.Value || r.missing == len(d.cards)-1)
	table := th.Table(&d.side, d.sideModel(u))
	body := table.Layout
	if len(d.lines) == 0 {
		body = th.Label(13, th.C.Muted, tr.T("native.compare.identical")).Wrapped(3).Layout
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(th.Label(18, th.C.Text, r.name).Bold().Layout),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Flexed(1, th.Label(13, th.C.Muted, r.also).Layout))
				}),
				layout.Rigid(u.sameSwitch(d.hidden)))
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Flexed(1, body))
}

// grid is the comparison for a file: every thing and every object of the tables
// looked at, or the values as they are listed.
func (d *devicesCompared) grid(u *ui, s *opShown) [][]string {
	d.make(u, s)
	tr := u.tr
	raw := s.table == nil || s.alone || s.view == viewRaw
	switch {
	case raw:
		return d.raw.Grid(d.valueModel(u), nil)
	case s.view == viewTable:
		return d.merged.Grid(d.mergedModel(u, s.table), nil)
	}
	head := []string{cmpOr(d.titles[0], tr.T("results.index")), tr.T("native.results.table"), tr.T("native.results.object")}
	for _, c := range d.cards {
		head = append(head, u.deviceNamed(c))
	}
	out := [][]string{head}
	for _, r := range d.rows {
		for _, l := range d.linesFor(s, r) {
			if l.title || !l.apart && !u.ops.same.Value {
				continue
			}
			row := []string{r.name, l.table.info.Name, l.name}
			for _, cell := range l.cells {
				row = append(row, cell.raw)
			}
			out = append(out, row)
		}
	}
	return out
}

// tablesListed are the tables in the order they are offered, and from which on they are not
// on every device compared.
func (s *opShown) tablesListed() (list []*opTable, partly int) {
	if s.across != acrossPicked {
		return s.tables, -1
	}
	var some []*opTable
	at := s.pickedAt()
	for _, t := range s.tables {
		has := 0
		for _, i := range at {
			if len(s.cards[i].pivots[t.oid()]) > 0 {
				has++
			}
		}
		if has == len(at) {
			list = append(list, t)
		} else if has > 0 || t == s.table {
			some = append(some, t)
		}
	}
	if len(some) == 0 {
		return list, -1
	}
	return append(list, some...), len(list)
}

// rowsOfTable says how many rows a table has: on each device, when several are compared.
func (s *opShown) rowsOfTable(t *opTable) string {
	if s.across != acrossPicked {
		return count(len(s.card().pivots[t.oid()]))
	}
	at := s.pickedAt()
	if len(at) > 3 {
		n := 0
		for _, i := range at {
			n += len(s.cards[i].pivots[t.oid()])
		}
		return count(n)
	}
	parts := make([]string, len(at))
	for k, i := range at {
		parts[k] = count(len(s.cards[i].pivots[t.oid()]))
	}
	return strings.Join(parts, " / ")
}

// comparedSaid is the figures of the comparison, for the line over it.
func (u *ui) comparedSaid(s *opShown, add func(string)) {
	tr, d := u.tr, &u.ops.compared
	d.make(u, s)
	switch {
	case s.table == nil, s.alone, s.view == viewRaw:
		add(tr.T("native.compare.valuesApart", "count", len(d.values)))
	case s.view == viewTable:
		add(tr.T("native.compare.rows", "count", len(d.joined)))
	default:
		add(tr.T("native.compare.apart", "count", d.differ(), "total", len(d.rows)))
	}
}
