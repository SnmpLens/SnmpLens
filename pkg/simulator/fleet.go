package simulator

import (
	"errors"
	"sync"
	"time"
)

// ErrRunning is returned for a device that is already running.
var ErrRunning = errors.New("simulator: the device is already running")

// Fleet runs simulated devices, at most one agent per device.
//
// It keeps nothing of its own: a device's configuration, its secrets and its
// boot count belong to whoever calls it — which is also what lets the fleet be
// tested without a file or a keychain.
type Fleet struct {
	mu     sync.Mutex
	agents map[string]*Agent
	// RowStatus is given to every device the fleet starts: see
	// Config.RowStatus. Set before the first start.
	RowStatus func(instance string) (column string, ok bool)
	// LinksChanged is told, on a goroutine of its own, that a port of a device went
	// up or down by what the device is set to: the device at the other end of its
	// cable is to be told. Set before the first start.
	LinksChanged func(id string)
}

// NewFleet returns a fleet running nothing.
func NewFleet() *Fleet { return &Fleet{agents: map[string]*Agent{}} }

// Start runs d. d.EngineBoots is the count for THIS run: the caller raises it
// and keeps it before calling, since a device that starts again must come back
// with a higher count and the fleet has nowhere to keep one.
func (f *Fleet) Start(d Device) error {
	if err := d.Validate(); err != nil {
		return err
	}
	cfg, err := d.config()
	if err != nil {
		return err
	}
	cfg.RowStatus = f.RowStatus
	// Outside the lock: localising the users' keys hashes a megabyte each.
	a, err := NewAgent(cfg)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.agents == nil {
		f.agents = map[string]*Agent{}
	}
	if f.agents[d.ID] != nil {
		return ErrRunning
	}
	if a.live != nil && f.LinksChanged != nil {
		a.live.onLinks = func() { f.LinksChanged(d.ID) }
	}
	if err := a.Start(); err != nil {
		return err
	}
	f.agents[d.ID] = a
	return nil
}

// Stop stops a device, reporting whether it was running.
func (f *Fleet) Stop(id string) bool {
	f.mu.Lock()
	a := f.agents[id]
	delete(f.agents, id)
	f.mu.Unlock()
	if a == nil {
		return false
	}
	a.Stop()
	return true
}

// StopAll stops every device.
func (f *Fleet) StopAll() {
	f.mu.Lock()
	agents := f.agents
	f.agents = map[string]*Agent{}
	f.mu.Unlock()
	for _, a := range agents {
		a.Stop()
	}
}

// Notify has a running device send the notification named name now; see
// Agent.Notify.
func (f *Fleet) Notify(id, name string) ([]Delivery, error) {
	f.mu.Lock()
	a := f.agents[id]
	f.mu.Unlock()
	if a == nil {
		return nil, ErrNotRunning
	}
	return a.Notify(name)
}

// Rewire has a running device answer as d describes it now — recabled on the
// bench — without restarting it (Agent.Rewire). A device that is not running
// has nothing to rewire: it is built as it is cabled when it starts.
func (f *Fleet) Rewire(d Device) error {
	f.mu.Lock()
	a := f.agents[d.ID]
	f.mu.Unlock()
	if a == nil {
		return ErrNotRunning
	}
	if a.live != nil {
		return a.live.rewire(d.Wiring, time.Now())
	}
	objs, contexts, err := d.views()
	if err != nil {
		return err
	}
	return a.Rewire(objs, contexts)
}

// Now is what a running device is set to, by key, by a person or by a breakdown;
// nil for one that does not run, or that has nothing to set.
func (f *Fleet) Now(id string) map[string]float64 {
	l, err := f.settings(id)
	if err != nil {
		return nil
	}
	return l.now()
}

// SetFaults changes what a running device does wrong, without restarting it;
// see Agent.SetFaults.
func (f *Fleet) SetFaults(id string, faults Faults) error {
	f.mu.Lock()
	a := f.agents[id]
	f.mu.Unlock()
	if a == nil {
		return ErrNotRunning
	}
	return a.SetFaults(faults)
}

// agent is the one running a device, or ErrNotRunning.
func (f *Fleet) agent(id string) (*Agent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := f.agents[id]; a != nil {
		return a, nil
	}
	return nil, ErrNotRunning
}

