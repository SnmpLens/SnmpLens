package app

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/traffic"
)

// maxTrafficPorts bounds the ports read of one device: a chassis has hundreds,
// and a router with a tunnel per customer thousands.
const maxTrafficPorts = 2000

// ReadTraffic reads the counters of every port of a device, asked with its own
// identifiers. before is the reading before it, nil for the first: what does not
// change is read once. Nothing is kept: what goes through each port is
// traffic.Between of two of them.
func (l *Lifecycle) ReadTraffic(ctx context.Context, device string, before *traffic.Reading) (*traffic.Reading, error) {
	req, err := l.a.snmpRequest(targetIdentity(l.a.loadSettings(), device), []string{device})
	if err != nil {
		return nil, err
	}
	// The time is the beginning's: every reading takes about as long, so a port
	// is read as long after it each time.
	at := time.Now()
	rows, more, err := l.a.snmpClient.TableRows(ctx, req, traffic.Columns(before), "", maxTrafficPorts)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", device, err)
	}
	r := traffic.Read(trafficRows(rows), at, before)
	r.More = more
	return r, nil
}

func trafficRows(rows []snmp.TableRow) []traffic.Row {
	out := make([]traffic.Row, 0, len(rows))
	for _, row := range rows {
		index, err := strconv.Atoi(row.Instance)
		if err != nil {
			continue
		}
		cells := make(map[string]traffic.Cell, len(row.Cells))
		for col, r := range row.Cells {
			var c traffic.Cell
			switch v := r.Value.(type) {
			case string:
				c.Text = v
			default:
				if f, err := strconv.ParseFloat(fmt.Sprint(v), 64); err == nil {
					c.Num = &f
				}
			}
			cells[col] = c
		}
		out = append(out, traffic.Row{Index: index, Cells: cells})
	}
	return out
}

// DescribeObject says what the loaded MIBs know of the object a person names,
// as ifHCInOctets.3 or IF-MIB::ifHCInOctets.3.
func (l *Lifecycle) DescribeObject(name string) (mib.ObjectInfo, error) {
	return l.a.mibService.Describe(name)
}
