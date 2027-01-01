package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/snmp"
)

// The devices, asked for somebody at a window (internal/team, Devices): only those
// that are targets of the server and that this person sees, each with the identifiers
// the server has for it.

// Where a device says whom it answers to is all under snmpModules: its communities
// (SNMP-COMMUNITY-MIB), its users, the groups they are in and what it sends its
// notifications as, a Cisco naming the last two after its communities. What the server
// keeps from whoever may not choose the identifiers, a device that is asked may not
// tell them either. The rest of it is open: the notifications, the engine and what the
// agent counts.
var (
	snmpModules = []uint32{1, 3, 6, 1, 6, 3}
	openModules = [][]uint32{{1}, {10}, {11}, {15, 1, 1}}
)

// saysWhom says that an object is where a device says whom it answers to, or is written
// in no way anybody writes one: what a device is asked is looked at as numbers, since
// "..1.3" and "1.03" reach it as 1.3.
func saysWhom(oid string) bool {
	rest := strings.TrimPrefix(oid, ".")
	arcs := make([]uint32, 0, 32)
	for part := range strings.SplitSeq(rest, ".") {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || part[0] == '+' || part[0] == '0' && len(part) > 1 {
			return true
		}
		if arcs = append(arcs, uint32(n)); len(arcs) == len(snmpModules) && !slices.Equal(arcs, snmpModules) {
			return false
		}
	}
	if len(arcs) <= len(snmpModules) {
		return false // above it, and no object
	}
	return !slices.ContainsFunc(openModules, func(m []uint32) bool {
		return len(arcs) >= len(snmpModules)+len(m) && slices.Equal(arcs[len(snmpModules):len(snmpModules)+len(m)], m)
	})
}

// tells says whether what is at oid is given to this person. It is asked of what a
// device gave, and not only of what it was asked: what is under an object, or after it,
// is another one.
func (x *Answerer) tells() func(oid string) bool {
	if x.who().Role == accounts.Admin {
		return func(string) bool { return true }
	}
	return func(oid string) bool { return !saysWhom(oid) }
}

// told are those of a list this person is given.
func told(list []*snmp.Result, tells func(string) bool) []*snmp.Wire {
	out := []*snmp.Wire{}
	for _, r := range list {
		if tells(r.Oid) {
			out = append(out, snmp.ToWire(r))
		}
	}
	return out
}

// What is asked of a device at once at most: more than any page of a window asks for.
const (
	maxAskedRows    = 10_000
	maxAskedColumns = 200
	maxAskedObjects = 10_000
)

var errAskedMuch = errors.New("that is too much to ask of a device at once")

// request is how a device is asked, for a question that names it.
func (x *Answerer) request(q team.DeviceQuestion) (snmp.SnmpRequest, error) {
	d, err := x.listed(q.Target)
	if errors.Is(err, team.NotListed) && x.mayFollow() && x.t.followed(q.Target) {
		d, err = x.t.a.readSettings()
	}
	if err != nil {
		return snmp.SnmpRequest{}, err
	}
	r, err := x.t.a.snmpRequest(targetIdentity(d, q.Target), []string{q.Target})
	if err != nil {
		return r, err
	}
	r.OID, r.Retries = q.OID, min(max(q.Retries, RetriesLimit.Min), RetriesLimit.Max)
	if q.Timeout > 0 {
		r.Timeout = min(q.Timeout, TimeoutLimit.Max)
	}
	if q.VLAN > 0 {
		r = inVLAN(r, q.VLAN)
	}
	return r, nil
}

func (x *Answerer) DeviceMany(ctx context.Context, q team.DeviceQuestion, oids []string) (team.DeviceValues, error) {
	r, err := x.request(q)
	if err != nil {
		return team.DeviceValues{}, err
	}
	if len(oids) > maxAskedObjects {
		return team.DeviceValues{}, errAskedMuch
	}
	out := team.DeviceValues{Results: map[string]*snmp.Wire{}, Errors: map[string]string{}}
	tells := x.tells()
	asked := slices.DeleteFunc(slices.Clone(oids), func(oid string) bool {
		if tells(oid) {
			return false
		}
		out.Errors[oid] = team.NotYours.Error()
		return true
	})
	if len(asked) == 0 {
		return out, nil
	}
	for _, m := range x.t.a.snmpClient.GetMany(ctx, r.Targets, asked, r.Community, r.Version, r.Port, r.Timeout, r.Retries, r.V3) {
		out.TookMs = m.ResponseTimeMs
		maps.Copy(out.Errors, m.Errors)
		for oid, v := range m.Results {
			if v != nil && !tells(v.Oid) {
				out.Errors[oid] = team.NotYours.Error()
				continue
			}
			out.Results[oid] = snmp.ToWire(v)
		}
	}
	return out, nil
}

