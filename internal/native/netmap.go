package native

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
)

// The network maps, which stay (design/live-map.md): each a document's, with
// its devices, their places and its background; drawn from what every device
// last said, asked again at the period chosen while the map is shown, and
// coloured by what is wrong. topology.go draws them.

// mapSource is what the maps ask of the application.
type mapSource interface {
	ReadPorts(ctx context.Context, ports map[string][]int, before map[string]*traffic.Reading) (map[string]*traffic.Reading, error)
	ReadMap(ctx context.Context, round app.MapRound, progress func(app.TopologyProgress)) (app.MapReading, error)
	RouteTo(ctx context.Context, device string, to netip.Addr) (found []routes.Route, given bool, err error)
	ReadLayers(ctx context.Context, round app.LayerRound, said func(done, of int)) (map[string]app.LayerReading, error)
	OwnAddresses() []netip.Addr
	NameMachines(ctx context.Context, addresses []netip.Addr) map[netip.Addr]string
	TryMachines(ctx context.Context, addresses []netip.Addr, found func(ipscan.Host)) error
	DeviceAlerts(devices map[string][]string) (map[string]storage.SourceAlerts, error)
	AcknowledgeDevice(names []string, until string) error
}

// The documents: the maps, which a backup carries, and what the devices said
// last, which is read again.
const (
	mapsKey    = "snmplens_native_maps"
	mapSeenKey = "snmplens_native_map_seen"
)

const (
	maxMaps    = 64
	maxMapName = 60
	// maxSpots bounds the places a map remembers, those of devices no longer
	// on it included.
	maxSpots = 4000
	// maxNetworks bounds the networks given a name.
	maxNetworks = 1000
	// maxKey bounds what a group is known by: a site's words, at the longest.
	maxKey = 512
	// everyHop is the Depth of a map that follows its neighbours as far as
	// they go.
	everyHop = 4
	// linksEvery is how often the neighbours are walked, however often the
	// devices are asked: it costs a hundred times the question.
	linksEvery = 5 * time.Minute
	// tablesEvery is how often the switches' MAC tables are read, for the
	// devices no neighbour names: a Cisco switch's is one walk a VLAN.
	tablesEvery = 30 * time.Minute
	// alertsPause is the least time between two questions to the journal: a
	// storm of traps is journalled by the thousand.
	alertsPause = 2 * time.Second
	// nameSettles is how long a name is left alone before it is written.
	nameSettles = 600 * time.Millisecond
	// pictureArea is the drawing under a picture, in units: about the canvas,
	// so that a device is the same size on it as without one.
	pictureArea = 1200 * 800
)

