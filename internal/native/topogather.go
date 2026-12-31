package native

import (
	"cmp"
	"image/color"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/theme"
	"SnmpLens/pkg/topology"
)

// What the devices of a map are gathered by: one thing at a time, which gives them
// their outlines and their places. The infrastructure and the whole map have places
// of their own for each.
const (
	byNetwork = ""
	bySite    = "site"
	byVLAN    = "vlan"
	bySwitch  = "switch"
	byRole    = "role"
	byTargets = "targets"
	byNothing = "nothing"
)

var mapGatherings = []string{byNetwork, bySite, byFloor, byRoom, byRack, byVLAN, bySwitch, byRole, byTargets, byNothing}

// mapGroup is what one outline is drawn around.
type mapGroup struct {
	// key is the prefix of a network, and what gathers the others with which of
	// them it is: "@site paris".
	key string
	// name is what the devices call it, and around the device it is told by when
	// they do not, or when it is that device's.
	name, around string
	// guessed is a network nobody gave the width of, or a site nobody named.
	guessed bool
	nodes   []string
	// place is where in its site, and same the parts of it every group has: they are
	// not in its title.
	place *topology.PlaceGroup
	same  []bool
}

func mapKey(by, id string) string { return "@" + by + " " + id }

// cutKey is what mapKey put together, and "" for a network.
func cutKey(key string) (by, id string) {
	if !strings.HasPrefix(key, "@") {
		return byNetwork, key
	}
	by, id, _ = strings.Cut(key[1:], " ")
	return by, id
}

// gathered says that a map has outlines.
func (m *netMap) gathered() bool { return m.Group != byNothing }

// reads says whether a layer is asked of the devices: one that is drawn, or that
// they are gathered by.
func (m *netMap) reads(layer string) bool {
	return m.layer(layer) || layer == layers.Vlans && m.Group == byVLAN
}

// mapBook is what a map needs of the target list: the site a person wrote for each
// target, all they wrote of where it is, the group each is in and its name.
type mapBook struct {
	sites, in, names, labels map[string]string
	places                   map[string]topology.Place
}

// takeBook reads the target list, when the devices are gathered by what it says.
func (p *topoPage) takeBook(book *app.TargetBook) {
	m := p.shown()
	if m.Plan == nil && !ofBook(m.Group) && !slices.ContainsFunc(mapGatherings, func(by string) bool { return ofBook(by) && m.partBy(p, by) }) {
		return
	}
	now := bookOf(book)
	if !maps.Equal(now.sites, p.book.sites) || !maps.Equal(now.in, p.book.in) || !maps.Equal(now.names, p.book.names) ||
		!maps.Equal(now.labels, p.book.labels) || !maps.Equal(now.places, p.book.places) {
		p.book, p.stale = now, true
	}
}

func bookOf(book *app.TargetBook) mapBook {
	now := mapBook{sites: map[string]string{}, in: map[string]string{}, names: map[string]string{}, labels: map[string]string{}, places: map[string]topology.Place{}}
	for _, g := range book.Groups {
		now.names[g.ID] = g.Name
	}
	for _, t := range book.List {
		now.in[t.Address] = book.GroupOf(t.Address)
		if t.Label != "" {
			now.labels[t.Address] = t.Label
		}
		at := book.Place(t.Address)
		if site := cmp.Or(at.Site, at.Building); site != "" {
			now.sites[t.Address] = site
		}
		if q := at.OnMap(); q != (topology.Place{}) {
			now.places[t.Address] = q
		}
	}
	return now
}

// ofTarget is what the list says of a node, by one of the addresses it is asked at.
func (p *topoPage) ofTarget(id string, said map[string]string) string {
	for _, address := range p.asked[id] {
		if s := said[address]; s != "" {
			return s
		}
	}
	return ""
}

