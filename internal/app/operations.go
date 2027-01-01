package app

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/mib"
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

// Operation is what the Operations tab asks of every enabled target, or of
// Targets alone.
type Operation struct {
	Kind string
	// Targets, when there are any, are the only ones asked, switched off or not:
	// the person named them.
	Targets []string
	// OID is what is asked for. A GET's may be several (SplitOIDs), read in
	// one request.
	OID          string
	NonRepeaters int
	// MaxRepetitions is how many values a GETBULK asks for, and each request of a
	// walk: 0 has one ask for as many as the target's settings say.
	MaxRepetitions int
	// Value and ValueType are a SET's: the value as typed, and the type it goes
	// as when no loaded MIB describes the object (meant). Reading settles a value
	// that is a text or octets as well, and Octets are those a device was read of,
	// which go as they are in the place of Value.
	Value, ValueType string
	Reading          mib.Reading
	Octets           []byte
	// Quiet leaves the operation out of the history: a table read again
	// every few seconds would fill it.
	Quiet bool
	// Resume is a walk that was cut, gone on with: a device is asked for what
	// follows what it was read of, and one read whole is not asked again.
	Resume *Ran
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

// IsOID says that a text is an OID written in figures.
func IsOID(s string) bool { return numericOID.MatchString(s) }

// getMany reads several OIDs of each target in one request, so that what
// comes back is one instant of the device: a list, as a walk's is, an OID in
// error a line of it that says so. What is no OID is said and not sent, since
// it would cost the others their request.
func (a *App) getMany(r snmp.SnmpRequest, oids []string, w *snmp.Watch) []*snmp.BulkResult {
	var asked []string
	for _, oid := range oids {
		if numericOID.MatchString(oid) {
			asked = append(asked, oid)
		}
	}
	var out []*snmp.BulkResult
	for _, m := range a.snmpClient.GetManyWatched(r, asked, w) {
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
				failed := snmp.DeviceError(msg)
				silent = silent && (why == "" || why == failed)
				why = failed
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
		w.Done(b)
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
	// Entry is what the history keeps it as, "" for one it does not. It is written there behind
	// the operation: OpRun.Lost says that it could not be.
	Entry string
}

// Cut says a walk ended before its end, for one target at least.
func (r Ran) Cut() bool {
	return slices.ContainsFunc(r.Results, func(b *snmp.BulkResult) bool { return b != nil && b.Partial != "" })
}

// operationRequests is groupTargetsByConfig: the enabled targets, or those
// the operation names, one request per identity — the same identifiers and the
// same transport — in the order its first target is listed, the credentials
// opened.
//
// A target whose timeout is its own keeps it, whatever the operation's is: one
// that needs longer needs it for each.
func (a *App) operationRequests(d settingsDoc, op Operation) ([]snmp.SnmpRequest, []string, error) {
	var (
		reqs    []snmp.SnmpRequest
		ids     []identity
		targets []string
		limit   = opTimeouts(d).of(op.Kind)
	)
	idOf, overrides := identitiesOf(d), overridesOf(d)
	for _, t := range readTargetBook(d).List {
		if len(op.Targets) == 0 && !t.Enabled || len(op.Targets) > 0 && !slices.Contains(op.Targets, t.Address) {
			continue
		}
		targets = append(targets, t.Address)
		id := idOf(t.Address)
		if _, own := overrides(t.Address)["timeout"]; limit > 0 && !own {
			id.Timeout = limit
		}
		i := 0
		for i < len(ids) && ids[i] != id {
			i++
		}
		if i == len(ids) {
			ids = append(ids, id)
			reqs = append(reqs, snmp.SnmpRequest{OID: op.OID})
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
		reqs[i].Repetitions = opened.Repetitions
		if op.MaxRepetitions > 0 {
			reqs[i].Repetitions = op.MaxRepetitions
		}
	}
	return reqs, targets, nil
}

// runOperation sends op to its targets, a request per identity at once, and
// keeps it in the history as the webview does: what was asked, in the version
// the header shows, what came back, and how long it took.
// run follows it and stops it; nil for one nobody watches.
func (a *App) runOperation(op Operation, run *OpRun) (Ran, error) {
	if run == nil {
		run = NewOpRun()
	}
	oids := SplitOIDs(op.OID)
	after := map[string]string{}
	var set snmp.SetVar
	send := map[string]func(snmp.SnmpRequest, *snmp.Watch) []*snmp.BulkResult{
		OpGet: func(r snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult {
			if len(oids) > 1 {
				return a.getMany(r, oids, w)
			}
			return a.snmpClient.GetWatched(r, w)
		},
		OpGetNext: a.snmpClient.GetNextWatched,
		OpWalk: func(r snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult {
			return a.snmpClient.WalkWatched(r, after, w)
		},
		OpGetBulk: func(r snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult {
			return a.snmpClient.GetBulkWatched(snmp.GetBulkRequest{SnmpRequest: r, NonRepeaters: op.NonRepeaters, MaxRepetitions: op.MaxRepetitions}, w)
		},
		OpSet: func(r snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult {
			return a.snmpClient.SetWatched(snmp.SetRequest{SnmpRequest: r, Value: set.Value, ValueType: set.Type, Octets: set.Octets}, w)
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
	reqs, targets, err := a.operationRequests(d, op)
	ran := Ran{Targets: targets}
	switch {
	case len(targets) == 0:
		return ran, ErrNoTargets
	case op.Kind == OpGetBulk && version == "v1":
		return ran, ErrBulkInV1
	}
	if op.Kind == OpSet {
		var no error
		if set, no = a.meant(snmp.SetVar{Oid: op.OID, Value: op.Value, Type: op.ValueType, Octets: op.Octets}, op.Reading); no != nil {
			return ran, no
		}
	}
	if op.Resume != nil {
		ran.Targets = op.Resume.Targets
		reqs, after = whatIsLeft(reqs, op.Resume.Results)
	}
	entry := map[string]any{"operation": op.Kind, "targets": ran.Targets, "oid": op.OID, "version": version}
	if op.Kind == OpSet {
		entry["value"], entry["valueType"] = op.Value, op.ValueType
	}
	if err != nil {
		entry["error"], entry["success"] = err.Error(), false
		if !op.Quiet {
			ran.Entry, run.saving = a.remember(entry, start, "")
		}
		return ran, err
	}

	var limit time.Duration
	if op.Kind == OpWalk {
		limit = time.Duration(opTimeouts(d).WalkMinutes) * time.Minute
	}
	watch := run.Ask(reqs, limit, op.Resume)
	answers := make([][]*snmp.BulkResult, len(reqs))
	var wg sync.WaitGroup
	for i, r := range reqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = send(r, watch)
		}()
	}
	wg.Wait()
	by := map[string]*snmp.BulkResult{}
	for _, r := range slices.Concat(answers...) {
		if op.Quiet && r.Partial != "" {
			// Read again, a table that came back in part has not come back.
			r.Result, r.Error, r.Partial = nil, r.Partial, ""
		}
		by[r.Target] = r
	}
	ran.Results = []*snmp.BulkResult{}
	if op.Resume != nil {
		for _, was := range op.Resume.Results {
			ran.Results = append(ran.Results, wentOn(was, by[was.Target]))
		}
	} else {
		for _, r := range reqs {
			for _, t := range r.Targets {
				if by[t] != nil {
					ran.Results = append(ran.Results, by[t])
				}
			}
		}
	}
	failed := false
	for _, r := range ran.Results {
		failed = failed || r.Error != "" || r.Partial != ""
		ran.Total += varbinds(r)
	}
	// The list is whoever asked's from here on, while this one is written.
	entry["results"], entry["success"] = slices.Clone(ran.Results), !failed
	if op.Kind == OpWalk || op.Kind == OpGetBulk {
		entry["totalResults"] = ran.Total
	}
	if !op.Quiet {
		part := ""
		if op.Resume != nil {
			part = op.Resume.Entry // one walk is one entry, the whole of it in the place of its part
		}
		ran.Entry, run.saving = a.remember(entry, start, part)
	}
	return ran, nil
}

// whatIsLeft is what a walk that was cut has still to ask: the targets it was
// cut for, and the last object each of them gave.
func whatIsLeft(reqs []snmp.SnmpRequest, results []*snmp.BulkResult) ([]snmp.SnmpRequest, map[string]string) {
	after := map[string]string{}
	for _, r := range results {
		if r == nil || r.Partial == "" || r.Result == nil {
			continue
		}
		if vbs, ok := r.Result.Value.([]*snmp.Result); ok && len(vbs) > 0 {
			after[r.Target] = vbs[len(vbs)-1].Oid
		}
	}
	var left []snmp.SnmpRequest
	for _, r := range reqs {
		r.Targets = slices.DeleteFunc(slices.Clone(r.Targets), func(t string) bool { return after[t] == "" })
		if len(r.Targets) > 0 {
			left = append(left, r)
		}
	}
	return left, after
}

// wentOn is a target's walk with what it was gone on with: as it was when
// nothing more came, and why.
func wentOn(was, more *snmp.BulkResult) *snmp.BulkResult {
	if more == nil {
		return was
	}
	out := *was
	out.ResponseTimeMs += more.ResponseTimeMs
	out.Partial = cmp.Or(more.Error, more.Partial)
	if more.Result != nil {
		first, _ := was.Result.Value.([]*snmp.Result)
		rest, _ := more.Result.Value.([]*snmp.Result)
		walked := *was.Result
		walked.Value = slices.Concat(first, rest)
		out.Result = &walked
	}
	return &out
}

// varbinds is how many varbinds a walk's or a GETBULK's result holds, as
// the webview counts res.result.value.length.
func varbinds(r *snmp.BulkResult) int {
	if r == nil || r.Result == nil {
		return 0
	}
	vbs, _ := r.Result.Value.([]*snmp.Result)
	return len(vbs)
}

var historySeq atomic.Int64

// remember has entry written into the history, in the place of another one when there is,
// named and dated as historyStore.add names and dates it, and returns its ID at once. A history
// that cannot be written costs the entry and nothing else, as the webview's fire-and-forget does.
func (a *App) remember(entry map[string]any, start time.Time, instead string) (string, *saving) {
	now := time.Now()
	id := fmt.Sprintf("%d-%d", now.UnixMilli(), historySeq.Add(1)-1)
	if a.team != nil {
		id = a.team.name() + "/" + id // as its server calls it (Answerer.SaveHistoryEntry)
	}
	entry["id"] = id
	entry["timestamp"] = now.UTC().Format("2006-01-02T15:04:05.000Z")
	entry["duration"] = now.Sub(start).Milliseconds()
	return id, a.history.do(func() error {
		if err := a.SaveHistoryEntry(entry); err != nil || instead == "" {
			return err
		}
		if err := a.Backend.DeleteHistoryEntry(instead); err != nil {
			logs.Warnf("history: %v", err)
		}
		return nil
	})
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
	vars, err := a.allMeant(vars)
	if err != nil {
		return nil, err
	}
	d := a.loadSettings()
	id := targetIdentity(d, target)
	if _, own := overrideOf(d, target)["timeout"]; !own {
		id.Timeout = cmp.Or(opTimeouts(d).Set, id.Timeout)
	}
	if id, err = a.open(id); err != nil {
		return nil, err
	}
	results := a.snmpClient.SetMultiple([]string{target}, vars, id.Community, id.SnmpVersion, id.Port, id.Timeout, id.Retries, id.v3())
	if len(results) == 0 || results[0] == nil {
		return nil, fmt.Errorf("%s did not answer", target)
	}
	return results[0], nil
}