// mapPeriods are how often the devices are asked, the first being never.
var mapPeriods = []time.Duration{0, 30 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// netMap is one map as it is kept.
type netMap struct {
	ID string `json:"id"`
	// Name is empty for the first map until it is given one.
	Name string `json:"name,omitempty"`
	// Part is what of another map this one is, nil for a whole one. Which devices
	// are on it is then that map's to say, and Some to HideHeard are of no use.
	Part *childPart `json:"part,omitempty"`
	// Some says that Devices are the only ones; without it, every target is on
	// the map, those added later too.
	Some    bool     `json:"some,omitempty"`
	Devices []string `json:"devices,omitempty"`
	// Depth is how far the neighbours are followed, Followed the devices that
	// were found so.
	Depth     int      `json:"depth,omitempty"`
	Followed  []string `json:"followed,omitempty"`
	HideHeard bool     `json:"hideHeard,omitempty"`
	// Group is what the devices are gathered by, one of mapGatherings.
	Group string `json:"group,omitempty"`
	// Told leaves out what the switches' MAC tables tell: only the links the
	// devices tell of themselves are drawn.
	Told bool `json:"told,omitempty"`
	// Shape is what the map is laid out as, one of mapShapes.
	Shape string `json:"shape,omitempty"`
	// Starts are the devices and the groups a person had the map laid out from,
	// the last chosen at the end, and From what it was laid out from the last time.
	Starts []string `json:"starts,omitempty"`
	From   []string `json:"from,omitempty"`
	// Joined draws the links between two groups as one line.
	Joined bool `json:"joined,omitempty"`
	// Folded are the groups drawn as one, by their keys: those of what the
	// devices are not gathered by now wait for it.
	Folded []string `json:"folded,omitempty"`
	// Traffic has the ports of the links read, for what goes through them.
	Traffic bool `json:"traffic,omitempty"`
	// Layers are what is drawn over the links, some of mapLayerList.
	Layers []string `json:"layers,omitempty"`
	// Core draws the switches and the routers alone.
	Core bool `json:"core,omitempty"`
	// Others has the places of the views that are not shown, by viewKey.
	Others  map[string]*mapPlaces `json:"others,omitempty"`
	Picture string                `json:"picture,omitempty"`
	// Spots are places in a drawing of W by H.
	W     float64            `json:"w,omitempty"`
	H     float64            `json:"h,omitempty"`
	Spots map[string]mapSpot `json:"spots,omitempty"`
	// Plan is what a person drew, for a map of a network that is not there yet, whose
	// document is another one (netplan.go).
	Plan *netPlan `json:"plan,omitempty"`
}

// netMaps is the document.
type netMaps struct {
	Every int       `json:"every,omitempty"` // seconds
	Shown string    `json:"shown,omitempty"`
	Maps  []*netMap `json:"maps"`
	// Names are the names given to networks and to the other groups, the same on
	// every map.
	Names map[string]string `json:"names,omitempty"`
	// Views are the ways to look at a map a person kept, the same on every map.
	Views []mapView `json:"views,omitempty"`
	// Still draws what changes at once, with no animation.
	Still bool `json:"still,omitempty"`
	// Speeds are the real speeds of the links whose ports could carry more, by
	// the address and the port of a device that is asked.
	Speeds map[string]mapSpeed `json:"speeds,omitempty"`
	// Cables are what is said of the cables, in a document of their own.
	Cables app.CableNotes `json:"-"`
}

// mapSeen is what a device said the last time it answered, and when.
type mapSeen = app.MapSeen

// readNetMaps reads the document, what is out of bounds taken as absent: a
// backup may have been written by anybody.
func readNetMaps(raw string) netMaps {
	var d netMaps
	if raw == "" || json.Unmarshal([]byte(raw), &d) != nil {
		d = netMaps{}
	}
	if !slices.Contains(mapPeriods, time.Duration(d.Every)*time.Second) {
		d.Every = 0
	}
	ids := map[string]bool{}
	d.Maps = slices.DeleteFunc(d.Maps, func(m *netMap) bool {
		if m == nil || m.ID == "" || ids[m.ID] || m.Plan != nil {
			return true
		}
		ids[m.ID] = true
		return false
	})
	d.Maps = readParts(d.Maps[:min(len(d.Maps), maxMaps)])
	for prefix, name := range d.Names {
		if name = cutName(name); name == "" || len(d.Names) > maxNetworks {
			delete(d.Names, prefix)
		} else {
			d.Names[prefix] = name
		}
	}
	d.Views = readViews(d.Views)
	maps.DeleteFunc(d.Speeds, func(_ string, s mapSpeed) bool {
		mbps := func(v float64) bool { return v >= 0 && v <= maxMbps }
		return len(d.Speeds) > maxSpeeds || !mbps(s.Out) || !mbps(s.In) || s.Out+s.In == 0
	})
	for _, m := range d.Maps {
		m.Name = cutName(m.Name)
		m.Depth = min(max(m.Depth, 0), everyHop)
		m.Layers = readLayers(m.Layers)
		if !slices.Contains(mapShapes, m.Shape) {
			m.Shape = shapeOrganic
		}
		m.W, m.H, m.Spots = readSpots(m.W, m.H, m.Spots, len(m.Folded) > 0)
		if !slices.Contains(mapGatherings, m.Group) {
			m.Group = byNetwork
		}
		m.Folded = slices.DeleteFunc(m.Folded, func(key string) bool { return key == "" || len(key) > maxKey })
		m.Folded = m.Folded[:min(len(m.Folded), maxNetworks)]
		m.Starts, m.From = readStarts(m.Starts), readStarts(m.From)
		for key, o := range m.Others {
			if o == nil || !isView(key) {
				delete(m.Others, key)
				continue
			}
			o.W, o.H, o.Spots = readSpots(o.W, o.H, o.Spots, len(m.Folded) > 0)
			o.From = readStarts(o.From)
			if !slices.Contains(mapShapes, o.Shape) {
				o.Shape = shapeOrganic
			}
		}
	}
	if len(d.Maps) == 0 {
		d.Maps = []*netMap{{ID: "1"}}
	}
	return d
}

// readStarts are what a map is laid out from, those no device can be left out.
func readStarts(list []string) []string {
	list = slices.DeleteFunc(list, func(id string) bool { return id == "" || len(id) > maxKey })
	return list[max(0, len(list)-maxStarts):]
}

// readSpots are places in a drawing, none when its size is not one.
func readSpots(w, h float64, spots map[string]mapSpot, folded bool) (float64, float64, map[string]mapSpot) {
	size := func(f float64) bool { return f >= 100 && f <= 1e6 }
	if !size(w) || !size(h) {
		return 0, 0, nil
	}
	// The devices of a group folded near an edge may be past it.
	pastW, pastH := 0.0, 0.0
	if folded {
		pastW, pastH = w, h
	}
	for id, s := range spots {
		s.X, s.Y = min(max(s.X, -pastW), w+pastW), min(max(s.Y, -pastH), h+pastH)
		spots[id] = s
	}
	return w, h, spots
}

// cutName is a name as it is kept.
func cutName(name string) string {
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > maxMapName {
		return strings.TrimSpace(string(r[:maxMapName]))
	}
	return name
}

func readMapSeen(raw string) map[string]*mapSeen {
	seen := map[string]*mapSeen{}
	if raw != "" && json.Unmarshal([]byte(raw), &seen) != nil {
		return map[string]*mapSeen{}
	}
	for address, s := range seen {
		if s == nil {
			delete(seen, address)
			continue
		}
		s.Address = address
	}
	return seen
}

// mapsState is what the page keeps beside the drawing.
type mapsState struct {
	doc  netMaps
	seen map[string]*mapSeen
	// adopted says the documents were read: nothing is written before.
	adopted bool
	// dirtyAt is when the maps are to be written, zero when they are; the
	// writes go one after the other.
	dirtyAt   time.Time
	seenDirty bool
	// remembered is the network those make, nil until somebody asks what stops with some of it.
	remembered *topology.Remembered
	keeping    mapKeeping
	// docs are the documents as they were last read or written here, docsWas as they
	// would be written had nothing changed since, and others says that somebody else has
	// changed one; following is the reading of them.
	docs, docsWas     mapDocs
	others, following bool
	plan              planPage

	// answers has the devices asked since the window opened, with "" or why
	// each did not answer.
	answers map[string]string
	// ended and walked are when each map was last asked about, and its links
	// read; moved are those a device of which stopped or began to answer
	// since.
	ended, walked map[string]time.Time
	// tabled is when the switches' tables were last read.
	tabled map[string]time.Time
	// told are the maps whose devices a server has said what it knows of, whatever
	// the period they are asked at.
	told     map[string]bool
	moved    map[string]bool
	warnings map[string][]string
	// unanswered are the neighbours of each map that did not answer when they
	// were followed: they are asked again when the person asks.
	unanswered map[string]map[string]string
	// reading stops the round under way, round tells it from one given up.
	reading context.CancelFunc
	round   int
	// began is when it did, byHand that a person asked for it.
	began  time.Time
	byHand bool
	// askNow is a map to be asked about as soon as its devices are among the
	// targets read.
	askNow   string
	progress *app.TopologyProgress

	alerts                 map[string]storage.SourceAlerts
	alertsStale, alertsAsk bool
	alertsNext, visited    time.Time

	// The settings of the map shown, open or folded away.
	choice, every          kit.Select
	setup, add, addPicture widget.Clickable
	remove, yes, no        widget.Clickable
	open, removing         bool
	name                   widget.Editor
	seeds                  targetPick
	depth, picture         kit.Select
	by, shape              kit.Choice
	byTip                  kit.Tip
	heard, moves           widget.Bool
	tables                 widget.Bool
	pictures               []string
	refresh, stop          widget.Clickable
	bar                    mapBar
	relayout, undo         widget.Clickable
	join                   widget.Clickable
	joinTip                kit.Tip
	before                 *netMap // as it was before it was laid out again
	ack, toEvents, sheet   widget.Clickable
	everyTip               kit.Tip
	init                   bool
}

func (p *mapsState) ensure() {
	if p.init {
		return
	}
	p.init = true
	p.name.SingleLine = true
	p.answers, p.moved, p.warnings = map[string]string{}, map[string]bool{}, map[string][]string{}
	p.ended, p.walked, p.tabled = map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}
	p.unanswered, p.told = map[string]map[string]string{}, map[string]bool{}
	if p.doc.Maps == nil {
		p.adoptDoc(readNetMaps(""), map[string]*mapSeen{})
	}
}

