package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/again"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/timewatch"
)

// timeWatch asks the time servers of the network the time, again and again, and journals
// one that stops giving it and a clock that is too far from theirs (pkg/timewatch,
// design/clocks.md). The clock is that of the computer the engine runs on: it is the one
// that dates the events. Nothing puts it right.
type timeWatch struct {
	eng   *Engine
	again *again.Loop
	// ask asks one server.
	ask func(ctx context.Context, server string) timewatch.Answer

	mu    sync.Mutex
	state timewatch.State
	// keeping has the state written one time after another, the latest last.
	keeping sync.Mutex
}

// timeValue is the state among the values of the database (database.Values): it goes
// wherever the journal goes, which has the alerts that are not over.
const timeValue = "time watch"

// eventTime says how the time stands, after each round.
const eventTime = "monitor:time"

const (
	maxTimeServers = 16
	minTimeEvery   = time.Minute
	maxTimeEvery   = 24 * time.Hour
	// askTimeWithin bounds a round, whatever a name takes to be found.
	askTimeWithin = 30 * time.Second
)

func newTimeWatch(eng *Engine) *timeWatch {
	w := &timeWatch{eng: eng, ask: askTime}
	w.again = again.New(w.round, func() {
		w.mu.Lock()
		w.state.Doubt()
		w.mu.Unlock()
	})
	return w
}

// load takes the state the last run left.
func (w *timeWatch) load() {
	values, err := w.eng.db.Values()
	var kept string
	if err == nil {
		kept, err = values.Get(timeValue)
	}
	if err == nil && kept != "" {
		w.mu.Lock()
		defer w.mu.Unlock()
		if err = json.Unmarshal([]byte(kept), &w.state); err == nil {
			w.state.Doubt()
		} else {
			w.state = timewatch.State{}
		}
	}
	if err != nil {
		logs.Warnf("what is watched of the time cannot be read: %v", err)
	}
}

func (w *timeWatch) keep() error {
	w.keeping.Lock()
	defer w.keeping.Unlock()
	kept := ""
	if s := w.now(); s.On() {
		b, err := json.Marshal(s)
		if err != nil {
			return err
		}
		kept = string(b)
	}
	return w.eng.db.ItsValues().Set(timeValue, kept)
}

// now is the state as it stands, which is nobody else's.
func (w *timeWatch) now() timewatch.State {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.state
	s.Servers, s.Watched = slices.Clone(s.Servers), slices.Clone(s.Watched)
	return s
}

// round asks every server at once and says when they are to be asked again. All of them,
// each time: one that is only there for when another fails would be found dead that day.
func (w *timeWatch) round(ctx context.Context) time.Duration {
	c := w.now().Config
	if !c.On() {
		return 0
	}
	got := make([]timewatch.Answer, len(c.Servers))
	within, done := context.WithTimeout(ctx, askTimeWithin)
	defer done()
	var all sync.WaitGroup
	for i, server := range c.Servers {
		all.Go(func() { got[i] = w.ask(within, server) })
	}
	all.Wait()
	if ctx.Err() != nil {
		return 0
	}

	w.mu.Lock()
	if !w.state.Same(c) {
		w.mu.Unlock()
		return 0 // something else is watched since, and is about to be asked
	}
	changes := w.state.Round(time.Now(), got, generateEventCorrID)
	due := w.state.Due
	w.mu.Unlock()
	w.tell(changes)
	return max(time.Until(due), time.Second)
}

// tell journals what changed, keeps the state and shows it.
func (w *timeWatch) tell(changes []timewatch.Change) {
	computer, err := os.Hostname()
	if err != nil {
		computer = "this computer"
	}
	for _, c := range changes {
		w.eng.Journal(timeEvent(c, computer, w.now().Servers))
	}
	if err := w.keep(); err != nil {
		logs.Warnf("how the time stands could not be kept: %v", err)
	}
	w.eng.emit(eventTime, w.now())
}

// askTime asks a server the time, once more than it takes: the first question is often the
// one that finds the way.
func askTime(ctx context.Context, server string) timewatch.Answer {
	rep, err := ntp.Analyse(ctx, ntp.Request{Server: server, Readings: 1, Quick: true}, nil)
	if err != nil {
		return timewatch.Answer{Why: timewatch.Unknown}
	}
	best := rep.Best()
	if best == nil {
		for _, e := range slices.Concat(rep.Readings, rep.Versions) {
			switch {
			case e.Why != "":
				return timewatch.Answer{Why: e.Why}
			case e.Answer != nil && e.Answer.Kiss() != "":
				return timewatch.Answer{Why: timewatch.Kiss}
			}
		}
		return timewatch.Answer{Why: ntp.Silent}
	}
	a := timewatch.Answer{Offset: best.Offset, Within: best.Delay / 2, Stratum: int(best.Answer.Stratum)}
	if !best.Answer.Set() {
		a.Why = timewatch.Unset
	}
	return a
}

