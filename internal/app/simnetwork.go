package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/simulator"
)

// A network of simulated devices (pkg/simulator, network.go) as one thing: made,
// started, stopped, made targets and deleted whole. The file, the credential
// store and the settings are each written once, and the bench planned once:
// device by device, each of those would be done as many times as there are
// devices.

// SimulatedNetworkSpec is the network to make.
type SimulatedNetworkSpec struct {
	Name           string
	Devices, Sites int
	// Quiet leaves some of the devices without LLDP and CDP, Outages has some
	// stop answering now and then, and Traps has them send notifications to
	// this machine's listener.
	Quiet, Outages, Traps bool
	// VPN joins some of the sites by IPsec tunnels.
	VPN bool
	// Live has its devices live by themselves, and break down now and then when it has
	// Outages (mishapsOfOutages).
	Live bool
	// Targets adds the devices to the targets, in a group and with a
	// credential profile of the network's name.
	Targets bool
	// AutoStart starts them with the application.
	AutoStart bool
}

// SimulatedNetworkProgress is how many of the devices are started.
type SimulatedNetworkProgress struct{ Done, Total int }

// SimulatedNetworkMade is what became of it.
type SimulatedNetworkMade struct {
	Name           string
	Devices, Sites int
	Started        int
	// Failed is why the first device that did not start did not.
	Failed string
	// Targets are its devices as targets, when that was asked.
	Targets []string
	// NoTargets is why the devices are not targets, when it was asked and
	// could not be done.
	NoTargets string
}

const (
	// networkCommunity reads a generated network's devices: they answer on
	// this machine alone.
	networkCommunity = "public"
	// trapEvery is about how often a generated network sends a notification,
	// however many devices it has.
	trapEvery = 20 // seconds
	// mishapsOfOutages is about how often something breaks down in a network that lives by
	// itself and was made with outages.
	mishapsOfOutages = time.Hour
)

// createSimulatedNetwork makes a network and starts it. Given up half way, it
// is kept with the devices started so far.
func (a *App) createSimulatedNetwork(ctx context.Context, spec SimulatedNetworkSpec, progress func(SimulatedNetworkProgress)) (SimulatedNetworkMade, error) {
	s := a.sim
	if s == nil {
		return SimulatedNetworkMade{}, errNoSimulator
	}
	if a.secrets == nil {
		return SimulatedNetworkMade{}, errors.New("the credential store is unavailable, so a simulated device cannot keep its community and passphrases")
	}
	spec.Name = strings.TrimSpace(spec.Name)
	if spec.Name == "" {
		return SimulatedNetworkMade{}, errors.New("a network needs a name")
	}
	trapPort := a.generalSettings().TrapPort
	s.mu.Lock()
	defer s.mu.Unlock()
	made, ids, err := s.generateLocked(a.secrets, spec, trapPort)
	if err != nil {
		return SimulatedNetworkMade{}, err
	}
	a.emitSimulatorChanged()
	if spec.Targets {
		if made.Targets, err = a.targetNetworkLocked(s, spec.Name); err != nil {
			made.NoTargets = err.Error()
		}
	}
	started, failed := a.startManyLocked(ctx, s, ids, progress)
	made.Started = started
	for _, id := range ids {
		if err := failed[id]; err != nil {
			made.Failed = err.Error()
			break
		}
	}
	a.emitSimulatorChanged()
	return made, nil
}

