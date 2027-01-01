package app

import (
	"context"
	"slices"
	"time"

	"SnmpLens/pkg/updater"
	"SnmpLens/pkg/vitals"
)

// SelfCosts is what an agent is told of SnmpLens itself.
type SelfCosts struct {
	Version string
	System  string
	Costs   vitals.Costs
	Diagnosis
}

// costsOver is how long the processes are measured for an agent: what one costs is the
// difference between two readings.
var costsOver = time.Second

// SelfCosts measures SnmpLens on this computer. Nothing in it is about a device, so that it
// takes the access to be on, and no grant.
func (r *AgentReader) SelfCosts(ctx context.Context) (SelfCosts, error) {
	out := SelfCosts{Version: updater.Version, System: vitals.System()}
	if _, err := r.access(); err != nil {
		return out, err
	}
	a := r.a
	out.Kept = keptIn(a.dataDir)
	out.Kept.Days = a.generalSettings().RetentionDays
	supervision := func() []vitals.Process { return nil }
	if a.team != nil {
		out.Elsewhere = true
	} else if c, err := r.dialSupervision(); err != nil {
		out.Why = err.Error()
	} else {
		defer c.Close()
		defer context.AfterFunc(ctx, c.Close)()
		work, err := c.SupervisionWork()
		if err != nil {
			out.Why = err.Error()
		} else {
			out.Work, out.Kept = &work, out.Kept.with(&work)
		}
		supervision = func() []vitals.Process {
			p, err := c.SupervisionVitals()
			if err != nil {
				return nil
			}
			p.Mode = vitals.Service
			return []vitals.Process{p}
		}
	}
	var m vitals.Meter
	for i := range 2 {
		if i > 0 {
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case <-time.After(costsOver):
			}
		}
		a.vitals.mu.Lock()
		read := a.vitals.Read()
		a.vitals.mu.Unlock()
		for _, p := range supervision() {
			// The window's own, or --headless, is among those that were found.
			if !slices.ContainsFunc(read.Processes, func(q vitals.Process) bool { return q.PID == p.PID }) {
				read.Processes = append(read.Processes, p)
			}
		}
		m.Add(read)
	}
	out.Costs = m.Costs()
	return out, nil
}
