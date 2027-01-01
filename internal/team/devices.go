package team

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/snmp"
)

// What is asked of a device through a server names the device, and nothing of
// whom it is asked as: the server has the identifiers, and works out which.

// DeviceQuestion is which device, how long to wait for it, how many times, and
// in which VLAN's context.
type DeviceQuestion struct {
	Target string `json:"target"`
	OID    string `json:"oid,omitempty"`
	// Timeout is in seconds, 0 for the target's own.
	Timeout int `json:"timeout,omitempty"`
	Retries int `json:"retries"`
	VLAN    int `json:"vlan,omitempty"`
}

// DeviceValues are the objects asked of one device.
type DeviceValues struct {
	Results map[string]*snmp.Wire `json:"results"`
	Errors  map[string]string     `json:"errors,omitempty"`
	TookMs  int64                 `json:"tookMs"`
}

// DeviceRow is a row of a table.
type DeviceRow struct {
	Instance string                `json:"i"`
	Cells    map[string]*snmp.Wire `json:"c"`
}

// DevicePart is what was read before what stopped it, which comes with it: an
// error alone would lose the rest.
type DevicePart struct {
	Rows []DeviceRow  `json:"rows,omitempty"`
	List []*snmp.Wire `json:"list,omitempty"`
	More bool         `json:"more,omitempty"`
	Why  string       `json:"why,omitempty"`
}

func (p DevicePart) err() error {
	if p.Why == "" {
		return nil
	}
	return errors.New(p.Why)
}

// The operations a device may be asked, as the Operations tab names them.
const (
	Get     = "GET"
	GetNext = "GETNEXT"
	GetBulk = "GETBULK"
	Walk    = "WALK"
)

// DeviceOp is an operation asked of one device. A SET is no part of it.
type DeviceOp struct {
	Kind           string `json:"kind"`
	After          string `json:"after,omitempty"`
	NonRepeaters   int    `json:"nonRepeaters,omitempty"`
	MaxRepetitions int    `json:"maxRepetitions,omitempty"`
}

// DeviceNews is where it is: how many requests left and were answered since the
// last, and what a walk read.
type DeviceNews struct {
	Sent     int          `json:"sent,omitempty"`
	Answered int          `json:"answered,omitempty"`
	Read     []*snmp.Wire `json:"read,omitempty"`
}

// DeviceAnswer is what it gave.
type DeviceAnswer struct {
	Result  *snmp.Wire `json:"result,omitempty"`
	Error   string     `json:"error,omitempty"`
	TookMs  int64      `json:"tookMs"`
	Partial string     `json:"partial,omitempty"`
}

// DeviceWrite is a SET: its varbinds are taken together or not at all.
type DeviceWrite struct {
	Vars []snmp.SetVar `json:"vars"`
	// Octets are those of each varbind that no text holds, at its place. A server that does not
	// know of them would write what Value says: it is not sent any (TakesOctets).
	Octets [][]byte `json:"octets,omitempty"`
}

// TakesOctets is what a server that reads DeviceWrite.Octets says that it knows (Welcome.Shares).
const TakesOctets = "octets"

// writeOf is a SET as it crosses. Octets that are a text go as one, which every server reads.
func writeOf(vars []snmp.SetVar) DeviceWrite {
	w := DeviceWrite{Vars: slices.Clone(vars)}
	for i, v := range vars {
		switch {
		case v.Octets == nil:
		case utf8.Valid(v.Octets):
			w.Vars[i].Value = string(v.Octets)
		default:
			if w.Octets == nil {
				w.Octets = make([][]byte, len(vars))
			}
			w.Octets[i] = v.Octets
		}
	}
	return w
}

// Asked are its varbinds as they were asked for.
func (w DeviceWrite) Asked() []snmp.SetVar {
	for i, b := range w.Octets {
		if i < len(w.Vars) && len(b) > 0 {
			w.Vars[i].Octets = b
		}
	}
	return w.Vars
}