func (p *mapsState) adoptDoc(doc netMaps, seen map[string]*mapSeen) {
	p.doc, p.seen, p.remembered = doc, seen, nil
	p.every.Selected = max(0, slices.Index(mapPeriods, time.Duration(doc.Every)*time.Second))
	p.loadSetup()
}

// adopt takes the documents read, on the window's goroutine: at start, and
// again after a restore. text is what the maps were read from, and plans the plans.
func (p *topoPage) adopt(doc netMaps, seen map[string]*mapSeen, docs mapDocs) {
	p.ensure()
	p.giveUp()
	p.readFrom(doc, docs)
	p.plan.forget("")
	p.adoptDoc(doc, seen)
	p.adopted, p.stale, p.fresh = true, true, true
}

// shown is the map shown: there is always one.
func (p *mapsState) shown() *netMap {
	for _, m := range p.doc.Maps {
		if m.ID == p.doc.Shown {
			return m
		}
	}
	return p.doc.Maps[0]
}

// loadSetup fills the settings from the map shown.
func (p *mapsState) loadSetup() {
	m := p.shown()
	p.choice.Selected = slices.Index(p.doc.Maps, m)
	p.name.SetText(m.Name)
	p.seeds.every, p.seeds.explicit, p.seeds.on = true, m.Some, map[string]bool{}
	for _, d := range m.Devices {
		p.seeds.on[d] = true
	}
	p.depth.Selected, p.heard.Value = m.Depth, !m.HideHeard
	p.shape.Selected = max(0, slices.Index(mapShapes, m.Shape))
	p.by.Selected = max(0, slices.Index(mapGatherings, m.Group))
	p.moves.Value, p.tables.Value = !p.doc.Still, !m.Told
	p.removing, p.before = false, nil
	p.loadPicture()
}

// loadPicture finds the map's background among those there are.
func (p *mapsState) loadPicture() {
	m := p.shown()
	if m.Picture != "" && !slices.Contains(p.pictures, m.Picture) {
		p.pictures = append(p.pictures, m.Picture)
	}
	p.picture.Selected = slices.Index(p.pictures, m.Picture) + 1
	if m.Picture == "" {
		p.picture.Selected = 0
	}
}

// devicesOf are the devices of a map, in the order of the targets.
func (p *topoPage) devicesOf(m *netMap) []string {
	if m.Plan != nil {
		return nil // nothing is asked of a plan
	}
	if m.Part != nil {
		return slices.Clone(p.partAsks) // the map shown: no other is asked about
	}
	if !m.Some {
		return slices.Clone(p.targets)
	}
	on := make(map[string]bool, len(m.Devices))
	for _, d := range m.Devices {
		on[d] = true
	}
	return slices.DeleteFunc(slices.Clone(p.targets), func(t string) bool { return !on[t] })
}

