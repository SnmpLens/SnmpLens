package native

import (
	"image"
	"slices"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
)

// A view is how a map is looked at, kept under a name: what its devices are gathered
// by, what is drawn over the links, the infrastructure alone or not. It says nothing of
// which devices there are nor of where they are, so that one is of use on every map.

const maxViews = 64

// The groups of a view: every one folded or open, or as they are.
const (
	foldsAsIs = ""
	foldsAll  = "all"
	foldsNone = "none"
)

// mapView is one, as it is kept.
type mapView struct {
	Name    string   `json:"name"`
	Core    bool     `json:"core,omitempty"`
	Group   string   `json:"group,omitempty"`
	Shape   string   `json:"shape,omitempty"`
	Joined  bool     `json:"joined,omitempty"`
	Traffic bool     `json:"traffic,omitempty"`
	Layers  []string `json:"layers,omitempty"`
	Folds   string   `json:"folds,omitempty"`
	// ready is the ID of one that comes with SnmpLens, whose Shape is only what a
	// map nobody arranged so yet is laid out as.
	ready, icon string
}

// readyViews are those that come with SnmpLens, one for each question that is asked of
// a network rather than one for each setting.
var readyViews = []mapView{
	{ready: "whole", icon: "globe"},
	{ready: "infra", icon: "network", Core: true, Shape: shapeTree},
	{ready: "load", icon: "activity", Core: true, Traffic: true, Group: byNothing},
	{ready: "sites", icon: "map-pin", Group: bySite, Joined: true, Layers: []string{layers.Routes, layers.VPN}},
	{ready: "racks", icon: "server", Group: byRack, Layers: []string{layers.Links}},
	{ready: "vlans", icon: "tag", Group: byVLAN, Layers: []string{layers.Vlans}},
	{ready: "spare", icon: "workflow", Core: true, Group: byNothing, Layers: []string{layers.Links, layers.Tree}},
	{ready: "routing", icon: "route", Core: true, Layers: []string{layers.Routes}},
	{ready: "services", icon: "hard-drive", Group: byRole, Layers: []string{layers.Served}},
	{ready: "plugged", icon: "plug", Group: bySwitch, Layers: []string{layers.Plugged}},
}

// viewWords are the name of one that comes with SnmpLens, and what it is for.
func (u *ui) viewWords(id string) (name, hint string) {
	tr := u.tr
	switch id {
	case "whole":
		return tr.T("native.map.view.whole"), tr.T("native.map.view.wholeHint")
	case "infra":
		return tr.T("native.map.view.infra"), tr.T("native.map.view.infraHint")
	case "load":
		return tr.T("native.map.view.load"), tr.T("native.map.view.loadHint")
	case "sites":
		return tr.T("native.map.view.sites"), tr.T("native.map.view.sitesHint")
	case "racks":
		return tr.T("native.map.view.racks"), tr.T("native.map.view.racksHint")
	case "vlans":
		return tr.T("native.map.view.vlans"), tr.T("native.map.view.vlansHint")
	case "spare":
		return tr.T("native.map.view.spare"), tr.T("native.map.view.spareHint")
	case "routing":
		return tr.T("native.map.view.routing"), tr.T("native.map.view.routingHint")
	case "services":
		return tr.T("native.map.view.services"), tr.T("native.map.view.servicesHint")
	case "plugged":
		return tr.T("native.map.view.plugged"), tr.T("native.map.view.pluggedHint")
	}
	return id, ""
}

// mapViews is what the page keeps of them.
type mapViews struct {
	toggle, add, save, cancel widget.Clickable
	tip                       kit.Tip
	name                      widget.Editor
	// adding says that a name is being written: for what is shown now, or for the
	// view renaming names.
	adding   bool
	renaming string
	rows     map[string]*viewRow
	// folds is what is to be done with the groups once there are some.
	folds string
	// refit has the map brought into the canvas again once its layers were read, for
	// what they add to it, unless it was moved meanwhile.
	refit bool
	// goTo is a device to go to once the map is as a view says.
	goTo string
	// wanted is a view the assistant proposed and the person asked to see.
	wanted *proposal
}

type viewRow struct{ open, rename, remove widget.Clickable }

func (v *mapViews) row(key string) *viewRow {
	if v.rows == nil {
		v.rows = map[string]*viewRow{}
		v.name.SingleLine, v.name.Submit = true, true
	}
	r := v.rows[key]
	if r == nil {
		r = new(viewRow)
		v.rows[key] = r
	}
	return r
}

