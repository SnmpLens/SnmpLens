package kit

import (
	"strings"

	"SnmpLens/internal/native/a11y"
)

// What a table says to a screen reader. A line is read as its cells, each after the title
// of its column: whoever hears the fifth value of a line does not see what is over it.

// words is what a cell says: its text, which is what the search finds, or nothing for a
// box to tick, which its line says.
func (s TableStyle) words(row, col int) string {
	if s.m.Columns[col].Tick || s.m.Text == nil {
		return ""
	}
	return strings.TrimSpace(s.m.Text(row, col))
}

// cellSaid is a cell, with its title when the arrows are on it: it is read by itself.
func (s TableStyle) cellSaid(gtx C, row, col int) a11y.Said {
	t := s.t
	if s.m.Key == nil {
		return a11y.Said{Role: a11y.Cell, Name: s.words(row, col)}
	}
	key := s.m.Key(row)
	out := a11y.Said{Role: a11y.Cell, Key: cellKey{t.row(key), col}, Takes: t, Name: s.words(row, col)}
	if t.cell > 0 && t.cell <= len(t.order) && t.order[t.cell-1] == col && t.cursor == key && gtx.Focused(t) {
		out.State, out.About = a11y.Active, s.m.Columns[col].Title
	}
	return out
}

type cellKey struct {
	row *tableRow
	col int
}

func (s TableStyle) headerSaid(col int) a11y.Said {
	c, h := s.m.Columns[col], s.t.header(col)
	out := a11y.Said{Role: a11y.Header, Key: h, Name: c.Title}
	if s.t.Sort.On && s.t.Sort.Col == col {
		out.Value = "ascending" // the words of the protocol, which the reader says in its own
		if s.t.Sort.Desc {
			out.Value = "descending"
		}
	}
	if c.Tick {
		all := s.t.allTicked()
		out.Role, out.State = a11y.Checkbox, a11y.Ticks|a11y.Ticked.When(all == boxTicked)|a11y.Some.When(all == boxSome)
		out.Picture = s.th.picture("check-square")
	}
	return out
}

// headingSaid is a row across, which says what is written in it.
func (s TableStyle) headingSaid(gtx C, l laidRow) a11y.Said {
	t := s.t
	open, folds := t.folds(l.i)
	return a11y.Said{Role: a11y.Row, Key: &t.row(l.key).click, Takes: t, Place: a11y.Place{At: l.i + 1, Of: len(t.view)},
		State: a11y.Opens.When(folds) | a11y.Open.When(open) | active(folds && t.cursor == l.key && gtx.Focused(t))}
}

func (s TableStyle) lineSaid(gtx C, l laidRow) a11y.Said {
	t := s.t
	on := gtx.Focused(t)
	out := a11y.Said{Role: a11y.Row, Key: &t.row(l.key).click, Takes: t, State: a11y.Selects}
	var said []string
	add := func(title, text string) {
		switch {
		case text == "":
		case title == "":
			said = append(said, text)
		default:
			said = append(said, title+" "+text)
		}
	}
	if t.Transposed {
		said = append(said, s.m.Columns[l.i].Title)
		for _, r := range t.view {
			add(s.words(r, t.order[0]), s.words(r, l.i))
		}
	} else {
		r := t.view[l.i]
		for _, col := range t.order {
			add(s.m.Columns[col].Title, s.words(r, col))
		}
		out.Place = a11y.Place{At: l.i + 1, Of: len(t.view)}
		out.State |= a11y.Selected.When(t.selected[l.key]) | active(on && t.cursor == l.key && t.cell == 0)
		if t.ticks() {
			out.State |= a11y.Ticks | a11y.Ticked.When(t.Ticked(l.key))
		}
	}
	out.Name = strings.Join(said, ", ")
	return out
}
