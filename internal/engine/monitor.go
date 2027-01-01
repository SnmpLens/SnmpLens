package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// MonitorConnection is the connection half of a session, as the renderer sends
// it. The credential fields are write-only: they are split off into pkg/secrets
// and never travel back out.
type MonitorConnection struct {
	Port       int `json:"port"`
	TimeoutSec int `json:"timeoutSec"`
	Retries    int `json:"retries"`
	// Community and the v3 passphrases inside V3 are moved to the secret store
	// on the way in. See sessionCreds.
	Community string        `json:"community"`
	V3        snmp.V3Params `json:"v3"`
	// Profile names the identifiers this connection was built from: "default"
	// for the default identifiers, a credential profile's id, or empty for a
	// target's own overrides and for anything older. An opaque id and not a
	// credential, so it is safe in monitoring.db — and it is what lets a
	// session FOLLOW its profile: rotate a passphrase and every session polling
	// with it is updated, instead of failing authentication until rebound.
	Profile string `json:"profile"`
}

// sessionCreds is the blob held in the secret store for one session.
type sessionCreds struct {
	Community string `json:"community,omitempty"`
	AuthPass  string `json:"authPass,omitempty"`
	PrivPass  string `json:"privPass,omitempty"`
}

// split separates what may be stored in the clear from what may not.
func (c MonitorConnection) split() (*storage.SessionConn, sessionCreds) {
	return &storage.SessionConn{
			Port:          c.Port,
			TimeoutSec:    c.TimeoutSec,
			Retries:       c.Retries,
			V3User:        c.V3.User,
			V3AuthProto:   c.V3.AuthProto,
			V3PrivProto:   c.V3.PrivProto,
			V3SecLevel:    c.V3.SecLevel,
			V3ContextName: c.V3.ContextName,
			Profile:       c.Profile,
		}, sessionCreds{
			Community: c.Community,
			AuthPass:  c.V3.AuthPass,
			PrivPass:  c.V3.PrivPass,
		}
}

// SessionDraft is a monitoring session as the application asks for one.
type SessionDraft struct {
	Name string
	// OIDs are what is polled and shown, and Calcs what is computed from what
	// their formulas read. A session has either, or both.
	OIDs        []string
	Calcs       []calc.Value
	Targets     []string
	IntervalMs  int
	SnmpVersion string
	// Thresholds are the bands, by OID or by a computed value's key.
	Thresholds map[string]*storage.Thresholds
	Conn       MonitorConnection
	// Preset is the snapshot of the dashboard preset it is bound from.
	Preset *storage.SessionPreset
}

// MonitorCreateSession creates a persistent monitoring session and returns its
// UUID.
//
// The connection is persisted alongside it because the poll clock now runs in
// Go: a session has to be resumable with no window open, and after a restart
// there is no renderer left to ask for the settings.
func (eng *Engine) MonitorCreateSession(oid string, targets []string, intervalMs int, snmpVersion string, thresholds map[string]*storage.Thresholds, name string, conn MonitorConnection) (string, error) {
	return eng.MonitorCreate(SessionDraft{Name: name, OIDs: []string{oid}, Targets: targets, IntervalMs: intervalMs,
		SnmpVersion: snmpVersion, Thresholds: thresholds, Conn: conn})
}

// MonitorCreate is MonitorCreateSession for a session that computes values or
// carries a preset. It does not start it.
func (eng *Engine) MonitorCreate(d SessionDraft) (string, error) {
	if eng.storage == nil {
		return "", fmt.Errorf("storage not initialized")
	}
	calcs, err := CheckCalcs(d.Calcs)
	if err != nil {
		return "", err
	}
	conn, creds := d.Conn.split()
	id, err := eng.storage.AddSession(storage.Session{Name: d.Name, OID: strings.Join(d.OIDs, ","), Calcs: calcs, Targets: d.Targets,
		IntervalMs: d.IntervalMs, SnmpVersion: d.SnmpVersion, StartedAt: time.Now().UTC().Format(time.RFC3339),
		Thresholds: d.Thresholds, Conn: conn, Preset: d.Preset})
	if err != nil {
		return "", err
	}
	if err := eng.saveSessionCreds(id, creds); err != nil {
		// It would ask its devices with nothing, for as long as it is kept.
		return "", errors.Join(err, eng.storage.DeleteSession(id))
	}
	return id, nil
}

