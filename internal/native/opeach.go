package native

import (
	"strconv"

	"gioui.org/layout"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

// What a few objects are on several devices is one table: a line for each device and
// object. A card each said the same words over and over, and a hundred devices were a
// hundred cards.

// eachView is that table.
type eachView struct {
	table kit.Table
	lines []eachLine
	// widest are the longest device, object and value, in characters.
	widest [3]int
	// timed says that some answer took long enough to be measured.
	timed   bool
	version int
	madeFor eachMade
}

type eachMade struct {
	cards, version, at int
	anon               bool
	loads              int
}

// eachLine is an object of a card, by its place in it, below zero when it gave none.
type eachLine struct{ card, at int }

// make lists the lines, again once a card changed.
func (v *eachView) make(u *ui, s *opShown) {
	now := eachMade{cards: len(s.cards), anon: u.anon.on, loads: s.loads}
	for _, c := range s.cards {
		now.version += c.version
		if c.missed != "" {
			now.at++
		}
	}
	if v.lines != nil && v.madeFor == now {
		return
	}
	v.madeFor = now
	v.version++
	v.lines, v.widest, v.timed = make([]eachLine, 0, len(s.cards)), [3]int{}, false
	for i, c := range s.cards {
		v.timed = v.timed || c.res.ResponseTimeMs > 0
		if len(c.walked) == 0 || c.res.Error != "" {
			v.lines = append(v.lines, eachLine{i, -1})
		}
		for j := range c.walked {
			if c.res.Error == "" {
				v.lines = append(v.lines, eachLine{i, j})
			}
		}
	}
	for _, l := range v.lines {
		for col := range v.widest {
			v.widest[col] = max(v.widest[col], len([]rune(l.text(u, s, col))))
		}
	}
}

// The columns.
const (
	eachDevice = iota
	eachObject
	eachValue
	eachTime
)

// text is what a line says in a column.
func (l eachLine) text(u *ui, s *opShown, col int) string {
	c := s.cards[l.card]
	switch col {
	case eachDevice:
		return u.anon.shownAs(c.res.Target, c.label)
	case eachTime:
		if c.res.ResponseTimeMs == 0 {
			return ""
		}
		return count(int(c.res.ResponseTimeMs)) + " ms"
	}
	if l.at < 0 {
		if col == eachValue {
			return u.silent(c)
		}
		return ""
	}
	r := c.walked[l.at]
	if col == eachObject {
		return cmpOr(r.name, r.oid)
	}
	return r.value
}

// silent is why a device gave nothing, in words.
func (u *ui) silent(c *resultCard) string {
	if c.res.Error == snmp.Stopped {
		return u.whyCut(c.kind, c.res.Error)
	}
	return c.res.Error
}

func (u *ui) eachModel(s *opShown) kit.TableModel {
	v := &s.each
	v.make(u, s)
	th, tr := u.th, u.tr
	line := func(row int) (eachLine, *resultCard) { l := v.lines[row]; return l, s.cards[l.card] }
	cols := []kit.TableColumn{
		{ID: "device", Title: tr.T("native.results.device"), Width: 22 + max(150, fitted(th, "", v.widest[eachDevice]))},
		{ID: "object", Title: tr.T("native.results.object"), Width: max(150, fitted(th, "", v.widest[eachObject])), Mono: true},
		{ID: "value", Title: tr.T("common.value"), Width: 220, Grow: 1, Mono: true},
		{ID: "time", Title: tr.T("native.results.took"), Width: 90},
	}
	if !v.timed {
		cols = cols[:eachTime]
	}
	return kit.TableModel{
		Columns: cols,
		Rows:    len(v.lines), Version: v.version,
		Key: func(row int) any {
			l, c := line(row)
			if l.at < 0 {
				return c.res.Target
			}
			return c.res.Target + " " + c.walked[l.at].oid
		},
		Text: func(row, col int) string { return v.lines[row].text(u, s, col) },
		SortKey: func(row, col int) string {
			l, c := line(row)
			switch {
			case col == eachTime:
				return strconv.FormatInt(c.res.ResponseTimeMs, 10)
			case col == eachValue && l.at >= 0:
				return c.walked[l.at].raw
			}
			return l.text(u, s, col)
		},
		Also: func(row int) []string {
			l, c := line(row)
			also := []string{c.res.Target}
			if u.anon.on {
				also = nil
			}
			if l.at >= 0 {
				r := c.walked[l.at]
				also = append(also, r.oid, r.typ, r.raw)
			}
			return also
		},
		Cell: func(gtx C, row, col int) D {
			l, c := line(row)
			said := l.text(u, s, col)
			switch col {
			case eachDevice:
				glyph, ink := "circle-check", th.C.Good
				switch {
				case c.res.Error == snmp.Stopped:
					glyph, ink = "square", th.C.Warn
				case c.res.Error != "":
					glyph, ink = "circle-x", th.C.Bad
				case c.missed != "" || c.res.Partial != "":
					glyph, ink = "triangle-alert", th.C.Warn
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, ink) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, th.Label(13, th.C.Text, said).Layout))
			case eachObject:
				name := th.Code(13, th.C.Name, said).Layout
				if l.at < 0 || !c.walked[l.at].short {
					return name(gtx)
				}
				return u.findable(gtx, c, c.walked[l.at].oid, name)
			case eachTime:
				return th.Label(12, th.C.Muted, said).Layout(gtx)
			}
			if l.at < 0 {
				return th.Label(13, th.C.Bad, said).Layout(gtx)
			}
			r := c.walked[l.at]
			if r.typ == "Error" {
				return th.Label(13, th.C.Bad, r.value).Layout(gtx)
			}
			return u.writable(gtx, c, r.oid, func() { u.writeVarbind(c, l.at) }, func(gtx C) D {
				return u.marked(gtx, c.changed[r.oid], th.Code(13, th.C.Text, r.value).Layout)
			})
		},
	}
}

// eachView draws it.
func (u *ui) eachView(gtx C, s *opShown) D {
	return u.underSearch(gtx, &s.each.table, u.eachModel(s), u.tr.T("results.filterPlaceholder"))
}

// eachUpdate reads it: a line's menu is a varbind's.
func (u *ui) eachUpdate(gtx C, s *opShown) {
	for _, ev := range s.each.table.Update(gtx) {
		l := eachLine{0, -1}
		if ev.Row >= 0 && ev.Row < len(s.each.lines) {
			l = s.each.lines[ev.Row]
		}
		u.varbindDone(gtx, l.card, s.cards[l.card], ev, l.at, func() string { return s.each.table.Copy(u.eachModel(s)) })
	}
}
