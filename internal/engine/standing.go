package engine

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// MonitorStanding is what is in alert now, and the devices that do not answer.
func (eng *Engine) MonitorStanding() ([]monitor.Standing, error) {
	if eng.evaluator == nil {
		return nil, nil
	}
	return eng.evaluator.Standing(), nil
}

// MonitorSetLimits gives some readings of a session limits of their own, in the place of
// those of the model it follows, or, for one that is nil, those of the model again. What
// is polled does not change, and neither does the history.
func (eng *Engine) MonitorSetLimits(sessionID string, limits map[string]*storage.Thresholds) (storage.Session, error) {
	return eng.reshape(sessionID, func(s *storage.Session) error {
		var of map[string]*storage.Thresholds
		if s.Preset != nil {
			of = BandsOf(s.Preset.Widgets)
		}
		is := maps.Clone(s.Thresholds)
		if is == nil {
			is = map[string]*storage.Thresholds{}
		}
		for reading, limit := range limits {
			if !reads(*s, reading) {
				return fmt.Errorf("this session does not read %s: %w", reading, ErrGone)
			}
			if limit == nil {
				if delete(is, reading); of[reading] != nil {
					is[reading] = of[reading]
				}
				continue
			}
			for _, bound := range []*float64{limit.Min, limit.Max} {
				if bound != nil && (math.IsNaN(*bound) || math.IsInf(*bound, 0)) {
					return errors.New("a limit is a number")
				}
			}
			if limit.Min != nil && limit.Max != nil && *limit.Min > *limit.Max {
				return errors.New("the lower limit is above the higher one")
			}
			own := *limit
			own.ForSeconds, own.Own = max(own.ForSeconds, 0), s.Preset != nil
			is[reading] = &own
		}
		s.Thresholds = is
		return nil
	})
}

// MonitorForget has a session that somebody made by hand no longer read some of what it
// does. Its last reading is not one of them: a session is deleted.
func (eng *Engine) MonitorForget(sessionID string, readings []string) (storage.Session, error) {
	return eng.reshape(sessionID, func(s *storage.Session) error {
		if s.Drawn() {
			return errors.New("what this session reads is its model's to say")
		}
		gone := func(reading string) bool { return slices.Contains(readings, strings.TrimPrefix(reading, ".")) }
		var oids []string
		for _, oid := range strings.Split(s.OID, ",") {
			if oid = strings.TrimSpace(oid); oid != "" && !gone(oid) {
				oids = append(oids, oid)
			}
		}
		s.Calcs = slices.DeleteFunc(slices.Clone(s.Calcs), func(c calc.Value) bool { return gone(c.Key) })
		if len(oids)+len(s.Calcs) == 0 {
			return errors.New("nothing would be left to read: delete the session")
		}
		s.OID = strings.Join(oids, ",")
		if s.Preset != nil {
			p := *s.Preset
			p.Widgets = preset.Without(p.Widgets, gone)
			p.Rev++
			s.Preset = &p
		}
		s.Thresholds = maps.Clone(s.Thresholds)
		maps.DeleteFunc(s.Thresholds, func(reading string, _ *storage.Thresholds) bool { return gone(reading) })
		return nil
	})
}

// reshape writes a session as do has changed it, and has what polls it follow without
// being restarted.
func (eng *Engine) reshape(sessionID string, do func(*storage.Session) error) (storage.Session, error) {
	if eng.storage == nil {
		return storage.Session{}, fmt.Errorf("storage not initialized")
	}
	eng.boards.Lock()
	defer eng.boards.Unlock()
	was, err := eng.findSession(sessionID)
	if err != nil {
		return storage.Session{}, err
	}
	is := was
	if err := do(&is); err != nil {
		return storage.Session{}, err
	}
	return eng.rewrite(was, is)
}

// rewrite puts a session in the place of what it was, for the database and for the poll
// clock. The caller holds eng.boards.
func (eng *Engine) rewrite(was, is storage.Session) (storage.Session, error) {
	if err := eng.storage.UpdateSessionBoard(is); err != nil {
		return storage.Session{}, err
	}
	spec := eng.specFor(is)
	same := was.Name == is.Name && was.OID == is.OID && was.IntervalMs == is.IntervalMs && slices.Equal(was.Calcs, is.Calcs)
	switch {
	case eng.scheduler != nil && same:
		eng.scheduler.SetThresholds(is.ID, spec.Thresholds) // no round early for a limit moved
	case eng.scheduler == nil || !eng.scheduler.Change(spec):
		eng.unwatch(eng.specFor(was), spec) // stopped, with an incident open perhaps
	}
	eng.sessionsChanged() // another window on the same service draws it too
	return eng.findSession(is.ID)
}

// reads says whether a session reads something, an OID or a computed value's key.
func reads(s storage.Session, reading string) bool {
	if slices.ContainsFunc(s.Calcs, func(c calc.Value) bool { return c.Key == reading }) {
		return true
	}
	return slices.ContainsFunc(strings.Split(s.OID, ","), func(oid string) bool {
		return strings.TrimPrefix(strings.TrimSpace(oid), ".") == strings.TrimPrefix(reading, ".")
	})
}

// limitsOf are the limits of a session whose widgets are these from now on: theirs, and
// those that were given to a reading of this device that it still takes. arranged says that
// somebody changed the widgets of a model: a limit that is no longer what it was is one of
// their own, which the model leaves as it is from then on.
func limitsOf(was storage.Session, widgets []preset.Widget, arranged bool) map[string]*storage.Thresholds {
	is := BandsOf(widgets)
	if arranged {
		before := BandsOf(was.Preset.Widgets)
		for _, w := range widgets {
			for _, reading := range preset.ReadBy(w) {
				set, had := is[reading], before[reading]
				if sameBand(set, had) || !reads(was, reading) {
					continue
				}
				own := storage.Thresholds{}
				if set != nil {
					own = *set
				}
				if own.Own = true; is == nil {
					is = map[string]*storage.Thresholds{}
				}
				is[reading] = &own
			}
		}
	}
	var still map[string]bool
	for reading, limit := range was.Thresholds {
		if limit == nil || !limit.Own {
			continue
		}
		if still == nil {
			still = map[string]bool{}
			for _, w := range widgets {
				for _, r := range preset.ReadBy(w) {
					still[strings.TrimPrefix(r, ".")] = true
				}
			}
		}
		if now := is[reading]; now != nil && now.Own {
			continue // changed again
		}
		if still[strings.TrimPrefix(reading, ".")] {
			if is == nil {
				is = map[string]*storage.Thresholds{}
			}
			is[reading] = limit
		}
	}
	return is
}

// sameBand says that two limits hold a reading to the same. What a state is called is no
// part of it: a dashboard is saved in the words of the window it was arranged in.
func sameBand(a, b *storage.Thresholds) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.Is, y.Is = nil, nil
	return reflect.DeepEqual(x, y) && slices.Equal(slices.Sorted(maps.Keys(a.Is)), slices.Sorted(maps.Keys(b.Is)))
}
