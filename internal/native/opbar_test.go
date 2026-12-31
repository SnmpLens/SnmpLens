package native

import (
	"errors"
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

// fromBar presses what one of the panels of the Operations tab holds.
func (s *shell) fromBar(which opPanel, c *widget.Clickable) {
	s.t.Helper()
	s.u.ops.bar.show(which)
	s.frame()
	s.push(c)
	s.u.ops.bar.pop.Close()
	s.frame()
}

// barShows says whether a panel has it to be pressed.
func (s *shell) barShows(which opPanel, c *widget.Clickable) bool {
	s.t.Helper()
	b := &s.u.ops.bar
	b.show(which)
	s.frame()
	s.frame()
	defer func() { b.pop.Close(); s.frame() }()
	return s.shows(c)
}

// lookAt chooses a table in the list of those a walk came through, "" for what is in none.
func (s *shell) lookAt(oid string) {
	s.t.Helper()
	sh := s.u.ops.shown
	list, _ := sh.tablesListed()
	i := len(list)
	if oid != "" {
		i = slices.IndexFunc(list, func(t *opTable) bool { return t.oid() == strings.TrimPrefix(oid, ".") || t.info.Oid == oid })
	}
	if i < 0 || i >= sh.tableEntries() {
		s.t.Fatalf("no table %q to choose among %d", oid, sh.tableEntries())
	}
	s.u.ops.bar.table.Choose(i)
	s.frame()
	s.frame()
}

// lookOver chooses an entry of the list of the devices: of a walk's, that is one pressed.
func (s *shell) lookOver(across opAcross, at int) {
	s.t.Helper()
	if sh := s.u.ops.shown; multi(sh.kind) {
		if across != acrossOne {
			s.t.Fatalf("%v is not offered of a walk", across)
		}
		s.listDevices()
		s.push(&s.u.ops.bar.devices.line(sh.cards[at].res.Target).show)
		s.frame()
		return
	}
	i := slices.IndexFunc(s.u.ops.shown.entries(), func(e deviceEntry) bool {
		return e.across == across && (across != acrossOne || e.at == at)
	})
	if i < 0 {
		s.t.Fatalf("no such entry among %+v", s.u.ops.shown.entries())
	}
	s.u.ops.bar.device.Choose(i)
	s.frame()
	s.frame()
}

// listDevices opens the list of the devices a walk was asked of.
func (s *shell) listDevices() {
	s.t.Helper()
	if b := &s.u.ops.bar; !b.shows(panelDevices) {
		s.push(&b.devices.open)
		s.frame()
	}
	if !s.u.ops.bar.shows(panelDevices) {
		s.t.Fatal("the list of the devices does not open")
	}
}

// send runs operation k on an OID, and waits for what it finds.
func (s *shell) send(k int, oid string) *opShown {
	s.t.Helper()
	o := &s.u.ops
	o.tab.Selected = k
	o.oid[k].SetText(oid)
	s.frame()
	o.shown = nil
	s.u.runOperation(k, "v2c")
	s.settle("the operation", func() bool { return o.shown != nil && !o.busy })
	s.frame()
	return o.shown
}

// scalarsOf answers a GET of any OIDs from three devices, the last one silent.
func scalarsOf(op app.Operation) (app.Ran, bool) {
	if op.Kind != app.OpGet {
		return app.Ran{}, false
	}
	asked := []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}
	if len(op.Targets) > 0 {
		asked = op.Targets
	}
	ran := app.Ran{Targets: asked}
	for i, t := range asked {
		r := &snmp.BulkResult{Target: t, ResponseTimeMs: int64(10 * (3 - i))}
		oids := app.SplitOIDs(op.OID)
		switch {
		case t == "10.0.0.3":
			r.Error = "request timeout"
		case len(oids) == 1:
			r.Result = &snmp.Result{Oid: "." + oids[0], Type: "OctetString", Value: "of " + t}
		default:
			var vbs []*snmp.Result
			for _, oid := range oids {
				vbs = append(vbs, &snmp.Result{Oid: "." + oid, Type: "OctetString", Value: oid + " of " + t})
			}
			r.Result = &snmp.Result{Type: "GetResponse", Value: vbs}
		}
		ran.Results = append(ran.Results, r)
	}
	return ran, true
}

