package engine

import (
	"fmt"
	"slices"
	"sync"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/storage"
)

// incidentsChanged is what a window is told when anything of an incident changed: that it
// did, and not what.
const incidentsChanged = "incidents:changed"

// followed is what the open incidents take by themselves (design/incidents.md), known
// without asking the database at each event: most of the time there is nothing.
type followed struct {
	mu sync.Mutex
	// subjects is nil when it has to be read.
	subjects map[string]bool
	// owed are events that could not be written into theirs, tried again with the next ones.
	owed []storage.Joining
}

// maxOwed bounds what waits for a database that is away.
const maxOwed = 2000

// takes says which of these events are about something an open incident follows, with those
// that are still owed.
func (eng *Engine) takes(list []events.Event, by routing) []storage.Joining {
	f := &eng.followed
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.subjects != nil && len(f.subjects)+len(f.owed) == 0 {
		return nil // most of the time, and at the rate of a storm
	}
	all := append(f.owed, eng.subjectsOf(list, by)...)
	f.owed = nil
	if f.subjects == nil {
		subjects, err := eng.storage.FollowedSubjects()
		if err != nil {
			logs.Warnf("incidents: could not read what the open ones follow: %v", err)
			f.owed = all[:min(len(all), maxOwed)]
			return nil
		}
		f.subjects = subjects
	}
	var out []storage.Joining
	for _, j := range all {
		if j.Subject.Repeats && f.subjects[j.Subject.Key] {
			out = append(out, j)
		}
	}
	return out
}

// followAgain has what the open incidents follow read again.
func (eng *Engine) followAgain() {
	eng.followed.mu.Lock()
	defer eng.followed.mu.Unlock()
	eng.followed.subjects = nil
}

// joinIncidents puts the events that are about something an open incident follows into it.
//
// It is done where they are routed, off the goroutine of whoever produced them, and before their
// alerts are written: an event routed again after a crash finds itself in its incident. An alert
// never waits for it: what fails here is said, and tried again with the next events.
func (eng *Engine) joinIncidents(list []events.Event, by routing) {
	if eng.storage == nil {
		return
	}
	some := eng.takes(list, by)
	if len(some) == 0 {
		return
	}
	n, err := eng.storage.JoinFollowed(some)
	if err != nil {
		logs.Warnf("incidents: %d events could not be put in theirs, and will be: %v", len(some), err)
		eng.followed.mu.Lock()
		eng.followed.owed = append(eng.followed.owed, some...)
		eng.followed.owed = eng.followed.owed[:min(len(eng.followed.owed), maxOwed)]
		eng.followed.mu.Unlock()
		return
	}
	if n > 0 {
		eng.emit(incidentsChanged)
	}
}

// subjectsOf says what each event is about.
func (eng *Engine) subjectsOf(list []events.Event, by routing) []storage.Joining {
	var pairs []notify.TrapPair
	if slices.ContainsFunc(list, func(e events.Event) bool { return e.Category == events.CategoryTrap }) {
		pairs = by.trapPairs()
	}
	out := make([]storage.Joining, len(list))
	for i, e := range list {
		carried := eng.carried(e)
		out[i] = storage.Joining{Event: e, Subject: incidents.SubjectOf(e, pairs, func() []string {
			payload, err := carried()
			if err != nil {
				return nil
			}
			return notify.VarbindOIDs(payload)
		})}
	}
	return out
}

// trapPairs are the traps that end one another, by any of the rules.
func (by routing) trapPairs() []notify.TrapPair {
	routes, err := by.rules()
	if err != nil {
		return nil
	}
	var pairs []notify.TrapPair
	for _, r := range routes {
		for _, p := range r.Pace.Pairs {
			if !slices.Contains(pairs, p) {
				pairs = append(pairs, p)
			}
		}
	}
	return pairs
}

// chosen are certain events of the journal and what they are about.
func (eng *Engine) chosen(ids []string) ([]storage.Joining, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > incidents.MaxEvents {
		return nil, incidents.ErrTooLong
	}
	list, err := eng.storage.EventsOf(ids)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, incidents.ErrNoEvent
	}
	return eng.subjectsOf(list, eng.routing()), nil
}