// generateLocked makes the devices and their cables, and keeps them.
func (s *simulatorService) generateLocked(store secrets.Store, spec SimulatedNetworkSpec, trapPort int) (SimulatedNetworkMade, []string, error) {
	var none SimulatedNetworkMade
	var names, taken []string
	for _, d := range s.devices {
		if d.Network == spec.Name {
			return none, nil, fmt.Errorf("there is a network named %q already", spec.Name)
		}
		names, taken = append(names, d.Name), append(taken, d.Listen())
	}
	free := freeSites(s.devices)
	n, err := simulator.GenerateNetwork(simulator.NetworkSpec{Name: spec.Name, Devices: spec.Devices, Sites: spec.Sites,
		Quiet: spec.Quiet, Outages: spec.Outages, VPN: spec.VPN, Free: free, Taken: names, Seed: rand.Uint64()})
	if err != nil {
		return none, nil, err
	}
	addresses := networkAddresses(goruntime.GOOS, networksFrom, n.Devices, taken, canBindUDP)
	if len(addresses) < len(n.Devices) {
		return none, nil, errors.New("this machine has no address left for so many devices")
	}
	kept, ids := make(map[string]string, len(n.Devices)), make([]string, len(n.Devices))
	next := slices.Clone(s.devices)
	for i, d := range n.Devices {
		d.Address, d.Port = addresses[i].Address, addresses[i].Port
		d.Versions, d.Community, d.AutoStart = []string{"v1", "v2c"}, networkCommunity, spec.AutoStart
		if spec.Live {
			if d.Pilot.On = true; spec.Outages {
				d.Pilot.Every = sharedMishaps(len(n.Devices), mishapsOfOutages)
			}
		}
		if spec.Traps {
			d.Traps = simulator.Traps{
				Destinations: []simulator.Destination{{ID: simulator.NewDestinationID(), Host: "127.0.0.1", Port: trapPort, Version: "v2c", Community: networkCommunity}},
				Schedules:    []simulator.Schedule{{Every: min(trapEvery*len(n.Devices), simulator.MaxEvery), Irregular: true}},
			}
		}
		if err := d.Validate(); err != nil {
			return none, nil, fmt.Errorf("%s: %w", d.Name, err)
		}
		raw, err := json.Marshal(d.Secrets())
		if err != nil {
			return none, nil, err
		}
		kept[secrets.SimulatorDeviceRef(d.ID)], ids[i] = string(raw), d.ID
		next = append(next, d.WithoutSecrets())
	}
	// The secrets first, as when a device is saved.
	if err := secrets.SetMany(store, kept); err != nil {
		return none, nil, fmt.Errorf("keeping the devices' credentials: %w", err)
	}
	links := slices.Concat(s.links, n.Links)
	if err := s.writeBench(next, links); err != nil {
		forget(store, kept)
		return none, nil, fmt.Errorf("saving the simulated devices: %w", err)
	}
	s.devices, s.links = next, links
	return SimulatedNetworkMade{Name: spec.Name, Devices: len(n.Devices), Sites: len(n.Sites)}, ids, nil
}

// freeSites are the sites of the bench none of these devices is at.
func freeSites(devices []simulator.Device) []int {
	at := map[int]bool{}
	for _, d := range devices {
		at[d.Site] = true
	}
	var free []int
	for site := 1; site <= simulator.MaxSite; site++ {
		if !at[site] {
			free = append(free, site)
		}
	}
	return free
}

// newcomers gives the networks of a file of devices sites of their own, and
// names of their own, where this machine has some already: two networks at one
// site would be on the same subnets.
type newcomers struct {
	free  []int
	sites map[int]int
	names map[string]string
	taken map[string]bool
}

func newNewcomers(devices []simulator.Device) *newcomers {
	n := &newcomers{free: freeSites(devices), sites: map[int]int{}, names: map[string]string{}, taken: map[string]bool{}}
	for _, d := range devices {
		n.taken[d.Network] = true
	}
	return n
}

func (n *newcomers) settle(d *simulator.Device) error {
	if d.Site != 0 {
		site, known := n.sites[d.Site]
		if !known {
			if len(n.free) == 0 {
				return errors.New("there is no site left on the bench: delete a network first")
			}
			// Its own when nobody is there.
			i := max(slices.Index(n.free, d.Site), 0)
			site = n.free[i]
			n.free = slices.Delete(n.free, i, i+1)
			n.sites[d.Site] = site
		}
		d.Site = site
	}
	if d.Network != "" {
		name, known := n.names[d.Network]
		if !known {
			name = d.Network
			for i := 2; n.taken[name]; i++ {
				name = fmt.Sprintf("%s %d", d.Network, i)
			}
			n.names[d.Network], n.taken[name] = name, true
		}
		d.Network = name
	}
	return nil
}

// networksFrom is the N of the first network. The tests run in several processes at once, and
// each has its own.
var networksFrom = 20