func (u *ui) topoUpdate(gtx C, book *app.TargetBook) {
	p := &u.network.topo
	p.ensure()
	if p.farName == nil {
		p.farName = u.nameFar
	}
	targets, labels := enabledTargets(book)
	p.known = p.known[:0]
	for _, t := range book.List {
		p.known = append(p.known, t.Address)
	}
	if !slices.Equal(targets, p.targets) || !maps.Equal(labels, p.labels) {
		p.targets, p.labels, p.stale = targets, labels, true
	}
	p.takeBook(book)
	u.barUpdate(gtx)
	u.mapChoice(gtx)
	u.planNewUpdate(gtx)
	if p.open {
		u.mapSetupUpdate(gtx)
	}
	if p.planned() {
		u.planPageUpdate(gtx)
		return
	}
	u.watchUpdate(gtx)
	u.mapMenuUpdate(gtx)
	if p.graph != nil {
		u.foldUpdate(gtx)
		u.tourUpdate(gtx)
		u.childUpdate(gtx)
		u.startUpdate(gtx)
	}
	u.focusUpdate(gtx)
	u.mapWatchUpdate(gtx)
	if p.graph != nil {
		u.cablesUpdate(gtx)
		u.loadUpdate(gtx)
	}
	u.layersUpdate(gtx)
	u.viewsUpdate(gtx)
	if p.stale || p.graph == nil {
		p.redraw()
	}
	u.lookProposed()
	if p.stale {
		p.redraw()
	}
	p.lookOn(gtx.Now)
	u.fallAsked(gtx.Now)
	u.mapRounds(gtx)
	u.trafficRounds(gtx)
	u.mapAlerts(gtx)

	u.farUpdate(gtx)
	u.mapNetworkUpdate(gtx)
	u.mapFindUpdate(gtx)
	u.mapPathUpdate(gtx)
	if p.stale {
		p.redraw() // one of them went to another map: this one's devices are not to be placed on it
	}
	n := p.byID[p.selected]
	if p.addTarget.Clicked(gtx) && n != nil && n.Address != "" {
		u.addFound(n.Address, "", app.FromMap)
		if m := p.lineage(p.shown())[0]; m.Some {
			m.Devices = append(m.Devices, n.Address)
			p.loadSetup()
			p.mapChanged(m)
		}
	}
	if p.sheet.Clicked(gtx) && n != nil && n.Address != "" {
		u.openSheet(n.Address, "")
	}
	if p.toEvents.Clicked(gtx) && n != nil {
		u.showEventsOf(n.Address)
	}
	if p.ack.Clicked(gtx) && n != nil {
		u.acknowledgeDevice(n.ID)
	}
	if p.by.Update(gtx) {
		p.showView(p.shown().Core, mapGatherings[p.by.Selected])
	}
	if shaped := p.shape.Update(gtx); p.relayout.Clicked(gtx) || shaped {
		p.layAnew()
	}
	if p.join.Clicked(gtx) {
		p.shown().Joined = !p.shown().Joined
		p.touch(0)
	}
	if p.undo.Clicked(gtx) && p.before != nil {
		m := p.shown()
		p.sway = nil
		m.W, m.H, m.Spots, m.Shape = p.before.W, p.before.H, p.before.Spots, p.before.Shape
		m.Starts, m.From = p.before.Starts, p.before.From
		p.shape.Selected = max(0, slices.Index(mapShapes, m.Shape))
		p.before, p.fresh = nil, true
		p.touch(0)
	}
	u.moreUpdate(gtx)
}

func (u *ui) moreUpdate(gtx C) {
	if u.network.topo.out.toggle.Clicked(gtx) {
		u.openExport()
	}
	if u.aside.detach.Clicked(gtx) {
		u.m.post(u.detachMap) // this frame still draws it here
	}
}

// planPageUpdate is topoUpdate for a plan: nothing on it is asked, nor watched.
func (u *ui) planPageUpdate(gtx C) {
	p := &u.network.topo
	u.mapMenuUpdate(gtx)
	u.focusUpdate(gtx)
	u.planUpdate(gtx)
	if p.stale || p.graph == nil {
		p.redraw()
	}
	u.lookProposed()
	if p.stale {
		p.redraw()
	}
	p.lookOn(gtx.Now)
	u.fallAsked(gtx.Now)
	u.mapNetworkUpdate(gtx)
	u.mapFindUpdate(gtx)
	if p.stale {
		p.redraw()
	}
	u.moreUpdate(gtx)
}

// layAnew lays the whole map out again, in the shape chosen.
func (p *topoPage) layAnew() {
	p.rest()
	p.sway = nil
	if p.only != nil {
		p.only, p.stale = nil, true
	}
	m := p.shown()
	p.before = &netMap{W: m.W, H: m.H, Spots: maps.Clone(m.Spots), Shape: m.Shape, Starts: slices.Clone(m.Starts), From: m.From}
	m.Shape = mapShapes[p.shape.Selected]
	m.W, m.H, m.Spots, p.fresh = 0, 0, nil, true
	p.touch(0)
}

// showMap goes to another map, and gives up the round of the one left.
func (p *topoPage) showMap(m *netMap) {
	p.giveUp()
	p.trace.forget()
	p.rest()
	p.sway = nil
	p.flow.forget()
	p.layers.giveUp()
	p.layers.forgetCounts()
	p.doc.Shown = m.ID
	p.forgetCame()
	p.views.goTo, p.views.again = "", chosen{}
	p.asOf(m)
	p.loadSetup()
	p.choose(chosen{})
	p.only, p.falls, p.opened, p.partAsks = nil, nil, nil, nil
	p.drag, p.stale, p.fresh, p.placedIn = nil, true, true, nil
	p.toFit = m.Part != nil || m.Plan != nil // its drawing is as large as what shows it, however few they are
	p.plan.letGo()
	p.showBeside(false)
	p.touch(0)
}

func (p *mapsState) giveUp() {
	if p.reading != nil {
		p.reading()
		p.reading, p.progress = nil, nil
		p.round++
	}
}

// mapChoice reads the toolbar: which map, how often, and whether its settings
// are open.
func (u *ui) mapChoice(gtx C) {
	p := &u.network.topo
	if p.choice.Update(gtx, len(p.doc.Maps)) {
		p.showMap(p.doc.Maps[p.choice.Selected])
	}
	if p.every.Update(gtx, len(mapPeriods)) {
		p.doc.Every = int(mapPeriods[p.every.Selected] / time.Second)
		p.touch(0)
	}
	if p.setup.Clicked(gtx) {
		p.open = !p.open
		p.bar.pop.Close()
		if p.open {
			u.listPictures("")
		}
	}
}

// listPictures reads the backgrounds there are, and has the map take one.
func (u *ui) listPictures(take string) {
	p := &u.network.topo
	src := u.app
	go func() {
		list := src.ListMapAssets()
		u.m.post(func() {
			p.pictures = nil
			for _, a := range list {
				if a.Error == "" {
					p.pictures = append(p.pictures, a.Name)
				}
			}
			if take != "" && slices.Contains(p.pictures, take) {
				p.takePicture(take)
			}
			p.loadPicture()
		})
	}()
}

