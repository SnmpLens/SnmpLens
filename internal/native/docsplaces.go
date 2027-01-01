package native

import (
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/guide"
	"SnmpLens/pkg/mib"
)

// The places of SnmpLens, as the documentation names them: what its data-for and data-go
// say (pkg/guide), what the search offers to go to, and where F1 is pressed. A test holds
// the pages to this list, and asks a section of them for each place.

// docPlace is somewhere a link of the documentation leads.
type docPlace struct {
	id   string
	icon string
	// path is where it is, from the tab or the dialog down to it.
	path []message
	// words are what it has, by the keys of its labels: a setting is looked for by its
	// name.
	words []string
	// in is the place whose section explains this one too, "" when it has its own.
	in string
	// open goes there, with what it is to be filled in with. It starts nothing.
	open func(u *ui, with string)
}

func tabPlace(id, icon, key string, t tabID, words ...string) docPlace {
	return docPlace{id: id, icon: icon, path: []message{{key: key}}, words: words, open: func(u *ui, _ string) { u.tab.Selected = indexOf(t) }}
}

func opPlace(id, key string, k int, words ...string) docPlace {
	return docPlace{id: id, icon: "download", path: []message{{key: "app.tabs.operations"}, {key: key}}, words: words, in: "operations",
		open: func(u *ui, with string) {
			if n := u.mib.named(with); n != nil {
				u.operate(n, k)
				return
			}
			u.tab.Selected, u.ops.tab.Selected = indexOf(tabOperations), k
			if with != "" {
				u.ops.fill(k, with)
			}
		}}
}

func settingPlace(id, icon, key string, words ...string) docPlace {
	return docPlace{id: "settings/" + id, icon: icon, path: []message{{key: "settings.title"}, {key: key}}, words: words,
		open: func(u *ui, _ string) {
			if !u.settings.open {
				u.openSettings()
			}
			u.settings.choose(id)
		}}
}

// netPlace is the place of a tool of the Network tab.
func netPlace(view int) string { return "network/" + toolOf(view).id }