// The page is two lines, and what was read has the height that is left; where there is not
// enough of it, the page scrolls and what was read keeps the least it is given.
func TestWhatWasReadHasTheHeight(t *testing.T) {
	for _, high := range []int{900, 300} {
		s := newShell(t, 1400)
		s.size.Y = high
		walkExample(s)
		b := &s.u.ops.bar
		if b.lines[0].Dy() == 0 || b.lines[0].Dy() > 40 || b.lines[1].Dy() == 0 || b.lines[1].Dy() > 40 || b.lines[1].Min.Y <= b.lines[0].Max.Y {
			t.Errorf("%d high: the lines are at %v", high, b.lines)
		}
		if left := s.u.ops.page.Position.OffsetLast; (left < 0) != (high == 300) {
			t.Errorf("%d high: %d is out of the page", high, left)
		}
	}
}

// What an operation asks for besides its OID is in its panel, which shows that of the
// operation chosen; a press on its button opens it and closes it.
func TestTheOptionsAreOfTheOperationChosen(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	b := &o.bar
	s.push(&b.ask)
	if !b.shows(panelAsk) {
		t.Fatal("the button does not open the panel")
	}
	s.wants("Auto GET", "Auto-fill SET", "Open a saved walk…")
	for k, want := range map[int]string{opGetBulk: "Objects read only once (non-repeaters)", opWalk: "Values asked for at once"} {
		o.tab.Selected = k
		s.frame()
		s.frame()
		if drawn := s.drawn(); !strings.Contains(drawn, want) || strings.Contains(drawn, "Auto GET") {
			t.Errorf("%s: no %q, or what is a GET's", opKinds[k], want)
		}
	}
	s.push(&b.ask)
	if b.pop.IsOpen() {
		t.Error("the button does not close the panel")
	}

	// One that is not as it usually is lights the button, whose tip says it.
	if set := s.u.unusual(); len(set) > 0 {
		t.Errorf("nothing was changed, and it says %q", set)
	}
	o.tab.Selected = opWalk
	o.walkRep.SetText("5")
	if set := s.u.unusual(); !slices.Equal(set, []string{"Values asked for at once: 5"}) {
		t.Errorf("a WALK by 5: %q", set)
	}
	o.tab.Selected = opGetBulk
	if set := s.u.unusual(); len(set) > 0 {
		t.Errorf("a GETBULK says a WALK's: %q", set)
	}
	o.toEnd.Value = true
	if set := s.u.unusual(); !slices.Equal(set, []string{"Repeat until the end of the subtree"}) {
		t.Errorf("to the end: %q", set)
	}
	o.tab.Selected = opWalk

	// One that would keep the operation from being sent is said on the page.
	o.oid[opWalk].SetText("1.3.6")
	o.walkRep.SetText("500")
	s.frame()
	s.frame()
	if s.u.canRun(frame{head: head{version: "v2c"}}) {
		t.Error("offered with a number out of its bounds")
	}
	s.wants("A number in the options is out of its bounds.")
}

// The saved queries and what was asked last open in the place of the options, and lead
// back to them.
func TestThePanelsLeadToOneAnother(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	b := &o.bar
	s.send(opGet, "1.3.6.1.2.1.1.5.0")
	s.push(&b.ask)
	s.push(&o.queries.add)
	s.push(&o.queries.save)
	if len(o.queries.list) != 1 || !b.shows(panelAsk) {
		t.Fatalf("%d saved, on %v", len(o.queries.list), b.which)
	}
	s.push(&b.toSaved)
	if !b.shows(panelSaved) {
		t.Fatal("the saved queries are not shown")
	}
	s.push(&b.back)
	if !b.shows(panelAsk) {
		t.Fatal("no way back")
	}
	s.push(&b.toSaved)
	o.oid[opGet].SetText("")
	s.push(&o.queries.rows[0].load)
	if b.pop.IsOpen() || o.oid[opGet].Text() != "1.3.6.1.2.1.1.5.0" {
		t.Errorf("open %v, the OID is %q", b.pop.IsOpen(), o.oid[opGet].Text())
	}
}

