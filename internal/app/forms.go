package app

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/notify"
)

// What a form holds is what there was when it was opened. A server has several windows,
// and saved whole, the form of one would undo what another has saved since: with the
// passphrase one administrator changes would go the profile another has just added. So
// a save gives what was changed (team.Changes), and it is made to what there is by then,
// one save after another, on this computer as on a server.

// opener puts a credential in the place of the name a server gives it (Answerer.opened).
type opener func(slots secretSlots) error

func (o opener) open(slots secretSlots) error {
	if o == nil {
		return nil
	}
	return o(slots)
}

// changeIdentifiers makes changes to the SNMP identifiers.
func (a *App) changeIdentifiers(changes []team.Edit, opened opener) (SnmpSaved, error) {
	return a.rewriteIdentifiers(func(ids *SnmpIdentifiers) error {
		is, err := team.With(*ids, changes)
		if err != nil {
			return err
		}
		*ids = is
		return opened.open(ids.secrets())
	})
}

// rewriteIdentifiers has them be what change makes of them.
func (a *App) rewriteIdentifiers(change func(*SnmpIdentifiers) error) (SnmpSaved, error) {
	a.forms.Lock()
	defer a.forms.Unlock()
	return a.rewriteIdentifiersLocked(change)
}

func (a *App) rewriteIdentifiersLocked(change func(*SnmpIdentifiers) error) (SnmpSaved, error) {
	ids, err := a.snmpIdentifiers()
	if err != nil {
		return SnmpSaved{}, err
	}
	if err := change(&ids); err != nil {
		return SnmpSaved{}, err
	}
	return a.saveSnmpIdentifiers(ids)
}

// identified gives an ID to each profile that has none, and to the targets given one by
// its place in the list the profile it is: two windows may each add one at once, and
// the places are no longer the same.
func (ids SnmpIdentifiers) identified() SnmpIdentifiers {
	ids.Profiles = append([]CredentialProfile{}, ids.Profiles...)
	of := map[string]string{}
	for i := range ids.Profiles {
		if p := &ids.Profiles[i]; p.ID == "" {
			p.ID = NewProfileID(ids.Profiles)
			of[fmt.Sprintf("#%d", i)] = p.ID
		}
	}
	assigned := make(map[string]string, len(ids.Assigned))
	for address, id := range ids.Assigned {
		if real, ok := of[id]; ok {
			id = real
		}
		assigned[address] = id
	}
	ids.Assigned = assigned
	return ids
}

// changeOverride makes changes to what a target has of its own.
func (a *App) changeOverride(address string, changes []team.Edit, opened opener) error {
	a.forms.Lock()
	defer a.forms.Unlock()
	now, err := a.targetOverrides(address)
	if err != nil {
		return err
	}
	is, err := team.With(now.Own, changes)
	if err != nil {
		return err
	}
	if err := opened.open(is.slots()); err != nil {
		return err
	}
	return a.setTargetOverride(address, is)
}

// changeSink makes changes to a destination, or a new one of them when id is "", and
// keeps the credential that was typed for it, if one was.
func (a *App) changeSink(id string, changes []team.Edit, secret string) (notify.SinkConfig, error) {
	a.forms.Lock()
	defer a.forms.Unlock()
	now, err := one(id, a.host.NotifyListSinks, func(c notify.SinkConfig) string { return c.ID })
	if err != nil {
		return now, err
	}
	is, err := team.With(now, changes)
	if err != nil {
		return notify.SinkConfig{}, err
	}
	is.ID, is.Secret = id, secret
	if is.Kind == notify.SinkProgram {
		return a.host.NotifySaveProgram(is)
	}
	return a.host.NotifySaveSink(is)
}

// changeRoute is the same of a rule.
func (a *App) changeRoute(id string, changes []team.Edit) (notify.Route, error) {
	a.forms.Lock()
	defer a.forms.Unlock()
	now, err := one(id, a.host.NotifyListRoutes, func(r notify.Route) string { return r.ID })
	if err != nil {
		return now, err
	}
	is, err := team.With(now, changes)
	if err != nil {
		return notify.Route{}, err
	}
	is.ID = id
	return a.host.NotifySaveRoute(is)
}

