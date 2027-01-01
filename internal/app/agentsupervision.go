package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/localctl"
	"SnmpLens/internal/remote"
	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/timewatch"
	"SnmpLens/pkg/updater"
)

// --- What an AI agent reads of the supervision -------------------------------
//
// The journal and the sessions are the supervision's: the server's for a team's
// window, the system service's when
// the window would drive it, else the one running on this directory, the
// window's own or --headless, which answers on internal/localctl. With none
// running there is nothing to ask, and the agent is told so rather than given
// an empty journal.
//
// Only what concerns the granted targets is given. The connection is made for
// each question: the supervision moves — a window closes, a service starts —
// and a connection kept would also be sent every sample polled.

// agentSupervision is all the agent's process calls of a supervision, which
// answers a window's every call on the same connection.
type agentSupervision interface {
	EventsQuery(filter events.Filter) (events.Page, error)
	EventsPayload(id string) (string, error)
	OpenAlerts(sources []string) ([]storage.SourceAlerts, error)
	MonitorLoadSessions() ([]storage.Session, error)
	MonitorLoadSessionData(sessionID string, limit int) ([]storage.DataPoint, error)
	MonitorLoadBuckets(sessionID, from, to string, bucketSec int) ([]storage.Bucket, error)
	MonitorRunning() []string
	MonitorStanding() ([]monitor.Standing, error)
	TrapListenerRunning() bool
	IncidentsQuery(f incidents.Filter) (incidents.Page, error)
	IncidentRead(number int64) (incidents.Detail, error)
	MaintenanceQuery(f maintenance.Filter) (maintenance.Page, error)
	MonitorAvailability(q availability.Query) (availability.Answer, error)
	TimeWatch() (timewatch.State, error)
	alerts
}

var (
	// ErrNoSupervision is a question about the journal or the sessions while
	// no SnmpLens runs.
	ErrNoSupervision = errors.New("SnmpLens is not running, and its journal and monitoring sessions are read from it while it does: the person can open it, or run `SnmpLens --headless`. Reading devices and MIBs needs neither")
	// ErrOtherVersion is a supervision of another version than this process.
	ErrOtherVersion = errors.New("the SnmpLens that is running is another version than the one answering you, which was started before an update: the person restarts the program you run in, or SnmpLens")
	// ErrServiceDenies is the system service refusing this account.
	ErrServiceDenies = errors.New("SnmpLens supervises as a system service, which does not let this account in: the person allows it in SnmpLens, Settings > Service")
	// ErrNoSuchSession is a session that is not there, or polls no granted
	// target: the two are not told apart.
	ErrNoSuchSession = errors.New("no monitoring session of the granted targets goes by this name or ID: call the sessions tool for those that do")

	errSupervisionLost = errors.New("SnmpLens stopped while it was answering: ask again")
	errSupervisionSlow = errors.New("SnmpLens had not answered in time: ask again, for a shorter period")
)

// supervised asks the running supervision, and gives up with ctx.
func supervised[T any](ctx context.Context, r *AgentReader, ask func(agentSupervision) (T, error)) (T, error) {
	var none T
	if t := r.a.team; t != nil {
		// Its connection is every question's, and is not closed under the others.
		c := t.theServer()
		v, err := inTime(ctx, errSupervisionSlow, func() (T, error) { return ask(c) })
		return whole(c, v, err)
	}
	c, err := r.dialSupervision()
	if err != nil {
		return none, err
	}
	defer c.Close()
	// Closed, a client answers what it is waiting for.
	defer context.AfterFunc(ctx, c.Close)()
	v, err := ask(c)
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return none, errSupervisionSlow
		}
		return none, ctx.Err()
	}
	return whole(c, v, err)
}

// whole is what c answered, or that it went meanwhile: a call with no error to
// return then gave nothing instead.
func whole[T any](c *remote.Client, v T, err error) (T, error) {
	var none T
	select {
	case <-c.Done():
		return none, errSupervisionLost
	default:
	}
	if err != nil {
		return none, err
	}
	return v, nil
}

