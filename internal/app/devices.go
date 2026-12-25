package app

import (
	"context"
	"fmt"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/snmp"
)

// devices is what this application asks of the network over SNMP, and all of it:
// from this computer (snmp.Client), or from the server, which has the
// identifiers and is where the devices can be reached from (teamwindow.go).
type devices interface {
	Get(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult
	GetNext(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult
	GetBulk(targets []string, oid, community, version string, port, timeoutSec, retries, nonRepeaters, maxRepetitions int, v3 snmp.V3Params) []*snmp.BulkResult
	Walk(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult
	Set(targets []string, oid, community, value, valueType, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult
	SetMultiple(targets []string, vars []snmp.SetVar, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult
	GetMany(ctx context.Context, targets []string, oids []string, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.MultiResult

	GetWatched(req snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult
	GetNextWatched(req snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult
	GetBulkWatched(req snmp.GetBulkRequest, w *snmp.Watch) []*snmp.BulkResult
	WalkWatched(req snmp.SnmpRequest, after map[string]string, w *snmp.Watch) []*snmp.BulkResult
	SetWatched(req snmp.SetRequest, w *snmp.Watch) []*snmp.BulkResult
	GetManyWatched(req snmp.SnmpRequest, oids []string, w *snmp.Watch) []*snmp.MultiResult

	WalkPage(ctx context.Context, req snmp.SnmpRequest, after string, limit int) ([]*snmp.Result, bool, error)
	TableRows(ctx context.Context, req snmp.SnmpRequest, columns []string, after string, limit int) ([]snmp.TableRow, bool, error)
	NextOf(ctx context.Context, req snmp.SnmpRequest, oids []string) ([]*snmp.Result, error)
	Record(ctx context.Context, req snmp.SnmpRequest, roots []string, keep func(gosnmp.SnmpPDU) error) error

	DiscoverWith(ctx context.Context, cidr string, creds []snmp.DiscoveryCredential, port, timeoutSec int, progress func(snmp.Scanned)) []snmp.DiscoveryResult
	FindTargets(ctx context.Context, targets []string, creds []snmp.DiscoveryCredential, port, timeoutSec int, found func(snmp.DiscoveryResult))

	SendTrap(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) error
	SendInform(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) snmp.InformResult

	SetDebugMode(enabled bool)
	GetDebugLog() []snmp.DebugEntry
	ClearDebugLog()
}

// ownDevices are the devices as this computer asks them. What one refuses to have
// written goes in the journal from here, whoever sent it: the window, the card of
// an agent, somebody at a window of this server.
type ownDevices struct {
	*snmp.Client
	a *App
}

var _ devices = ownDevices{}

func (d ownDevices) Set(targets []string, oid, community, value, valueType, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	return d.SetWatched(snmp.SetRequest{Value: value, ValueType: valueType, SnmpRequest: snmp.SnmpRequest{
		Targets: targets, OID: oid, Community: community, Version: version, Port: port, Timeout: timeoutSec, Retries: retries, V3: v3,
	}}, nil)
}

func (d ownDevices) SetWatched(req snmp.SetRequest, w *snmp.Watch) []*snmp.BulkResult {
	results := d.Client.SetWatched(req, w)
	d.a.journalRefusedSets(req.OID, results)
	return results
}

func (d ownDevices) SetMultiple(targets []string, vars []snmp.SetVar, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	results := d.Client.SetMultiple(targets, vars, community, version, port, timeoutSec, retries, v3)
	if len(vars) > 0 {
		// One event a refused request, not a varbind: the SET is atomic, so a
		// dozen events would say one thing a dozen times.
		d.a.journalRefusedSets(vars[0].Oid, results)
	}
	return results
}

// journalRefusedSets journals the SETs that were refused.
//
// A SET is the one operation that CHANGES a device, so a refused one is worth
// keeping: it is either a permissions problem or someone attempting a change
// they should not. Only failures are recorded, and never the value that was
// being written — an audit trail must not become somewhere passwords or
// community strings accumulate in the clear.
func (a *App) journalRefusedSets(oid string, results []*snmp.BulkResult) {
	if !a.serviceCfg.AuditFailedSets || a.host == nil {
		return
	}
	for _, r := range results {
		if r == nil || r.Error == "" || r.Error == snmp.Stopped {
			continue
		}
		a.host.Journal(events.Event{
			Category: events.CategoryOperation,
			Kind:     events.KindOperationFailed,
			Severity: "warning",
			Source:   r.Target,
			OID:      oid,
			TitleKey: "events.kind." + events.KindOperationFailed,
			Summary:  fmt.Sprintf("SET %s on %s was refused: %s", oid, r.Target, r.Error),
		})
	}
}
