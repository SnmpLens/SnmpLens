package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/remote"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// The server several people share (design/server.md): this same application with
// no window, which supervises, holds the identifiers and asks the devices, and
// answers the windows that log in. A window names a target; who it is asked as
// is worked out here, and no identifiers ever leave.

// personal are the fields of the settings document that are a person's and not
// the team's: they stay on their computer.
var personal = []string{"theme", "locale", "autoGetEnabled", "autoFillSetEnabled", "skipSetConfirm", "monitor", "traps", "updates"}

// teamDocs are the documents a team shares: the settings, less what is personal
// and with no credential, and the network maps.
var teamDocs = []string{"settings", "snmplens_native_maps"}

// needs is the least role each method asks for. A method that is not here is
// refused to everybody, whatever is added to the server later.
var needs = map[string]accounts.Role{
	"MonitorRunning": accounts.Reader, "MonitorLoadSessions": accounts.Reader, "MonitorLoadSessionData": accounts.Reader,
	"MonitorLoadHistoricalData": accounts.Reader, "MonitorGetStats": accounts.Reader, "MonitorLoadBuckets": accounts.Reader,
	"MonitorLoadSeries": accounts.Reader, "MonitorLoadStates": accounts.Reader, "OpenAlerts": accounts.Reader,
	"EventsQuery": accounts.Reader, "EventsPayload": accounts.Reader, "EventsCounts": accounts.Reader,
	"LoadHistory": accounts.Reader, "RecentHistory": accounts.Reader, "CountHistory": accounts.Reader,
	"NotifyListSinks": accounts.Reader, "NotifyListRoutes": accounts.Reader, "NotifyListDeliveries": accounts.Reader,
	"NotifyTemplateVariables": accounts.Reader, "NotifyDefaultBody": accounts.Reader, "NotifyProgramRules": accounts.Reader,
	"NotifyValidateTemplate": accounts.Reader, "TrapListenerRunning": accounts.Reader, "TrapListenerEngineID": accounts.Reader,
	"TeamDocuments": accounts.Reader,
	"DeviceMany":    accounts.Reader, "DeviceRows": accounts.Reader, "DevicePage": accounts.Reader, "DeviceNext": accounts.Reader,
	"DeviceRecord": accounts.Reader, "DeviceAsk": accounts.Reader,

	"EventsAck": accounts.Operator, "EventsAckAll": accounts.Operator, "SaveHistoryEntry": accounts.Operator,
	"DeleteHistoryEntry": accounts.Operator, "Journal": accounts.Operator,
	"MonitorCreateSession": accounts.Operator, "MonitorCreate": accounts.Operator, "MonitorCreatePresetSession": accounts.Operator,
	"MonitorStart": accounts.Operator, "MonitorStop": accounts.Operator, "MonitorSetBoard": accounts.Operator,
	"MonitorAcceptSlow": accounts.Operator, "MonitorUpdateConnection": accounts.Operator, "TeamChange": accounts.Operator,

	"MonitorDeleteSession": accounts.Admin, "MonitorCleanup": accounts.Admin, "EventsDelete": accounts.Admin, "EventsClear": accounts.Admin,
	"DeleteHistoryEntries": accounts.Admin, "ClearHistory": accounts.Admin,
	"NotifySaveSink": accounts.Admin, "NotifyClearSinkSecret": accounts.Admin, "NotifyDeleteSink": accounts.Admin,
	"NotifyTestSink": accounts.Admin, "NotifyPreviewTemplate": accounts.Admin, "NotifySaveRoute": accounts.Admin,
	"NotifyDeleteRoute": accounts.Admin, "NotifyRetryDelivery": accounts.Admin, "NotifyTryRules": accounts.Admin, "NotifySendTrial": accounts.Admin,
	changesWhoIsAsked:   accounts.Admin,
	"StartTrapListener": accounts.Admin, "UpdateTrapUsers": accounts.Admin, "StopTrapListener": accounts.Admin,
}

// changesWhoIsAsked is no method: it is the right to say which addresses are
// asked and with which identifiers. Somebody who may add an address may add
// their own computer's, and is then sent the community the server uses.
const changesWhoIsAsked = "changes who is asked"

// arranged are the fields of the settings that name and arrange the targets and
// do nothing else; every other one is an administrator's.
var arranged = []string{"targetGroups", "targetGroupAssignments", "targetLocations"}

// ErrNotListed is a device asked that is not one of the team's targets.
var ErrNotListed = errors.New("this address is not one of the server's targets")

