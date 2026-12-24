package preset

import (
	"fmt"
	"strings"

	"SnmpLens/pkg/calc"
)

// A table widget: a line per instance and a column per object, the ports of a
// switch with their state, their traffic and their errors.
//
// It is no walk of a conceptual table. The poll path is GET-only and a table's
// OID GET'd answers noSuchObject, so the lines are settled before the first
// poll, by the one walk of a discovery or by hand, and every cell is an OID or
// a computed value the session reads like any other. What it costs is then
// lines times columns, and known.
//
// The columns stay the templates they were written as, in the session too: a
// cell's reading is its column's with the line's instance in it. A list of cells
// each with its place would say the same thing hundreds of times.

const (
	// MaxColumns is what a line can be read across.
	MaxColumns = 8
	// maxTableCells is every line a discovery may find, in every column.
	maxTableCells = MaxDiscoveredPerWidget * MaxColumns
)

// Column is one object of a table's lines, or a value computed from them.
type Column struct {
	Name string `json:"name"`
	// OID or Formula, one of them, carries InstancePlaceholder where the line's
	// instance goes.
	OID     string `json:"oid,omitempty"`
	Formula string `json:"formula,omitempty"`

	Unit     string `json:"unit,omitempty"`
	Decimals *int   `json:"decimals,omitempty"`
	// Labels and States are a widget's, for a column that holds a state.
	Labels map[string]string `json:"labels,omitempty"`
	States map[string]string `json:"states,omitempty"`
	// Threshold is the band each of the column's readings should stay inside.
	Threshold *Threshold `json:"threshold,omitempty"`
	// Bar draws a bar under the figure: of a hundred for a percentage, else of
	// the column's highest.
	Bar bool `json:"bar,omitempty"`
}

// template is the column's reading as it was written.
func (c Column) template() string {
	if c.Formula != "" {
		return c.Formula
	}
	return c.OID
}

// Reading is what a session reads for this column on the line of an instance:
// an OID, or a computed value's key.
func (c Column) Reading(instance string) string {
	if c.Formula != "" {
		return calc.Key(c.Formula, instance)
	}
	return normaliseOID(strings.ReplaceAll(c.OID, InstancePlaceholder, instance))
}

// cellReadings are a table's, line after line.
func (w Widget) cellReadings() []string {
	out := make([]string, 0, len(w.Rows)*len(w.Columns))
	for _, r := range w.Rows {
		for _, c := range w.Columns {
			out = append(out, c.Reading(r.Suffix))
		}
	}
	return out
}

// materialiseTable writes the cells of a table into its OIDs, and gives back
// the values a session has to compute for them.
func materialiseTable(w Widget) (Widget, []calc.Value) {
	w.OIDs = w.cellReadings()
	var values []calc.Value
	for _, r := range w.Rows {
		for _, c := range w.Columns {
			if c.Formula == "" {
				continue
			}
			name := r.Label
			if name == "" {
				name = r.Suffix
			}
			values = append(values, calc.Value{Key: c.Reading(r.Suffix), Name: strings.TrimSpace(name + " " + c.Name),
				Formula: strings.ReplaceAll(c.Formula, InstancePlaceholder, r.Suffix), Unit: c.Unit})
		}
	}
	return w, values
}

// checkColumns validates what a table is drawn as. It is asked of a table
// already bound as well, whose columns are still the ones it was written with.
func checkColumns(at string, w Widget) []Error {
	if w.Kind != KindTable {
		if len(w.Columns) > 0 {
			return []Error{errf(at+".columns", "columnsOnlyForTable", map[string]string{"kind": clip(w.Kind)})}
		}
		if len(w.Rows) > 0 {
			return []Error{errf(at+".rows", "columnsOnlyForTable", map[string]string{"kind": clip(w.Kind)})}
		}
		return nil
	}
	var errs []Error
	if len(w.Columns) == 0 {
		errs = append(errs, errf(at+".columns", "empty", nil))
	}
	if len(w.Columns) > MaxColumns {
		errs = append(errs, errf(at+".columns", "tooMany", map[string]string{
			"found": fmt.Sprint(len(w.Columns)), "max": fmt.Sprint(MaxColumns),
		}))
	}
	for i, c := range w.Columns {
		field := fmt.Sprintf("%s.columns[%d]", at, i)
		if strings.TrimSpace(c.Name) == "" {
			errs = append(errs, errf(field+".name", "missing", nil))
		}
		errs = append(errs, checkText(field+".name", c.Name)...)
		errs = append(errs, checkText(field+".unit", c.Unit)...)
		switch {
		case (c.OID == "") == (c.Formula == ""):
			errs = append(errs, errf(field, "oidOrFormula", nil))
		case !hasPlaceholder(c.template()):
			// One reading on every line is not a column.
			errs = append(errs, errf(field, "columnWithoutPlaceholder", map[string]string{"placeholder": InstancePlaceholder}))
		case c.OID != "":
			errs = append(errs, checkOID(field+".oid", strings.ReplaceAll(c.OID, InstancePlaceholder, "1"))...)
		default:
			errs = append(errs, checkFormula(field+".formula", c.Formula)...)
		}
		if c.Decimals != nil && (*c.Decimals < 0 || *c.Decimals > MaxDecimals) {
			errs = append(errs, errf(field+".decimals", "outOfRange", map[string]string{"min": "0", "max": fmt.Sprint(MaxDecimals)}))
		}
		errs = append(errs, checkThreshold(field+".threshold", "", c.Threshold)...)
		errs = append(errs, checkLabelMap(field+".labels", c.Labels)...)
		errs = append(errs, checkStateMap(field+".states", c.States)...)
	}
	for i, r := range w.Rows {
		field := fmt.Sprintf("%s.rows[%d]", at, i)
		if checkOID(field, "1."+r.Suffix) != nil {
			errs = append(errs, errf(field+".suffix", "notAnInstance", map[string]string{"value": clip(r.Suffix)}))
		}
	}
	return errs
}

// checkLines validates where a table not yet bound takes its lines from.
func checkLines(at string, w Widget) []Error {
	if w.Kind != KindTable {
		return nil
	}
	var errs []Error
	if len(w.OIDs)+len(w.Calcs) > 0 {
		errs = append(errs, errf(at+".oids", "tableTakesColumns", nil))
	}
	switch {
	case w.Discover != nil && len(w.Rows) > 0:
		errs = append(errs, errf(at+".rows", "rowsAndDiscover", nil))
	case w.Discover == nil && len(w.Rows) == 0:
		errs = append(errs, errf(at+".rows", "tableWithoutRows", nil))
	}
	for i, r := range w.Rows {
		errs = append(errs, checkText(fmt.Sprintf("%s.rows[%d].label", at, i), r.Label)...)
	}
	return errs
}
