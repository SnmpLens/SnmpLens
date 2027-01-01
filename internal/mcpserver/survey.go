package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// snmp_survey: the same question put to several devices in one call, the rows
// that do not matter left out before they are sent. "Which ports are down on
// my switches" is otherwise a table per switch, in pages, every one of them
// read by the model to find three rows. On a network of hundreds, only the devices
// with something to say are given, and the others counted.

const (
	surveyObjects  = 20
	surveyDevices  = 25 // in a page
	surveyAtOnce   = 16
	surveyRows     = 50 // given for a device, unless asked otherwise
	surveyRowsMax  = 200
	surveyRowsRead = 5000 // read from a device to find them
	// surveyGoesOn is how long a page goes on looking for devices that match
	// before it is given with those it has: a call has callTimeout, and the
	// devices asked last may be waited for.
	surveyGoesOn = 20 * time.Second
)

type surveyIn struct {
	Targets []string    `json:"targets,omitempty" jsonschema:"the devices, by address or label; every granted device when left out"`
	Group   string      `json:"group,omitempty" jsonschema:"only the devices of this group, as the targets tool gives it"`
	Site    string      `json:"site,omitempty" jsonschema:"only the devices of this site, as the person wrote it or as the devices say in their sysLocation"`
	Objects []string    `json:"objects" jsonschema:"up to 20 objects, by name or numeric OID: scalars (sysName, sysUpTime) and columns of tables that share an index (ifDescr, ifAlias, ifOperStatus)"`
	Where   []condition `json:"where,omitempty" jsonschema:"which rows to keep, every condition holding; all of them when left out"`
	// OnlyMatching leaves out the devices with nothing to say.
	OnlyMatching bool `json:"onlyMatching,omitempty" jsonschema:"give only the devices with a row, or a scalar, that meets where, and those that did not answer: on many devices, always"`
	Count        bool `json:"count,omitempty" jsonschema:"only how many rows match on each device, in moreRows, and not the rows"`
	// Differences compares the devices instead.
	Differences bool   `json:"differences,omitempty" jsonschema:"compare the devices, 2 to 25 of them: only the rows whose values are not the same on every device, or that some have not. Counters, uptimes and MAC addresses are never a difference"`
	Rows        int    `json:"rows,omitempty" jsonschema:"rows given for a device, or differences: 50 unless given, 200 at most"`
	After       string `json:"after,omitempty" jsonschema:"next of the previous page, to go on with the devices after it"`
}

type condition struct {
	Object    string   `json:"object" jsonschema:"one of the objects asked for: a column, for the rows to keep, or a scalar, for the devices to keep"`
	Is        []string `json:"is,omitempty" jsonschema:"keep a row whose value is one of these: an enumeration's name or number, or the value itself"`
	Not       []string `json:"not,omitempty" jsonschema:"leave out a row whose value is one of these"`
	Above     *float64 `json:"above,omitempty" jsonschema:"keep a row whose value is more than this"`
	Below     *float64 `json:"below,omitempty" jsonschema:"keep a row whose value is less than this"`
	PercentOf string   `json:"percentOf,omitempty" jsonschema:"another object asked for that this one is a part of: above and below are then in percent of it. hrStorageUsed, percentOf hrStorageSize, above 90"`
}

// bounded says whether it compares numbers.
func (c condition) bounded() bool { return c.Above != nil || c.Below != nil }

type surveyOut struct {
	Devices []surveyed `json:"devices"`
	Total   int        `json:"total" jsonschema:"how many devices the question is about, on every page"`
	LeftOut int        `json:"leftOut,omitempty" jsonschema:"how many devices were looked at for this page and left out, having nothing that matches"`
	// Compared is there when differences were asked for.
	Compared *compared `json:"compared,omitempty"`
	page
}

type surveyed struct {
	Target   string  `json:"target"`
	Label    string  `json:"label,omitempty"`
	Values   []value `json:"values,omitempty" jsonschema:"the scalars"`
	Rows     []row   `json:"rows,omitempty" jsonschema:"the rows kept"`
	RowsRead int     `json:"rowsRead,omitempty" jsonschema:"how many rows the device has of what was asked"`
	MoreRows int     `json:"moreRows,omitempty" jsonschema:"how many more rows match than are given"`
	Error    string  `json:"error,omitempty" jsonschema:"why the device did not answer, or not in full"`
	// matched says that something of it meets every condition.
	matched bool
	// types are what the device sent under each object asked for, by the row's place and the
	// column's name, for a comparison.
	types []map[string]string
}

