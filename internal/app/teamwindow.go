package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/remote"
	"SnmpLens/pkg/snmp"
)

// A window that is one of several of a server (design/server.md). Three things
// go there and nothing else: the supervision, as a system service's does; the
// documents a team shares, a copy of which is kept here so that nothing waits
// for the network to be drawn; and what is asked of the devices.

// ServerAddress is where the server is and who is there.
type ServerAddress struct {
	Address, User, Password string
	// Fingerprint is the SHA-256 of the server's certificate, in hex: a server
	// makes its own, and no authority knows it.
	Fingerprint string
	// Delay is added to each way: the prototype's distance.
	Delay time.Duration
	// OnCall is told of each call: the prototype's measure.
	OnCall func(method string) func()
}

type teamLink struct {
	a      *App
	client *remote.Client
	Far    *remote.FarConn

	mu      sync.Mutex
	version int
	docs    map[string]string
	// sending are the changes made here that the server has not answered yet:
	// what is shown has them already, so that nothing waits to be drawn.
	sending []sentChange
	send    chan struct{}
	// refused is told what the server would not have.
	refused func(error)
}

type sentChange struct {
	key string
	docChange
}

// ErrOtherCertificate is a server that is not the one that was trusted.
type ErrOtherCertificate struct{ Seen string }

func (e ErrOtherCertificate) Error() string {
	return "the server's certificate is not the one expected; its fingerprint is " + e.Seen
}

// Connect joins the server the options name, before Start. Nothing is done
// without one.
func (l *Lifecycle) Connect(ctx context.Context, version string) error {
	s := l.a.server
	if s == nil {
		return nil
	}
	raw, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", s.Address)
	if err != nil {
		return err
	}
	far := remote.Far(raw, s.Delay)
	conn := tls.Client(far, &tls.Config{
		MinVersion: tls.VersionTLS13,
		// Checked below, against the one certificate this server has.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			seen := hex.EncodeToString(sum[:])
			if subtle.ConstantTimeCompare([]byte(seen), []byte(strings.ToLower(strings.ReplaceAll(s.Fingerprint, ":", "")))) != 1 {
				return ErrOtherCertificate{seen}
			}
			return nil
		},
	})
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return err
	}
	if err := remote.SayLogin(conn, remote.Login{User: s.User, Password: s.Password}); err != nil {
		raw.Close()
		return err
	}
	t := &teamLink{a: l.a, Far: far, send: make(chan struct{}, 1), refused: func(err error) { l.a.emit("team:refused", err.Error()) }}
	t.client, err = remote.NewClient(conn, version, func(name string, data []json.RawMessage) {
		if name == "team:documents" {
			if err := t.read(); err != nil {
				log.Printf("server: %v", err)
			}
		}
		l.a.forwardServiceEvent(name, data)
	})
	if err != nil {
		return err
	}
	t.client.OnCall = s.OnCall
	if err := t.read(); err != nil {
		return err
	}
	l.a.team, l.a.shared = t, t
	go t.sendChanges()
	return nil
}

// Traffic is what came from the server and went to it, in octets.
func (l *Lifecycle) Traffic() (in, out int64) {
	if l.a.team == nil {
		return 0, 0
	}
	return l.a.team.Far.Counts()
}

func (t *teamLink) read() error {
	var got TeamDocuments
	if err := t.client.Call(context.Background(), nil, "TeamDocuments", nil, &got); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if got.Version >= t.version {
		t.version, t.docs = got.Version, got.Docs
	}
	return nil
}

func (t *teamLink) get(key string) (string, bool, error) {
	mine, ok, err := localDocuments{t.a}.get(key)
	if err != nil || !slices.Contains(teamDocs, key) {
		return mine, ok, err
	}
	docs, err := t.over(map[string]string{key: mine})
	text, ok := docs[key]
	return text, ok, err
}

func (t *teamLink) save(key, _, is string) error {
	mine, err := t.share(key, is)
	if err != nil || mine == "" {
		return err
	}
	return localDocuments{t.a}.save(key, "", mine)
}

func (t *teamLink) remove(key string) error { return localDocuments{t.a}.remove(key) }

func (t *teamLink) settle(key string) error { return localDocuments{t.a}.settle(key) }

