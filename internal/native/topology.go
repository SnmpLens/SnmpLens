package native

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
)

// topoPage is the network maps (netmap.go) and the drawing of the one shown.
type topoPage struct {
	looks topoPictures
	mapsState
	mapNets
	mapCore
	mapFolds
	mapTour
	mapChildren
	mapStart
	mapFocus
	out    mapExport
	views  mapViews
	motion mapMotion
	marks  mapMarks
	trace  mapTrace
	// targets are the ones switched on, known every address of the list.
	targets, known []string
	labels         map[string]string

	// graph is what is drawn, of the map shown; by its nodes' IDs, the
	// addresses each was asked at, those it answers on, and what else it may
	// have been called when it was given its place.
	graph   *topology.Graph
	lanes   []float64 // of its links, those between the same two devices beside each other
	rings   [][]int   // the links that work as one, together
	bySpeed bool      // a link is as wide as it is fast
	// vlans are those of the map, and lit what has to do with the one thing of a
	// layer that is shown, nil when the whole map is.
	vlans []topology.VLANUse
	lit   *spotted
	// trees are its spanning trees, and treeSaid what each switch says of its own.
	trees    []topology.Spanning
	treeSaid map[string]*layers.SpanningTree
	// routing is what each router says of the others, speak those that exchange
	// routes together, and shared the addresses several of them have.
	routing map[string]*layers.Routing
	speak   []speakers
	// services is who asks what of whom, served what each device says of it by its
	// node, and own the addresses of this computer.
	services []topology.Service
	served   map[string]*layers.Services
	own      []netip.Addr
	shared   []topology.Gateway
	// plugged is everything that is on the switches' ports.
	plugged               machines
	byID                  map[string]*topology.Node
	asked, addresses, was map[string][]string
	// stale asks for the graph to be drawn again from what was seen, fresh for
	// its devices to be placed at the next frame.
	stale, fresh bool
	// pos is where each device is drawn, in a drawing of w by h.
	pos      map[string]*topoPoint
	w, h     float64
	view     topoView
	selected string

	// What the last frame drew, which the pointer is read against: the
	// drawing's origin and pixels a unit in the canvas, pixels a dp, and each
	// label's half width in units at scale 1.
	origin  f32.Point
	fit, dp float32
	canvas  image.Point
	labelW  map[string]float64
	drag    *topoDrag
	// The links drawn as one between two networks, whether each link is in one,
	// where they are drawn and the one that is described.
	threads  []mapThread
	threaded map[int]bool
	hits     []threadHit
	bends    map[string]float64
	ranks    []linkRank // of the links, in their order
	softs    map[string]softHull
	flow     mapTraffic
	layers   mapLayers
	farName  func(*topology.Node) string // of a node several are drawn as
	thread   string
	sway     *mapSway // what moves with what is dragged
	aside    int      // the details' handler tag
	details  widget.List
	page     layout.List
}

// topoView is the pan and the zoom: the drawing translated, then scaled.
type topoView struct{ x, y, scale float64 }

// mapDetails is how wide what is said of a device is, and mapInset how far it is
// from the canvas's edge.
const mapDetails, mapInset = 320, 10

// topoDrag is a press held on the canvas: a pan from where it started, or a
// device or a whole network moved, which is a click when it moved no more than
// two units.
type topoDrag struct {
	node string
	net  string
	// thread is the one it was pressed on: dragged, it moves the map.
	thread string
	link   string
	from   topoPoint
	view   topoView
	off    topoPoint // from the pointer to the middle of what is held
	moved  bool
	again  bool      // it was taken hold of already, and is again
	pan    bool      // by a button that only moves the map
	menu   bool      // by the one that opens the menu, when it moves nothing
	press  f32.Point // where, on the canvas
}

// topoKindIcon is kindIcon: a device's kind as its icon.
func topoKindIcon(kind string) string {
	switch kind {
	case "switch":
		return "network"
	case "router":
		return "route"
	case "ap":
		return "wifi"
	case "phone":
		return "phone"
	case "host":
		return "server"
	case "printer":
		return "printer"
	case "ups":
		return "battery-charging"
	case topology.KindGateway, topology.KindGateways:
		return "shield"
	case topology.KindPeer:
		return "route"
	case topology.KindServer:
		return "server"
	case topology.KindSelf:
		return "monitor"
	case topology.KindClients:
		return "monitor"
	}
	return "circle-dot"
}

// topoKindKey is topology.kind.<kind>, each key written out for keys_test.
func topoKindKey(kind string) string {
	switch kind {
	case "switch":
		return "topology.kind.switch"
	case "router":
		return "topology.kind.router"
	case "ap":
		return "topology.kind.ap"
	case "phone":
		return "topology.kind.phone"
	case "host":
		return "topology.kind.host"
	case "printer":
		return "topology.kind.printer"
	case "ups":
		return "topology.kind.ups"
	case topology.KindGateway, topology.KindGateways, topology.KindClients:
		return "native.map.vpnEnd"
	case topology.KindPeer:
		return "native.map.peer"
	case topology.KindServer:
		return "native.map.serverFar"
	case topology.KindSelf:
		return "native.map.selfKind"
	}
	return "topology.kind.unknown"
}

// topoView is the maps' page: which one, its settings when they are open, what
// it shows, and the drawing.
func (u *ui) topoView(gtx C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	card := func(s string) layout.Widget {
		return func(gtx C) D {
			return th.Card(gtx, 28, func(gtx C) D {
				return layout.Center.Layout(gtx, th.Label(14, c.TextLight, s).Wrapped(4).Layout)
			})
		}
	}
	if len(p.targets) == 0 {
		return card(tr.T("topology.noTargets"))(gtx)
	}
	m := p.shown()
	gap := layout.Spacer{Height: 10}.Layout
	bare := u.aside.drawing && u.aside.bare
	parts := []layout.Widget{u.mapToolbar}
	if bare {
		parts = nil
	}
	if m.Part != nil {
		parts = append(parts, gap, u.crumbBar)
	}
	if p.open && !bare {
		parts = append(parts, gap, u.mapSetup)
	}
	if p.trace.open {
		parts = append(parts, gap, u.traceBar)
	}
	word := func(s string) {
		parts = append(parts, layout.Spacer{Height: 8}.Layout, u.note(s, true))
	}
	const warned = 3
	list := p.warnings[m.ID]
	for i, w := range list[:min(len(list), warned)] {
		if i == warned-1 && len(list) > warned {
			w += " " + tr.T("native.map.more", "count", len(list)-warned)
		}
		word(u.anon.shownText(w))
	}
	if m.Picture != "" {
		if pic := u.picture(m.Picture); pic.missing {
			word(tr.T("dashboard.mapBackgroundMissing", "name", m.Picture))
		}
	}
	canvas := -1
	if len(p.all.Nodes) == 0 {
		why := tr.T("native.map.noDevices")
		if m.Part != nil {
			why = tr.T("native.map.partGone", "map", u.mapName(p.lineage(m)[0]))
		}
		parts = append(parts, gap, card(why))
	} else {
		canvas = len(parts) + 3
		parts = append(parts, gap, u.mapLegend, gap, u.topoCanvas)
		if !bare {
			parts = append(parts, layout.Spacer{Height: 8}.Layout, th.Label(12, c.Muted, tr.T("native.map.help")).Layout)
		}
	}
	// The drawing has the height the rest leaves, and the page scrolls when
	// that is not enough to read it.
	left := gtx.Constraints.Max.Y
	type drawn struct {
		call op.CallOp
		dims D
	}
	pieces := make([]drawn, len(parts))
	for i, w := range parts {
		if i == canvas {
			continue
		}
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, 1<<20)}
		r := op.Record(gtx.Ops)
		pieces[i].dims = w(g)
		pieces[i].call = r.Stop()
		left -= pieces[i].dims.Size.Y
	}
	p.page.Axis = layout.Vertical
	return p.page.Layout(gtx, len(parts), func(gtx C, i int) D {
		if i == canvas {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, max(left, gtx.Dp(360))))
			return parts[i](gtx)
		}
		pieces[i].call.Add(gtx.Ops)
		return pieces[i].dims
	})
}