// gather sorts the devices of a map into what its outlines are drawn around. whole
// is all there is, of which g may be a part: where a device is, is read from what
// all the others say.
func (p *topoPage) gather(g, whole *topology.Graph, by string) {
	p.groups, p.sites, p.places = nil, nil, nil
	plan := p.shown().Plan
	if plan != nil {
		// Where the cables lead says nothing of where a device will be.
		whole = &topology.Graph{Nodes: whole.Nodes}
	}
	switch by {
	case byNetwork:
		for _, n := range p.nets {
			p.groups = append(p.groups, mapGroup{key: n.Prefix, guessed: n.Assumed, nodes: n.Nodes})
		}
	case bySite:
		written := map[string]string{}
		for i := range whole.Nodes {
			id := whole.Nodes[i].ID
			if d := plan.device(id); d != nil {
				at := p.planAt(d)
				written[id] = cmp.Or(at.Site, at.Building)
				continue
			}
			written[id] = p.ofTarget(id, p.book.sites)
		}
		var found []topology.Group
		found, p.sites = topology.Sites(whole, written)
		on := map[string]bool{}
		for i := range g.Nodes {
			on[g.Nodes[i].ID] = true
		}
		for _, o := range found {
			if o.Nodes = slices.DeleteFunc(o.Nodes, func(id string) bool { return !on[id] }); len(o.Nodes) == 0 {
				continue
			}
			p.groups = append(p.groups, mapGroup{key: mapKey(bySite, o.Key), name: o.Name, around: o.Around, guessed: o.Around != "", nodes: o.Nodes})
		}
	case byFloor, byRoom, byRack:
		p.gatherPlaces(g, whole, by)
	case byVLAN:
		if plan != nil {
			p.gatherBy(g, by, p.wrote(p.shown(), planVLAN))
			break
		}
		p.gatherBy(g, by, vlansOfDevices(g, p.core))
		for i := range p.groups {
			_, id := cutKey(p.groups[i].key)
			n, _ := strconv.Atoi(id)
			if v := p.vlanAt(n); v != nil && len(v.Names) > 0 {
				p.groups[i].name = v.Names[0]
			}
		}
	case bySwitch:
		on := foldOf(g, p.tree, p.core, nil)
		for _, id := range slices.Collect(maps.Values(on)) {
			on[id] = id
		}
		p.gatherBy(g, by, on)
		for i := range p.groups {
			_, p.groups[i].around = cutKey(p.groups[i].key)
		}
	case byRole:
		p.gatherBy(g, by, rolesOf(g, p.tree, p.core))
	case byTargets:
		in := map[string]string{}
		for i := range g.Nodes {
			in[g.Nodes[i].ID] = p.ofTarget(g.Nodes[i].ID, p.book.in)
		}
		if plan != nil {
			in = p.wrote(p.shown(), p.planGroup)
		}
		p.gatherBy(g, by, in)
		for i := range p.groups {
			_, id := cutKey(p.groups[i].key)
			p.groups[i].name = p.book.names[id]
		}
	}
	p.groupAt, p.groupOf = map[string]*mapGroup{}, map[string]string{}
	for i := range p.groups {
		o := &p.groups[i]
		p.groupAt[o.key] = o
		for _, id := range o.nodes {
			p.groupOf[id] = o.key
		}
	}
}

// gatherBy makes the groups of what is said of each device, in the order of the
// map.
func (p *topoPage) gatherBy(g *topology.Graph, by string, of map[string]string) {
	at := map[string]int{}
	for i := range g.Nodes {
		id := g.Nodes[i].ID
		in := of[id]
		if in == "" {
			continue
		}
		j, ok := at[in]
		if !ok {
			j = len(p.groups)
			at[in] = j
			p.groups = append(p.groups, mapGroup{key: mapKey(by, in)})
		}
		p.groups[j].nodes = append(p.groups[j].nodes, id)
	}
}