// dialSupervision connects to the supervision the window drives or is.
func (r *AgentReader) dialSupervision() (*remote.Client, error) {
	why := ErrNoSupervision
	if r.isDefaultDir() {
		c, reason, _ := dialServiceWith(nil)
		if c != nil {
			return c, nil
		}
		switch reason {
		case reasonDenied:
			why = ErrServiceDenies
		case reasonVersion:
			why = ErrOtherVersion
		}
	}
	conn, err := localctl.Dial(r.a.dataDir, localctl.Engine, dialTimeout)
	if errors.Is(err, localctl.ErrNone) {
		return nil, why
	}
	if err != nil {
		return nil, fmt.Errorf("the running SnmpLens cannot be reached: %w", err)
	}
	c, err := remote.NewClient(conn, updater.Version, nil)
	var ve *remote.VersionError
	if errors.As(err, &ve) {
		return nil, ErrOtherVersion
	}
	if err != nil {
		return nil, fmt.Errorf("the running SnmpLens cannot be reached: %w", err)
	}
	return c, nil
}

// isDefaultDir says whether r reads the directory the desktop application
// uses, the only one whose window drives the system service: another one,
// given with --data-dir, has nothing to do with it.
func (r *AgentReader) isDefaultDir() bool {
	dir, err := datadir.Default()
	return err == nil && filepath.Clean(r.a.dataDir) == dir
}

// granted are the devices a question is about: the one named, or all.
func (r *AgentReader) granted(device string) ([]AgentDevice, error) {
	if strings.TrimSpace(device) == "" {
		return r.Devices()
	}
	d, err := r.Device(device)
	return []AgentDevice{d}, err
}

// hostNames remembers what host names resolve to: a trap names its sender by
// address, and a target may be written as a name.
type hostNames struct {
	mu    sync.Mutex
	known map[string]resolvedName
}

type resolvedName struct {
	ips []string
	at  time.Time
}

const (
	resolveKeep = 5 * time.Minute
	resolveWait = 2 * time.Second
)

// literalHost is the IP address a target is written with, as a trap's sender
// is written: without its port or its zone. Empty for a host name.
func literalHost(address string) string {
	host, _ := netaddr.SplitTarget(address, 0)
	bare, _, _ := strings.Cut(host, "%")
	if ip := net.ParseIP(bare); ip != nil {
		return ip.String()
	}
	return ""
}

// of are the addresses a target's notifications come from.
func (h *hostNames) of(ctx context.Context, address string) []string {
	if ip := literalHost(address); ip != "" {
		return []string{ip}
	}
	host, _ := netaddr.SplitTarget(address, 0)
	h.mu.Lock()
	k, ok := h.known[host]
	h.mu.Unlock()
	if ok && time.Since(k.at) < resolveKeep {
		return k.ips
	}
	wait, cancel := context.WithTimeout(ctx, resolveWait)
	defer cancel()
	found, _ := net.DefaultResolver.LookupIPAddr(wait, host)
	ips := make([]string, 0, len(found))
	for _, a := range found {
		ips = append(ips, a.IP.String())
	}
	// A name that does not resolve is remembered too, or every question would
	// wait for it again; one the question did not wait for is not.
	if ctx.Err() == nil {
		h.mu.Lock()
		if h.known == nil {
			h.known = map[string]resolvedName{}
		}
		h.known[host] = resolvedName{ips: ips, at: time.Now()}
		h.mu.Unlock()
	}
	return ips
}

// AgentEvent is an event of the journal, with the granted target it is about.
type AgentEvent struct {
	events.Event
	// Target is that target's address; empty for a trap from an address
	// another target has too, granted or not.
	Target string
	// Payload is a notification's varbinds, as JSON.
	Payload string
}

// AgentEvents is a page of the journal.
type AgentEvents struct {
	Events []AgentEvent
	// Next is where the next page starts, 0 at the end.
	Next  int64
	Total int
	// Listening is whether notifications are being received now.
	Listening bool
	// Unresolved are the targets named by a host name that does not resolve:
	// their traps cannot be told from anybody's.
	Unresolved []string
}

// journalNames is how the journal names some devices.
type journalNames struct {
	// sources are their addresses, senders those their notifications come from, and
	// unresolved the devices whose name gives none.
	sources, senders, unresolved []string
	// of are the targets each sender is, those the question is not about included.
	of map[string][]string
}

