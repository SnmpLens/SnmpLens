package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/compare"
	"SnmpLens/pkg/mib"
)

// What is not the same on several devices, for an agent that is asked why one of two switches
// misbehaves: read from each of them by snmp_survey, it had to give every row of both and
// leave the agent to look. What a difference is, and which rows are the same ones, is
// pkg/compare's to say, as it is for the window that lays them side by side.

// compared is what differs, among devices that are named once.
type compared struct {
	Devices []string `json:"devices" jsonschema:"the devices compared, by address: every list of values below is in this order. One that did not answer is not among them"`
	By      string   `json:"by" jsonschema:"how rows were taken for the same one: the column that names them alike on every device, or index"`
	// Scalars are the objects of the device itself that differ.
	Scalars     map[string][]any `json:"scalars,omitempty" jsonschema:"the scalars that are not the same everywhere, each with its value on every device"`
	Rows        []differing      `json:"rows" jsonschema:"the rows that are not the same everywhere, or that some device has not"`
	Same        int              `json:"same" jsonschema:"how many rows are the same on every device"`
	Differences int              `json:"differences" jsonschema:"how many rows differ, those not given included"`
}

// differing is one of them.
type differing struct {
	Row     string           `json:"row,omitempty" jsonschema:"what the devices call it, or its index"`
	Index   []string         `json:"instances,omitempty" jsonschema:"its instance on each device, empty on one that has no such row, when they are not the same"`
	Values  map[string][]any `json:"values,omitempty" jsonschema:"each object that differs, with its value on each device; null where a device gives none"`
	Missing []string         `json:"missing,omitempty" jsonschema:"the devices that have no such row"`
}

func (t tools) surveyDifferences(ctx context.Context, mibs *mib.Service, plan surveyPlan, in surveyIn, devices []app.AgentDevice) (surveyOut, error) {
	out := surveyOut{Devices: []surveyed{}, Total: len(devices)}
	switch {
	case len(devices) < 2:
		return out, errors.New("differences compares devices: name two or more")
	case len(devices) > surveyDevices:
		return out, fmt.Errorf("differences compares at most %d devices, and this is about %d: name them in targets", surveyDevices, len(devices))
	case in.Count || in.After != "" || in.OnlyMatching || len(in.Where) > 0:
		return out, errors.New("differences lays whole tables side by side: leave where, onlyMatching, count and after out")
	}
	given := plan.rows
	plan.rows, plan.compare = surveyRowsRead, true
	read := t.surveyAll(ctx, mibs, plan, devices)
	var answered []surveyed
	for _, d := range read {
		if len(d.Rows) > 0 || len(d.Values) > 0 {
			answered = append(answered, d)
		}
	}
	if len(answered) > 1 {
		c := differencesOf(answered, plan.columns, given)
		out.Compared = &c
	}
	for _, d := range read {
		// The rows are in what differs, and the scalars that are the same are said by none.
		d.Rows, d.Values = nil, nil
		out.Devices = append(out.Devices, d)
	}
	return out, nil
}

// differencesOf lays the devices side by side, and gives as many rows that differ as asked.
func differencesOf(devices []surveyed, columns []mib.TableColumn, given int) compared {
	out := compared{By: "index", Rows: []differing{}}
	for _, d := range devices {
		out.Devices = append(out.Devices, d.Target)
	}
	out.Scalars = scalarsApart(devices)
	text := func(v any) string {
		if v == nil {
			return ""
		}
		return fmt.Sprint(v)
	}

	// Which column names the rows is the MIB's to say, among those asked for.
	name, best := "", 0
	for _, c := range columns {
		rank, alias, ok := c.NamesRows()
		if !ok || alias || name != "" && rank >= best {
			continue
		}
		names := make([][]string, len(devices))
		for i, d := range devices {
			for _, r := range d.Rows {
				names[i] = append(names[i], strings.TrimSpace(text(r.Cells[c.Name])))
			}
		}
		if compare.ByName(names) {
			name, best, out.By = c.Name, rank, c.Name
		}
	}
	type pair struct {
		called string
		in     []int
	}
	var pairs []pair
	where := map[string]int{}
	for i, d := range devices {
		for at, r := range d.Rows {
			k := r.Instance
			if name != "" {
				k = strings.TrimSpace(text(r.Cells[name]))
			}
			p, ok := where[k]
			if !ok {
				p = len(pairs)
				where[k] = p
				pairs = append(pairs, pair{called: k, in: slices.Repeat([]int{-1}, len(devices))})
			}
			pairs[p].in[i] = at
		}
	}
	size := 0
	for _, p := range pairs {
		diff := differing{Row: p.called, Values: map[string][]any{}}
		instances := make([]string, len(devices))
		first := -1
		for i, at := range p.in {
			if at < 0 {
				diff.Missing = append(diff.Missing, devices[i].Target)
				continue
			}
			instances[i] = devices[i].Rows[at].Instance
			if first < 0 {
				first = i
			}
		}
		for _, c := range columns {
			// By their index, rows are not called alike: their names say so, and nothing else.
			if _, alias, names := c.NamesRows(); c.IsIndex || name == "" && names && !alias {
				continue
			}
			values, apart := make([]any, len(devices)), false
			for i, at := range p.in {
				if at < 0 {
					continue
				}
				values[i] = devices[i].Rows[at].Cells[c.Name]
				a, b := devices[first], devices[i]
				apart = apart || compare.Differ(a.types[p.in[first]][c.Name], text(a.Rows[p.in[first]].Cells[c.Name]), b.types[at][c.Name], text(values[i]))
			}
			if apart {
				diff.Values[c.Name] = values
			}
		}
		if len(diff.Values) == 0 && len(diff.Missing) == 0 {
			out.Same++
			continue
		}
		out.Differences++
		if slices.ContainsFunc(instances, func(s string) bool { return s != p.called }) {
			diff.Index = instances
		}
		if size += sizeOf(diff); len(out.Rows) < given && (size <= pageBytes || len(out.Rows) == 0) {
			out.Rows = append(out.Rows, diff)
		}
	}
	return out
}

// scalarsApart are the objects of the devices themselves that are not the same.
func scalarsApart(devices []surveyed) map[string][]any {
	var order []string
	values, types := map[string][]any{}, map[string][]string{}
	for i, d := range devices {
		for _, v := range d.Values {
			k := cmp.Or(v.Name, v.OID)
			if values[k] == nil {
				order = append(order, k)
				values[k], types[k] = make([]any, len(devices)), make([]string, len(devices))
			}
			values[k][i], types[k][i] = v.Value, v.Type
			if v.Text != "" {
				values[k][i] = v.Text
			}
		}
	}
	out := map[string][]any{}
	for _, k := range order {
		for i, v := range values[k] {
			if first := values[k][0]; (first == nil) != (v == nil) || compare.Differ(types[k][0], fmt.Sprint(first), types[k][i], fmt.Sprint(v)) {
				out[k] = values[k]
				break
			}
		}
	}
	return out
}
