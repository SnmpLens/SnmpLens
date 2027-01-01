package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/localctl"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/scanplan"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/updater"
)

// What an AI agent's process asks of the window itself, on a channel of its own beside the
// supervision's (internal/localctl): the simulated devices, which run in the window and
// nowhere else. The window may drive a service or a server, which know nothing of them.

// ErrNoWindow is a question only a window could answer, while none is open.
var ErrNoWindow = errors.New("SnmpLens's window is not open, and this is asked of it: the person opens SnmpLens")

// ErrSimulatorHere is a question about the simulated devices while the person works on a server.
var ErrSimulatorHere = &team.Refusal{Code: "simulatorOnServer", Text: "the simulated devices answer on the person's own computer, and SnmpLens has them when it is not working on a server"}

// WindowAnswers is what the window answers an agent's process. Its exported methods are all
// that process can call.
type WindowAnswers struct{ a *App }

// openWindowLine answers for as long as the window is open. The classic one has the simulated
// devices too.
func (a *App) openWindowLine() {
	if a.serves || a.window.running == "" || a.dataDir == "" {
		return
	}
	a.window.line = remote.NewOf(WindowAnswers{a}, a.GetAppVersion())
	localctl.Serve(a.dataDir, localctl.Window, a.window.line)
}

func (a *App) closeWindowLine() {
	if a.window.line != nil {
		a.window.line.Close()
	}
}

// SimulatorState are the simulated devices as they are now.
func (w WindowAnswers) SimulatorState() []SimulatedDevice { return w.a.ListSimulatedDevices() }

// SimulatorPage is what one of them can be set to, and where it is.
func (w WindowAnswers) SimulatorPage(id string) (simulator.DevicePage, error) {
	return (&Lifecycle{a: w.a}).SimulatedPage(id)
}

// SimulatorModels are the models a device can be made from, those the person added included.
func (w WindowAnswers) SimulatorModels() []simulator.ModelInfo { return simulator.Models() }

// askWindow asks the window, and gives up with ctx.
func askWindow[T any](ctx context.Context, r *AgentReader, method string, params ...any) (out T, err error) {
	if err := r.Allowed(); err != nil {
		return out, err
	}
	conn, err := localctl.Dial(r.a.dataDir, localctl.Window, dialTimeout)
	if errors.Is(err, localctl.ErrNone) {
		return out, ErrNoWindow
	}
	if err != nil {
		return out, fmt.Errorf("SnmpLens's window cannot be reached: %w", err)
	}
	c, err := remote.NewClient(conn, updater.Version, nil)
	var other *remote.VersionError
	if errors.As(err, &other) {
		return out, ErrOtherVersion
	}
	if err != nil {
		return out, fmt.Errorf("SnmpLens's window cannot be reached: %w", err)
	}
	defer c.Close()
	err = c.Call(ctx, nil, method, params, &out)
	return out, err
}

// Simulated are the simulated devices of this computer. With no window open they are what
// their file says, and open is false: none is running.
func (r *AgentReader) Simulated(ctx context.Context) (list []SimulatedDevice, open bool, err error) {
	if r.a.team != nil {
		return nil, false, ErrSimulatorHere
	}
	list, err = askWindow[[]SimulatedDevice](ctx, r, "SimulatorState")
	if !errors.Is(err, ErrNoWindow) {
		return list, err == nil, err
	}
	kept, err := r.keptSimulated()
	if err != nil {
		return nil, false, err
	}
	for _, d := range kept {
		list = append(list, SimulatedDevice{
			ID: d.ID, Name: d.Name, Model: d.Model, Address: d.Address, Port: d.Port, Versions: d.Versions,
			Location: d.Location, AutoStart: d.AutoStart, Faults: d.Faults, Params: d.Params,
			Adjusted: len(d.Controls), Pilot: d.Pilot.On, Mishaps: d.Pilot.Every, Network: d.Network, Site: d.Site, Quiet: d.Quiet, VPN: d.VPN,
		})
	}
	return list, false, nil
}

