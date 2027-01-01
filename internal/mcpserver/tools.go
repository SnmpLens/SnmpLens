package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/internal/worded"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// The bounds of an answer. A page is cut by its rows or by its size, whichever
// comes first: Claude Code keeps 25,000 tokens of one by default.
const (
	getMax         = 50
	walkDefault    = 100
	walkMax        = 500
	tableDefault   = 25
	tableMax       = 200
	rowsMax        = 20
	targetsDefault = 100
	targetsMax     = 500
	searchDefault  = 20
	searchMax      = 100
	pageBytes      = 40 << 10
	valueMax       = 600
	descriptionMax = 4000
	childrenMax    = 60
)

// clamp is a limit asked for, the default when none was.
func clamp(asked, byDefault, most int) int {
	if asked <= 0 {
		return byDefault
	}
	return min(asked, most)
}

type none struct{}

type targetsIn struct {
	Search string `json:"search,omitempty" jsonschema:"only those with this in their label, their address, their asset ID, or what they last said they are: a maker, a model, switch"`
	Site   string `json:"site,omitempty" jsonschema:"only those of this site, as the person wrote it or as the devices say in their sysLocation, which they are then asked"`
	Group  string `json:"group,omitempty" jsonschema:"only those of this group"`
	Added  string `json:"addedSince,omitempty" jsonschema:"only those added to the list since that day, 2026-12-01"`
	After  string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit  int    `json:"limit,omitempty" jsonschema:"devices in a page: 100 unless given, 500 at most"`
}

type targetsOut struct {
	Targets []target       `json:"targets"`
	Total   int            `json:"total" jsonschema:"how many there are, on every page"`
	Groups  map[string]int `json:"groups,omitempty" jsonschema:"the groups and how many of them are in each, on the first page"`
	Sites   map[string]int `json:"sites,omitempty" jsonschema:"the sites the person wrote, likewise. Where devices say they are themselves is on the map: topology"`
	Note    string         `json:"note,omitempty"`
	page
}

type target struct {
	Address     string `json:"address"`
	Label       string `json:"label,omitempty"`
	Group       string `json:"group,omitempty"`
	Version     string `json:"version" jsonschema:"the SNMP version it is queried in"`
	Barred      bool   `json:"versionDisabled,omitempty" jsonschema:"that version is disabled by policy: nothing is sent to this device, which says nothing of its health"`
	Identifiers string `json:"identifiers,omitempty" jsonschema:"the name of the credential profile used, when it has one"`
	Asset       string `json:"asset,omitempty" jsonschema:"its ID in the person's own register of assets"`
	Simulated   string `json:"simulated,omitempty" jsonschema:"it is no real equipment but a device SnmpLens simulates: running or stopped"`
	Kind        string `json:"kind,omitempty" jsonschema:"what it last said it is, with vendor and model: switch, router, ap, phone, host, printer, ups. Left out when it was never asked"`
	Vendor      string `json:"vendor,omitempty"`
	Model       string `json:"model,omitempty"`
	LastAnswer  string `json:"lastAnswer,omitempty" jsonschema:"when it last answered the person's own checks"`
	Added       string `json:"added,omitempty" jsonschema:"the day it was added to the list; left out for one added before that was written down"`
	Changed     string `json:"changed,omitempty" jsonschema:"the day what the person wrote of it last changed"`
	Maintenance string `json:"maintenance,omitempty" jsonschema:"it is in maintenance now: until when and why. Its alerts are not sent meanwhile"`
	Origin      string `json:"origin,omitempty" jsonschema:"how it came: hand, discovery, scan, map, plan or simulator"`
	place
}

type getIn struct {
	Target string   `json:"target" jsonschema:"the device, by its address or label as the targets tool lists it"`
	OIDs   []string `json:"oids" jsonschema:"up to 50 objects, by name or numeric OID, each with its instance: sysUpTime.0, IF-MIB::ifOperStatus.3. A scalar may leave out its .0"`
}