// Asker makes a call of the server: a Link, or a connection of a test.
type Asker interface {
	Call(ctx context.Context, take func(json.RawMessage), method string, params []any, results ...any) error
}

// Devices are the server's devices, asked as a snmp.Client asks its own. What
// the request says of whom it is asked as is not read.
type Devices struct{ Asker }

// question is how one device is asked: the identifiers of a request are not the
// window's to know, but for the VLAN a Cisco's community or context names.
func question(r snmp.SnmpRequest, target string) DeviceQuestion {
	q := DeviceQuestion{Target: target, OID: r.OID, Timeout: r.Timeout, Retries: r.Retries}
	if _, vlan, ok := strings.Cut(r.Community, "@"); ok {
		q.VLAN, _ = strconv.Atoi(vlan)
	} else if vlan, ok := strings.CutPrefix(r.V3.ContextName, "vlan-"); ok {
		q.VLAN, _ = strconv.Atoi(vlan)
	}
	return q
}

// each runs do for every target at once, and gives the answers in their order.
func each[T any](targets []string, do func(target string) T) []T {
	out := make([]T, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() { out[i] = do(t) })
	}
	wg.Wait()
	return out
}

func contextOf(w *snmp.Watch, target string) context.Context {
	if w == nil || w.Context == nil {
		return context.Background()
	}
	return w.Context(target)
}

func one(r snmp.SnmpRequest) (string, error) {
	if len(r.Targets) != 1 {
		return "", errors.New("one device is asked at a time")
	}
	return r.Targets[0], nil
}

func results(list []*snmp.Wire) []*snmp.Result {
	out := make([]*snmp.Result, len(list))
	for i, w := range list {
		out[i] = w.Result()
	}
	return out
}

// Wires are results as they cross.
func Wires(list []*snmp.Result) []*snmp.Wire {
	out := make([]*snmp.Wire, len(list))
	for i, r := range list {
		out[i] = snmp.ToWire(r)
	}
	return out
}

func (d Devices) GetManyWatched(r snmp.SnmpRequest, oids []string, w *snmp.Watch) []*snmp.MultiResult {
	return each(r.Targets, func(target string) *snmp.MultiResult {
		m := &snmp.MultiResult{Target: target, Results: map[string]*snmp.Result{}, Errors: map[string]string{}}
		var got DeviceValues
		if err := d.Call(contextOf(w, target), nil, "DeviceMany", []any{question(r, target), oids}, &got); err != nil {
			for _, oid := range oids {
				m.Errors[oid] = stopped(err)
			}
			return m
		}
		m.ResponseTimeMs = got.TookMs
		for oid, v := range got.Results {
			m.Results[oid] = v.Result()
		}
		maps.Copy(m.Errors, got.Errors)
		return m
	})
}

// stopped says how something ended as snmp.Client would.
func stopped(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return snmp.Stopped
	case errors.Is(err, context.DeadlineExceeded):
		return snmp.OutOfTime
	}
	return err.Error()
}

func plain(targets []string, oid string, port, timeoutSec, retries int, community, version string, v3 snmp.V3Params) snmp.SnmpRequest {
	return snmp.SnmpRequest{Targets: targets, OID: oid, Community: community, Version: version, Port: port, Timeout: timeoutSec, Retries: retries, V3: v3}
}

