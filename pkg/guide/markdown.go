package guide

import "strings"

// Markdown is what a section says, for whoever reads text: an agent. Its links have their
// whole address, and a place of SnmpLens is its name.
func (b *Book) Markdown(s *Section) string {
	var out strings.Builder
	last := Para
	for i := range s.Blocks {
		bl := &s.Blocks[i]
		if out.Len() > 0 {
			out.WriteByte('\n')
			if bl.Kind != Item || last != Item {
				out.WriteByte('\n')
			}
		}
		last = bl.Kind
		switch bl.Kind {
		case Code:
			out.WriteString("```\n" + strings.TrimRight(bl.Code, "\n") + "\n```")
		case Table:
			for j, r := range bl.Rows {
				if j > 0 {
					out.WriteByte('\n')
				}
				for _, c := range r {
					out.WriteString("| " + strings.ReplaceAll(b.line(s.Page, c), "|", `\|`) + " ")
				}
				out.WriteByte('|')
				if j == 0 {
					out.WriteString("\n" + strings.Repeat("| --- ", len(r)) + "|")
				}
			}
		case Item:
			mark := bl.Mark
			if mark == "" || !strings.HasSuffix(mark, ".") {
				mark = "-"
			}
			out.WriteString(strings.Repeat("  ", max(bl.Indent, 0)) + mark + " " + b.line(s.Page, bl.Spans))
		default:
			out.WriteString(b.line(s.Page, bl.Spans))
		}
	}
	return out.String()
}

func (b *Book) line(p *Page, spans []Span) string {
	var out strings.Builder
	for _, sp := range spans {
		text := strings.TrimSpace(sp.Text)
		if text == "" {
			out.WriteString(sp.Text)
			continue
		}
		before, after, _ := strings.Cut(sp.Text, text)
		switch {
		case sp.Code || sp.Key:
			text = "`" + text + "`"
		case sp.Bold:
			text = "**" + text + "**"
		}
		if sp.Link != "" && sp.Go == "" {
			to, away := b.Follow(p, sp.Link)
			if to != nil {
				away = to.Address()
			}
			text = "[" + text + "](" + away + ")"
		}
		out.WriteString(before + text + after)
	}
	return out.String()
}