// A GET of several devices is one table, a line for each device and object: sorted, searched,
// each with a varbind's menu, one that did not answer saying why.
func TestAGetOfSeveralDevicesIsOneTable(t *testing.T) {
	s := newShell(t, 1400)
	s.app.fakeOps.reply = scalarsOf
	sh := s.send(opGet, "1.3.6.1.2.1.1.5.0")
	if sh.across != acrossEach || len(sh.each.lines) != 3 {
		t.Fatalf("shown as %v, %d lines", sh.across, len(sh.each.lines))
	}
	s.wants("of 10.0.0.1", "of 10.0.0.2", "request timeout", "2 of 3 answered")

	sh = s.send(opGet, "1.3.6.1.2.1.1.5.0 1.3.6.1.2.1.1.6.0")
	if sh.across != acrossEach || len(sh.each.lines) != 5 {
		t.Fatalf("of two objects: shown as %v, %d lines", sh.across, len(sh.each.lines))
	}
	table := &sh.each.table
	table.Sort.On, table.Sort.Col = true, eachTime
	s.frame()
	s.frame()
	if first := sh.each.lines[table.Rows()[0]]; first.card != 2 {
		t.Errorf("by the time they took, the first is of %d", first.card)
	}
	table.Search.SetText("1.6.0 of 10.0.0.2")
	s.frame()
	s.frame()
	if rows := table.Rows(); len(rows) != 1 || sh.each.lines[rows[0]] != (eachLine{1, 1}) {
		t.Errorf("searched, %v", rows)
	}
	s.u.varbindDone(s.gtx, 1, sh.cards[1], kit.TableEvent{Kind: kit.TableMenu}, 1, nil)
	s.frame()
	if !s.u.ops.menu.IsOpen() || s.u.ops.menuCard != 1 || s.u.ops.menuRow != 1 {
		t.Errorf("the menu is of %d, %d", s.u.ops.menuCard, s.u.ops.menuRow)
	}
}

// One device is chosen among those a walk was asked of, the first that answered to begin
// with, and the next reading of the same thing is looked at the same way.
func TestAWalkOfSeveralDevicesShowsOne(t *testing.T) {
	s := newShell(t, 1400)
	walked := func(op app.Operation) (app.Ran, bool) {
		vbs := wholeWalk(1)
		ran := app.Ran{Targets: []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}}
		for _, t := range ran.Targets {
			r := &snmp.BulkResult{Target: t, Error: "request timeout"}
			if t != "10.0.0.1" {
				r.Error, r.Result = "", &snmp.Result{Oid: op.OID, Type: "WalkResponse", Value: vbs}
			}
			ran.Results = append(ran.Results, r)
		}
		return ran, true
	}
	walkWhole(s, 1)
	s.app.fakeOps.reply = walked
	o := &s.u.ops
	sh := s.send(opWalk, "1.3.6.1.4.1.99999")
	if sh.across != acrossOne || sh.at != 1 {
		t.Fatalf("opens on %v, %d", sh.across, sh.at)
	}
	s.lookOver(acrossOne, 0)
	s.wants("request timeout")
	s.lookOver(acrossOne, 2)
	s.lookAt(addrInfo.Oid)
	was := o.shown
	s.push(&o.bar.again)
	s.settle("the walk", func() bool { return !o.busy && !was.refresh.running })
	s.frame()
	if o.shown.at != 2 || o.shown.table.info.Name != "addrTable" {
		t.Errorf("read again, on device %d and %s", o.shown.at, o.shown.table.info.Name)
	}
}

// What is read again once is, whatever the period, and in its place.
func TestWhatIsShownIsReadOnceMore(t *testing.T) {
	s := newShell(t, 1400)
	ops := &s.app.fakeOps
	walkExample(s)
	o := &s.u.ops
	was, asked := o.shown, len(ops.asked())
	s.push(&o.bar.again)
	s.settle("the reading", func() bool { return len(ops.asked()) > asked && !was.refresh.running })
	if o.shown != was || !ops.asked()[asked].Quiet {
		t.Errorf("another page is shown %v, asked %+v", o.shown != was, ops.asked()[asked])
	}
	if was.refresh.period != 0 || was.refresh.once {
		t.Errorf("it goes on: %+v", was.refresh)
	}
	// A GETNEXT is sent as it was.
	ops.reply = nil
	s.send(opGetNext, "1.3.6.1.2.1.1")
	asked = len(ops.asked())
	s.push(&o.bar.again)
	s.settle("the GETNEXT", func() bool { return len(ops.asked()) > asked && !o.busy })
	if got := ops.asked()[asked]; got.Kind != app.OpGetNext || got.Quiet {
		t.Errorf("sent %+v", got)
	}
}

