package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// as puts the window on a server, as somebody of this role, over what it shows already.
func (s *shell) as(role accounts.Role) {
	s.app.isAt(atServer(role, nil))
	s.u.team.begun = true
	s.frame()
	s.frame()
}

// begins has the application started, as the first thing a window waits for.
func (s *shell) begins() {
	s.u.m.mu.Lock()
	s.u.m.started = true
	s.u.m.mu.Unlock()
}

// offer is a button and the role it takes.
type offer struct {
	name  string
	click *widget.Clickable
	least accounts.Role
}

// offers holds a page to them, for each role and for a window of its own, where
// everything is offered.
func (s *shell) offers(list ...offer) {
	s.t.Helper()
	for _, o := range list {
		if !s.shows(o.click) {
			s.t.Errorf("a window of its own: %s is not offered", o.name)
		}
	}
	for _, role := range []accounts.Role{accounts.Reader, accounts.Operator, accounts.Admin} {
		s.as(role)
		for _, o := range list {
			if got := s.shows(o.click); got != role.Covers(o.least) {
				s.t.Errorf("%s: %s offered: %v", role, o.name, got)
			}
		}
	}
}

// What is watched is everybody's to see; watching more, pausing it, its limits and what it
// has read are not.
func TestWhatIsWatchedIsDrivenByWhoeverMay(t *testing.T) {
	s := newShell(t, 1400)
	s.size.Y = 1100
	n := office(t, s, 3)
	n.raise(n.all[0].Targets[0], "Gi1/0/24", watch.InUse, 12*time.Minute)
	n.show()
	p := &s.u.watching
	address := n.all[0].Targets[0]
	d := p.book.of[address]
	s.u.openWatched(address, nil)
	s.frame()
	var part *watchedPart
	for _, at := range d.parts {
		if at.name == "Gi1/0/24" {
			part = at
		}
	}
	s.u.openWatched(address, part)
	s.frame()
	l := p.pane.line(part.key)
	s.offers(
		offer{"watching more", &p.start, accounts.Operator},
		offer{"pausing it", &p.pane.pause, accounts.Operator},
		offer{"adding to it", &p.pane.add, accounts.Operator},
		offer{"its limit", clickFor(l.limits, part.head.reading), accounts.Operator},
		offer{"its dashboard", &p.pane.boards, accounts.Reader},
	)

	// What their own desktop is told is theirs.
	s.as(accounts.Reader)
	for i, a := range s.u.watchActions(s.u.snapshot()) {
		if i == 1 {
			a.do()
		}
	}
	s.settle("the sound", func() bool { return slices.Contains(s.app.fakeMonitor.asked(&s.app.ranges), "sound true") })
	if n := len(s.u.watchActions(s.u.snapshot())); n != 2 {
		t.Errorf("%d actions offered to a reader", n)
	}
	for _, a := range s.u.deviceActions(d) {
		if a.Icon == "trash-2" {
			t.Error("a reader is offered to stop watching a device")
		}
	}
}

// A model is everybody's to read, the operators' to change and to give to the devices there
// are; which devices are watched without anybody asking is the administrators' to say.
func TestAModelIsChangedByWhoeverMay(t *testing.T) {
	s := newShell(t, 1500)
	s.size.Y = 1400
	most := 90.0
	s.app.library = map[string]preset.Preset{"switch.json": {Name: "Switch", IntervalSec: 60, Match: preset.Match{SysObjectIDPrefix: []string{"1.3.6.1.4.1.9"}}, Widgets: []preset.Widget{
		{Kind: preset.KindValue, Title: "Load", OIDs: []string{"1.3.6.1.4.1.9.2.1.58.0"}, Threshold: &preset.Threshold{Max: &most}}}}}
	s.u.tab.Selected = indexOf(tabMonitor)
	s.u.openModels("switch.json")
	p := s.u.watching.library
	s.settle("the model", func() bool { return p.read && p.pane != nil && p.pane.ready })
	s.frame()
	button, _ := limitIn(t, p.pane, "Load", "")
	s.offers(
		offer{"a new one", &p.start, accounts.Operator},
		offer{"importing one", &p.add, accounts.Operator},
		offer{"its limit", clickFor(p.pane.limits, button), accounts.Operator},
		offer{"a value more", &p.pane.addValue, accounts.Operator},
		offer{"deleting it", &p.pane.remove, accounts.Operator},
		offer{"a copy of its file", &p.pane.export, accounts.Reader},
	)
	s.as(accounts.Operator)
	if s.u.team.tips[&p.pane.gives] == nil {
		t.Error("an operator is not told who says which devices are given it next")
	}
}

