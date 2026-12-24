package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"SnmpLens/pkg/snmp"
)

// The Operations tab's requests, for a window drawn without the webview:
// one per set of identifiers, as executeGrouped sends them, and the history
// entry each leaves, as historyStore.add writes it.

// ErrNoTargets is "enter at least one target": no target is enabled.
var ErrNoTargets = errors.New("no target is enabled")

// ErrBulkInV1 is GETBULK asked in SNMPv1, which has no such PDU.
var ErrBulkInV1 = errors.New("GETBULK requires SNMP v2c or v3")

// The operations a window may run through RunOperation.
const (
	OpGet     = "GET"
	OpSet     = "SET"
	OpGetNext = "GETNEXT"
	OpGetBulk = "GETBULK"
	OpWalk    = "WALK"
)

// Operation is what the Operations tab asks of every enabled target.
type Operation struct {
	Kind string
	// OID is what is asked for. A GET's may be several (SplitOIDs), read in
	// one request.
	OID            string
	NonRepeaters   int
	MaxRepetitions int
	// Value and ValueType are a SET's: the value as typed, and the type it is
	// sent as — the MIB's syntax, read by snmp.buildPDU as the webview's is.
	Value, ValueType string
	// Quiet leaves the operation out of the history: a table read again
	// every few seconds would fill it.
	Quiet bool
}

// SplitOIDs is the OIDs a GET's field names, separated by commas, semicolons
// or spaces, each once and in the order they are written.
func SplitOIDs(s string) []string {
	var out []string
	for _, oid := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		if !slices.Contains(out, oid) {
			out = append(out, oid)
		}
	}
	return out
}

var numericOID = regexp.MustCompile(`^\.?[0-9]+(\.[0-9]+)+$`)

// getMany reads several OIDs of each target in one request, so that what
// comes back is one instant of the device: a list, as a walk's is, an OID in
// error a line of it that says so. What is no OID is said and not sent, since
// it would cost the others their request.
func (a *App) getMany(r snmp.SnmpRequest, oids []string) []*snmp.BulkResult {
	var asked []string
	for _, oid := range oids {
		if numericOID.MatchString(oid) {
			asked = append(asked, oid)
		}
	}
	var out []*snmp.BulkResult
	for _, m := range a.snmpClient.GetMany(context.Background(), r.Targets, asked, r.Community, r.Version, r.Port, r.Timeout, r.Retries, r.V3) {
		b := &snmp.BulkResult{Target: m.Target, ResponseTimeMs: m.ResponseTimeMs}
		list, silent := make([]*snmp.Result, 0, len(oids)), len(m.Results) == 0
		why := ""
		for _, oid := range oids {
			switch res, msg := m.Results[oid], m.Errors[oid]; {
			case res != nil:
				list = append(list, res)
			case msg != "":
				// The same of every OID, it is the device's error and not
				// one of theirs.
				silent = silent && (why == "" || why == msg)
				why = msg
				list = append(list, &snmp.Result{Oid: oid, Type: "Error", Value: msg})
			default:
				list = append(list, &snmp.Result{Oid: oid, Type: "Error", Value: "this is not a numeric OID"})
			}
		}
		if silent && why != "" {
			b.Error = why
		} else {
			b.Result = &snmp.Result{Oid: strings.Join(oids, ", "), Type: "GetResponse", Value: list}
		}
		out = append(out, b)
	}
	return out
}

// Ran is what an operation found: one result per target, the groups in the
// order their first target is listed, each in the order of its targets.
type Ran struct {
	Results []*snmp.BulkResult
	// Targets is every enabled target, as the history names them.
	Targets []string
	// Total is how many varbinds a walk or a GETBULK returned, over every
	// target.
	Total int
}

// operationRequests is groupTargetsByConfig: the enabled targets, one
// request per identity — the same identifiers and the same transport — in
// the order its first target is listed, the credentials opened.
func (a *App) operationRequests(d settingsDoc, oid string) ([]snmp.SnmpRequest, []string, error) {
	var (
		reqs    []snmp.SnmpRequest
		ids     []identity
		targets []string
	)
	for _, t := range readTargetBook(d).List {
		if !t.Enabled {
			continue
		}
		targets = append(targets, t.Address)
		id := targetIdentity(d, t.Address)
		i := 0
		for i < len(ids) && ids[i] != id {
			i++
		}
		if i == len(ids) {
			ids = append(ids, id)
			reqs = append(reqs, snmp.SnmpRequest{OID: oid})
		}
		reqs[i].Targets = append(reqs[i].Targets, t.Address)
	}
	for i, id := range ids {
		opened, err := a.open(id)
		if err != nil {
			return nil, targets, err
		}
		reqs[i].Community, reqs[i].Version, reqs[i].V3 = opened.Community, opened.SnmpVersion, opened.v3()
		reqs[i].Port, reqs[i].Timeout, reqs[i].Retries = opened.Port, opened.Timeout, opened.Retries
	}
	return reqs, targets, nil
}

