package native

import (
	"context"
	"image"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/simulator"
)

// The generated networks (design/simulated-network.md): the form that makes
// one, and a card each, which starts, stops, maps and deletes it whole. Its
// devices are listed under the card once it is unfolded, as any other's are.

// networkMaker is what they ask of the application.
type networkMaker interface {
	CreateSimulatedNetwork(ctx context.Context, spec app.SimulatedNetworkSpec, progress func(app.SimulatedNetworkProgress)) (app.SimulatedNetworkMade, error)
	StartSimulatedNetwork(ctx context.Context, name string, progress func(app.SimulatedNetworkProgress)) error
	StopSimulatedNetwork(name string) error
	PilotSimulatedNetwork(name string, on bool, every time.Duration) error
	DeleteSimulatedNetwork(name string) error
	TargetSimulatedNetwork(name string) ([]string, error)
}

// simNets is what the window keeps of the networks: apart from the dialog, which
// is made anew each time it is opened, while a network goes on starting.
type simNets struct {
	jobs map[string]*simJob
	open map[string]bool
	// broken are the networks of which only what is broken down is listed.
	broken  map[string]bool
	cards   map[string]*simNetCard
	confirm string
}

// simJob is what is being done to a network, as many of its devices done as
// there are.
type simJob struct {
	done, total int
	stop        context.CancelFunc // nil when it cannot be
}

type simNetCard struct {
	fold, start, stop, target, toMap, export, del, cancel, broken widget.Clickable

	live    widget.Bool
	mishaps kit.Select
}

// netMishaps are about how often something may break down in a network that lives by
// itself, whatever it is.
var netMishaps = []time.Duration{0, 10 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour}

// mishapsAt is which of netMishaps is the nearest to what the network has.
func (n *simNetwork) mishapsAt() int {
	at := 0
	for i, d := range netMishaps[1:] {
		if n.mishaps > 0 && (at == 0 || (n.mishaps-d).Abs() < (n.mishaps-netMishaps[at]).Abs()) {
			at = i + 1
		}
	}
	return at
}

func (n *simNets) card(name string) *simNetCard {
	if n.cards == nil {
		n.cards, n.jobs, n.open, n.broken = map[string]*simNetCard{}, map[string]*simJob{}, map[string]bool{}, map[string]bool{}
	}
	c := n.cards[name]
	if c == nil {
		c = &simNetCard{}
		n.cards[name] = c
	}
	return c
}

// simNetwork is a network as its card shows it.
type simNetwork struct {
	name    string
	devices []app.SimulatedDevice
	sites   []simSite
	running int
	packets uint64
	traps   uint32
	// live is how many live by themselves, and mishaps about how often one of them all
	// breaks down.
	live    int
	mishaps time.Duration
	// broken is how many of them have something broken down.
	broken int
}

type simSite struct {
	site int
	name string
}

// networksOf sorts the devices: those of each network, and the others.
func networksOf(devices []app.SimulatedDevice) (nets []*simNetwork, others []app.SimulatedDevice) {
	at := map[string]*simNetwork{}
	for _, d := range devices {
		if d.Network == "" {
			others = append(others, d)
			continue
		}
		n := at[d.Network]
		if n == nil {
			n = &simNetwork{name: d.Network}
			at[d.Network] = n
			nets = append(nets, n)
		}
		n.devices = append(n.devices, d)
		if len(d.Breakdowns) > 0 {
			n.broken++
		}
		if d.Pilot {
			n.live++
			n.mishaps, _ = time.ParseDuration(d.Mishaps)
		}
		if !slices.ContainsFunc(n.sites, func(s simSite) bool { return s.site == d.Site }) {
			// "Berlin, floor 2": what the generator writes as a location.
			city, _, _ := strings.Cut(d.Location, ",")
			n.sites = append(n.sites, simSite{d.Site, city})
		}
		if d.Running {
			n.running++
			n.packets += uint64(d.Packets)
			sent, _, _ := trapActivity(d.Traps)
			n.traps += sent
		}
	}
	for _, n := range nets {
		// Each breaks down as rarely as there are many of them.
		n.mishaps /= time.Duration(max(len(n.devices), 1))
	}
	return nets, others
}

