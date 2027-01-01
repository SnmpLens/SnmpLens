package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/preset"
)

type Session struct {
	ID string `json:"id"`
	// Name is the operator's label for this monitoring ("Trafic WAN Paris").
	// Optional: the UI falls back to the polled OIDs when it is empty.
	Name        string   `json:"name,omitempty"`
	OID         string   `json:"oid"`
	Targets     []string `json:"targets"`
	IntervalMs  int      `json:"intervalMs"`
	SnmpVersion string   `json:"snmpVersion"`
	StartedAt   string   `json:"startedAt"`
	StoppedAt   string   `json:"stoppedAt,omitempty"`
	// Thresholds keyed by OID.
	Thresholds map[string]*Thresholds `json:"thresholds,omitempty"`
	Active     bool                   `json:"active"`
	// Conn is how to reach the targets. It is persisted because the poll clock
	// now lives in Go: a background poll has no renderer to ask for the
	// connection settings, and after a restart there is no renderer at all.
	Conn *SessionConn `json:"conn,omitempty"`
	// Preset is the dashboard description this session was created from, if it
	// was created from one at all. Nil for a session someone built by hand.
	Preset *SessionPreset `json:"preset,omitempty"`
	// Calcs are the values computed at each round from what it reads. What
	// their formulas read is polled whether OID lists it or not, and only OID
	// says what is shown.
	Calcs []calc.Value `json:"calcs,omitempty"`
}

// OIDs are what the session polls and shows, in its order.
func (s Session) OIDs() []string {
	var out []string
	for _, o := range strings.Split(s.OID, ",") {
		if o = strings.TrimSpace(o); o != "" {
			out = append(out, o)
		}
	}
	return out
}

// Drawn says that the session is a dashboard, and ByHand that what it reads was asked for
// by somebody, a value at a time, and by no model.
func (s Session) Drawn() bool  { return s.Preset != nil && !s.Preset.Hand }
func (s Session) ByHand() bool { return s.Preset == nil || s.Preset.Hand }

// Follows says that it was made from a file, which it is brought up to date with. A part of
// a dashboard of several devices is that dashboard's.
func (s Session) Follows() bool { return s.Drawn() && s.Preset.File != "" && s.Preset.Board == "" }

// Series are what the session has readings of, target by target: its OIDs,
// then the keys of its computed values.
func (s Session) Series() []string {
	out := s.OIDs()
	for _, c := range s.Calcs {
		out = append(out, c.Key)
	}
	return out
}

// Calc is the computed value whose key oid is.
func (s Session) Calc(oid string) (calc.Value, bool) {
	if calc.IsKey(oid) {
		for _, c := range s.Calcs {
			if c.Key == oid {
				return c, true
			}
		}
	}
	return calc.Value{}, false
}

// SessionPreset is what a bound preset left behind, and it is a SNAPSHOT.
//
// Not a reference to the file. Editing a preset afterwards changes nothing
// already bound, and deleting it stops nothing — rebinding is how an edit is
// adopted. The alternative reads well right up to the moment somebody fixes a
// typo in a preset and three sessions silently start polling different OIDs,
// with the charts keeping the old labels.
//
// It is also the reason the session row still carries oid and interval_ms in
// its own columns: what to poll is materialised there, so the poll clock never
// reads this blob and a session whose snapshot cannot be decoded still polls.
// This is notify_outbox's rule — self-contained, never joining back to what
// produced it — applied to the one other place a stranger's file reaches
// durable state.
type SessionPreset struct {
	// File is where it came from, for the label. It may no longer exist.
	File string `json:"file"`
	Name string `json:"name,omitempty"`
	// FormatVersion is the version that was READ, so a session bound by an
	// older release is recognisable rather than reinterpreted.
	FormatVersion int    `json:"formatVersion"`
	BoundAt       string `json:"boundAt,omitempty"`
	// Board is shared by the sessions of one dashboard of several devices, each
	// holding the widgets its device is in; "" is a dashboard of its own.
	Board string `json:"board,omitempty"`
	// Rev is how many times the dashboard was saved since, which says whether what
	// somebody changes is still what is there, and By who did last, on a server.
	Rev int    `json:"rev,omitempty"`
	By  string `json:"by,omitempty"`
	// Hand says that nobody drew it: its widgets are what somebody asked to be watched, a
	// thing each, and say what it is called and what its states are. It is no dashboard.
	Hand bool `json:"hand,omitempty"`
	// Model is what is kept of the file it was made from, to follow it when that changes;
	// nil for a session of before v1.18, or of no file.
	Model *Followed `json:"model,omitempty"`
	// Widgets is the layout, exactly as the file declared it.
	Widgets []preset.Widget `json:"widgets"`
}

