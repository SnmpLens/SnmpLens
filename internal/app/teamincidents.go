package app

import (
	"context"
	"fmt"
	"slices"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

// The incidents of a team (design/incidents.md). Whoever is held to some groups of targets
// sees those that are of their devices and of no other: what is written of one is written for
// all the devices it is of.

// --- The server's side ---

func (x *Answerer) IncidentsQuery(f incidents.Filter) (incidents.Page, error) {
	if s := x.scope(); s != nil {
		theirs, sends := s.list, s.sendersNow(context.Background())
		if f.Within { // an agent's, which sees some of what its owner does
			theirs = only(f.Sources, func(a string) bool { return s.targets[a] })
			sends = only(f.TrapSources, func(a string) bool { return slices.Contains(sends, a) })
		}
		f.Within, f.Sources, f.TrapSources = true, theirs, sends
	}
	return x.Host.IncidentsQuery(f)
}

// seesIncident says that this person sees an incident.
func (x *Answerer) seesIncident(number int64) error {
	if x.scope() == nil {
		return nil
	}
	page, err := x.IncidentsQuery(incidents.Filter{Numbers: []int64{number}, Limit: 1})
	if err == nil && len(page.Items) == 0 {
		err = team.NotYours
	}
	return err
}

// ofTheirs says that some events are of this person's devices, those the journal still has.
func (x *Answerer) ofTheirs(ids []string) error {
	if x.scope() == nil {
		return nil
	}
	for some := range slices.Chunk(slices.Compact(slices.Sorted(slices.Values(ids))), 500) {
		f := events.Filter{IDs: some, Limit: len(some)}
		all, err := x.Host.EventsQuery(f)
		if err != nil {
			return err
		}
		theirs, err := x.EventsQuery(f)
		if err != nil {
			return err
		}
		if theirs.Total != all.Total {
			return team.NotYours
		}
		// One of them may be in an incident that is also of another's device.
		var in []int64
		for _, e := range theirs.Items {
			if e.Incident > 0 && !slices.Contains(in, e.Incident) {
				in = append(in, e.Incident)
			}
		}
		for _, number := range in {
			if err := x.seesIncident(number); err != nil {
				return err
			}
		}
	}
	return nil
}

// takesPart says that somebody may be given an incident.
func (x *Answerer) takesPart(name string) error {
	if name == "" || name == x.who().Name {
		return nil
	}
	list, err := x.People()
	if err == nil && !slices.Contains(list, name) {
		err = incidents.ErrNobody
	}
	return err
}

// People are the names of those who may be given an incident: whoever may change something,
// and shares a device with this person.
func (x *Answerer) People() ([]string, error) {
	list, err := x.t.People()
	if err != nil {
		return nil, err
	}
	me := x.who()
	out := []string{}
	for _, p := range list {
		if !me.Scoped() || !p.Scoped() || slices.ContainsFunc(p.Groups, func(g string) bool { return slices.Contains(me.Groups, g) }) {
			out = append(out, p.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// theirDevice says that an incident may be about a device, as far as this person sees.
func (x *Answerer) theirDevice(address string) error {
	if s := x.scope(); s != nil && address != "" && !s.concerns(events.CategoryTrap, address) {
		return team.NotYours
	}
	return nil
}

func (x *Answerer) IncidentRead(number int64) (incidents.Detail, error) {
	if err := x.seesIncident(number); err != nil {
		return incidents.Detail{}, err
	}
	return x.Host.IncidentRead(number)
}

func (x *Answerer) IncidentOpen(d incidents.Draft, _ string) (incidents.Incident, error) {
	refuse := func(err error) (incidents.Incident, error) { return incidents.Incident{}, err }
	if err := x.ofTheirs(d.Events); err != nil {
		return refuse(err)
	}
	if err := x.theirDevice(d.Device); err != nil {
		return refuse(err)
	}
	if err := x.takesPart(d.Assignee); err != nil {
		return refuse(err)
	}
	if x.scope() != nil && d.Device == "" && len(d.Events) == 0 {
		return refuse(team.NotYours) // of no device, they would not see it themselves
	}
	if d.Previous > 0 && x.seesIncident(d.Previous) != nil {
		d.Previous = 0
	}
	return x.Host.IncidentOpen(d, x.who().Name)
}

func (x *Answerer) IncidentJoin(number int64, ids []string, _ string) (int, error) {
	if err := x.seesIncident(number); err != nil {
		return 0, err
	}
	if err := x.ofTheirs(ids); err != nil {
		return 0, err
	}
	return x.Host.IncidentJoin(number, ids, x.who().Name)
}

func (x *Answerer) IncidentLeave(number int64, ids []string, _ string) (int, error) {
	if err := x.seesIncident(number); err != nil {
		return 0, err
	}
	return x.Host.IncidentLeave(number, ids, x.who().Name)
}

func (x *Answerer) IncidentChange(number int64, edits []incidents.Edit, text, _ string) error {
	if err := x.seesIncident(number); err != nil {
		return err
	}
	for _, e := range edits {
		var err error
		switch e.Field {
		case incidents.DidDevice:
			err = x.theirDevice(e.Is)
		case incidents.DidAssignee:
			err = x.takesPart(e.Is)
		}
		if err != nil {
			return err
		}
	}
	return x.Host.IncidentChange(number, edits, text, x.who().Name)
}

func (x *Answerer) IncidentNote(number int64, text, _ string) error {
	if err := x.seesIncident(number); err != nil {
		return err
	}
	return x.Host.IncidentNote(number, text, x.who().Name)
}

// IncidentName is what one is called, for what is written down of it.
func (t *TeamServer) IncidentName(number int64) string {
	name := fmt.Sprintf("#%d", number)
	page, err := t.a.host.IncidentsQuery(incidents.Filter{Numbers: []int64{number}, Limit: 1})
	if err == nil && len(page.Items) == 1 {
		name += " " + page.Items[0].Title
	}
	return name
}

// --- The window's ---

// Incidents gives those a filter keeps, the last opened first.
func (l *Lifecycle) Incidents(f incidents.Filter) (incidents.Page, error) {
	return l.a.host.IncidentsQuery(f)
}

// Incident gives one with all that is in it.
func (l *Lifecycle) Incident(number int64) (incidents.Detail, error) {
	return l.a.host.IncidentRead(number)
}

// OpenIncident opens one.
func (l *Lifecycle) OpenIncident(d incidents.Draft) (incidents.Incident, error) {
	return l.a.host.IncidentOpen(d, "") // by whom is the server's to say
}

// JoinIncident puts events in one, and gives how many were not in it.
func (l *Lifecycle) JoinIncident(number int64, ids []string) (int, error) {
	return l.a.host.IncidentJoin(number, ids, "")
}

// LeaveIncident takes events out of one, and gives how many were in it.
func (l *Lifecycle) LeaveIncident(number int64, ids []string) (int, error) {
	return l.a.host.IncidentLeave(number, ids, "")
}

// ChangeIncident changes some of what is said of one, text being what was written with it.
func (l *Lifecycle) ChangeIncident(number int64, edits []incidents.Edit, text string) error {
	return l.a.host.IncidentChange(number, edits, text, "")
}

// NoteIncident writes a note in one.
func (l *Lifecycle) NoteIncident(number int64, text string) error {
	return l.a.host.IncidentNote(number, text, "")
}

// DeleteIncident deletes one with all that was written in it; the journal keeps its events.
func (l *Lifecycle) DeleteIncident(number int64) error { return l.a.host.IncidentDelete(number) }

// People are the names of those an incident may be given to, none for somebody alone.
func (l *Lifecycle) People() (list []string, err error) {
	if l.a.team == nil {
		return nil, nil
	}
	err = l.askTeam("People", nil, &list)
	return list, err
}