// CheckCalcs is the computed values of a session with their keys, each once.
// A formula that cannot be read is refused here, where somebody is there to be
// told, and not at the first round.
func CheckCalcs(in []calc.Value) ([]calc.Value, error) {
	var out []calc.Value
	seen := map[string]string{}
	for _, c := range in {
		if _, err := calc.Parse(c.Formula); err != nil {
			return nil, fmt.Errorf("computed value %q: %w", c.Name, err)
		}
		if !calc.IsKey(c.Key) {
			c.Key = calc.Key(c.Formula, "")
		}
		if formula, taken := seen[c.Key]; !taken {
			seen[c.Key] = c.Formula
			out = append(out, c)
		} else if formula != c.Formula {
			return nil, fmt.Errorf("computed value %q has the key of another formula", c.Name)
		}
	}
	return out, nil
}

// saveSessionCreds stores the credentials outside the database.
func (eng *Engine) saveSessionCreds(sessionID string, creds sessionCreds) error {
	if eng.secrets == nil {
		return nil
	}
	secret := ""
	if creds != (sessionCreds{}) {
		raw, err := json.Marshal(creds)
		if err != nil {
			return err
		}
		secret = string(raw)
	}
	if err := eng.secrets.Set(secrets.SessionRef(sessionID), secret); err != nil {
		return fmt.Errorf("the credentials of this session could not be stored: %w", err)
	}
	return nil
}

// loadSessionCreds reads them back. A session with none simply polls with what
// the profile alone provides, which is correct for a v2c agent that accepts an
// empty community.
func (eng *Engine) loadSessionCreds(sessionID string) (creds sessionCreds, err error) {
	if eng.secrets == nil {
		return creds, nil
	}
	raw, err := eng.secrets.Get(secrets.SessionRef(sessionID))
	if errors.Is(err, secrets.ErrNotFound) {
		return creds, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &creds)
	}
	if err != nil {
		return sessionCreds{}, fmt.Errorf("the credentials of this session cannot be read: %w", err)
	}
	return creds, nil
}

// initScheduler wires the poll clock to storage, the threshold engine and the
// renderer.
func (eng *Engine) initScheduler() {
	s := monitor.NewScheduler()

	s.Persist = func(points []monitor.Point) {
		if eng.storage == nil {
			return
		}
		dps := make([]storage.DataPoint, 0, len(points))
		for _, p := range points {
			dps = append(dps, storage.DataPoint{
				SessionID: p.SessionID, Target: p.Target, Timestamp: p.Timestamp,
				Value: p.Value, Delta: p.Delta, Rate: p.Rate,
				ResponseTimeMs: p.ResponseTimeMs, Error: p.Error,
				SnmpType: p.SnmpType, OID: p.OID,
			})
		}
		eng.storage.QueueDataPoints(dps)
	}

	s.Evaluate = func(sessionID, name string, samples []monitor.Sample, th map[string]*monitor.Threshold) error {
		if eng.evaluator == nil {
			return nil
		}
		return eng.evaluator.Ingest(sessionID, name, samples, th)
	}

	s.Reached = func(sessionID string, at time.Time, every time.Duration, answered map[string]bool) {
		eng.reach.Round(sessionID, at.UnixMilli(), every.Milliseconds(), answered)
	}

	// With no window open this does nothing, and nothing else changes: by the
	// time it runs the samples are already stored and already evaluated.
	s.Emit = func(sessionID string, points []monitor.Point) {
		eng.emit("monitor:samples", map[string]interface{}{
			"sessionId": sessionID,
			"points":    points,
		})
	}

	// A poll round that panicked is contained by the scheduler; this is what
	// makes it VISIBLE. A recovered panic that nobody records is a session
	// quietly returning nothing, which reads as a device that stopped
	// answering — the one explanation that is wrong.
	s.OnPanic = func(sessionID, name, recovered, stack string) {
		detail := fmt.Sprintf("the poll of %q panicked and was recovered: %s", name, recovered)
		_ = eng.recordEvent(events.Event{
			Category: events.CategorySystem,
			Kind:     events.KindSystemPollFailed,
			Severity: events.SevMajor.String(),
			TitleKey: "events.kind." + events.KindSystemPollFailed,
			Params:   map[string]any{"detail": detail, "sessionId": sessionID},
			Summary:  detail,
		}, stack)
	}

	s.OnStateChange = eng.sessionsChanged
	s.OnChange = eng.unwatch

	// The guardrail's report. Two destinations, because the two questions are
	// different: the journal answers "what happened while I was away" for an
	// operator running with no window open, and the renderer is what actually
	// ASKS — a slowdown the user is expected to accept explicitly has to be put
	// in front of them.
	s.OnOverrun = func(o monitor.Overrun) {
		sev, detail := events.SevWarning, fmt.Sprintf(
			"%q asks for a reading every %s but a round costs %s, so it now polls every %s "+
				"(%d OIDs across %d target(s))",
			o.Name, msText(o.IntervalMs), msText(o.CycleMs), msText(o.EffectiveMs), o.OIDs, o.Targets)
		switch {
		case o.Recovered:
			sev = events.SevInfo
			detail = fmt.Sprintf("%q is keeping up again and is back to a reading every %s",
				o.Name, msText(o.IntervalMs))
		case o.Accepted:
			detail = fmt.Sprintf(
				"%q asks for a reading every %s but a round costs %s; the slowdown has been "+
					"accepted, so the cadence is unchanged", o.Name, msText(o.IntervalMs), msText(o.CycleMs))
		}
		_ = eng.recordEvent(events.Event{
			Category: events.CategorySystem,
			Kind:     events.KindSystemInfo,
			Severity: sev.String(),
			TitleKey: "events.kind." + events.KindSystemInfo,
			Params:   map[string]any{"detail": detail},
			Summary:  detail,
		}, "")
		eng.emit("monitor:overrun", o)
	}

	eng.scheduler = s
}

