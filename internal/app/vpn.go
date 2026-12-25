package app

import (
	"context"
	"fmt"
	"strings"

	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/vpn"
)

const (
	// maxVPNRows is how many rows are read of one of the tables: a large hub
	// has some thousands of tunnels, and two SAs or more to each.
	maxVPNRows = 50_000
	// vpnPage is how many are read before saying where the reading is.
	vpnPage = 200
)

// ReadVPN reads the IKE and IPsec security associations a device gives, asked
// with its own identifiers. said is told how many rows were read so far. What was
// read before an error, or before ctx was done, comes back with it. Nothing asked
// for holds a key, and nothing is written.
func (l *Lifecycle) ReadVPN(ctx context.Context, device string, said func(read int)) (*vpn.Table, error) {
	req, err := l.a.snmpRequest(targetIdentity(l.a.loadSettings(), device), []string{device})
	if err != nil {
		return nil, err
	}
	t := &vpn.Table{}
	defer t.Arrange()
	if err := l.readTunnels(ctx, req, t, func(s vpn.Source) []string { return s.Columns }, maxVPNRows, said); err != nil {
		return t, fmt.Errorf("%s: %w", device, err)
	}
	if t.Family == "" {
		return t, nil
	}
	at := &routes.Table{}
	err = l.readAddresses(ctx, req, at)
	t.Addresses = at.Addresses
	if err != nil {
		return t, fmt.Errorf("%s: %w", device, err)
	}
	return t, nil
}

// readTunnels reads the tables of the makes a device has, the columns given of
// each: none leaves a table alone.
func (l *Lifecycle) readTunnels(ctx context.Context, req snmp.SnmpRequest, t *vpn.Table, columns func(vpn.Source) []string, most int, said func(int)) error {
	// One GETNEXT says which make's MIB the device has, before any table is read:
	// a device with none is told from one whose tables are empty.
	roots := make([]string, len(vpn.Families))
	for i, f := range vpn.Families {
		roots[i] = f.Root
	}
	next, err := l.a.snmpClient.NextOf(ctx, req, roots)
	if err != nil {
		return err
	}
	for i, f := range vpn.Families {
		if next[i] == nil || !strings.HasPrefix(strings.TrimPrefix(next[i].Oid, "."), f.Root+".") {
			continue
		}
		t.Family = f.Name
		for _, s := range f.Sources {
			if asked := columns(s); len(asked) > 0 && t.Wants(s) {
				if err := l.readVPNTable(ctx, req, t, s, asked, most, said); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (l *Lifecycle) readVPNTable(ctx context.Context, req snmp.SnmpRequest, t *vpn.Table, s vpn.Source, columns []string, most int, said func(int)) error {
	after, read := "", 0
	for {
		rows, more, err := l.a.snmpClient.TableRows(ctx, req, columns, after, min(vpnPage, most-read))
		page := make([]vpn.Row, len(rows))
		for i, row := range rows {
			page[i] = vpn.Row{Instance: row.Instance, Cells: cellPDUs(row)}
		}
		t.Add(s, page)
		if read += len(rows); len(rows) > 0 {
			after = rows[len(rows)-1].Instance
			said(len(t.Entries))
		}
		if err != nil || !more {
			return err
		}
		if read >= most {
			t.More = true
			return nil
		}
	}
}