// over is docs with the team's in the place of this computer's, what is
// personal in the settings staying this computer's.
func (t *teamLink) over(docs map[string]string) (map[string]string, error) {
	shared, err := t.shown()
	if err != nil {
		return nil, err
	}
	for _, key := range teamDocs {
		mine := docs[key]
		delete(docs, key)
		theirs, ok := shared[key]
		if key != "settings" {
			if ok {
				docs[key] = theirs
			}
			continue
		}
		var a, b map[string]json.RawMessage
		_ = json.Unmarshal([]byte(mine), &a)
		if ok {
			if err := json.Unmarshal([]byte(theirs), &b); err != nil {
				return nil, err
			}
		}
		if b == nil {
			b = map[string]json.RawMessage{}
		}
		for _, k := range personal {
			delete(b, k)
			if v, ok := a[k]; ok {
				b[k] = v
			}
		}
		raw, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		docs[key] = string(raw)
	}
	return docs, nil
}

// shown are the server's documents with the changes on their way to it.
func (t *teamLink) shown() (map[string]string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	docs := maps.Clone(t.docs)
	if docs == nil {
		docs = map[string]string{}
	}
	for _, c := range t.sending {
		is, err := c.on(docs[c.key])
		if err != nil {
			return nil, err
		}
		docs[c.key] = is
	}
	return docs, nil
}

// share has what changed in key sent to the server when it is the team's, and
// gives what is to be written here: the settings whole, for what is personal in
// them.
func (t *teamLink) share(key, value string) (mine string, err error) {
	if !slices.Contains(teamDocs, key) {
		return value, nil
	}
	is := value
	if key == "settings" {
		if is, err = shareable(value); err != nil {
			return "", err
		}
		mine = value
	}
	docs, err := t.shown()
	if err != nil {
		return "", err
	}
	c := changeOf(docs[key], is)
	if c.nothing() {
		return mine, nil // or something personal alone
	}
	t.mu.Lock()
	t.sending = append(t.sending, sentChange{key, c})
	t.mu.Unlock()
	select {
	case t.send <- struct{}{}:
	default:
	}
	return mine, nil
}

// sendChanges sends them one after another, each kept until what the server says
// has it, or taken back when it is refused.
func (t *teamLink) sendChanges() {
	for {
		select {
		case <-t.send:
		case <-t.client.Done():
			return
		}
		for {
			t.mu.Lock()
			if len(t.sending) == 0 {
				t.mu.Unlock()
				break
			}
			c := t.sending[0]
			t.mu.Unlock()
			var now int
			err := t.client.Call(context.Background(), nil, "TeamChange", []any{c.key, c.docChange}, &now)
			if err == nil {
				err = t.read()
			}
			t.mu.Lock()
			t.sending = t.sending[1:]
			t.mu.Unlock()
			if err != nil {
				t.refused(err)
			}
		}
	}
}

// far asks the devices from the server. What it cannot do there it does
// nowhere: asked from here, a device would be asked by another computer, as
// nobody.
type far struct{ c *remote.Client }

var _ devices = far{}

var errNotFar = errors.New("this is not asked through a server yet")

// question is how one device is asked: the identifiers of a request are blank
// here, but for the VLAN a Cisco's community or context names (inVLAN).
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