// The first line is two where there is not room for one.
func TestTheQueryIsOnOneLine(t *testing.T) {
	s := newShell(t, 1400)
	tall := func(width int) int {
		gtx := s.gtx
		gtx.Constraints = layout.Constraints{Max: image.Pt(width, 1000)}
		return s.u.askLine(gtx, frame{}).Size.Y
	}
	one := tall(oneLine)
	if two := tall(oneLine - 1); one > 36 || two < 2*one {
		t.Errorf("%d tall with room, %d without", one, two)
	}
}

// Isolated targets are the only ones asked, switched off or not, and everything says it
// from the header; ended there, all of them are asked again.
func TestTheIsolatedTargetsAreTheOnlyOnesAsked(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.push(&d.one.isolate)
	s.frame()
	if d.open || tabs[s.u.tab.Selected].id != tabOperations || !slices.Equal(s.u.isolated.list, []string{"10.0.0.1"}) {
		t.Fatalf("open %v, isolated %q", d.open, s.u.isolated.list)
	}
	s.wants("Isolated", "core")
	s.send(opGet, "1.3.6.1.2.1.1.5.0")
	asked := s.app.fakeOps.asked()
	if got := asked[len(asked)-1].Targets; !slices.Equal(got, []string{"10.0.0.1"}) {
		t.Errorf("asked %q", got)
	}
	for _, target := range s.app.book.List {
		if !target.Enabled && target.Address != "10.0.0.3" {
			t.Errorf("%s was switched off", target.Address)
		}
	}
	s.push(&s.u.hdr.release)
	s.frame()
	if s.u.isolated.on() || strings.Contains(s.drawn(), "Isolated") {
		t.Error("the × of the header left them isolated")
	}
	s.send(opGet, "1.3.6.1.2.1.1.5.0")
	asked = s.app.fakeOps.asked()
	if got := asked[len(asked)-1].Targets; len(got) != 0 {
		t.Errorf("ended, asked %q", got)
	}
}

// One gone from the list is said and let go of: what was asked is not sent to the others.
func TestAnIsolatedTargetThatIsGone(t *testing.T) {
	s, _ := openedTargets(t, 1400)
	s.u.closeTargets()
	s.u.isolate("10.0.0.1")
	s.app.fakeOps.opErr = app.ErrNoTargets
	s.u.send(opGet, s.u.operation(opGet))
	s.settle("the refusal", func() bool { return !s.u.ops.busy })
	s.frame()
	if ran := s.app.fakeOps.ran; len(ran) != 1 || !slices.Equal(ran[0].Targets, []string{"10.0.0.1"}) {
		t.Fatalf("asked %+v", ran)
	}
	if s.u.isolated.on() || !slices.ContainsFunc(s.said, func(m string) bool { return strings.HasPrefix(m, "core is no longer in the list") }) {
		t.Errorf("still on %q, said %q", s.u.isolated.list, s.said)
	}
	// An error of another kind lets go of nothing.
	s.app.fakeOps.opErr = errors.New("no route")
	s.u.isolate("10.0.0.1")
	s.u.send(opGet, s.u.operation(opGet))
	s.settle("the failure", func() bool { return !s.u.ops.busy })
	if !s.u.isolated.on() {
		t.Error("a failure ended the isolation")
	}
}

