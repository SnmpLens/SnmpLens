package preset

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"SnmpLens/pkg/calc"
)

// Calc is a value a widget computes from what the device answers, the formula
// being pkg/calc's: the share of a port's speed in use, or of a disk. Written
// with InstancePlaceholder, it is one value for each instance discovered.
type Calc struct {
	// Name tells it from the widget's others; one alone goes by the title.
	Name    string `json:"name,omitempty"`
	Formula string `json:"formula"`

	// of is what the discovery called its row, and key what it is stored
	// under: both from the expansion, the key being the template's, so that the
	// same one in two widgets is computed once.
	of, key string
}

// keyed is the key of a value that needs no expansion, or has had it.
func (c Calc) keyed() string {
	if c.key != "" {
		return c.key
	}
	return calc.Key(c.Formula, "")
}

// kindTakesCalcs: a computed value is a number, for the kinds that show one. A
// `rate` widget works out a rate of its own, a state is an integer the device
// gives, a map's shape names an OID, and a table's are its columns'.
func kindTakesCalcs(kind string) bool {
	switch kind {
	case KindValue, KindChart, KindGrid, KindGauge, KindRanking:
		return true
	}
	return false
}

// TakesCalcs says whether a kind shows computed values in its own right, which a
// table does through its columns.
func TakesCalcs(kind string) bool { return kindTakesCalcs(kind) }

// readings are what the widget shows: its OIDs, and its computed values by
// their key, or by their formula while it is a template.
func (w Widget) readings() []string {
	if w.Kind == KindTable && len(w.OIDs) == 0 {
		if len(w.Rows) > 0 {
			return w.cellReadings()
		}
		out := make([]string, len(w.Columns))
		for i, c := range w.Columns {
			out[i] = c.template()
		}
		return out
	}
	out := append([]string{}, w.OIDs...)
	for _, c := range w.Calcs {
		if hasPlaceholder(c.Formula) {
			out = append(out, c.Formula)
		} else {
			out = append(out, c.keyed())
		}
	}
	return out
}

// polled are the OIDs the widget has read: those it shows, and what its
// computed values are made of.
func (w Widget) polled() []string {
	out := append([]string{}, w.OIDs...)
	from := func(formula string) []string {
		if f, err := calc.ParseTemplate(formula); err == nil {
			return f.OIDs()
		}
		return nil
	}
	for _, c := range w.Calcs {
		out = append(out, from(c.Formula)...)
	}
	for _, c := range w.Columns {
		read := []string{c.OID}
		if c.Formula != "" {
			read = from(c.Formula)
		}
		if len(w.Rows) == 0 {
			out = append(out, read...)
			continue
		}
		for _, r := range w.Rows {
			for _, oid := range read {
				out = append(out, strings.ReplaceAll(oid, InstancePlaceholder, r.Suffix))
			}
		}
	}
	return out
}

// ReadBy are the readings a widget already bound draws, as the session names
// them: its OIDs and the keys of its computed values, and a table's by its
// lines and columns, whatever its list says.
func ReadBy(w Widget) []string { return append(append([]string{}, w.OIDs...), w.cellReadings()...) }

// PolledBy are the OIDs a widget has read, templates included.
func PolledBy(w Widget) []string { return w.polled() }

// templates is how many of its readings the discovery multiplies.
func (w Widget) templates() (n int) {
	for _, r := range w.readings() {
		if hasPlaceholder(r) {
			n++
		}
	}
	return n
}

// expandCalcs writes each template once for each instance, in the order
// ExpandWidget writes the OIDs, then the values that are no template.
func expandCalcs(calcs []Calc, found []Instance) []Calc {
	var out []Calc
	for _, in := range found {
		for _, c := range calcs {
			if !hasPlaceholder(c.Formula) {
				continue
			}
			of := in.Label
			if of == "" {
				of = in.Suffix
			}
			out = append(out, Calc{Name: c.Name, Formula: strings.ReplaceAll(c.Formula, InstancePlaceholder, in.Suffix),
				of: of, key: calc.Key(c.Formula, in.Suffix)})
		}
	}
	for _, c := range calcs {
		if !hasPlaceholder(c.Formula) {
			out = append(out, c)
		}
	}
	return out
}

// Materialise turns the computed values of an expanded preset into what a
// session computes, and leaves in each widget their keys, among its OIDs, and
// what to call them: a window draws them as it draws any reading.
func Materialise(p Preset) (Preset, []calc.Value) {
	var values []calc.Value
	seen := map[string]bool{}
	widgets := make([]Widget, len(p.Widgets))
	add := func(v calc.Value) {
		if !seen[v.Key] {
			seen[v.Key] = true
			values = append(values, v)
		}
	}
	for i, w := range p.Widgets {
		if w.Kind == KindTable {
			var cells []calc.Value
			widgets[i], cells = materialiseTable(w)
			for _, v := range cells {
				add(v)
			}
			continue
		}
		calcs := w.Calcs
		w.Calcs = nil
		if len(calcs) > 0 {
			w.OIDs = append([]string{}, w.OIDs...)
			if w.OIDLabels = maps.Clone(w.OIDLabels); w.OIDLabels == nil {
				w.OIDLabels = map[string]string{}
			}
		}
		for _, c := range calcs {
			key := c.keyed()
			w.OIDs = append(w.OIDs, key)
			// Under a widget whose title says what it is, the row is enough;
			// an alert has no title above it.
			named := c.Name
			if named == "" {
				named = w.Title
			}
			full := strings.TrimSpace(c.of + " " + named)
			w.OIDLabels[key] = full
			if c.of != "" && c.Name == "" {
				w.OIDLabels[key] = c.of
			}
			add(calc.Value{Key: key, Name: full, Formula: c.Formula, Unit: w.Unit})
		}
		widgets[i] = w
	}
	p.Widgets = widgets
	return p, values
}

// checkCalcs validates a widget's computed values.
func checkCalcs(at string, w Widget) []Error {
	if len(w.Calcs) == 0 {
		return nil
	}
	var errs []Error
	if !kindTakesCalcs(w.Kind) {
		errs = append(errs, errf(at+".calcs", "calcsNotForKind", map[string]string{"kind": clip(w.Kind)}))
	}
	for i, c := range w.Calcs {
		field := fmt.Sprintf("%s.calcs[%d]", at, i)
		errs = append(errs, checkText(field+".name", c.Name)...)
		if strings.TrimSpace(c.Name) == "" && len(w.OIDs)+len(w.Calcs) > 1 && c.of == "" {
			errs = append(errs, errf(field+".name", "missing", nil))
		}
		errs = append(errs, checkFormula(field+".formula", c.Formula)...)
	}
	return errs
}

func checkFormula(field, formula string) []Error {
	_, err := calc.ParseTemplate(formula)
	var why *calc.Error
	if errors.As(err, &why) {
		// pkg/calc's own words, which the interface translates as it does
		// these.
		return []Error{{Field: field, Message: "calc.err." + why.Code, Args: why.Args}}
	}
	return nil
}