func (d Devices) GetMany(ctx context.Context, targets []string, oids []string, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.MultiResult {
	return d.GetManyWatched(plain(targets, "", port, timeoutSec, retries, community, version, v3), oids,
		&snmp.Watch{Context: func(string) context.Context { return ctx }})
}

func (d Devices) TableRows(ctx context.Context, r snmp.SnmpRequest, columns []string, after string, limit int) ([]snmp.TableRow, bool, error) {
	target, err := one(r)
	if err != nil {
		return nil, false, err
	}
	var got DevicePart
	if err := d.Call(ctx, nil, "DeviceRows", []any{question(r, target), columns, after, limit}, &got); err != nil {
		return nil, false, err
	}
	rows := make([]snmp.TableRow, len(got.Rows))
	for i, row := range got.Rows {
		rows[i] = snmp.TableRow{Instance: row.Instance, Cells: make(map[string]*snmp.Result, len(row.Cells))}
		for k, v := range row.Cells {
			rows[i].Cells[k] = v.Result()
		}
	}
	return rows, got.More, got.err()
}

func (d Devices) WalkPage(ctx context.Context, r snmp.SnmpRequest, after string, limit int) ([]*snmp.Result, bool, error) {
	target, err := one(r)
	if err != nil {
		return nil, false, err
	}
	var got DevicePart
	if err := d.Call(ctx, nil, "DevicePage", []any{question(r, target), after, limit}, &got); err != nil {
		return nil, false, err
	}
	return results(got.List), got.More, got.err()
}

func (d Devices) NextOf(ctx context.Context, r snmp.SnmpRequest, oids []string) ([]*snmp.Result, error) {
	target, err := one(r)
	if err != nil {
		return nil, err
	}
	var got []*snmp.Wire
	err = d.Call(ctx, nil, "DeviceNext", []any{question(r, target), oids}, &got)
	return results(got), err
}

func (d Devices) Record(ctx context.Context, r snmp.SnmpRequest, roots []string, keep func(gosnmp.SnmpPDU) error) error {
	target, err := one(r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Enough of a root is not said to the server, which goes on with it: its
	// next varbinds are left out here.
	skipped := ""
	var broken error
	err = d.Call(ctx, func(raw json.RawMessage) {
		var part []snmp.WirePDU
		if broken != nil {
			return
		}
		if broken = json.Unmarshal(raw, &part); broken != nil {
			cancel()
			return
		}
		for _, w := range part {
			p := w.PDU()
			name := strings.TrimPrefix(p.Name, ".")
			if skipped != "" && strings.HasPrefix(name, skipped) {
				continue
			}
			err := keep(p)
			if errors.Is(err, snmp.ErrNextRoot) {
				for _, root := range roots {
					if root = strings.TrimPrefix(root, ".") + "."; strings.HasPrefix(name, root) {
						skipped = root
					}
				}
			} else if err != nil {
				broken = err
				cancel()
				return
			}
		}
	}, "DeviceRecord", []any{question(r, target), roots})
	if broken != nil {
		return broken
	}
	return err
}

// maxSaid is how many requests a server says it sent at once, at most.
const maxSaid = 100_000

func (d Devices) ask(r snmp.SnmpRequest, op func(target string) DeviceOp, w *snmp.Watch) []*snmp.BulkResult {
	return each(r.Targets, func(target string) *snmp.BulkResult {
		// The news come on the goroutine that reads the connection, which goes
		// on for a moment after an operation is given up.
		var mu sync.Mutex
		var read []*snmp.Result
		over := false
		news := func(raw json.RawMessage) {
			var n DeviceNews
			if json.Unmarshal(raw, &n) != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if over {
				return
			}
			if w != nil {
				// Whatever the server says of itself: it is counted one by one.
				n.Sent, n.Answered = min(n.Sent, maxSaid), min(n.Answered, maxSaid)
				for range n.Sent {
					if w.Sent != nil {
						w.Sent(target)
					}
				}
				for range n.Answered {
					if w.Answered != nil {
						w.Answered(target)
					}
				}
			}
			for _, x := range n.Read {
				v := x.Result()
				read = append(read, v)
				if w != nil && w.Read != nil {
					w.Read(target, v)
				}
			}
		}
		out := &snmp.BulkResult{Target: target}
		var got DeviceAnswer
		o := op(target)
		err := d.Call(contextOf(w, target), news, "DeviceAsk", []any{question(r, target), o}, &got)
		mu.Lock()
		over = true
		walked := slices.Clone(read)
		mu.Unlock()
		switch {
		case err == nil:
			out.Error, out.Partial, out.ResponseTimeMs, out.Result = got.Error, got.Partial, got.TookMs, got.Result.Result()
			if o.Kind == Walk && out.Result != nil {
				out.Result.Value = walked
			}
		case o.Kind == Walk && len(walked) > 0 && w != nil:
			// What was read until then is here, whatever ended it: a person, the
			// time it was allowed, or the connection.
			out.Partial = stopped(err)
			out.Result = &snmp.Result{Oid: r.OID, Type: "WalkResponse", Value: walked}
		default:
			out.Error = stopped(err)
		}
		done(w, out)
		return out
	})
}

func done(w *snmp.Watch, r *snmp.BulkResult) {
	if w != nil && w.Done != nil {
		w.Done(r)
	}
}

func only(kind string) func(string) DeviceOp {
	return func(string) DeviceOp { return DeviceOp{Kind: kind} }
}

func (d Devices) GetWatched(r snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult {
	return d.ask(r, only(Get), w)
}

func (d Devices) GetNextWatched(r snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult {
	return d.ask(r, only(GetNext), w)
}

func (d Devices) GetBulkWatched(r snmp.GetBulkRequest, w *snmp.Watch) []*snmp.BulkResult {
	return d.ask(r.SnmpRequest, func(string) DeviceOp {
		return DeviceOp{Kind: GetBulk, NonRepeaters: r.NonRepeaters, MaxRepetitions: r.MaxRepetitions}
	}, w)
}

func (d Devices) WalkWatched(r snmp.SnmpRequest, after map[string]string, w *snmp.Watch) []*snmp.BulkResult {
	return d.ask(r, func(target string) DeviceOp {
		return DeviceOp{Kind: Walk, After: after[target], MaxRepetitions: r.Repetitions}
	}, w)
}

func (d Devices) Get(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	return d.GetWatched(plain(targets, oid, port, timeoutSec, retries, community, version, v3), nil)
}

func (d Devices) GetNext(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	return d.GetNextWatched(plain(targets, oid, port, timeoutSec, retries, community, version, v3), nil)
}

func (d Devices) GetBulk(targets []string, oid, community, version string, port, timeoutSec, retries, nonRepeaters, maxRepetitions int, v3 snmp.V3Params) []*snmp.BulkResult {
	return d.GetBulkWatched(snmp.GetBulkRequest{SnmpRequest: plain(targets, oid, port, timeoutSec, retries, community, version, v3),
		NonRepeaters: nonRepeaters, MaxRepetitions: maxRepetitions}, nil)
}

func (d Devices) Walk(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	return d.WalkWatched(plain(targets, oid, port, timeoutSec, retries, community, version, v3), nil, nil)
}

func (d Devices) write(r snmp.SnmpRequest, vars []snmp.SetVar, w *snmp.Watch) []*snmp.BulkResult {
	return each(r.Targets, func(target string) *snmp.BulkResult {
		out := &snmp.BulkResult{Target: target}
		var got DeviceAnswer
		if err := d.Call(contextOf(w, target), nil, "DeviceSet", []any{question(r, target), writeOf(vars)}, &got); err != nil {
			out.Error = stopped(err)
		} else {
			out.Error, out.ResponseTimeMs, out.Result = got.Error, got.TookMs, got.Result.Result()
		}
		done(w, out)
		return out
	})
}

func (d Devices) SetWatched(r snmp.SetRequest, w *snmp.Watch) []*snmp.BulkResult {
	return d.write(r.SnmpRequest, []snmp.SetVar{{Oid: r.OID, Value: r.Value, Type: r.ValueType, Octets: r.Octets}}, w)
}

func (d Devices) SetMultiple(targets []string, vars []snmp.SetVar, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	return d.write(plain(targets, "", port, timeoutSec, retries, community, version, v3), vars, nil)
}