// listed says target is one of them. Any other address would be asked with the
// default identifiers, which is to give them to whoever answers there.
func listed(d settingsDoc, target string) bool {
	var list string
	field(d, &list, "targets")
	return slices.ContainsFunc(parseTargets(list), func(t Target) bool { return t.Address == target })
}

// ErrNotYours is a call a role does not go as far as.
var ErrNotYours = errors.New("your account may not do this")

// Team is what a server answers beside the supervision's own methods: the
// documents a team shares, and the devices.
type Team struct {
	a   *App
	say func(name string, data ...any)

	mu      sync.Mutex
	version int
}

// TeamDocuments are the documents shared, and which writing of them they are.
type TeamDocuments struct {
	Version int               `json:"version"`
	Docs    map[string]string `json:"docs"`
}

func (t *Team) TeamDocuments() (TeamDocuments, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	docs, err := t.a.localDocuments()
	if err != nil {
		return TeamDocuments{}, err
	}
	out := TeamDocuments{Version: t.version, Docs: map[string]string{}}
	for _, key := range teamDocs {
		raw, ok := docs[key]
		if !ok {
			continue
		}
		if key == "settings" {
			if raw, err = shareable(raw); err != nil {
				return out, err
			}
		}
		out.Docs[key] = raw
	}
	return out, nil
}

// shareable is the settings with no credential and nothing personal.
func shareable(raw string) (string, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return "", err
	}
	for _, s := range credentialSlots(m) {
		s.set("")
	}
	for _, k := range personal {
		delete(m, k)
	}
	b, err := json.Marshal(m)
	return string(b), err
}