// Followed is a model as it was given to a device. See preset/follow.go.
type Followed struct {
	// Sum tells it from what the file holds today (preset.Sum), and Every is its cadence,
	// in seconds: a session polled at another keeps its own.
	Sum   string `json:"sum"`
	Every int    `json:"every,omitempty"`
	// Rev is the dashboard's (SessionPreset.Rev) as the model gave it.
	Rev int `json:"rev,omitempty"`
	// Has are the widgets it had (preset.Digests), and Lacks what the device answered in no
	// way (preset.Lacking).
	Has   []string          `json:"has,omitempty"`
	Lacks map[string]string `json:"lacks,omitempty"`
}

// Arranged says that somebody saved the dashboard since its model gave it.
func (p *SessionPreset) Arranged() bool {
	if p.Model == nil {
		return p.Rev > 0
	}
	return p.Rev > p.Model.Rev
}

// SessionConn holds the NON-SECRET SNMP connection parameters of a session.
//
// The community string and the v3 passphrases are deliberately absent: they go
// to pkg/secrets under SessionRef(id). Everything in this struct is written to
// monitoring.db in the clear, so anything added here must be safe to read in a
// backup copy of that file.
type SessionConn struct {
	Port       int `json:"port"`
	TimeoutSec int `json:"timeoutSec"`
	Retries    int `json:"retries"`
	// V3 identity and algorithm choice. The passphrases live in pkg/secrets.
	V3User        string `json:"v3User,omitempty"`
	V3AuthProto   string `json:"v3AuthProtocol,omitempty"`
	V3PrivProto   string `json:"v3PrivProtocol,omitempty"`
	V3SecLevel    string `json:"v3SecurityLevel,omitempty"`
	V3ContextName string `json:"v3ContextName,omitempty"`
	// Profile is the credential profile the connection was built from:
	// "default", a profile id, or empty. An id, never a credential.
	Profile string `json:"profile,omitempty"`
}

// Thresholds is the alert band for ONE monitored OID. Different OIDs on the
// same session rarely share bounds (a link rate and an uptime have nothing in
// common), so thresholds are keyed by OID on the session.
type Thresholds struct {
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
	// Is are the states that are wrong, by the value read, and what each is called.
	Is map[string]string `json:"is,omitempty"`
	// ForSeconds requires the breach to persist this long before alerting.
	// 0 alerts on the first sample outside the band. This is what separates a
	// real incident from a single noisy poll.
	ForSeconds   int  `json:"forSeconds,omitempty"`
	AlertEnabled bool `json:"alertEnabled"`
	// Own says that it was given to this device alone, in the place of its model's.
	Own bool `json:"own,omitempty"`
}

// CreateSession inserts a new monitoring session and returns its UUID.
func (s *Storage) CreateSession(name, oid string, targets []string, intervalMs int, snmpVersion, startedAt string, thresholds map[string]*Thresholds, conn *SessionConn, bound *SessionPreset) (string, error) {
	return s.AddSession(Session{Name: name, OID: oid, Targets: targets, IntervalMs: intervalMs, SnmpVersion: snmpVersion,
		StartedAt: startedAt, Thresholds: thresholds, Conn: conn, Preset: bound})
}

// AddSession inserts sess as a new monitoring session, active, and returns the
// UUID it was given.
func (s *Storage) AddSession(sess Session) (string, error) {
	sess.ID, sess.Active, sess.StoppedAt = generateUUID(), true, ""
	if err := s.insertSession(sess); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return sess.ID, nil
}

// InsertSession writes a session as it was, under its own ID and stopped: what a
// restored backup brings back. Its samples stay on the machine they were taken
// on, so it starts again with none.
func (s *Storage) InsertSession(sess Session) error {
	sess.Active = false
	if err := s.insertSession(sess); err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

func (s *Storage) insertSession(sess Session) error {
	docs, err := documentsOf(sess)
	if err != nil {
		return err
	}
	targets, err := document(sess.Targets)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO sessions (id, name, oid, targets, interval_ms, snmp_version, started_at, stopped_at, active,
			conn, thresholds, preset, calcs)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, orNull(sess.Name), sess.OID, targets, sess.IntervalMs, sess.SnmpVersion,
		s.instant(sess.StartedAt, rfc3339Now()), s.instant(sess.StoppedAt, nil), boolToInt(sess.Active),
		docs.conn, docs.thresholds, docs.preset, docs.calcs)
	return err
}

// sessionDocs are the parts of a session kept as documents, nil for one it has not.
type sessionDocs struct{ conn, thresholds, preset, calcs any }