// docPlaces are all of them, the most general first.
var docPlaces = slices.Concat([]docPlace{
	tabPlace("operations", "download", "app.tabs.operations", tabOperations),
	opPlace("get", "operations.get", opGet),
	opPlace("set", "operations.set", opSet),
	opPlace("getnext", "operations.getNext", opGetNext),
	opPlace("getbulk", "operations.getBulk", opGetBulk),
	opPlace("walk", "operations.walk", opWalk),
	tabPlace("traps", "bell", "app.tabs.traps", tabTraps),
	{id: "traps/send", icon: "upload", path: []message{{key: "app.tabs.traps"}, {key: "traps.sendTrap"}}, in: "traps",
		open: func(u *ui, _ string) {
			u.tab.Selected = indexOf(tabTraps)
			if p := &u.traps; !p.sendOpen {
				p.sendOpen = true
				p.send.prepare()
			}
		}},
	tabPlace("history", "history", "app.tabs.history", tabHistory),
	{id: "monitor", icon: "activity", path: []message{{key: "app.tabs.monitor"}}, open: func(u *ui, with string) {
		u.tab.Selected = indexOf(tabMonitor)
		if with == "" {
			u.watching.library = nil
			return
		}
		if n := u.mib.named(with); n != nil {
			with = n.Oid
		}
		u.watchObjectOf(with)
	}},
	{id: "monitor/availability", icon: "target", path: []message{{key: "app.tabs.monitor"}, {key: "native.avail.title"}},
		words: []string{"native.avail.below", "native.avail.withCut", "native.avail.atLeast", "native.avail.measuredAtLeast"},
		open: func(u *ui, _ string) {
			u.tab.Selected = indexOf(tabMonitor)
			u.watching.library = nil
			if !u.watching.overPeriod() {
				u.showPeriod(slices.Index(availSpans, 30*24*time.Hour))
			}
		}},
	{id: "monitor/watch", icon: "plus", path: []message{{key: "app.tabs.monitor"}, {key: "native.watch.start"}},
		words: []string{"native.watch.new.model", "native.watch.new.object", "native.watch.new.next"},
		open: func(u *ui, _ string) {
			u.tab.Selected = indexOf(tabMonitor)
			u.openWatch()
		}},
	{id: "monitor/models", icon: "layers", path: []message{{key: "app.tabs.monitor"}, {key: "native.models.title"}},
		words: []string{"native.models.import", "native.models.new", "native.models.nextTitle"},
		open: func(u *ui, _ string) {
			u.tab.Selected = indexOf(tabMonitor)
			u.openModels("")
		}},
	tabPlace("dashboard", "layers", "app.tabs.dashboard", tabDashboard),
	{id: "dashboard/new", icon: "file-plus", path: []message{{key: "app.tabs.dashboard"}, {key: "native.dash.newBoard"}}, in: "dashboard",
		open: func(u *ui, _ string) {
			u.tab.Selected = indexOf(tabDashboard)
			u.openNewBoard(nil)
		}},
	tabPlace("events", "scroll-text", "app.tabs.events", tabEvents),
	{id: "events/incidents", icon: incidentIcon, path: []message{{key: "app.tabs.events"}, {key: "native.incidents.title"}}, in: "events",
		open: func(u *ui, _ string) {
			u.tab.Selected = indexOf(tabEvents)
			if u.incidents.all == nil {
				u.allIncidents()
			}
		}},
	{id: "events/maintenances", icon: maintenanceIcon, path: []message{{key: "app.tabs.events"}, {key: "native.maint.title"}}, in: "events",
		open: func(u *ui, _ string) {
			u.tab.Selected = indexOf(tabEvents)
			if u.maint.all == nil {
				u.allMaintenances()
			}
		}},
	{id: "mib/library", icon: "book-marked", path: []message{{key: "app.tabs.mib"}, {key: "mibLibrary.viewLibrary"}}, open: func(u *ui, with string) {
		if with != "" {
			u.openInLibrary("", with, "", nil)
			return
		}
		u.showMibView(false)
	}},
	{id: "mib/editor", icon: "pencil", path: []message{{key: "app.tabs.mib"}, {key: "mibLibrary.viewEditor"}}, open: func(u *ui, _ string) { u.showMibView(true) }},
	{id: "mib/finder", icon: "search", path: []message{{key: "app.tabs.mib"}, {key: "mibFinder.title"}}, open: func(u *ui, with string) { u.openFinder(with) }},
	{id: "network", icon: "network", path: []message{{key: "app.tabs.network"}}, open: func(u *ui, _ string) {
		u.tab.Selected = indexOf(tabNetwork)
		u.openNetList()
	}},
	{id: "network/plan", icon: "pencil", path: []message{{key: "app.tabs.network"}, {key: "network.topology"}, {key: "native.plan.word"}}, in: "network/topology",
		words: []string{"native.plan.new.title", "native.plan.create.title"},
		open: func(u *ui, _ string) {
			u.tab.Selected = indexOf(tabNetwork)
			u.network.view, u.network.list.open, u.network.list.known = netTopology, false, true
			u.network.topo.plan.wanted = true
		}},
	{id: "targets", icon: "target", path: []message{{key: "native.targets.title"}}, open: func(u *ui, _ string) { u.openTargets(u.snapshotStarted()) }},
	{id: "sheet", icon: "server", path: []message{{key: "native.targets.title"}, {key: "native.sheet.open"}}, in: "targets", open: func(u *ui, with string) {
		if with == "" {
			u.openTargets(u.snapshotStarted())
			return
		}
		u.openSheet(with, "")
	}},
	{id: "simulator", icon: "server-cog", path: []message{{key: "simulator.title"}}, open: func(u *ui, _ string) { u.openSimulator() }},
	{id: "simulator/network", icon: "network", path: []message{{key: "simulator.title"}, {key: "native.simnet.generate"}}, in: "simulator", open: func(u *ui, _ string) {
		u.openSimulator()
		u.newNetwork()
	}},
	{id: "simulator/device", icon: "sliders-horizontal", path: []message{{key: "simulator.title"}, {key: "native.simpage.title"}}, in: "simulator", open: func(u *ui, with string) { u.openSimulatedNamed(with) }},
	{id: "rules/try", icon: "stethoscope", path: []message{{key: "settings.title"}, {key: "settings.tabs.notify"}, {key: "native.trial.title"}}, open: func(u *ui, _ string) {
		if !u.settings.open {
			u.openSection("notify")
		}
		u.openRuleTester(nil, nil)
	}},
	{id: "assistant", icon: "message-square", path: []message{{key: "native.assistant.title"}}, open: func(u *ui, _ string) {
		if !u.m.assist.open {
			u.toggleAssistant()
		}
	}},
	settingPlace("general", "sliders-horizontal", "settings.tabs.general",
		"settings.general.language", "settings.general.theme", "settings.general.anonymousMode", "settings.general.timeout", "settings.general.retries",
		"settings.general.pollingPort", "settings.general.trapPort", "native.settings.references", "settings.general.autoCheck"),
	settingPlace("mibs", "book-marked", "settings.tabs.mibs", "settings.mibs.sources.title"),
	settingPlace("presets", "layers", "native.models.settings"),
	settingPlace("snmp", "globe", "settings.tabs.snmp", "settings.snmp.community", "profiles.title"),
	settingPlace("notify", "bell", "settings.tabs.notify"),
	settingPlace("server", "server", "native.server.tab"),
	settingPlace("service", "server-cog", "settings.tabs.service"),
	settingPlace("agent", "plug", "settings.tabs.agent"),
	settingPlace("backup", "archive", "settings.tabs.backup"),
	settingPlace("diagnostic", "stethoscope", "settings.tabs.diagnostic", "native.diag.cpu", "native.diag.memory", "native.diag.keeps", "native.diag.copy", "native.diag.exchanges"),
}, netPlaces())