// mapToolbar is the map shown, its settings, how often it is read again and
// when it was, and what is done with the drawing.
func (u *ui) mapToolbar(gtx C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	names := make([]string, len(p.doc.Maps))
	for i, m := range p.doc.Maps {
		names[i] = u.mapName(m)
		if p.choice.Open() {
			names[i] = strings.Repeat("    ", len(p.lineage(m))-1) + names[i] // under the one it is a part of
		}
	}
	words := []string{tr.T("native.operations.refreshOff")}
	for _, d := range mapPeriods[1:] {
		if d < time.Minute {
			words = append(words, strconv.Itoa(int(d/time.Second))+" s")
		} else {
			words = append(words, strconv.Itoa(int(d/time.Minute))+" min")
		}
	}
	round := func(gtx C) D {
		if p.reading == nil {
			kind := kit.Secondary
			if p.ended[p.shown().ID].IsZero() {
				kind = kit.Primary
			}
			return th.Button(&p.refresh, kind, tr.T("native.map.refresh")).WithIcon("refresh-cw").Off(len(p.devicesOf(p.shown())) == 0).Layout(gtx)
		}
		word := tr.T("native.map.asking")
		if pr := p.progress; pr != nil && pr.Tables {
			word = tr.T("native.map.readingTables", "done", pr.Walked, "total", pr.Walked+pr.Pending)
		} else if pr != nil {
			word = tr.T("topology.progress", "walked", pr.Walked, "pending", pr.Pending)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Button(&p.stop, kit.Secondary, tr.T("topology.cancel")).WithIcon("square").Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Label(13, c.Muted, word).Layout),
		)
	}
	parts := []func(C) D{
		u.toolSelect(tr.T("native.map.choose"), &p.choice, 200, names...),
		th.Button(&p.setup, kit.Tertiary, tr.T("native.map.setup")).WithIcon("settings").On(p.open).Layout,
		func(gtx C) D {
			return th.Tip(&p.everyTip, tr.T("native.map.everyHint")).Layout(gtx, u.toolSelect(tr.T("native.operations.refresh"), &p.every, 90, words...))
		},
		round,
	}
	if text, found := u.lookedFor(); true {
		parts = append(parts, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Field(&p.find, tr.T("native.map.find")).WithIcon("search").Wide(190).Layout),
				layout.Rigid(func(gtx C) D {
					if text == "" {
						return D{}
					}
					return layout.Inset{Left: 8}.Layout(gtx, th.Label(13, c.Muted, tr.T("native.map.found", "count", len(found))).Layout)
				}))
		})
	}
	if p.before != nil {
		parts = append(parts, th.Button(&p.undo, kit.Tertiary, tr.T("mibEditor.undo")).WithIcon("undo-2").Smaller().Layout)
	}
	return kit.Flow(gtx, 12, append(parts,
		func(gtx C) D {
			return th.Tip(&p.views.tip, tr.T("native.map.view.hint")).Layout(gtx,
				th.Button(&p.views.toggle, kit.Tertiary, tr.T("native.map.view.title")).WithIcon("sliders-horizontal").On(p.board == boardViews).Smaller().Layout)
		},
		func(gtx C) D {
			return th.Tip(&p.coreTip, tr.T("native.map.coreHint")).Layout(gtx,
				th.Button(&p.coreOnly, kit.Tertiary, tr.T("native.map.core")).WithIcon("network").On(p.shown().Core).Smaller().Layout)
		},
		th.Button(&p.trace.toggle, kit.Tertiary, tr.T("native.map.path")).WithIcon("route").On(p.trace.open).Smaller().Layout,
		func(gtx C) D {
			return th.Tip(&p.byTip, tr.T("native.map.byHint")).Layout(gtx, u.toolSelect(tr.T("native.map.by.title"), &p.by, 170, u.gatherWords()...))
		},
		u.toolSelect(tr.T("native.map.shape"), &p.shape, 120,
			tr.T("native.map.shapeOrganic"), tr.T("native.map.shapeStar"), tr.T("native.map.shapeTree"), tr.T("native.map.shapeRing")),
		func(gtx C) D {
			return th.Tip(&p.foldTip, tr.T("native.map.foldHint")).Layout(gtx,
				th.Button(&p.foldMenu, kit.Tertiary, tr.T("native.map.foldTitle")).WithIcon("chevrons-down-up").On(len(p.folds) > 0).
					Off(!p.shown().gathered()).Smaller().Layout)
		},
		func(gtx C) D {
			// Nothing to join when no outline is drawn.
			return th.Tip(&p.joinTip, tr.T("native.map.joinHint")).Layout(gtx,
				th.Button(&p.join, kit.Tertiary, tr.T("native.map.join")).WithIcon("minimize").On(p.shown().Joined && p.shown().gathered()).
					Off(!p.shown().gathered()).Smaller().Layout)
		},
		func(gtx C) D {
			return th.Tip(&p.flow.tip, tr.T("native.map.trafficHint")).Layout(gtx,
				th.Button(&p.flow.toggle, kit.Tertiary, tr.T("native.map.traffic")).WithIcon("activity").On(p.shown().Traffic).Smaller().Layout)
		},
		func(gtx C) D {
			return th.Tip(&p.layers.tip, tr.T("native.map.layersTip")).Layout(gtx,
				th.Button(&p.layers.toggle, kit.Tertiary, tr.T("native.map.layers")).WithIcon("layers").On(len(p.shown().Layers) > 0 || p.board == boardLayers).Smaller().Layout)
		},
		func(gtx C) D {
			return th.Tip(&p.weakTip, tr.T("native.map.weakTip")).Layout(gtx,
				th.Button(&p.weakest, kit.Tertiary, tr.T("native.map.weak")).WithIcon("circle-alert").On(p.board == boardWeak).Smaller().Layout)
		},
		th.Button(&p.relayout, kit.Tertiary, tr.T("topology.relayout")).WithIcon("workflow").Smaller().Layout,
		func(gtx C) D {
			return th.Tip(&p.out.tip, tr.T("native.map.export.hint")).Layout(gtx,
				th.Button(&p.out.toggle, kit.Tertiary, tr.T("common.export")).WithIcon("download").Off(p.pos == nil).Smaller().Layout)
		},
		u.detachButton)...)
}

// mapSetup is what the map shown is made of.
func (u *ui) mapSetup(gtx C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	depths := []string{tr.T("topology.depthNone"),
		tr.T("topology.depthHops", "count", 1), tr.T("topology.depthHops", "count", 2), tr.T("topology.depthHops", "count", 3), tr.T("native.map.everyHop")}
	hinted := func(w layout.Widget, hint string) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(w), layout.Rigid(func(gtx C) D {
				if hint == "" {
					return D{}
				}
				return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, c.Muted, hint).Wrapped(4).Layout)
			}))
		}
	}
	line := func(label string, w layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(130)
					gtx.Constraints.Max.X = gtx.Constraints.Min.X
					return layout.Inset{Top: 7}.Layout(gtx, th.Label(13, c.TextLight, label).Wrapped(2).Layout)
				}),
				layout.Flexed(1, w))
		}
	}
	followed := ""
	if p.depth.Selected > 0 {
		followed = tr.T("native.map.depthHint", "count", app.MaxFollowed)
	}
	if p.depth.Selected == everyHop {
		followed += " " + tr.T("native.map.everyHopHint")
	}
	named := func(gtx C) D {
		if p.removing {
			return kit.Flow(gtx, 10,
				func(gtx C) D {
					ask := tr.T("native.map.deleteAsk", "name", u.mapName(p.shown()))
					if n := len(p.descendants(p.shown())); n > 0 {
						ask = tr.T("native.map.deleteAskAll", "name", u.mapName(p.shown()), "count", n)
					}
					return layout.Inset{Top: 7}.Layout(gtx, th.Label(13, c.Text, ask).Wrapped(3).Layout)
				},
				th.Button(&p.yes, kit.Danger, tr.T("common.delete")).Layout,
				th.Button(&p.no, kit.Secondary, tr.T("common.cancel")).Layout)
		}
		return kit.Flow(gtx, 10,
			func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(260))
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				hint := tr.T("native.map.first")
				if m := p.shown(); m.Part != nil {
					hint = u.partName(m)
				}
				return th.Field(&p.name, hint).Layout(gtx)
			},
			th.Button(&p.add, kit.Tertiary, tr.T("native.map.new")).WithIcon("plus").Off(len(p.doc.Maps) >= maxMaps).Layout,
			th.Button(&p.remove, kit.Tertiary, tr.T("native.map.delete")).WithIcon("trash-2").Off(!p.removable(p.shown())).Layout)
	}
	pictures := append([]string{tr.T("native.map.noPicture")}, p.pictures...)
	drawing := line(tr.T("native.map.drawing"), th.Checkbox(&p.moves, tr.T("native.map.animate")).Layout)
	picture := line(tr.T("native.map.picture"), hinted(func(gtx C) D {
		return kit.Flow(gtx, 10, th.Select(&p.picture, pictures...).Wide(240).Layout,
			th.Button(&p.addPicture, kit.Tertiary, tr.T("native.map.addPicture")).WithIcon("image").Layout)
	}, tr.T("native.map.pictureHint")))
	return th.Card(gtx, 14, func(gtx C) D {
		if m := p.shown(); m.Part != nil {
			return u.rows(gtx, 12,
				line(tr.T("native.map.name"), named),
				line(tr.T("native.map.devices"), func(gtx C) D {
					way := p.lineage(m)
					return layout.Inset{Top: 7}.Layout(gtx, th.Label(13, c.Muted, tr.T("native.map.partHint", "map", u.mapName(way[len(way)-2]))).Wrapped(4).Layout)
				}),
				drawing, picture)
		}
		return u.rows(gtx, 12,
			line(tr.T("native.map.name"), named),
			line(tr.T("native.map.devices"), func(gtx C) D { return u.targetPickView(gtx, &p.seeds, u.network.book, p.targets, p.labels) }),
			line(tr.T("topology.depth"), hinted(func(gtx C) D {
				return kit.Flow(gtx, 14, th.Select(&p.depth, depths...).Wide(240).Layout, func(gtx C) D {
					return layout.Inset{Top: 7}.Layout(gtx, th.Checkbox(&p.heard, tr.T("native.map.showHeard")).Layout)
				})
			}, followed)),
			line(tr.T("native.map.links"), hinted(th.Checkbox(&p.tables, tr.T("native.map.showTables")).Layout, tr.T("native.map.tablesHint"))),
			drawing, picture)
	})
}

// mapLegend counts what is drawn, says when it was read, and what each mark
// means, of those there are.
func (u *ui) mapLegend(gtx C) D { return kit.Flow(gtx, 18, u.legendParts(false)...) }

