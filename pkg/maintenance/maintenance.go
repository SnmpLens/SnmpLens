// Package maintenance is the planned work during which the alerts of some devices do not
// leave: which devices, why, and when, once or again and again. It is given the time and
// reads no clock, and it asks nothing of anybody (design/maintenance.md).
package maintenance

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/events"
)

// How a window comes again.
const (
	Once    = ""
	Daily   = "daily"
	Weekly  = "weekly"
	Monthly = "monthly"
)

// Agains are all of them, in the order they are offered in.
var Agains = []string{Once, Daily, Weekly, Monthly}

// Device is one a window is about.
type Device struct {
	// Address is the target's, as the list of targets has it.
	Address string `json:"address"`
	// Name is what it was called when the window was last kept: it stays when the target
	// goes.
	Name string `json:"name,omitempty"`
	// Senders are the addresses its notifications come from, those that are no other
	// target's.
	Senders []string `json:"senders,omitempty"`
	// Why is what it is in the window for: nothing is said of one that is worked on, which is
	// the first meaning of a device here, and Cut is one that the others cut off.
	Why string `json:"why,omitempty"`
}

// Cut is a device nobody works on, and that is out of reach while others are stopped
// (design/outage.md).
const Cut = "cut"

// Near is a device that stays, and the ports of it whose cable leads to one that is worked on:
// they will be down.
type Near struct {
	Address string   `json:"address"`
	Name    string   `json:"name,omitempty"`
	Senders []string `json:"senders,omitempty"`
	// Ports are their ifIndex.
	Ports []int `json:"ports"`
}

// Sends says that an event is of this device: by the address it is a target by, or for a trap
// by one of those it sends from.
func (d Device) Sends(e events.Event) bool { return sends(d.Address, d.Senders, e) }

func sends(address string, senders []string, e events.Event) bool {
	return e.Source == address || e.Category == events.CategoryTrap && slices.Contains(senders, e.Source)
}

// Takes says that an event of the device is to be expected meanwhile: any of one that is
// worked on, and of one that is cut off, that it does not answer, or does again.
func (d Device) Takes(e events.Event) bool {
	return d.Sends(e) && (d.Why != Cut || e.Category == events.CategoryReachability ||
		e.Kind == events.KindSystemTimeLost || e.Kind == events.KindSystemTimeBack)
}

// Takes says that an event is about one of these ports: its link, or a reading of it.
func (n Near) Takes(e events.Event) bool {
	if !sends(n.Address, n.Senders, e) {
		return false
	}
	port, ok := portOf(e)
	return ok && slices.Contains(n.Ports, port)
}

// The objects of a port: linkDown and linkUp name theirs, and a reading is of one by its
// place in ifTable or ifXTable.
const (
	linkDown = "1.3.6.1.6.3.1.1.5.3"
	linkUp   = "1.3.6.1.6.3.1.1.5.4"
	ifEntry  = "1.3.6.1.2.1.2.2.1."
	ifXEntry = "1.3.6.1.2.1.31.1.1.1."
)

// portOf is the ifIndex of the port an event is about, when it is about one.
func portOf(e events.Event) (int, bool) {
	oid := strings.TrimPrefix(e.OID, ".")
	index := ""
	switch e.Category {
	case events.CategoryTrap:
		if oid == linkDown || oid == linkUp {
			index = fmt.Sprint(e.Params["ifIndex"])
		}
	case events.CategoryThreshold:
		rest, ok := strings.CutPrefix(oid, ifEntry)
		if !ok {
			rest, _ = strings.CutPrefix(oid, ifXEntry)
		}
		if _, after, ok := strings.Cut(rest, "."); ok && rest != oid {
			index = after
		}
	}
	n, err := strconv.Atoi(index)
	return n, err == nil && n > 0
}

// whose is the address of the device an event is of, among those of a maintenance that are to
// say such a thing.
func whose(devices []Device, near []Near, e events.Event) (address string, ok bool) {
	for _, d := range devices {
		if d.Takes(e) {
			return d.Address, true
		}
	}
	for _, n := range near {
		if n.Takes(e) {
			return n.Address, true
		}
	}
	return "", false
}

// Takes says that an event is to be expected during it, and of which device it is.
func (r Run) Takes(e events.Event) (address string, ok bool) { return whose(r.Devices, r.Near, e) }