// msText renders a millisecond count the way an operator reads a cadence.
func msText(ms int) string {
	return (time.Duration(ms) * time.Millisecond).Round(100 * time.Millisecond).String()
}

// MonitorAcceptSlow is the operator answering the overrun report: keep the
// cadence I chose, I accept that it slows things down.
//
// It applies to the running session only. Nothing persists it, on purpose — a
// decision about how hard to work THIS machine is not one to inherit silently
// after a restart on another one.
func (eng *Engine) MonitorAcceptSlow(sessionID string) {
	if eng.scheduler == nil {
		return
	}
	eng.scheduler.AcceptSlow(sessionID)
}

// buildFetch closes over the connection so the scheduler never sees a
// credential.
func (eng *Engine) buildFetch(sess storage.Session) monitor.FetchFunc {
	conn := sess.Conn
	if conn == nil {
		conn = &storage.SessionConn{}
	}
	creds, unread := eng.loadSessionCreds(sess.ID)
	version := sess.SnmpVersion
	port, timeout, retries := conn.Port, conn.TimeoutSec, conn.Retries

	// One connection per target, every OID in one PDU, rather than one
	// connection per (target, OID) walked serially. The old shape cost a full
	// timeout per OID against an unreachable device — ten OIDs at the default
	// five seconds was a fifty-second tick on the clock that runs with the
	// window closed, and the scheduler could only check for a stop between
	// OIDs, so it could not be interrupted.
	return func(ctx context.Context, oids []string, targets []string) []monitor.Reading {
		if eng.versions.off().Has(version) {
			return nil // nothing was asked: a device nobody may ask is not one that is down
		}
		if eng.asks != nil {
			targets = slices.DeleteFunc(slices.Clone(targets), func(t string) bool { return !eng.asks(t) })
		}
		// What could not be read when the session began is read again each round, and
		// nothing is asked without it: a device that refuses a blank community looks
		// like one that is down.
		if unread != nil {
			creds, unread = eng.loadSessionCreds(sess.ID)
		}
		if database.Away(unread) {
			return nil // no fault of the devices, and over in a moment
		}
		// A session cannot poll without a client, and reaching through a nil one
		// panics inside newGoSNMP — on the poll goroutine, which used to end the
		// process. Reported as a failed reading per pair instead, which is the
		// shape every other failure on this path takes.
		why := ""
		switch {
		case unread != nil:
			why = unread.Error()
		case eng.snmpClient == nil:
			why = "no SNMP client"
		}
		if why != "" {
			readings := make([]monitor.Reading, 0, len(targets)*len(oids))
			for _, t := range targets {
				for _, oid := range oids {
					readings = append(readings, monitor.Reading{Target: t, OID: oid, Error: why, Unasked: true})
				}
			}
			return readings
		}
		v3 := snmp.V3Params{
			User:        conn.V3User,
			AuthProto:   conn.V3AuthProto,
			PrivProto:   conn.V3PrivProto,
			SecLevel:    conn.V3SecLevel,
			ContextName: conn.V3ContextName,
			AuthPass:    creds.AuthPass,
			PrivPass:    creds.PrivPass,
		}
		// The poll's context reaches the wire. Chunking is serial within a
		// target, so without it a stop waited for every remaining chunk's
		// timeout — measured at 12.0 s for 90 OIDs against a silent device.
		results := eng.snmpClient.GetMany(ctx, targets, oids, creds.Community, version, port, timeout, retries, v3)
		if eng.versions.off().Has(version) {
			return nil // switched off meanwhile, which ended the round
		}
		readings := make([]monitor.Reading, 0, len(results)*len(oids))
		for _, m := range results {
			for _, oid := range oids {
				readings = append(readings, ToReading(m.Target, oid, m.Results[oid], m.Errors[oid], m.ResponseTimeMs))
			}
		}
		return readings
	}
}