func documentsOf(sess Session) (d sessionDocs, err error) {
	keep := func(into *any, v any, there bool) {
		if there && err == nil {
			*into, err = document(v)
		}
	}
	keep(&d.conn, sess.Conn, sess.Conn != nil)
	keep(&d.thresholds, sess.Thresholds, len(sess.Thresholds) > 0)
	keep(&d.preset, sess.Preset, sess.Preset != nil)
	keep(&d.calcs, sess.Calcs, len(sess.Calcs) > 0)
	return d, err
}

// kept is a document read back, nil for one that is not there or cannot be read: it costs a
// session its layout, and must not cost it its poll.
func kept[T any](raw sql.NullString) *T {
	var v *T
	if raw.String == "" || json.Unmarshal([]byte(raw.String), &v) != nil {
		return nil
	}
	return v
}

// UpdateSession updates a session's active status and stopped_at timestamp.
func (s *Storage) UpdateSession(id string, active bool, stoppedAt string) error {
	_, err := s.db.Exec(`UPDATE sessions SET active = ?, stopped_at = ? WHERE id = ?`,
		boolToInt(active), orNull(stoppedAt), id)
	return err
}

// UpdateSessionConn replaces the stored connection of a session, and its SNMP
// version when one is given; an empty version keeps the one it has.
func (s *Storage) UpdateSessionConn(id, snmpVersion string, conn *SessionConn) error {
	docs, err := documentsOf(Session{Conn: conn})
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE sessions SET conn = ?, snmp_version = COALESCE(NULLIF(?, ''), snmp_version) WHERE id = ?`,
		docs.conn, snmpVersion, id)
	return err
}

// UpdateSessionBoard replaces a dashboard: what it is called, what it polls,
// computes and watches, and how it is drawn. Its samples are kept by the
// session's ID and by what they are of, so they stay, those of a reading it no
// longer takes included.
func (s *Storage) UpdateSessionBoard(sess Session) error {
	docs, err := documentsOf(sess)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE sessions SET name = ?, oid = ?, interval_ms = ?, preset = ?, thresholds = ?, calcs = ? WHERE id = ?`,
		orNull(sess.Name), sess.OID, sess.IntervalMs, docs.preset, docs.thresholds, docs.calcs, sess.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("unknown monitoring session %q", sess.ID)
	}
	return nil
}

// DeleteSession removes a session and its readings, which PostgreSQL takes out behind it: they
// may be millions.
//
// What it found of its devices goes with it: whoever deletes a session has its history gone.
func (s *Storage) DeleteSession(id string) error {
	if err := s.db.In(func(tx *database.Tx) error {
		for _, of := range []string{`sessions WHERE id`, `reach WHERE session_id`, `reach_past WHERE session_id`} {
			if _, err := tx.Exec(`DELETE FROM `+of+` = ?`, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.weeks.forget(id)
	s.sweepSoon()
	return nil
}

// ListSessions returns all persisted sessions.
func (s *Storage) ListSessions() ([]Session, error) {
	rows, err := s.db.Query(`SELECT id, COALESCE(name, ''), oid, targets, interval_ms, snmp_version, started_at, stopped_at,
		thresholds, active, conn, preset, calcs FROM sessions ORDER BY started_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []Session
	for rows.Next() {
		var sess Session
		var targets string
		var stoppedAt, thresholds, conn, bound, calcs sql.NullString
		var active int
		if err := rows.Scan(&sess.ID, &sess.Name, &sess.OID, &targets, &sess.IntervalMs, &sess.SnmpVersion, &sess.StartedAt, &stoppedAt,
			&thresholds, &active, &conn, &bound, &calcs); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(targets), &sess.Targets)
		sess.StoppedAt, sess.Active = stoppedAt.String, active == 1
		if thresholds.String != "" {
			if err := json.Unmarshal([]byte(thresholds.String), &sess.Thresholds); err != nil {
				// Sessions created before thresholds were per-OID stored a single
				// object; attach it to the session's first OID.
				var legacy Thresholds
				if json.Unmarshal([]byte(thresholds.String), &legacy) == nil {
					first := strings.TrimSpace(strings.Split(sess.OID, ",")[0])
					if first != "" {
						sess.Thresholds = map[string]*Thresholds{first: &legacy}
					}
				}
			}
		}
		sess.Conn, sess.Preset = kept[SessionConn](conn), kept[SessionPreset](bound)
		if calcs.String != "" {
			if err := json.Unmarshal([]byte(calcs.String), &sess.Calcs); err != nil {
				logs.Warnf("storage: the computed values of session %s cannot be read: %v", sess.ID, err)
				sess.Calcs = nil
			}
		}
		sessions = append(sessions, sess)
	}
	return sessions, rows.Err()
}
