package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/snmp"

	"github.com/gosnmp/gosnmp"
)

// deviceRequest is a request to a device: a target is asked with its own
// identifiers, and one that is no target yet with the profile it answered to
// in a discovery, or with the defaults.
func (a *App) deviceRequest(device, answeredTo string) (snmp.SnmpRequest, error) {
	d := a.loadSettings()
	id := targetIdentity(d, device)
	if answeredTo != "" && !slices.ContainsFunc(readTargetBook(d).List, func(t Target) bool { return t.Address == device }) {
		if i := slices.IndexFunc(profilesOf(d), func(p profile) bool { return p.ID == answeredTo }); i >= 0 {
			id = profilesOf(d)[i].over(id)
		}
	}
	return a.snmpRequest(id, []string{device})
}

// ReadDevice reads one section of a device's sheet. answeredTo is the profile a
// discovery found it with, for a device that is no target. What was read before
// an error comes back with it: an agent that fails on one table answers the
// others. Nothing is kept.
func (l *Lifecycle) ReadDevice(ctx context.Context, device, answeredTo string, section devicesheet.Section) (devicesheet.Sheet, error) {
	req, err := l.a.deviceRequest(device, answeredTo)
	if err != nil {
		return devicesheet.Sheet{}, err
	}
	q := devicesheet.Asks(section)
	answer := devicesheet.Answer{At: time.Now(), Objects: map[string]gosnmp.SnmpPDU{}}
	if len(q.Objects) > 0 {
		for _, m := range l.a.snmpClient.GetMany(ctx, req.Targets, q.Objects, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3) {
			for oid, r := range m.Results {
				if p, ok := r.PDU(); ok {
					answer.Objects[strings.TrimPrefix(oid, ".")] = p
				}
			}
			// Every device has the first of the system's. SNMPv1 refuses the
			// others one by one, which says nothing of the device.
			if section == devicesheet.System && len(m.Results) == 0 {
				return devicesheet.Sheet{}, fmt.Errorf("%s: %s", device, m.Errors[q.Objects[0]])
			}
		}
	}
	var failed error
	for i, t := range q.Tables {
		rows, more, err := l.a.snmpClient.TableRows(ctx, req, t.Columns, "", t.Max)
		if ctx.Err() != nil {
			return devicesheet.Sheet{}, ctx.Err()
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", device, err))
		}
		answer.Tables = append(answer.Tables, sheetRows(rows))
		answer.More = answer.More || more && i == 0
	}
	return devicesheet.Read(section, answer), failed
}

func sheetRows(rows []snmp.TableRow) []devicesheet.Row {
	out := make([]devicesheet.Row, len(rows))
	for i, row := range rows {
		cells := make(map[string]gosnmp.SnmpPDU, len(row.Cells))
		for col, r := range row.Cells {
			if p, ok := r.PDU(); ok {
				cells[col] = p
			}
		}
		out[i] = devicesheet.Row{Instance: row.Instance, Cells: cells}
	}
	return out
}