func (p *topoPage) takePicture(name string) {
	if m := p.shown(); m.Picture != name {
		m.Picture, p.fresh = name, true
		p.toFit = p.toFit || m.Plan != nil
		p.touch(0)
	}
}

// mapSetupUpdate reads the settings of the map shown, each written as it is
// changed.
func (u *ui) mapSetupUpdate(gtx C) {
	p := &u.network.topo
	m := p.shown()
	if name := cutName(p.name.Text()); name != m.Name {
		m.Name = name
		p.touch(nameSettles)
	}
	if m.Plan != nil {
		u.mapDrawingUpdate(gtx)
		return
	}
	was := p.seeds.list(p.targets)
	p.seeds.read(gtx, u.network.book, p.targets, false)
	if now := p.seeds.list(p.targets); !slices.Equal(was, now) {
		// Every target is every one, those added later too.
		p.seeds.explicit = len(now) < len(p.targets)
		m.Some, m.Devices = p.seeds.explicit, nil
		if m.Some {
			m.Devices = now
		}
		p.mapChanged(m)
	}
	if p.depth.Update(gtx, everyHop+1) {
		if m.Depth = p.depth.Selected; m.Depth == 0 {
			m.Followed = nil
		}
		p.mapChanged(m)
	}
	if p.heard.Update(gtx) {
		m.HideHeard, p.stale = !p.heard.Value, true
		p.touch(0)
	}
	if p.tables.Update(gtx) {
		m.Told, p.stale = !p.tables.Value, true
		p.touch(0)
	}
	u.mapDrawingUpdate(gtx)
	if p.add.Clicked(gtx) && p.readMapsCount() < maxMaps {
		u.addPlainMap()
	}
}

// mapDrawingUpdate reads what the settings of a map and those of a plan have in common.
func (u *ui) mapDrawingUpdate(gtx C) {
	p := &u.network.topo
	m := p.shown()
	if p.moves.Update(gtx) {
		p.doc.Still = !p.moves.Value
		p.touch(0)
	}
	if p.picture.Update(gtx, len(p.pictures)+1) {
		name := ""
		if i := p.picture.Selected; i > 0 {
			name = p.pictures[i-1]
		}
		p.takePicture(name)
	}
	if p.addPicture.Clicked(gtx) && u.files != nil {
		u.addMapPicture()
	}
	if p.remove.Clicked(gtx) {
		p.removing = true
	}
	if p.no.Clicked(gtx) {
		p.removing = false
	}
	if p.yes.Clicked(gtx) && p.removing && p.removable(m) {
		p.dropMap(m)
	}
}

// removable says that a map is left once one is taken away with those made from it.
func (p *mapsState) removable(m *netMap) bool {
	return m.Plan != nil || p.readMapsCount() > 1+len(p.descendants(m))
}

func (p *mapsState) nextMapID() string {
	last := 0
	for _, m := range p.doc.Maps {
		n, _ := strconv.Atoi(m.ID)
		last = max(last, n)
	}
	return strconv.Itoa(last + 1)
}

// mapChanged is a map whose devices are not the same: its links are read at
// the next round, and the one under way was asked about others.
func (p *topoPage) mapChanged(m *netMap) {
	p.giveUp()
	p.layers.giveUp()
	p.readAgain(m)
	p.stale = true
	p.touch(0)
}

// readAgain has the devices of a map asked again, and their links read.
func (p *topoPage) readAgain(m *netMap) {
	delete(p.walked, m.ID)
	delete(p.ended, m.ID)
	delete(p.unanswered, m.ID)
	delete(p.told, m.ID)
}

func (u *ui) addMapPicture() {
	files, src := u.files, u.app
	title := u.tr.T("native.map.addPicture")
	go func() {
		paths, err := files.OpenFiles(app.FileDialog{Title: title,
			Filters: []app.FileFilter{{DisplayName: "PNG, JPEG, GIF", Pattern: "*.png;*.jpg;*.jpeg;*.gif"}}})
		if err != nil {
			u.failed(err)
			return
		}
		take := ""
		for _, r := range src.ImportMapAssets(paths) {
			if r.Success {
				take = r.FileName
			} else {
				u.m.tell(message{text: r.FileName + ": " + cmpOr(u.refusal(r.Code), r.Error)}, kit.StateBad)
			}
		}
		if take != "" {
			u.m.post(func() {
				u.backgroundsMoved()
				u.listPictures(take)
			})
		}
	}()
}

// drawnFrom draws a map that is no part of another from what its devices last said:
// all of it, with who each address asked turned out to be.
func (p *topoPage) drawnFrom(from *netMap) (g topology.Graph, seen []topology.Sighting, devices, at []string) {
	devices = p.devicesOf(from)
	for _, f := range from.Followed {
		if !slices.Contains(devices, f) {
			devices = append(devices, f)
		}
	}
	seen = make([]topology.Sighting, len(devices))
	for i, address := range devices {
		if k := p.seen[address]; k != nil {
			seen[i] = k.Sighting
		}
		seen[i].Address = address
		seen[i].Silent = silentWhy(p.answers[address])
		if from.Told {
			seen[i].Behind = nil
		}
	}
	g, at = topology.Draw(seen)
	p.addresses, p.asked, p.was = map[string][]string{}, map[string][]string{}, map[string][]string{}
	for i, id := range at {
		p.asked[id] = append(p.asked[id], seen[i].Address)
		p.addresses[id] = append(append(p.addresses[id], seen[i].Address), seen[i].Addresses...)
		p.was[id] = append(p.was[id], seen[i].HeardAs()...)
	}
	p.was = onesOwn(p.was)
	if from.HideHeard {
		g.Nodes = slices.DeleteFunc(g.Nodes, func(n topology.Node) bool { return !n.Managed })
		g.Links = slices.DeleteFunc(g.Links, func(l topology.Link) bool { return p.asked[l.A] == nil || p.asked[l.B] == nil })
	}
	return g, seen, devices, at
}