func TestADashboardIsChangedByWhoeverMay(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	p := &s.u.dash
	card := p.card(cardKey(s.u.snapshot().board, 1))
	s.offers(
		offer{"a new one", &p.bar.create.click, accounts.Operator},
		offer{"arranging it", &p.bar.edit.click, accounts.Operator},
		offer{"deleting it", &p.bar.remove.click, accounts.Admin},
		offer{"keeping it as a preset", &p.bar.keep.click, accounts.Operator},
		offer{"a widget's options", &card.set, accounts.Operator},
		offer{"a chart alone", &card.enlarge, accounts.Reader},
	)

	s.as(accounts.Reader)
	s.push(&card.enlarge)
	s.frame()
	if p.full == "" || s.shows(&card.set) || !s.shows(&card.csv) {
		t.Errorf("a chart alone, for a reader: %q, its options offered %v", p.full, s.shows(&card.set))
	}
	p.full = ""
	showSessions(s, nil, nil, nil)
	s.frame()
	if s.shows(&p.bar.begin.click) {
		t.Error("a first dashboard is offered to a reader")
	}
	s.as(accounts.Operator)
	if !s.shows(&p.bar.begin.click) {
		t.Error("a first dashboard is not offered to an operator")
	}
}

// The devices are looked for by the administrators, who add what is found; the
// server scans addresses for the operators.
func TestTheDevicesFoundAreAddedByWhoeverMay(t *testing.T) {
	s := openNetwork(t, netDiscovery)
	p := &s.u.network
	p.cidr.SetText("10.0.0.0/29")
	s.push(&p.scan)
	s.settle("the scan", func() bool { return !p.scanning && len(p.results) > 0 })
	found := ""
	for _, r := range p.shownResults() {
		if r.Reachable {
			found = r.IP
		}
	}
	s.frame()
	s.offers(
		offer{"the scan", &p.scan, accounts.Admin},
		offer{"adding them all", &p.addAll, accounts.Admin},
		offer{"adding one", p.add[found], accounts.Admin},
		offer{"the CSV", &p.csv, accounts.Reader},
	)
	s.as(accounts.Operator)
	s.wants("The administrators of this server look for its devices, with the identifiers it keeps.")

	p.view = netIPScan
	s.app.isAt(app.TeamState{})
	s.frame()
	ips := &p.ips
	ips.addresses.SetText("10.0.0.0/30")
	s.push(&ips.scan)
	s.settle("the addresses", func() bool { return ips.report != nil })
	s.frame()
	s.offers(
		offer{"the server's scan", &ips.scan, accounts.Operator},
		offer{"adding them all", &ips.addAll, accounts.Admin},
		offer{"adding one", ips.add["10.0.0.20"], accounts.Admin},
	)
}

func TestWhatIsWatchedIsStartedByWhoeverMay(t *testing.T) {
	at := time.Now()
	s := openTraffic(t, &at, 0)
	p := &s.u.network.traffic
	s.push(&p.run)
	s.settle("a reading", func() bool { return p.now != nil })
	s.push(clickOf(p.ticks, "1|Gi0/1"))
	s.offers(offer{"the ports'", &p.keep, accounts.Operator}, offer{"the CSV", &p.csv, accounts.Reader})

	s = openedSheet(t)
	sheet := &s.u.sheet
	for formula := range sheet.ticks {
		s.push(clickOf(sheet.ticks, formula))
	}
	s.offers(offer{"the resources'", &sheet.keep, accounts.Operator}, offer{"the CSV", &sheet.csv, accounts.Reader})
}