func netPlaces() []docPlace {
	var out []docPlace
	for _, k := range netKinds {
		for _, t := range k.tools {
			out = append(out, docPlace{id: netPlace(t.view), icon: t.icon, path: []message{{key: "app.tabs.network"}, t.name}, words: []string{t.what.key},
				open: func(u *ui, with string) {
					u.tab.Selected = indexOf(tabNetwork)
					u.network.view, u.network.list.open, u.network.list.known = t.view, false, true
					if with != "" {
						u.giveTool(t.view, with)
					}
				}})
		}
	}
	return out
}

// placeNamed is a place by its id.
func placeNamed(id string) *docPlace {
	for i := range docPlaces {
		if docPlaces[i].id == id {
			return &docPlaces[i]
		}
	}
	return nil
}

// explained is the section about a place, or about the one it is in.
func explained(b *guide.Book, id string) *guide.Section {
	for id != "" {
		if s := b.About(id); s != nil {
			return s
		}
		p := placeNamed(id)
		if p == nil {
			return nil
		}
		id = p.in
	}
	return nil
}

func (u *ui) snapshotStarted() bool {
	u.m.mu.Lock()
	defer u.m.mu.Unlock()
	return u.m.started
}

// named is the node of the tree that has a name or an OID, nil for none.
func (t *mibTree) named(text string) *mib.Node {
	text = strings.TrimPrefix(strings.TrimSpace(text), ".")
	if text == "" {
		return nil
	}
	if n := t.byOID[text]; n != nil {
		return n
	}
	var found *mib.Node
	for _, n := range t.byOID {
		if n.Name == text && (found == nil || n.Oid < found.Oid) {
			found = n
		}
	}
	return found
}

// placeNow is where the person is in SnmpLens's own window: what is over everything
// first.
func (u *ui) placeNow() string {
	switch {
	case u.team.covered():
		return "settings/server"
	case u.trial != nil:
		return "rules/try"
	case u.finder.open:
		return "mib/finder"
	case u.sim.open && u.sim.page != nil:
		return "simulator/device"
	case u.sim.open:
		return "simulator"
	case u.watching.adding != nil:
		return "monitor/watch"
	case u.sheet.open:
		return "sheet"
	case u.targets.open:
		return "targets"
	case u.settings.open:
		if s := &u.settings; s.nav.Selected < len(s.offered) {
			return "settings/" + s.offered[s.nav.Selected].id
		}
		return "settings/general"
	}
	switch tabs[u.tab.Selected].id {
	case tabTraps:
		return "traps"
	case tabHistory:
		return "history"
	case tabMonitor:
		if u.watching.library != nil {
			return "monitor/models"
		}
		if u.watching.overPeriod() {
			return "monitor/availability"
		}
		return "monitor"
	case tabDashboard:
		return "dashboard"
	case tabEvents:
		if u.incidents.all != nil || u.incidents.pane != nil {
			return "events/incidents"
		}
		if u.maint.all != nil {
			return "events/maintenances"
		}
		return "events"
	case tabMIB:
		if u.lib.editor {
			return "mib/editor"
		}
		return "mib/library"
	case tabNetwork:
		if u.network.list.open {
			return "network"
		}
		if p := &u.network.topo; u.network.view == netTopology && p.adopted && p.planned() {
			return "network/plan"
		}
		return netPlace(u.network.view)
	}
	return "operations"
}