// onesOwn leaves out of what each device was called what two were: several switches of one
// name were one node while they were only heard of, whose place is neither's.
func onesOwn(was map[string][]string) map[string][]string {
	of, shared := map[string]string{}, map[string]bool{}
	for id, names := range was {
		for _, name := range names {
			if other, ok := of[name]; ok && other != id {
				shared[name] = true
			}
			of[name] = id
		}
	}
	for id, names := range was {
		was[id] = slices.DeleteFunc(names, func(name string) bool { return shared[name] })
	}
	return was
}

// redraw draws the map shown from what its devices last said.
func (p *topoPage) redraw() {
	p.stale = false
	m := p.shown()
	if m.Plan != nil {
		p.redrawPlan(m)
		return
	}
	g, seen, devices, at := p.drawnFrom(p.lineage(m)[0])
	p.sortNetworks(g, seen, at)
	p.part = p.partOf(m, g, devices, at)
	p.drawLayers(&g, devices, at)
	p.sortNetworks(g, seen, at) // with whoever the layers lead to
	whole := g
	p.entire, p.everyone, p.drawings = &whole, nil, p.drawings+1
	if p.part != nil {
		p.everyone = make(map[string]*topology.Node, len(whole.Nodes))
		for i := range whole.Nodes {
			p.everyone[whole.Nodes[i].ID] = &whole.Nodes[i]
		}
		p.cutOut(&g)
	}
	p.rank(&g)
	by := m.Group
	if by == bySwitch && m.Core {
		by = byNothing // each would be alone in its own
	}
	p.gather(&g, &whole, by)
	if !m.layer(layers.Vlans) {
		for i := range g.Links {
			g.Links[i].VLANs = nil // read for what they are gathered by, and not drawn
		}
		p.vlans = nil
	}
	p.tintNets()
	p.graph = p.sift(&g)
	p.findSpot()
	p.lanes = lanesOf(p.laid().Links)
	p.spread()
	p.rings = p.bundled()
	p.findCuts()
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if !n.Managed && n.Address != "" {
			p.was[n.ID] = append(p.was[n.ID], topology.WalkedAs(n.Address))
		}
	}
	p.fresh, p.alertsStale, p.flow.stale = true, true, true
	p.layTrace()
}

// outgrown is how much wider a drawing must have to be before it is made so.
const outgrown = 1.15

// grow makes the drawing k times as wide and as high, for the devices it did
// not have when its size was chosen. What is on it stays arranged as it was: in
// the middle, or at the same spots of the picture.
func (m *netMap) grow(k float64) {
	w, h := m.W*k, m.H*k
	for id, s := range m.Spots {
		if m.Picture != "" {
			s.X, s.Y = s.X*k, s.Y*k
		} else {
			s.X, s.Y = s.X+(w-m.W)/2, s.Y+(h-m.H)/2
		}
		m.Spots[id] = s
	}
	m.W, m.H = w, h
}

// settle gives every device its place, on a drawing of the canvas's size when
// the map is laid out whole; w and h are the canvas's, in dp.
func (u *ui) settle(w, h float64) {
	p := &u.network.topo
	m := p.shown()
	p.fresh = false
	w, h = max(w, 100), max(h, 100)
	if pic := u.picture(m.Picture); pic != nil && pic.ready {
		s := pic.src.Src.Size()
		aspect := float64(s.X) / float64(max(s.Y, 1))
		w, h = math.Sqrt(pictureArea*aspect), math.Sqrt(pictureArea/aspect)
		if m.H == 0 || math.Abs(m.W/m.H-aspect) > 1e-6 {
			nw, nh := mapSize(len(p.graph.Nodes), w, h)
			for id, s := range m.Spots {
				s.X, s.Y = s.X*nw/m.W, s.Y*nh/m.H
				m.Spots[id] = s
			}
			m.W, m.H = nw, nh
			p.touch(0)
		}
	} else if pic != nil && !pic.missing {
		p.fresh = true // once the picture is read
	}
	if m.Spots == nil {
		m.Spots = map[string]mapSpot{}
	}
	if m.Plan != nil {
		if len(m.Spots) == 0 && len(p.graph.Nodes) > 0 {
			p.layPlan(m, w, h)
		} else {
			p.settlePlan(m, w, h)
		}
		return
	}
	for _, n := range p.graph.Nodes {
		if _, ok := m.Spots[n.ID]; ok {
			continue
		}
		for _, was := range p.was[n.ID] {
			if s, ok := m.Spots[was]; ok {
				m.Spots[n.ID] = s
				break
			}
		}
	}
	of, g := p.groupOf, p.laid()
	if !m.gathered() {
		of = nil
	}
	p.foldSpots(m)
	var places map[string]mapSpot
	if p.anew(m, of) {
		if start := p.startNodes(); of != nil || m.Shape != shapeOrganic || len(p.graph.Nodes) > crowded || len(start) > 0 {
			l := layOutNetworks(g, linkedTo(g), of, m.Shape, start, p.racked(), w, h)
			places, m.W, m.H = l.places, w*l.k, h*l.k
			p.startedFrom(l.from, l.lost)
		} else {
			m.From = nil
			m.W, m.H = mapSize(len(p.graph.Nodes), w, h)
			places = layOut(*p.graph, linkedTo(*p.graph), m.W, m.H)
		}
		m.Spots, p.hues = map[string]mapSpot{}, nil
		p.touch(0)
	} else {
		for _, id := range p.strays(m, of) {
			delete(m.Spots, id)
			p.touch(0)
		}
		missing := slices.ContainsFunc(p.graph.Nodes, func(n topology.Node) bool { _, ok := m.Spots[n.ID]; return !ok })
		if k := math.Sqrt(mapRoom(len(p.graph.Nodes)) / (m.W * m.H)); missing && k > outgrown {
			m.grow(k)
			p.touch(0)
		}
		if p.opening {
			p.roomFor(m, of)
		}
		places = placeDevices(g, m.Spots, of, m.W, m.H)
	}
	p.placedIn, p.opening = of, false
	p.findStarts()
	p.w, p.h, p.pos = m.W, m.H, make(map[string]*topoPoint, len(p.graph.Nodes))
	for id, s := range places {
		p.pos[id] = &topoPoint{s.X, s.Y}
		if m.Spots[id] != s {
			m.Spots[id] = s
			p.touch(0)
		}
	}
	if p.sway != nil && p.sway.w == p.w && p.sway.h == p.h {
		p.sway.put(p) // a round that ends while something is held does not put it back
	}
	p.followFolds()
	p.colourGroups()
	if len(m.Spots) > maxSpots {
		maps.DeleteFunc(m.Spots, func(id string, _ mapSpot) bool { return p.byID[id] == nil })
	}
}