// readViews are the views of a document, those that are not one left out.
func readViews(list []mapView) []mapView {
	names := map[string]bool{}
	list = slices.DeleteFunc(list, func(v mapView) bool {
		name := cutName(v.Name)
		known := names[strings.ToLower(name)]
		names[strings.ToLower(name)] = true
		return name == "" || known || !slices.Contains(mapGatherings, v.Group)
	})
	list = list[:min(len(list), maxViews)]
	for i := range list {
		v := &list[i]
		v.Name, v.Layers = cutName(v.Name), readLayers(v.Layers)
		if !slices.Contains(mapShapes, v.Shape) {
			v.Shape = shapeOrganic
		}
		if v.Folds != foldsAll && v.Folds != foldsNone {
			v.Folds = foldsAsIs
		}
	}
	return list
}

// readLayers are those of a list there is.
func readLayers(list []string) []string {
	slices.Sort(list)
	return slices.DeleteFunc(slices.Compact(list), func(id string) bool { return !isLayer(id) })
}

// viewNow is how the map shown is looked at.
func (p *topoPage) viewNow() mapView {
	m := p.shown()
	v := mapView{Core: m.Core, Group: m.Group, Shape: m.Shape, Joined: m.Joined && m.gathered(), Traffic: m.Traffic, Folds: foldsAsIs}
	for _, y := range m.offered() {
		if m.layer(y.id) {
			v.Layers = append(v.Layers, y.id)
		}
	}
	slices.Sort(v.Layers)
	switch {
	case len(p.groups) == 0 || !m.gathered():
	case len(p.foldWhich(false, false)) == 0:
		v.Folds = foldsNone
	case len(p.foldWhich(true, false)) == 0:
		v.Folds = foldsAll
	}
	return v
}

// is says that a view is what is shown: what one says nothing of is not compared.
func (v mapView) is(now mapView) bool {
	return v.Core == now.Core && v.Group == now.Group && v.Joined == now.Joined && v.Traffic == now.Traffic &&
		slices.Equal(v.Layers, now.Layers) && (v.ready != "" || v.Shape == now.Shape) &&
		(v.Folds == foldsAsIs || now.Folds == foldsAsIs || v.Folds == now.Folds)
}

// look shows the map as a view says. What a person arranged in it stays where it is,
// unless the view is theirs and has another shape: the map can then be put back.
func (p *topoPage) look(v mapView) {
	p.board = boardViews
	p.only, p.falls = nil, ""
	p.layers.spot = spotlight{}
	p.showView(v.Core, v.Group)
	for _, y := range mapLayerList {
		p.setLayer(y.id, slices.Contains(v.Layers, y.id))
	}
	p.setTraffic(v.Traffic)
	m := p.shown()
	m.Joined = v.Joined
	switch {
	case m.Shape == v.Shape:
	case m.W == 0:
		m.Shape = v.Shape
		p.shape.Selected = slices.Index(mapShapes, v.Shape)
	case v.ready == "":
		p.shape.Selected = slices.Index(mapShapes, v.Shape)
		p.layAnew()
	}
	p.views.folds, p.stale = v.Folds, true
	p.toFit, p.views.refit = true, true // beside the list, which is over the map
	p.touch(0)
}

// lookOn ends what a view asked for has begun: the groups folded or open, once what
// gathers them was read, and the map brought into the canvas.
func (p *topoPage) lookOn(now time.Time) {
	if p.views.refit && !p.stale && p.layers.stop == nil && len(p.layers.now) == 0 {
		p.views.refit, p.toFit = false, true
	}
	if id := p.views.goTo; id != "" && !p.stale && p.byID[id] != nil {
		p.views.goTo, p.toFit, p.views.refit = "", false, false
		p.board = boardNone
		p.choose(chosen{node: id})
		p.flyToDevice(now, p.drawnAs(id))
	}
	if p.views.folds == foldsAsIs || p.stale || len(p.groups) == 0 {
		return
	}
	on := p.views.folds == foldsAll
	p.views.folds = foldsAsIs
	p.fold(on, p.foldWhich(on, false)...)
}

// viewNamed is where the view of a name is among those of the document, -1 when
// there is none.
func (p *mapsState) viewNamed(name string) int {
	return slices.IndexFunc(p.doc.Views, func(v mapView) bool { return strings.EqualFold(v.Name, name) })
}

// keepView keeps what is shown under the name written, in the place of the view that
// has it, or gives that name to the one being renamed.
func (p *topoPage) keepView() {
	name := cutName(p.views.name.Text())
	if name == "" {
		return
	}
	at := p.viewNamed(name)
	if was := p.viewNamed(p.views.renaming); p.views.renaming != "" && was >= 0 {
		if at >= 0 && at != was {
			return // the button says so
		}
		p.doc.Views[was].Name = name
	} else {
		v := p.viewNow()
		v.Name = name
		switch {
		case at >= 0:
			p.doc.Views[at] = v
		case len(p.doc.Views) < maxViews:
			p.doc.Views = append(p.doc.Views, v)
		}
	}
	p.views.done()
	p.touch(0)
}