// vlansOfDevices has the VLAN of what is plugged into the switches: that of its
// port, where what it sends without a tag goes, or a telephone's when it has one.
// Switches and routers are in none: they carry several.
func vlansOfDevices(g *topology.Graph, core map[string]bool) map[string]string {
	kinds := make(map[string]string, len(g.Nodes))
	for _, n := range g.Nodes {
		kinds[n.ID] = n.Kind
	}
	out := map[string]string{}
	for i := range g.Links {
		l := &g.Links[i]
		if l.VLANs == nil || l.Lost {
			continue
		}
		for _, end := range []struct {
			id   string
			port *layers.VLANPort
		}{{l.A, l.VLANs.AtB}, {l.B, l.VLANs.AtA}} {
			if end.port == nil || core[end.id] || out[end.id] != "" {
				continue
			}
			vlan := end.port.Untagged
			if kinds[end.id] == "phone" && end.port.Voice != 0 {
				vlan = end.port.Voice
			}
			if vlan != 0 {
				out[end.id] = strconv.Itoa(vlan)
			}
		}
	}
	return out
}

// The roles of the devices, but for those that are what they are.
const (
	roleBackbone = "backbone"
	roleAccess   = "access"
	roleOther    = "other"
)

// rolesOf has what each device does on the network. A switch other switches or
// routers hang from is its backbone.
func rolesOf(g *topology.Graph, tree mapTree, core map[string]bool) map[string]string {
	out := map[string]string{}
	for _, n := range g.Nodes {
		switch {
		case topology.FarEnd(n.Kind):
		case n.Kind == "router", n.Kind == kindFirewall:
			out[n.ID] = n.Kind
		case core[n.ID]:
			out[n.ID] = roleAccess
			if slices.ContainsFunc(tree.kids[n.ID], func(id string) bool { return core[id] }) {
				out[n.ID] = roleBackbone
			}
		default:
			out[n.ID] = cmp.Or(n.Kind, roleOther)
		}
	}
	return out
}

func (u *ui) roleWord(role string) string {
	tr := u.tr
	switch role {
	case roleBackbone:
		return tr.T("native.map.role.backbone")
	case roleAccess:
		return tr.T("native.map.role.access")
	case "router":
		return tr.T("native.map.role.routers")
	case kindFirewall:
		return tr.T("native.map.role.firewalls")
	case "ap":
		return tr.T("native.map.role.aps")
	case "phone":
		return tr.T("native.map.role.phones")
	case "printer":
		return tr.T("native.map.role.printers")
	case "ups":
		return tr.T("native.map.role.upses")
	case "host":
		return tr.T("native.map.role.hosts")
	}
	return tr.T("native.map.role.others")
}

// gatherWords are the choices, in the order of mapGatherings.
func (u *ui) gatherWords() []string {
	tr := u.tr
	return []string{tr.T("native.map.by.network"), tr.T("native.map.by.site"), tr.T("native.map.by.floor"), tr.T("native.map.by.room"),
		tr.T("native.map.by.rack"), tr.T("native.map.by.vlan"), tr.T("native.map.by.switch"),
		tr.T("native.map.by.role"), tr.T("native.map.by.targets"), tr.T("native.map.by.nothing")}
}

// groupWords is what a group is called and, when a person called it so, what the
// devices do: a network's prefix, a site as they write it. It is asked of a network
// too that is not drawn.
func (u *ui) groupWords(key string) (title, own string) {
	own = u.groupOwn(key)
	if given := u.network.topo.doc.Names[key]; given != "" && !u.anon.on {
		return given, own
	}
	return own, ""
}

func (u *ui) groupTitle(key string) string {
	title, _ := u.groupWords(key)
	return title
}

func (u *ui) groupOwn(key string) string { return u.groupSaid(key, u.network.topo.groupAt[key]) }