func why(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (x *Answerer) DeviceRows(ctx context.Context, q team.DeviceQuestion, columns []string, after string, limit int) (team.DevicePart, error) {
	r, err := x.request(q)
	if err != nil {
		return team.DevicePart{}, err
	}
	if len(columns) > maxAskedColumns {
		return team.DevicePart{}, errAskedMuch
	}
	tells := x.tells()
	for _, c := range columns {
		if !tells(c) {
			return team.DevicePart{}, team.NotYours
		}
	}
	rows, more, err := x.t.a.snmpClient.TableRows(ctx, r, columns, after, min(max(limit, 1), maxAskedRows))
	out := team.DevicePart{More: more, Why: why(err)}
	for _, row := range rows {
		cells := make(map[string]*snmp.Wire, len(row.Cells))
		for k, v := range row.Cells {
			if v == nil || tells(v.Oid) {
				cells[k] = snmp.ToWire(v)
			}
		}
		out.Rows = append(out.Rows, team.DeviceRow{Instance: row.Instance, Cells: cells})
	}
	return out, nil
}

func (x *Answerer) DevicePage(ctx context.Context, q team.DeviceQuestion, after string, limit int) (team.DevicePart, error) {
	r, err := x.request(q)
	if err != nil {
		return team.DevicePart{}, err
	}
	list, more, err := x.t.a.snmpClient.WalkPage(ctx, r, after, min(max(limit, 1), maxAskedRows))
	return team.DevicePart{List: told(list, x.tells()), More: more, Why: why(err)}, nil
}

// DeviceNext gives what comes after each object, in its place: null when nothing does,
// or when it is not this person's to read.
func (x *Answerer) DeviceNext(ctx context.Context, q team.DeviceQuestion, oids []string) ([]*snmp.Wire, error) {
	r, err := x.request(q)
	if err != nil {
		return nil, err
	}
	if len(oids) > maxAskedObjects {
		return nil, errAskedMuch
	}
	list, err := x.t.a.snmpClient.NextOf(ctx, r, oids)
	tells := x.tells()
	for i, v := range list {
		if v != nil && !tells(v.Oid) {
			list[i] = nil
		}
	}
	return team.Wires(list), err
}

// perPart is how many varbinds of a walk go together, and newsEvery how often a
// window is told where an operation is: a walk of forty thousand objects is as many
// calls.
const (
	perPart   = 200
	newsEvery = 100 * time.Millisecond
)

// DeviceRecord walks roots and gives what it reads as it comes.
func (x *Answerer) DeviceRecord(ctx context.Context, q team.DeviceQuestion, roots []string, part func([]snmp.WirePDU)) error {
	r, err := x.request(q)
	if err != nil {
		return err
	}
	tells := x.tells()
	var held []snmp.WirePDU
	err = x.t.a.snmpClient.Record(ctx, r, roots, func(p gosnmp.SnmpPDU) error {
		if !tells(p.Name) {
			return nil
		}
		if held = append(held, snmp.ToWirePDU(p)); len(held) == perPart {
			part(held)
			held = nil
		}
		return nil
	})
	if len(held) > 0 {
		part(held)
	}
	return err
}

// news holds what a long question says, until it is time to say it.
type news[T any] struct {
	tell func(T)
	mu   sync.Mutex
	n    T
	last time.Time
}

func (d *news[T]) add(change func(*T)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change(&d.n)
	if now := time.Now(); now.Sub(d.last) >= newsEvery {
		d.tell(d.n)
		var none T
		d.n, d.last = none, now
	}
}

func (d *news[T]) end() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tell(d.n)
}