type value struct {
	OID    string `json:"oid"`
	Name   string `json:"name,omitempty" jsonschema:"MODULE::object.instance, when a loaded MIB defines it"`
	Type   string `json:"type,omitempty"`
	Value  any    `json:"value,omitempty" jsonschema:"as the device sent it; octets that are not text are in hexadecimal"`
	Text   string `json:"text,omitempty" jsonschema:"what the value means: the enumeration's name, the bits that are set, a date, a duration, an address, a figure in its unit, the object an OID names"`
	Units  string `json:"units,omitempty" jsonschema:"what value counts, as it was sent"`
	Vendor string `json:"vendor,omitempty" jsonschema:"whose the OID is, when no loaded MIB names it"`
	Error  string `json:"error,omitempty"`
	// figure says that text is value in its unit: a number to count with is value.
	figure bool
}

// said is a value as a row gives it: what it means, or what it is.
func (v value) said() any {
	if v.Text != "" && !v.figure {
		return v.Text
	}
	return v.Value
}

type getOut struct {
	Target string  `json:"target"`
	Values []value `json:"values"`
}

type walkIn struct {
	Target string `json:"target" jsonschema:"the device, by its address or label as the targets tool lists it"`
	OID    string `json:"oid" jsonschema:"the subtree to read, by name or numeric OID: system, IF-MIB::ifXTable, 1.3.6.1.4.1.9"`
	After  string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit  int    `json:"limit,omitempty" jsonschema:"objects in a page: 100 unless given, 500 at most"`
}

type page struct {
	More bool   `json:"more" jsonschema:"whether there is more to read"`
	Next string `json:"next,omitempty" jsonschema:"what to pass as after for the next page"`
	// Stopped is why a page ended before its time.
	Stopped string `json:"stopped,omitempty" jsonschema:"why reading stopped before the page was full, when something went wrong"`
}

type walkOut struct {
	Target string  `json:"target"`
	Values []value `json:"values"`
	page
}