// simFound says whether a device is one the search of the dialog is about.
func (u *ui) simFound(dev *app.SimulatedDevice) bool {
	what := strings.ToLower(strings.TrimSpace(u.sim.find.Text()))
	if what == "" {
		return true
	}
	for _, s := range []string{dev.Name, dev.Address, u.modelName(u.modelOf(dev.Model), dev.Model), dev.Location} {
		if strings.Contains(strings.ToLower(s), what) {
			return true
		}
	}
	return false
}

// simListed says whether a device has its row in the dialog.
func (u *ui) simListed(dev *app.SimulatedDevice) bool {
	searching := strings.TrimSpace(u.sim.find.Text()) != ""
	if u.nets.broken[dev.Network] && !searching {
		return len(dev.Breakdowns) > 0
	}
	return (searching || dev.Network == "" || u.nets.open[dev.Network]) && u.simFound(dev)
}

// --- Making one ---

// netSizes are how many devices a network may be given. A browser runs them all
// on the page's one thread.
var netSizes = func() []int {
	if runtime.GOOS == "js" {
		return []int{25, 50, 100}
	}
	return []int{25, 50, 100, 200, 300, 500}
}()

type netForm struct {
	name                                                 widget.Editor
	size, sites                                          kit.Select
	want                                                 int // sites
	live, quiet, outages, vpn, traps, targets, autoStart widget.Bool
	create, cancel                                       widget.Clickable
}

func (u *ui) newNetwork() {
	f := &netForm{want: 3}
	name := u.tr.T("native.simnet.defaultName")
	for n := 2; u.networkTaken(name); n++ {
		name = u.tr.T("native.simnet.defaultName") + " " + strconv.Itoa(n)
	}
	single(&f.name, name)
	f.size.Selected = slices.Index(netSizes, 100)
	f.quiet.Value, f.targets.Value, f.live.Value = true, true, true
	f.siteChoices()
	u.sim.network = f
}

func (u *ui) networkTaken(name string) bool {
	return u.nets.jobs[name] != nil || slices.ContainsFunc(u.sim.devices, func(d app.SimulatedDevice) bool { return d.Network == name })
}

func (f *netForm) devices() int { return netSizes[f.size.Selected] }

// siteChoices are the numbers of sites that many devices can be on, the one
// wanted chosen when it is one.
func (f *netForm) siteChoices() []string {
	least, most := simulator.NetworkSites(f.devices(), 1), simulator.NetworkSites(f.devices(), simulator.MaxNetworkSites)
	var out []string
	for n := least; n <= most; n++ {
		out = append(out, strconv.Itoa(n))
	}
	f.sites.Selected = min(max(f.want, least), most) - least
	return out
}

func (f *netForm) spec() app.SimulatedNetworkSpec {
	return app.SimulatedNetworkSpec{Name: strings.TrimSpace(f.name.Text()), Devices: f.devices(), Sites: simulator.NetworkSites(f.devices(), f.want),
		Live: f.live.Value, Quiet: f.quiet.Value, Outages: f.outages.Value, VPN: f.vpn.Value, Traps: f.traps.Value, Targets: f.targets.Value, AutoStart: f.autoStart.Value}
}

func (u *ui) updateNetForm(gtx C) {
	f := u.sim.network
	f.size.Update(gtx, len(netSizes))
	choices := f.siteChoices()
	if f.sites.Update(gtx, len(choices)) {
		f.want, _ = strconv.Atoi(choices[f.sites.Selected])
	}
	for _, b := range []*widget.Bool{&f.live, &f.quiet, &f.outages, &f.vpn, &f.traps, &f.targets, &f.autoStart} {
		b.Update(gtx)
	}
	if f.cancel.Clicked(gtx) {
		u.sim.network = nil
		return
	}
	spec := f.spec()
	if f.create.Clicked(gtx) && spec.Name != "" && !u.networkTaken(spec.Name) {
		u.sim.network = nil
		u.makeNetwork(spec)
	}
}

