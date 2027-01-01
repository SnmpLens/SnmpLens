package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/maintenance"
)

// What stops with some devices, as an agent is told it: the answer the window has
// (Lifecycle.Outage), of the granted devices alone, and how many others there are.

// Outage is what is cut off while some granted devices are stopped. Where the person's map has
// never read the network, the granted devices are asked.
func (r *AgentReader) Outage(ctx context.Context, names []string) (Outage, error) {
	all, err := r.Devices()
	if err != nil {
		return Outage{}, err
	}
	var stopped []string
	for _, name := range names {
		d, err := r.Device(name)
		if err != nil {
			return Outage{}, err
		}
		if !slices.Contains(stopped, d.Address) {
			stopped = append(stopped, d.Address)
		}
	}
	o, err := r.outage(ctx, all, stopped)
	if err != nil && !errors.Is(err, team.Earlier) || o.Mapped {
		return o, err
	}
	if len(all) > maxAgentMap {
		return o, errors.New("the network was never read, and it is too large to be read for one question: the person's map reads it, in SnmpLens, Network > Topology")
	}
	read, at, err := r.mapRead(ctx, all, joining, false)
	if err != nil {
		return o, err
	}
	said := map[string]MapSeen{}
	for _, s := range read.Seen {
		k := MapSeen{Sighting: s, At: at}
		if heard, ok := read.said[s.Address]; ok {
			k.Hears(heard)
		}
		said[s.Address] = k
	}
	d, err := r.a.readSettings()
	if err != nil {
		return o, err
	}
	return ofGranted(rememberedOf(said).without(stopped, here{r.a}.addresses(), readTargetBook(d), nil), all), nil
}

// outage is what is known without asking a device.
func (r *AgentReader) outage(ctx context.Context, granted []AgentDevice, stopped []string) (Outage, error) {
	o, err := r.a.place().outage(ctx, stopped)
	return ofGranted(o, granted), err
}

// ofGranted keeps of an outage the granted devices, and counts the others.
func ofGranted(o Outage, granted []AgentDevice) Outage {
	is := make(map[string]bool, len(granted))
	for _, d := range granted {
		is[d.Address] = true
	}
	theirs := func(list []OutageDevice) (out []OutageDevice, others int) {
		for _, d := range list {
			if d.Addresses = only(d.Addresses, func(a string) bool { return is[a] }); len(d.Addresses) == 0 {
				others++
				continue
			}
			out = append(out, d)
		}
		return out, others
	}
	others := 0
	o.Stopped, _ = theirs(o.Stopped)
	o.Cut, others = theirs(o.Cut)
	o.Others += others
	o.Near = slices.DeleteFunc(slices.Clone(o.Near), func(n maintenance.Near) bool { return !is[n.Address] })
	return o
}

// MaintenanceOutage is the same of the devices a maintenance is about: with which of those cut
// off are in it already, and how many it has that were not granted.
func (r *AgentReader) MaintenanceOutage(ctx context.Context, number int64) (o Outage, in map[string]bool, others int, err error) {
	page, err := r.Maintenances(ctx, "", maintenance.Filter{Limit: 1})
	if err != nil {
		return o, nil, 0, err
	}
	var devices []maintenance.Device
	for _, w := range page.Windows {
		if w.Number == number {
			devices, others = w.Devices, w.Others
		}
	}
	for _, run := range page.Now {
		if run.Window == number {
			devices, others = run.Devices, run.Others
		}
	}
	worked := maintenance.Worked(devices)
	if in = map[string]bool{}; len(worked) == 0 {
		return o, nil, 0, errors.New("no maintenance of the granted targets that is in progress or planned has this number: the maintenances tool lists them")
	}
	for _, d := range devices {
		in[d.Address] = true
	}
	o, err = r.Outage(ctx, worked)
	return o, in, others, err
}

// --- In what is proposed ---

// outageWait is how long a proposal waits to know what its devices cut off.
const outageWait = 10 * time.Second

// errCutUnknown is a proposal to add what nobody knows.
var errCutUnknown = errors.New("what these devices cut off is not known: the person's map has never read the network (Network > Topology). Propose it without withCutOff")

// withCut puts in a window those its devices cut off.
func withCut(w maintenance.Window, o Outage) maintenance.Window {
	in := map[string]bool{}
	for _, d := range w.Devices {
		in[d.Address] = true
	}
	w.Devices = slices.Clone(w.Devices)
	for _, d := range o.Cut {
		for _, a := range d.Addresses {
			if !in[a] {
				w.Devices = append(w.Devices, maintenance.Device{Address: a, Name: d.Name, Why: maintenance.Cut})
			}
		}
	}
	return w
}