// moveTo is a device put somewhere by hand.
func (p *topoPage) moveTo(id string, at topoPoint) {
	p.pos[id] = &at
	p.shown().Spots[id] = mapSpot{X: at.X, Y: at.Y, Hand: true}
	p.before = nil
	p.touch(0)
}

// mapRounds asks the devices when it is time to, and when told to.
func (u *ui) mapRounds(gtx C) {
	p := &u.network.topo
	m := p.shown()
	if p.stop.Clicked(gtx) && p.reading != nil {
		p.giveUp()
		p.ended[m.ID] = time.Now()
	}
	devices := p.devicesOf(m)
	now := p.askNow == m.ID && len(devices) > 0 && p.adopted
	if now {
		p.askNow = ""
	}
	// One the period began gives way to the one asked for.
	if (p.refresh.Clicked(gtx) || now) && (p.reading == nil || !p.byHand) && len(devices) > 0 {
		p.giveUp()
		u.readMap(m, devices, true, true)
		return
	}
	if p.reading != nil || len(devices) == 0 || !p.adopted || u.away() {
		return
	}
	every := mapPeriods[p.every.Selected]
	if u.team.now.Joined && !p.told[m.ID] {
		// What the server knows of them, which this window has kept nothing of.
		p.told[m.ID] = true
		u.readMap(m, devices, true, false)
		return
	}
	if every == 0 {
		return
	}
	if due := p.ended[m.ID].Add(every); gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	u.readMap(m, devices, p.moved[m.ID] || gtx.Now.Sub(p.walked[m.ID]) >= linksEvery, false)
}