// nonNumericTypes are SNMP types that cannot be plotted. Such a value is stored
// with its type but no number, so the chart shows a gap rather than a
// meaningless zero.
var nonNumericTypes = []string{"octetstring", "objectidentifier", "ipaddress", "opaque", "nsapaddress", "bitstring"}

// errorSentinels are the "no such thing" answers an agent returns in place of a
// value. Treated as readings they would look like real data.
var errorSentinels = map[string]bool{"noSuchObject": true, "noSuchInstance": true, "endOfMibView": true}

// ToReading converts one SNMP answer into a scheduler reading.
//
// Keyed on the pieces rather than on a *BulkResult, because the batched path
// (GetMany) has no BulkResult and the rules below — the error sentinels, and
// which SNMP types are not numbers — must not exist twice. A second copy that
// drifts would show a string OID as a chart point on one path and not the
// other.
func ToReading(target, oid string, res *snmp.Result, errMsg string, ms int64) monitor.Reading {
	out := monitor.Reading{
		Target:         target,
		OID:            oid,
		Error:          errMsg,
		ResponseTimeMs: int(ms),
	}
	out.Answered = res != nil || errMsg == ""
	if res == nil {
		if out.Error == "" {
			// Neither a value nor an error: the agent answered without this
			// varbind. Silence would look like a paused session rather than a
			// device that did not reply.
			out.Error = "no result returned"
		}
		return out
	}
	out.SnmpType = res.Type

	if s, ok := res.Value.(string); ok && errorSentinels[s] {
		out.Error = s
		return out
	}
	lower := strings.ToLower(out.SnmpType)
	// An Opaque Float or Double is a number in an Opaque's wrapping: net-snmp's
	// laLoadFloat, a sensor's decimal reading.
	if lower != "opaquefloat" && lower != "opaquedouble" {
		for _, t := range nonNumericTypes {
			if strings.Contains(lower, t) {
				return out
			}
		}
	}
	if v, ok := numericValue(res.Value); ok {
		out.Value = &v
	}
	return out
}

// numericValue coerces the interface{} that crosses from gosnmp into a float64.
// formatSnmpValue has already narrowed *big.Int to int64/uint64, so the integer
// cases below are the whole surface.
func numericValue(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	default:
		return 0, false
	}
}

// toMonitorThresholds converts the stored bands into the evaluator's shape.
func toMonitorThresholds(in map[string]*storage.Thresholds) map[string]*monitor.Threshold {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]*monitor.Threshold, len(in))
	for oid, t := range in {
		if t == nil {
			continue
		}
		out[oid] = &monitor.Threshold{
			Min: t.Min, Max: t.Max, Is: t.Is,
			ForSeconds:   t.ForSeconds,
			AlertEnabled: t.AlertEnabled,
		}
	}
	return out
}