func (r *AgentReader) journalNames(ctx context.Context, devices []AgentDevice) (journalNames, error) {
	// Together: a name that does not resolve is waited for.
	addresses := make([][]string, len(devices))
	var wg sync.WaitGroup
	for i, d := range devices {
		wg.Go(func() { addresses[i] = r.names.of(ctx, d.Address) })
	}
	wg.Wait()
	out := journalNames{of: map[string][]string{}}
	for i, d := range devices {
		out.sources = append(out.sources, d.Address)
		if len(addresses[i]) == 0 {
			out.unresolved = append(out.unresolved, d.Address)
		}
		for _, ip := range addresses[i] {
			out.of[ip] = append(out.of[ip], d.Address)
		}
	}
	for ip := range out.of {
		out.senders = append(out.senders, ip)
	}
	slices.Sort(out.senders)
	// The targets the question is not about are senders as well, and a trap
	// from an address one of them shares may be theirs.
	d, err := r.a.readSettings()
	if err != nil {
		return out, err
	}
	for _, t := range readTargetBook(d).List {
		if ip := literalHost(t.Address); ip != "" && len(out.of[ip]) > 0 && !slices.Contains(out.of[ip], t.Address) {
			out.of[ip] = append(out.of[ip], t.Address)
		}
	}
	return out, nil
}

// targetOf is the target an event is about, "" when several could be.
func (j journalNames) targetOf(e events.Event) string {
	if slices.Contains(j.sources, e.Source) {
		return e.Source
	}
	if from := j.of[e.Source]; len(from) == 1 {
		return from[0]
	}
	return ""
}

// Events reads a page of the journal, newest first, of the granted targets or
// of the one named. What concerns no target — the listener, a destination that
// failed — is not an agent's to read.
func (r *AgentReader) Events(ctx context.Context, device string, f events.Filter) (AgentEvents, error) {
	out := AgentEvents{Events: []AgentEvent{}}
	devices, err := r.granted(device)
	if err != nil {
		return out, err
	}
	// An empty list of sources would be no condition at all.
	if len(devices) == 0 {
		return out, nil
	}
	in, err := r.journalNames(ctx, devices)
	if err != nil {
		return out, err
	}
	f.Sources, f.TrapSources, out.Unresolved = in.sources, in.senders, in.unresolved
	return supervised(ctx, r, func(s agentSupervision) (AgentEvents, error) {
		page, err := s.EventsQuery(f)
		if err != nil {
			return out, err
		}
		out.Next, out.Total, out.Listening = page.NextCursor, page.Total, s.TrapListenerRunning()
		for _, e := range page.Items {
			ev := AgentEvent{Event: e}
			ev.Target = in.targetOf(e)
			if e.Category == events.CategoryTrap && e.PayloadSize > 0 {
				// Reaped before its event, or unreadable: the event stands.
				ev.Payload, _ = s.EventsPayload(e.ID)
			}
			out.Events = append(out.Events, ev)
		}
		return out, nil
	})
}

// AgentSession is a monitoring session as an agent sees it: of its targets,
// those granted, and nothing of what they are asked with.
type AgentSession struct {
	ID, Name string
	Targets  []string
	// OIDs are what it has readings of, the keys of its computed values among
	// them, and Calcs what those are.
	OIDs       []string
	Calcs      []calc.Value
	Interval   time.Duration
	Running    bool
	StartedAt  string
	StoppedAt  string
	Thresholds map[string]*storage.Thresholds
	// Preset is the name of the dashboard preset it was bound from, and Model the file of
	// it, the one the devices follow.
	Preset, Model string
	// Standing is what of it is in alert now, and Unsaid that the server does not say.
	Standing []monitor.Standing
	Unsaid   bool
}

// Sessions are the monitoring sessions polling a granted target, or the one
// named, the newest first.
func (r *AgentReader) Sessions(ctx context.Context, device string) ([]AgentSession, error) {
	devices, err := r.granted(device)
	if err != nil || len(devices) == 0 {
		return []AgentSession{}, err
	}
	return supervised(ctx, r, func(s agentSupervision) ([]AgentSession, error) { return sessionsOf(s, devices) })
}

