package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
)

// snmp_survey: the same question put to several devices in one call, the rows
// that do not matter left out before they are sent. "Which ports are down on
// my switches" is otherwise a table per switch, in pages, every one of them
// read by the model to find three rows.

const (
	surveyObjects  = 20
	surveyDevices  = 25 // in a page
	surveyAtOnce   = 8
	surveyRows     = 50 // given for a device, unless asked otherwise
	surveyRowsMax  = 200
	surveyRowsRead = 5000 // read from a device to find them
)

type surveyIn struct {
	Targets []string    `json:"targets,omitempty" jsonschema:"the devices, by address or label; every granted device when left out"`
	Group   string      `json:"group,omitempty" jsonschema:"only the devices of this group, as the targets tool gives it"`
	Objects []string    `json:"objects" jsonschema:"up to 20 objects, by name or numeric OID: scalars (sysName, sysUpTime) and columns of tables that share an index (ifDescr, ifAlias, ifOperStatus)"`
	Where   []condition `json:"where,omitempty" jsonschema:"which rows to keep, every condition holding; all of them when left out"`
	Rows    int         `json:"rows,omitempty" jsonschema:"rows given for a device: 50 unless given, 200 at most"`
	After   string      `json:"after,omitempty" jsonschema:"next of the previous page, to go on with the devices after it"`
}

type condition struct {
	Object string   `json:"object" jsonschema:"one of the columns asked for"`
	Is     []string `json:"is,omitempty" jsonschema:"keep a row whose value is one of these: an enumeration's name or number, or the value itself"`
	Not    []string `json:"not,omitempty" jsonschema:"leave out a row whose value is one of these"`
}

type surveyOut struct {
	Devices []surveyed `json:"devices"`
	Total   int        `json:"total" jsonschema:"how many devices the question is about, on every page"`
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
}

func addSurvey(s *mcp.Server, r *app.AgentReader) {
	t := tools{r}
	add(s, r, tool[surveyIn, surveyOut]{
		name: "snmp_survey", title: "Ask several devices", device: true,
		description: "Reads the same objects from several devices at once, keeping only the rows that match: which ports are down on every switch, which uptimes, which firmware. One call instead of one for each device.",
		asked: func(in surveyIn) (string, string) {
			who := strings.Join(in.Targets, " ")
			if who == "" {
				who = strings.TrimSpace("every device " + in.Group)
			}
			return "", asked(strings.Join(in.Objects, " "), "on", who)
		},
		run: t.survey,
	})
}

// surveyPlan is what is asked of each device: OIDs to GET, and columns read
// side by side.
type surveyPlan struct {
	scalars []string
	columns []mib.TableColumn
	table   string
	where   []condition
	rows    int
}

func planSurvey(mibs *mib.Service, in surveyIn) (surveyPlan, error) {
	p := surveyPlan{rows: clamp(in.Rows, surveyRows, surveyRowsMax)}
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
	for _, w := range in.Where {
		short := strings.TrimPrefix(strings.TrimSpace(w.Object), ".")
		if _, after, ok := strings.Cut(short, "::"); ok {
			short = after
		}
		i := slices.IndexFunc(p.columns, func(c mib.TableColumn) bool { return c.Name == short || c.Oid == short })
		if i < 0 {
			return p, fmt.Errorf("where names %q, which is not one of the columns asked for", w.Object)
		}
		if len(w.Is) == 0 && len(w.Not) == 0 {
			return p, fmt.Errorf("where names %s and no value: give is or not", short)
		}
		w.Object = p.columns[i].Name
		p.where = append(p.where, w)
	}
	return p, nil
}

func (t tools) survey(ctx context.Context, in surveyIn) (surveyOut, error) {
	out := surveyOut{Devices: []surveyed{}}
	devices, err := t.surveyDevices(in)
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
			return out, errors.New("the device the previous page ended on is not one of them any more: start again without after")
		}
		devices = devices[i+1:]
	}
	more := len(devices) > surveyDevices
	devices = devices[:min(len(devices), surveyDevices)]

	read := make([]surveyed, len(devices))
	slots := make(chan struct{}, surveyAtOnce)
	var wg sync.WaitGroup
	for i, d := range devices {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			read[i] = t.surveyOne(ctx, mibs, plan, d)
		})
	}
	wg.Wait()
	size := 0
	for i, s := range read {
		if size += sizeOf(s); size > pageBytes && i > 0 {
			more = true
			break
		}
		out.Devices = append(out.Devices, s)
	}
	out.page = pageOf(more, nil, func() string { return out.Devices[len(out.Devices)-1].Target })
	return out, nil
}

// surveyDevices are the devices a survey is about. One named that is not
// granted refuses the whole question, as it does everywhere.
func (t tools) surveyDevices(in surveyIn) ([]app.AgentDevice, error) {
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
	}
	if len(p.columns) == 0 {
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
		line := row{Instance: r.Instance, Cells: map[string]any{}}
		for _, c := range p.columns {
			if cell, ok := r.Cells[c.Oid]; ok {
				line.Cells[c.Name] = cellOf(mibs, cell)
			}
		}
		if !kept(line, p.where) {
			continue
		}
		if len(out.Rows) == p.rows {
			out.MoreRows++
			continue
		}
		out.Rows = append(out.Rows, line)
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

// kept says whether a row meets every condition. A column it has no value in
// is none of the values named.
func kept(r row, where []condition) bool {
	for _, w := range where {
		is := func(want string) bool { return matches(r.Cells[w.Object], want) }
		if len(w.Is) > 0 && !slices.ContainsFunc(w.Is, is) || slices.ContainsFunc(w.Not, is) {
			return false
		}
	}
	return true
}

// matches compares a cell with a value as an agent writes it: "down", "2" and
// "down(2)" are the same.
func matches(cell any, want string) bool {
	if cell == nil {
		return false
	}
	want = strings.TrimSpace(want)
	have := fmt.Sprint(cell)
	if strings.EqualFold(have, want) {
		return true
	}
	name, number, ok := strings.Cut(strings.TrimSuffix(have, ")"), "(")
	if _, err := strconv.ParseInt(number, 10, 64); !ok || err != nil {
		return false
	}
	return strings.EqualFold(name, want) || number == want
}