// legendParts are its parts; still leaves out what is there to be pressed, on a
// picture.
func (u *ui) legendParts(still bool) []func(C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	legend := func(mark func(gtx C) D, text string) func(C) D {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(mark), layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Label(13, c.Muted, text).Layout))
		}
	}
	ring := func(state mapState) func(gtx C) D {
		return func(gtx C) D {
			s := gtx.Dp(16)
			k := float32(gtx.Dp(1))
			topoRing(gtx, f32.Pt(float32(s)/2, float32(s)/2), 6*k, 2*k, state, c, 2.5*k, 2*k, 1)
			return D{Size: image.Pt(s, s)}
		}
	}
	line := func(l topology.Link) func(gtx C) D {
		return func(gtx C) D {
			w, h := gtx.Dp(22), gtx.Dp(16)
			k := float32(gtx.Dp(1))
			col, dash, gap := linkStyle(l, c)
			topoLine(gtx, f32.Pt(k, float32(h)/2), f32.Pt(float32(w)-k, float32(h)/2), 2*k, col, dash*k, gap*k)
			return D{Size: image.Pt(w, h)}
		}
	}
	states := map[mapState]int{}
	devices := 0
	for i := range p.all.Nodes {
		if n := &p.all.Nodes[i]; !farEnd(n.Kind) {
			devices++
			states[p.stateOf(n)]++
		}
	}
	drawn := p.standing(func(kind string) bool { return !farEnd(kind) })
	links, lost, oneSided, supposed := 0, 0, 0, 0
	for _, l := range p.all.Links {
		if !l.Wired() {
			continue
		}
		links++
		if l.Lost {
			lost++
		} else if l.Supposed {
			supposed++
		} else if !l.Both {
			oneSided++
		}
	}
	parts := []func(C) D{
		th.Label(13, c.Text, tr.T("topology.summary", "nodes", devices, "links", links)).Bold().Layout,
	}
	if drawn < devices {
		parts = append(parts, th.Label(13, c.Accent, tr.T("native.map.drawn", "count", drawn)).Layout)
	}
	// Another map may have asked these devices, and this one none yet.
	if at := p.ended[p.shown().ID]; !at.IsZero() {
		parts = append(parts, th.Label(13, c.Muted, tr.T("native.operations.readAt", "time", at.Format("15:04:05"))).Layout)
	} else if states[mapAnswers]+states[mapAlerted]+states[mapSilent] == 0 {
		parts = append(parts, th.Label(13, c.Muted, tr.T("native.map.never")).Layout)
	}
	for _, s := range []struct {
		state mapState
		word  string
	}{{mapAnswers, tr.T("native.map.answers", "count", states[mapAnswers])}, {mapAlerted, tr.T("native.map.alerted", "count", states[mapAlerted])},
		{mapSilent, tr.T("native.map.silent", "count", states[mapSilent])}, {mapUnasked, tr.T("native.map.unasked", "count", states[mapUnasked])},
		{mapHeard, tr.T("native.map.heard", "count", states[mapHeard])}} {
		if states[s.state] > 0 {
			parts = append(parts, legend(ring(s.state), s.word))
		}
	}
	if n := states[mapAlerted] + states[mapSilent]; !still && (n > 0 || p.board == boardProblems) {
		parts = append(parts, u.problemsButton(n))
	}
	if oneSided > 0 {
		parts = append(parts, legend(line(topology.Link{}), tr.T("topology.oneSided")))
	}
	if supposed > 0 {
		parts = append(parts, legend(line(topology.Link{Supposed: true}), tr.T("native.map.supposed")))
	}
	if lost > 0 {
		parts = append(parts, legend(line(topology.Link{Lost: true}), tr.T("native.map.lost")))
	}
	parts = append(parts, u.cableLegend(legend)...)
	switch by := p.shown().Group; {
	case len(p.all.Nodes) == 0 || by == byNetwork || by == byNothing:
	case p.shown().Core && (by == bySwitch || by == byVLAN):
		parts = append(parts, th.Label(13, c.Muted, tr.T("native.map.byEnds")).Layout)
	case p.nothingSaid() && p.layers.stop == nil:
		parts = append(parts, th.Label(13, c.Warn, tr.T("native.map.byNone")).Layout)
	}
	if p.netsDrawn() && len(p.nets) > 0 {
		parts = append(parts, legend(func(gtx C) D { return th.Mark(gtx, p.netTint(p.nets[0].Prefix, c), 14) }, tr.T("native.map.networksHalo")))
	}
	parts = append(parts, u.vlanLegend(legend)...)
	parts = append(parts, u.treeLegend(legend)...)
	parts = append(parts, u.faultLegend(legend)...)
	parts = append(parts, u.routingLegend(legend)...)
	parts = append(parts, u.serviceLegend(legend)...)
	parts = append(parts, u.machineLegend(legend)...)
	parts = append(parts, u.vpnLegend(legend)...)
	parts = append(parts, u.trafficLegend(legend)...)
	if n := len(p.unanswered[p.shown().ID]); n > 0 && !still {
		parts = append(parts, func(gtx C) D {
			return th.Tip(&p.mutedTip, tr.T("native.map.mutedHint")).Layout(gtx,
				th.Label(13, c.Muted, tr.T("native.map.muted", "count", n)).Layout)
		})
	}
	if n := p.toFollow(); n > 0 && p.reading == nil && !still {
		parts = append(parts, func(gtx C) D {
			return th.Tip(&p.followTip, tr.T("native.map.followHint")).Layout(gtx,
				th.Button(&p.follow, kit.Tertiary, tr.T("native.map.follow", "count", n)).WithIcon("workflow").Smaller().Layout)
		})
	}
	return parts
}

// topoCanvas is .canvas: the map, panned and zoomed by the pointer, its
// devices moved by it, and the one chosen described beside it.
func (u *ui) topoCanvas(gtx C) D {
	p := &u.network.topo
	th := u.th
	c := th.C
	size := gtx.Constraints.Max
	p.dp, p.canvas = gtx.Metric.PxPerDp, size
	fitted := func() {
		// The drawing in its box as an SVG's viewBox is: scaled to fit, centred.
		p.fit = float32(math.Min(float64(size.X)/p.w, float64(size.Y)/p.h))
		p.origin = f32.Pt((float32(size.X)-float32(p.w)*p.fit)/2, (float32(size.Y)-float32(p.h)*p.fit)/2)
	}
	if p.fresh || p.pos == nil {
		was := [2]float64{p.w, p.h}
		origin, fit, view := p.origin, float64(p.fit), p.view
		dp := float64(gtx.Metric.PxPerDp)
		u.settle(float64(size.X)/dp, float64(size.Y)/dp)
		if was != [2]float64{p.w, p.h} || p.view.scale == 0 {
			p.view, p.labelW, p.motion.flight = topoView{scale: 1}, map[string]float64{}, nil
		}
		fitted()
		p.motion.arrive(p, gtx.Now, func(q topoPoint) topoPoint {
			if fit <= 0 || p.fit <= 0 {
				return q
			}
			// Where it was in the window, whatever the drawing's size was.
			on := func(q, view, scale float64, origin float32) float64 { return float64(origin) + fit*(view+q*scale) }
			x, y := on(q.X, view.x, view.scale, origin.X), on(q.Y, view.y, view.scale, origin.Y)
			return topoPoint{((x-float64(p.origin.X))/float64(p.fit) - p.view.x) / p.view.scale, ((y-float64(p.origin.Y))/float64(p.fit) - p.view.y) / p.view.scale}
		})
	}
	fitted()
	if p.makeRoom != "" {
		// What was there makes room for what has just come out.
		p.grab("", p.groupOf[p.makeRoom], false)
		if p.sway == nil {
			p.grab(p.makeRoom, "", false)
		}
		if p.sway != nil {
			clear(p.sway.close)
		}
		p.makeRoom = ""
	}
	if p.toFit {
		p.toFit = false
		p.fitDrawn(gtx.Now)
	}
	p.joinLinks()
	u.topoPointer(gtx)
	p.swayOn(gtx)
	p.motion.step(gtx, p)
	p.marksUpdate(gtx)

	r := image.Rectangle{Max: size}
	radius := gtx.Dp(6)
	func() {
		defer clip.UniformRRect(r, radius).Push(gtx.Ops).Pop()
		paint.Fill(gtx.Ops, c.Bg)
		u.topoPicture(gtx)
		u.topoDraw(gtx)
		event.Op(gtx.Ops, p)
		if p.drag != nil && p.drag.node == "" {
			pointer.CursorGrabbing.Add(gtx.Ops)
		} else {
			pointer.CursorGrab.Add(gtx.Ops)
		}
	}()
	kit.Outline(gtx, c.Border, r, radius, gtx.Dp(1))
	u.mapZoom(gtx, size)
	u.focusBar(gtx, size)
	if n := p.byID[p.selected]; p.described() {
		inset := gtx.Dp(mapInset)
		w := min(gtx.Dp(mapDetails), size.X-2*inset)
		off := op.Offset(image.Pt(size.X-inset-w, inset)).Push(gtx.Ops)
		dgtx := gtx
		dgtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, size.Y-2*inset)}
		u.topoDetails(dgtx, func() []layout.Widget {
			switch {
			case n != nil:
				return u.deviceDetails(n)
			case p.net != "":
				return u.groupDetails(p.net)
			case p.threadNow() != nil:
				return u.threadDetails(p.threadNow())
			case p.linkNamed():
				l, _, _ := p.linkNow()
				return u.linkDetails(l)
			case p.board == boardWeak:
				return u.boardWeakRows()
			case p.board == boardLoad:
				return u.boardLoadRows()
			case p.board == boardLayers:
				return u.boardLayersRows()
			case p.board == boardProblems:
				return u.boardProblemsRows()
			case p.board == boardViews:
				return u.boardViewsRows()
			}
			return u.traceDetails()
		}())
		off.Pop()
	}
	p.pointedAt(gtx)
	return D{Size: size}
}

// topoPicture is the map's background, under the devices and moving with them.
func (u *ui) topoPicture(gtx C) {
	p := &u.network.topo
	pic := u.picture(p.shown().Picture)
	if pic == nil || !pic.ready {
		return
	}
	k := p.fit * float32(p.view.scale)
	size := image.Pt(int(float32(p.w)*k), int(float32(p.h)*k))
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	at := image.Pt(int(p.origin.X+p.fit*float32(p.view.x)), int(p.origin.Y+p.fit*float32(p.view.y)))
	defer op.Offset(at).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(size)
	pic.src.Layout(gtx)
}

// unitAt is svgPoint: a position in the canvas in the drawing's units,
// before the pan and the zoom.
func (p *topoPage) unitAt(pos f32.Point) topoPoint {
	if p.fit <= 0 {
		return topoPoint{}
	}
	return topoPoint{float64((pos.X - p.origin.X) / p.fit), float64((pos.Y - p.origin.Y) / p.fit)}
}

// placeAt is a point of the drawing as the devices' places are given.
func (p *topoPage) placeAt(at topoPoint) topoPoint {
	return topoPoint{(at.X - p.view.x) / p.view.scale, (at.Y - p.view.y) / p.view.scale}
}

