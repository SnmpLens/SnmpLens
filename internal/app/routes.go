package app

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/snmp"
)

const (
	// maxRoutes is how many routes are read of one device. A router of the
	// Internet's holds a million, which would take it an hour to say.
	maxRoutes = 100_000
	// routesPage is how many are read before saying where the reading is.
	routesPage = 500
	// maxRoutePorts bounds the interfaces whose names are read.
	maxRoutePorts = 10_000
	// maxSamePrefix bounds the routes to one prefix.
	maxSamePrefix = 32
)

const ifNameColumn, ifDescrColumn = "1.3.6.1.2.1.31.1.1.1.1", "1.3.6.1.2.1.2.2.1.2"

// ReadRoutes reads a device's routing table, asked with its own identifiers.
// said is told how many routes were read so far. What was read before an error,
// or before ctx was done, comes back with it.
func (l *Lifecycle) ReadRoutes(ctx context.Context, device string, said func(read int)) (*routes.Table, error) {
	req, err := l.a.snmpRequest(targetIdentity(l.a.loadSettings(), device), []string{device})
	if err != nil {
		return nil, err
	}
	t := &routes.Table{}
	for _, s := range routes.Sources {
		if err := l.readRouteTable(ctx, req, t, s, said); err != nil {
			// The names and the addresses would take the time the routes did not
			// get: what is shown says it was cut.
			return t, fmt.Errorf("%s: %w", device, err)
		}
		if t.More || t.Enough() {
			break
		}
	}
	if err := l.readAddresses(ctx, req, t); err != nil {
		return t, fmt.Errorf("%s: %w", device, err)
	}
	if len(t.Routes) == 0 {
		return t, nil
	}
	rows, _, err := l.a.snmpClient.TableRows(ctx, req, []string{ifNameColumn, ifDescrColumn}, "", maxRoutePorts)
	names := map[int]string{}
	for _, row := range rows {
		index, wrong := strconv.Atoi(row.Instance)
		if wrong != nil {
			continue
		}
		for _, col := range []string{ifDescrColumn, ifNameColumn} {
			if cell := row.Cells[col]; cell != nil {
				if name, _ := cell.Value.(string); name != "" {
					names[index] = name
				}
			}
		}
	}
	t.NamePorts(names)
	if err != nil {
		return t, fmt.Errorf("%s: %w", device, err)
	}
	return t, nil
}

// readAddresses reads a device's own addresses, which say whose the other end of
// a route or of a tunnel is.
func (l *Lifecycle) readAddresses(ctx context.Context, req snmp.SnmpRequest, t *routes.Table) error {
	for _, columns := range routes.AddressColumns {
		rows, _, err := l.a.snmpClient.TableRows(ctx, req, columns, "", maxRoutePorts)
		t.AddAddresses(routeRows(rows))
		if err != nil {
			return err
		}
	}
	return nil
}

// RouteTo asks a device which of its routes take an address, the best first,
// and whether it gives its routes at all. A few requests however long its table
// is: the tables are asked for the prefixes the address is in, and not read
// (routes.Question).
func (l *Lifecycle) RouteTo(ctx context.Context, device string, to netip.Addr) (found []routes.Route, given bool, err error) {
	req, err := l.a.snmpRequest(targetIdentity(l.a.loadSettings(), device), []string{device})
	if err != nil {
		return nil, false, err
	}
	for _, s := range routes.Sources {
		questions := s.Questions(to)
		if len(questions) == 0 {
			continue
		}
		oids := []string{s.Any(to).OID}
		for _, q := range questions {
			oids = append(oids, q.OID)
		}
		next, err := l.a.snmpClient.NextOf(ctx, req, oids)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", device, err)
		}
		holds := func(q routes.Question, r *snmp.Result) bool {
			if r == nil {
				return false
			}
			instance := s.Instance(r.Oid)
			return instance != "" && (q.Under == "" || q.Holds(instance))
		}
		if !holds(s.Any(to), next[0]) {
			continue // the older tables may have them
		}
		t := &routes.Table{}
		for i, q := range questions {
			if !holds(q, next[i+1]) {
				continue
			}
			rows, _, err := l.a.snmpClient.TableRows(ctx, req, s.Columns, q.After, maxSamePrefix)
			if err != nil {
				return nil, false, fmt.Errorf("%s: %w", device, err)
			}
			t.Add(s, routeRows(slices.DeleteFunc(rows, func(r snmp.TableRow) bool { return !q.Holds(r.Instance) })))
			// The longest prefix may be one the device does not use.
			if at := t.Lookup(to); len(at) > 0 {
				for _, i := range at {
					found = append(found, t.Routes[i])
				}
				l.nameRoutePorts(ctx, req, found)
				break
			}
		}
		return found, true, nil
	}
	return nil, false, nil
}

// nameRoutePorts gives a few routes the names of their interfaces. A device
// that does not say them is no reason to say nothing of its routes.
func (l *Lifecycle) nameRoutePorts(ctx context.Context, req snmp.SnmpRequest, found []routes.Route) {
	var oids []string
	for _, r := range found {
		if r.IfIndex > 0 {
			i := "." + strconv.Itoa(r.IfIndex)
			oids = append(oids, ifNameColumn+i, ifDescrColumn+i)
		}
	}
	if len(oids) == 0 {
		return
	}
	got := l.a.snmpClient.GetMany(ctx, req.Targets, oids, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3)[0].Results
	for i := range found {
		for _, col := range []string{ifDescrColumn, ifNameColumn} {
			if r := got[col+"."+strconv.Itoa(found[i].IfIndex)]; r != nil {
				if name, _ := r.Value.(string); name != "" && r.Type == "OctetString" {
					found[i].Port = name
				}
			}
		}
	}
}

func (l *Lifecycle) readRouteTable(ctx context.Context, req snmp.SnmpRequest, t *routes.Table, s routes.Source, said func(int)) error {
	after := ""
	for {
		rows, more, err := l.a.snmpClient.TableRows(ctx, req, s.Columns, after, min(routesPage, maxRoutes-len(t.Routes)))
		t.Add(s, routeRows(rows))
		if len(rows) > 0 {
			after = rows[len(rows)-1].Instance
			said(len(t.Routes))
		}
		if err != nil || !more {
			return err
		}
		if len(t.Routes) >= maxRoutes {
			t.More = true
			return nil
		}
	}
}

func routeRows(rows []snmp.TableRow) []routes.Row {
	out := make([]routes.Row, len(rows))
	for i, row := range rows {
		out[i] = routes.Row{Instance: row.Instance, Cells: cellPDUs(row)}
	}
	return out
}

// cellPDUs are a row's cells as gosnmp decoded them.
func cellPDUs(row snmp.TableRow) map[string]gosnmp.SnmpPDU {
	cells := make(map[string]gosnmp.SnmpPDU, len(row.Cells))
	for col, r := range row.Cells {
		if p, ok := r.PDU(); ok {
			cells[col] = p
		}
	}
	return cells
}
