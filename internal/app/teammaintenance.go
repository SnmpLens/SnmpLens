package app

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/storage"
)

// The maintenances (design/maintenance.md). Whoever is held to some groups of targets sees
// those that are about a device of theirs, plans some for their devices and no other, and
// changes those that are of nobody else's.

// --- The server's side ---

func (x *Answerer) MaintenanceQuery(f maintenance.Filter) (maintenance.Page, error) {
	s := x.scope()
	if s == nil {
		return x.Host.MaintenanceQuery(f)
	}
	if theirs := s.list; f.Devices == nil {
		f.Devices = append([]string{}, theirs...)
	} else {
		f.Devices = append([]string{}, only(f.Devices, func(a string) bool { return s.targets[a] })...)
	}
	page, err := x.Host.MaintenanceQuery(f)
	if err != nil {
		return page, err
	}
	cutTo(&page, func(address string) bool { return s.targets[address] })
	return page, nil
}

// cutTo keeps of a page the devices somebody sees, and says how many others there are. The
// page came out of the database for this question alone.
func cutTo(page *maintenance.Page, sees func(address string) bool) {
	theirs := func(devices []maintenance.Device) ([]maintenance.Device, int) {
		all := len(devices)
		devices = slices.DeleteFunc(devices, func(d maintenance.Device) bool { return !sees(d.Address) })
		return devices, all - len(devices)
	}
	beside := func(near []maintenance.Near) []maintenance.Near {
		return slices.DeleteFunc(near, func(n maintenance.Near) bool { return !sees(n.Address) })
	}
	for i := range page.Windows {
		w, others := &page.Windows[i], 0
		w.Devices, others = theirs(w.Devices)
		w.Near = beside(w.Near)
		w.Others += others
	}
	for _, runs := range [][]maintenance.Run{page.Now, page.Past} {
		for i := range runs {
			r, others := &runs[i], 0
			near := len(r.Near)
			r.Near = beside(r.Near)
			if r.Devices, others = theirs(r.Devices); others == 0 && len(r.Near) == near {
				continue
			}
			r.Others += others
			r.Left = slices.DeleteFunc(r.Left, func(e events.Event) bool {
				_, its := r.Takes(e)
				return !its
			})
			r.More = 0 // nobody knows of whose devices those are
		}
	}
}

// theirMaintenance says that somebody may change one: it is about none but their devices.
func (x *Answerer) theirMaintenance(number int64) error {
	s := x.scope()
	if s == nil {
		return nil
	}
	page, err := x.Host.MaintenanceQuery(maintenance.Filter{Limit: 1})
	if err != nil {
		return err
	}
	mine := func(devices []maintenance.Device) bool {
		return !slices.ContainsFunc(devices, func(d maintenance.Device) bool { return !s.targets[d.Address] })
	}
	for _, w := range page.Windows {
		if w.Number == number && !mine(w.Devices) {
			return team.NotYours
		}
	}
	for _, r := range page.Now {
		if r.Window == number && !mine(r.Devices) {
			return team.NotYours
		}
	}
	return nil // or it is none, and that is said
}

func (x *Answerer) MaintenanceSave(w maintenance.Window, _ string) (maintenance.Window, error) {
	if w.Number > 0 {
		if err := x.theirMaintenance(w.Number); err != nil {
			return w, err
		}
	}
	var none []string
	var err error
	book, s := x.t.a.targetBook(), x.scope()
	for _, d := range w.Devices {
		if s != nil && !s.targets[d.Address] {
			return w, team.NotYours
		}
		// One that was a target when it was planned stays: its work is still to be done.
		if book.index(d.Address) < 0 {
			none = append(none, d.Address)
		}
	}
	if len(none) > 0 && !x.wasIn(w.Number, none) {
		return w, team.NotListed
	}
	w = x.t.a.maintained(book, w, x.t.rounds.remembered(), here{x.t.a}.addresses())
	if w, err = x.Host.MaintenanceSave(w, x.who().Name); s != nil {
		w.Near = slices.DeleteFunc(w.Near, func(n maintenance.Near) bool { return !s.targets[n.Address] })
	}
	return w, err
}

// wasIn says that these addresses are in a window already.
func (x *Answerer) wasIn(number int64, addresses []string) bool {
	page, err := x.Host.MaintenanceQuery(maintenance.Filter{Limit: 1})
	if err != nil || number == 0 {
		return false
	}
	i := slices.IndexFunc(page.Windows, func(w maintenance.Listed) bool { return w.Number == number })
	return i >= 0 && !slices.ContainsFunc(addresses, func(a string) bool {
		return !slices.ContainsFunc(page.Windows[i].Devices, func(d maintenance.Device) bool { return d.Address == a })
	})
}

