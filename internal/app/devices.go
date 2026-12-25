package app

import (
	"context"

	"github.com/gosnmp/gosnmp"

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

	Discover(cidr, community, version string, port, timeoutSec int, v3 snmp.V3Params) []snmp.DiscoveryResult
	DiscoverWith(cidr string, creds []snmp.DiscoveryCredential, port, timeoutSec int) []snmp.DiscoveryResult
	FindTargets(ctx context.Context, targets []string, creds []snmp.DiscoveryCredential, port, timeoutSec int, found func(snmp.DiscoveryResult))

	SendTrap(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) error
	SendInform(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) snmp.InformResult

	SetDebugMode(enabled bool)
	GetDebugLog() []snmp.DebugEntry
	ClearDebugLog()
}

var _ devices = (*snmp.Client)(nil)