// A map is looked at by everybody, and arranged by whoever may: a reader's own places
// stay on their screen, which is said, and nothing they are offered would be lost.
func TestAMapIsDrawnByWhoeverMay(t *testing.T) {
	s, p := openMap(t)
	trap := storage.Alert{Count: 1, Event: events.Event{ID: "e1", Ts: "2026-01-01T10:00:00Z", Category: events.CategoryTrap, Severity: "minor", Source: "10.0.0.1", Summary: "Fan failure"}}
	s.app.answersAs(nil, map[string]storage.SourceAlerts{"10.0.0.1": {Total: 1, Newest: []storage.Alert{trap}}})
	s.push(&p.refresh)
	s.settle("the map", func() bool { return len(p.graph.Links) == 2 && !p.stale })
	p.alertsNext = time.Time{}
	s.settle("the alerts", func() bool { return p.states()[coreNode] == mapAlerted })
	p.choose(chosen{node: coreNode})
	s.frame()
	s.offers(
		offer{"acknowledging", &p.ack, accounts.Operator},
		offer{"its events", &p.toEvents, accounts.Reader},
		offer{"refreshing", &p.refresh, accounts.Reader},
	)

	inPanel := func(role accounts.Role, which barPanel, click *widget.Clickable) bool {
		s.as(role)
		p.openPanel(which)
		s.frame()
		defer func() { p.bar.pop.Close(); s.frame() }()
		return s.shows(click)
	}
	for _, c := range []struct {
		name  string
		which barPanel
		click *widget.Clickable
		least accounts.Role
	}{
		{"the map's settings", panelMore, &p.setup, accounts.Operator},
		{"the export", panelMore, &p.out.toggle, accounts.Reader},
		{"keeping a view", panelLook, &p.views.add, accounts.Operator},
		{"arranging again", panelLook, &p.relayout, accounts.Reader},
	} {
		for _, role := range []accounts.Role{accounts.Reader, accounts.Operator, accounts.Admin} {
			if got := inPanel(role, c.which, c.click); got != role.Covers(c.least) {
				t.Errorf("%s: %s offered: %v", role, c.name, got)
			}
		}
	}

	s.as(accounts.Operator)
	s.wants("Saved")
	s.as(accounts.Reader)
	s.wants("On your screen only")
}

// The targets are the server's: their names and places the operators', their list, their
// addresses and their identifiers the administrators'; asking one is anybody's.
func TestTheTargetsAreChangedByWhoeverMay(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.row("10.0.0.1", false)
	s.offers(
		offer{"adding", &d.addBtn, accounts.Admin},
		offer{"importing", &d.importBtn, accounts.Admin},
		offer{"testing them all", &d.testAll, accounts.Reader},
		offer{"a new group", &d.newGroup, accounts.Operator},
		offer{"testing one", &d.one.test, accounts.Reader},
		offer{"its identifiers and transport", &d.one.change, accounts.Admin},
		offer{"a dashboard", &d.one.bindOpen, accounts.Operator},
		offer{"deleting it", &d.one.del, accounts.Admin},
	)
	for _, c := range []struct {
		role           accounts.Role
		names, address bool
	}{{accounts.Reader, true, true}, {accounts.Operator, false, true}, {accounts.Admin, false, false}} {
		s.as(c.role)
		if d.one.name.ReadOnly != c.names || d.one.address.ReadOnly != c.address || d.one.place.eds[placeSite].ReadOnly != c.names {
			t.Errorf("%s: name read only %v, address %v, site %v", c.role, d.one.name.ReadOnly, d.one.address.ReadOnly, d.one.place.eds[placeSite].ReadOnly)
		}
	}

	// Delete, and what is offered of several.
	s.as(accounts.Operator)
	s.u.askDelete()
	if d.question != nil {
		t.Error("an operator is asked whether to delete a target")
	}
	s.row("10.0.0.1", true)
	s.row("10.0.0.3", true)
	s.wants("Site")
	if s.shows(&d.many.del) || !s.shows(&d.many.test) || strings.Contains(s.drawn(), "Timeout") {
		t.Errorf("several, for an operator: deleting offered %v, testing %v", s.shows(&d.many.del), s.shows(&d.many.test))
	}
	s.as(accounts.Reader)
	if s.shows(&d.many.apply) || !s.shows(&d.many.off) {
		t.Error("several, for a reader")
	}

	// Nobody but an administrator is led to add the first one.
	s = newMember(t, 1400, accounts.Operator)
	s.app.book = &app.TargetBook{Groups: []app.TargetGroup{{ID: "default", Name: "Default"}}}
	s.u.openTargets(true)
	s.frame()
	s.wants("No target yet. The administrators of this server add them.")
	if s.u.targets.adding {
		t.Error("an operator is led to add a target")
	}
}

