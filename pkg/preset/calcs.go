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
// gives, and a map's shape names an OID.
func kindTakesCalcs(kind string) bool {
	return kind == KindValue || kind == KindChart || kind == KindGrid
}

// readings are what the widget shows: its OIDs, and its computed values by
// their key, or by their formula while it is a template.
func (w Widget) readings() []string {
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
	for _, c := range w.Calcs {
		if f, err := calc.ParseTemplate(c.Formula); err == nil {
			out = append(out, f.OIDs()...)
		}
	}
	return out
}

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
	for i, w := range p.Widgets {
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
			if !seen[key] {
				seen[key] = true
				values = append(values, calc.Value{Key: key, Name: full, Formula: c.Formula, Unit: w.Unit})
			}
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
		_, err := calc.ParseTemplate(c.Formula)
		var why *calc.Error
		if errors.As(err, &why) {
			// pkg/calc's own words, which the interface translates as it does
			// these.
			errs = append(errs, Error{Field: field + ".formula", Message: "calc.err." + why.Code, Args: why.Args})
		}
	}
	return errs
}
