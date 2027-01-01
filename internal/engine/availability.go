package engine

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/logs"
)

// When each device answered (design/availability.md): followed as the sessions read, written
// now and then, and worked out when somebody asks.

const (
	// reachKept is how often what was seen is written: what a power cut loses.
	reachKept = 2 * time.Minute
	// reachRetry is the pause after the past could not be gone through.
	reachRetry = time.Minute
)

type reach struct {
	availability.Tracker
	// writing has what is taken to be written and what is deleted one after the other.
	writing sync.Mutex
	working sync.WaitGroup
}

// followReach writes what is seen, and goes through the readings from before it was kept.
func (eng *Engine) followReach() {
	eng.reach.working.Go(func() {
		for eng.pause(reachKept) {
			eng.keepReach()
		}
	})
	eng.reach.working.Go(func() {
		for again := true; again; again = eng.pause(reachRetry) {
			ids, err := eng.storage.PastReach()
			for _, id := range ids {
				if err == nil {
					err = eng.storage.FillReach(id, eng.open)
				}
			}
			if err == nil || !eng.open() {
				return
			}
			logs.Warnf("when the devices answered cannot be read from the past readings: %v", err)
		}
	})
}

// pause waits, and says whether the engine is open still.
func (eng *Engine) pause(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-eng.closing:
		return false
	case <-t.C:
		return true
	}
}

func (eng *Engine) open() bool {
	select {
	case <-eng.closing:
		return false
	default:
		return true
	}
}

func (eng *Engine) keepReach() {
	eng.reach.writing.Lock()
	defer eng.reach.writing.Unlock()
	seen := eng.reach.Take()
	if len(seen) == 0 {
		return
	}
	if err := eng.storage.SaveReach(seen); err != nil {
		eng.reach.Back(seen)
		logs.Warnf("when the devices answered could not be written, and will be: %v", err)
	}
}

// endReach writes what was seen, once nothing reads any more.
func (eng *Engine) endReach() {
	eng.reach.working.Wait()
	eng.reach.Stop("", time.Now().UnixMilli(), availability.Off)
	if eng.storage != nil {
		eng.keepReach()
	}
}

// forgetSession deletes a session with its readings and what it found of its devices.
func (eng *Engine) forgetSession(id string) error {
	eng.reach.writing.Lock()
	defer eng.reach.writing.Unlock()
	if err := eng.storage.DeleteSession(id); err != nil {
		return err
	}
	eng.reach.Forget(id)
	return nil
}

// MonitorAvailability is how much of a time some devices answered, those there is anything to
// say of when it names none.
func (eng *Engine) MonitorAvailability(q availability.Query) (availability.Answer, error) {
	out := availability.Answer{Devices: []availability.Device{}}
	if err := q.Check(); err != nil {
		return out, err
	}
	if eng.storage == nil {
		return out, fmt.Errorf("storage not initialized")
	}
	now := time.Now()
	out.Now = now.UnixMilli()
	from := q.Edges[0]
	seen, err := eng.storage.ReachSince(from, q.Targets)
	if err != nil {
		return out, err
	}
	seen = eng.reach.Over(seen, func(target string) bool { return q.Targets == nil || slices.Contains(q.Targets, target) })
	runs, err := eng.storage.RunsSince(time.UnixMilli(from))
	if err != nil {
		return out, err
	}
	past, err := eng.storage.PastReach()
	if err != nil {
		return out, err
	}
	out.Filling = len(past) > 0

	of := map[string][]availability.Stretch{}
	for _, t := range q.Targets {
		of[t] = nil
	}
	for _, s := range seen {
		of[s.Target] = append(of[s.Target], s)
	}
	for target, found := range of {
		first := int64(0)
		if q.Listed {
			last, began, err := eng.storage.ReachBefore(target, from)
			if err != nil {
				return out, err
			}
			found, first = append(found, last...), began
			for _, s := range found {
				if first == 0 || s.From < first {
					first = s.From // not written yet
				}
			}
			if first == 0 {
				first = out.Now
			}
		}
		d := availability.Work(target, found, runs, q, out.Now, first)
		if q.Listed {
			if err := eng.whatSaid(&d); err != nil {
				return out, err
			}
		}
		out.Devices = append(out.Devices, d)
	}
	slices.SortFunc(out.Devices, func(a, b availability.Device) int {
		if a.Target < b.Target {
			return -1
		}
		return 1
	})
	return out, nil
}

// whatSaid finds the event that said each outage, and the incident it is in.
func (eng *Engine) whatSaid(d *availability.Device) error {
	var oldest int64
	for _, l := range d.Listed {
		if l.Kind == availability.Down && (oldest == 0 || l.From < oldest) {
			oldest = l.From
		}
	}
	if oldest == 0 {
		return nil
	}
	said, err := eng.storage.UnansweredSince(d.Target, time.UnixMilli(oldest).Add(-time.Second))
	if err != nil {
		return err
	}
	for i := range d.Listed {
		l := &d.Listed[i]
		if l.Kind != availability.Down {
			continue
		}
		for _, e := range said {
			at := e.At.UnixMilli()
			if at < l.From-1000 || at > l.To {
				continue
			}
			if l.Event == "" {
				l.Event = e.Event
			}
			if l.Incident == 0 {
				l.Incident = e.Incident
			}
		}
	}
	return nil
}
