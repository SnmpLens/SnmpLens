package app

import (
	"context"
	"fmt"
	"strconv"
	"sync"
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
			cells[col] = trafficCell(r.Value)
		}
		out = append(out, traffic.Row{Index: index, Cells: cells})
	}
	return out
}

func trafficCell(value any) traffic.Cell {
	if text, ok := value.(string); ok {
		return traffic.Cell{Text: text}
	}
	if f, err := strconv.ParseFloat(fmt.Sprint(value), 64); err == nil {
		return traffic.Cell{Num: &f}
	}
	return traffic.Cell{}
}

// ReadPorts reads the counters of some ports of several devices, given by their
// ifIndex: what a map asks of the ends of its links. before has the reading
// before of each device. One that did not answer is not in what is returned.
func (l *Lifecycle) ReadPorts(ctx context.Context, ports map[string][]int, before map[string]*traffic.Reading) (map[string]*traffic.Reading, error) {
	identity := identitiesOf(l.a.loadSettings())
	out := make(map[string]*traffic.Reading, len(ports))
	var mu sync.Mutex
	var wg sync.WaitGroup
	turn := make(chan struct{}, mapAskParallel)
	for device, indexes := range ports {
		req, err := l.a.snmpRequest(identity(device), []string{device})
		if err != nil {
			return nil, err
		}
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			if ctx.Err() != nil {
				return
			}
			was := before[device]
			columns := traffic.OctetColumns(was)
			var oids []string
			for _, i := range indexes {
				for _, c := range columns {
					oids = append(oids, c+"."+strconv.Itoa(i))
				}
			}
			at := time.Now()
			got := l.a.snmpClient.GetMany(ctx, req.Targets, oids, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3)[0].Results
			if len(got) == 0 {
				return
			}
			rows := make([]traffic.Row, 0, len(indexes))
			for _, i := range indexes {
				row := traffic.Row{Index: i, Cells: map[string]traffic.Cell{}}
				for _, c := range columns {
					if r := got[c+"."+strconv.Itoa(i)]; r != nil {
						row.Cells[c] = trafficCell(r.Value)
					}
				}
				rows = append(rows, row)
			}
			mu.Lock()
			defer mu.Unlock()
			out[device] = traffic.Read(rows, at, was)
		})
	}
	wg.Wait()
	return out, ctx.Err()
}

// DescribeObject says what the loaded MIBs know of the object a person names,
// as ifHCInOctets.3 or IF-MIB::ifHCInOctets.3.
func (l *Lifecycle) DescribeObject(name string) (mib.ObjectInfo, error) {
	return l.a.mibService.Describe(name)
}