// settings are what a running device can be set to.
func (f *Fleet) settings(id string) (*live, error) {
	a, err := f.agent(id)
	if err != nil {
		return nil, err
	}
	if a.live == nil {
		return nil, ErrNothingToSet
	}
	return a.live, nil
}

// SetControl sets one of a running device's controls, by its key.
func (f *Fleet) SetControl(id, key string, v float64) error {
	l, err := f.settings(id)
	if err != nil {
		return err
	}
	return l.set(key, v, time.Now())
}

// SetPilot has a running device live by itself as p says, without restarting it.
func (f *Fleet) SetPilot(id string, p Pilot) error {
	l, err := f.settings(id)
	if err != nil {
		return err
	}
	return l.setPilot(p, time.Now())
}

// Release gives one of a running device's controls back to what it follows, by its key.
func (f *Fleet) Release(id, key string) error {
	l, err := f.settings(id)
	if err != nil {
		return err
	}
	return l.release(key, time.Now())
}

// BreakDown starts a breakdown of a running device, about one row of what it is
// about; Mend ends it.
func (f *Fleet) BreakDown(id, breakdown string, row int) error {
	l, err := f.settings(id)
	if err != nil {
		return err
	}
	return l.start(breakdown, row, time.Now())
}

// Try has a running device break down as d says, without its model having it.
func (f *Fleet) Try(id string, d BreakdownDraft, row int) error {
	l, err := f.settings(id)
	if err != nil {
		return err
	}
	return l.try(d, row, time.Now())
}

// Mend ends a breakdown under way.
func (f *Fleet) Mend(id, breakdown string, row int) error {
	l, err := f.settings(id)
	if err != nil {
		return err
	}
	return l.stop(breakdown, row, time.Now())
}

// Restore puts everything of a running device back as its model starts it.
func (f *Fleet) Restore(id string) error {
	l, err := f.settings(id)
	if err != nil {
		return err
	}
	l.restore(time.Now())
	return nil
}

// Page is what d can be adjusted by and where it is: as it runs, or as it
// would start.
func (f *Fleet) Page(d Device) (DevicePage, error) {
	if a, err := f.agent(d.ID); err == nil {
		if a.live == nil {
			return DevicePage{}, nil
		}
		return a.live.page(time.Now()), nil
	}
	_, _, l, err := d.made()
	if err != nil || l == nil {
		return DevicePage{}, err
	}
	l.asleep = true
	return l.page(time.Now()), nil
}

// Settings are what a person set of a running device, by key.
func (f *Fleet) Settings(id string) (map[string]float64, error) {
	l, err := f.settings(id)
	if err != nil {
		return nil, err
	}
	return l.kept(), nil
}

// Adopt has a running device take the breakdowns of the model of that ID, which
// is its own written again. It reports false when anything else of it is not
// the same, which takes a restart; a device that is not running takes it when it
// starts.
func (f *Fleet) Adopt(id, modelID string) bool {
	a, err := f.agent(id)
	if err != nil {
		return true
	}
	m, ok := findModel(modelID)
	return ok && a.live != nil && a.live.adopt(m.live)
}

// SetOf is d with one of its controls set, for one that is not running; Released with
// one given back to what it follows; and Piloted one that lives by itself as p says.
func (d Device) SetOf(key string, v float64) (Device, error) {
	return d.with(func(l *live) error { return l.set(key, v, time.Now()) })
}

func (d Device) Released(key string) (Device, error) {
	return d.with(func(l *live) error { return l.release(key, time.Now()) })
}

func (d Device) Piloted(p Pilot) (Device, error) {
	return d.with(func(l *live) error { return l.setPilot(p, time.Now()) })
}

func (d Device) with(do func(*live) error) (Device, error) {
	_, _, l, err := d.made()
	if err != nil {
		return d, err
	}
	if l == nil {
		return d, ErrNothingToSet
	}
	// As it would be when it starts, and not as it goes on from there.
	l.asleep = true
	l.beginAt(time.Now(), 1)
	if err := do(l); err != nil {
		return d, err
	}
	d.Controls, d.Pilot = l.kept(), l.pilot.clone()
	return d, nil
}

// Status reports whether a device is running, and its counters if it is.
func (f *Fleet) Status(id string) (Stats, bool) {
	f.mu.Lock()
	a := f.agents[id]
	f.mu.Unlock()
	if a == nil {
		return Stats{}, false
	}
	return a.Stats(), true
}