// one is what a list has by an ID, and an empty one of it for "".
func one[T any](id string, list func() ([]T, error), idOf func(T) string) (v T, err error) {
	if id == "" {
		return v, nil
	}
	all, err := list()
	if err != nil {
		return v, err
	}
	i := slices.IndexFunc(all, func(x T) bool { return idOf(x) == id })
	if i < 0 {
		return v, engine.ErrGone
	}
	return all[i], nil
}

// --- What a window drawn in Go saves: what its form showed when it was opened, and
// what it shows now ---

// SaveSnmpIdentifiers writes them sealed, every profile held to CheckProfile,
// and has the sessions and the trap listener follow them.
func (l *Lifecycle) SaveSnmpIdentifiers(was, is SnmpIdentifiers) (SnmpSaved, error) {
	changes, err := team.Changes(was.identified(), is.identified())
	if err != nil || len(changes) == 0 {
		return SnmpSaved{}, err
	}
	if err := l.a.checkVersions(was, is); err != nil {
		return SnmpSaved{}, err
	}
	return l.a.place().changeIdentifiers(changes)
}

// SetTargetOverride writes what a target has of its own, its credentials sealed
// before anything is written.
func (l *Lifecycle) SetTargetOverride(address string, was, is TargetOverride) error {
	changes, err := team.Changes(was, is)
	if err != nil || len(changes) == 0 {
		return err
	}
	return l.a.place().changeOverride(address, changes)
}

// SaveSink writes a destination, of any kind: a new one when was has no ID. What the
// renderer calls writes none that runs a program (programs.go).
func (l *Lifecycle) SaveSink(was, is notify.SinkConfig) (notify.SinkConfig, error) {
	if l.a.host == nil {
		return notify.SinkConfig{}, errNoNotifications
	}
	if was.ID == "" {
		was = notify.SinkConfig{} // whatever the form began with
	}
	// The command line of a program is one thing: half of one and half of another is
	// neither.
	changes, err := team.Changes(stored(was), stored(is), "program")
	if err != nil || len(changes) == 0 && is.Secret == "" && was.ID != "" {
		return was, err
	}
	return l.a.place().changeSink(was.ID, changes, is.Secret)
}

// stored is a destination without what is said of it as it is listed.
func stored(c notify.SinkConfig) notify.SinkConfig {
	c.Secret, c.HasSecret, c.Refused = "", false, ""
	return c
}

// SaveRoute writes a rule: a new one when was has no ID.
func (l *Lifecycle) SaveRoute(was, is notify.Route) (notify.Route, error) {
	if l.a.host == nil {
		return notify.Route{}, errNoNotifications
	}
	if was.ID == "" {
		was = notify.Route{}
	}
	changes, err := team.Changes(was, is)
	if err != nil || len(changes) == 0 && was.ID != "" {
		return was, err
	}
	return l.a.place().changeRoute(was.ID, changes)
}

// --- What is written down of them on a server ---

// ChangedIdentifiers names what of the identifiers was changed: a profile, a target that
// was given one, or which of the default ones. Never a value.
func (t *TeamServer) ChangedIdentifiers(changes []team.Edit) []string {
	names := map[string]string{}
	for _, p := range profilesOf(t.a.loadSettings()) {
		names[p.ID] = p.Name
	}
	var out []string
	for _, e := range changes {
		if len(e.Path) == 0 {
			continue
		}
		name := e.Path[0].Field
		switch {
		case len(e.Path) == 1:
		case name == "assigned":
			name = e.Path[1].Field
		case name == "profiles":
			id := e.Path[1].Element
			if name = names[id]; name == "" { // one that is new
				var p CredentialProfile
				_ = json.Unmarshal(e.Value, &p)
				name = cmp.Or(p.Name, id)
			}
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