// TeamChange makes a change to one of them, and says which writing it now is.
// No credential is changed so, nor anything personal.
func (t *Team) TeamChange(ctx context.Context, key string, c docChange) (int, error) {
	if !slices.Contains(teamDocs, key) {
		return 0, fmt.Errorf("%q is not a document a team shares", key)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	docs, err := t.a.localDocuments()
	if err != nil {
		return t.version, err
	}
	if key == "settings" {
		for _, k := range personal {
			delete(c.Patch, k)
		}
		reaches := slices.ContainsFunc(c.Targets, func(x lineChange) bool { return x.Line == "" || !listed(t.a.loadSettings(), x.Address) })
		for k := range c.Patch {
			reaches = reaches || !slices.Contains(arranged, k)
		}
		if reaches {
			if err := remote.GuestOf(ctx).Allow(changesWhoIsAsked); err != nil {
				return t.version, ErrNotYours
			}
		}
		for _, s := range credentialSlots(c.Patch) {
			if s.get() != nil {
				return t.version, errors.New("identifiers are not changed through this")
			}
		}
	}
	value, err := c.on(docs[key])
	if err != nil {
		return t.version, err
	}
	if err := t.a.StateSave(key, value); err != nil {
		return t.version, err
	}
	t.version++
	t.say("team:documents", t.version)
	return t.version, nil
}

// DeviceQuestion is what a window may say of how a device is asked: which one,
// how long, how many times, and in which VLAN's context. Not as whom.
type DeviceQuestion struct {
	Target  string `json:"target"`
	OID     string `json:"oid,omitempty"`
	Timeout int    `json:"timeout,omitempty"`
	Retries int    `json:"retries"`
	VLAN    int    `json:"vlan,omitempty"`
}

func (t *Team) request(q DeviceQuestion) (snmp.SnmpRequest, error) {
	d := t.a.loadSettings()
	if !listed(d, q.Target) {
		return snmp.SnmpRequest{}, fmt.Errorf("%s: %w", q.Target, ErrNotListed)
	}
	r, err := t.a.snmpRequest(targetIdentity(d, q.Target), []string{q.Target})
	if err != nil {
		return r, err
	}
	r.OID, r.Retries = q.OID, q.Retries
	if q.Timeout > 0 {
		r.Timeout = q.Timeout
	}
	if q.VLAN > 0 {
		r = inVLAN(r, q.VLAN)
	}
	return r, nil
}

// DeviceValues are the objects asked of one device.
type DeviceValues struct {
	Results map[string]*snmp.Wire `json:"results"`
	Errors  map[string]string     `json:"errors,omitempty"`
	TookMs  int64                 `json:"tookMs"`
}

func (t *Team) DeviceMany(ctx context.Context, q DeviceQuestion, oids []string) (DeviceValues, error) {
	r, err := t.request(q)
	if err != nil {
		return DeviceValues{}, err
	}
	out := DeviceValues{Results: map[string]*snmp.Wire{}}
	for _, m := range t.a.snmpClient.GetMany(ctx, r.Targets, oids, r.Community, r.Version, r.Port, r.Timeout, r.Retries, r.V3) {
		out.Errors, out.TookMs = m.Errors, m.ResponseTimeMs
		for oid, v := range m.Results {
			out.Results[oid] = snmp.ToWire(v)
		}
	}
	return out, nil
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

func why(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (t *Team) DeviceRows(ctx context.Context, q DeviceQuestion, columns []string, after string, limit int) (DevicePart, error) {
	r, err := t.request(q)
	if err != nil {
		return DevicePart{}, err
	}
	rows, more, err := t.a.snmpClient.TableRows(ctx, r, columns, after, limit)
	out := DevicePart{More: more, Why: why(err)}
	for _, row := range rows {
		cells := make(map[string]*snmp.Wire, len(row.Cells))
		for k, v := range row.Cells {
			cells[k] = snmp.ToWire(v)
		}
		out.Rows = append(out.Rows, DeviceRow{row.Instance, cells})
	}
	return out, nil
}

func (t *Team) DevicePage(ctx context.Context, q DeviceQuestion, after string, limit int) (DevicePart, error) {
	r, err := t.request(q)
	if err != nil {
		return DevicePart{}, err
	}
	list, more, err := t.a.snmpClient.WalkPage(ctx, r, after, limit)
	return DevicePart{List: wires(list), More: more, Why: why(err)}, nil
}

func (t *Team) DeviceNext(ctx context.Context, q DeviceQuestion, oids []string) ([]*snmp.Wire, error) {
	r, err := t.request(q)
	if err != nil {
		return nil, err
	}
	list, err := t.a.snmpClient.NextOf(ctx, r, oids)
	return wires(list), err
}

func wires(list []*snmp.Result) []*snmp.Wire {
	out := make([]*snmp.Wire, len(list))
	for i, r := range list {
		out[i] = snmp.ToWire(r)
	}
	return out
}

// perPart is how many varbinds of a walk go together.
const perPart = 200

// DeviceRecord walks roots, no more than most varbinds under each when most is
// not 0, and gives them as they come.
func (t *Team) DeviceRecord(ctx context.Context, q DeviceQuestion, roots []string, part func([]snmp.WirePDU)) error {
	r, err := t.request(q)
	if err != nil {
		return err
	}
	var held []snmp.WirePDU
	err = t.a.snmpClient.Record(ctx, r, roots, func(p gosnmp.SnmpPDU) error {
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

// DeviceOp is an operation of the Operations tab asked of one device.
type DeviceOp struct {
	Kind           string `json:"kind"`
	After          string `json:"after,omitempty"`
	NonRepeaters   int    `json:"nonRepeaters,omitempty"`
	MaxRepetitions int    `json:"maxRepetitions,omitempty"`
}

// DeviceNews is where it is: how many requests left and were answered since the
// last, and what a walk read.
type DeviceNews struct {
	Sent, Answered int
	Read           []*snmp.Wire
}

// DeviceAnswer is what it gave.
type DeviceAnswer struct {
	Result  *snmp.Wire `json:"result,omitempty"`
	Error   string     `json:"error,omitempty"`
	TookMs  int64      `json:"tookMs"`
	Partial string     `json:"partial,omitempty"`
}

// newsEvery is how often a window is told where an operation is: a walk of
// forty thousand objects is as many calls of Read.
const newsEvery = 100 * time.Millisecond

// DeviceAsk runs a GET, a GETNEXT, a GETBULK or a walk. A SET is no part of it.
func (t *Team) DeviceAsk(ctx context.Context, q DeviceQuestion, op DeviceOp, news func(DeviceNews)) (DeviceAnswer, error) {
	r, err := t.request(q)
	if err != nil {
		return DeviceAnswer{}, err
	}
	var (
		mu   sync.Mutex
		n    DeviceNews
		last time.Time
	)
	tell := func(change func()) {
		mu.Lock()
		defer mu.Unlock()
		change()
		if now := time.Now(); now.Sub(last) >= newsEvery {
			news(n)
			n, last = DeviceNews{}, now
		}
	}
	w := &snmp.Watch{
		Context:  func(string) context.Context { return ctx },
		Sent:     func(string) { tell(func() { n.Sent++ }) },
		Answered: func(string) { tell(func() { n.Answered++ }) },
	}
	var got []*snmp.BulkResult
	switch op.Kind {
	case OpGet:
		got = t.a.snmpClient.GetWatched(r, w)
	case OpGetNext:
		got = t.a.snmpClient.GetNextWatched(r, w)
	case OpGetBulk:
		got = t.a.snmpClient.GetBulkWatched(snmp.GetBulkRequest{SnmpRequest: r, NonRepeaters: op.NonRepeaters, MaxRepetitions: op.MaxRepetitions}, w)
	case OpWalk:
		// What is read goes with the news, once: the answer says only how it
		// ended.
		w.Read = func(_ string, x *snmp.Result) { tell(func() { n.Read = append(n.Read, snmp.ToWire(x)) }) }
		got = t.a.snmpClient.WalkWatched(r, map[string]string{q.Target: op.After}, w)
	default:
		return DeviceAnswer{}, fmt.Errorf("no operation %q", op.Kind)
	}
	mu.Lock()
	news(n)
	mu.Unlock()
	if len(got) != 1 {
		return DeviceAnswer{}, errors.New("the device was not asked")
	}
	a := DeviceAnswer{Error: got[0].Error, TookMs: got[0].ResponseTimeMs, Partial: got[0].Partial, Result: snmp.ToWire(got[0].Result)}
	if op.Kind == OpWalk && a.Result != nil {
		a.Result.List = nil
	}
	return a, nil
}

// teamHost is the supervision as a window may drive it: what it makes is polled
// with the identifiers kept here.
type teamHost struct {
	remote.Host
	a *App
}

func (h teamHost) identify(targets []string, version *string, conn *engine.MonitorConnection) error {
	if len(targets) == 0 {
		return ErrNoTargets
	}
	d := h.a.loadSettings()
	for _, t := range targets {
		if !listed(d, t) {
			return fmt.Errorf("%s: %w", t, ErrNotListed)
		}
	}
	of := identitiesOf(d)
	id := of(targets[0])
	for _, t := range targets[1:] {
		if x := of(t); x.Ref != id.Ref {
			return errors.New("a session is asked with one set of identifiers")
		}
	}
	id, err := h.a.open(id)
	if err != nil {
		return err
	}
	*version, *conn = id.connection()
	return nil
}

func (h teamHost) MonitorCreate(d engine.SessionDraft) (string, error) {
	if err := h.identify(d.Targets, &d.SnmpVersion, &d.Conn); err != nil {
		return "", err
	}
	return h.Host.MonitorCreate(d)
}

func (h teamHost) MonitorCreatePresetSession(d engine.SessionDraft) (storage.Session, error) {
	if err := h.identify(d.Targets, &d.SnmpVersion, &d.Conn); err != nil {
		return storage.Session{}, err
	}
	return h.Host.MonitorCreatePresetSession(d)
}

// ServeTeam answers the windows that log in on l, until it is closed.
func (l *Lifecycle) ServeTeam(listener net.Listener, book *accounts.Book, version string) error {
	srv := remote.NewServer(teamHost{l.a.host, l.a}, version)
	srv.Also(&Team{a: l.a, say: srv.Emit})
	l.a.desk = teamDesk{l.a.desk, srv}
	return srv.ServeTeam(listener, func(who remote.Login) (remote.Guest, error) {
		role, err := book.Enter(who.User, who.Password)
		if err != nil {
			log.Printf("server: %q was refused", strings.ToValidUTF8(who.User, "?"))
			return remote.Guest{}, err
		}
		log.Printf("server: %s came in, %s", who.User, role)
		return remote.Guest{Name: who.User, Allow: func(method string) error {
			if least, ok := needs[method]; !ok || !role.Covers(least) {
				return fmt.Errorf("%s: %w", method, ErrNotYours)
			}
			return nil
		}}, nil
	})
}

// teamDesk is the server's window: what the supervision says goes to those that
// are connected.
type teamDesk struct {
	Desktop
	srv *remote.Server
}

func (d teamDesk) Emit(name string, data ...interface{}) { d.srv.Emit(name, data...) }

// NoDesktop is the window of an application that has none.
type NoDesktop struct{}

func (NoDesktop) Emit(string, ...interface{})              {}
func (NoDesktop) OpenFile(FileDialog) (string, error)      { return "", nil }
func (NoDesktop) OpenFiles(FileDialog) ([]string, error)   { return nil, nil }
func (NoDesktop) OpenDirectory(FileDialog) (string, error) { return "", nil }
func (NoDesktop) SaveFile(FileDialog) (string, error)      { return "", nil }
func (NoDesktop) OpenURL(string)                           {}
func (NoDesktop) Show()                                    {}
func (NoDesktop) Hide()                                    {}
func (NoDesktop) Quit()                                    {}
func (NoDesktop) PreferDark(bool)                          {}