// done puts the name away.
func (v *mapViews) done() {
	v.adding, v.renaming = false, ""
	v.name.SetText("")
}

func (u *ui) viewsUpdate(gtx C) {
	p := &u.network.topo
	w := &p.views
	if w.toggle.Clicked(gtx) {
		p.showBoard(boardViews)
	}
	if w.add.Clicked(gtx) {
		w.done()
		w.adding = true
		gtx.Execute(key.FocusCmd{Tag: &w.name})
	}
	for _, v := range readyViews {
		if w.row(v.ready).open.Clicked(gtx) {
			p.look(v)
		}
	}
	for i := range p.doc.Views {
		v := p.doc.Views[i]
		r := w.row("own " + v.Name)
		if r.open.Clicked(gtx) {
			p.look(v)
		}
		if r.rename.Clicked(gtx) {
			w.adding, w.renaming = true, v.Name
			w.name.SetText(v.Name)
			w.name.SetCaret(len([]rune(v.Name)), 0)
			gtx.Execute(key.FocusCmd{Tag: &w.name})
		}
		if r.remove.Clicked(gtx) {
			p.doc.Views = slices.Delete(p.doc.Views, i, i+1)
			if w.renaming == v.Name {
				w.done()
			}
			p.touch(0)
			break // the list is another one now
		}
	}
	for {
		e, ok := w.name.Update(gtx)
		if !ok {
			break
		}
		if _, ok := e.(widget.SubmitEvent); ok {
			p.keepView()
		}
	}
	if w.save.Clicked(gtx) {
		p.keepView()
	}
	if w.cancel.Clicked(gtx) {
		w.done()
	}
}

// boardViewsRows is the list of the views.
func (u *ui) boardViewsRows() []layout.Widget {
	p := &u.network.topo
	w := &p.views
	th, tr := u.th, u.tr
	c := th.C
	now := p.viewNow()
	rows := []layout.Widget{u.boardTitle("sliders-horizontal", tr.T("native.map.view.title")), layout.Spacer{Height: 8}.Layout}
	if w.adding {
		rows = append(rows, u.viewForm()...)
	} else {
		rows = append(rows, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return th.Button(&w.add, kit.Tertiary, tr.T("native.map.view.keep")).WithIcon("star").Smaller().Layout(gtx)
		})
	}
	rows = append(rows, layout.Spacer{Height: 8}.Layout)
	if len(p.doc.Views) > 0 {
		for _, v := range p.doc.Views {
			rows = append(rows, u.viewLine(w.row("own "+v.Name), "star", v.Name, u.viewSays(v), v.is(now), true))
		}
		rows = append(rows, layout.Spacer{Height: 6}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout)
	}
	for _, v := range readyViews {
		name, hint := u.viewWords(v.ready)
		rows = append(rows, u.viewLine(w.row(v.ready), v.icon, name, hint, v.is(now), false))
	}
	return append(rows, layout.Spacer{Height: 8}.Layout, th.Label(12, c.Muted, tr.T("native.map.view.hint")).Wrapped(6).Layout)
}

// viewForm keeps what is shown under a name.
func (u *ui) viewForm() []layout.Widget {
	p := &u.network.topo
	w := &p.views
	th, tr := u.th, u.tr
	c := th.C
	name := cutName(w.name.Text())
	at := p.viewNamed(name)
	label, off := tr.T("native.map.view.save"), name == ""
	switch {
	case w.renaming != "":
		label = tr.T("native.map.view.rename")
		off = off || at >= 0 && at != p.viewNamed(w.renaming)
	case at >= 0:
		label = tr.T("native.map.view.replace")
	default:
		off = off || len(p.doc.Views) >= maxViews
	}
	hint := tr.T("native.map.view.saveHint", "what", u.viewSays(p.viewNow()))
	if w.renaming != "" {
		hint = tr.T("native.map.view.renameHint", "name", w.renaming)
	}
	return []layout.Widget{
		th.Label(12, c.Muted, hint).Wrapped(5).Layout,
		layout.Spacer{Height: 6}.Layout,
		th.Field(&w.name, tr.T("native.map.view.name")).Layout,
		layout.Spacer{Height: 8}.Layout,
		func(gtx C) D {
			return kit.Flow(gtx, 8,
				th.Button(&w.save, kit.Primary, label).WithIcon("check").Off(off).Smaller().Layout,
				th.Button(&w.cancel, kit.Tertiary, tr.T("common.cancel")).Smaller().Layout)
		},
	}
}