// networkAddresses are where the devices of a network answer: 127.N.site.n for
// an N nobody has yet, where the machine answers on the whole of 127.0.0.0/8,
// and otherwise — macOS — ports of 127.0.0.1.
func networkAddresses(goos string, from int, devices []simulator.Device, taken []string, free func(listen string) bool) []SimulatorAddress {
	port := 1161
	if goos == "windows" {
		port = 161
	}
	out := make([]SimulatorAddress, 0, len(devices))
	for n := from; n < from+100; n++ {
		prefix := fmt.Sprintf("127.%d.", n)
		if slices.ContainsFunc(taken, func(t string) bool { return strings.HasPrefix(t, prefix) }) {
			continue
		}
		if !free(net.JoinHostPort(prefix+"1.1", strconv.Itoa(port))) {
			break
		}
		count := map[int]int{}
		for _, d := range devices {
			count[d.Site]++
			out = append(out, SimulatorAddress{Address: fmt.Sprintf("%s%d.%d", prefix, d.Site, count[d.Site]), Port: port})
		}
		return out
	}
	const last = 32000 // below what a system hands out by itself
	for p := 20000 + 100*(from-20); p < last && len(out) < len(devices); p++ {
		listen := net.JoinHostPort("127.0.0.1", strconv.Itoa(p))
		if !slices.Contains(taken, listen) && free(listen) {
			out = append(out, SimulatorAddress{Address: "127.0.0.1", Port: p})
		}
	}
	return out
}

// startManyLocked starts devices with their secrets, several at a time, and says
// how many started and why the others did not. Their boots are raised and kept
// first, all at once (startSimulatedLocked).
func (a *App) startManyLocked(ctx context.Context, s *simulatorService, ids []string, progress func(SimulatedNetworkProgress)) (int, map[string]error) {
	failed := map[string]error{}
	next := slices.Clone(s.devices)
	var starting []simulator.Device
	refs := make([]string, 0, len(ids))
	for _, id := range ids {
		refs = append(refs, secrets.SimulatorDeviceRef(id))
	}
	fail := func(err error) (int, map[string]error) {
		for _, id := range ids {
			failed[id] = err
		}
		return 0, failed
	}
	if a.secrets == nil {
		return fail(errors.New("the credential store is unavailable"))
	}
	kept, err := secrets.GetMany(a.secrets, refs)
	if err != nil {
		return fail(fmt.Errorf("reading the devices' credentials: %w", err))
	}
	asked := make(map[string]bool, len(ids))
	for _, id := range ids {
		asked[id] = true
	}
	for i, d := range next {
		if !asked[d.ID] {
			continue
		}
		if _, running := s.fleet.Status(d.ID); running {
			continue
		}
		var sec simulator.DeviceSecrets
		if raw, ok := kept[secrets.SimulatorDeviceRef(d.ID)]; ok {
			if sec, err = readDeviceSecrets(raw); err != nil {
				failed[d.ID] = err
				continue
			}
		}
		next[i].EngineBoots++
		starting = append(starting, next[i].WithSecrets(sec))
	}
	if len(starting) == 0 {
		return 0, failed
	}
	if err := s.write(next); err != nil {
		return fail(fmt.Errorf("saving the simulated devices: %w", err))
	}
	s.devices = next
	plan := s.planLocked()

	var mu sync.Mutex
	var wg sync.WaitGroup
	started, done := 0, 0
	slot := make(chan struct{}, max(goruntime.GOMAXPROCS(0)-1, 1))
	for _, d := range starting {
		slot <- struct{}{}
		wg.Go(func() {
			defer func() { <-slot }()
			err := ctx.Err()
			if err == nil {
				d.Wiring = plan[d.ID]
				err = s.fleet.Start(d)
			}
			mu.Lock()
			defer mu.Unlock()
			done++
			if err != nil {
				failed[d.ID] = err
			} else {
				started++
				s.wired[d.ID] = d.Wiring
			}
			if progress != nil && ctx.Err() == nil {
				progress(SimulatedNetworkProgress{Done: done, Total: len(starting)})
			}
		})
	}
	wg.Wait()
	return started, failed
}

// ofNetworkLocked are the devices of a network.
func (s *simulatorService) ofNetworkLocked(name string) []simulator.Device {
	var out []simulator.Device
	for _, d := range s.devices {
		if name != "" && d.Network == name {
			out = append(out, d)
		}
	}
	return out
}

func idsOf(devices []simulator.Device) []string {
	out := make([]string, len(devices))
	for i, d := range devices {
		out[i] = d.ID
	}
	return out
}

// startSimulatedNetwork starts the devices of a network that are stopped.
func (a *App) startSimulatedNetwork(ctx context.Context, name string, progress func(SimulatedNetworkProgress)) error {
	s := a.sim
	if s == nil {
		return errNoSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer a.emitSimulatorChanged()
	devices := s.ofNetworkLocked(name)
	_, failed := a.startManyLocked(ctx, s, idsOf(devices), progress)
	if err := a.activateTargets(devices, true); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil // stopped on request, with those started so far
	}
	for _, d := range devices {
		if err := failed[d.ID]; err != nil {
			return fmt.Errorf("%s: %w (%d of %d did not start)", d.Name, err, len(failed), len(devices))
		}
	}
	return nil
}

