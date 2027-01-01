package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/maintenance"
)

// What an agent knows of the maintenances (design/maintenance.md): those that are of a granted
// device, and what one it proposes comes to.

// ErrNoSuchMaintenance is one that is not there, or that is of no granted target: the two are
// not told apart.
var ErrNoSuchMaintenance = errors.New("no maintenance of the granted targets in progress has this number: the maintenances tool lists them")

// Maintenances reads those of the granted targets, or of the one named. How many other
// devices each has is said, and not which.
func (r *AgentReader) Maintenances(ctx context.Context, device string, f maintenance.Filter) (maintenance.Page, error) {
	f.Devices = []string{} // which is none: nil would be all
	sees := map[string]bool{}
	all, err := r.Devices()
	if err != nil {
		return maintenance.Page{}, err
	}
	for _, d := range all {
		sees[d.Address] = true
	}
	of := all
	if strings.TrimSpace(device) != "" {
		if of, err = r.granted(device); err != nil {
			return maintenance.Page{}, err
		}
	}
	for _, d := range of {
		f.Devices = append(f.Devices, d.Address)
	}
	if len(of) == 0 {
		return maintenance.Page{}, nil
	}
	return supervised(ctx, r, func(s agentSupervision) (maintenance.Page, error) {
		page, err := s.MaintenanceQuery(f)
		if err == nil {
			cutTo(&page, func(address string) bool { return sees[address] })
		}
		return page, err
	})
}

// InMaintenance is the maintenance a device is in, and whether it is no more than cut off by
// those that are worked on.
type InMaintenance struct {
	maintenance.Run
	Cut bool
}

// Maintained are the granted targets that are in maintenance now, each with the one that ends
// last of those it is worked on in, if it is in any.
func (r *AgentReader) Maintained(ctx context.Context) (map[string]InMaintenance, error) {
	page, err := r.Maintenances(ctx, "", maintenance.Filter{Limit: 1})
	out := map[string]InMaintenance{}
	for _, run := range page.Now {
		for _, d := range run.Devices {
			cut := d.Why == maintenance.Cut
			if had, ok := out[d.Address]; !ok || had.Cut && !cut || had.Cut == cut && run.End.After(had.End) {
				out[d.Address] = InMaintenance{run, cut}
			}
		}
	}
	return out, err
}

// --- What one that is proposed comes to ---

// MaintenancePlan is what a proposal about a maintenance comes to.
type MaintenancePlan struct {
	// Window is the one to plan, its Number 0, with Now when it begins as soon as the person
	// says so.
	Window maintenance.Window
	Now    bool
	// Stops is what its devices cut off, nil when that could not be asked.
	Stops *Outage
	// Of is the one in progress it is about otherwise, which is to end Until, or now when
	// that is zero.
	Of    maintenance.Run
	Until time.Time
}

// plannedAt reads a time as an agent writes it: on the clocks of this computer unless it says
// others.
func plannedAt(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Local(), nil
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is no time: write it as 2027-01-15T23:00", s)
}

