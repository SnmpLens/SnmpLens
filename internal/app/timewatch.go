package app

import (
	"errors"
	"fmt"
	"time"

	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/timewatch"
)

// TimeWatch says whether the time servers of the network (References) are asked the time
// regularly by whoever supervises, how often, and how far its clock may be from theirs. It
// is not a part of References: a version from before writes those back whole.
type TimeWatch struct {
	On    bool `json:"on,omitempty"`
	Every int  `json:"every,omitempty"` // minutes
	Most  int  `json:"most,omitempty"`  // seconds
}

var (
	TimeEveryLimit = Limit{1, 1440}
	TimeMostLimit  = Limit{1, 3600}

	timeWatchDefaults = TimeWatch{Every: 5, Most: 5}
)

func (w TimeWatch) check() error {
	if !TimeEveryLimit.holds(w.Every) || !TimeMostLimit.holds(w.Most) {
		return fmt.Errorf("time servers cannot be asked every %d minutes for a clock within %d seconds", w.Every, w.Most)
	}
	return nil
}

// timeWatchOf is the document's, a number nobody could have written here being the usual
// one.
func timeWatchOf(d settingsDoc) TimeWatch {
	w := timeWatchDefaults
	field(d, &w, "timeWatch")
	if !TimeEveryLimit.holds(w.Every) {
		w.Every = timeWatchDefaults.Every
	}
	if !TimeMostLimit.holds(w.Most) {
		w.Most = timeWatchDefaults.Most
	}
	return w
}

// of is what the supervision is asked for.
func (w TimeWatch) of(r References) timewatch.Config {
	if !w.On {
		return timewatch.Config{}
	}
	return timewatch.Config{Servers: r.TimeServers(), Every: time.Duration(w.Every) * time.Minute, Most: time.Duration(w.Most) * time.Second}
}

// followTime has the supervision this window drives watch the time as the settings say:
// anew when it is not the one it was, and otherwise when what they say of it changed. The
// supervision keeps it, for when there is no window.
//
// A service may have been told by another account of this computer: one whose settings say
// nothing of it takes nothing away by merely opening.
func (a *App) followTime(anew bool) {
	if a.host == nil || a.team != nil {
		return // a server follows its own settings
	}
	a.timeMu.Lock()
	defer a.timeMu.Unlock()
	d, err := a.readSettings()
	if err != nil {
		return // what they say is not known, which is not nothing
	}
	c := timeWatchOf(d).of(referencesOf(d))
	if !anew && a.timeTold.Same(c) {
		return
	}
	if _, said := d["timeWatch"]; said || !a.drivingService() {
		if err := a.host.SetTimeWatch(c); err != nil {
			logs.Warnf("the time servers of the settings are not watched: %v", err)
			return
		}
	}
	a.timeTold = c
}

// TimeWatch is what is watched of the time by whoever supervises, and how it stands.
func (l *Lifecycle) TimeWatch() (timewatch.State, error) {
	if l.a.host == nil || l.a.beside() {
		return timewatch.State{}, errors.New("nothing is supervised here")
	}
	return l.a.host.TimeWatch()
}