func addSurvey(s *mcp.Server, rs source) {
	add(s, rs, tool[surveyIn, surveyOut]{
		name: "snmp_survey", title: "Ask several devices", device: true,
		description: "Reads the same objects from several devices at once, keeping only the rows that match: which ports are down on every switch, which uptimes, which firmware. Or compares them: what is not configured the same on two switches. One call instead of one for each device.",
		asked: func(in surveyIn) (string, string) {
			who := strings.Join(in.Targets, " ")
			if who == "" {
				who = asked("every device", in.Site, in.Group)
			}
			return "", asked(strings.Join(in.Objects, " "), "on", who)
		},
		run: tools.survey,
	})
}

// surveyPlan is what is asked of each device: OIDs to GET, and columns read
// side by side.
type surveyPlan struct {
	scalars []string
	columns []mib.TableColumn
	table   string
	// where are the conditions on the rows, whose objects are the columns' OIDs, and
	// device those on the device's own objects.
	where, device []condition
	rows          int
	compare       bool
}

func planSurvey(mibs *mib.Service, in surveyIn) (surveyPlan, error) {
	p := surveyPlan{rows: clamp(in.Rows, surveyRows, surveyRowsMax)}
	if in.Count {
		p.rows = 0
	}
	if len(in.Objects) == 0 {
		return p, errors.New("name at least one object")
	}
	if len(in.Objects) > surveyObjects {
		return p, fmt.Errorf("%d objects asked for: at most %d at once", len(in.Objects), surveyObjects)
	}
	var index []string
	for _, q := range in.Objects {
		o, err := mibs.Describe(q)
		if err != nil || o.Kind != "Column" || o.Instance != "" {
			oid, err := instanceOf(mibs, q)
			if err != nil {
				return p, err
			}
			if !slices.Contains(p.scalars, oid) {
				p.scalars = append(p.scalars, oid)
			}
			continue
		}
		info, err := mibs.Table(o.Oid)
		if err != nil {
			return p, err
		}
		cols, err := columnsOf(info, []string{o.Name})
		if err != nil {
			return p, err
		}
		var by []string
		for _, i := range info.Index {
			by = append(by, i.Name)
		}
		// ifTable's rows and ifXTable's are the same interfaces; ifTable's and
		// ipAddrTable's have nothing to do with each other.
		if len(p.columns) > 0 && !slices.Equal(by, index) {
			return p, fmt.Errorf("%s is indexed by %s and %s by %s: ask for them in two calls", o.Name, strings.Join(by, ", "), p.columns[0].Name, strings.Join(index, ", "))
		}
		if len(p.columns) == 0 {
			p.table, index = info.Oid, by
		}
		if !slices.ContainsFunc(p.columns, func(c mib.TableColumn) bool { return c.Oid == cols[0].Oid }) {
			p.columns = append(p.columns, cols[0])
		}
	}
	// find is the OID of an object asked for, and whether it is a column.
	find := func(name string) (oid string, column bool, err error) {
		short := strings.TrimPrefix(strings.TrimSpace(name), ".")
		if _, after, ok := strings.Cut(short, "::"); ok {
			short = after
		}
		if i := slices.IndexFunc(p.columns, func(c mib.TableColumn) bool { return c.Name == short || c.Oid == short }); i >= 0 {
			return p.columns[i].Oid, true, nil
		}
		if oid, err := instanceOf(mibs, name); err == nil && slices.Contains(p.scalars, oid) {
			return oid, false, nil
		}
		return "", false, fmt.Errorf("where names %q, which is not one of the objects asked for", name)
	}
	for _, w := range in.Where {
		oid, column, err := find(w.Object)
		if err != nil {
			return p, err
		}
		if len(w.Is) == 0 && len(w.Not) == 0 && !w.bounded() {
			return p, fmt.Errorf("where names %s and no value: give is or not, above or below", w.Object)
		}
		w.Object = oid
		if w.PercentOf != "" {
			whole, also, err := find(w.PercentOf)
			if err != nil {
				return p, err
			}
			if also != column {
				return p, fmt.Errorf("%s is no part of %s: one is a column and the other is not", w.Object, w.PercentOf)
			}
			w.PercentOf = whole
		}
		if column {
			p.where = append(p.where, w)
		} else {
			p.device = append(p.device, w)
		}
	}
	return p, nil
}