func planMaintenance(p agent.MaintenanceProposal, now time.Time, device func(string) (AgentDevice, error), running func(int64) (maintenance.Run, error), stops func([]string) (Outage, error)) (out MaintenancePlan, err error) {
	if err := p.Check(); err != nil {
		return out, err
	}
	now = now.Truncate(time.Second)
	from := now
	if p.Number > 0 {
		if out.Of, err = running(p.Number); err != nil {
			return out, err
		}
		from = out.Of.End.Local() // longer by so much
	}
	if p.From != "" {
		if from, err = plannedAt(p.From); err != nil {
			return out, err
		}
		if from.Before(now.Add(-maintenance.Grace)) {
			return out, fmt.Errorf("it would begin in the past: it is %s on the person's computer", now.Format("2006-01-02T15:04"))
		}
	}
	until := time.Time{}
	switch {
	case p.Until != "":
		until, err = plannedAt(p.Until)
	case p.For != "":
		var lasts time.Duration
		if lasts, err = time.ParseDuration(strings.ReplaceAll(p.For, " ", "")); err != nil || lasts <= 0 {
			return out, fmt.Errorf("%q is no length of time: write it as 2h or 1h30m", p.For)
		}
		until = from.Add(lasts)
	}
	if err != nil {
		return out, err
	}
	if p.Number > 0 {
		if !until.IsZero() && !until.After(now) {
			err = maintenance.ErrEnds
		}
		out.Until = until
		return out, err
	}
	w := maintenance.Window{Reason: p.Reason, Start: from, End: until, Again: p.Repeats, Last: p.LastDay, Zone: maintenance.LocalZone()}
	for _, d := range p.Days {
		w.Days = append(w.Days, 1+slices.Index(agent.WeekDays, d))
	}
	if w.Again == maintenance.Weekly && len(w.Days) == 0 {
		w.Days = []int{1 + (int(from.Weekday())+6)%7}
	}
	for _, name := range p.Devices {
		d, err := device(name)
		if err != nil {
			return out, fmt.Errorf("%s: %w", name, err)
		}
		w.Devices = append(w.Devices, maintenance.Device{Address: d.Address, Name: d.Label})
	}
	out.Now = p.From == ""
	if out.Window, err = w.Check(); err != nil {
		return out, err
	}
	o, err := stops(maintenance.Worked(w.Devices))
	if err == nil {
		out.Stops = &o
	}
	switch {
	case !p.CutOff:
		return out, nil // it is planned as well without knowing
	case err != nil:
		return out, err
	case !o.Mapped:
		return out, errCutUnknown
	}
	out.Window, err = withCut(out.Window, o).Check()
	return out, err
}

// runningIn finds one in progress in a page.
func runningIn(page maintenance.Page, number int64) (maintenance.Run, error) {
	i := slices.IndexFunc(page.Now, func(r maintenance.Run) bool { return r.Window == number })
	if i < 0 {
		return maintenance.Run{}, ErrNoSuchMaintenance
	}
	return page.Now[i], nil
}

// CheckMaintenance is what a proposal about a maintenance comes to, for the agent's process.
func (r *AgentReader) CheckMaintenance(ctx context.Context, p agent.MaintenanceProposal) (MaintenancePlan, error) {
	if err := r.Allowed(); err != nil {
		return MaintenancePlan{}, err
	}
	return planMaintenance(p, time.Now(), r.Device, func(number int64) (maintenance.Run, error) {
		page, err := r.Maintenances(ctx, "", maintenance.Filter{Limit: 1})
		if err != nil {
			return maintenance.Run{}, err
		}
		return runningIn(page, number)
	}, func(stopped []string) (Outage, error) {
		all, err := r.Devices()
		if err != nil {
			return Outage{}, err
		}
		ctx, cancel := context.WithTimeout(ctx, outageWait)
		defer cancel()
		return r.outage(ctx, all, stopped)
	})
}

// PlanMaintenance is what it comes to for the window, now: one that begins as soon as the
// person says so is worked out again then.
func (l *Lifecycle) PlanMaintenance(p agent.MaintenanceProposal) (MaintenancePlan, error) {
	if l.a.host == nil {
		return MaintenancePlan{}, errNoSupervision
	}
	return planMaintenance(p, time.Now(), (&AgentReader{a: l.a}).Device, func(number int64) (maintenance.Run, error) {
		page, err := l.Maintenances(maintenance.Filter{Limit: 1})
		if err != nil {
			return maintenance.Run{}, err
		}
		return runningIn(page, number)
	}, func(stopped []string) (Outage, error) {
		ctx, cancel := context.WithTimeout(context.Background(), outageWait)
		defer cancel()
		return l.Outage(ctx, stopped)
	})
}

// KeepMaintenance does what a proposal says, and gives the number of the maintenance.
func (l *Lifecycle) KeepMaintenance(p agent.MaintenanceProposal) (int64, error) {
	plan, err := l.PlanMaintenance(p)
	switch {
	case err != nil:
		return 0, err
	case plan.Of.Window == 0:
		w, err := l.SaveMaintenance(plan.Window)
		return w.Number, err
	case plan.Until.IsZero():
		return plan.Of.Window, l.EndMaintenance(plan.Of.Window)
	}
	return plan.Of.Window, l.ExtendMaintenance(plan.Of.Window, plan.Until)
}