func (f far) GetManyWatched(r snmp.SnmpRequest, oids []string, w *snmp.Watch) []*snmp.MultiResult {
	return each(r.Targets, func(target string) *snmp.MultiResult {
		ctx := context.Background()
		if w != nil && w.Context != nil {
			ctx = w.Context(target)
		}
		m := &snmp.MultiResult{Target: target, Results: map[string]*snmp.Result{}, Errors: map[string]string{}}
		var got DeviceValues
		if err := f.c.Call(ctx, nil, "DeviceMany", []any{question(r, target), oids}, &got); err != nil {
			for _, oid := range oids {
				m.Errors[oid] = err.Error()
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

func (f far) GetMany(ctx context.Context, targets []string, oids []string, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.MultiResult {
	r := snmp.SnmpRequest{Targets: targets, Community: community, Version: version, Port: port, Timeout: timeoutSec, Retries: retries, V3: v3}
	return f.GetManyWatched(r, oids, &snmp.Watch{Context: func(string) context.Context { return ctx }})
}

func one(r snmp.SnmpRequest) (string, error) {
	if len(r.Targets) != 1 {
		return "", errors.New("one device is asked at a time")
	}
	return r.Targets[0], nil
}

func (p DevicePart) err() error {
	if p.Why == "" {
		return nil
	}
	return errors.New(p.Why)
}

func (f far) TableRows(ctx context.Context, r snmp.SnmpRequest, columns []string, after string, limit int) ([]snmp.TableRow, bool, error) {
	target, err := one(r)
	if err != nil {
		return nil, false, err
	}
	var got DevicePart
	if err := f.c.Call(ctx, nil, "DeviceRows", []any{question(r, target), columns, after, limit}, &got); err != nil {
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

func results(list []*snmp.Wire) []*snmp.Result {
	out := make([]*snmp.Result, len(list))
	for i, w := range list {
		out[i] = w.Result()
	}
	return out
}

func (f far) WalkPage(ctx context.Context, r snmp.SnmpRequest, after string, limit int) ([]*snmp.Result, bool, error) {
	target, err := one(r)
	if err != nil {
		return nil, false, err
	}
	var got DevicePart
	if err := f.c.Call(ctx, nil, "DevicePage", []any{question(r, target), after, limit}, &got); err != nil {
		return nil, false, err
	}
	return results(got.List), got.More, got.err()
}

func (f far) NextOf(ctx context.Context, r snmp.SnmpRequest, oids []string) ([]*snmp.Result, error) {
	target, err := one(r)
	if err != nil {
		return nil, err
	}
	var got []*snmp.Wire
	err = f.c.Call(ctx, nil, "DeviceNext", []any{question(r, target), oids}, &got)
	return results(got), err
}

func (f far) Record(ctx context.Context, r snmp.SnmpRequest, roots []string, keep func(gosnmp.SnmpPDU) error) error {
	target, err := one(r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// Enough of a root is not said to the server, which goes on with it: its
	// next varbinds are left out here.
	skipped := ""
	var broken error
	err = f.c.Call(ctx, func(raw json.RawMessage) {
		var part []snmp.WirePDU
		if broken != nil {
			return
		}
		if broken = json.Unmarshal(raw, &part); broken != nil {
			cancel(broken)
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
				cancel(err)
				return
			}
		}
	}, "DeviceRecord", []any{question(r, target), roots})
	if broken != nil {
		return broken
	}
	return err
}

func (f far) ask(r snmp.SnmpRequest, op func(target string) DeviceOp, w *snmp.Watch) []*snmp.BulkResult {
	return each(r.Targets, func(target string) *snmp.BulkResult {
		ctx := context.Background()
		if w != nil && w.Context != nil {
			ctx = w.Context(target)
		}
		// The news come on the goroutine that reads the connection, which goes
		// on for a moment after an operation is given up.
		var mu sync.Mutex
		var read []*snmp.Result
		news := func(raw json.RawMessage) {
			mu.Lock()
			defer mu.Unlock()
			var n DeviceNews
			if json.Unmarshal(raw, &n) != nil {
				return
			}
			for range n.Sent {
				if w != nil && w.Sent != nil {
					w.Sent(target)
				}
			}
			if n.Answered > 0 && w != nil && w.Answered != nil {
				w.Answered(target)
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
		err := f.c.Call(ctx, news, "DeviceAsk", []any{question(r, target), o}, &got)
		mu.Lock()
		walked := slices.Clone(read)
		mu.Unlock()
		if err != nil {
			out.Error = err.Error()
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				// What was read until then is here: the server is told to stop,
				// and not waited for.
				stopped := snmp.Stopped
				if errors.Is(err, context.DeadlineExceeded) {
					stopped = snmp.OutOfTime
				}
				if o.Kind == OpWalk && len(walked) > 0 {
					out.Error, out.Partial = "", stopped
					out.Result = &snmp.Result{Oid: r.OID, Type: "WalkResponse", Value: walked}
				} else {
					out.Error = stopped
				}
			}
		} else {
			out.Error, out.Partial, out.ResponseTimeMs, out.Result = got.Error, got.Partial, got.TookMs, got.Result.Result()
			if o.Kind == OpWalk && out.Result != nil {
				out.Result.Value = walked
			}
		}
		if w != nil && w.Done != nil {
			w.Done(out)
		}
		return out
	})
}

func only(kind string) func(string) DeviceOp {
	return func(string) DeviceOp { return DeviceOp{Kind: kind} }
}

func (f far) GetWatched(r snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult {
	return f.ask(r, only(OpGet), w)
}

func (f far) GetNextWatched(r snmp.SnmpRequest, w *snmp.Watch) []*snmp.BulkResult {
	return f.ask(r, only(OpGetNext), w)
}

func (f far) GetBulkWatched(r snmp.GetBulkRequest, w *snmp.Watch) []*snmp.BulkResult {
	return f.ask(r.SnmpRequest, func(string) DeviceOp {
		return DeviceOp{Kind: OpGetBulk, NonRepeaters: r.NonRepeaters, MaxRepetitions: r.MaxRepetitions}
	}, w)
}

func (f far) WalkWatched(r snmp.SnmpRequest, after map[string]string, w *snmp.Watch) []*snmp.BulkResult {
	return f.ask(r, func(target string) DeviceOp { return DeviceOp{Kind: OpWalk, After: after[target]} }, w)
}

func plainRequest(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) snmp.SnmpRequest {
	return snmp.SnmpRequest{Targets: targets, OID: oid, Community: community, Version: version, Port: port, Timeout: timeoutSec, Retries: retries, V3: v3}
}

func (f far) Get(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	return f.GetWatched(plainRequest(targets, oid, community, version, port, timeoutSec, retries, v3), nil)
}

func (f far) GetNext(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	return f.GetNextWatched(plainRequest(targets, oid, community, version, port, timeoutSec, retries, v3), nil)
}

func (f far) GetBulk(targets []string, oid, community, version string, port, timeoutSec, retries, nonRepeaters, maxRepetitions int, v3 snmp.V3Params) []*snmp.BulkResult {
	return f.GetBulkWatched(snmp.GetBulkRequest{SnmpRequest: plainRequest(targets, oid, community, version, port, timeoutSec, retries, v3),
		NonRepeaters: nonRepeaters, MaxRepetitions: maxRepetitions}, nil)
}

func (f far) Walk(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 snmp.V3Params) []*snmp.BulkResult {
	return f.WalkWatched(plainRequest(targets, oid, community, version, port, timeoutSec, retries, v3), nil, nil)
}

func refusedAll(targets []string) []*snmp.BulkResult {
	return each(targets, func(t string) *snmp.BulkResult { return &snmp.BulkResult{Target: t, Error: errNotFar.Error()} })
}

func (f far) SetWatched(r snmp.SetRequest, w *snmp.Watch) []*snmp.BulkResult {
	out := refusedAll(r.Targets)
	for _, b := range out {
		if w != nil && w.Done != nil {
			w.Done(b)
		}
	}
	return out
}

func (f far) Set(targets []string, _, _, _, _, _ string, _, _, _ int, _ snmp.V3Params) []*snmp.BulkResult {
	return refusedAll(targets)
}

func (f far) SetMultiple(targets []string, _ []snmp.SetVar, _, _ string, _, _, _ int, _ snmp.V3Params) []*snmp.BulkResult {
	return refusedAll(targets)
}

func (f far) Discover(string, string, string, int, int, snmp.V3Params) []snmp.DiscoveryResult {
	return nil
}

func (f far) DiscoverWith(string, []snmp.DiscoveryCredential, int, int) []snmp.DiscoveryResult {
	return nil
}

func (f far) FindTargets(_ context.Context, targets []string, _ []snmp.DiscoveryCredential, _, _ int, found func(snmp.DiscoveryResult)) {
	for _, t := range targets {
		found(snmp.DiscoveryResult{IP: t, Error: errNotFar.Error()})
	}
}

func (f far) SendTrap(string, int, string, string, string, []snmp.TrapVariable) error {
	return errNotFar
}

func (f far) SendInform(string, int, string, string, string, []snmp.TrapVariable) snmp.InformResult {
	return snmp.InformResult{Error: errNotFar.Error()}
}

func (f far) SetDebugMode(bool)              {}
func (f far) GetDebugLog() []snmp.DebugEntry { return nil }
func (f far) ClearDebugLog()                 {}

// ParseServer reads "user@host:port".
func ParseServer(s string) (ServerAddress, error) {
	user, addr, ok := strings.Cut(s, "@")
	if _, _, err := net.SplitHostPort(addr); !ok || user == "" || err != nil {
		return ServerAddress{}, fmt.Errorf("%q is not user@host:port", s)
	}
	return ServerAddress{User: user, Address: addr}, nil
}