// groupSaid is what a group is called when nobody gave it a name; o is the group, on
// the map shown or on one it is a part of.
func (u *ui) groupSaid(key string, o *mapGroup) string {
	p, tr := &u.network.topo, u.tr
	by, id := cutKey(key)
	if by == byNetwork {
		return u.anon.shownNetwork(key)
	}
	// Whoever is told of the map is not told where its devices are, nor whose
	// they are, but which are together.
	nth := func() string {
		i := slices.IndexFunc(p.groups, func(o mapGroup) bool { return o.key == key })
		return tr.T("native.map.nth", "n", i+1)
	}
	switch {
	case by == byRole:
		return u.roleWord(id)
	case o == nil:
		return ""
	case o.place != nil && u.anon.on:
		return nth()
	case o.place != nil:
		return u.placeTitle(o)
	case by == byVLAN && p.planned() && !topology.Numbered(id) && !u.anon.on:
		return id
	case by == byVLAN && (o.name == "" || u.anon.on):
		return tr.T("native.map.vlanNumber", "id", id)
	case by == byVLAN:
		return tr.T("native.map.vlanNumber", "id", id) + " · " + o.name
	case by == bySwitch:
		return p.label(o.around, &u.anon)
	case o.around != "":
		return tr.T("native.map.around", "name", p.label(o.around, &u.anon))
	case u.anon.on:
		return nth()
	}
	return o.name
}

// nodesOf are the devices of a group, or of a network that has no outline.
func (p *topoPage) nodesOf(key string) []string {
	if o := p.groupAt[key]; o != nil {
		return o.nodes
	}
	if n := p.netAt[key]; n != nil {
		return n.Nodes
	}
	return nil
}

// keyHue is the colour of a group on the map, or of a network on its layer.
func (p *topoPage) keyHue(key string, c kit.Colours) color.NRGBA {
	switch {
	case p.groupAt[key] != nil:
		return p.hueOf(key, c)
	case p.netAt[key] != nil && p.netsDrawn():
		return p.netTint(key, c)
	}
	return c.Muted
}

// gatherIcon is what stands for what the devices are gathered by.
func gatherIcon(by string) string {
	switch by {
	case bySite:
		return "map-pin"
	case byFloor, byRoom:
		return "columns-3"
	case byRack:
		return "server"
	case byVLAN:
		return "tag"
	case bySwitch:
		return "network"
	case byRole:
		return "layers"
	case byTargets:
		return "folder"
	}
	return "globe"
}

// groupDetails is the group chosen: its name, which is given here, what says that
// its devices are together, the networks they are on, and them.
func (u *ui) groupDetails(key string) []layout.Widget {
	by, _ := cutKey(key)
	if by == byNetwork {
		return u.netDetails(key)
	}
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{u.groupTitleRow(key, gatherIcon(by))}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	o := p.groupAt[key]
	if o == nil {
		add(8, th.Label(12, c.Muted, tr.T("native.map.groupEmpty")).Wrapped(3).Layout)
		return rows
	}
	if !u.anon.on {
		add(10, th.Field(&p.netName, tr.T("native.map.groupName")).WithIcon("tag").Fixed(!u.may(accounts.Operator)).Layout)
	}
	var notes []layout.Widget
	switch {
	case by == bySite:
		notes = u.siteNotes(o)
	case o.place != nil:
		notes = u.placeNotes(o)
	}
	for _, w := range notes {
		add(8, w)
	}
	add(10, func(gtx C) D {
		parts := []func(C) D{th.Button(&p.goTo, kit.Tertiary, tr.T("native.map.showIt")).WithIcon("maximize").Smaller().Layout}
		if w := u.foldButton(key); w != nil {
			parts = append(parts, w)
		}
		if w := u.ownButton(key); w != nil {
			parts = append(parts, w)
		}
		return kit.Flow(gtx, 8, parts...)
	})
	add(10, u.groupStates(o))
	if w := u.startRow(key); w != nil {
		add(8, w)
	}
	section := func(title string) {
		add(10, func(gtx C) D { return th.Rule(gtx) })
		add(6, th.Label(12, c.Muted, title).Layout)
	}
	if on := p.netsIn(o.nodes); len(on) > 0 {
		section(tr.T("native.map.networks"))
		for _, prefix := range on {
			add(2, u.mapGroupRow(prefix))
		}
	}
	section(tr.T("native.map.netDevices", "count", len(o.nodes)))
	for _, id := range o.nodes {
		add(2, u.mapDeviceRow(id))
	}
	return rows
}

// netsIn are the networks some devices are in, in the order of the map's.
func (p *topoPage) netsIn(nodes []string) []string {
	var out []string
	for _, n := range p.nets {
		if slices.ContainsFunc(nodes, func(id string) bool { return p.netOf[id] == n.Prefix }) {
			out = append(out, n.Prefix)
		}
	}
	return out
}

