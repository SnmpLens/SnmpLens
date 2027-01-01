package native

import (
	"cmp"
	"slices"
	"strings"

	"gioui.org/layout"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// A walk's varbinds an instance at a time: a walk goes through a table column by column, so
// what is said of one interface is as many lines apart as there are interfaces. Each
// instance is a title that folds, over every varbind of it, from every table indexed alike.

// rawView is a card's.
type rawView struct {
	groups  []rawGroup
	folded  map[string]bool
	lines   []int // a varbind's place in the walk, or below zero, -1-g for the title of group g
	madeFor rawMade
	changes int // how many times what is folded changed
}

type rawMade struct {
	version, changes int
	searched, flat   bool
}

type rawGroup struct {
	id, name, also, says string
	rows                 []int
}

// make puts the varbinds in their groups, in the order the walk met them.
func (v *rawView) make(u *ui, s *opShown, c *resultCard) {
	now := rawMade{c.version, v.changes, strings.TrimSpace(c.table.Search.Text()) != "", !u.ops.grouped.Value}
	if v.madeFor == now && v.lines != nil {
		return
	}
	if v.groups == nil || v.madeFor.version != now.version {
		v.groups = groupsOf(u, s, c)
	}
	v.madeFor = now
	v.lines = make([]int, 0, len(c.walked)+len(v.groups))
	if now.flat {
		for i := range c.walked {
			v.lines = append(v.lines, i)
		}
		return
	}
	for g, group := range v.groups {
		v.lines = append(v.lines, -1-g)
		// What is searched for is found in what is folded too.
		if now.searched || !v.folded[group.id] {
			v.lines = append(v.lines, group.rows...)
		}
	}
}

func groupsOf(u *ui, s *opShown, c *resultCard) []rawGroup {
	at := map[string]int{} // a varbind's place, by its OID
	for i, w := range c.walked {
		at[w.oid] = i
	}
	var out []rawGroup
	if len(c.alone) > 0 {
		out = append(out, rawGroup{id: "", name: u.tr.T("native.results.alone"), rows: c.alone})
	}
	done := map[string]bool{}
	for _, t := range s.tables {
		if done[t.kin] {
			continue
		}
		done[t.kin] = true
		kin := &opShown{tables: s.tables, table: t}
		var v instanceView
		v.make(kin, c)
		tables := kin.alike(t)
		for _, r := range v.rows {
			g := rawGroup{id: t.kin + " " + r.instance, name: r.name, also: r.also}
			var in []string
			for _, t := range tables {
				row, ok := v.cells[t.oid()][r.instance]
				if !ok {
					continue
				}
				in = append(in, t.info.Name)
				for _, col := range t.info.Columns {
					if cell, ok := c.pivots[t.oid()][row].cells[col.Oid]; ok {
						g.rows = append(g.rows, at[cell.oid])
					}
				}
			}
			slices.Sort(g.rows)
			g.says = strings.Join(in, " + ")
			if r.instance != r.name {
				g.says += " · " + r.instance
			}
			out = append(out, g)
		}
	}
	slices.SortStableFunc(out, func(a, b rawGroup) int { return cmp.Compare(startOf(a.rows), startOf(b.rows)) })
	return out
}

// startOf is where a group begins in the walk.
func startOf(rows []int) int {
	if len(rows) == 0 {
		return 0
	}
	return rows[0]
}

// at is the varbind drawn on row of the table, -1 for a title.
func (v *rawView) at(row int) int {
	if row < 0 || row >= len(v.lines) {
		return -1
	}
	return max(v.lines[row], -1)
}

// fold folds or opens the group whose title is on row.
func (v *rawView) fold(row int) {
	if row < 0 || row >= len(v.lines) || v.lines[row] >= 0 {
		return
	}
	if v.folded == nil {
		v.folded = map[string]bool{}
	}
	k := v.groups[-1-v.lines[row]].id
	v.folded[k] = !v.folded[k]
	v.changes++
}

func (v *rawView) foldEvery(on bool) {
	v.folded = map[string]bool{}
	if on {
		for _, g := range v.groups {
			v.folded[g.id] = true
		}
	}
	v.changes++
}

// grouped is the model of the varbinds with the titles in their places.
func (v *rawView) grouped(u *ui, c *resultCard, m kit.TableModel) kit.TableModel {
	th := u.th
	text, sortKey, cell := m.Text, m.SortKey, m.Cell
	title := func(row int) *rawGroup {
		if l := v.lines[row]; l < 0 {
			return &v.groups[-1-l]
		}
		return nil
	}
	m.Rows = len(v.lines)
	m.Version = m.Version<<16 + v.changes<<2
	if v.madeFor.searched {
		m.Version |= 1
	}
	if v.madeFor.flat {
		m.Version |= 2
	}
	m.Key = func(row int) any {
		if g := title(row); g != nil {
			return g.id
		}
		return v.lines[row]
	}
	m.Text = func(row, col int) string {
		if title(row) != nil {
			return ""
		}
		return text(v.lines[row], col)
	}
	m.SortKey = func(row, col int) string {
		if title(row) != nil {
			return ""
		}
		return sortKey(v.lines[row], col)
	}
	if cell != nil {
		m.Cell = func(gtx C, row, col int) D { return cell(gtx, v.lines[row], col) }
	}
	if v.madeFor.flat {
		return m
	}
	m.Across = func(row int) bool { return v.lines[row] < 0 }
	m.Open = func(row int) (open, folds bool) { return !v.folded[title(row).id], !v.madeFor.searched }
	m.Heading = func(gtx C, row int) D {
		g := title(row)
		glyph := "chevron-down"
		if v.folded[g.id] && !v.madeFor.searched {
			glyph = "chevron-right"
		}
		return layout.Inset{Left: 8, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 14, th.C.Muted) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Label(13, th.C.Text, g.name).Bold().Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Label(12, th.C.TextLight, g.also).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, th.Label(12, th.C.Muted, g.says).Layout),
				layout.Rigid(th.Label(12, th.C.Muted, count(len(g.rows))).Layout),
			)
		})
	}
	return m
}