// stopSimulatedNetwork stops the devices of a network that run. Those that are
// targets are set aside until it starts again: nothing answers there, and each
// operation, map and session would wait for them.
func (a *App) stopSimulatedNetwork(name string) error {
	s := a.sim
	if s == nil {
		return errNoSimulator
	}
	s.mu.Lock()
	devices := s.ofNetworkLocked(name)
	s.mu.Unlock()
	s.stopMany(devices)
	a.emitSimulatorChanged()
	return a.activateTargets(devices, false)
}

// activateTargets switches the targets that are these devices on or off.
func (a *App) activateTargets(devices []simulator.Device, on bool) error {
	if len(devices) == 0 {
		return nil
	}
	err := a.changeTargets(func(b *TargetBook) error {
		at := make([]string, len(devices))
		for i, d := range devices {
			at[i] = simTargetOf(d.Address, d.Port)
		}
		if b.SetEnabledAll(on, at...) == 0 {
			return errNothingToChange
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNothingToChange) {
		return fmt.Errorf("the targets of the network: %w", err)
	}
	return nil
}

// sharedMishaps is how often one of so many devices breaks down for one of them to do so
// about that often: never for 0.
func sharedMishaps(devices int, every time.Duration) string {
	if every <= 0 {
		return ""
	}
	return (time.Duration(devices) * every).String()
}

// pilotSimulatedNetwork has the devices of a network live by themselves, or stay as they
// are, whatever each was told before. every is about how often something breaks down in
// the whole of it, 0 for never.
func (a *App) pilotSimulatedNetwork(name string, on bool, every time.Duration) error {
	s := a.sim
	if s == nil {
		return errNoSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	mishaps := sharedMishaps(len(s.ofNetworkLocked(name)), every)
	next := slices.Clone(s.devices)
	for i := range next {
		d := &next[i]
		if d.Network != name || d.Pilot.On == on && d.Pilot.Every == mishaps {
			continue
		}
		p := d.Pilot
		p.On, p.Every = on, mishaps
		switch err := s.fleet.SetPilot(d.ID, p); {
		case err == nil:
			d.Pilot = p
			if set, err := s.fleet.Settings(d.ID); err == nil {
				d.Controls = set
			}
		case errors.Is(err, simulator.ErrNothingToSet):
			// A model of somebody else's may have nothing that lives.
		case !errors.Is(err, simulator.ErrNotRunning):
			return fmt.Errorf("%s: %w", d.Name, err)
		case len(d.Controls) == 0:
			// Nothing a person holds: its model has not to be made to know that.
			d.Pilot = p
		default:
			piloted, err := d.Piloted(p)
			if err != nil {
				return fmt.Errorf("%s: %w", d.Name, err)
			}
			*d = piloted
		}
	}
	if err := s.write(next); err != nil {
		return fmt.Errorf("saving the simulated devices: %w", err)
	}
	s.devices = next
	a.emitSimulatorChanged()
	return nil
}

// stopMany stops devices together: each waits for the message it is answering
// and for what it is sending.
func (s *simulatorService) stopMany(devices []simulator.Device) {
	var wg sync.WaitGroup
	for _, d := range devices {
		wg.Go(func() { s.fleet.Stop(d.ID) })
	}
	wg.Wait()
}

// deleteSimulatedNetwork stops a network and forgets it: its devices, their
// cables and credentials, and the targets, the group and the profile it was
// given.
func (a *App) deleteSimulatedNetwork(name string) error {
	s := a.sim
	if s == nil {
		return errNoSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	devices := s.ofNetworkLocked(name)
	if len(devices) == 0 {
		return nil
	}
	s.stopMany(devices)
	gone := map[string]bool{}
	kept := map[string]string{}
	for _, d := range devices {
		gone[d.ID] = true
		kept[secrets.SimulatorDeviceRef(d.ID)] = ""
		delete(s.wired, d.ID)
	}
	next := slices.DeleteFunc(slices.Clone(s.devices), func(d simulator.Device) bool { return gone[d.ID] })
	links := slices.DeleteFunc(slices.Clone(s.links), func(l simulator.Link) bool { return gone[l.A.Device] || gone[l.B.Device] })
	if err := s.writeBench(next, links); err != nil {
		return fmt.Errorf("saving the simulated devices: %w", err)
	}
	s.devices, s.links = next, links
	s.rewireLocked()
	a.emitSimulatorChanged()
	var problems []error
	if a.secrets != nil {
		if err := secrets.SetMany(a.secrets, kept); err != nil {
			problems = append(problems, fmt.Errorf("the credentials of the deleted devices remain: %w", err))
		}
	}
	return errors.Join(append(problems, a.untargetNetwork(name, devices))...)
}

// targetNetworkLocked makes the devices of a network targets, in a group and
// with a credential profile of its name, and returns every target that is one.
// Those that are targets already stay where they are.
func (a *App) targetNetworkLocked(s *simulatorService, name string) ([]string, error) {
	devices := s.ofNetworkLocked(name)
	if _, err := a.snmpIdentifiers(); err != nil {
		return nil, err // before there are targets that would be given none
	}
	var all, added []string
	for _, d := range devices {
		all = append(all, simTargetOf(d.Address, d.Port))
	}
	err := a.changeTargets(func(b *TargetBook) error {
		added = nil
		for _, t := range all {
			if b.index(t) < 0 {
				added = append(added, t)
			}
		}
		if len(added) == 0 {
			return errNothingToChange
		}
		group := ""
		for _, g := range b.Groups {
			if g.Name == name {
				group = g.ID
			}
		}
		if group == "" {
			var err error
			if group, err = b.AddGroup(name, time.Now()); err != nil {
				return err
			}
		}
		b.From = FromSimulator
		for i, d := range devices {
			if b.index(all[i]) >= 0 {
				continue
			}
			if err := b.Add(all[i], d.Name, group, ""); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errNothingToChange) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	_, err = a.rewriteIdentifiers(func(ids *SnmpIdentifiers) error {
		p := CredentialProfile{ID: NewProfileID(ids.Profiles), Name: name, Version: "v2c", Community: networkCommunity}
		for n := 2; slices.ContainsFunc(ids.Profiles, func(o CredentialProfile) bool { return strings.EqualFold(o.Name, p.Name) }); n++ {
			p.Name = fmt.Sprintf("%s %d", name, n)
		}
		ids.Profiles = append(ids.Profiles, p)
		for _, t := range added {
			ids.Assigned[t] = p.ID
		}
		return nil
	})
	return all, err
}

// targetSimulatedNetwork is targetNetworkLocked for a network there is.
func (a *App) targetSimulatedNetwork(name string) ([]string, error) {
	s := a.sim
	if s == nil {
		return nil, errNoSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return a.targetNetworkLocked(s, name)
}

// untargetNetwork takes the devices of a network out of the targets, and the
// group and the profile of its name with them once they serve nothing else.
func (a *App) untargetNetwork(name string, devices []simulator.Device) error {
	targets := make([]string, len(devices))
	for i, d := range devices {
		targets[i] = simTargetOf(d.Address, d.Port)
	}
	profiles := map[string]bool{}
	found := false
	err := a.changeTargets(func(b *TargetBook) error {
		for _, t := range targets {
			if b.index(t) >= 0 {
				found = true
				profiles[b.Profile(t)] = true
			}
		}
		if !found {
			return errNothingToChange
		}
		b.Remove(targets...)
		for _, g := range slices.Clone(b.Groups) {
			empty := !slices.ContainsFunc(b.List, func(t Target) bool { return b.GroupOf(t.Address) == g.ID })
			if g.Name == name && empty {
				b.RemoveGroup(g.ID)
			}
		}
		for _, t := range b.List {
			delete(profiles, b.Profile(t.Address))
		}
		return nil
	})
	if errors.Is(err, errNothingToChange) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the targets of the deleted devices remain: %w", err)
	}
	if _, err := a.snmpIdentifiers(); err != nil {
		return nil // the profile stays: it is the person's to delete
	}
	_, err = a.rewriteIdentifiers(func(ids *SnmpIdentifiers) error {
		before := len(ids.Profiles)
		ids.Profiles = slices.DeleteFunc(ids.Profiles, func(p CredentialProfile) bool {
			return profiles[p.ID] && strings.HasPrefix(p.Name, name) && p.Community == networkCommunity
		})
		if len(ids.Profiles) == before {
			return errNothingToChange
		}
		return nil
	})
	if errors.Is(err, errNothingToChange) {
		return nil
	}
	return err
}

var errNothingToChange = errors.New("nothing to change")