func (t tools) survey(ctx context.Context, in surveyIn) (surveyOut, error) {
	out := surveyOut{Devices: []surveyed{}}
	began := time.Now()
	devices, err := t.surveyDevices(ctx, in)
	if err != nil {
		return out, err
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	plan, err := planSurvey(mibs, in)
	if err != nil {
		return out, err
	}
	out.Total = len(devices)
	if after := strings.TrimSpace(in.After); after != "" {
		i := slices.IndexFunc(devices, func(d app.AgentDevice) bool { return d.Address == after })
		if i < 0 {
			return out, errPageGone
		}
		devices = devices[i+1:]
	}
	if in.Differences {
		return t.surveyDifferences(ctx, mibs, plan, in, devices)
	}
	size, last, more := 0, "", false
pages:
	for len(devices) > 0 {
		some := devices[:min(len(devices), surveyDevices)]
		for _, s := range t.surveyAll(ctx, mibs, plan, some) {
			if (in.OnlyMatching || len(plan.device) > 0) && !s.matched && s.Error == "" {
				out.LeftOut++
				last = s.Target
				continue
			}
			if size += sizeOf(s); size > pageBytes && len(out.Devices) > 0 {
				more = true
				break pages
			}
			out.Devices = append(out.Devices, s)
			last = s.Target
		}
		devices = devices[len(some):]
		// Those left out make room for others, as long as there is time for them.
		if len(out.Devices) >= surveyDevices || out.LeftOut == 0 || time.Since(began) > surveyGoesOn {
			more = len(devices) > 0
			break
		}
	}
	out.page = pageOf(more, nil, func() string { return last })
	return out, nil
}

// surveyAll asks each of them, a few at a time.
func (t tools) surveyAll(ctx context.Context, mibs *mib.Service, p surveyPlan, devices []app.AgentDevice) []surveyed {
	read := make([]surveyed, len(devices))
	slots := make(chan struct{}, surveyAtOnce)
	var wg sync.WaitGroup
	for i, d := range devices {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			read[i] = t.surveyOne(ctx, mibs, p, d)
		})
	}
	wg.Wait()
	return read
}

// surveyDevices are the devices a survey is about. One named that is not
// granted refuses the whole question, as it does everywhere.
func (t tools) surveyDevices(ctx context.Context, in surveyIn) ([]app.AgentDevice, error) {
	all, err := t.r.Devices()
	if err != nil {
		return nil, err
	}
	if len(in.Targets) > 0 {
		all = nil
		for _, name := range in.Targets {
			d, err := t.r.Device(name)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(all, d) {
				all = append(all, d)
			}
		}
	}
	if in.Site != "" {
		there, err := t.r.InSite(ctx, in.Site)
		if err != nil {
			return nil, err
		}
		all = slices.DeleteFunc(all, func(d app.AgentDevice) bool { return !slices.Contains(there, d) })
		if len(all) == 0 {
			return nil, fmt.Errorf("none of these devices is in %s", in.Site)
		}
	}
	if group := strings.TrimSpace(in.Group); group != "" {
		all = slices.DeleteFunc(all, func(d app.AgentDevice) bool { return !strings.EqualFold(d.Group, group) })
		if len(all) == 0 {
			return nil, fmt.Errorf("no granted device is in a group named %q", group)
		}
	}
	if len(all) == 0 {
		return nil, errors.New("the person has granted no target yet: it is done in SnmpLens, Settings > Agent")
	}
	return all, nil
}