// timeEvent is what the journal has of a change: the title in the window's language, by its
// key, and the summary in English, which is what is sent.
func timeEvent(c timewatch.Change, computer string, servers []string) events.Event {
	e := events.Event{Category: events.CategorySystem, State: events.StateOpen, Source: c.Server, CorrID: c.Corr, DedupKey: "time|" + c.Server}
	apart := apartText(c.Offset)
	params := map[string]any{"startedAt": c.Since.UTC().Format(time.RFC3339)}
	say := func(kind string, severity events.Severity, key, summary string) {
		if e.Kind, e.Severity = kind, severity.String(); key == "" {
			key = "kind." + kind
		}
		e.TitleKey, e.Summary = "events."+key, summary
	}
	over := func(kind, key, summary string) {
		now := time.Now()
		e.State = events.StateResolved
		params["endedAt"] = now.UTC().Format(time.RFC3339)
		params["durationSeconds"] = int(max(now.Sub(c.Since), 0).Seconds())
		say(kind, events.SevInfo, key, summary)
	}
	if c.Server != "" {
		params["server"] = c.Server
	}
	switch c.What {
	case timewatch.Lost:
		params["reason"] = c.Why
		switch c.Why {
		case timewatch.Unset:
			say(events.KindSystemTimeLost, events.SevWarning, "timeUnset", "Time server "+c.Server+" says that it is not synchronised itself")
		case timewatch.Unknown:
			say(events.KindSystemTimeLost, events.SevWarning, "timeUnknown", "Time server "+c.Server+" cannot be asked: its name has no address")
		case timewatch.Kiss:
			say(events.KindSystemTimeLost, events.SevWarning, "timeKiss", "Time server "+c.Server+" refuses to give the time")
		case timewatch.Astray:
			params["apart"] = apart
			say(events.KindSystemTimeLost, events.SevWarning, "timeAstray", "Time server "+c.Server+" gives another time than the others: it is "+apart+" from this computer")
		default:
			say(events.KindSystemTimeLost, events.SevWarning, "", "Time server "+c.Server+" does not answer")
		}
	case timewatch.Back:
		over(events.KindSystemTimeBack, "", "Time server "+c.Server+" gives the time again")
	case timewatch.NoneLeft:
		e.DedupKey = "time|"
		params["servers"] = strings.Join(servers, ", ")
		say(events.KindSystemTimeLost, events.SevMajor, "timeNone", "No time server gives the time any more ("+strings.Join(servers, ", ")+"): the clock of "+computer+" is not checked")
	case timewatch.SomeAgain:
		e.DedupKey, e.Source = "time|", ""
		over(events.KindSystemTimeBack, "timeAgain", "The clock of "+computer+" is checked again: "+c.Server+" gives the time")
	case timewatch.ClockOff:
		e.DedupKey, e.Source = "clock|", ""
		params["apart"] = apart
		if c.Offset < 0 {
			say(events.KindSystemClockOff, events.SevMajor, "clockAhead", "The clock of "+computer+" is "+apart+" ahead of "+c.Server)
		} else {
			say(events.KindSystemClockOff, events.SevMajor, "", "The clock of "+computer+" is "+apart+" behind "+c.Server)
		}
	case timewatch.ClockSet:
		e.DedupKey, e.Source = "clock|", ""
		over(events.KindSystemClockSet, "", "The clock of "+computer+" is right again, compared with "+c.Server)
	case timewatch.Unwatched:
		if c.Server == "" {
			over(events.KindSystemTimeBack, "timeUnwatchedAll", "The clock of "+computer+" is no longer checked")
		} else {
			over(events.KindSystemTimeBack, "timeUnwatched", "The time is no longer checked with "+c.Server)
		}
	}
	params["computer"] = computer
	e.Params = params
	return e
}

// apartText is a difference as every language reads it.
func apartText(d time.Duration) string {
	switch d = d.Abs(); {
	case d < time.Minute:
		return fmt.Sprintf("%.1f s", d.Seconds())
	case d < time.Hour:
		d = d.Round(time.Second)
		return fmt.Sprintf("%d min %02d s", int(d.Minutes()), int(d.Seconds())%60)
	default:
		d = d.Round(time.Minute)
		return fmt.Sprintf("%d h %02d min", int(d.Hours()), int(d.Minutes())%60)
	}
}

// SetTimeWatch has these servers asked the time from now on, and none when there is none.
func (eng *Engine) SetTimeWatch(c timewatch.Config) error {
	w := eng.timeWatch
	if w == nil {
		return errors.New("the monitoring database is not open")
	}
	if c.On() {
		if len(c.Servers) > maxTimeServers {
			return fmt.Errorf("%d time servers, of %d at most", len(c.Servers), maxTimeServers)
		}
		if c.Every < minTimeEvery || c.Every > maxTimeEvery || c.Most <= 0 {
			return fmt.Errorf("time servers are asked every minute at most and once a day at least, not every %v", c.Every)
		}
	} else {
		c = timewatch.Config{}
	}
	w.mu.Lock()
	if w.state.Same(c) {
		w.mu.Unlock()
		return nil
	}
	changes := w.state.Watch(c)
	w.mu.Unlock()
	w.tell(changes)
	w.again.Now()
	return nil
}

// TimeWatch is what is watched of the time, and how it stood the last time.
func (eng *Engine) TimeWatch() (timewatch.State, error) {
	if eng.timeWatch == nil {
		return timewatch.State{}, errors.New("the monitoring database is not open")
	}
	return eng.timeWatch.now(), nil
}