func (u *ui) netFormBody(gtx C) D {
	f := u.sim.network
	th, tr := u.th, u.tr
	c := th.C
	sizes := make([]string, len(netSizes))
	for i, n := range netSizes {
		sizes[i] = strconv.Itoa(n)
	}
	option := func(b *widget.Bool, label, hint string) layout.Widget {
		return func(gtx C) D {
			return u.rows(gtx, 3, th.Checkbox(b, label).Layout, func(gtx C) D {
				if hint == "" {
					return D{}
				}
				return layout.Inset{Left: 26}.Layout(gtx, th.Label(12, c.Muted, hint).Wrapped(4).Layout)
			})
		}
	}
	name := strings.TrimSpace(f.name.Text())
	parts := []layout.Widget{
		th.Label(13, c.TextLight, tr.T("native.simnet.intro")).Wrapped(8).Layout,
		u.labelledField(tr.T("simulator.field.name"), func(gtx C) D {
			field := th.Field(&f.name, tr.T("native.simnet.defaultName")).Wide(340)
			if !u.networkTaken(name) {
				return field.Layout(gtx)
			}
			return u.rows(gtx, 4, field.Layout, th.Label(12, c.Bad, tr.T("native.simnet.nameTaken")).Layout)
		}),
		func(gtx C) D {
			return kit.Flow(gtx, 20,
				func(gtx C) D {
					return u.labelled(gtx, tr.T("native.simnet.devices"), th.Select(&f.size, sizes...).Wide(160).Layout)
				},
				func(gtx C) D {
					return u.labelled(gtx, tr.T("native.simnet.sites"), th.Select(&f.sites, f.siteChoices()...).Wide(160).Layout)
				})
		},
		u.iconNote("server-cog", tr.T("native.simnet.memory", "size", networkMemory(f.devices()))),
		option(&f.targets, tr.T("native.simnet.targets"), tr.T("native.simnet.targetsHint")),
		option(&f.live, tr.T("native.simnet.live"), tr.T("native.simnet.liveHint")),
		option(&f.quiet, tr.T("native.simnet.quiet"), tr.T("native.simnet.quietHint")),
		option(&f.outages, tr.T("native.simnet.outages"), tr.T("native.simnet.outagesHint")),
		option(&f.vpn, tr.T("native.simnet.vpn"), tr.T("native.simnet.vpnHint")),
		option(&f.traps, tr.T("native.simnet.traps"), tr.T("native.simnet.trapsHint", "port", strconv.Itoa(u.trapPort()))),
		option(&f.autoStart, tr.T("simulator.field.autoStart"), ""),
	}
	return material.List(th.Material(), &u.sim.formList).Layout(gtx, len(parts), func(gtx C, i int) D {
		return layout.Inset{Left: 20, Right: 20, Top: 8, Bottom: 8}.Layout(gtx, parts[i])
	})
}

// networkMemory is about how many megabytes that many devices take: a switch more than a
// megabyte, a telephone a tenth of one.
func networkMemory(devices int) int { return (devices*3/4 + 5) / 10 * 10 }

func (u *ui) netFormActions(gtx C) D {
	f := u.sim.network
	name := strings.TrimSpace(f.name.Text())
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
		layout.Rigid(u.th.Button(&f.cancel, kit.Secondary, u.tr.T("common.cancel")).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(u.th.Button(&f.create, kit.Primary, u.tr.T("native.simnet.create")).WithIcon("play").
			Off(name == "" || u.networkTaken(name)).Layout),
	)
}

// --- What is done to one ---