// nodeAt is the device under a point of the drawing, its circle or its
// label: the one drawn last, which is on top.
func (p *topoPage) nodeAt(at topoPoint) string {
	s := p.view.scale
	for i := len(p.graph.Nodes) - 1; i >= 0; i-- {
		id := p.graph.Nodes[i].ID
		q := p.pos[id]
		if q == nil || isFold(id) { // which is a group
			continue
		}
		dx, dy := at.X-(p.view.x+q.X*s), at.Y-(p.view.y+q.Y*s)
		r := float64(p.drawnRadius(id, p.fit*float32(s)) / p.fit)
		if math.Hypot(dx, dy) <= r {
			return id
		}
		if math.Abs(dx) <= max(p.labelW[id]*s, r) && dy >= r && dy <= r+(nameUnder+6)*s {
			return id
		}
	}
	return ""
}

// topoPointer is onWheel, startPan, startNode, onMove and endDrag.
func (u *ui) topoPointer(gtx C) {
	p := &u.network.topo
	f := pointer.Filter{Target: p, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
		ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}
	if len(p.plugged.dots) > 0 {
		f.Kinds |= pointer.Move | pointer.Leave // which is a frame each time
	} else {
		p.plugged.over = nil
	}
	for {
		ev, ok := gtx.Event(f)
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		at := p.unitAt(e.Position)
		switch e.Kind {
		case pointer.Move:
			p.plugged.over = &e.Position
		case pointer.Leave:
			p.plugged.over = nil
		case pointer.Scroll:
			if e.Scroll.Y == 0 {
				break
			}
			// A notch is about ten units and zooms by a tenth, as a wheel
			// event does in the webview; down zooms out. The point under
			// the pointer stays under it.
			p.motion.flight, p.views.refit = nil, false
			steps := math.Max(-3, math.Min(3, float64(e.Scroll.Y)/10))
			scale := math.Min(mapZoomIn, math.Max(mapZoomOut, p.view.scale*math.Pow(1.1, -steps)))
			p.view = topoView{
				x:     at.X - (at.X-p.view.x)*scale/p.view.scale,
				y:     at.Y - (at.Y-p.view.y)*scale/p.view.scale,
				scale: scale,
			}
		case pointer.Press:
			p.motion.flight, p.views.refit = nil, false
			if e.Buttons != pointer.ButtonPrimary {
				// Another button moves the map wherever it is pressed: over a
				// network that is all there is to see, too.
				if e.Buttons == pointer.ButtonSecondary || e.Buttons == pointer.ButtonTertiary {
					p.drag = &topoDrag{from: at, view: p.view, pan: true, menu: e.Buttons == pointer.ButtonSecondary, press: e.Position}
				}
				break
			}
			if dot := p.plugged.dotAt(e.Position); dot != nil {
				p.drag = &topoDrag{node: dot.on, from: at}
			} else if id := p.nodeAt(at); id != "" {
				p.drag = &topoDrag{node: id, from: at}
			} else if net := p.tagAt(e.Position); net != "" {
				p.drag = &topoDrag{net: net, from: at}
			} else if key := p.threadUnder(e.Position); key != "" {
				p.drag = &topoDrag{thread: key, from: at, view: p.view}
			} else {
				// A link is chosen by a click, and what it is drawn on is moved.
				d := &topoDrag{from: at, view: p.view, link: p.linkUnder(gtx, p.fit*float32(p.view.scale), p.placeAt(at))}
				if net := p.netUnder(p.placeAt(at), gtx.Now); net != "" && !p.fills(net, gtx.Now) {
					d.net = net
				} else if d.link == "" {
					p.choose(chosen{})
				}
				p.drag = d
			}
		case pointer.Drag:
			d := p.drag
			if d == nil {
				break
			}
			dx, dy := (at.X-d.from.X)/p.view.scale, (at.Y-d.from.Y)/p.view.scale
			if d.menu && !d.moved && length(e.Position.Sub(d.press)) < 4*p.dp {
				break // a hand that shakes asks for the menu all the same
			}
			if math.Abs(dx)+math.Abs(dy) > 2 {
				d.moved = true
			}
			if d.node == "" && d.net == "" {
				p.view.x, p.view.y = d.view.x+at.X-d.from.X, d.view.y+at.Y-d.from.Y
				break
			}
			if !d.moved {
				break
			}
			to := p.placeAt(at)
			if p.sway == nil || !p.sway.held {
				if p.grab(d.node, d.net, true); p.sway == nil {
					break
				}
				// Held where it was pressed.
				b, from := p.sway.bodies[p.sway.hand], p.placeAt(d.from)
				if d.again {
					from = to
				}
				d.off, d.again = topoPoint{b.X - from.X, b.Y - from.Y}, true
			}
			p.sway.move(to.X+d.off.X, to.Y+d.off.Y)
		case pointer.Release:
			d := p.drag
			if p.drag = nil; d == nil {
				break
			}
			if p.sway != nil {
				p.sway.held = false
			}
			switch {
			case d.menu && !d.moved:
				u.openMapMenu(p.under(gtx, e.Position))
			case d.moved || d.pan:
			case d.node != "":
				p.choose(chosen{node: d.node})
				p.uncover(gtx.Now, d.node)
			case d.link != "":
				p.choose(chosen{link: d.link})
			case d.net != "":
				p.tap(d.net, e.Time)
			case d.thread != "":
				p.chooseThread(d.thread)
			default:
				if net := p.netUnder(p.placeAt(at), gtx.Now); net != "" {
					p.tap(net, e.Time)
				}
			}
		case pointer.Cancel:
			if p.drag = nil; p.sway != nil {
				p.sway.held = false
			}
		}
	}
}

// under is what is drawn at a point of the canvas.
func (p *topoPage) under(gtx C, pos f32.Point) chosen {
	at := p.unitAt(pos)
	if dot := p.plugged.dotAt(pos); dot != nil {
		return chosen{node: dot.on}
	}
	if id := p.nodeAt(at); id != "" {
		return chosen{node: id}
	}
	if net := p.tagAt(pos); net != "" {
		return chosen{net: net}
	}
	if key := p.threadUnder(pos); key != "" {
		return chosen{thread: key}
	}
	if key := p.linkUnder(gtx, p.fit*float32(p.view.scale), p.placeAt(at)); key != "" {
		return chosen{link: key}
	}
	return chosen{net: p.netUnder(p.placeAt(at), gtx.Now)}
}