type tableIn struct {
	Target  string   `json:"target" jsonschema:"the device, by its address or label as the targets tool lists it"`
	Table   string   `json:"table" jsonschema:"the table, by name or numeric OID: ifTable, IF-MIB::ifXTable, ipNetToMediaTable"`
	Columns []string `json:"columns,omitempty" jsonschema:"the columns to read, by name; all of them when left out"`
	Rows    []string `json:"rows,omitempty" jsonschema:"only these rows, 20 at most, each by its instance or by its name on the device (ifName, ifDescr, ifAlias, ...): [\"Gi1/0/3\", \"10101\"]"`
	Joined  bool     `json:"joined,omitempty" jsonschema:"with rows: also what the other loaded tables say of the same things, ifXTable for ifTable"`
	After   string   `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit   int      `json:"limit,omitempty" jsonschema:"rows in a page: 25 unless given, 200 at most"`
}

type tableOut struct {
	Target  string   `json:"target"`
	Table   string   `json:"table"`
	Index   []string `json:"index" jsonschema:"the objects the rows are indexed by"`
	Columns []column `json:"columns"`
	Rows    []row    `json:"rows"`
	page
}

type column struct {
	Name   string `json:"name"`
	Syntax string `json:"syntax,omitempty"`
	Units  string `json:"units,omitempty"`
}

type row struct {
	Instance string            `json:"instance" jsonschema:"the row's instance, to write after a column's name in snmp_get"`
	Index    map[string]string `json:"index,omitempty" jsonschema:"the instance decoded"`
	Cells    map[string]any    `json:"cells" jsonschema:"each column's value, an enumeration as name(number); a column the row has no value in is absent"`
}

type describeIn struct {
	Object string `json:"object" jsonschema:"a name or a numeric OID, with or without an instance: ifOperStatus, IF-MIB::ifTable, 1.3.6.1.2.1.2.2.1.8.3"`
}

type object struct {
	OID         string           `json:"oid"`
	Name        string           `json:"name"`
	Module      string           `json:"module,omitempty"`
	Also        []string         `json:"alsoDefinedBy,omitempty" jsonschema:"other loaded modules that define it"`
	Instance    string           `json:"instance,omitempty" jsonschema:"what of the OID asked for is below this object"`
	Kind        string           `json:"kind" jsonschema:"Scalar, Table, Row, Column, Notification, Node, ..."`
	Syntax      string           `json:"syntax,omitempty"`
	Access      string           `json:"access,omitempty"`
	Status      string           `json:"status,omitempty"`
	Units       string           `json:"units,omitempty"`
	Allowed     string           `json:"allowed,omitempty" jsonschema:"what a number may be, or how many octets a text may have"`
	Values      map[string]int64 `json:"values,omitempty" jsonschema:"the enumeration's names and numbers"`
	Description string           `json:"description,omitempty"`
	Vendor      string           `json:"vendor,omitempty" jsonschema:"whose the OID is, when no loaded MIB names it"`
	Children    []string         `json:"children,omitempty" jsonschema:"the names directly below it"`
	Index       []string         `json:"index,omitempty" jsonschema:"for a table, a row or a column: what the rows are indexed by"`
}

type searchIn struct {
	Text  string `json:"text" jsonschema:"words to look for in the objects' names and descriptions; all of them must be found"`
	Limit int    `json:"limit,omitempty" jsonschema:"20 unless given, 100 at most"`
}

type searchOut struct {
	Objects []object `json:"objects"`
	Total   int      `json:"total" jsonschema:"how many were found, of which objects holds the first"`
}

type modulesIn struct {
	Query string `json:"query" jsonschema:"part of a module's name (CISCO-ENVMON), or a numeric OID, for the modules that define it"`
	Limit int    `json:"limit,omitempty" jsonschema:"20 unless given, 100 at most"`
}

type modulesOut struct {
	Modules []module `json:"modules"`
	Total   int      `json:"total"`
}

type module struct {
	Name   string `json:"name"`
	State  string `json:"state" jsonschema:"loaded; builtin; error (loaded in part); failed; off (in the library, switched off); index (not here, a source has it); missing (imported, found nowhere)"`
	Vendor string `json:"vendor,omitempty"`
	Root   string `json:"root,omitempty" jsonschema:"the OID its definitions start at"`
	// Sources are where the person can fetch it from in SnmpLens.
	Sources []string `json:"sources,omitempty" jsonschema:"the collections it can be fetched from in SnmpLens, by the person"`
}

func addTools(s *mcp.Server, rs source) {
	add(s, rs, tool[targetsIn, targetsOut]{
		name: "targets", title: "List the devices", device: true, // for a site, where they say they are
		description: "The devices that can be queried, with their labels: no other can be reached. On a large network, look for those a question names, or keep one site or one group, rather than reading them all.",
		asked:       func(in targetsIn) (string, string) { return "", asked(in.Search, in.Site, in.Group) },
		run:         tools.targets,
	})
	add(s, rs, tool[getIn, getOut]{
		name: "snmp_get", title: "Read objects", device: true,
		description: "Reads the current value of given objects from a device (SNMP GET).",
		asked:       func(in getIn) (string, string) { return in.Target, strings.Join(in.OIDs, " ") },
		run:         tools.get,
	})
	add(s, rs, tool[walkIn, walkOut]{
		name: "snmp_walk", title: "Walk a subtree", device: true,
		description: "Reads every object under an OID from a device, a page at a time. For a table, use snmp_table.",
		asked:       func(in walkIn) (string, string) { return in.Target, in.OID },
		run:         tools.walk,
	})
	add(s, rs, tool[tableIn, tableOut]{
		name: "snmp_table", title: "Read a table", device: true,
		description: "Reads a MIB table from a device as whole rows, the index decoded, a page at a time. Name the columns wanted when the table has many. Everything about one interface, sensor or disk is one call: its row by name, with joined.",
		asked: func(in tableIn) (string, string) {
			return in.Target, strings.TrimSpace(strings.Join(slices.Concat([]string{in.Table}, in.Rows, in.Columns), " "))
		},
		run: tools.table,
	})
	add(s, rs, tool[describeIn, object]{
		name: "mib_describe", title: "Describe an object",
		description: "What the loaded MIBs say of an object: its type, access, units, enumeration, description, and what is below it. Asks no device.",
		asked:       func(in describeIn) (string, string) { return "", in.Object },
		run:         tools.describe,
	})
	add(s, rs, tool[searchIn, searchOut]{
		name: "mib_search", title: "Search the objects",
		description: "Finds objects of the loaded MIBs by words in their names and descriptions. Asks no device.",
		asked:       func(in searchIn) (string, string) { return "", in.Text },
		run:         tools.search,
	})
	add(s, rs, tool[modulesIn, modulesOut]{
		name: "mib_find_module", title: "Find a MIB module",
		description: "Which MIB modules define an OID or bear a name, loaded or not: for an OID that comes back without a name, it says which module would name it. Asks no device and fetches nothing; the person adds a module in SnmpLens, MIB > Library.",
		asked:       func(in modulesIn) (string, string) { return "", in.Query },
		run:         tools.modules,
	})
	addSurvey(s, rs)
	addPlaces(s, rs)
	addMap(s, rs)
	addProblems(s, rs)
	addSupervisionTools(s, rs)
	addDevices(s, rs)
	addIncidents(s, rs)
	addMaintenances(s, rs)
	addAvailability(s, rs)
	addModels(s, rs)
	addDiagnostic(s, rs)
	addSimulator(s, rs)
	addTests(s, rs)
	addDocs(s, rs)
}

type tools struct {
	r     *app.AgentReader
	words func() *worded.Words
	docs  func(locale string) (*library, error)
}

func (t tools) targets(ctx context.Context, in targetsIn) (targetsOut, error) {
	out := targetsOut{Targets: []target{}}
	all, err := t.r.Devices()
	if err != nil {
		return out, err
	}
	if len(all) == 0 {
		out.Note = "The person has granted no target yet: it is done in SnmpLens, Settings > Agent."
		return out, nil
	}
	if in.Site != "" {
		if all, err = t.r.InSite(ctx, in.Site); err != nil {
			return out, err
		}
	}
	group, search := strings.TrimSpace(in.Group), strings.ToLower(strings.TrimSpace(in.Search))
	var since time.Time
	if in.Added != "" {
		if since, err = time.ParseInLocation(time.DateOnly, strings.TrimSpace(in.Added), time.Local); err != nil {
			return out, errors.New("addedSince is a day: 2026-12-01")
		}
	}
	all = slices.DeleteFunc(all, func(d app.AgentDevice) bool {
		return group != "" && !strings.EqualFold(d.Group, group) || !since.IsZero() && d.Since.Added.Before(since) ||
			!strings.Contains(strings.ToLower(strings.Join([]string{d.Label, d.Address, d.Asset, d.Said.Kind, d.Said.Vendor, d.Said.Model}, " ")), search)
	})
	out.Total = len(all)
	from := 0
	if after := strings.TrimSpace(in.After); after != "" {
		if from = 1 + slices.IndexFunc(all, func(d app.AgentDevice) bool { return d.Address == after }); from == 0 {
			return out, errPageGone
		}
	} else {
		out.Groups, out.Sites = map[string]int{}, map[string]int{}
		for _, d := range all {
			if d.Group != "" {
				out.Groups[cut(d.Group, nameLength)]++
			}
			if d.Place.Site != "" {
				out.Sites[cut(d.Place.Site, nameLength)]++
			}
		}
	}
	limit, size, more := clamp(in.Limit, targetsDefault, targetsMax), sizeOf(out), false
	pretended := t.r.SimulatedAmong(ctx)
	worked, _ := t.r.Maintained(ctx) // with nothing supervising there is none
	for _, d := range all[from:] {
		line := target{Address: d.Address, Label: d.Label, Group: d.Group, Version: d.Version, Barred: d.Barred, Identifiers: d.Identifiers, Asset: d.Asset, place: placeOf(d.Place.Site, d.Place.OnMap()),
			Kind: d.Said.Kind, Vendor: d.Said.Vendor, Model: d.Said.Model, LastAnswer: stamp(d.Said.At),
			Added: dayOf(d.Since.Added), Changed: dayOf(d.Since.Changed), Origin: d.Since.From}
		if runs, ok := pretended[d.Address]; ok {
			line.Simulated = "stopped"
			if runs {
				line.Simulated = "running"
			}
		}
		if r, ok := worked[d.Address]; ok {
			line.Maintenance = untilOf(r)
		}
		if size += sizeOf(line); len(out.Targets) > 0 && (len(out.Targets) == limit || size > pageBytes) {
			more = true
			break
		}
		out.Targets = append(out.Targets, line)
	}
	out.page = pageOf(more, nil, func() string { return out.Targets[len(out.Targets)-1].Address })
	return out, nil
}

func dayOf(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format(time.DateOnly)
}

// errPageGone is a page whose last device is not in the list any more.
var errPageGone = errors.New("the device the previous page ended on is not one of them any more: start again without after")

func (t tools) get(ctx context.Context, in getIn) (getOut, error) {
	out := getOut{Target: in.Target, Values: []value{}}
	if len(in.OIDs) == 0 {
		return out, errors.New("name at least one object")
	}
	if len(in.OIDs) > getMax {
		return out, fmt.Errorf("%d objects asked for: at most %d at once", len(in.OIDs), getMax)
	}
	// A device that is not granted is refused before its question is read.
	if _, err := t.r.Device(in.Target); err != nil {
		return out, err
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	oids := make([]string, len(in.OIDs))
	for i, q := range in.OIDs {
		if oids[i], err = instanceOf(mibs, q); err != nil {
			return out, err
		}
	}
	res, err := t.r.Get(ctx, in.Target, slices.Compact(slices.Sorted(slices.Values(oids))))
	if err != nil {
		return out, err
	}
	failed := 0
	for _, oid := range oids {
		if v, ok := res.Results[oid]; ok {
			out.Values = append(out.Values, shown(mibs, v))
			continue
		}
		failed++
		v := named(mibs, oid)
		v.Error = res.Errors[oid]
		out.Values = append(out.Values, v)
	}
	// Nothing answered at all is the device's failure, and is said as one.
	if failed == len(oids) {
		return getOut{Target: in.Target, Values: []value{}}, errors.New(snmp.DeviceError(out.Values[0].Error))
	}
	return out, nil
}

// instanceOf is the OID of an object to GET: a scalar named without its
// instance has the only one it can have, and a column without one is a
// question for another tool.
func instanceOf(mibs *mib.Service, query string) (string, error) {
	o, err := mibs.Describe(query)
	if err != nil {
		// A dotted OID on no loaded MIB's path can still be asked.
		return mibs.OIDOf(query)
	}
	switch {
	case o.Instance != "":
		return o.Oid + "." + o.Instance, nil
	case o.Kind == "Scalar":
		return o.Oid + ".0", nil
	case o.Kind == "Column":
		return "", fmt.Errorf("%s is a table's column: add a row's instance (%s.1), or read the table with snmp_table", o.Name, o.Name)
	case o.Kind == "Table" || o.Kind == "Row":
		return "", fmt.Errorf("%s is a table: read it with snmp_table", o.Name)
	}
	return "", fmt.Errorf("%s holds no value of its own: walk it with snmp_walk", o.Name)
}

func (t tools) walk(ctx context.Context, in walkIn) (walkOut, error) {
	out := walkOut{Target: in.Target, Values: []value{}}
	if _, err := t.r.Device(in.Target); err != nil {
		return out, err
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	root, err := mibs.OIDOf(in.OID)
	if err != nil {
		return out, err
	}
	read, more, err := t.r.Walk(ctx, in.Target, root, strings.TrimSpace(in.After), clamp(in.Limit, walkDefault, walkMax))
	if err != nil && len(read) == 0 {
		return out, said(err)
	}
	size := 0
	for i, v := range read {
		s := shown(mibs, v)
		if size += sizeOf(s); size > pageBytes && i > 0 {
			more = true
			break
		}
		out.Values = append(out.Values, s)
	}
	out.page = pageOf(more, err, func() string { return out.Values[len(out.Values)-1].OID })
	return out, nil
}

// pageOf is how a page ends: next is only asked for when there is a page to go
// on from. An error that comes after part of it was read is said beside it.
func pageOf(more bool, err error, next func() string) page {
	p := page{More: more || err != nil}
	if err != nil {
		p.Stopped = said(err).Error()
	}
	if p.More {
		p.Next = next()
	}
	return p
}

// said is an error as the agent reads it.
func said(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("the device had not answered in full after %s", callTimeout)
	}
	return err
}

func sizeOf(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}

func (t tools) table(ctx context.Context, in tableIn) (tableOut, error) {
	out := tableOut{Target: in.Target, Index: []string{}, Columns: []column{}, Rows: []row{}}
	if _, err := t.r.Device(in.Target); err != nil {
		return out, err
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	oid, err := mibs.OIDOf(in.Table)
	if err != nil {
		return out, err
	}
	info, err := mibs.Table(oid)
	if err != nil {
		return out, fmt.Errorf("%s is not a table the loaded MIBs describe (%w): snmp_walk reads any subtree", in.Table, err)
	}
	whole := *info
	if in.Joined {
		if len(in.Rows) == 0 {
			return out, errors.New("joined goes with rows: name the ones wanted")
		}
		for _, other := range mibs.TablesAlike(info) {
			whole.Columns = append(slices.Clip(whole.Columns), other.Columns...)
		}
	}
	if len(in.Rows) > rowsMax {
		return out, fmt.Errorf("%d rows asked for: at most %d at once", len(in.Rows), rowsMax)
	}
	columns, err := columnsOf(&whole, in.Columns)
	if err != nil {
		return out, err
	}
	out.Table = info.Name
	for _, i := range info.Index {
		out.Index = append(out.Index, i.Name)
	}
	oids := make([]string, len(columns))
	for i, c := range columns {
		oids[i] = c.Oid
		units := ""
		if o, err := mibs.Describe(c.Oid); err == nil {
			units = o.Writing.Counted()
		}
		out.Columns = append(out.Columns, column{Name: c.Name, Syntax: c.Syntax, Units: units})
	}
	var read []snmp.TableRow
	more := false
	if len(in.Rows) > 0 {
		read, err = t.rowsNamed(ctx, mibs, in.Target, info, in.Rows, oids)
	} else {
		read, more, err = t.r.Table(ctx, in.Target, oids, strings.TrimSpace(in.After), clamp(in.Limit, tableDefault, tableMax))
	}
	if err != nil && len(read) == 0 {
		return out, said(err)
	}
	instances := make([]string, len(read))
	for i, r := range read {
		instances[i] = r.Instance
	}
	decoded := mibs.DecodeIndexes(info.Oid, instances)
	size := 0
	for i, r := range read {
		line := row{Instance: r.Instance, Cells: map[string]any{}}
		if i < len(decoded) && decoded[i].Error == "" {
			line.Index = map[string]string{}
			for _, p := range decoded[i].Parts {
				line.Index[p.Name] = cut(p.Display, valueMax)
			}
		}
		for _, c := range columns {
			if cell, ok := r.Cells[c.Oid]; ok {
				line.Cells[c.Name] = cellOf(mibs, cell)
			}
		}
		if size += sizeOf(line); size > pageBytes && i > 0 {
			more = true
			break
		}
		out.Rows = append(out.Rows, line)
	}
	out.page = pageOf(more, err, func() string { return out.Rows[len(out.Rows)-1].Instance })
	return out, nil
}

// rowsNamed reads some rows of a table alone: those of the instances given, and those the
// device calls by the names given, which are looked for in the columns that name rows, of
// this table and of those with a row for the same things.
func (t tools) rowsNamed(ctx context.Context, mibs *mib.Service, target string, info *mib.TableInfo, asked, columns []string) ([]snmp.TableRow, error) {
	var instances, names []string
	for _, q := range asked {
		if q = strings.TrimSpace(q); instanceLike(q) {
			instances = append(instances, strings.TrimPrefix(q, "."))
		} else if q != "" {
			names = append(names, q)
		}
	}
	if len(names) > 0 {
		var naming []string
		for _, table := range append([]mib.TableInfo{*info}, mibs.TablesAlike(info)...) {
			for _, c := range table.Columns {
				if _, _, ok := c.NamesRows(); ok && c.Access != "NotAccessible" {
					naming = append(naming, c.Oid)
				}
			}
		}
		if len(naming) == 0 {
			return nil, fmt.Errorf("no column of %s names its rows: give their instances", info.Name)
		}
		found := map[string]bool{}
		for after, more := "", true; more; {
			var rows []snmp.TableRow
			var err error
			if rows, more, err = t.r.Table(ctx, target, naming, after, tableMax); err != nil {
				return nil, err
			}
			for _, r := range rows {
				after = r.Instance
				for _, cell := range r.Cells {
					said, _ := cell.Value.(string)
					i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, strings.TrimSpace(said)) })
					if i < 0 {
						continue
					}
					found[names[i]] = true
					if !slices.Contains(instances, r.Instance) {
						instances = append(instances, r.Instance)
					}
				}
			}
			more = more && len(rows) > 0 && len(found) < len(names)
		}
		for _, n := range names {
			if !found[n] {
				return nil, fmt.Errorf("%s has no row called %q", info.Name, n)
			}
		}
	}
	if len(instances) > rowsMax {
		return nil, fmt.Errorf("%d rows of %s are called so: at most %d at once, give the instances wanted", len(instances), info.Name, rowsMax)
	}
	var oids []string
	for _, inst := range instances {
		for _, col := range columns {
			oids = append(oids, col+"."+inst)
		}
	}
	got, err := t.r.Get(ctx, target, oids)
	if err != nil {
		return nil, err
	}
	var out []snmp.TableRow
	for _, inst := range instances {
		row := snmp.TableRow{Instance: inst, Cells: map[string]*snmp.Result{}}
		for _, col := range columns {
			if v, ok := got.Results[col+"."+inst]; ok && !absent(v) {
				row.Cells[col] = v
			}
		}
		if len(row.Cells) == 0 {
			return nil, fmt.Errorf("%s has no row %s", info.Name, inst)
		}
		out = append(out, row)
	}
	return out, nil
}

// instanceLike says that a row is asked for by its instance: numbers and dots.
func instanceLike(q string) bool {
	return q != "" && strings.Trim(q, "0123456789.") == ""
}

// cellOf is a value as a row gives it.
func cellOf(mibs *mib.Service, r *snmp.Result) any { return shown(mibs, r).said() }

// columnsOf are the columns to read: those named, or every one a manager may
// read less those of the index, which every row carries decoded already.
func columnsOf(info *mib.TableInfo, names []string) ([]mib.TableColumn, error) {
	var readable, rest []mib.TableColumn
	for _, c := range info.Columns {
		if c.Access == "NotAccessible" || c.Access == "Notify" {
			continue
		}
		readable = append(readable, c)
		if !c.IsIndex {
			rest = append(rest, c)
		}
	}
	if len(names) == 0 {
		if len(rest) == 0 {
			rest = readable
		}
		if len(rest) == 0 {
			return nil, fmt.Errorf("%s has no column that can be read", info.Name)
		}
		return rest, nil
	}
	var out []mib.TableColumn
	for _, name := range names {
		// "IF-MIB::ifDescr" as well as "ifDescr", and the OID.
		short := strings.TrimPrefix(strings.TrimSpace(name), ".")
		if _, after, ok := strings.Cut(short, "::"); ok {
			short = after
		}
		i := slices.IndexFunc(readable, func(c mib.TableColumn) bool { return c.Name == short || c.Oid == short })
		if i < 0 {
			have := make([]string, len(readable))
			for i, c := range readable {
				have[i] = c.Name
			}
			return nil, fmt.Errorf("%s has no column %q that can be read; it has %s", info.Name, name, strings.Join(have, ", "))
		}
		if !slices.ContainsFunc(out, func(c mib.TableColumn) bool { return c.Oid == readable[i].Oid }) {
			out = append(out, readable[i])
		}
	}
	return out, nil
}

func (t tools) describe(ctx context.Context, in describeIn) (object, error) {
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return object{}, err
	}
	o, err := mibs.Describe(in.Object)
	if err != nil {
		return object{}, fmt.Errorf("%w; mib_search looks for words, and mib_find_module for a module that is not loaded", err)
	}
	out := objectOf(o, descriptionMax)
	out.Children = o.Children
	if len(out.Children) > childrenMax {
		out.Children = append(slices.Clone(out.Children[:childrenMax]), fmt.Sprintf("… %d in all", len(o.Children)))
	}
	if o.Kind == "Table" || o.Kind == "Row" || o.Kind == "Column" {
		if info, err := mibs.Table(o.Oid); err == nil {
			for _, i := range info.Index {
				out.Index = append(out.Index, i.Name)
			}
		}
	}
	return out, nil
}

func objectOf(o mib.ObjectInfo, description int) object {
	access := o.Access
	if access == "Unknown" {
		access = ""
	}
	return object{
		OID: o.Oid, Name: o.Name, Module: o.Module, Also: o.Also, Instance: o.Instance, Kind: o.Kind, Syntax: o.Syntax,
		Access: access, Status: o.Status, Units: o.Writing.Counted(), Allowed: o.Allows(), Values: o.EnumValues,
		Description: cut(o.Description, description), Vendor: o.Vendor,
	}
}

func (t tools) search(ctx context.Context, in searchIn) (searchOut, error) {
	out := searchOut{Objects: []object{}}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	if strings.TrimSpace(in.Text) == "" {
		return out, errors.New("give at least one word to look for")
	}
	found, total := mibs.SearchObjects(in.Text, clamp(in.Limit, searchDefault, searchMax))
	out.Total = total
	for _, o := range found {
		// Enough to choose by; mib_describe gives the rest.
		short := objectOf(o, 160)
		short.Values, short.Allowed = nil, ""
		out.Objects = append(out.Objects, short)
	}
	return out, nil
}

func (t tools) modules(ctx context.Context, in modulesIn) (modulesOut, error) {
	out := modulesOut{Modules: []module{}}
	if strings.TrimSpace(in.Query) == "" {
		return out, errors.New("give part of a module's name, or an OID")
	}
	rows, total, err := t.r.FindModules(ctx, in.Query, clamp(in.Limit, searchDefault, searchMax))
	if err != nil {
		return out, err
	}
	out.Total = total
	for _, r := range rows {
		m := module{Name: r.Module, State: r.State, Vendor: r.Vendor, Root: r.Root}
		for _, c := range r.Copies {
			if !slices.Contains(m.Sources, c.SourceName) {
				m.Sources = append(m.Sources, c.SourceName)
			}
		}
		out.Modules = append(out.Modules, m)
	}
	return out, nil
}

// named is an OID with the name the loaded MIBs give it, when an object that
// holds a value does.
func named(mibs *mib.Service, oid string) value {
	oid = strings.TrimPrefix(oid, ".")
	v := value{OID: oid}
	o, err := mibs.Describe(oid)
	if err != nil {
		return v
	}
	v.Vendor = o.Vendor
	if o.Kind != "Scalar" && o.Kind != "Column" {
		return v
	}
	v.Name, v.Units = o.Name, o.Writing.Counted()
	if o.Module != "" {
		v.Name = o.Module + "::" + v.Name
	}
	if o.Instance != "" {
		v.Name += "." + o.Instance
	}
	return v
}

// shown is a value read, with what the MIBs say of it.
func shown(mibs *mib.Service, r *snmp.Result) value {
	v := named(mibs, r.Oid)
	switch r.Type {
	case "NoSuchObject", "NoSuchInstance", "EndOfMibView":
		v.Error = "the device has no such object (" + strings.ToLower(r.Type[:1]) + r.Type[1:] + ")"
		return v
	}
	v.Type, v.Value = r.Type, r.Value
	switch x := r.Value.(type) {
	case string:
		v.Value = cut(x, valueMax)
		if b, ok := r.Octets(); ok {
			if s, ok := mibs.ResolveOid(v.OID).Octets(b, "none"); ok && s != x {
				v.Text = cut(s, valueMax)
			}
		}
		if r.Type == "ObjectIdentifier" {
			if o, err := mibs.Describe(x); err == nil && o.Name != "" {
				v.Text = strings.Trim(o.Name+"."+o.Instance, ".")
				if o.Vendor != "" {
					v.Text += " (" + o.Vendor + ")"
				}
			}
		}
	case int64:
		v.Text = meaning(mibs, v.OID, r.Type, x)
	}
	if v.Text == "" && r.Type != "TimeTicks" {
		// Said only when it is not the value with its units after it.
		if w := mibs.ResolveOid(v.OID).Writing; w.Measure().Power != 0 {
			v.Text = w.Figure(fmt.Sprint(r.Value))
			v.figure = v.Text != ""
		}
	}
	return v
}

// meaning is what a number stands for: an enumeration's name, or the duration
// of a count of hundredths of a second.
func meaning(mibs *mib.Service, oid, typ string, n int64) string {
	if typ == "TimeTicks" {
		s := n / 100
		return fmt.Sprintf("%dd %02dh %02dm %02ds", s/86400, s%86400/3600, s%3600/60, s%60)
	}
	if typ != "Integer" {
		return ""
	}
	if name := mibs.ResolveOid(oid).Enum(n); name != "" {
		return fmt.Sprintf("%s(%d)", name, n)
	}
	return ""
}