// specFor turns a stored session into something the scheduler can run.
func (eng *Engine) specFor(sess storage.Session) monitor.SessionSpec {
	var calcs []monitor.Calc
	for _, c := range sess.Calcs {
		f, err := calc.Parse(c.Formula)
		if err != nil {
			// Checked when it was created: a row written by something else.
			logs.Warnf("session %s: computed value %q is left out: %v", sess.ID, c.Name, err)
			continue
		}
		calcs = append(calcs, monitor.Calc{Key: c.Key, Name: c.Name, Formula: f})
	}
	return monitor.SessionSpec{
		ID:         sess.ID,
		Name:       sess.Name,
		OIDs:       sess.OIDs(),
		Calcs:      calcs,
		Targets:    sess.Targets,
		Interval:   time.Duration(sess.IntervalMs) * time.Millisecond,
		Thresholds: toMonitorThresholds(sess.Thresholds),
		Fetch:      eng.buildFetch(sess),
	}
}

// MonitorStart begins polling a stored session in Go.
func (eng *Engine) MonitorStart(sessionID string) error {
	if eng.storage == nil || eng.scheduler == nil {
		return fmt.Errorf("storage not initialized")
	}
	sess, err := eng.findSession(sessionID)
	if err != nil {
		return err
	}
	eng.scheduler.Start(eng.specFor(sess))
	return eng.storage.UpdateSession(sessionID, true, "")
}

// MonitorStop ends the Go-side poll loop for a session.
func (eng *Engine) MonitorStop(sessionID string) error {
	if eng.scheduler == nil {
		return nil
	}
	eng.scheduler.Stop(sessionID)
	eng.reach.Stop(sessionID, time.Now().UnixMilli(), availability.Stopped)
	if eng.storage == nil {
		return nil
	}
	return eng.storage.UpdateSession(sessionID, false, time.Now().UTC().Format(time.RFC3339))
}

// MonitorRunning lists the sessions the Go scheduler is polling, so a window
// that has just opened can reconcile with what happened without it.
func (eng *Engine) MonitorRunning() []string {
	if eng.scheduler == nil {
		return []string{}
	}
	return eng.scheduler.Running()
}

// MonitorUpdateConnection replaces a session's connection settings, for when a
// community or passphrase changes after the session was created.
//
// The version travels with it because a credential profile carries one: a
// profile moved from v2c to v3 changes how its sessions must speak, not only
// what they say. Empty keeps the session's own.
func (eng *Engine) MonitorUpdateConnection(sessionID, snmpVersion string, conn MonitorConnection) error {
	if eng.storage == nil {
		return fmt.Errorf("storage not initialized")
	}
	switch snmpVersion {
	case "", "v1", "v2c", "v3":
	default:
		return fmt.Errorf("unsupported SNMP version %q", snmpVersion)
	}
	sessConn, creds := conn.split()
	if err := eng.storage.UpdateSessionConn(sessionID, snmpVersion, sessConn); err != nil {
		return err
	}
	if err := eng.saveSessionCreds(sessionID, creds); err != nil {
		return err
	}
	// A running session holds its old closure, so restart it here rather than
	// letting the change appear to have been ignored.
	if eng.scheduler != nil && eng.scheduler.IsRunning(sessionID) {
		eng.scheduler.Stop(sessionID)
		if sess, err := eng.findSession(sessionID); err == nil {
			eng.scheduler.Start(eng.specFor(sess))
		}
	}
	return nil
}

func (eng *Engine) findSession(sessionID string) (storage.Session, error) {
	sessions, err := eng.storage.ListSessions()
	if err != nil {
		return storage.Session{}, err
	}
	for _, s := range sessions {
		if s.ID == sessionID {
			return s, nil
		}
	}
	return storage.Session{}, fmt.Errorf("unknown monitoring session %q: %w", sessionID, ErrGone)
}