func (t tools) surveyOne(ctx context.Context, mibs *mib.Service, p surveyPlan, d app.AgentDevice) (out surveyed) {
	out = surveyed{Target: d.Address, Label: d.Label}
	// A panic on this goroutine would end the process.
	defer func() {
		if recover() != nil {
			out.Error = "SnmpLens failed on this device"
		}
	}()
	if len(p.scalars) > 0 {
		res, err := t.r.Get(ctx, d.Address, slices.Clone(p.scalars))
		if err != nil {
			out.Error = said(err).Error()
			return out
		}
		for _, oid := range p.scalars {
			if v, ok := res.Results[oid]; ok {
				out.Values = append(out.Values, shown(mibs, v))
			} else {
				out.Error = res.Errors[oid]
			}
		}
		if len(res.Results) == 0 {
			return out
		}
		if !kept(mibs, res.Results, p.device) {
			return out
		}
	}
	if len(p.columns) == 0 {
		out.matched = true
		return out
	}
	oids := make([]string, len(p.columns))
	for i, c := range p.columns {
		oids[i] = c.Oid
	}
	read, more, err := t.r.Table(ctx, d.Address, oids, "", surveyRowsRead)
	if err != nil {
		out.Error = said(err).Error()
	} else if more {
		out.Error = fmt.Sprintf("only the first %d rows were looked at", surveyRowsRead)
	}
	out.RowsRead = len(read)
	var instances []string
	for _, r := range read {
		line, types := row{Instance: r.Instance, Cells: map[string]any{}}, map[string]string{}
		for _, c := range p.columns {
			if cell, ok := r.Cells[c.Oid]; ok {
				line.Cells[c.Name] = cellOf(mibs, cell)
				types[c.Name] = cell.Type
			}
		}
		if !kept(mibs, r.Cells, p.where) {
			continue
		}
		out.matched = true
		if len(out.Rows) == p.rows {
			out.MoreRows++
			continue
		}
		out.Rows = append(out.Rows, line)
		if p.compare {
			out.types = append(out.types, types)
		}
		instances = append(instances, r.Instance)
	}
	for i, x := range mibs.DecodeIndexes(p.table, instances) {
		if x.Error != "" || i >= len(out.Rows) {
			continue
		}
		out.Rows[i].Index = map[string]string{}
		for _, part := range x.Parts {
			out.Rows[i].Index[part.Name] = cut(part.Display, valueMax)
		}
	}
	return out
}

// kept says whether what was read, by its OID, meets every condition. An object with no
// value is none of the values named, nor above or below anything.
func kept(mibs *mib.Service, read map[string]*snmp.Result, where []condition) bool {
	for _, w := range where {
		have := read[w.Object]
		var cell any
		if have != nil {
			cell = cellOf(mibs, have)
		}
		is := func(want string) bool { return matches(cell, want) }
		if len(w.Is) > 0 && !slices.ContainsFunc(w.Is, is) || slices.ContainsFunc(w.Not, is) {
			return false
		}
		if !w.bounded() {
			continue
		}
		n, ok := numberIn(have)
		if w.PercentOf != "" {
			whole, known := numberIn(read[w.PercentOf])
			ok = ok && known && whole > 0
			n = n / whole * 100
		}
		if !ok || w.Above != nil && n <= *w.Above || w.Below != nil && n >= *w.Below {
			return false
		}
	}
	return true
}

// numberIn is a value as a number: one the device wrote as text is one too.
func numberIn(r *snmp.Result) (float64, bool) {
	if r == nil || r.Value == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(r.Value)), 64)
	return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
}

// matches compares a cell with a value as an agent writes it: "down", "2" and
// "down(2)" are the same. A set of bits is any of those that are set.
func matches(cell any, want string) bool {
	if cell == nil {
		return false
	}
	want = strings.TrimSpace(want)
	have := fmt.Sprint(cell)
	if strings.EqualFold(have, want) {
		return true
	}
	if bits := strings.Split(have, "), "); len(bits) > 1 {
		return slices.ContainsFunc(bits, func(bit string) bool { return matches(strings.TrimSuffix(bit, ")")+")", want) })
	}
	name, number, ok := strings.Cut(strings.TrimSuffix(have, ")"), "(")
	if _, err := strconv.ParseInt(number, 10, 64); !ok || err != nil {
		return false
	}
	return strings.EqualFold(name, want) || number == want
}
