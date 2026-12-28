package preset

import (
	"strings"

	"SnmpLens/pkg/calc"
)

// Shown is what one thing a preset shows is read from: objects, without the row of a table.
type Shown struct {
	OIDs  []string
	Unit  string
	Title string
}

// showsOf is what each widget of a preset is about.
func showsOf(p Preset) []Shown {
	var out []Shown
	bare := func(oid string) string {
		return strings.TrimSuffix(strings.TrimPrefix(oid, "."), "."+InstancePlaceholder)
	}
	of := func(formula, unit, title string) {
		f, err := calc.ParseTemplate(formula)
		if err != nil {
			return
		}
		s := Shown{Unit: unit, Title: title}
		for _, oid := range f.OIDs() {
			s.OIDs = append(s.OIDs, bare(oid))
		}
		out = append(out, s)
	}
	for _, w := range p.Widgets {
		for _, oid := range w.OIDs {
			out = append(out, Shown{[]string{bare(oid)}, w.Unit, w.Title})
		}
		for _, c := range w.Calcs {
			of(c.Formula, w.Unit, w.Title)
		}
		for _, c := range w.Columns {
			if c.Formula != "" {
				of(c.Formula, c.Unit, c.Name)
			} else {
				out = append(out, Shown{[]string{bare(c.OID)}, c.Unit, c.Name})
			}
		}
	}
	return out
}