// resumeActiveSessions restarts what was running when the app last exited.
//
// This is the other half of service mode: without it a machine that reboots
// overnight comes back with every monitoring silently stopped, and the first
// anyone hears of it is the alert that never arrived.
func (eng *Engine) resumeActiveSessions() {
	if eng.storage == nil || eng.scheduler == nil || !eng.cfg.AutoResumeMonitors {
		return
	}
	sessions, err := eng.storage.ListSessions()
	if err != nil {
		logs.Warnf("could not list sessions to resume: %v", err)
		return
	}
	resumed := 0
	for _, sess := range sessions {
		// A session stored before the connection was persisted cannot be
		// resumed headlessly: there is nothing to authenticate with.
		if !sess.Active || sess.Conn == nil {
			continue
		}
		eng.scheduler.Start(eng.specFor(sess))
		resumed++
	}
	if resumed > 0 {
		logs.Infof("resumed %d monitoring session(s)", resumed)
		eng.RecordSystemEvent(events.KindSystemInfo, "info",
			fmt.Sprintf("Resumed %d monitoring session(s) after startup.", resumed))
	}
}

// MonitorCreatePresetSession creates the session a preset is bound as and
// starts it. The bands the preset carries are materialised into the session's
// OWN threshold map — the same column MonitorCreateSession fills and the same
// one the evaluator reads — and the preset is kept as a snapshot, never a
// reference.
//
// A session that cannot start is reported rather than rolled back: it exists
// and is stored, and deleting it would throw away the binding the operator just
// made and leave nothing to retry from.
func (eng *Engine) MonitorCreatePresetSession(d SessionDraft) (storage.Session, error) {
	if eng.scheduler == nil {
		return storage.Session{}, fmt.Errorf("storage not initialized")
	}
	id, err := eng.MonitorCreate(d)
	if err != nil {
		return storage.Session{}, err
	}
	if err := eng.MonitorStart(id); err != nil {
		logs.Warnf("preset session %s created but not started: %v", id, err)
	}
	return eng.findSession(id)
}

// Board is what a dashboard is: its widgets, bound to the device, and the
// values they show that are computed.
type Board struct {
	Name       string          `json:"name"`
	IntervalMs int             `json:"intervalMs"`
	Widgets    []preset.Widget `json:"widgets"`
	Calcs      []calc.Value    `json:"calcs,omitempty"`
	// Shared is the dashboard this is one device's part of (SessionPreset.Board).
	Shared string `json:"shared,omitempty"`
	// Rev is the one it was made from (SessionPreset.Rev), and By who made it, which a
	// server says itself.
	Rev int    `json:"rev,omitempty"`
	By  string `json:"by,omitempty"`
	// Format is the one the window that made it writes (preset.FormatVersion).
	Format int `json:"format,omitempty"`
	// Model is the one it is of, when it is a model that gives it and nobody who arranged it.
	Model *storage.Followed `json:"model,omitempty"`
}

// Preset is the board as a file would hold it, which is what it is checked by:
// see preset.Unbind for what anywhere means.
func (b Board) Preset(anywhere bool) preset.Preset {
	return preset.Unbind(preset.Preset{Name: b.Name, IntervalSec: b.IntervalMs / 1000, Widgets: b.Widgets}, b.Calcs, anywhere)
}

// Draft is the session a board is polled as: what to ask for and what to judge
// it by are its widgets' to say. It has no target and no connection yet.
func (b Board) Draft() (SessionDraft, error) {
	if errs := preset.Validate(b.Preset(false)); len(errs) > 0 {
		return SessionDraft{}, fmt.Errorf("this dashboard has %d problem(s): %s", len(errs), errs[0].Error())
	}
	widgets, values, err := preset.Settle(b.Widgets, b.Calcs)
	if err == nil {
		values, err = CheckCalcs(values)
	}
	if err != nil {
		return SessionDraft{}, err
	}
	oids := preset.PollOIDs(preset.Preset{Widgets: widgets})
	if len(oids)+len(values) == 0 {
		return SessionDraft{}, fmt.Errorf("this dashboard reads nothing of the device")
	}
	return SessionDraft{Name: b.Name, IntervalMs: b.IntervalMs, OIDs: oids, Calcs: values, Thresholds: BandsOf(widgets),
		Preset: &storage.SessionPreset{Name: b.Name, FormatVersion: preset.FormatVersion, BoundAt: time.Now().UTC().Format(time.RFC3339), Board: b.Shared, Model: b.Model, Widgets: widgets}}, nil
}