// Writing to a device is a right of its own, which no role gives.
func TestADeviceIsWrittenToByWhoeverMay(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	s.u.mib.sel = sysContact
	o.tab.Selected = opSet
	s.frame()
	o.set.value.SetText("noc")
	writes := func(on bool) {
		s.app.isAt(atServer(accounts.Admin, func(t *app.TeamState) { t.Writes = on }))
		s.u.team.begun = true
		s.frame()
		s.frame()
	}
	writes(false)
	if s.shows(&o.run) || s.u.canRun(frame{head: head{version: "v2c"}}) {
		t.Error("SET is offered to an administrator who may not write")
	}
	s.wants("For whoever an administrator allowed to write to the devices")
	from := len(s.said)
	s.u.askSet()
	s.frame()
	if said := s.said[from:]; len(said) != 1 || o.set.asking != nil {
		t.Errorf("asked: %q", said)
	}
	writes(true)
	if !s.shows(&o.run) {
		t.Error("SET is not offered to whoever may write")
	}

	walkExample(s)
	if !s.barShows(panelRead, &o.bar.newRow) {
		t.Error("a new row is not offered to whoever may write")
	}
	writes(false)
	if s.barShows(panelRead, &o.bar.newRow) {
		t.Error("a new row is offered")
	}
	o.cell = cellAsk{card: 0, row: 0, col: 2}
	s.u.cellChosen(s.gtx, cellDeleteRow)
	if o.destroying != nil {
		t.Error("deleting a row is asked about")
	}

	// The tree's menu.
	of := func(a menuAction) (off, there bool) {
		items, acts := s.u.menuItems(sysContact)
		i := slices.Index(acts, a)
		return i >= 0 && items[i].Off, i >= 0
	}
	if off, _ := of(actSet); !off {
		t.Error("the tree offers SET")
	}
	s.as(accounts.Reader)
	if _, there := of(actAddToBoard); there {
		t.Error("the tree offers a reader to add to a dashboard")
	}
}

// The version every request uses is the server's.
func TestTheVersionIsTheAdministrators(t *testing.T) {
	s := newShell(t, 1400)
	press := func(most time.Duration) bool {
		for x := s.size.X - 1; x > s.size.X/2; x -= 9 {
			s.click(x, headerHeight/2)
			s.u.settings.open, s.u.targets.open, s.u.docs.open = false, false, false
		}
		select {
		case <-s.version:
			return true
		case <-time.After(most):
			return false
		}
	}
	s.as(accounts.Operator)
	if press(50 * time.Millisecond) {
		t.Error("an operator changed the version")
	}
	s.as(accounts.Admin)
	if !press(30 * time.Second) {
		t.Error("an administrator cannot change the version")
	}
}

// An entry says who ran it, and is deleted by them or by an administrator.
func TestAnEntryOfTheHistoryIsWhoseItIs(t *testing.T) {
	s := newShell(t, 1400)
	for _, e := range [][3]string{{"ana/1", "ana", "2026-12-15T10:03:00.000Z"}, {"bob/1", "bob", "2026-12-15T10:02:00.000Z"}} {
		s.app.keep(map[string]any{"id": e[0], "by": e[1], "operation": "GET", "oid": "1.3.6.1.2.1.1.3.0", "success": true, "timestamp": e[2],
			"targets": []any{"127.0.0.1"}})
	}
	p := openHistory(s, 2)
	mine, theirs := p.entry("ana/1"), p.entry("bob/1")
	s.offers(
		offer{"deleting one's own", &mine.del, accounts.Reader},
		offer{"deleting another's", &theirs.del, accounts.Admin},
		offer{"clearing it", &p.clearBtn, accounts.Admin},
	)
	s.as(accounts.Reader)
	s.wants("You", "bob")
	p.search.SetText("bob")
	s.frame()
	if got := ids(p.filtered()); !slices.Equal(got, []string{"bob/1"}) {
		t.Errorf("searched by who ran it: %v", got)
	}
	p.search.SetText("")

	// Several, one of them somebody else's.
	s.push(&p.selectBtn)
	s.push(&mine.head)
	if !s.shows(&p.deleteSel) {
		t.Error("one's own are not deleted together")
	}
	s.push(&theirs.head)
	if s.shows(&p.deleteSel) {
		t.Error("another's is deleted with one's own")
	}

	// The Operations tab's list names them too.
	s.u.tab.Selected = indexOf(tabOperations)
	s.u.loadRecent()
	s.settle("the recent ones", func() bool { return strings.Contains(s.drawn(), "bob") })
	if csv := s.u.historyCSV(p.entries); !strings.Contains(csv, "bob") {
		t.Errorf("exported without who ran it: %s", csv)
	}
}