func (x *Answerer) MaintenanceEnd(number int64, _ string) error {
	if err := x.theirMaintenance(number); err != nil {
		return err
	}
	return x.Host.MaintenanceEnd(number, x.who().Name)
}

func (x *Answerer) MaintenanceExtend(number int64, until time.Time, _ string) error {
	if err := x.theirMaintenance(number); err != nil {
		return err
	}
	return x.Host.MaintenanceExtend(number, until, x.who().Name)
}

// MaintenanceName is what one is called, for what is written down of it.
func (t *TeamServer) MaintenanceName(number int64) string {
	page, err := t.a.host.MaintenanceQuery(maintenance.Filter{Limit: 1})
	if err == nil {
		for _, r := range page.Now {
			if r.Window == number {
				return r.Reason
			}
		}
		for _, w := range page.Windows {
			if w.Number == number {
				return w.Reason
			}
		}
	}
	return fmt.Sprintf("#%d", number)
}

// --- What both do ---

// maintained has a window say what the supervision has to know and cannot, having neither the
// list of targets nor the network: what each device is called, the addresses its notifications
// come from, and the ports of others that go down with those that are worked on.
func (a *App) maintained(book *TargetBook, w maintenance.Window, n *remembered, from []netip.Addr) maintenance.Window {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// An address of a target says nothing of another one.
	targets := map[string]string{}
	for _, t := range book.List {
		if ip := literalHost(t.Address); ip != "" {
			targets[ip] = t.Address
		}
	}
	senders := func(address string) []string {
		list := append(slices.Clone(a.names.of(ctx, address)), n.said[address].Addresses...)
		slices.Sort(list)
		return only(slices.Compact(list), func(ip string) bool { return targets[ip] == "" || targets[ip] == address })
	}
	w.Devices = slices.Clone(w.Devices)
	for i := range w.Devices {
		d := &w.Devices[i]
		if at := book.index(d.Address); at >= 0 {
			d.Name = book.List[at].Label
		}
		d.Senders = senders(d.Address)
	}
	worked := maintenance.Worked(w.Devices)
	w.Near = slices.DeleteFunc(n.near(n.Outage(worked, from).Ports, book), func(o maintenance.Near) bool {
		return slices.Contains(worked, o.Address) // nothing at all is said of those
	})
	for i := range w.Near {
		w.Near[i].Senders = senders(w.Near[i].Address)
	}
	return w
}

// --- The window's ---

// Maintenances gives those in progress, planned and over.
func (l *Lifecycle) Maintenances(f maintenance.Filter) (maintenance.Page, error) {
	return l.a.host.MaintenanceQuery(f)
}

// SaveMaintenance plans one, or changes one that is planned.
func (l *Lifecycle) SaveMaintenance(w maintenance.Window) (maintenance.Window, error) {
	if l.a.team == nil { // else the server knows them better
		w = l.a.maintained(l.a.targetBook(), w, l.a.remembered(), here{l.a}.addresses())
	}
	return l.a.host.MaintenanceSave(w, "") // by whom is the server's to say
}

// EndMaintenance ends one that is in progress, now.
func (l *Lifecycle) EndMaintenance(number int64) error { return l.a.host.MaintenanceEnd(number, "") }

// ExtendMaintenance has one that is in progress end at another time.
func (l *Lifecycle) ExtendMaintenance(number int64, until time.Time) error {
	return l.a.host.MaintenanceExtend(number, until, "")
}

// DeleteMaintenance takes away one that is not in progress.
func (l *Lifecycle) DeleteMaintenance(number int64) error { return l.a.host.MaintenanceDelete(number) }

// restoreMaintenances plans again those of a backup that are not planned here: one that was
// to come once and is over is history, and is left out.
func (a *App) restoreMaintenances(list []maintenance.Window, res *BackupRestoreResult, problem func(string, ...any)) {
	have, err := a.engineStorage().Maintenances()
	if err != nil {
		problem("the maintenances: %v", err)
		return
	}
	for _, w := range list {
		if slices.ContainsFunc(have, func(k storage.KeptWindow) bool { return k.Reason == w.Reason && k.Same(w) }) {
			continue
		}
		if now := time.Now(); w.Again == maintenance.Once {
			if !w.End.After(now) {
				continue
			}
			if w.Start.Before(now) {
				w.Start = now
			}
		}
		w.Number, w.Rev = 0, 0
		if _, err := a.host.MaintenanceSave(w, w.By); err != nil {
			problem("maintenance %q: %v", w.Reason, err)
			continue
		}
		res.Restored.Maintenances++
	}
}