// viewLine is one view: pressed, the map is looked at so.
func (u *ui) viewLine(r *viewRow, glyph, name, says string, on, own bool) layout.Widget {
	th := u.th
	c := th.C
	return func(gtx C) D {
		line := func(gtx C) D {
			return r.open.Layout(gtx, func(gtx C) D {
				return u.mapRow(gtx, &r.open, chosen{}, func(gtx C) D {
					tint, label := c.Muted, th.Label(13, c.Text, name)
					if on {
						tint, label = c.Accent, label.Bold()
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 15, tint) }),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(label.Layout),
								layout.Rigid(th.Label(12, c.Muted, says).Wrapped(3).Layout))
						}),
						layout.Rigid(func(gtx C) D {
							if !on {
								return D{}
							}
							return icon.Layout(gtx, "check", 15, c.Accent)
						}))
				})
			})
		}
		if !own {
			return line(gtx)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, line),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Button(&r.rename, kit.Tertiary, "").WithIcon("pencil").Smaller().Layout),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(th.Button(&r.remove, kit.Tertiary, "").WithIcon("trash-2").Smaller().Layout))
	}
}

// viewSays is what a view draws, in the words of the buttons that do.
func (u *ui) viewSays(v mapView) string {
	tr := u.tr
	said := []string{u.gatherWords()[max(0, slices.Index(mapGatherings, v.Group))]}
	if v.Group == byNothing {
		said[0] = tr.T("native.map.view.loose")
	}
	if v.Core {
		said = append(said, tr.T("native.map.core"))
	}
	if v.Joined {
		said = append(said, tr.T("native.map.view.joined"))
	}
	if v.Folds == foldsAll {
		said = append(said, tr.T("native.map.view.folded"))
	}
	if v.Traffic {
		said = append(said, tr.T("native.map.traffic"))
	}
	for _, y := range mapLayerList {
		if slices.Contains(v.Layers, y.id) {
			name, _, _ := u.layerWords(y.id)
			said = append(said, name)
		}
	}
	return strings.Join(said, " · ")
}

// shapeWords are the shapes in words, in the order of mapShapes.
func (u *ui) shapeWords() []string {
	tr := u.tr
	return []string{tr.T("native.map.shapeOrganic"), tr.T("native.map.shapeStar"), tr.T("native.map.shapeTree"), tr.T("native.map.shapeRing")}
}

// proposedView is the view the assistant proposes, and whether it proposes one: it may
// name a device alone.
func (p *topoPage) proposedView(in *agent.MapViewProposal) (v mapView, change bool) {
	if i := slices.IndexFunc(readyViews, func(v mapView) bool { return v.ready == in.View }); in.View != "" && i >= 0 {
		return readyViews[i], true
	}
	if in.Group == "" && in.Shape == "" && len(in.Layers) == 0 && !in.Core && !in.Joined {
		return mapView{}, false
	}
	v = mapView{Core: in.Core, Group: in.Group, Shape: in.Shape, Joined: in.Joined}
	if v.Group == "network" {
		v.Group = byNetwork
	}
	if v.Shape == "organic" || v.Shape == "" {
		v.Shape = shapeOrganic
	}
	for _, id := range in.Layers {
		if id == agent.MapTraffic {
			v.Traffic = true
		} else {
			v.Layers = append(v.Layers, id)
		}
	}
	v.Layers = readLayers(v.Layers)
	if in.Shape == "" {
		v.ready = "proposed" // as the map was arranged, whatever its shape
	}
	return v, true
}

// applyView has the map looked at as the assistant proposes, wherever it is: in its tab
// or in its own window.
func (u *ui) applyView(pr *proposal) {
	if u.aside.open {
		u.aside.ask(func(w asideGio) { w.Perform(system.ActionRaise) })
	} else {
		u.tab.Selected = indexOf(tabNetwork)
		u.network.ensure()
		u.network.view.Selected = netTopology
	}
	pr.state = proposalApplying
	u.network.topo.views.wanted = pr
}

// lookProposed does it, once the map is there: its tab may never have been opened.
func (u *ui) lookProposed() {
	p := &u.network.topo
	pr := p.views.wanted
	if pr == nil || !p.adopted || p.all == nil {
		return
	}
	p.views.wanted = nil
	v, change := p.proposedView(pr.view)
	if name := pr.view.Device; name != "" {
		if p.views.goTo = p.namedDevice(name); p.views.goTo == "" {
			pr.problem = u.tr.T("native.assistant.viewNobody", "name", u.anon.shownText(name))
			if !change {
				pr.state = proposalOffered // there is nothing else to show
				return
			}
		}
	}
	if change {
		p.look(v)
	}
	pr.state = proposalApplied
	u.m.assist.tell(pr, "looked at")
}