// topoDraw draws the networks, the links over them, then the devices.
func (u *ui) topoDraw(gtx C) {
	p := &u.network.topo
	th := u.th
	c := th.C
	now := gtx.Now
	s, fit := float32(p.view.scale), p.fit
	at := func(q topoPoint) f32.Point {
		return f32.Pt(p.origin.X+fit*(float32(p.view.x)+float32(q.X)*s), p.origin.Y+fit*(float32(p.view.y)+float32(q.Y)*s))
	}
	unit := fit * s // pixels a unit of the drawing, zoomed
	// A name too small to be read is not drawn: a thousand of them, shaped
	// again at every frame, take longer than all the rest.
	named := 12*unit >= float32(gtx.Sp(45))/10
	seen := layout.FPt(gtx.Constraints.Max)

	// What is looked for stands out by the rest standing back.
	text, found := u.lookedFor()
	is := make(map[string]bool, len(found))
	for _, id := range found {
		is[p.drawnAs(id)] = true
	}
	const back = 0.2
	way := map[string]bool{}
	for id := range p.trace.on {
		way[p.drawnAs(id)] = true
	}
	falling := map[string]bool{}
	if p.falls != "" {
		falling[p.drawnAs(p.falls)] = true
		for id := range p.cut {
			falling[p.drawnAs(id)] = true
		}
	}
	aside, lits := p.standsBack(now), p.litNow(now)
	shown := func(id string) float64 {
		if len(p.folds) > 0 {
			id = p.drawnAs(id)
		}
		switch {
		case text != "":
			if !is[id] {
				return back
			}
		case p.falls != "":
			if !falling[id] {
				return back
			}
		case p.trace.on != nil && !way[id], p.lit != nil && !p.lit.nodes[id]:
			return back
		}
		return aside(id)
	}

	p.looks.next()
	areas := p.areas(now)
	for i := range areas {
		if a := &areas[i]; p.falls != "" && a.fold == nil && !slices.ContainsFunc(a.group.nodes, func(id string) bool { return id == p.falls || p.cut[id] }) {
			a.there *= 0.35
		}
	}
	u.drawAreas(gtx, areas, at, unit)
	left := p.motion.fading(now)
	// Dashes no longer than they are wide are a grey line, and thousands of
	// strokes.
	tiny := unit < 0.45*p.dp
	lines, busy, thick := topoLines{seen: seen}, topoLines{seen: seen}, p.thick(unit)
	cores := topoLines{seen: seen} // over all the lines
	link := func(look lineLook, a, b topoPoint, k float64) {
		if tiny && look.dash > 0 {
			look.dash, look.gap, k = 0, 0, k*0.55
		}
		look.put(&lines, &cores, at(a), at(b), unit, thick, k)
	}
	rates := p.ratesNow()
	lights, tubes := topoLines{seen: seen}, topoLines{seen: seen}
	// tunnel draws a link that is no cable, with what goes through it.
	tunnel := func(on *topoLines, i int, l *topology.Link, a, b f32.Point, k float64) {
		tube(on, l, c, a, b, unit, thick, math.Round(k*16)/16)
		if rates != nil && i >= 0 && rates[i].known {
			u.runRate(&lights, linkKey(*l), []f32.Point{a, b}, tubeWide*0.8*thick, tubeWide*0.8*thick, rates[i], unit, k)
		}
	}
	p.flow.step = float32(min(max(now.Sub(p.flow.last).Seconds(), 0), 0.1))
	p.flow.last = now
	u.drawThreads(gtx, areas, at, unit, tiny, shown, &lights)
	for _, g := range p.motion.goneLinks {
		if g.l.Tunnel != nil {
			tunnel(&tubes, -1, &g.l, at(g.a), at(g.b), left)
			continue
		}
		if g.l.Session != nil {
			arc(&tubes, &g.l, c, onCanvas(bowed(g.a, g.b, 1), at), unit, thick, 0, tiny, left)
			continue
		}
		if len(p.threads) > 0 && p.groupOf[g.l.A] != p.groupOf[g.l.B] {
			continue // it was in a thread
		}
		look := lineLook{first: 2, last: 2}
		look.col, look.dash, look.gap = linkStyle(g.l, c)
		link(look, g.a, g.b, left)
	}
	var chosen []int
	halo := topoLines{seen: seen}
	for i, l := range p.graph.Links {
		from, to, ok := p.ends(&l, now)
		if !ok {
			continue
		}
		if k, ofChosen := p.linkLit(l, now); k > 0 || ofChosen {
			chosen = append(chosen, i)
			line := onCanvas(p.lineOf(i, from, to), at)
			first, last := p.widthsOf(i)
			if k > 0 {
				u.glowLine(gtx, &halo, line, float32(first)*thick, float32(last)*thick, thick, k, linkKey(l) == p.marks.gone.link)
			} else {
				halo.narrows(line, float32(first+5)*thick, float32(last+5)*thick, faded(c.Accent, 0.28), 0, 0)
			}
			continue
		}
		if p.threaded[i] {
			continue
		}
		a, b := beside(from, to, p.lanes[i])
		first, last := p.widthsOf(i)
		k := p.motion.there(linkKey(l), now) * min(shown(l.A), shown(l.B), p.linkThere(l))
		if l.Tunnel != nil {
			tunnel(&tubes, i, &p.graph.Links[i], at(a), at(b), k)
			continue
		}
		if l.Session != nil {
			arc(&tubes, &p.graph.Links[i], c, onCanvas(p.lineOf(i, from, to), at), unit, thick, 0, tiny, k)
			continue
		}
		if rates != nil && rates[i].known {
			line, from, to := []f32.Point{at(a), at(b)}, float32(first)*thick, float32(last)*thick
			u.laned(&lines, &busy, line, from, to, rates[i], k)
			u.runRate(&lights, linkKey(l), line, from, to, rates[i], unit, k)
			continue
		}
		link(p.lookOf(i, c), a, b, k)
	}
	halo.draw(gtx)
	lines.draw(gtx)
	cores.draw(gtx)
	busy.draw(gtx)
	u.drawBundles(gtx, at, unit, shown)
	u.drawBars(gtx, at, unit, shown)
	tubes.draw(gtx)
	for _, i := range chosen {
		l := p.graph.Links[i]
		from, to, _ := p.ends(&l, now)
		a, b := beside(from, to, p.lanes[i])
		if l.Tunnel != nil {
			over := topoLines{seen: seen}
			tunnel(&over, i, &p.graph.Links[i], at(a), at(b), 1)
			over.draw(gtx)
			continue
		}
		if l.Session != nil {
			over := topoLines{seen: seen}
			arc(&over, &p.graph.Links[i], c, onCanvas(p.lineOf(i, from, to), at), unit, thick, 1, false, 1)
			over.draw(gtx)
			continue
		}
		look := p.lookOf(i, c)
		if !l.Lost && !p.dressed() {
			look.col = c.Accent
		}
		first, last := look.first, look.last
		over, core := topoLines{seen: seen}, topoLines{seen: seen}
		if rates != nil && rates[i].known {
			line, from, to := []f32.Point{at(a), at(b)}, float32(first)*thick, float32(last)*thick
			ways := topoLines{seen: seen}
			u.laned(&ways, &ways, line, from, to, rates[i], 1)
			ways.draw(gtx)
			u.runRate(&lights, linkKey(l), line, from, to, rates[i], unit, 1)
			continue
		}
		look.first, look.last = first+1, last+1
		look.put(&over, &core, at(a), at(b), unit, thick, 1)
		over.draw(gtx)
		core.draw(gtx)
	}
	u.drawAsked(gtx, at, unit, thick)
	lights.draw(gtx)
	if len(lights.order) > 0 && !p.doc.Still {
		flows(gtx)
	}

	u.drawTrace(gtx, at, unit)

	u.drawLit(gtx, lits, at, unit)
	var names []image.Rectangle // of the switches and the routers
	device := func(n *topology.Node, q topoPoint, k float64, state mapState) {
		o := at(q)
		if p.falls == n.ID || p.cut[n.ID] {
			state = mapSilent // as it would be
		}
		if room := 80 * unit; o.X < -room || o.Y < -room || o.X > seen.X+room || o.Y > seen.Y+room {
			return
		}
		// It comes out of a point, and is there at once for whoever looks for it.
		k0 := k
		k *= shown(n.ID)
		grow := float32(0.4 + 0.6*k0)
		if n.Kind == foldKind {
			if f := p.folds[n.ID]; f != nil {
				u.drawFold(gtx, f, o, grow, k, unit)
			}
			return
		}
		grown, r := unit*grow, p.drawnRadius(n.ID, unit)*grow
		width := 2 * grown
		if p.core[n.ID] {
			width = max(2.4*grown, 1.5*p.dp)
		}
		if t := p.motion.pulse(n.ID, now); t < 1 {
			ring, _ := ringColours(state, c)
			topoCircle(gtx, o, r+20*float32(eased(t))*unit, 2.5*unit, faded(ring, 0.7*(1-t)*k))
		}
		dash := 3 * unit
		if tiny {
			dash = 0
		}
		if state != mapHeard {
			dash = 0
		}
		side := r * iconPart
		if side < 5*p.dp {
			side = 0
		}
		if col, ok := p.haloOf(n.ID, c); ok {
			wide := r + max(haloWide*unit, 3*p.dp)*grow
			at := image.Rect(int(o.X-wide), int(o.Y-wide), int(o.X+wide), int(o.Y+wide))
			kit.Fill(gtx, faded(kit.Mix(col, c.Bg, 0.45), k), at, at.Dx()/2)
		}
		ring, inside := ringColours(state, c)
		p.looks.draw(gtx, o, shapeOf(n.Kind), r, width, dash, side, topoKindIcon(n.Kind), ring, inside, c.Text, k)

		lgtx := gtx
		lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
		if _, over := lits[n.ID]; named && !over {
			// The label under it, on the background so that a line does not run
			// through it: the webview's paint-order stroke.
			m := op.Record(gtx.Ops)
			dims := th.Label(unit2sp(gtx, 12*unit), faded(c.Text, k), p.nameOf(n, &u.anon)).Layout(lgtx)
			call := m.Stop()
			if unit > 0 {
				p.labelW[n.ID] = float64(float32(dims.Size.X) / 2 / unit)
			}
			top := int(o.Y+r+nameUnder*unit) - (dims.Size.Y - dims.Baseline)
			left := int(o.X) - dims.Size.X/2
			pad := int(math.Ceil(float64(1.5 * unit)))
			round := pad
			if round < 3 {
				round = 0 // which nobody sees, and a rectangle costs next to nothing
			}
			box := image.Rect(left-pad, top, left+dims.Size.X+pad, top+dims.Size.Y)
			kit.Fill(gtx, faded(kit.Wash(c.Bg, 0.85), k), box, round)
			if p.core[n.ID] {
				names = append(names, box)
			}
			off := op.Offset(image.Pt(left, top)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
		}

		// What is wrong, said by a mark and not by the colour alone.
		if mark := p.markOf(n, state); mark != "" {
			off := r * 0.72
			col := c.Kind(kit.StateBad)
			if state == mapAlerted {
				col = c.Kind(kit.StateWarn)
			}
			m := op.Record(gtx.Ops)
			dims := th.Label(unit2sp(gtx, 10*unit), faded(c.OnStatus, k), mark).Bold().Layout(lgtx)
			call := m.Stop()
			h := int(15 * unit)
			w := max(h, dims.Size.X+int(7*unit))
			box := image.Rect(0, 0, w, h).Add(image.Pt(int(o.X+off)-h/2, int(o.Y-off)-h/2))
			kit.Fill(gtx, faded(col, k), box, h/2)
			at := op.Offset(box.Min.Add(image.Pt((w-dims.Size.X)/2, (h-dims.Size.Y)/2))).Push(gtx.Ops)
			call.Add(gtx.Ops)
			at.Pop()
		}
	}
	for i := range p.motion.gone {
		g := &p.motion.gone[i]
		if g.fold != nil {
			u.drawFold(gtx, g.fold, at(p.motion.leaving(g, now)), 1, left, unit)
			continue
		}
		device(&g.n, p.motion.leaving(g, now), left, mapHeard)
	}
	for i := range p.graph.Nodes {
		if n := &p.graph.Nodes[i]; p.pos[n.ID] != nil {
			device(n, p.motion.at(n.ID, now), p.motion.there(n.ID, now), p.stateOf(n))
		}
	}
	u.drawTags(gtx, areas, at, unit)
	var taken []image.Rectangle
	for _, tag := range p.tags {
		taken = append(taken, tag.box)
	}
	taken = u.drawPlugged(gtx, at, unit, taken)
	taken = u.drawHeld(gtx, at, unit, shown, taken)
	taken = u.drawLitNames(gtx, lits, at, unit, taken)
	if !named {
		taken = u.drawCoreNames(gtx, at, unit, shown, lits, taken)
	}
	taken = u.drawLoads(gtx, at, unit, u.drawCounts(gtx, unit, append(taken, names...)))
	taken = u.drawBadges(gtx, at, unit, shown, taken)
	taken = u.drawNotes(gtx, at, unit, named, shown, taken)
	if named {
		for _, i := range chosen {
			taken = u.drawPorts(gtx, i, at, unit, taken)
		}
	}
	u.drawBeacon(gtx, at, unit)
	u.drawPointed(gtx, gtx.Constraints.Max)
}

// drawPorts writes a link's ports on it, each beside the device it is of and
// as far from it as it takes not to be on another; one that has no room is in
// the details alone. taken is where something is written.
func (u *ui) drawPorts(gtx C, i int, at func(topoPoint) f32.Point, unit float32, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	l := p.graph.Links[i]
	x, y, _ := p.ends(&l, gtx.Now)
	a, b := beside(x, y, p.lanes[i])
	d := math.Hypot(b.X-a.X, b.Y-a.Y)
	if d < 90 {
		return taken // no room between the two
	}
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	write := func(from, to topoPoint, port string) {
		if port == "" {
			return
		}
		m := op.Record(gtx.Ops)
		dims := u.th.Code(unit2sp(gtx, 10*unit), c.Text, port).Layout(lgtx)
		call := m.Stop()
		// Past the circle, and past the name when the link leaves downwards.
		away := 34.0
		if to.Y > from.Y {
			away += 18 * (to.Y - from.Y) / d
		}
		away += math.Abs(to.X-from.X) / d * float64(float32(dims.Size.X)/2/unit)
		pad := int(3 * unit)
		var box image.Rectangle
		for away = min(away, d*0.42); ; away += 16 {
			if away > d*0.46 {
				return
			}
			o := at(topoPoint{from.X + (to.X-from.X)/d*away, from.Y + (to.Y-from.Y)/d*away})
			box = image.Rectangle{Max: dims.Size.Add(image.Pt(2*pad, 0))}.Add(image.Pt(int(o.X)-dims.Size.X/2-pad, int(o.Y)-dims.Size.Y/2))
			if !slices.ContainsFunc(taken, box.Overlaps) {
				break
			}
		}
		taken = append(taken, box)
		kit.Fill(gtx, c.Card, box, pad)
		kit.Outline(gtx, c.Border, box, pad, max(gtx.Dp(1), 1))
		off := op.Offset(box.Min.Add(image.Pt(pad, 0))).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
	}
	write(a, b, l.APort)
	write(b, a, l.BPort)
	return taken
}

// mapZoom is the canvas's own buttons: closer, farther, and all of it.
func (u *ui) mapZoom(gtx C, size image.Point) {
	p := &u.network.topo
	th := u.th
	m := op.Record(gtx.Ops)
	gtx.Constraints = layout.Constraints{Max: size}
	dims := layout.Flex{}.Layout(gtx,
		layout.Rigid(th.Button(&p.zoomIn, kit.Secondary, "+").Smaller().Layout),
		layout.Rigid(layout.Spacer{Width: 4}.Layout),
		layout.Rigid(th.Button(&p.zoomOut, kit.Secondary, "−").Smaller().Layout),
		layout.Rigid(layout.Spacer{Width: 4}.Layout),
		layout.Rigid(func(gtx C) D {
			return th.Tip(&p.wholeTip, u.tr.T("native.map.whole")).Layout(gtx,
				th.Button(&p.whole, kit.Secondary, u.tr.T("native.map.all")).WithIcon("maximize").Smaller().Layout)
		}),
	)
	call := m.Stop()
	defer op.Offset(image.Pt(gtx.Dp(10), size.Y-dims.Size.Y-gtx.Dp(10))).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// markOf is the mark at the corner of a device: how many alerts it has, or
// that it does not answer.
func (p *topoPage) markOf(n *topology.Node, state mapState) string {
	switch total := p.alerts[n.ID].Total; {
	case state == mapSilent:
		return "!"
	case state != mapAlerted:
		return ""
	case total > 99:
		return "99+"
	default:
		return strconv.Itoa(total)
	}
}

// linkStyle is a link's colour, and its dash and gap when it has one: seen
// from both ends, from one, supposed, or by nobody who answers.
func linkStyle(l topology.Link, c kit.Colours) (col color.NRGBA, dash, gap float32) {
	switch {
	case l.Lost:
		return c.Bad, 2, 4
	case l.Supposed:
		return c.Muted, 1.5, 5
	case !l.Both:
		return c.Muted, 5, 4
	}
	return c.Muted, 0, 0
}

// ringColours are a device's circle's and its inside's.
func ringColours(state mapState, c kit.Colours) (ring, inside color.NRGBA) {
	switch state {
	case mapAnswers:
		ring = c.Good
	case mapAlerted:
		ring = c.Warn
	case mapSilent:
		ring = c.Bad
	default:
		return c.Muted, c.Card
	}
	return ring, kit.Mix(ring, c.Card, 0.18)
}

func unit2dp(gtx C, px float32) unit.Dp { return unit.Dp(px / gtx.Metric.PxPerDp) }
func unit2sp(gtx C, px float32) unit.Sp { return unit.Sp(px / gtx.Metric.PxPerSp) }

// topoCircle strokes a circle.
func topoCircle(gtx C, o f32.Point, r, width float32, col color.NRGBA) {
	strokeLoop(gtx, shapeLine(shapeDisc, o, r), width, col, 0, 0)
}

// topoRing is a device's circle, in the colours of its state and as much there
// as there says: dashed when it was only heard of.
func topoRing(gtx C, o f32.Point, r, width float32, state mapState, c kit.Colours, dash, gap float32, there float64) {
	if state != mapHeard {
		dash = 0
	}
	col, inside := ringColours(state, c)
	topoShape(gtx, o, shapeDisc, r, width, dash, gap, faded(col, there), faded(inside, there))
}

// topoShape is a device's shape with its ring, dashed when dash is not zero.
func topoShape(gtx C, o f32.Point, shape deviceShape, r, width, dash, gap float32, col, inside color.NRGBA) {
	line := shapeLine(shape, o, r)
	var area clip.Path
	area.Begin(gtx.Ops)
	for i, q := range line {
		if i == 0 {
			area.MoveTo(q)
		} else {
			area.LineTo(q)
		}
	}
	area.Close()
	paint.FillShape(gtx.Ops, inside, clip.Outline{Path: area.End()}.Op())
	if dash <= 0 {
		strokeLoop(gtx, line, width, col, 0, 0)
		return
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	for _, one := range dashesOf(line, dash, gap) {
		path.MoveTo(one[0])
		for _, q := range one[1:] {
			path.LineTo(q)
		}
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: width}.Op())
}

// deviceDetails is the device chosen: what it is, what is wrong with it, the
// networks it is on, and its links.
func (u *ui) deviceDetails(n *topology.Node) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	{
		state := p.stateOf(n)
		name, own := p.nameOf(n, &u.anon), u.anon.shownHost(n.Name)
		rows := []layout.Widget{func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					s := gtx.Dp(30)
					kit.Outline(gtx, c.Border, image.Rectangle{Max: image.Pt(s, s)}, s/2, gtx.Dp(1))
					off := op.Offset(image.Pt((s-gtx.Dp(16))/2, (s-gtx.Dp(16))/2)).Push(gtx.Ops)
					icon.Layout(gtx, topoKindIcon(n.Kind), 16, c.Text)
					off.Pop()
					return D{Size: image.Pt(s, s)}
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(th.Label(14, c.Text, name).Bold().Wrapped(2).Layout),
						layout.Rigid(th.Label(12, c.Muted, tr.T(topoKindKey(n.Kind))).Layout),
					)
				}),
			)
		}}
		add := func(space unit.Dp, w layout.Widget) {
			rows = append(rows, layout.Spacer{Height: space}.Layout, w)
		}
		rule := func() {
			add(10, func(gtx C) D { return th.Rule(gtx) })
			rows = append(rows, layout.Spacer{Height: 4}.Layout)
		}
		if farEnd(n.Kind) {
			if n.Address != "" && name != n.Address {
				add(6, th.Code(12, c.Text, u.anon.shownAddr(n.Address)).Layout)
			}
			if n.Address != "" && n.Kind != topology.KindSelf && !slices.Contains(p.known, n.Address) {
				add(8, th.Button(&p.addTarget, kit.Tertiary, tr.T("discovery.addToTargets")).Smaller().Layout)
			}
			rows = append(rows, layout.Spacer{Height: 8}.Layout)
			return append(rows, u.farDetails(n)...)
		}
		add(8, u.mapStateLine(n, state))
		if state >= mapAlerted {
			list := u.mapProblems()
			add(8, u.problemSteps(list, p.problemNow(list)))
		}
		if w := u.foldedIn(n.ID); w != nil {
			add(8, w)
		}
		if w := u.startRow(n.ID); w != nil {
			add(8, w)
		}
		if own != name && n.Name != n.Address {
			add(6, th.Label(12, c.Text, own).Layout)
		}
		if n.Address != "" {
			add(6, th.Code(12, c.Text, u.anon.shownAddr(n.Address)).Layout)
		}
		if n.Vendor != "" {
			add(6, th.Label(12, c.Text, u.anon.shownVendor(n.Vendor)).Bold().Layout)
		}
		if n.Descr != "" {
			add(6, th.Label(12, c.Muted, u.anon.shownDescr(n.Descr)).Wrapped(4).Layout)
		}
		if n.Location != "" {
			add(6, th.Label(12, c.Muted, tr.T("native.map.saysAt", "place", u.anon.shownDescr(n.Location))).Wrapped(3).Layout)
		}
		if n.Address != "" {
			known := n.Managed || slices.Contains(p.known, n.Address)
			add(10, func(gtx C) D {
				parts := []func(C) D{th.Button(&p.sheet, kit.Tertiary, tr.T("native.sheet.open")).WithIcon(sheetIcon).Smaller().Layout}
				if !known {
					parts = append(parts, th.Button(&p.addTarget, kit.Tertiary, tr.T("discovery.addToTargets")).Smaller().Layout)
				}
				if len(p.asked[n.ID]) > 0 {
					parts = append(parts, th.Button(&p.trace.fromHere, kit.Tertiary, tr.T("native.map.pathFromHere")).WithIcon("route").Smaller().Layout)
				}
				if p.addressOf(n).IsValid() {
					parts = append(parts, th.Button(&p.trace.toHere, kit.Tertiary, tr.T("native.map.pathToHere")).WithIcon("route").Smaller().Layout)
				}
				return kit.Flow(gtx, 8, parts...)
			})
		}
		if a := p.alerts[n.ID]; a.Total > 0 && n.Managed {
			rule()
			add(4, th.Label(13, c.Text, tr.T("native.map.alerts", "count", a.Total)).Bold().Layout)
			const listed = 5
			for _, alert := range a.Newest[:min(len(a.Newest), listed)] {
				add(6, u.mapAlertLine(alert))
			}
			if more := a.Total - listed; more > 0 {
				add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
			}
			add(10, func(gtx C) D {
				return kit.Flow(gtx, 8,
					th.Button(&p.ack, kit.Secondary, tr.T("events.ackAll")).WithIcon("check").Smaller().Layout,
					th.Button(&p.toEvents, kit.Tertiary, tr.T("native.map.events")).Smaller().Layout)
			})
		}
		rows = append(rows, u.placeRows(n)...)
		if on := p.onNets[n.ID]; len(on) > 0 {
			rule()
			add(2, th.Label(12, c.Muted, tr.T("native.map.networks")).Layout)
			for _, prefix := range on {
				add(2, u.mapGroupRow(prefix))
			}
		}
		rows = append(rows, u.vlansOfDevice(n.ID)...)
		rows = append(rows, u.treeOfDevice(n.ID)...)
		rows = append(rows, u.routingOfDevice(n.ID)...)
		rows = append(rows, u.servicesOfDevice(n)...)
		rows = append(rows, u.machinesOfDevice(n)...)
		links := topoLinksOf(p.all, n.ID)
		if quiet := p.saysNoNeighbour(n); quiet {
			rule()
			add(4, th.Label(12, c.Muted, tr.T("native.map.noNeighbours")).Wrapped(4).Layout)
		}
		if len(links) > 0 {
			rule()
		}
		for _, l := range links {
			rows = append(rows, func(gtx C) D {
				return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							if e := l.link.Session; e != nil {
								_, state := u.sessionState(e)
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D { return th.Mark(gtx, c.Kind(state), 7) }),
									layout.Rigid(layout.Spacer{Width: 6}.Layout),
									layout.Rigid(th.Label(12, protocolColour(e.Protocol, c), strings.ToUpper(e.Protocol)).Bold().Layout))
							}
							if t := l.link.Tunnel; t != nil {
								_, state := u.vpnState(t.Health)
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D { return th.Mark(gtx, c.Kind(state), 7) }),
									layout.Rigid(layout.Spacer{Width: 6}.Layout),
									layout.Rigid(th.Label(12, vpnColour(c), "VPN").Bold().Layout))
							}
							return th.Code(12, c.Text, cmpOr(l.port, "?")).Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "chevron-right", 12, c.Muted) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(th.Label(12, c.Text, p.label(l.other, &u.anon)).Layout),
								layout.Rigid(layout.Spacer{Width: 6}.Layout),
								layout.Rigid(th.Code(12, c.Muted, l.remotePort).Layout),
								layout.Rigid(func(gtx C) D {
									b := l.link.Cable
									if b == nil || b.Mbps == 0 {
										return D{}
									}
									col := c.TextLight
									if b.Faults.Bad() {
										col = c.Warn
									}
									return layout.Inset{Left: 8}.Layout(gtx, th.Label(12, col, speedShort(b.Mbps)).Bold().Layout)
								}),
							)
						}),
					)
				})
			})
			if r, ok := p.rateOf(l.link); ok {
				rows = append(rows, u.rateLine(r, l.link.A != n.ID))
			}
			if l.link.Supposed {
				rows = append(rows, th.Label(12, c.Muted, u.supposedWord(l.link)).Wrapped(4).Layout)
			}
		}
		return rows
	}
}