// The listener is the server's, a trap is sent from this computer, and what is asked of
// this computer's own targets is not offered beside a server's.
func TestWhatATeamsWindowDoesNotOffer(t *testing.T) {
	s := newShell(t, 1400)
	s.begins()
	s.app.ids = app.SnmpIdentifiers{Community: keptOne}
	s.u.tab.Selected = indexOf(tabTraps)
	s.settle("the engine ID", func() bool { return s.u.traps.engineID != "" })
	s.settle("the agent", func() bool { return s.u.m.assist.found })
	s.offers(
		offer{"the listener", &s.u.traps.toggle, accounts.Admin},
		offer{"who is heard", &s.u.traps.manage, accounts.Admin},
		offer{"sending a trap", &s.u.traps.sendToggle, accounts.Reader},
	)
	if s.shows(&s.u.hdr.simulator) {
		t.Error("the simulator is offered")
	}

	s.push(&s.u.traps.sendToggle)
	f := &s.u.traps.send
	s.settle("the community", func() bool { return f.defaultCommunity != "" })
	f.target.SetText("10.0.0.9")
	s.push(&f.send)
	s.settle("the trap", func() bool { return len(s.app.sentList()) == 1 && !f.sending })
	if got := s.app.sentList()[0]; !strings.Contains(got, " public ") {
		t.Errorf("sent %s", got)
	}

	s = newMember(t, 1400, accounts.Admin)
	s.begins()
	s.frame()
	if s.u.m.assist.looked || s.shows(&s.u.hdr.assistant) || s.shows(&s.u.hdr.simulator) {
		t.Error("the Assistant or the simulator is offered")
	}
}

// The names a server has for credentials it keeps.
const (
	keptOne = "kept:AAAAAAAAAAAAAAAAAAAAAA"
	keptTwo = "kept:BBBBBBBBBBBBBBBBBBBBBB"
	keptKey = "kept:CCCCCCCCCCCCCCCCCCCCCC"
)

// A credential the server keeps is a blank field which says so: left blank it stays,
// and what is typed replaces it, alone.
func TestWhatTheServerKeepsStaysThere(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	s.begins()
	identifiersBench(s)
	s.app.ids.Community = keptOne
	s.app.ids.Profiles[0].V3.AuthPass, s.app.ids.Profiles[0].V3.PrivPass = keptTwo, keptKey
	was := s.app.ids
	was.Profiles = slices.Clone(was.Profiles)
	v := &s.u.settings.snmp
	open := func() {
		s.u.openSection("snmp")
		s.settle("the identifiers", func() bool { return v.read })
	}
	open()
	if v.community.Text() != "" {
		t.Errorf("the community is shown as %q", v.community.Text())
	}
	s.wants("Kept by the server. Type to replace it")
	if v.changed() {
		t.Error("a section nobody touched has changed")
	}

	core := v.profiles[0]
	s.push(&core.edit)
	e := &v.editor
	if e.v3.authPass.Text() != "" || e.v3.privPass.Text() != "" {
		t.Error("the passphrases' names are in their fields")
	}
	if p := s.u.problems(v.check(), true); p["authPass"].text != "" || p["privPass"].text != "" {
		t.Errorf("a passphrase the server keeps is asked for: %v", p)
	}
	e.v3.privPass.SetText("a new passphrase")
	s.push(&e.apply)
	s.clickSave()
	s.settle("the dialog", func() bool { return !s.u.settings.open })
	saves := s.app.saves()
	if len(saves) != 1 {
		t.Fatalf("written %d times", len(saves))
	}
	got := saves[0]
	if v3 := got.Profiles[0].V3; got.Community != keptOne || v3.AuthPass != keptTwo || v3.PrivPass != "a new passphrase" || v3.User != was.Profiles[0].V3.User {
		t.Errorf("written: %+v", got)
	}

	// The same of a target's own.
	s = overridesShell(t)
	s.as(accounts.Admin)
	d, o := &s.u.targets, &s.u.targets.ov
	community := keptOne
	s.app.own = map[string]app.TargetOverride{"127.0.0.1": {Community: &community, V3: &app.V3Block{User: "alice", AuthPass: keptTwo, PrivPass: keptKey}}}
	s.app.defaults.Community = keptTwo
	s.u.openOverrides(app.Target{Address: "127.0.0.1", Enabled: true}, -1)
	s.settle("the overrides", func() bool { return d.overridesFor == "127.0.0.1" })
	s.frame()
	if o.communityEd.Text() != "" || o.authPass.Text() != "" || strings.Contains(s.drawn(), "kept:") {
		t.Error("the names are shown")
	}
	o.authPass.SetText("typed again")
	s.push(&o.save)
	s.settle("the save", func() bool { return d.overridesFor == "" })
	own, _ := s.app.overrideOf("127.0.0.1")
	if own.Community == nil || *own.Community != keptOne || own.V3 == nil || own.V3.AuthPass != "typed again" || own.V3.PrivPass != keptKey {
		t.Errorf("written: %+v, v3 %+v", own, own.V3)
	}
}
