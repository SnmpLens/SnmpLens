package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
)

// What the agent's list of problems reads beside the map: what each device runs on,
// what the journal holds of it that is not over, and the site it is in.

// AgentHealth is what a device runs on: its processors, memory and disks, and its
// batteries when it is a UPS.
type AgentHealth struct {
	Hardware *devicesheet.Resources
	Power    *devicesheet.Supply
}

// healthAtOnce is how many devices are asked at once: a few questions each, and none
// of their large tables.
const healthAtOnce = 16

// Health reads what some granted devices run on. One that does not answer has
// nothing.
func (r *AgentReader) Health(ctx context.Context, devices []string, fresh bool) (map[string]AgentHealth, error) {
	addresses, err := r.addressesOf(devices)
	if err != nil {
		return nil, err
	}
	if err := r.openSecrets(); err != nil {
		return nil, err
	}
	out, _, err := scanned(ctx, &r.scans, fmt.Sprintf("health %q", addresses), fresh, func(ctx context.Context) (map[string]AgentHealth, error) {
		l := &Lifecycle{a: r.a}
		return forEach(ctx, addresses, healthAtOnce, func(ctx context.Context, a string) AgentHealth {
			var h AgentHealth
			hardware, _ := l.ReadDevice(ctx, a, "", devicesheet.Hardware)
			power, _ := l.ReadDevice(ctx, a, "", devicesheet.Power)
			h.Hardware, h.Power = hardware.Hardware, power.Power
			return h
		})
	})
	return out, err
}

// addressesOf are the addresses of granted devices, each once, in order.
func (r *AgentReader) addressesOf(devices []string) ([]string, error) {
	granted, err := r.Devices()
	if err != nil {
		return nil, err
	}
	out := slices.Compact(slices.Sorted(slices.Values(devices)))
	for _, a := range out {
		if !slices.ContainsFunc(granted, func(d AgentDevice) bool { return d.Address == a }) {
			return nil, ErrNotGranted
		}
	}
	return out, nil
}

// forEach asks several devices the same thing, so many at a time.
func forEach[T any](ctx context.Context, devices []string, atOnce int, ask func(context.Context, string) T) (map[string]T, error) {
	out := make(map[string]T, len(devices))
	var mu sync.Mutex
	var wg sync.WaitGroup
	turn := make(chan struct{}, atOnce)
	for _, d := range devices {
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			if ctx.Err() != nil {
				return
			}
			v := ask(ctx, d)
			mu.Lock()
			defer mu.Unlock()
			out[d] = v
		})
	}
	wg.Wait()
	return out, ctx.Err()
}

// AgentAlert is something the journal says is wrong with a device, and that has
// neither ended nor been acknowledged.
type AgentAlert struct {
	events.Event
	// Target is the granted device, and Count how many events say so.
	Target string
	Count  int
}

// journalAsked bounds how many of the events that say a device stopped answering
// are looked through for the one that is not over.
const journalAsked = 500

// OpenAlerts are those of the granted devices, the newest first, and since when each
// device that stopped answering has.
func (r *AgentReader) OpenAlerts(ctx context.Context) ([]AgentAlert, map[string]time.Time, error) {
	devices, err := r.Devices()
	if err != nil || len(devices) == 0 {
		return nil, nil, err
	}
	var targets []string
	asked := map[string][]string{}
	for _, d := range devices {
		targets = append(targets, d.Address)
		asked[d.Address] = []string{d.Address}
	}
	of := r.a.deviceSources(asked) // the devices a source may be
	type journal struct {
		alerts  []storage.SourceAlerts
		stopped events.Page
	}
	read, err := supervised(ctx, r, func(s agentSupervision) (journal, error) {
		var j journal
		var err error
		if j.alerts, err = s.OpenAlerts(sortedKeys(of)); err != nil {
			return j, err
		}
		j.stopped, err = s.EventsQuery(events.Filter{Categories: []string{events.CategoryReachability}, Sources: targets, Limit: journalAsked})
		return j, err
	})
	if err != nil {
		return nil, nil, err
	}
	var out []AgentAlert
	for _, s := range read.alerts {
		// A trap from an address two targets share may be either's.
		if len(of[s.Source]) != 1 {
			continue
		}
		for _, a := range s.Newest {
			out = append(out, AgentAlert{Event: a.Event, Target: of[s.Source][0], Count: a.Count})
		}
	}
	slices.SortStableFunc(out, func(a, b AgentAlert) int { return cmp.Compare(b.Seq, a.Seq) })
	since, over := map[string]time.Time{}, map[string]bool{}
	for _, e := range read.stopped.Items { // the newest first
		if over[e.Source] {
			continue
		}
		over[e.Source] = true
		if at, err := time.Parse(time.RFC3339, e.Ts); err == nil && e.State == events.StateOpen {
			since[e.Source] = at
		}
	}
	return out, since, nil
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// locationQuestion is sysLocation.
const locationQuestion = "1.3.6.1.2.1.1.6.0"

// InSite are the granted devices of a site: where the person wrote that they are, or
// where they say so themselves, which they are asked. A device that says nothing and is
// only plugged into one that does is of a site on the map alone.
func (r *AgentReader) InSite(ctx context.Context, site string) ([]AgentDevice, error) {
	all, err := r.Devices()
	if err != nil {
		return nil, err
	}
	if err := r.openSecrets(); err != nil {
		return nil, err
	}
	written := map[string]string{}
	var ask []string
	for _, d := range all {
		if w := cmp.Or(d.Place.Site, d.Place.Building); w != "" {
			written[d.Address] = w
		} else {
			ask = append(ask, d.Address)
		}
	}
	slices.Sort(ask)
	said, _, err := scanned(ctx, &r.where, fmt.Sprintf("where %q", ask), false, func(ctx context.Context) (map[string]string, error) {
		return forEach(ctx, ask, mapAskParallel, func(ctx context.Context, a string) string {
			req, err := r.identified(a)
			if err != nil {
				return ""
			}
			for _, m := range r.a.snmpClient.GetMany(ctx, req.Targets, []string{locationQuestion}, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3) {
				if v := m.Results[locationQuestion]; v != nil {
					return strings.TrimSpace(fmt.Sprint(v.Value))
				}
			}
			return ""
		})
	})
	if err != nil {
		return nil, err
	}
	var g topology.Graph
	for _, d := range all {
		g.Nodes = append(g.Nodes, topology.Node{ID: d.Address, Location: said[d.Address]})
	}
	groups, _ := topology.Sites(&g, written)
	in, err := SiteNamed(groups, site)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(d AgentDevice) bool { return !slices.Contains(in.Nodes, d.Address) }), nil
}

// sitesListed is how many are named to whoever asked for one that is not there.
const sitesListed = 40

// SiteNamed is the site of that name among some, however it is written.
func SiteNamed(sites []topology.Group, name string) (topology.Group, error) {
	var names []string
	for _, s := range sites {
		if s.Name == "" {
			continue
		}
		if topology.SiteKey(s.Name) == topology.SiteKey(name) {
			return s, nil
		}
		names = append(names, s.Name)
	}
	if len(names) == 0 {
		return topology.Group{}, errors.New("no site is known: the person writes where a device is in SnmpLens, Targets, or the device says it in its sysLocation")
	}
	slices.Sort(names)
	more := ""
	if n := len(names) - sitesListed; n > 0 {
		names, more = names[:sitesListed], fmt.Sprintf(" and %d more", n)
	}
	return topology.Group{}, fmt.Errorf("no site is called %q: they are %s%s", name, strings.Join(names, ", "), more)
}