// supposedWord is why a link nobody named is drawn, and how sure it is.
func (u *ui) supposedWord(l topology.Link) string {
	tr := u.tr
	switch {
	case l.APort == "":
		return tr.T("native.map.supposedBeyond")
	case l.Others == 0:
		return tr.T("native.map.supposedAlone")
	}
	return tr.T("native.map.supposedAmong", "count", l.Others)
}

// topoDetails is .details, what is chosen described over the map.
func (u *ui) topoDetails(gtx C, rows []layout.Widget) D {
	p := &u.network.topo
	c := u.th.C
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 12, Bottom: 12, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
		// A switch has more links than the window has room.
		p.details.Axis = layout.Vertical
		return p.details.Layout(gtx, len(rows), func(gtx C, i int) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return rows[i](gtx)
		})
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	defer clip.UniformRRect(r, gtx.Dp(6)).Push(gtx.Ops).Pop()
	// Its own handler, so that a press on it is not one on the map beneath.
	event.Op(gtx.Ops, &p.aside)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &p.aside, Kinds: pointer.Press | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}); !ok {
			break
		}
	}
	paint.Fill(gtx.Ops, c.Card)
	call.Add(gtx.Ops)
	kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	return dims
}

// saysNoNeighbour is a device that was walked and names nobody: LLDP and CDP
// are off on it, or it has neither.
func (p *topoPage) saysNoNeighbour(n *topology.Node) bool {
	if !n.Managed {
		return false
	}
	walked := false
	for _, address := range p.asked[n.ID] {
		if k := p.seen[address]; k != nil {
			if walked = true; len(k.Neighbours) > 0 {
				return false
			}
		}
	}
	return walked
}