// runOperation sends op to every enabled target, a request per identity at
// once, and keeps it in the history as the webview does: what was asked,
// in the version the header shows, what came back, and how long it took.
func (a *App) runOperation(op Operation) (Ran, error) {
	oids := SplitOIDs(op.OID)
	send := map[string]func(snmp.SnmpRequest) []*snmp.BulkResult{
		OpGet: func(r snmp.SnmpRequest) []*snmp.BulkResult {
			if len(oids) > 1 {
				return a.getMany(r, oids)
			}
			return a.SnmpGet(r)
		},
		OpGetNext: a.SnmpGetNext,
		OpWalk:    a.SnmpWalk,
		OpGetBulk: func(r snmp.SnmpRequest) []*snmp.BulkResult {
			return a.SnmpGetBulk(snmp.GetBulkRequest{SnmpRequest: r, NonRepeaters: op.NonRepeaters, MaxRepetitions: op.MaxRepetitions})
		},
		// SnmpSet journals what a device refused, when the service's
		// settings ask for it.
		OpSet: func(r snmp.SnmpRequest) []*snmp.BulkResult {
			return a.SnmpSet(snmp.SetRequest{SnmpRequest: r, Value: op.Value, ValueType: op.ValueType})
		},
	}[op.Kind]
	if send == nil {
		return Ran{}, fmt.Errorf("no operation %q", op.Kind)
	}
	if op.Kind == OpGet && len(oids) > 0 {
		op.OID = strings.Join(oids, ", ")
	}
	start := time.Now()
	d := a.loadSettings()
	version := defaultIdentity(d).SnmpVersion
	reqs, targets, err := a.operationRequests(d, op.OID)
	ran := Ran{Targets: targets}
	switch {
	case len(targets) == 0:
		return ran, ErrNoTargets
	case op.Kind == OpGetBulk && version == "v1":
		return ran, ErrBulkInV1
	}
	entry := map[string]any{"operation": op.Kind, "targets": targets, "oid": op.OID, "version": version}
	if op.Kind == OpSet {
		entry["value"], entry["valueType"] = op.Value, op.ValueType
	}
	if err != nil {
		entry["error"], entry["success"] = err.Error(), false
		if !op.Quiet {
			a.remember(entry, start)
		}
		return ran, err
	}

	answers := make([][]*snmp.BulkResult, len(reqs))
	var wg sync.WaitGroup
	for i, r := range reqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = send(r)
		}()
	}
	wg.Wait()
	ran.Results = []*snmp.BulkResult{}
	failed := false
	for _, rs := range answers {
		for _, r := range rs {
			ran.Results = append(ran.Results, r)
			failed = failed || r.Error != ""
			ran.Total += varbinds(r)
		}
	}
	entry["results"], entry["success"] = ran.Results, !failed
	if op.Kind == OpWalk || op.Kind == OpGetBulk {
		entry["totalResults"] = ran.Total
	}
	if !op.Quiet {
		a.remember(entry, start)
	}
	return ran, nil
}

// varbinds is how many varbinds a walk's or a GETBULK's result holds, as
// the webview counts res.result.value.length.
func varbinds(r *snmp.BulkResult) int {
	if r == nil || r.Result == nil {
		return 0
	}
	switch v := r.Result.Value.(type) {
	case []*snmp.Result:
		return len(v)
	case []interface{}:
		return len(v)
	}
	return 0
}

var historySeq atomic.Int64

// remember writes entry into the history, named and dated as
// historyStore.add names and dates it. A history that cannot be written
// costs the entry and nothing else, as the webview's fire-and-forget does.
func (a *App) remember(entry map[string]any, start time.Time) {
	now := time.Now()
	entry["id"] = fmt.Sprintf("%d-%d", now.UnixMilli(), historySeq.Add(1)-1)
	entry["timestamp"] = now.UTC().Format("2006-01-02T15:04:05.000Z")
	entry["duration"] = now.Sub(start).Milliseconds()
	if err := a.SaveHistoryEntry(entry); err != nil {
		log.Printf("history: %v", err)
	}
}

// writeRow writes a conceptual row's varbinds in one SET to the one target
// whose table it is, with that target's identifiers, as handleTableRowWrite
// does: a row belongs to the agent that holds it, and index 3 of a table on
// another device is another thing entirely. Nothing is kept in the history;
// a device's refusal is audited as any SET's.
func (a *App) writeRow(target string, vars []snmp.SetVar) (*snmp.BulkResult, error) {
	if strings.TrimSpace(target) == "" {
		return nil, ErrNoTargets
	}
	id, err := a.open(targetIdentity(a.loadSettings(), target))
	if err != nil {
		return nil, err
	}
	results := a.SnmpSetMultiple(snmp.SetMultiRequest{SnmpRequest: snmp.SnmpRequest{
		Targets: []string{target}, Community: id.Community, Version: id.SnmpVersion, V3: id.v3(),
		Port: id.Port, Timeout: id.Timeout, Retries: id.Retries,
	}, Vars: vars})
	if len(results) == 0 || results[0] == nil {
		return nil, fmt.Errorf("%s did not answer", target)
	}
	return results[0], nil
}