// readMap is a round: every device asked, and with links the neighbours of
// those that answer walked. asked is one the person asked for.
func (u *ui) readMap(m *netMap, devices []string, links, asked bool) {
	p := &u.network.topo
	if !links && m.Part == nil {
		for _, f := range m.Followed {
			if !slices.Contains(devices, f) {
				devices = append(devices, f)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.reading, p.progress = cancel, nil
	p.began, p.byHand = time.Now(), asked
	p.round++
	var except []string
	if !asked {
		except = slices.Sorted(maps.Keys(p.unanswered[m.ID]))
	} else {
		p.layers.askAgain(m)
		p.plugged.forget()
	}
	ask := app.MapRound{Devices: devices, Links: links, Hops: m.Depth,
		// A few of the switches would put what hangs from the others on them.
		Tables: links && !m.Told && m.Part == nil && (asked || time.Since(p.tabled[m.ID]) >= tablesEvery), Except: except}
	if m.Depth == everyHop {
		ask.Hops = app.EveryHop
	}
	if !asked {
		// Another window of a server may have asked just now.
		if ask.Oldest = mapPeriods[p.every.Selected] / 2; ask.Oldest == 0 {
			ask.Oldest = linksEvery
		}
	}
	round, id, src := p.round, m.ID, u.app
	go func() {
		r, err := src.ReadMap(ctx, ask, func(pr app.TopologyProgress) {
			u.m.post(func() {
				if p.round == round {
					p.progress = &pr
				}
			})
		})
		if err != nil && ctx.Err() == nil {
			u.failed(err)
		}
		cancel()
		u.m.post(func() {
			if p.round != round {
				return // given up, or another map's
			}
			p.reading, p.progress = nil, nil
			p.ended[id] = time.Now()
			if err == nil {
				if asked {
					delete(p.unanswered, id) // everyone was asked again
				}
				p.took(id, r)
				if asked {
					p.motion.pulseAll(p, time.Now())
				}
			}
		})
	}()
}

// took is a round's answers.
func (p *topoPage) took(id string, r app.MapReading) {
	now, moved := time.Now(), false
	if p.stale = p.stale || len(r.Last) > 0; len(r.Last)+len(r.Seen) > 0 {
		p.remembered = nil
	}
	for address, why := range r.Answers {
		if was, asked := p.answers[address]; asked && (was == "") != (why == "") && !unasked(why) {
			moved = true
			p.motion.changed(address)
		}
		p.answers[address] = why
		if k := p.seen[address]; why == "" && k != nil {
			p.seen[address] = &mapSeen{Sighting: k.Sighting, At: now, Said: k.Said}
		}
	}
	for _, s := range r.Last {
		// From when it answered, as the server remembers it.
		was := p.seen[s.Address]
		if was == nil {
			p.seen[s.Address] = &s
		} else if was.At.Before(s.At) {
			said := was.Said
			said.Take(s.Said)
			p.seen[s.Address] = &mapSeen{Sighting: s.Sighting, At: s.At, Said: said}
		}
	}
	if m := p.mapByID(id); m != nil && moved {
		for _, o := range p.lineage(m) {
			p.moved[o.ID] = true // theirs are the same devices
		}
	}
	if !r.Walked {
		p.stale = true
		return
	}
	i := slices.IndexFunc(p.doc.Maps, func(m *netMap) bool { return m.ID == id })
	if i < 0 {
		return
	}
	m := p.doc.Maps[i]
	devices, followed := p.devicesOf(m), m.Followed
	if m.Part != nil {
		for _, s := range r.Seen {
			devices = append(devices, s.Address)
		}
	}
	m.Followed = nil
	if p.unanswered[id] == nil {
		p.unanswered[id] = map[string]string{}
	}
	for address, why := range r.Unanswered {
		if slices.Contains(followed, address) {
			// It did once: it is on the map, and does not answer.
			m.Followed, p.answers[address] = append(m.Followed, address), why
		} else {
			p.unanswered[id][address] = why
		}
	}
	slices.Sort(m.Followed)
	if r.Tables {
		p.tabled[id] = now
	}
	learnt := map[string]bool{}
	for _, s := range r.Seen {
		learnt[s.Address] = s.Stations > 0
	}
	for _, s := range r.Seen {
		// Where it was plugged in still holds when the tables were not read, or
		// not its switch's.
		var said layers.Said
		if was := p.seen[s.Address]; was != nil {
			said = was.Said
			if !r.Tables {
				s.Behind, s.Stations = was.Behind, was.Stations
			} else if s.Behind == nil && was.Behind != nil && !learnt[was.Behind.Switch] {
				s.Behind = was.Behind
			}
		}
		p.seen[s.Address] = &mapSeen{Sighting: s, At: now, Said: said}
		p.answers[s.Address] = ""
		if !slices.Contains(devices, s.Address) {
			m.Followed = append(m.Followed, s.Address)
		}
	}
	p.moved[id], p.walked[id], p.warnings[id] = false, now, r.Warnings
	// What is neither a target nor followed from a map is forgotten.
	wanted := map[string]bool{}
	for _, t := range p.known {
		wanted[t] = true
	}
	for _, o := range p.doc.Maps {
		for _, f := range o.Followed {
			wanted[f] = true
		}
	}
	maps.DeleteFunc(p.seen, func(address string, _ *mapSeen) bool { return !wanted[address] })
	p.stale, p.seenDirty = true, true
	p.touch(0)
}

// mapAlerts asks the journal what is wrong with the devices shown, after a
// round, when something is journalled, and when the map is come back to.
func (u *ui) mapAlerts(gtx C) {
	p := &u.network.topo
	if p.planned() {
		return
	}
	if gtx.Now.Sub(p.visited) > alertsPause {
		p.alertsStale = true
	}
	p.visited = gtx.Now
	if !p.alertsStale || p.alertsAsk || !p.adopted || u.away() {
		return
	}
	if gtx.Now.Before(p.alertsNext) {
		gtx.Execute(op.InvalidateCmd{At: p.alertsNext})
		return
	}
	devices := maps.Clone(p.addresses)
	p.alertsStale, p.alertsAsk = false, true
	src, start := u.app, time.Now()
	go func() {
		got, err := src.DeviceAlerts(devices)
		took := time.Since(start)
		u.m.post(func() {
			// A journal that takes long to answer is asked less often.
			p.alertsAsk, p.alertsNext = false, time.Now().Add(max(alertsPause, 10*took))
			if err == nil {
				p.alerts = got
			}
		})
	}()
}

// acknowledgeDevice acknowledges what is wrong with a device, as far as it was
// read.
func (u *ui) acknowledgeDevice(id string) {
	p := &u.network.topo
	names, until := p.addresses[id], ""
	for _, a := range p.alerts[id].Newest {
		until = max(until, a.Event.Ts)
	}
	if len(names) == 0 || until == "" {
		return
	}
	src := u.app
	u.journal(func(eventsSource) error {
		err := src.AcknowledgeDevice(names, until)
		u.m.post(func() { p.alertsStale, p.alertsNext = true, time.Time{} })
		return err
	}, true)
}

// mapState is how a device is drawn.
type mapState int

const (
	mapHeard   mapState = iota // only named by a neighbour
	mapUnasked                 // on the map, and not asked since the window opened
	// Those of a plan, of which nothing is known: a device that is to come, one that is
	// there, and one whose target was created from the plan.
	mapPlanned
	mapExisting
	mapCreated
	mapAnswers
	mapAlerted // with an alert nobody acknowledged
	mapSilent
	mapStates // how many there are
)

func (p *topoPage) stateOf(n *topology.Node) mapState {
	if d := p.shown().Plan.device(n.ID); d != nil {
		return p.planMark(d)
	}
	if !n.Managed {
		return mapHeard
	}
	state := mapUnasked
	for _, address := range p.asked[n.ID] {
		why, asked := p.answers[address]
		switch {
		case !asked, unasked(why):
		case why == "":
			state = mapAnswers
		case state == mapUnasked:
			state = mapSilent
		}
	}
	if state != mapSilent && p.alerts[n.ID].Total > 0 {
		return mapAlerted
	}
	return state
}

// nameOf is a device's name as drawn: the target's label, else what it calls
// itself, else its address.
func (p *topoPage) nameOf(n *topology.Node, a *anonymizer) string {
	if (n.Many > 0 || n.Kind == topology.KindSelf) && p.farName != nil {
		return p.farName(n)
	}
	for _, address := range p.asked[n.ID] {
		if label := p.labels[address]; label != "" {
			return a.shownAs(address, label)
		}
	}
	if d := p.shown().Plan.device(n.ID); d != nil && d.Target != "" && !d.Created {
		return a.shownAs(d.Target, n.Name)
	}
	return a.shownHost(n.Name)
}

// mapName is a map's name as written, the first having one before it is given
// any.
func (u *ui) mapName(m *netMap) string {
	if m.Name == "" && m.Part != nil {
		return u.partName(m)
	}
	return cmp.Or(m.Name, u.tr.T("native.map.first"))
}