// keptSimulated are the simulated devices as their file has them.
func (r *AgentReader) keptSimulated() ([]simulator.Device, error) {
	body, err := datadir.Read(filepath.Join(r.a.dataDir, simulatorFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var kept simulatorFileContent
	if err := json.Unmarshal(body, &kept); err != nil {
		return nil, errors.New("the file of the simulated devices cannot be read")
	}
	return kept.Devices, nil
}

// SimulatedPage is one simulated device, by its name, its address or its ID, with what it
// can be set to and what it breaks down with.
func (r *AgentReader) SimulatedPage(ctx context.Context, name string) (SimulatedDevice, simulator.DevicePage, error) {
	list, open, err := r.Simulated(ctx)
	if err != nil {
		return SimulatedDevice{}, simulator.DevicePage{}, err
	}
	d, err := simulatedNamed(list, name)
	if err != nil {
		return d, simulator.DevicePage{}, err
	}
	if !open {
		return d, simulator.DevicePage{}, ErrNoWindow
	}
	page, err := askWindow[simulator.DevicePage](ctx, r, "SimulatorPage", d.ID)
	return d, page, err
}

// ErrNoSuchSimulated is a simulated device that is not there.
var ErrNoSuchSimulated = errors.New("no simulated device goes by this name or address: call the simulator tool without device for those there are")

func simulatedNamed(list []SimulatedDevice, name string) (SimulatedDevice, error) {
	name = strings.TrimSpace(name)
	var named []SimulatedDevice
	for _, d := range list {
		if d.ID == name || SimulatedTargetOf(d) == name {
			return d, nil
		}
		if d.Name != "" && strings.EqualFold(d.Name, name) {
			named = append(named, d)
		}
	}
	switch len(named) {
	case 0:
		return SimulatedDevice{}, ErrNoSuchSimulated
	case 1:
		return named[0], nil
	}
	return SimulatedDevice{}, fmt.Errorf("%d simulated devices are named %q: name one by its address", len(named), name)
}

// SimulatorCatalogue are the models a simulated device can be made from: with no window open,
// those that come with SnmpLens.
func (r *AgentReader) SimulatorCatalogue(ctx context.Context) ([]simulator.ModelInfo, error) {
	list, err := askWindow[[]simulator.ModelInfo](ctx, r, "SimulatorModels")
	if errors.Is(err, ErrNoWindow) {
		return simulator.Models(), nil
	}
	return list, err
}

// SimulatorModelFile is the file of a model that comes with SnmpLens, or of one the person
// added.
func (r *AgentReader) SimulatorModelFile(id string) (string, error) {
	if err := r.Allowed(); err != nil {
		return "", err
	}
	if raw, ok := simulator.ShippedModel(id); ok {
		return string(raw), nil
	}
	slug, ok := simulator.CustomModelSlug(id)
	if ok {
		s := &simulatorService{modelDir: filepath.Join(r.a.dataDir, simulatorModelSubdir)}
		if raw, _, err := s.modelFile(slug); err == nil {
			return string(raw), nil
		}
	}
	return "", fmt.Errorf("there is no model %q: call the simulator tool with models for those there are", id)
}

// SimulatedAmong says which of some targets are simulated devices of this computer, by their
// address: true for one that runs. A server's targets are never said to be.
func (r *AgentReader) SimulatedAmong(ctx context.Context) map[string]bool {
	if r.a.team != nil {
		return nil
	}
	kept, err := r.keptSimulated()
	if err != nil || len(kept) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	list, _, err := r.Simulated(ctx)
	if err != nil {
		logs.Debugf("agent: which simulated devices run is not known: %v", err)
	}
	out := map[string]bool{}
	for _, d := range list {
		out[SimulatedTargetOf(d)] = d.Running
	}
	return out
}

// --- What is read of the documents ---

// AgentPlan is a plan, with which of its devices are granted targets.
type AgentPlan struct {
	Plan
	// Granted are the granted targets its devices refer to, by the device's ID.
	Granted map[string]AgentDevice
	// Ungranted are those of its devices that are targets nobody granted.
	Ungranted map[string]bool
}

// Plans are the networks the person drew that are not there yet. What a device of one
// refers to is given when it is granted, and the notes, which are written for the person
// themselves, never are.
func (r *AgentReader) Plans() ([]AgentPlan, error) {
	devices, err := r.Devices()
	if err != nil {
		return nil, err
	}
	raw, _, err := r.a.documents().get(PlansKey)
	if err != nil {
		return nil, err
	}
	of := map[string]AgentDevice{}
	for _, d := range devices {
		of[d.Address] = d
	}
	groups := map[string]string{}
	d, err := r.a.readSettings()
	if err != nil {
		return nil, err
	}
	for _, g := range readTargetBook(d).Groups {
		groups[g.ID] = g.Name
	}
	out := []AgentPlan{}
	for _, p := range readPlans(raw) {
		a := AgentPlan{Plan: p, Granted: map[string]AgentDevice{}, Ungranted: map[string]bool{}}
		for i := range a.Devices {
			d := &a.Devices[i]
			d.Place.Notes, d.Group = "", groups[d.Group]
			if d.Target == "" {
				continue
			}
			if dev, ok := of[d.Target]; ok {
				a.Granted[d.ID] = dev
			} else {
				// A target nobody granted: its place on the plan and nothing of where it answers.
				d.Target, d.Address = "", ""
				d.There = d.There || !d.Created
				a.Ungranted[d.ID] = true
			}
		}
		for i := range a.Cables {
			a.Cables[i].Notes = ""
		}
		out = append(out, a)
	}
	return out, nil
}

// Beside puts a plan beside what the granted devices say of the network, which are asked, and
// says when they were. Nothing of it comes from a device that was not granted.
func (r *AgentReader) Beside(ctx context.Context, p AgentPlan, fresh bool) (topology.Built, *topology.Remembered, time.Time, error) {
	none := func(err error) (topology.Built, *topology.Remembered, time.Time, error) {
		return topology.Built{}, nil, time.Time{}, err
	}
	all, err := r.Devices()
	switch {
	case err != nil:
		return none(err)
	case len(all) == 0:
		return none(errors.New("the person has granted no target yet: it is done in SnmpLens, Settings > Agent"))
	case len(all) > maxAgentMap:
		return none(fmt.Errorf("%d devices are more than one question reads: the window compares the plan with what the person's maps read", len(all)))
	}
	read, at, err := r.mapRead(ctx, all, nil, fresh)
	if err != nil {
		return none(err)
	}
	net := topology.Remember(read.Seen, nil)
	return net.Compare(p.Wanted()), net, at, nil
}

// Discoveries are the scans that are done again and again, with the devices each found that
// are no targets. What a scan found is no granted device, so it is given where the network
// tests may go and nowhere else: hidden is how many scans that leaves out.
func (r *AgentReader) Discoveries(ctx context.Context) (out Repeats, hidden int, err error) {
	t, err := r.allowedTests()
	if err != nil {
		return out, 0, err
	}
	within := func(cidr string) bool {
		p, err := netip.ParsePrefix(cidr)
		return err == nil && t.reach.Range(p)
	}
	if r.a.team != nil {
		out, err = serverRepeats{r.a.team}.state(ctx, 0)
	} else {
		out, err = (&repeater{a: r.a}).state(ctx, 0)
	}
	if err != nil {
		return out, 0, err
	}
	shown := map[string]bool{}
	out.Plans = slices.DeleteFunc(out.Plans, func(p RepeatPlan) bool {
		if shown[p.ID] = within(p.CIDR); !shown[p.ID] {
			hidden++
		}
		return !shown[p.ID]
	})
	out.Found = slices.DeleteFunc(out.Found, func(f scanplan.Found) bool { return !shown[f.Plan] })
	if out.Going != nil && !shown[out.Going.Plan] {
		out.Going = nil
	}
	return out, hidden, nil
}

// GroupsAndProfiles are the names the person gave their groups of targets and their
// identifiers, by their IDs.
func (r *AgentReader) GroupsAndProfiles() (groups, profiles map[string]string, err error) {
	if err := r.Allowed(); err != nil {
		return nil, nil, err
	}
	d, err := r.a.readSettings()
	if err != nil {
		return nil, nil, err
	}
	book := readTargetBook(d)
	groups, profiles = map[string]string{}, map[string]string{"": "the default identifiers"}
	for _, g := range book.Groups {
		groups[g.ID] = g.Name
	}
	for _, p := range book.Profiles {
		profiles[p.ID] = cmp.Or(p.Name, "unnamed")
	}
	return groups, profiles, nil
}