// DeviceAsk runs a GET, a GETNEXT, a GETBULK or a walk, and says where it is.
func (x *Answerer) DeviceAsk(ctx context.Context, q team.DeviceQuestion, op team.DeviceOp, tell func(team.DeviceNews)) (team.DeviceAnswer, error) {
	r, err := x.request(q)
	if err != nil {
		return team.DeviceAnswer{}, err
	}
	tells := x.tells()
	said := &news[team.DeviceNews]{tell: tell}
	w := &snmp.Watch{
		Context:  func(string) context.Context { return ctx },
		Sent:     func(string) { said.add(func(n *team.DeviceNews) { n.Sent++ }) },
		Answered: func(string) { said.add(func(n *team.DeviceNews) { n.Answered++ }) },
	}
	var got []*snmp.BulkResult
	c := x.t.a.snmpClient
	switch op.Kind {
	case team.Get:
		got = c.GetWatched(r, w)
	case team.GetNext:
		got = c.GetNextWatched(r, w)
	case team.GetBulk:
		got = c.GetBulkWatched(snmp.GetBulkRequest{SnmpRequest: r, NonRepeaters: op.NonRepeaters, MaxRepetitions: op.MaxRepetitions}, w)
	case team.Walk:
		if op.MaxRepetitions > 0 {
			r.Repetitions = min(op.MaxRepetitions, RepetitionsLimit.Max)
		}
		// What is read goes with the news, once: the answer says only how it ended.
		w.Read = func(_ string, v *snmp.Result) {
			if tells(v.Oid) {
				said.add(func(n *team.DeviceNews) { n.Read = append(n.Read, snmp.ToWire(v)) })
			}
		}
		got = c.WalkWatched(r, map[string]string{q.Target: op.After}, w)
	default:
		return team.DeviceAnswer{}, fmt.Errorf("no operation %q", op.Kind)
	}
	said.end()
	if len(got) != 1 {
		return team.DeviceAnswer{}, errors.New("the device was not asked")
	}
	a := team.DeviceAnswer{Error: got[0].Error, TookMs: got[0].ResponseTimeMs, Partial: got[0].Partial}
	if v := got[0].Result; v != nil {
		if list, ok := v.Value.([]*snmp.Result); ok && op.Kind != team.Walk {
			only := *v
			only.Value = slicesOf(list, tells)
			v = &only
		} else if !ok && !tells(v.Oid) {
			return team.DeviceAnswer{}, team.NotYours
		}
		if a.Result = snmp.ToWire(v); op.Kind == team.Walk {
			a.Result.List = nil
		}
	}
	return a, nil
}

func slicesOf(list []*snmp.Result, tells func(string) bool) []*snmp.Result {
	out := []*snmp.Result{}
	for _, r := range list {
		if tells(r.Oid) {
			out = append(out, r)
		}
	}
	return out
}

// DeviceSet writes to a device, all of the varbinds or none.
func (x *Answerer) DeviceSet(ctx context.Context, q team.DeviceQuestion, write team.DeviceWrite) (team.DeviceAnswer, error) {
	r, err := x.request(q)
	if err != nil {
		return team.DeviceAnswer{}, err
	}
	var got []*snmp.BulkResult
	c := x.t.a.snmpClient
	if vars := write.Asked(); len(vars) == 1 {
		v := vars[0]
		r.OID = v.Oid
		got = c.SetWatched(snmp.SetRequest{SnmpRequest: r, Value: v.Value, ValueType: v.Type, Octets: v.Octets},
			&snmp.Watch{Context: func(string) context.Context { return ctx }})
	} else {
		got = c.SetMultiple(r.Targets, vars, r.Community, r.Version, r.Port, r.Timeout, r.Retries, r.V3)
	}
	if len(got) != 1 {
		return team.DeviceAnswer{}, errors.New("the device was not asked")
	}
	return answerOf(got[0]), nil
}

func answerOf(r *snmp.BulkResult) team.DeviceAnswer {
	return team.DeviceAnswer{Error: r.Error, TookMs: r.ResponseTimeMs, Partial: r.Partial, Result: snmp.ToWire(r.Result)}
}