// Worked are the addresses of those that are worked on.
func Worked(devices []Device) (out []string) {
	for _, d := range devices {
		if d.Why != Cut {
			out = append(out, d.Address)
		}
	}
	return out
}

// Window is some work that is planned.
type Window struct {
	Number int64  `json:"number"`
	Reason string `json:"reason"`
	// Devices are those whose alerts do not leave, and Near those that stay and have a port
	// whose alerts do not either.
	Devices []Device `json:"devices"`
	Near    []Near   `json:"near,omitempty"`
	// Start and End are the first time. One that comes again keeps the hours they are on
	// the clocks of its zone.
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Again string    `json:"again,omitempty"`
	// Days are those of the week, 1 for Monday to 7 for Sunday, for one that is weekly.
	Days []int `json:"days,omitempty"`
	// Last is the last day of each month, in the place of the day Start is.
	Last bool `json:"last,omitempty"`
	// Zone is an IANA name, and "" the computer's that supervises.
	Zone string `json:"zone,omitempty"`
	// Off is one that does not come any more until it is switched on again.
	Off    bool      `json:"off,omitempty"`
	By     string    `json:"by,omitempty"`
	MadeAt time.Time `json:"madeAt"`
	// Rev counts the times it was kept: one kept over another than the last is refused.
	Rev int `json:"rev"`
}

// Run is a time a window is, or was.
type Run struct {
	Window int64 `json:"window"`
	// Start is when it began as planned, and with Window what names it.
	Start time.Time `json:"start"`
	// End is when it ends, or ended; Planned what it was to be at first.
	End     time.Time `json:"end"`
	Planned time.Time `json:"planned"`
	Over    bool      `json:"over,omitempty"`
	Reason  string    `json:"reason"`
	Devices []Device  `json:"devices"`
	Near    []Near    `json:"near,omitempty"`
	By      string    `json:"by,omitempty"`
	// MovedBy is who ended it, or had it last longer.
	MovedBy string `json:"movedBy,omitempty"`
	// Held is how many alerts were not sent.
	Held int `json:"held"`
	// Left is what had begun during it and was not over at its end, the first of them, and
	// More how many others. For one in progress it is what is not over now, when it is asked
	// for.
	Left []events.Event `json:"left,omitempty"`
	More int            `json:"more,omitempty"`
	// Others is how many of its devices whoever asks does not see.
	Others int `json:"others,omitempty"`
}

// Key is what names it.
func (r Run) Key() Key { return Key{r.Window, r.Start} }

// Key names a time a window is.
type Key struct {
	Window int64     `json:"window"`
	Start  time.Time `json:"start"`
}

// Moved says that it does not end when it was to.
func (r Run) Moved() bool { return !r.End.Equal(r.Planned) }

// Has says that a moment is in it.
func (r Run) Has(at time.Time) bool { return !at.Before(r.Start) && at.Before(r.End) }

const (
	// MostWindows is how many there may be that are not over, and MostDevices how many
	// devices one may have.
	MostWindows = 500
	MostDevices = 5000
	// Longest is how long one may be at a time.
	Longest = 31 * 24 * time.Hour
	// MaxReason is how long a reason may be.
	MaxReason = 200
	// Grace is how long ago one may begin: a form takes a moment to be sent.
	Grace = 5 * time.Minute
)

// refusal is why something is not done, by a name a window has words for.
type refusal struct{ code, text string }

func (r *refusal) Error() string     { return r.text }
func (r *refusal) ErrorCode() string { return r.code }

// Why a maintenance is not planned, or not changed.
var (
	ErrNoReason = &refusal{"maintenanceReason", "a maintenance needs a reason"}
	ErrNoDevice = &refusal{"maintenanceDevice", "a maintenance needs at least one device"}
	ErrTooMany  = &refusal{"maintenanceMany", "there are too many of them"}
	ErrEnds     = &refusal{"maintenanceEnds", "a maintenance ends after it begins, and after now"}
	ErrTooLong  = &refusal{"maintenanceLong", "a maintenance is at most 31 days long"}
	ErrADay     = &refusal{"maintenanceADay", "a maintenance that comes again is less than a day long"}
	ErrPast     = &refusal{"maintenancePast", "a maintenance cannot begin in the past"}
	ErrNoDay    = &refusal{"maintenanceNoDay", "a weekly maintenance needs a day of the week"}
	ErrZone     = &refusal{"maintenanceZone", "this time zone is not known here"}
	ErrAgain    = &refusal{"maintenanceAgain", "this is no way to come again"}
	ErrNotNow   = &refusal{"maintenanceNotNow", "this maintenance is not in progress"}
	ErrBegun    = &refusal{"maintenanceBegun", "a maintenance that has begun is ended, and not deleted"}
	ErrRunning  = &refusal{"maintenanceRunning", "a maintenance in progress keeps its hours: end it, or have it last longer"}
	// What several people do to one, under the names every such refusal goes by
	// (pkg/incidents).
	ErrGone      = &refusal{"gone", "somebody has deleted this maintenance since it was opened"}
	ErrOvertaken = &refusal{"overtaken", "somebody has changed this maintenance since it was opened"}
)