// mapStateLine says whether a device answers, and why not or since when.
func (u *ui) mapStateLine(n *topology.Node, state mapState) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	word, colour := tr.T("topology.heard"), kit.StateUnknown
	switch state {
	case mapAnswers, mapAlerted:
		word, colour = tr.T("native.map.answersNow"), kit.StateGood
	case mapUnasked:
		word = tr.T("native.map.unaskedNow")
	case mapSilent:
		word, colour = tr.T("native.map.silentNow"), kit.StateBad
	}
	return func(gtx C) D {
		lines := []layout.FlexChild{layout.Rigid(func(gtx C) D { return th.Stated(gtx, colour, word, 13) })}
		if why := p.unanswered[p.shown().ID][n.Address]; state == mapHeard && why != "" {
			lines = append(lines, layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.map.mutedNow", "why", u.anon.shownText(why))).Wrapped(4).Layout))
		}
		if state == mapSilent || state == mapUnasked {
			for _, address := range p.asked[n.ID] {
				if why := p.answers[address]; why != "" {
					lines = append(lines, layout.Rigid(th.Label(12, th.C.Muted, u.anon.shownText(why)).Wrapped(3).Layout))
				}
				if k := p.seen[address]; k != nil && !k.At.IsZero() {
					when := localDate(tr.Locale(), k.At.Local()) + " " + k.At.Local().Format("15:04")
					lines = append(lines, layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.map.lastAnswer", "time", when)).Layout))
				}
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
	}
}

// mapAlertLine is one alert: its severity, when it last came, and how often.
func (u *ui) mapAlertLine(a storage.Alert) layout.Widget {
	th := u.th
	c := th.C
	return func(gtx C) D {
		col, ok := severityColour(c, a.Event.Severity)
		if !ok {
			col = c.Muted
		}
		title := u.alertTitle(a.Event)
		if a.Count > 1 {
			title += " ×" + strconv.Itoa(a.Count)
		}
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 4, Right: 7}.Layout(gtx, func(gtx C) D { return th.Mark(gtx, col, 7) })
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(12, c.Text, title).Wrapped(2).Layout),
					layout.Rigid(th.Label(11, c.Muted, whenShort(a.Event.Ts, gtx.Now)).Layout))
			}))
	}
}

// alertTitle is what an alert is about. The device is the one it is read under,
// so a trap is its own name, and the port when it names one, rather than
// "trap from" and an address.
func (u *ui) alertTitle(e events.Event) string {
	if e.Category != events.CategoryTrap || e.OID == "" {
		return u.eventTitle(e)
	}
	title := u.oidShownFor(e.OID).name
	if port := fmt.Sprint(e.Params["ifIndex"]); e.Params["ifIndex"] != nil && port != "" {
		title += " (ifIndex " + port + ")"
	}
	return title
}

// label is a device's name as drawn, by its ID.
func (p *topoPage) label(id string, a *anonymizer) string {
	if n := p.byID[id]; n != nil {
		return p.nameOf(n, a)
	}
	return ""
}

// svgShape is a device's shape as an element of an SVG file, around its origin.
func svgShape(s deviceShape, r float64) string {
	side, corner, turn := squareSide*r, squareCorner*r, ""
	switch s {
	case shapeDisc:
		return fmt.Sprintf(`circle r="%.2f"`, r)
	case shapeDiamond:
		side, corner, turn = diamondSide*r, diamondCorner*r, ` transform="rotate(45)"`
	}
	return fmt.Sprintf(`rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="%.2f"%s`, -side, -side, 2*side, 2*side, corner, turn)
}

// svgFilter is the dialog's filter for the map.
var svgFilter = app.FileFilter{DisplayName: "SVG", Pattern: "*.svg"}

// svgOf is the map as an SVG file: what the canvas shows, panned and zoomed
// as it is.
func (u *ui) svgOf(c kit.Colours, picture string) string {
	p := &u.network.topo
	return u.svgPaged(c, svgPage{w: p.w, h: p.h, view: p.view, picture: picture})
}

// svgPage is what of the map is on an SVG file, and with what around it.
type svgPage struct {
	w, h float64
	view topoView
	// picture is the map's background, as a data URI, and clear leaves the page
	// itself without one.
	picture string
	clear   bool
	// title is written over the map, with about under it.
	title, about string
}