// The menu of a target's row isolates it, or all those ticked, switched off or not, and
// ends what it began.
func TestTheMenuOfTheTargetsIsolates(t *testing.T) {
	s, d := openedTargets(t, 1400)
	s.u.m.head.targets = 2 // enabled
	ask := func(address string, item int) {
		t.Helper()
		s.u.openTargetMenu(slices.IndexFunc(d.rows, func(r app.Target) bool { return r.Address == address }))
		s.frame()
		if !d.menu.IsOpen() {
			t.Fatal("no menu")
		}
		for range item + 1 {
			s.press(key.NameDownArrow, 0)
		}
		s.press(key.NameReturn, 0)
		s.frame()
	}
	ask("10.0.0.3", menuIsolate) // which is switched off
	if !slices.Equal(s.u.isolated.list, []string{"10.0.0.3"}) || d.open || s.target("10.0.0.3").Enabled {
		t.Fatalf("isolated %q, the window open %v", s.u.isolated.list, d.open)
	}
	s.send(opGet, "1.3.6.1.2.1.1.5.0")
	if ran := s.app.fakeOps.ran; !slices.Equal(ran[len(ran)-1].Targets, []string{"10.0.0.3"}) {
		t.Errorf("asked %q", ran[len(ran)-1].Targets)
	}

	s.u.openTargets(true)
	s.frame()
	ask("10.0.0.3", menuIsolate)
	if s.u.isolated.on() || !d.open {
		t.Errorf("isolated again: %q, open %v", s.u.isolated.list, d.open)
	}

	// On one of those ticked, it is about all of them, and on another about that one.
	d.table.Tick("10.0.0.1", "10.0.0.3")
	s.frame()
	ask("10.0.0.1", menuIsolate)
	if !slices.Equal(s.u.isolated.list, []string{"10.0.0.1", "10.0.0.3"}) {
		t.Errorf("two ticked: %q", s.u.isolated.list)
	}
	s.wants("2 of 3") // of the enabled ones, and of the one that is not
	s.u.openTargets(true)
	d.table.Tick("10.0.0.1", "10.0.0.3")
	s.frame()
	ask("10.9.0.2", menuIsolate)
	if !slices.Equal(s.u.isolated.list, []string{"10.9.0.2"}) {
		t.Errorf("one that is not ticked: %q", s.u.isolated.list)
	}
}

// Deleting what is isolated ends it, once none of it is left.
func TestAnIsolatedTargetIsDeleted(t *testing.T) {
	s, _ := openedTargets(t, 1400)
	s.u.isolate("10.0.0.1", "10.9.0.2")
	s.u.removeTargets("10.9.0.2")
	s.frame()
	if !slices.Equal(s.u.isolated.list, []string{"10.0.0.1"}) {
		t.Errorf("one deleted: %q", s.u.isolated.list)
	}
	from := len(s.said)
	s.u.removeTargets("10.0.0.1")
	s.frame()
	if s.u.isolated.on() || !strings.Contains(strings.Join(s.said[from:], "|"), "10.0.0.1 is no longer in the list") {
		t.Errorf("both deleted: %q, said %q", s.u.isolated.list, s.said[from:])
	}
}

// The tools of the Network tab that ask targets open on those isolated, once: the person
// chooses others from there.
func TestTheNetworkToolsOpenOnWhatIsIsolated(t *testing.T) {
	s, _ := openedTargets(t, 1400)
	s.u.closeTargets()
	s.u.tab.Selected = indexOf(tabNetwork)
	s.u.network.view = netRoutes
	s.frame()
	s.u.isolate("10.0.0.3")
	s.frame()
	s.frame()
	p := &s.u.network.routes
	if got := p.pick.list(p.targets); !slices.Equal(got, []string{"10.0.0.3"}) {
		t.Errorf("Routes opens on %q of %q", got, p.targets)
	}
	p.pick.only([]string{"10.0.0.1"})
	s.frame()
	s.frame()
	if got := p.pick.list(p.targets); !slices.Equal(got, []string{"10.0.0.1"}) {
		t.Errorf("chosen since: %q", got)
	}
	s.u.endIsolation()
	s.frame()
	if slices.Contains(p.targets, "10.0.0.3") {
		t.Error("one switched off is still offered")
	}
}

// The header says it whatever the width and whatever the page, masked in Anonymous Mode.
func TestTheHeaderSaysWhatIsIsolated(t *testing.T) {
	for _, width := range []int{1400, 700} {
		s, _ := openedTargets(t, width)
		s.u.closeTargets()
		s.u.isolate("10.0.0.1")
		for i := range tabs {
			s.u.tab.Selected = i
			s.frame()
			s.frame()
			s.wants("core")
			if !s.shows(&s.u.hdr.release) {
				t.Errorf("%d wide, on %v: no way out", width, tabs[i].id)
			}
		}
		// From the start of a window, or what was said before is still on screen.
		s, _ = openedTargets(t, width)
		s.u.closeTargets()
		s.u.anon.on = true
		s.u.isolate("10.0.0.1")
		s.frame()
		s.frame()
		if drawn := s.drawn(); strings.Contains(drawn, "core") || strings.Contains(drawn, "10.0.0.1") || !strings.Contains(drawn, s.u.anon.ip("10.0.0.1")) {
			t.Errorf("%d wide, in Anonymous Mode: %s", width, drawn)
		}
	}
}
