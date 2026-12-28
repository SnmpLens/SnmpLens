package preset

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"SnmpLens/pkg/calc"
)

// A bound widget and the one a file holds are two forms of one thing. Bound, it
// names the readings of one device: the discovery has been done, and a computed
// value stands by its key. This is the way back, by which a dashboard arranged
// in the application is checked and becomes a preset: what no file could say is
// not saved in a session either.

// From is what a bound widget's readings were made of: the templates, and the
// column whose rows they were written for. Nothing polls it or draws it; it is
// what finds the rows again, to change them or on another device.
type From struct {
	Discover Discover `json:"discover"`
	// OIDs and Calcs are the widget's as they were written. A table's columns
	// still are.
	OIDs  []string `json:"oids,omitempty"`
	Calcs []Calc   `json:"calcs,omitempty"`
	// Chosen says a person ticked the rows, which are then this device's alone.
	Chosen bool `json:"chosen,omitempty"`
}

// ExpandChosen is ExpandWidget over rows a person ticked.
func ExpandChosen(w Widget, rows []Instance) Widget {
	w = ExpandWidget(w, rows)
	if w.From != nil {
		w.From.Chosen = true
	}
	return w
}

// RowsFit is how many rows a discovering widget takes: its walk's bound, or
// what its kind has room for.
func RowsFit(w Widget) int { return discoverInstanceLimit(w) }

// Unbind is a bound dashboard as a file holds it, its computed values by their
// formulas. Anywhere, the rows that were not ticked are left to be found again
// on whatever device it is bound to; else they are this device's, written out. It is in
// the oldest format that can say it.
func Unbind(p Preset, values []calc.Value, anywhere bool) Preset {
	by := make(map[string]calc.Value, len(values))
	for _, v := range values {
		by[v.Key] = v
	}
	widgets := make([]Widget, len(p.Widgets))
	for i, w := range p.Widgets {
		if f := w.From; f != nil && !f.Chosen && anywhere {
			walk := f.Discover
			w.Discover, w.Rows, w.OIDLabels = &walk, nil, nil
			w.OIDs, w.Calcs = slices.Clone(f.OIDs), slices.Clone(f.Calcs)
		} else if w.Kind == KindTable {
			w.OIDs = nil // its cells, which its rows and columns say
		} else {
			w = w.spelled(by)
		}
		w.From, w.Part = nil, 0
		widgets[i] = w
	}
	p.Widgets = widgets
	p.FormatVersion = Needed(p)
	return p
}

// spelled is a bound widget with each computed value's formula in the place of
// its key.
func (w Widget) spelled(by map[string]calc.Value) Widget {
	oids, labels := w.OIDs, w.OIDLabels
	w.OIDs, w.OIDLabels = nil, nil
	for _, oid := range oids {
		name := labels[oid]
		if !calc.IsKey(oid) {
			w.OIDs = append(w.OIDs, oid)
			if name != "" {
				if w.OIDLabels == nil {
					w.OIDLabels = map[string]string{}
				}
				w.OIDLabels[oid] = name
			}
			continue
		}
		v := by[oid]
		if name == "" {
			name = v.Name
		}
		w.Calcs = append(slices.Clip(w.Calcs), Calc{Name: fit(name), Formula: v.Formula})
	}
	return w
}

// Without are bound widgets with some readings taken out of them, and those that show
// nothing any more. What is taken out was chosen, and so is what is left.
func Without(widgets []Widget, gone func(reading string) bool) []Widget {
	out := []Widget{}
	for _, w := range widgets {
		left := slices.DeleteFunc(slices.Clone(w.OIDs), func(oid string) bool { return gone(strings.TrimPrefix(oid, ".")) })
		if len(left) < len(w.OIDs) {
			if len(left) == 0 {
				continue
			}
			w.OIDs, w.OIDLabels = left, maps.Clone(w.OIDLabels)
			maps.DeleteFunc(w.OIDLabels, func(oid, _ string) bool { return !slices.Contains(left, oid) })
			if w.From != nil {
				from := *w.From
				from.Chosen = true
				w.From = &from
			}
		}
		out = append(out, w)
	}
	return out
}

// Settle is what a session reads for widgets already bound: a table's cells
// worked out of its rows and columns again, and the values computed, which are
// those of known the widgets show and the tables' own. An error is a widget
// showing a value nobody computes.
func Settle(widgets []Widget, known []calc.Value) ([]Widget, []calc.Value, error) {
	by := make(map[string]calc.Value, len(known))
	for _, v := range known {
		by[v.Key] = v
	}
	out := slices.Clone(widgets)
	var values []calc.Value
	seen := map[string]bool{}
	add := func(v calc.Value) {
		if !seen[v.Key] {
			seen[v.Key] = true
			values = append(values, v)
		}
	}
	for i, w := range widgets {
		if w.Kind == KindTable {
			var cells []calc.Value
			out[i], cells = materialiseTable(w)
			for _, v := range cells {
				add(v)
			}
			continue
		}
		for _, oid := range w.OIDs {
			if !calc.IsKey(oid) {
				continue
			}
			v, ok := by[oid]
			if !ok {
				return nil, nil, fmt.Errorf("widget %d shows a computed value whose formula is not given", i+1)
			}
			add(v)
		}
	}
	return out, values, nil
}