// catchUp puts in the open incidents what they follow that came after an event and before
// they were known to: between the moment somebody chose the events and the moment the
// incident was there.
func (eng *Engine) catchUp(after int64, with []storage.Joining) {
	var sources []string
	for _, j := range with {
		if j.Subject.Repeats && !slices.Contains(sources, j.Event.Source) {
			sources = append(sources, j.Event.Source)
		}
	}
	if len(sources) == 0 {
		return
	}
	since, err := eng.storage.Unjoined(after, sources, maxOwed)
	if err != nil {
		logs.Warnf("incidents: could not look for the events that came meanwhile: %v", err)
		return
	}
	eng.joinIncidents(since, eng.routing())
}

// changedIncidents tells the windows, and has what is followed read again.
func (eng *Engine) changedIncidents() {
	eng.followAgain()
	eng.emit(incidentsChanged)
}

func (eng *Engine) noStorage() error {
	if eng.storage == nil {
		return fmt.Errorf("storage not initialized")
	}
	return nil
}

// IncidentsQuery gives the incidents a filter keeps, the last opened first.
func (eng *Engine) IncidentsQuery(f incidents.Filter) (incidents.Page, error) {
	if eng.storage == nil {
		return incidents.Page{Items: []incidents.Incident{}, Counts: map[string]int{}}, nil
	}
	var subjects []string
	if len(f.Like) > 0 {
		some, err := eng.chosen(f.Like)
		if err != nil && err != incidents.ErrNoEvent {
			return incidents.Page{}, err
		}
		for _, j := range some {
			if j.Subject.Repeats && !slices.Contains(subjects, j.Subject.Key) {
				subjects = append(subjects, j.Subject.Key)
			}
		}
	}
	return eng.storage.QueryIncidents(f, subjects)
}

// IncidentRead gives one with all that is in it.
func (eng *Engine) IncidentRead(number int64) (incidents.Detail, error) {
	if err := eng.noStorage(); err != nil {
		return incidents.Detail{}, err
	}
	return eng.storage.Incident(number)
}

// IncidentOpen opens one. by is who does, "" where one person has the application to
// themselves.
func (eng *Engine) IncidentOpen(d incidents.Draft, by string) (incidents.Incident, error) {
	if err := eng.noStorage(); err != nil {
		return incidents.Incident{}, err
	}
	after := d.After
	if after <= 0 {
		var err error
		if after, err = eng.storage.NewestEvent(); err != nil {
			return incidents.Incident{}, err
		}
	}
	with, err := eng.chosen(d.Events)
	if err != nil {
		return incidents.Incident{}, err
	}
	i, err := eng.storage.OpenIncident(d, with, by)
	if err != nil {
		return i, err
	}
	eng.changedIncidents()
	if d.Follows {
		eng.catchUp(after, with)
	}
	return i, nil
}

// IncidentJoin puts events in one that is open, and gives how many were not in it.
func (eng *Engine) IncidentJoin(number int64, ids []string, by string) (int, error) {
	if err := eng.noStorage(); err != nil {
		return 0, err
	}
	after, err := eng.storage.NewestEvent()
	if err != nil {
		return 0, err
	}
	with, err := eng.chosen(ids)
	if err != nil {
		return 0, err
	}
	n, err := eng.storage.JoinIncident(number, with, by)
	if err != nil || n == 0 {
		return n, err
	}
	eng.changedIncidents()
	eng.catchUp(after, with)
	return n, nil
}

// IncidentLeave takes events out of one, and gives how many were in it.
func (eng *Engine) IncidentLeave(number int64, ids []string, by string) (int, error) {
	if err := eng.noStorage(); err != nil {
		return 0, err
	}
	n, err := eng.storage.LeaveIncident(number, ids, by)
	if err == nil && n > 0 {
		eng.changedIncidents()
	}
	return n, err
}

// IncidentChange changes some of what is said of one, text being what was written with it.
func (eng *Engine) IncidentChange(number int64, edits []incidents.Edit, text, by string) error {
	return eng.toIncident(func() error { return eng.storage.ChangeIncident(number, edits, text, by) })
}

// IncidentNote writes a note in one.
func (eng *Engine) IncidentNote(number int64, text, by string) error {
	return eng.toIncident(func() error { return eng.storage.NoteIncident(number, text, by) })
}

// IncidentDelete deletes one with all that was written in it; the journal keeps its events.
func (eng *Engine) IncidentDelete(number int64) error {
	return eng.toIncident(func() error { return eng.storage.DeleteIncident(number) })
}

func (eng *Engine) toIncident(do func() error) error {
	if err := eng.noStorage(); err != nil {
		return err
	}
	if err := do(); err != nil {
		return err
	}
	eng.changedIncidents()
	return nil
}