func sessionsOf(s agentSupervision, devices []AgentDevice) ([]AgentSession, error) {
	stored, err := s.MonitorLoadSessions()
	if err != nil {
		return nil, err
	}
	running := s.MonitorRunning()
	standing, err := s.MonitorStanding()
	unsaid := errors.Is(ForAgent(err), ErrEarlierServer)
	if err != nil && !unsaid {
		return nil, err
	}
	out := []AgentSession{}
	for _, sess := range stored {
		var targets []string
		for _, t := range sess.Targets {
			if slices.ContainsFunc(devices, func(d AgentDevice) bool { return d.Address == t }) {
				targets = append(targets, t)
			}
		}
		if len(targets) == 0 {
			continue
		}
		a := AgentSession{
			ID: sess.ID, Name: sess.Name, Targets: targets, OIDs: []string{}, Interval: time.Duration(sess.IntervalMs) * time.Millisecond, Calcs: sess.Calcs,
			Running: slices.Contains(running, sess.ID), StartedAt: sess.StartedAt, Thresholds: sess.Thresholds, Unsaid: unsaid,
		}
		a.OIDs = append(a.OIDs, sess.Series()...)
		if !a.Running {
			a.StoppedAt = sess.StoppedAt
		}
		if sess.Drawn() {
			a.Preset, a.Model = cmp.Or(sess.Preset.Name, sess.Preset.File), sess.Preset.File
		}
		for _, x := range standing {
			if x.SessionID == a.ID && slices.Contains(targets, x.Target) {
				a.Standing = append(a.Standing, x)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// AgentHistory is what a session polled over a period, a bucket of time at a
// time.
type AgentHistory struct {
	Session  AgentSession
	From, To time.Time
	Bucket   time.Duration
	// Buckets are those of the granted targets, oldest first.
	Buckets []storage.Bucket
}

// historySpan is the period read when none is asked for.
const historySpan = 24 * time.Hour

// SessionHistory reads what a session, by its ID or its name, polled of the
// granted targets or of the one named, between from and to, in about points
// buckets. Without to the period ends at the last reading, and without from it
// is a day long.
func (r *AgentReader) SessionHistory(ctx context.Context, session, device string, from, to time.Time, points int) (AgentHistory, error) {
	devices, err := r.granted(device)
	if err != nil {
		return AgentHistory{}, err
	}
	if len(devices) == 0 {
		return AgentHistory{}, ErrNoSuchSession
	}
	return supervised(ctx, r, func(s agentSupervision) (AgentHistory, error) {
		sessions, err := sessionsOf(s, devices)
		if err != nil {
			return AgentHistory{}, err
		}
		h := AgentHistory{From: from, To: to, Buckets: []storage.Bucket{}}
		if h.Session, err = sessionNamed(sessions, session); err != nil {
			return h, err
		}
		if h.To.IsZero() {
			h.To = time.Now()
			last, err := r.lastReading(ctx, s, h.Session.ID)
			if err != nil {
				return h, err
			}
			if !last.IsZero() {
				h.To = last.Add(time.Second) // a reading of this very instant is in the period
			}
		}
		if h.From.IsZero() {
			h.From = h.To.Add(-historySpan)
			if at, err := time.Parse(time.RFC3339, h.Session.StartedAt); err == nil && at.After(h.From) && at.Before(h.To) {
				h.From = at
			}
		}
		if !h.From.Before(h.To) {
			return h, fmt.Errorf("the period starts at %s, which is not before its end, %s", h.From.UTC().Format(time.RFC3339), h.To.UTC().Format(time.RFC3339))
		}
		h.From, h.To = h.From.UTC().Truncate(time.Second), h.To.UTC().Truncate(time.Second)
		h.Bucket = bucketFor(h.To.Sub(h.From), h.Session.Interval, points)
		all, err := s.MonitorLoadBuckets(h.Session.ID, h.From.Format(time.RFC3339), h.To.Format(time.RFC3339), int(h.Bucket/time.Second))
		if err != nil {
			return h, err
		}
		for _, b := range all {
			if slices.Contains(h.Session.Targets, b.Target) {
				h.Buckets = append(h.Buckets, b)
			}
		}
		return h, nil
	})
}

// sessionNamed is the session of that ID, or the only one of that name.
func sessionNamed(sessions []AgentSession, name string) (AgentSession, error) {
	name = strings.TrimSpace(name)
	var named []AgentSession
	for _, s := range sessions {
		if s.ID == name {
			return s, nil
		}
		if s.Name != "" && strings.EqualFold(s.Name, name) {
			named = append(named, s)
		}
	}
	switch len(named) {
	case 0:
		return AgentSession{}, ErrNoSuchSession
	case 1:
		return named[0], nil
	}
	return AgentSession{}, fmt.Errorf("%d sessions are named %q: name one by its ID", len(named), name)
}

// bucketSteps are the widths of a bucket a person would choose.
var bucketSteps = []time.Duration{
	time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second,
	time.Minute, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// bucketFor is the narrowest of them that cuts span in at most points, and
// holds at least one reading.
func bucketFor(span, interval time.Duration, points int) time.Duration {
	least := max(span/time.Duration(max(points, 1)), interval)
	for _, step := range bucketSteps {
		if step >= least {
			return step
		}
	}
	const day = 24 * time.Hour
	return (least + day - 1) / day * day
}
