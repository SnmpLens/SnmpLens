package app

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/storage"
)

// PollForm is what the Monitor tab's form starts, as MonitorPanel's
// handleStartPolling hands it to pollingStore.startPolling.
type PollForm struct {
	// Name is the operator's label; a session a split made adds what tells
	// it from the others.
	Name string
	OIDs []string
	// Calcs are the values to compute at each round, keyed (calc.Key).
	Calcs   []calc.Value
	Targets []string
	// IntervalMs is how often every target is asked.
	IntervalMs int
	// Version is the version of the targets on the default identifiers: a
	// profile carries its own, and a target's own overrides may.
	Version string
	// Thresholds are the alert bands, by OID or by a computed value's key; one
	// that sets no bound is not a band.
	Thresholds map[string]*storage.Thresholds
	// DefaultLabel and OwnLabel end the name of a session a split made, in the
	// window's language: profiles.defaultShort and profiles.customShort.
	DefaultLabel, OwnLabel string
}

// Polling is what starting made: a session per set of identifiers, in the
// order their first target was given, and the ones the poll clock refused to
// start, with why — created all the same, as the webview leaves them.
type Polling struct {
	IDs        []string
	NotStarted map[string]string
}

// ErrNoOID and ErrNoTarget are a form with nothing to poll.
var (
	ErrNoOID    = errors.New("no OID to poll")
	ErrNoTarget = errors.New("no target to poll")
)

// startPolling is pollingStore.startPolling: each target polled with its own
// identifiers — its profile, its overrides or the defaults, the defaults in
// the form's version — so targets that authenticate differently get a
// session each, a Go session holding one connection. The connection is
// stored with the session, since a background poll has no window to ask.
func (a *App) startPolling(f PollForm) (Polling, error) {
	var oids, targets []string
	for _, o := range f.OIDs {
		if o = strings.TrimSpace(o); o != "" && !slices.Contains(oids, o) {
			oids = append(oids, o)
		}
	}
	for _, t := range f.Targets {
		if t != "" && !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	switch {
	case len(oids)+len(f.Calcs) == 0:
		return Polling{}, ErrNoOID
	case len(targets) == 0:
		return Polling{}, ErrNoTarget
	}
	var bands map[string]*storage.Thresholds
	for oid, t := range f.Thresholds {
		if t == nil || t.Min == nil && t.Max == nil {
			continue
		}
		if bands == nil {
			bands = map[string]*storage.Thresholds{}
		}
		b := *t
		b.ForSeconds = max(b.ForSeconds, 0)
		bands[strings.TrimSpace(oid)] = &b
	}

	d := a.loadSettings()
	// The defaults in the form's version: groupTargets is given the settings
	// with snmpVersion replaced.
	asked := settingsDoc{}
	for k, v := range d {
		asked[k] = v
	}
	if f.Version != "" {
		asked["snmpVersion"], _ = json.Marshal(f.Version)
	}
	var ids []identity
	var groups [][]string
	idOf := identitiesOf(asked)
	for _, t := range targets {
		id := idOf(t)
		i := slices.Index(ids, id)
		if i < 0 {
			ids, groups = append(ids, id), append(groups, nil)
			i = len(ids) - 1
		}
		groups[i] = append(groups[i], t)
	}
	split := len(groups) > 1
	profiles := profilesOf(d)
	out := Polling{}
	for i, id := range ids {
		opened, err := a.open(id)
		if err != nil {
			return out, err
		}
		version, conn := opened.connection()
		name := strings.TrimSpace(f.Name)
		if split {
			label := f.OwnLabel
			switch {
			case id.Ref == "default":
				label = f.DefaultLabel
			case id.Ref != "":
				if p := slices.IndexFunc(profiles, func(p profile) bool { return p.ID == id.Ref }); p >= 0 {
					label = profiles[p].Name
				}
			}
			name = strings.Join(slices.DeleteFunc([]string{name, label}, func(s string) bool { return s == "" }), " · ")
		}
		sid, err := a.host.MonitorCreate(engine.SessionDraft{Name: name, OIDs: oids, Calcs: f.Calcs, Targets: groups[i],
			IntervalMs: f.IntervalMs, SnmpVersion: version, Thresholds: bands, Conn: conn})
		if err != nil {
			return out, err
		}
		out.IDs = append(out.IDs, sid)
		if err := a.MonitorStart(sid); err != nil {
			if out.NotStarted == nil {
				out.NotStarted = map[string]string{}
			}
			out.NotStarted[sid] = err.Error()
		}
	}
	return out, nil
}

// usesOwnIdentifiers is usesOwnIdentifiers: whether any of addresses
// authenticates with something other than the default identifiers.
func (a *App) usesOwnIdentifiers(addresses []string) bool {
	idOf := identitiesOf(a.loadSettings())
	return slices.ContainsFunc(addresses, func(t string) bool { return idOf(t).Ref != "default" })
}