// svgPaged writes it in the colours given, written out rather than left to a
// stylesheet the file does not carry. In Anonymous Mode the names are masked, as
// the webview's export is the drawing it shows.
func (u *ui) svgPaged(c kit.Colours, page svgPage) string {
	p, anon := &u.network.topo, &u.anon
	hex := func(col color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B) }
	num := func(f float64) string { return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64) }
	esc := html.EscapeString
	var b strings.Builder
	band := 0.0
	if page.title != "" {
		band = 52
	}
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %s %s" width="%s" height="%s" font-family="sans-serif">`+"\n",
		num(page.w), num(page.h+band), num(page.w), num(page.h+band))
	if !page.clear {
		fmt.Fprintf(&b, `<rect width="100%%" height="100%%" fill="%s"/>`+"\n", hex(c.Bg))
	}
	if page.title != "" {
		fmt.Fprintf(&b, `<text x="16" y="24" font-size="16" font-weight="bold" fill="%s">%s</text><text x="16" y="42" font-size="12" fill="%s">%s</text>`+"\n",
			hex(c.Text), esc(page.title), hex(c.Muted), esc(page.about))
	}
	fmt.Fprintf(&b, `<g transform="translate(%s %s) scale(%s)">`+"\n", num(page.view.x), num(page.view.y+band), num(page.view.scale))
	if page.picture != "" {
		fmt.Fprintf(&b, `<image href="%s" width="%s" height="%s"/>`+"\n", page.picture, num(p.w), num(p.h))
	}
	still := *p
	still.motion, still.dp = mapMotion{pos: p.pos}, 0
	areas := still.areas(time.Time{})
	for _, area := range areas {
		if area.fold != nil {
			continue
		}
		hue, dash := p.hueOf(area.group.key, c), ""
		if area.group.guessed {
			dash = ` stroke-dasharray="7 5"`
		}
		var points strings.Builder
		for _, q := range rounded(area.corners, area.pad) {
			fmt.Fprintf(&points, "%s,%s ", num(q.X), num(q.Y))
		}
		fmt.Fprintf(&b, `<polygon points="%s" fill="%s" fill-opacity="0.1" stroke="%s" stroke-width="1.2"%s/>`+"\n",
			strings.TrimSpace(points.String()), hex(hue), hex(kit.Mix(hue, c.Bg, 0.7)), dash)
	}
	byNet := map[string]mapArea{}
	for _, area := range areas {
		byNet[area.group.key] = area
	}
	still.joinLinks()
	ending := func(e threadEnd) string {
		if e.net != "" {
			return u.groupTitle(e.net)
		}
		return p.label(e.node, anon)
	}
	// What stays when a device stops stands back, as on the canvas.
	faintly := func(ids ...string) string {
		if p.falls == "" || slices.ContainsFunc(ids, func(id string) bool { return id == p.falls || p.cut[id] }) {
			return ""
		}
		return ` opacity="0.3"`
	}
	for i := range still.threads {
		t := &still.threads[i]
		a, z, ok := still.threadEnds(t, byNet, time.Time{})
		if !ok {
			continue
		}
		line := threadLine(t, byNet, a, z, bendOf(t, byNet, a, z, topoPoint{p.w, p.h}, sideOf(i)))
		var points strings.Builder
		for _, q := range line {
			fmt.Fprintf(&points, "%s,%s ", num(q.X), num(q.Y))
		}
		mid := line[len(line)/2]
		if len(line) == 2 {
			mid = topoPoint{(line[0].X + line[1].X) / 2, (line[0].Y + line[1].Y) / 2}
		}
		col, on, off := threadStyle(t, c)
		col = p.tinted(col, t.far(), c)
		first, last := t.ends()
		width, dash := (first+last)/2, ""
		if on > 0 {
			dash = fmt.Sprintf(` stroke-dasharray="%s %s"`, num(float64(on)*width/2), num(float64(off)*width/2))
		}
		count := strconv.Itoa(len(t.links))
		if t.lost > 0 {
			count = strconv.Itoa(len(t.links)-t.lost) + "/" + count
		}
		var ends []string
		for _, i := range t.links {
			ends = append(ends, p.graph.Links[i].A, p.graph.Links[i].B)
		}
		fmt.Fprintf(&b, `<polyline points="%s" fill="none" stroke="%s" stroke-width="%s"%s%s><title>%s</title></polyline>`+"\n",
			strings.TrimSpace(points.String()), hex(col), num(width), dash, faintly(ends...), esc(ending(t.a)+" — "+ending(t.b)))
		if len(t.links) < 2 {
			continue
		}
		fmt.Fprintf(&b, `<text x="%s" y="%s" font-size="11" font-weight="bold" text-anchor="middle" fill="%s" stroke="%s" stroke-width="4" paint-order="stroke">%s</text>`+"\n",
			num(mid.X), num(mid.Y+4), hex(c.Text), hex(c.Bg), count)
	}
	rates := p.ratesNow()
	for i, l := range p.graph.Links {
		from, to, ok := still.ends(&l, time.Time{})
		if !ok || still.threaded[i] {
			continue
		}
		a, z := beside(from, to, p.lanes[i])
		if l.Tunnel != nil {
			title := p.label(l.A, anon) + " — " + p.label(l.B, anon) + " (VPN)"
			if name := tunnelName(l.Tunnel); name != "" {
				title += " · " + anon.shownHost(name)
			}
			svgTube(&b, &p.graph.Links[i], a, z, c, faintly(l.A, l.B), title)
			continue
		}
		if e := l.Session; e != nil {
			word, _ := u.sessionState(e)
			svgArc(&b, &p.graph.Links[i], p.lineOf(i, from, to), c, faintly(l.A, l.B),
				p.label(l.A, anon)+" — "+p.label(l.B, anon)+" ("+strings.ToUpper(e.Protocol)+") · "+word)
			continue
		}
		look := p.lookOf(i, c)
		first, last := look.first, look.last
		title := strings.TrimSpace(p.label(l.A, anon)+" "+l.APort) + " — " + strings.TrimSpace(p.label(l.B, anon)+" "+l.BPort) +
			" (" + cmpOr(strings.ToUpper(l.Protocol), "MAC") + ")"
		if b := l.Cable; b != nil && b.Mbps > 0 {
			title += " · " + speedText(b.Mbps)
		}
		faint := faintly(l.A, l.B)
		if rates != nil && rates[i].known {
			// Each way on its own side, as on the canvas.
			for _, way := range []struct {
				f    traffic.Flow
				a, b topoPoint
			}{{rates[i].there, a, z}, {rates[i].back, z, a}} {
				width := max((first+last)/2*0.62, 1.2)
				line := aside([]f32.Point{f32.Pt(float32(way.a.X), float32(way.a.Y)), f32.Pt(float32(way.b.X), float32(way.b.Y))}, float32(width/2+0.4))
				said := title
				if way.f.Use != nil {
					said += " · " + strconv.FormatFloat(*way.f.Use, 'f', 1, 64) + " %"
				}
				fmt.Fprintf(&b, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="%s"%s><title>%s</title></line>`+"\n",
					num(float64(line[0].X)), num(float64(line[0].Y)), num(float64(line[1].X)), num(float64(line[1].Y)),
					hex(loadColour(useOf(way.f), dropsOf(way.f), c)), num(width), faint, esc(said))
			}
			continue
		}
		if l.Branch.Closed() {
			title += " · " + u.closedWords(&p.graph.Links[i])
		}
		svgCable(&b, look, a, z, faint, esc(title))
	}
	u.svgAsked(&b)
	u.svgPlugged(&b)
	for _, area := range areas {
		x, y := area.top()
		if area.fold != nil {
			if x, y = area.bottom(); true {
				y += 14
			}
		}
		name, own := u.groupWords(area.group.key)
		if name = esc(name); own != "" {
			name = `<tspan font-weight="bold">` + name + "</tspan> " + esc(own)
		}
		fmt.Fprintf(&b, `<text x="%s" y="%s" font-size="12" text-anchor="middle" fill="%s" stroke="%s" stroke-width="4" paint-order="stroke">%s</text>`+"\n",
			num(x), num(y+4), hex(c.Text), hex(c.Bg), name)
	}
	for i := range p.graph.Nodes {
		n := &p.graph.Nodes[i]
		q := p.pos[n.ID]
		if q == nil {
			continue
		}
		if f := p.folds[n.ID]; f != nil {
			u.svgFold(&b, f, *q, faintly(f.ids...))
			continue
		}
		state := p.stateOf(n)
		if p.falls == n.ID || p.cut[n.ID] {
			state = mapSilent
		}
		ring, inside := ringColours(state, c)
		dash, width, r := "", "2", p.radiusOf(n.ID)
		if state == mapHeard {
			dash = ` stroke-dasharray="3 3"`
		}
		glyph, _ := icon.SVG(topoKindIcon(n.Kind))
		fmt.Fprintf(&b, `<g transform="translate(%s %s)"%s>`, num(q.X), num(q.Y), faintly(n.ID))
		if col, ok := p.haloOf(n.ID, c); ok {
			fmt.Fprintf(&b, `<circle r="%.2f" fill="%s"><title>%s</title></circle>`, r+haloWide, hex(kit.Mix(col, c.Bg, 0.45)), esc(u.groupTitle(p.netOf[n.ID])))
		}
		fmt.Fprintf(&b, `<%s fill="%s" stroke="%s" stroke-width="%s"%s/>`, svgShape(shapeOf(n.Kind), r), hex(inside), hex(ring), width, dash)
		if p.drawnAs(p.selected) == n.ID {
			fmt.Fprintf(&b, `<%s fill="none" stroke="%s" stroke-width="2.6"/>`, svgShape(shapeOf(n.Kind), r+4.5), hex(c.Accent))
		}
		side := r * iconPart
		fmt.Fprintf(&b, `<svg x="%s" y="%s" width="%s" height="%s" viewBox="0 0 24 24" fill="none" stroke="%s" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">%s</svg>`,
			num(-side/2), num(-side/2), num(side), num(side), hex(c.Text), glyph)
		fmt.Fprintf(&b, `<text y="%s" font-size="12" text-anchor="middle" fill="%s" stroke="%s" stroke-width="3" paint-order="stroke">%s</text>`,
			num(r+nameUnder), hex(c.Text), hex(c.Bg), esc(p.nameOf(n, anon)))
		u.svgBadges(&b, n, r)
		if mark := p.markOf(n, state); mark != "" {
			w := 8 + 7*len(mark)
			fmt.Fprintf(&b, `<rect x="%s" y="%s" width="%d" height="15" rx="7.5" fill="%s"/><text x="%s" y="%s" font-size="10" font-weight="bold" text-anchor="middle" fill="%s">%s</text>`,
				num(r/3), num(-r-2), w, hex(ring), num(r/3+float64(w)/2), num(9-r), hex(c.OnStatus), mark)
		}
		if held := p.holds[n.ID]; len(held) > 0 {
			many := "+" + strconv.Itoa(len(held))
			w := 8 + 7*len(many)
			fmt.Fprintf(&b, `<rect x="%s" y="%s" width="%d" height="14" rx="7" fill="%s" stroke="%s"/><text x="%s" y="%s" font-size="10" font-weight="bold" text-anchor="middle" fill="%s">%s</text>`,
				num(r*0.75), num(r*0.8-7), w, hex(c.Card), hex(c.Kind(p.heldColour(held, c))), num(r*0.75+float64(w)/2), num(r*0.8+3.5), hex(c.Text), many)
		}
		b.WriteString("</g>\n")
	}
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}