// Check gives the window as it is kept, or why it cannot be. Whether it begins in the past
// is Begins's to say: one that is changed may have begun.
func (w Window) Check() (Window, error) {
	w.Reason = strings.Join(strings.Fields(w.Reason), " ")
	if r := []rune(w.Reason); len(r) > MaxReason {
		w.Reason = string(r[:MaxReason])
	}
	w.Devices = slices.Clone(w.Devices)
	// One that is there twice is worked on, if it is so once.
	slices.SortStableFunc(w.Devices, func(a, b Device) int {
		return cmp.Or(strings.Compare(a.Address, b.Address), strings.Compare(a.Why, b.Why))
	})
	w.Devices = slices.CompactFunc(w.Devices, func(a, b Device) bool { return a.Address == b.Address })
	w.Devices = slices.DeleteFunc(w.Devices, func(d Device) bool { return d.Address == "" })
	w.Days = slices.Compact(slices.Sorted(slices.Values(w.Days)))
	if w.Again != Weekly {
		w.Days = nil
	}
	w.Last = w.Last && w.Again == Monthly
	w.Start, w.End = w.Start.UTC().Truncate(time.Second), w.End.UTC().Truncate(time.Second)
	switch {
	case w.Reason == "":
		return w, ErrNoReason
	case len(Worked(w.Devices)) == 0:
		return w, ErrNoDevice
	case len(w.Devices) > MostDevices:
		return w, ErrTooMany
	case !slices.Contains(Agains, w.Again):
		return w, ErrAgain
	case !w.End.After(w.Start):
		return w, ErrEnds
	case w.End.Sub(w.Start) > Longest:
		return w, ErrTooLong
	case w.Again != Once && w.End.Sub(w.Start) >= 24*time.Hour:
		return w, ErrADay
	case w.Again == Weekly && (len(w.Days) == 0 || w.Days[0] < 1 || w.Days[len(w.Days)-1] > 7):
		return w, ErrNoDay
	}
	if _, err := time.LoadLocation(w.Zone); w.Zone != "" && err != nil {
		return w, ErrZone
	}
	return w, nil
}

// Same says that two are the same work at the same hours, whatever they are called.
func (w Window) Same(o Window) bool {
	return w.Start.Equal(o.Start) && w.End.Equal(o.End) && w.Again == o.Again && w.Last == o.Last && w.Zone == o.Zone && slices.Equal(w.Days, o.Days)
}

// Filter narrows what is asked of them.
type Filter struct {
	// Devices keeps those that are about one of these addresses, nil for all.
	Devices []string `json:"devices,omitempty"`
	// Before is the last one had, for the ones after it of those that are over.
	Before Key `json:"before,omitzero"`
	// Limit is how many of those that are over are given.
	Limit int `json:"limit,omitempty"`
	// Left asks what is not over of the alerts of one that is in progress, by its number.
	Left int64 `json:"left,omitempty"`
}

// Page is what there is of them.
type Page struct {
	// Now are the runs in progress, the first to end first.
	Now []Run `json:"now"`
	// Windows are those that are not over, one in progress and one switched off included.
	Windows []Listed `json:"windows"`
	// Past are the runs that are over, the last begun first, and More says that there are
	// others.
	Past []Run `json:"past"`
	More bool  `json:"more"`
	// Total is how many are over.
	Total int `json:"total"`
}

// Listed is a window with when it comes next.
type Listed struct {
	Window
	// Next is zero for one that does not come any more: it is off, or its only time is now.
	Next Span `json:"next,omitzero"`
	// Others is how many of its devices whoever asks does not see.
	Others int `json:"others,omitempty"`
}