// netJob does something to a network off the window's goroutine, saying how far
// it is; done is run on it once it ended.
func (u *ui) netJob(name string, total int, run func(ctx context.Context, progress func(app.SimulatedNetworkProgress)) func()) {
	u.nets.card(name)
	if u.nets.jobs[name] != nil {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	job := &simJob{total: total, stop: stop}
	u.nets.jobs[name] = job
	go func() {
		done := run(ctx, func(p app.SimulatedNetworkProgress) {
			u.m.post(func() { job.done, job.total = max(job.done, p.Done), p.Total })
		})
		stop()
		u.m.post(func() {
			delete(u.nets.jobs, name)
			// The targets may be others now.
			u.network.bookAt, u.known.bookAt = time.Time{}, time.Time{}
			u.m.refreshHead()
			if done != nil {
				done()
			}
			if u.sim.open {
				u.readSimulator(false)
			}
		})
	}()
}

func (u *ui) makeNetwork(spec app.SimulatedNetworkSpec) {
	src := u.app
	u.netJob(spec.Name, spec.Devices, func(ctx context.Context, progress func(app.SimulatedNetworkProgress)) func() {
		made, err := src.CreateSimulatedNetwork(ctx, spec, progress)
		if err != nil {
			u.m.tell(plainError(err), kit.StateBad)
			return nil
		}
		u.m.tell(message{key: "native.simnet.made", args: []any{"name", made.Name, "count", made.Started, "total", made.Devices}}, kit.StateGood)
		if made.Failed != "" && ctx.Err() == nil {
			u.m.tell(message{key: "native.simnet.failed", args: []any{"name", made.Name, "count", made.Devices - made.Started, "error", made.Failed}}, kit.StateBad)
		}
		if made.NoTargets != "" {
			u.m.tell(message{key: "native.simnet.noTargets", args: []any{"name", made.Name, "error", made.NoTargets}}, kit.StateBad)
		}
		return nil
	})
}

// updateNetworks reads the networks' cards.
func (u *ui) updateNetworks(gtx C) {
	d, src := &u.sim, u.app
	nets, _ := networksOf(d.devices)
	for name, job := range u.nets.jobs {
		if u.nets.card(name).cancel.Clicked(gtx) && job.stop != nil {
			job.stop()
		}
	}
	for _, n := range nets {
		c, name := u.nets.card(n.name), n.name
		if c.fold.Clicked(gtx) {
			u.nets.open[name] = !u.nets.open[name] && !u.nets.broken[name]
			delete(u.nets.broken, name)
		}
		if c.broken.Clicked(gtx) {
			u.nets.broken[name] = !u.nets.broken[name]
		}
		if n.broken == 0 {
			delete(u.nets.broken, name)
		}
		if c.export.Clicked(gtx) {
			d.asking, d.export = true, nil
			for _, dev := range n.devices {
				d.export = append(d.export, dev.ID)
			}
			d.list.Position = layout.Position{}
		}
		if u.nets.jobs[name] != nil {
			continue
		}
		if c.start.Clicked(gtx) {
			u.netJob(name, len(n.devices)-n.running, func(ctx context.Context, progress func(app.SimulatedNetworkProgress)) func() {
				if err := src.StartSimulatedNetwork(ctx, name, progress); err != nil {
					u.m.tell(plainError(err), kit.StateBad)
				}
				return nil
			})
		}
		if c.stop.Clicked(gtx) {
			u.netJob(name, 0, func(context.Context, func(app.SimulatedNetworkProgress)) func() {
				if err := src.StopSimulatedNetwork(name); err != nil {
					u.m.tell(plainError(err), kit.StateBad)
				}
				return nil
			})
		}
		live, mishaps := c.live.Update(gtx), c.mishaps.Update(gtx, len(netMishaps))
		if live || mishaps {
			on, every := c.live.Value, netMishaps[c.mishaps.Selected]
			u.netJob(name, 0, func(context.Context, func(app.SimulatedNetworkProgress)) func() {
				if err := src.PilotSimulatedNetwork(name, on, every); err != nil {
					u.m.tell(plainError(err), kit.StateBad)
				}
				return nil
			})
			continue
		}
		c.live.Value, c.mishaps.Selected = 2*n.live > len(n.devices), n.mishapsAt()
		if c.target.Clicked(gtx) {
			u.netJob(name, 0, func(context.Context, func(app.SimulatedNetworkProgress)) func() {
				targets, err := src.TargetSimulatedNetwork(name)
				if err != nil {
					u.m.tell(plainError(err), kit.StateBad)
				} else {
					u.m.tell(message{key: "native.simnet.targeted", args: []any{"name", name, "count", len(targets)}}, kit.StateGood)
				}
				return nil
			})
		}
		if c.toMap.Clicked(gtx) {
			u.netJob(name, 0, func(context.Context, func(app.SimulatedNetworkProgress)) func() {
				targets, err := src.TargetSimulatedNetwork(name)
				if err != nil {
					u.m.tell(plainError(err), kit.StateBad)
					return nil
				}
				return func() { u.mapSimulated(n, targets) }
			})
		}
		if c.del.Clicked(gtx) {
			if u.nets.confirm != name {
				u.nets.confirm = name
				continue
			}
			u.nets.confirm = ""
			u.netJob(name, 0, func(context.Context, func(app.SimulatedNetworkProgress)) func() {
				err := src.DeleteSimulatedNetwork(name)
				if err != nil {
					u.m.tell(plainError(err), kit.StateBad)
				} else {
					u.m.tell(message{key: "native.simnet.deleted", args: []any{"name", name}}, kit.StateGood)
				}
				return func() {
					delete(u.nets.open, name)
					if err == nil {
						u.network.topo.forgetSimulated(n)
					}
				}
			})
		}
	}
}

// targets are the devices of a network as targets are written: with their
// port, unless it is SNMP's.
func (n *simNetwork) targets() map[string]bool {
	out := make(map[string]bool, len(n.devices))
	for _, d := range n.devices {
		out[app.SimulatedTargetOf(d)] = true
	}
	return out
}

// mapSimulated shows the map of a network, made the first time: its devices, its
// subnets named by their site and what they are for, and read at once.
func (u *ui) mapSimulated(n *simNetwork, targets []string) {
	p := &u.network.topo
	p.ensure()
	name := cutName(n.name)
	i := slices.IndexFunc(p.doc.Maps, func(m *netMap) bool { return m.Some && m.Name == name })
	if i < 0 {
		if p.readMapsCount() >= maxMaps {
			u.m.tell(message{key: "native.map.tooMany", args: []any{"count", maxMaps}}, kit.StateBad)
			return
		}
		m := &netMap{ID: p.nextMapID(), Name: name, Some: true, Devices: targets}
		if slices.ContainsFunc(n.devices, func(d app.SimulatedDevice) bool { return d.VPN != "" }) {
			m.Layers = []string{layers.VPN} // without it, some of the sites are apart
		}
		p.addMap(m)
		i = slices.Index(p.doc.Maps, m)
	}
	if p.doc.Names == nil {
		p.doc.Names = map[string]string{}
	}
	for _, s := range n.sites {
		for _, sub := range simulator.SiteSubnets(s.site) {
			prefix := sub.Prefix.String()
			if p.doc.Names[prefix] == "" && len(p.doc.Names) < maxNetworks {
				p.doc.Names[prefix] = cutName(u.siteSubnetName(s.name, sub.Use))
			}
		}
	}
	m := p.doc.Maps[i]
	p.showMap(m)
	p.askNow = m.ID
	u.sim.open = false
	u.network.bookAt = time.Time{}
	u.network.view = netTopology
	u.tab.Selected = indexOf(tabNetwork)
}

func (u *ui) siteSubnetName(site, use string) string {
	switch use {
	case "users":
		use = u.tr.T("native.simnet.use.users")
	case "printers":
		use = u.tr.T("native.simnet.use.printers")
	case "voice":
		use = u.tr.T("native.simnet.use.voice")
	case "servers":
		use = u.tr.T("native.simnet.use.servers")
	default:
		use = u.tr.T("native.simnet.use.devices")
	}
	return site + " – " + use
}

// forgetSimulated takes a deleted network off the maps: the maps of its devices
// alone, what its devices said, and the names of its subnets.
func (p *topoPage) forgetSimulated(n *simNetwork) {
	p.ensure()
	gone := n.targets()
	shown := p.shown()
	p.doc.Maps = slices.DeleteFunc(p.doc.Maps, func(m *netMap) bool {
		if !m.Some {
			return false
		}
		had := len(m.Devices)
		m.Devices = slices.DeleteFunc(m.Devices, func(t string) bool { return gone[t] })
		return had > 0 && len(m.Devices) == 0
	})
	p.doc.Maps = readParts(p.doc.Maps) // nor what was made from them
	if p.readMapsCount() == 0 {
		p.doc.Maps = slices.Insert(p.doc.Maps, 0, &netMap{ID: "1"})
	}
	for t := range gone {
		delete(p.seen, t)
		delete(p.answers, t)
	}
	for _, s := range n.sites {
		for _, sub := range simulator.SiteSubnets(s.site) {
			delete(p.doc.Names, sub.Prefix.String())
		}
	}
	p.seenDirty, p.stale, p.remembered = true, true, nil
	if !slices.Contains(p.doc.Maps, shown) {
		p.showMap(p.doc.Maps[0])
	} else {
		p.loadSetup()
	}
	p.touch(0)
}

// --- Their cards ---

// networkParts are the networks in the dialog's list: a card each, its devices
// under it by site when it is unfolded, and one for a network being made.
func (u *ui) networkParts(nets []*simNetwork) []layout.Widget {
	var parts []layout.Widget
	searching := strings.TrimSpace(u.sim.find.Text()) != ""
	for name, job := range u.nets.jobs {
		if !slices.ContainsFunc(nets, func(n *simNetwork) bool { return n.name == name }) {
			parts = append(parts, func(gtx C) D { return u.networkCard(gtx, &simNetwork{name: name}, job) })
		}
	}
	for _, n := range nets {
		var rows []layout.Widget
		site := -1
		for _, dev := range n.devices {
			if !u.simListed(&dev) {
				continue
			}
			if dev.Site != site {
				site = dev.Site
				i := slices.IndexFunc(n.sites, func(s simSite) bool { return s.site == site })
				rows = append(rows, u.categoryTitle("network", n.sites[i].name))
			}
			rows = append(rows, func(gtx C) D { return u.simDeviceRow(gtx, dev) })
		}
		if searching && len(rows) == 0 {
			continue
		}
		parts = append(parts, func(gtx C) D { return u.networkCard(gtx, n, u.nets.jobs[n.name]) })
		for _, w := range rows {
			parts = append(parts, func(gtx C) D { return layout.Inset{Left: 18}.Layout(gtx, w) })
		}
	}
	if len(parts) > 0 {
		parts = append([]layout.Widget{u.categoryTitle("workflow", u.tr.T("native.simnet.title"))}, parts...)
	}
	return parts
}

func (u *ui) networkCard(gtx C, n *simNetwork, job *simJob) D {
	th, tr := u.th, u.tr
	c := th.C
	r := u.nets.card(n.name)
	total := len(n.devices)
	fold := "chevron-right"
	if u.nets.open[n.name] || u.nets.broken[n.name] {
		fold = "chevron-down"
	}
	about := []func(C) D{}
	if total > 0 {
		about = append(about, th.Label(12, c.Muted, tr.T("native.simnet.about", "count", total, "sites", len(n.sites))).Layout)
		state, col := tr.T("simulator.stopped"), c.Muted
		if n.running > 0 {
			state, col = tr.T("native.simnet.running", "count", n.running, "total", total), c.Good
		}
		about = append(about, th.Label(12, col, state).Layout)
		if n.running > 0 {
			about = append(about, th.Label(12, c.Muted, tr.T("simulator.packets", "count", int(n.packets))).Layout)
			if n.traps > 0 {
				about = append(about, th.Label(12, c.Muted, tr.T("simulator.traps.activity", "sent", int(n.traps))).Layout)
			}
		}
	}
	busy := job != nil
	left, right := []func(C) D{}, []func(C) D{}
	if total > 0 {
		if n.running < total {
			left = append(left, th.Button(&r.start, kit.Primary, tr.T("native.simnet.startAll")).WithIcon("play").Smaller().Off(busy).Layout)
		}
		if n.running > 0 {
			left = append(left, th.Button(&r.stop, kit.Secondary, tr.T("native.simnet.stopAll")).WithIcon("square").Smaller().Off(busy).Layout)
		}
		left = append(left,
			th.Button(&r.toMap, kit.Secondary, tr.T("native.simnet.openMap")).WithIcon("workflow").Smaller().Off(busy || n.running == 0).Layout,
			th.Button(&r.target, kit.Tertiary, tr.T("native.simnet.target")).WithIcon("target").Smaller().Off(busy).Layout)
		right = append(right, th.IconButton(&r.export, "download").Layout)
		if u.nets.confirm == n.name {
			right = append(right, th.Button(&r.del, kit.Danger, tr.T("simulator.confirmDelete")).Smaller().Off(busy).Layout)
		} else {
			right = append(right, th.IconButton(&r.del, "trash-2").Off(busy).Layout)
		}
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 12, Left: 12, Right: 12, Bottom: 2}.Layout(gtx, func(gtx C) D {
		parts := []layout.Widget{func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if total == 0 {
						return D{}
					}
					return layout.Inset{Right: 8}.Layout(gtx, th.IconButton(&r.fold, fold).Called(n.name).Folding(fold == "chevron-down").Layout)
				}),
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "network", 24, c.OID) }),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return u.rows(gtx, 3, th.Label(14, c.Text, n.name).Bold().Layout, func(gtx C) D { return kit.Flow(gtx, 10, about...) })
				}),
			)
		}}
		if job != nil {
			parts = append(parts, func(gtx C) D { return u.networkProgress(gtx, r, job) })
		}
		if total > 0 {
			parts = append(parts, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						d := kit.Flow(gtx, 6, left...)
						d.Size.X = gtx.Constraints.Max.X
						return d
					}),
					layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 4, right...) }),
				)
			}, func(gtx C) D {
				line := []func(C) D{th.Checkbox(&r.live, tr.T("native.simpilot.title")).Layout}
				if r.live.Value {
					names := []string{tr.T("native.simnet.mishaps.never"), tr.T("native.simnet.mishaps.tenMinutes"), tr.T("native.simnet.mishaps.hour"), tr.T("native.simnet.mishaps.sixHours"), tr.T("native.simnet.mishaps.day")}
					line = append(line, th.Select(&r.mishaps, names...).Wide(300).Called(tr.T("native.simpage.breakdowns")).Layout)
				}
				if n.broken > 0 {
					line = append(line, th.Button(&r.broken, kit.Tertiary, tr.T("native.simnet.broken", "count", n.broken)).WithIcon("triangle-alert").Smaller().On(u.nets.broken[n.name]).Layout)
				}
				return kit.Flow(gtx, 14, line...)
			})
		}
		return u.rows(gtx, 10, parts...)
	})
	call := m.Stop()
	rr := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Cell, rr, gtx.Dp(6))
	kit.Outline(gtx, c.Border, rr, gtx.Dp(6), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// networkProgress is how far the devices are started, and the way to stop there.
func (u *ui) networkProgress(gtx C, r *simNetCard, job *simJob) D {
	if job.total == 0 {
		return u.th.Label(12, u.th.C.Muted, u.tr.T("common.working")).Layout(gtx)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return u.progressBar(gtx, float32(job.done)/float32(job.total), u.tr.T("native.simnet.starting", "count", job.done, "total", job.total))
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(u.th.Button(&r.cancel, kit.Secondary, u.tr.T("common.stop")).Smaller().Layout),
	)
}