// clearWay closes what is over the page where a place is, as Escape or its × would, and
// says whether the place can be shown: something being written is never closed for it.
func (u *ui) clearWay(id string) bool {
	in := func(prefix string) bool { return id == prefix || strings.HasPrefix(id, prefix+"/") }
	// Those that ask nothing are closed; any other is a question, or something being
	// written, and so is what these are in the middle of.
	mine := []*kit.Dialog{&u.welcome.dlg, &u.settings.dlg, &u.targets.dlg, &u.sheet.dlg, &u.sim.dlg, &u.finder.dlg, &u.docs.overDlg}
	if u.trial != nil {
		mine = append(mine, &u.trial.dlg)
	}
	empty := u.dash.starting // two lists to choose from, and nothing chosen yet
	if empty != nil && !empty.busy && empty.then == nil {
		mine = append(mine, &empty.dlg)
	} else {
		empty = nil
	}
	untouched := u.watching.adding.empty()
	if untouched {
		mine = append(mine, &u.watching.adding.dlg)
	}
	for _, d := range u.dialogs {
		if !slices.Contains(mine, d) {
			return false
		}
	}
	switch stays := u.settings.open && !in("settings") && id != "rules/try"; {
	case stays && u.unsaved(),
		u.finder.open && u.finder.fetching != "",
		u.sim.open && u.sim.editor != nil && id != "simulator",
		u.sim.open && u.sim.page != nil && (u.sim.page.form != nil || u.sim.page.shaping != nil),
		u.targets.open && u.targets.adding && u.targets.add.text.Len() > 0:
		return false
	case stays:
		u.settings.open = false
	}
	if u.welcome.open {
		u.escapeWelcome()
	}
	if empty != nil {
		u.dash.starting = nil
	}
	if untouched {
		u.closeWatch()
	}
	u.trial = nil
	if u.finder.open {
		u.closeFinder()
	}
	if u.sheet.open {
		u.sheet.close()
	}
	if !in("sheet") {
		u.closeTargets()
	}
	if u.sim.open {
		u.sim.open = false
	}
	u.network.topo.menu.Close()
	return true
}

// goPlace goes where a link of the documentation leads.
func (u *ui) goPlace(gtx C, id, with string) {
	p := placeNamed(id)
	if p == nil {
		return
	}
	d := &u.docs
	switch {
	case u.closed():
		u.docsSay(gtx, "native.docs.go.locked", kit.StateWarn)
		return
	case !u.clearWay(id):
		u.docsSay(gtx, "native.docs.go.busy", kit.StateWarn)
	default:
		p.open(u, with)
		d.followed = u.placeNow()
		if with != "" {
			u.docsSay(gtx, "native.docs.go.filled", kit.StateGood)
		} else {
			u.docsSay(gtx, "native.docs.go.there", kit.StateGood)
		}
		if d.over {
			d.open, d.over = false, false // it covers what was opened
		}
	}
	if d.raise != nil {
		d.raise()
	}
	if d.wake != nil {
		d.wake()
	}
}

// placePath is where a place is, in the window's words.
func (u *ui) placePath(p *docPlace) string {
	parts := make([]string, len(p.path))
	for i, m := range p.path {
		parts[i] = u.say(m)
	}
	return strings.Join(parts, " › ")
}

// placeIndex is what the places are found by: their names here, and in English, which is
// what the pages and other people call them.
func (u *ui) placeIndex() *guide.Index {
	x := guide.NewIndex()
	for i := range docPlaces {
		p := &docPlaces[i]
		var fields []guide.Field
		for _, t := range u.docs.tongues(u.tr) {
			for j, m := range p.path {
				w := 2.0
				if j == len(p.path)-1 {
					w = 6
				}
				fields = append(fields, guide.Field{Text: t.T(m.key), Weight: w, Name: j == len(p.path)-1})
			}
			for _, k := range p.words {
				fields = append(fields, guide.Field{Text: t.T(k), Weight: 2})
			}
		}
		fields = append(fields, guide.Field{Text: strings.ReplaceAll(p.id, "/", " "), Weight: 1})
		x.Add(fields...)
	}
	return x
}
