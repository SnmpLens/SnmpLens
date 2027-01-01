package app

import (
	"context"
	"strings"

	"SnmpLens/pkg/availability"
)

// How much of a time the devices answered (design/availability.md), for the window, for who
// works on a server, and for an agent.

// Availability is what the supervision says of a time.
func (l *Lifecycle) Availability(q availability.Query) (availability.Answer, error) {
	if l.a.host == nil {
		return availability.Answer{}, errNoSupervision
	}
	return l.a.host.MonitorAvailability(q)
}

// AvailabilityGoal is what is asked of the devices, which the settings keep.
func (l *Lifecycle) AvailabilityGoal() availability.Goal {
	d, err := l.a.readSettings()
	if err != nil {
		return availability.DefaultGoal
	}
	return goalOf(d)
}

func goalOf(d settingsDoc) availability.Goal {
	g := availability.DefaultGoal
	field(d, &g.Share, "availability", "goal")
	field(d, &g.Measured, "availability", "measured")
	if g.Check() != nil {
		return availability.DefaultGoal
	}
	return g
}

// SetAvailabilityGoal keeps it.
func (l *Lifecycle) SetAvailabilityGoal(g availability.Goal) error {
	if err := g.Check(); err != nil {
		return err
	}
	return l.a.changeSettings(func(d settingsDoc) error {
		if err := d.set(g.Share, "availability", "goal"); err != nil {
			return err
		}
		return d.set(g.Measured, "availability", "measured")
	})
}

// MonitorAvailability is of the devices whoever asks sees.
func (x *Answerer) MonitorAvailability(q availability.Query) (availability.Answer, error) {
	if s := x.scope(); s != nil {
		if q.Targets == nil {
			q.Targets = s.list
		}
		// Never nil, which would be all of them.
		q.Targets = append([]string{}, only(q.Targets, func(a string) bool { return s.targets[a] })...)
	}
	return x.Host.MonitorAvailability(q)
}

// Availability is how much of a time the granted targets answered, those named or, for nil,
// all of them, with what is asked of them.
func (r *AgentReader) Availability(ctx context.Context, devices []AgentDevice, q availability.Query) (availability.Answer, availability.Goal, error) {
	q.Targets = []string{}
	for _, d := range devices {
		q.Targets = append(q.Targets, strings.TrimSpace(d.Address))
	}
	d, err := r.a.readSettings()
	if err != nil {
		return availability.Answer{}, availability.DefaultGoal, err
	}
	if len(q.Targets) == 0 {
		return availability.Answer{}, goalOf(d), nil
	}
	a, err := supervised(ctx, r, func(s agentSupervision) (availability.Answer, error) { return s.MonitorAvailability(q) })
	return a, goalOf(d), err
}
