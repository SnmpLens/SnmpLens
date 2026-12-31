package native

import (
	"cmp"
	"slices"
	"strings"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// What a walk came through: every conceptual table it holds values of, and the values
// that are in none. A walk of interfaces begins with ifNumber, one of ifMIB goes through
// two tables, one of mib-2 through a dozen: each is one press away.

// resultsView is how a walk of tables is shown.
type resultsView string

const (
	viewTable    resultsView = ""
	viewInstance resultsView = "instance"
	viewRaw      resultsView = "raw"
)

// resultsViews are the views, in the order they are offered.
var resultsViews = [...]resultsView{viewInstance, viewTable, viewRaw}

// aloneFirst is how many values a walk begins with, in no table, for them to be what is
// shown first: system has seven and then sysORTable. A lone ifNumber is passed over.
const aloneFirst = 3

// tabled says that the walk is drawn as the table chosen.
func (s *opShown) tabled() bool { return s.table != nil && s.view == viewTable }

// chosenTable is the table the fields came from, "" when what is chosen in the tree is none.
func chosenTable(n *mib.Node) string {
	if n != nil && (n.MibType == "Table" || n.MibType == "Row") {
		return strings.TrimPrefix(n.Oid, ".")
	}
	return ""
}

// findTables finds the tables the walk came through and pivots every target's varbinds
// into them. The one looked at is the one chosen in the tree, or the first; a GETBULK
// goes on past what was asked, and has the chosen one alone. asked is the OID walked, ""
// for no matter: one column's is drawn as the index and that column.
func (s *opShown) findTables(src operationSource, n *mib.Node, asked string) {
	s.tables, s.table, s.alone = nil, nil, false
	chosen := chosenTable(n)
	if chosen != "" {
		chosen = tableNamed(src, chosen)
	}
	var infos []mib.TableInfo
	if s.kind == opWalk {
		var oids []string
		for _, c := range s.cards {
			for _, w := range c.walked {
				oids = append(oids, w.oid)
			}
		}
		infos = src.TablesOf(oids)
	}
	if len(infos) == 0 && chosen != "" {
		// One with nothing in it is drawn empty: its first row is made from there.
		if info, err := src.MibTable(chosen); err == nil && info != nil && len(info.Columns) > 0 {
			infos = []mib.TableInfo{*info}
		}
	}
	for i := range infos {
		info := columnAlone(&infos[i], asked)
		s.tables = append(s.tables, &opTable{info: info, kin: info.IndexKey()})
	}
	if len(s.tables) == 0 {
		return
	}
	s.pivot()
	for _, t := range s.tables {
		s.decode(src, t)
		t.measure(s.cards)
	}
	at := max(0, slices.IndexFunc(s.tables, func(t *opTable) bool { return t.oid() == chosen }))
	s.look(s.tables[at])
	s.alone = s.tables[at].oid() != chosen && s.beginsAlone()
}

// tableNamed is the OID of the table oid names, or names a part of.
func tableNamed(src operationSource, oid string) string {
	info, err := src.MibTable(oid)
	if err != nil || info == nil {
		return oid
	}
	return strings.TrimPrefix(info.Oid, ".")
}

func (t *opTable) oid() string { return strings.TrimPrefix(t.info.Oid, ".") }

// pivot puts each varbind under its column, the rows by instance in the order the walk
// met them, and aside those of no column.
func (s *opShown) pivot() {
	type place struct{ table, column int }
	where := map[string]place{}
	for i, t := range s.tables {
		for j, col := range t.info.Columns {
			where[strings.TrimPrefix(col.Oid, ".")] = place{i, j}
		}
	}
	for _, c := range s.cards {
		if !c.walk {
			continue
		}
		rows := make([][]conceptRow, len(s.tables))
		at := make([]map[string]int, len(s.tables))
		for i := range at {
			at[i] = map[string]int{}
		}
		c.alone = nil
		last, col := place{}, "" // a walk stays in a column for as long as it has rows
		for i, w := range c.walked {
			oid := strings.TrimPrefix(w.oid, ".")
			if col == "" || !strings.HasPrefix(oid, col+".") {
				col = ""
				for up := oid; col == ""; {
					cut := strings.LastIndexByte(up, '.')
					if cut < 0 {
						break
					}
					up = up[:cut]
					if p, ok := where[up]; ok {
						last, col = p, up
					}
				}
			}
			if col == "" {
				c.alone = append(c.alone, i)
				continue
			}
			inst, t := oid[len(col)+1:], last.table
			r, seen := at[t][inst]
			if !seen {
				r = len(rows[t])
				at[t][inst] = r
				rows[t] = append(rows[t], conceptRow{instance: inst, cells: map[string]conceptCell{}})
			}
			rows[t][r].cells[s.tables[t].info.Columns[last.column].Oid] = conceptCell{oid: w.oid, value: w.value, raw: w.raw, typ: w.typ}
		}
		c.pivots = make(map[string][]conceptRow, len(s.tables))
		for i, t := range s.tables {
			c.pivots[t.oid()] = rows[i]
		}
	}
}

// decode reads the instances of one table, those of every target at once: two switches
// rarely number their interfaces alike.
func (s *opShown) decode(src operationSource, t *opTable) {
	var instances []string
	seen := map[string]bool{}
	for _, c := range s.cards {
		for _, r := range c.pivots[t.oid()] {
			if !seen[r.instance] {
				seen[r.instance] = true
				instances = append(instances, r.instance)
			}
		}
	}
	if len(instances) == 0 {
		return
	}
	decoded := make(map[string]mib.DecodedIndex, len(instances))
	for _, d := range src.MibDecodeIndexes(t.info.Oid, instances) {
		decoded[d.Raw] = d
		t.usable = t.usable || (d.Error == "" && len(d.Parts) > 0)
	}
	t.usable = t.usable && len(t.info.Index) > 0
	for _, c := range s.cards {
		rows := c.pivots[t.oid()]
		for i := range rows {
			if d, ok := decoded[rows[i].instance]; ok {
				rows[i].err = d.Error
				if t.usable && d.Error == "" && len(d.Parts) > 0 {
					rows[i].parts = d.Parts
				}
			}
		}
	}
}

// look has t be the table drawn.
func (s *opShown) look(t *opTable) {
	if s.table != nil && s.table.oid() != t.oid() {
		for _, c := range s.cards {
			c.ctable = kit.Table{}
		}
	}
	s.table, s.alone = t, false
	for _, c := range s.cards {
		c.rows = c.pivots[t.oid()]
		c.version++
	}
}

// beginsAlone says that the first answer begins with values of no table, enough of them to
// be what was asked for.
func (s *opShown) beginsAlone() bool {
	for _, c := range s.cards {
		if len(c.walked) > 0 {
			return len(c.alone) >= aloneFirst && c.alone[aloneFirst-1] == aloneFirst-1
		}
	}
	return false
}

// hasAlone says that some value is in no table.
func (s *opShown) hasAlone() bool {
	return slices.ContainsFunc(s.cards, func(c *resultCard) bool { return len(c.alone) > 0 })
}

// alike are the tables of the walk with a row for the same things as t, t among them.
func (s *opShown) alike(t *opTable) []*opTable {
	var out []*opTable
	for _, o := range s.tables {
		if o.kin == t.kin {
			out = append(out, o)
		}
	}
	return out
}

// takeTables takes the tables of what was read again: the one looked at stays, and so
// does a table only a device that missed the round has rows of.
func (s *opShown) takeTables(next *opShown) {
	if len(next.tables) == 0 {
		return
	}
	find := func(in []*opTable, oid string) *opTable {
		if i := slices.IndexFunc(in, func(t *opTable) bool { return t.oid() == oid }); i >= 0 {
			return in[i]
		}
		return nil
	}
	var tables []*opTable
	for _, was := range s.tables {
		if t := find(next.tables, was.oid()); t != nil {
			t.noNarrower(was)
			tables = append(tables, t)
		} else if slices.ContainsFunc(s.cards, func(c *resultCard) bool { return len(c.pivots[was.oid()]) > 0 }) {
			tables = append(tables, was)
		}
	}
	for _, t := range next.tables {
		if find(tables, t.oid()) == nil {
			tables = append(tables, t)
		}
	}
	at, alone := next.table, next.alone
	if s.table != nil {
		at, alone = cmp.Or(find(tables, s.table.oid()), next.table), s.alone
	}
	s.tables, s.table = tables, nil
	s.look(at)
	s.alone = alone
}