// MonitorSetBoard writes a dashboard into the session it is drawn from, and
// gives back the session as it is then.
//
// What it polls follows its widgets. The session stays the one it was, with its
// history, and a running one is told what changed rather than restarted
// (Scheduler.Change): a restart throws away the samples every delta and every
// rate is derived from. The preset's file is not touched.
//
// It is refused when somebody has saved it since the one it was made from: a
// dashboard is written whole, and theirs would go without a word.
func (eng *Engine) MonitorSetBoard(sessionID string, b Board) (storage.Session, error) {
	if eng.storage == nil {
		return storage.Session{}, fmt.Errorf("storage not initialized")
	}
	eng.boards.Lock()
	defer eng.boards.Unlock()
	was, err := eng.findSession(sessionID)
	if err != nil {
		return storage.Session{}, err
	}
	if was.Preset == nil {
		return storage.Session{}, fmt.Errorf("this session is not a dashboard")
	}
	if b.Rev != was.Preset.Rev {
		return storage.Session{}, ErrOvertaken
	}
	d, err := b.Draft()
	if err != nil {
		return storage.Session{}, err
	}
	is := was
	is.Name, is.OID, is.IntervalMs, is.Calcs = d.Name, strings.Join(d.OIDs, ","), d.IntervalMs, d.Calcs
	is.Thresholds = limitsOf(was, d.Preset.Widgets, b.Model == nil && was.Follows())
	d.Preset.File, d.Preset.BoundAt = was.Preset.File, was.Preset.BoundAt
	d.Preset.Rev, d.Preset.By, d.Preset.Hand = was.Preset.Rev+1, b.By, was.Preset.Hand
	if b.Model == nil {
		d.Preset.Model = was.Preset.Model
	} else {
		model := *b.Model
		if model.Rev = d.Preset.Rev; was.Preset.Arranged() {
			model.Rev = 0 // it is still somebody's arrangement
			if was.Preset.Model != nil {
				model.Rev = was.Preset.Model.Rev
			}
		}
		d.Preset.Model = &model
	}
	is.Preset = d.Preset
	return eng.rewrite(was, is)
}

// unwatch ends the incidents of what a session no longer reads.
func (eng *Engine) unwatch(was, is monitor.SessionSpec) {
	if eng.evaluator == nil {
		return
	}
	watched := map[string]bool{}
	for _, oid := range is.OIDs {
		watched[strings.TrimPrefix(oid, ".")] = true
	}
	for _, c := range is.Calcs {
		watched[c.Key] = true
	}
	if err := eng.evaluator.Unwatch(was.ID, is.Name, func(oid string) bool { return watched[strings.TrimPrefix(oid, ".")] }, func(oid string) string {
		for _, c := range was.Calcs {
			if c.Key == oid && c.Name != "" {
				return c.Name
			}
		}
		return oid
	}); err != nil {
		logs.Warnf("session %s: %v", was.ID, err)
	}
}

// BandsOf turns the bands widgets carry into the map a session stores, keyed
// by the full OID exactly as MonitorCreateSession's is, or by a computed
// value's key.
//
// Called AFTER discovery, so a widget that watches its ports watches the ports
// the equipment turned out to have. nil when they carry none, which is the
// same value the column held before presets could carry any — a session with an
// empty map and one with no map behave identically, and nil is the one storage
// already knows.
func BandsOf(widgets []preset.Widget) map[string]*storage.Thresholds {
	bands := preset.ThresholdsFor(preset.Preset{Widgets: widgets})
	if len(bands) == 0 {
		return nil
	}
	out := make(map[string]*storage.Thresholds, len(bands))
	for oid, b := range bands {
		out[oid] = &storage.Thresholds{Min: b.Min, Max: b.Max, Is: b.States(), ForSeconds: b.ForSeconds, AlertEnabled: b.Alerts()}
	}
	return out
}

// SessionSpec is what the poll clock is handed for sess: its OIDs and interval,
// and the bands the evaluator applies.
func (eng *Engine) SessionSpec(sess storage.Session) monitor.SessionSpec { return eng.specFor(sess) }