// knownBy says how the devices of a site, or of a place in one, are known to be
// there.
func (u *ui) knownBy(o *mapGroup) string {
	p, tr := &u.network.topo, u.tr
	known := map[int]int{}
	for _, id := range o.nodes {
		known[p.sites[id].How]++
	}
	var said []string
	for _, k := range []struct {
		how  int
		text string
	}{{topology.SiteWritten, tr.T("native.map.siteWritten", "count", known[topology.SiteWritten])},
		{topology.SiteSaid, tr.T("native.map.siteSaid", "count", known[topology.SiteSaid])},
		{topology.SiteBeside, tr.T("native.map.siteBeside", "count", known[topology.SiteBeside])}} {
		if known[k.how] > 0 {
			said = append(said, k.text)
		}
	}
	return strings.Join(said, " · ")
}

// siteNotes say how the devices of a site are known to be there, and offer to write
// it once and for all on those that are targets.
func (u *ui) siteNotes(o *mapGroup) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.Widget
	if o.around != "" {
		rows = append(rows, th.Label(12, c.Muted, tr.T("native.map.siteUnsaid")).Wrapped(5).Layout)
	} else {
		rows = append(rows, th.Label(12, c.Muted, u.knownBy(o)).Wrapped(4).Layout)
	}
	if name, targets := p.toWrite(o); name != "" && len(targets) > 0 && !u.anon.on && u.may(accounts.Operator) {
		rows = append(rows, func(gtx C) D {
			return th.Tip(&p.siteTip, tr.T("native.map.siteWriteHint")).Layout(gtx,
				th.Button(&p.siteWrite, kit.Tertiary, tr.T("native.map.siteWrite", "name", name, "count", len(targets))).WithIcon("map-pin").Smaller().Layout)
		})
	}
	return rows
}

// toWrite is what a site is called, and its targets nobody wrote a site for.
func (p *topoPage) toWrite(o *mapGroup) (string, []string) {
	var targets []string
	for _, id := range o.nodes {
		for _, address := range p.asked[id] {
			if slices.Contains(p.known, address) && p.book.sites[address] == "" {
				targets = append(targets, address)
			}
		}
	}
	return cmp.Or(p.doc.Names[o.key], o.name), targets
}

// writeSite writes a site on its targets, where nobody had written one. It is then
// the site's own name, for this map and for the Targets window.
func (u *ui) writeSite(key string) {
	p := &u.network.topo
	o := p.groupAt[key]
	if by, _ := cutKey(key); by != bySite || o == nil {
		return
	}
	name, targets := p.toWrite(o)
	err := u.app.ChangeTargets(func(b *app.TargetBook) error {
		for _, address := range targets {
			if at := b.Place(address); at.Site == "" {
				at.Site = name
				b.SetPlace(address, at)
			}
		}
		return nil
	})
	if err != nil {
		u.failed(err)
		return
	}
	u.m.tell(message{key: "native.map.siteTold", args: []any{"name", name, "count", len(targets)}}, kit.StateGood)
	delete(p.doc.Names, key)
	p.naming = ""
	p.chooseGroup(mapKey(bySite, topology.SiteKey(name)))
	p.touch(0)
	u.network.bookAt = time.Time{}
}

// placeRows say where a device is: what it says of it, and the group it is drawn
// in when that is not its network.
func (u *ui) placeRows(n *topology.Node) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	by, key := p.shown().Group, p.groupOf[n.ID]
	if by == byNetwork || key == "" {
		return nil
	}
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout,
		th.Label(12, c.Muted, u.gatherWords()[slices.Index(mapGatherings, by)]).Layout, layout.Spacer{Height: 2}.Layout, u.mapGroupRow(key)}
	how, note := p.sites[n.ID], ""
	switch how.How {
	case topology.SiteWritten:
		note = tr.T("native.map.siteHowWritten")
	case topology.SiteSaid:
		note = tr.T("native.map.siteHowSaid")
	case topology.SiteBeside:
		note = tr.T("native.map.siteHowBeside", "device", p.label(how.Beside, &u.anon))
	}
	if note != "" {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, th.Label(12, c.Muted, note).Wrapped(3).Layout)
	}
	if unit := p.places[n.ID].Unit; unit != "" && by == byRack && !u.anon.on {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, th.Label(12, c.Muted, tr.T("native.map.place.unit", "name", unit)).Layout)
	}
	return rows
}

// The networks as a layer, when the outlines are not theirs: a halo in its
// network's colour around each device.
const layerNets = "networks"

// netsDrawn says that they are.
func (p *topoPage) netsDrawn() bool {
	m := p.shown()
	return m.layer(layerNets) && m.Group != byNetwork
}

// offered are the layers that can be chosen: the networks are not one where they
// have the outlines.
func (m *netMap) offered() []mapLayer {
	return slices.DeleteFunc(slices.Clone(mapLayerList), func(y mapLayer) bool { return y.id == layerNets && m.Group == byNetwork })
}

// tintNets gives the networks their colours: those met in one outline are told
// apart for as long as there are colours.
func (p *topoPage) tintNets() {
	p.tints = map[string]int{}
	taken := map[string]map[int]bool{}
	for i, n := range p.nets {
		in := map[string]bool{}
		for _, id := range n.Nodes {
			in[p.groupOf[id]] = true
		}
		best := i % len(darkVLANs)
		for k := range darkVLANs {
			if !slices.ContainsFunc(slices.Collect(maps.Keys(in)), func(o string) bool { return taken[o][k] }) {
				best = k
				break
			}
		}
		p.tints[n.Prefix] = best
		for o := range in {
			if taken[o] == nil {
				taken[o] = map[int]bool{}
			}
			taken[o][best] = true
		}
	}
}

func (p *topoPage) netTint(prefix string, c kit.Colours) color.NRGBA {
	list := lightVLANs
	if c.Dark {
		list = darkVLANs
	}
	return c.Reads(list[p.tints[prefix]], theme.GraphicRatio)
}

// haloWide is how far a device's halo runs from it.
const haloWide = 8.0

// haloOf is the colour around a device.
func (p *topoPage) haloOf(id string, c kit.Colours) (color.NRGBA, bool) {
	net := p.netOf[id]
	if net == "" || !p.netsDrawn() {
		return color.NRGBA{}, false
	}
	return p.netTint(net, c), true
}

func (p *topoPage) spotNet(prefix string) *spotted {
	n := p.netAt[prefix]
	if n == nil {
		return nil
	}
	on := &spotted{nodes: map[string]bool{}, links: map[string]bool{}}
	for _, id := range slices.Concat(n.Nodes, n.Routers) {
		on.nodes[id] = true
	}
	for i := range p.all.Links {
		if l := &p.all.Links[i]; on.nodes[l.A] && on.nodes[l.B] && l.Wired() {
			on.links[linkKey(*l)] = true
		}
	}
	return on
}

func (u *ui) netSpotWords() string {
	p := &u.network.topo
	prefix := p.layers.spot.id
	n := p.netAt[prefix]
	if n == nil {
		return ""
	}
	return u.groupTitle(prefix) + " · " + u.tr.T("native.map.netDevices", "count", len(n.Nodes))
}

func (u *ui) netLayerRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	rows := []layout.Widget{layout.Spacer{Height: 6}.Layout, th.Label(12, th.C.Muted, tr.T("native.map.networksPick")).Wrapped(3).Layout, layout.Spacer{Height: 2}.Layout}
	for i := range p.nets {
		n := &p.nets[i]
		rows = append(rows, func(gtx C) D {
			title, own := u.groupWords(n.Prefix)
			mark := func(gtx C) D { return th.Mark(gtx, p.netTint(n.Prefix, th.C), 9) }
			return u.spotLine(gtx, layerNets, n.Prefix, mark, title, own, kit.StateUnknown, len(n.Nodes))
		})
	}
	return rows
}
