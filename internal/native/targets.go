package native

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// The Targets window (design/targets-window.md), opened from the header's
// Target button: on the left what there is to look at, a group, a state or a
// site; in the middle the targets themselves, a table that sorts, searches and
// chooses several; on the right the one that is open (targetdetail.go), what is
// done to all those ticked (targetbulk.go), or the addresses being added
// (targetadd.go). Narrow, the left is a list to pull down and the right covers
// the table.
//
// Everything is written at once through the Lifecycle (app.TargetBook), and the
// identifiers a target is asked with are resolved in Go as
// getEffectiveSettings resolves them.

// targetSource is what the window asks of the application.
type targetSource interface {
	Targets() *app.TargetBook
	ChangeTargets(change func(*app.TargetBook) error) error
	BindPreset(file, target string) (storage.Session, error)
	CheckTarget(ctx context.Context, address string) app.TargetCheck
	DetectTargets(ctx context.Context, addresses []string, profile *string, found func(app.FoundTarget)) error
	ListPresets() []preset.Info
	MonitorLoadSessions() ([]storage.Session, error)
	overrideSource
}

// targetsAtOnce is how many targets are asked at once whether they answer.
const targetsAtOnce = 16

// targetCheck is what the last test of a target gave; At is zero while it has
// had none, and running says that one is under way.
type targetCheck struct {
	running bool
	app.TargetCheck
}

// targetTests is the tests under way, all those asked for counted together.
type targetTests struct{ total, done, silent int }

// scopeKind is which of the lists on the left a choice is of.
type scopeKind int

const (
	scopeEvery scopeKind = iota
	scopeGroup
	scopeSilent
	scopeUntested
	scopeOff
	scopeSite
	scopeUnplaced
)

// targetScope is what the table shows: every target, those of a group, those
// in a state, those of a site.
type targetScope struct {
	kind scopeKind
	id   string // the group's ID or the site's name
}

// targetState is what a target's mark says.
type targetState int

const (
	targetSilent targetState = iota
	targetUntested
	targetAnswers
	targetOff
	targetAsked // a test is under way
)

// targetQuestion is what the window asks before deleting: a group, or targets.
type targetQuestion struct {
	group  string
	doomed []string
}

// The columns of the table, by what they are: which of them are shown depends
// on what there is to say and on the room.
const (
	colTick = iota
	colState
	colName
	colAddress
	colPlace
	colAsset
	colGroup
	colAccess
)

type targetsDialog struct {
	open bool
	dlg  kit.Dialog
	book *app.TargetBook

	scope targetScope
	lines map[targetScope]*widget.Clickable
	side  widget.List
	// scopes is the left column as a list to pull down, in a narrow window,
	// and offered what it holds.
	scopes  kit.Select
	offered []targetScope

	// The groups: a new one being named, or the one shown being renamed.
	newGroup, editGroup, dropGroup widget.Clickable
	naming                         bool
	renaming                       string
	groupName                      widget.Editor
	groupOK                        widget.Clickable
	groupTips                      [3]kit.Tip

	table kit.Table
	// menu is a row's, and menuOf the targets it is about.
	menu   kit.Menu
	menuOf []string
	// left is the column of what there is and right the panel, each as
	// wide as it was made.
	left, right edged
	// rows are the targets of the scope, cols the columns shown, version what
	// tells the table that they changed. stale asks for them to be worked out
	// again.
	rows    []app.Target
	cols    []int
	version int
	stale   bool
	masked  bool
	room    int // the width the columns were chosen for, in dp
	// fitted is the widths a person gave them when they were.
	fitted  map[string]unit.Dp
	sortBy  int
	sortEnd bool
	tally   targetTally

	// at is the target open, and seen the one the table's cursor was on.
	at, seen string
	// over says that the window is too narrow for three columns and the right
	// one covers the table, and showing that it does now.
	over, showing bool
	openPane, csv widget.Clickable
	back          widget.Clickable

	one    targetDetail
	many   targetBulk
	adding bool
	add    targetAdd

	importBtn, testAll, addBtn widget.Clickable
	headTips                   [3]kit.Tip

	// presets are the library's presets that can be bound.
	presets []preset.Info
	binding bool
	// overridesFor is the target whose identifiers and transport are being
	// edited, in its panel.
	overridesFor string
	ov           overrideForm

	question    *targetQuestion
	questionDlg kit.Dialog
	yes, no     widget.Clickable
}

// targetTally is what the left column counts.
type targetTally struct {
	on, silent, untested, off, unplaced int
	groups                              map[string]int
	sites                               []siteTally
}

type siteTally struct {
	name string
	n    int
}

// placed says that somebody said where one target is at least: before that, the
// window says nothing of places but in a target's own panel.
func (t targetTally) placed(all int) bool { return t.unplaced < all }

// bindable is the presets a target can be bound to: those without problems.
func bindable(list []preset.Info) []preset.Info {
	var out []preset.Info
	for _, p := range list {
		if p.Problems == 0 {
			out = append(out, p)
		}
	}
	return out
}

// presetLabel is a preset as the selects name it.
func presetLabel(p preset.Info) string { return cmpOr(p.Name, p.File) }

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// find is the target of that address, and whether the list holds one.
func (d *targetsDialog) find(address string) (app.Target, bool) {
	if d.book != nil && address != "" {
		for _, t := range d.book.List {
			if t.Address == address {
				return t, true
			}
		}
	}
	return app.Target{}, false
}

// chosen are the targets ticked, in the list's order, whether the table shows
// them or not.
func (d *targetsDialog) chosen() []app.Target {
	if d.table.Ticks() == 0 {
		return nil
	}
	var out []app.Target
	for _, t := range d.book.List {
		if d.table.Ticked(t.Address) {
			out = append(out, t)
		}
	}
	return out
}

// several says that the right column is about those ticked.
func (d *targetsDialog) several() bool { return !d.adding && d.table.Ticks() > 1 }

func targetAddresses(list []app.Target) []string {
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = t.Address
	}
	return out
}

// openTargets opens the window on every target, sorted as it was and on the
// target that was open, and reads the library's presets.
func (u *ui) openTargets(started bool) {
	d := &u.targets
	at, by, end, sorted, run := d.at, d.sortBy, d.sortEnd, d.table.Sort.On, d.add.run
	left, right, widths := d.left.width, d.right.width, d.table.Widths()
	*d = targetsDialog{open: true, book: u.app.Targets(), at: at, sortBy: by, sortEnd: end, stale: true}
	// What was arranged stays from one opening to the next.
	d.left.width, d.right.width = left, right
	d.table.SetWidths(widths)
	// A detection the window was closed on never answers this one.
	d.add.run = run
	if !sorted {
		d.sortBy = colAddress
	}
	d.side.Axis = layout.Vertical
	d.groupName.SingleLine, d.groupName.Submit = true, true
	if _, ok := d.find(d.at); !ok {
		d.at = ""
	}
	if len(d.book.List) == 0 && u.may(accounts.Admin) {
		u.startAdding()
	}
	if !started {
		return
	}
	src := u.app
	go func() {
		list := bindable(src.ListPresets())
		u.m.post(func() { d.presets = list })
	}()
}

// closeTargets keeps what was being typed and closes the window.
func (u *ui) closeTargets() {
	if !u.targets.open {
		return
	}
	u.keepTarget()
	u.targets.add.stop()
	u.targets.open = false
}

// changeTargets writes a change and reads the targets back; the header's
// count follows. What is refused is said.
func (u *ui) changeTargets(change func(*app.TargetBook) error) error {
	err := u.app.ChangeTargets(change)
	var dup *app.DuplicateTargetError
	switch {
	case errors.As(err, &dup):
		u.m.tell(message{key: "targets.duplicateAddress", args: []any{"address", u.anon.shownAddr(dup.Address)}}, kit.StateBad)
	case err != nil:
		u.failed(err)
	default:
		u.readTargets(u.app.Targets())
		u.m.refreshHead()
	}
	return err
}

// readTargets takes the targets as they are now written.
func (u *ui) readTargets(b *app.TargetBook) {
	u.targets.book, u.targets.stale = b, true
}

// checkOf is what the last test of a target gave.
func (u *ui) checkOf(address string) targetCheck {
	if c := u.checks[address]; c != nil {
		return *c
	}
	return targetCheck{}
}

// stateOf is what a target's mark says.
func (u *ui) stateOf(t app.Target) targetState {
	c := u.checkOf(t.Address)
	switch {
	case !t.Enabled:
		return targetOff
	case c.running:
		return targetAsked
	case c.At.IsZero():
		return targetUntested
	case c.Error != "":
		return targetSilent
	}
	return targetAnswers
}

// forgetChecks drops what the tests of these targets gave: they are asked
// another way now, or are another device.
func (u *ui) forgetChecks(addresses ...string) {
	for _, a := range addresses {
		delete(u.checks, a)
	}
	u.targets.stale = true
}

// testTargets asks each of these targets whether it answers, with its own
// identifiers, several at once.
func (u *ui) testTargets(addresses ...string) {
	var todo []string
	if u.checks == nil {
		u.checks = map[string]*targetCheck{}
	}
	for _, a := range addresses {
		c := u.checks[a]
		if c == nil {
			c = &targetCheck{}
			u.checks[a] = c
		}
		if !c.running {
			c.running = true
			todo = append(todo, a)
		}
	}
	if len(todo) == 0 {
		return
	}
	u.tests.total += len(todo)
	u.targets.stale = true
	src := u.app
	go func() {
		slots := make(chan struct{}, targetsAtOnce)
		for _, address := range todo {
			slots <- struct{}{}
			go func() {
				defer func() { <-slots }()
				got := src.CheckTarget(context.Background(), address)
				u.m.post(func() { u.targetChecked(address, got) })
			}()
		}
	}()
}

// targetChecked keeps what a test gave. One alone is said by the target's own
// line and panel; the last of several says how many answered.
func (u *ui) targetChecked(address string, got app.TargetCheck) {
	t := &u.tests
	t.done++
	if got.Error != "" {
		t.silent++
	}
	// A target removed or renamed meanwhile has no result to keep.
	if c := u.checks[address]; c != nil {
		*c = targetCheck{TargetCheck: got}
	}
	u.targets.stale = true
	if t.done < t.total {
		return
	}
	if t.total > 1 {
		state := kit.StateGood
		if t.silent > 0 {
			state = kit.StateWarn
		}
		u.m.tell(message{key: "native.targets.tested", args: []any{"answer", t.total - t.silent, "silent", t.silent}}, state)
	}
	*t = targetTests{}
}

// presetBinding is a preset to bind to a target.
type presetBinding struct{ file, address string }

// bindPresets binds presets one after the other, each with its target's
// identifiers, and says once what came of them; the window stays open, and the
// dashboards appear in the targets' panels. A target that follows one already is not
// given it twice: it would be asked everything twice.
func (u *ui) bindPresets(list ...presetBinding) {
	d := &u.targets
	if len(list) == 0 || d.binding {
		return
	}
	asked := len(list)
	list = slices.DeleteFunc(slices.Clone(list), u.m.follows)
	if len(list) == 0 {
		u.m.tell(message{key: "native.watch.new.followed", args: []any{"count", asked}}, kit.StateValue)
		return
	}
	d.binding = true
	src, address := u.app, u.anon.shownAddr(list[0].address)
	go func() {
		var failed int
		var why error
		for _, b := range list {
			if _, err := src.BindPreset(b.file, b.address); err != nil {
				failed, why = failed+1, cmp.Or(why, err)
			}
		}
		switch {
		case why != nil && len(list) == 1:
			u.m.tell(message{text: why.Error()}, kit.StateBad)
		case why != nil:
			u.m.tell(message{key: "native.targets.notBound", args: []any{"count", failed, "error", why.Error()}}, kit.StateBad)
		case len(list) == 1:
			u.m.tell(message{key: "native.models.bound", args: []any{"address", address}}, kit.StateGood)
		default:
			u.m.tell(message{key: "native.targets.bound", args: []any{"count", len(list)}}, kit.StateGood)
		}
		u.m.post(func() { u.targets.binding = false })
	}()
}

// follows says that a target is watched with a preset already.
func (m *model) follows(b presetBinding) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.sessions, func(s storage.Session) bool {
		return s.Follows() && s.Preset.File == b.file && len(s.Targets) == 1 && s.Targets[0] == b.address
	})
}

// targetRenamed follows a target to its new address, wherever the window
// remembers it.
func (u *ui) targetRenamed(from, to string) {
	d := &u.targets
	u.forgetChecks(from)
	if d.table.Ticked(from) {
		d.table.Tick(to)
		d.table.Untick(from)
	}
	if d.at == from {
		d.at = to
	}
	if d.one.of == from {
		d.one.of = to
	}
	if d.overridesFor == from {
		d.overridesFor = ""
	}
	if i := slices.Index(u.isolated.list, from); i >= 0 {
		u.isolated.list[i] = to
	}
	if u.mayPlan() {
		u.network.topo.referTo(from, to)
	}
}

// removeTargets deletes targets, with what is kept of them; the row under the
// one that was open opens.
func (u *ui) removeTargets(gone ...string) {
	d := &u.targets
	next := d.after(gone)
	if u.changeTargets(func(b *app.TargetBook) error { b.Remove(gone...); return nil }) != nil {
		return
	}
	for _, a := range gone {
		delete(u.checks, a)
		d.table.Untick(a)
	}
	u.isolationKept(d.book)
	d.showing = false
	if slices.Contains(gone, d.at) {
		d.at, d.one.of, d.overridesFor = next, "", ""
	}
}

// after is the target shown under the last of those gone, or over the first of
// them when there is none.
func (d *targetsDialog) after(gone []string) string {
	view := d.table.Rows()
	last, first := -1, -1
	for p, r := range view {
		if r < len(d.rows) && slices.Contains(gone, d.rows[r].Address) {
			if last = p; first < 0 {
				first = p
			}
		}
	}
	switch {
	case last < 0:
		return ""
	case last+1 < len(view):
		return d.rows[view[last+1]].Address
	case first > 0:
		return d.rows[view[first-1]].Address
	}
	return ""
}

// inScope says whether the table shows a target.
func (u *ui) inScope(t app.Target) bool {
	d := &u.targets
	switch d.scope.kind {
	case scopeGroup:
		return d.book.GroupOf(t.Address) == d.scope.id
	case scopeSilent:
		return u.stateOf(t) == targetSilent
	case scopeUntested:
		return u.stateOf(t) == targetUntested
	case scopeOff:
		return !t.Enabled
	case scopeSite:
		return strings.EqualFold(d.book.Place(t.Address).Site, d.scope.id)
	case scopeUnplaced:
		return d.book.Place(t.Address).Empty()
	}
	return true
}

// arrangeTargets works out what the window shows, when something changed: the
// counts on the left, the rows and the columns of the table.
func (u *ui) arrangeTargets() {
	d := &u.targets
	if !d.stale && d.masked == u.anon.on {
		return
	}
	d.stale, d.masked = false, u.anon.on
	d.version++
	c := targetTally{groups: map[string]int{}}
	sites := map[string]int{}
	for _, t := range d.book.List {
		c.groups[d.book.GroupOf(t.Address)]++
		switch u.stateOf(t) {
		case targetOff:
			c.off++
		case targetSilent:
			c.silent++
		case targetUntested:
			c.untested++
		}
		if t.Enabled {
			c.on++
		}
		p := d.book.Place(t.Address)
		if p.Empty() {
			c.unplaced++
		}
		if p.Site != "" {
			// "Siège" and "siège" are one site, under the first name met.
			i, ok := sites[strings.ToLower(p.Site)]
			if !ok {
				i = len(c.sites)
				sites[strings.ToLower(p.Site)] = i
				c.sites = append(c.sites, siteTally{name: p.Site})
			}
			c.sites[i].n++
		}
	}
	slices.SortFunc(c.sites, func(a, b siteTally) int { return kit.NaturalCompare(a.name, b.name) })
	d.tally = c
	// What was looked at may be gone: a group deleted, a site no longer named.
	switch k := d.scope; {
	case k.kind == scopeGroup && !slices.ContainsFunc(d.book.Groups, func(g app.TargetGroup) bool { return g.ID == k.id }),
		k.kind == scopeSite && !slices.ContainsFunc(c.sites, func(s siteTally) bool { return strings.EqualFold(s.name, k.id) }),
		k.kind == scopeUnplaced && !c.placed(len(d.book.List)):
		d.scope = targetScope{}
	}
	d.rows = d.rows[:0:0]
	for _, t := range d.book.List {
		if u.inScope(t) {
			d.rows = append(d.rows, t)
		}
	}
	d.chooseColumns(d.room)
}

// targetColumns is each column's width in dp, in the order they are shown.
var targetColumns = [...]int{colTick: 40, colState: 96, colName: 130, colAddress: 136, colPlace: 150, colAsset: 112, colGroup: 112, colAccess: 128}

// targetColumnIDs is what the width a person gives each is kept under.
var targetColumnIDs = [...]string{colTick: "tick", colState: "state", colName: "name", colAddress: "address", colPlace: "place", colAsset: "asset", colGroup: "group", colAccess: "access"}

// chooseColumns is the columns there is something to say in and room for:
// width is what the table has, in dp. Those that do not fit go, the least
// needed first, rather than a table to scroll across: the panel says it all.
func (d *targetsDialog) chooseColumns(width int) {
	cols := []int{colTick, colState, colName, colAddress}
	if d.tally.placed(len(d.book.List)) {
		cols = append(cols, colPlace)
	}
	if d.book.Assets() {
		cols = append(cols, colAsset)
	}
	if len(d.book.Groups) > 1 {
		cols = append(cols, colGroup)
	}
	cols = append(cols, colAccess)
	// One made narrower leaves room for the others; one made wider takes none
	// of theirs, the table scrolling across then.
	d.fitted = d.table.Widths()
	takes := func(c int) int {
		if w, ok := d.fitted[targetColumnIDs[c]]; ok {
			return min(targetColumns[c], int(w))
		}
		return targetColumns[c]
	}
	total := 0
	for _, c := range cols {
		total += takes(c)
	}
	for _, c := range []int{colGroup, colAccess, colAsset, colPlace} {
		if i := slices.Index(cols, c); width > 0 && total > width && i >= 0 {
			cols, total = slices.Delete(cols, i, i+1), total-takes(c)
		}
	}
	d.room, d.cols = width, cols
	by := slices.Index(cols, d.sortBy)
	d.table.Sort = kit.TableSort{On: true, Col: by, Desc: d.sortEnd}
	if by < 0 {
		d.table.Sort = kit.TableSort{On: true, Col: slices.Index(cols, colAddress)}
	}
	d.version++
}

// saveTargets writes the targets ticked, or else those the table shows, as CSV in the
// order it shows them. Nothing of how they are asked is in it.
func (u *ui) saveTargets() {
	d, anon := &u.targets, &u.anon
	lines := []string{"name,address,enabled,group,site,building,floor,room,rack,unit,asset,notes"}
	for _, row := range d.table.Rows() {
		t := d.rows[row]
		if d.table.Ticks() > 0 && !d.table.Ticked(t.Address) {
			continue
		}
		p := d.book.Place(t.Address)
		cells := []string{t.Label, anon.shownAddr(t.Address), strconv.FormatBool(t.Enabled), u.groupName(t.Address)}
		if anon.on {
			cells[0] = cells[1]
		}
		for _, s := range []string{p.Site, p.Building, p.Floor, p.Room, p.Rack, p.Unit, d.book.Asset(t.Address), p.Notes} {
			cells = append(cells, anon.shownSecret(s))
		}
		lines = append(lines, csvRow(cells...))
	}
	u.saveExport(export{name: "targets-" + fileStamp(time.Now()) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}

// addressOrder is an address as the table sorts it: IPv4, IPv6, then names,
// the port last.
func addressOrder(address string) string {
	host, port := netaddr.SplitTarget(address, 0)
	at := " " + strconv.Itoa(int(port))
	ip, err := netip.ParseAddr(host)
	switch {
	case err != nil:
		return "9 " + strings.ToLower(host) + at
	case ip.Is4():
		return "4 " + host + at
	}
	return "6 " + ip.StringExpanded() + at
}

// escapeTargets steps back one thing at a time: the question, the identifiers
// being edited, the addresses being added, a group being named, a field being
// typed in, the rows ticked, the panel over the table, then the window.
func (u *ui) escapeTargets(gtx C) {
	d := &u.targets
	switch {
	case d.question != nil:
		d.question = nil
	case d.overridesFor != "":
		d.overridesFor = ""
	case d.adding && len(d.book.List) > 0:
		u.stopAdding()
	case d.naming || d.renaming != "":
		d.naming, d.renaming = false, ""
	case d.one.revert(d.book):
		gtx.Execute(key.FocusCmd{Tag: &d.table})
	case d.table.Ticks() > 0:
		d.table.Release()
	case d.over && d.showing:
		d.showing = false
	default:
		u.closeTargets()
	}
}

// updateTargets reads what was done in the window since the last frame.
func (u *ui) updateTargets(gtx C, f frame) {
	d := &u.targets
	if d.question != nil {
		u.updateQuestion(gtx)
		return
	}
	if d.dlg.Dismissed(gtx) {
		u.closeTargets()
		return
	}
	// A field left is written before anything else is read: what comes next
	// may open another target.
	u.updateTargetFields(gtx)
	u.updateTargetMenu(gtx, f)
	if !d.open || d.question != nil {
		return
	}
	u.updateScope(gtx)
	u.updateTargetsHead(gtx, f)
	u.updateTargetTable(gtx)
	switch {
	case d.adding:
		u.updateAdding(gtx, f)
	case d.several():
		u.updateBulk(gtx, f)
	default:
		u.updateDetail(gtx, f)
	}
	if d.back.Clicked(gtx) {
		d.showing = false
	}
	if d.openPane.Clicked(gtx) {
		d.showing = true
	}
	if !d.open {
		return
	}
	u.arrangeTargets()
	u.followTarget()
}

// updateScope reads the left column.
func (u *ui) updateScope(gtx C) {
	d := &u.targets
	look := func(s targetScope) {
		if d.scope != s {
			d.scope, d.stale = s, true
		}
		d.naming, d.renaming = false, ""
	}
	for s, c := range d.lines {
		if c.Clicked(gtx) {
			look(s)
		}
	}
	if d.scopes.Update(gtx, len(d.offered)) && d.scopes.Selected < len(d.offered) {
		look(d.offered[d.scopes.Selected])
	}
	if d.newGroup.Clicked(gtx) {
		d.naming, d.renaming = !d.naming, ""
		d.groupName.SetText("")
		if d.naming {
			gtx.Execute(key.FocusCmd{Tag: &d.groupName})
		}
	}
	own := d.scope.kind == scopeGroup && d.scope.id != "default"
	if d.editGroup.Clicked(gtx) && own {
		d.naming, d.renaming = false, d.scope.id
		for _, g := range d.book.Groups {
			if g.ID == d.scope.id {
				d.groupName.SetText(g.Name)
			}
		}
		d.groupName.SetCaret(d.groupName.Len(), 0)
		gtx.Execute(key.FocusCmd{Tag: &d.groupName})
	}
	if d.dropGroup.Clicked(gtx) && own {
		d.question = &targetQuestion{group: d.scope.id}
	}
	if done, ok := submitted(gtx, &d.groupName), d.groupOK.Clicked(gtx); (done || ok) && (d.naming || d.renaming != "") {
		u.nameGroup()
	}
}

// nameGroup makes the group being named, or gives the one renamed its name.
func (u *ui) nameGroup() {
	d := &u.targets
	name, id := strings.TrimSpace(d.groupName.Text()), d.renaming
	if name == "" {
		return
	}
	err := u.changeTargets(func(b *app.TargetBook) error {
		if id != "" {
			b.RenameGroup(id, name)
			return nil
		}
		var err error
		id, err = b.AddGroup(name, time.Now())
		return err
	})
	if err == nil {
		d.naming, d.renaming = false, ""
		d.scope = targetScope{scopeGroup, id}
	}
}

// updateTargetsHead reads the title bar's buttons.
func (u *ui) updateTargetsHead(gtx C, f frame) {
	d := &u.targets
	if d.csv.Clicked(gtx) {
		u.saveTargets()
	}
	if d.testAll.Clicked(gtx) && f.started {
		var on []string
		for _, t := range d.book.List {
			if t.Enabled {
				on = append(on, t.Address)
			}
		}
		u.testTargets(on...)
	}
	if d.importBtn.Clicked(gtx) {
		u.keepTarget()
		u.startAdding()
		u.openTargetList()
	}
	if d.addBtn.Clicked(gtx) {
		u.keepTarget()
		if d.adding && len(d.book.List) > 0 && !d.over {
			u.stopAdding()
		} else {
			u.startAdding()
			gtx.Execute(key.FocusCmd{Tag: &d.add.text})
		}
	}
}

// updateTargetTable reads the table: what is open follows the row pressed or
// reached with the arrows, and those ticked are what the panel is about.
func (u *ui) updateTargetTable(gtx C) {
	d := &u.targets
	for _, ev := range d.table.Update(gtx) {
		switch ev.Kind {
		case kit.TableClick, kit.TableDouble:
			if d.adding && len(d.book.List) > 0 {
				u.stopAdding()
			}
			if ev.Row >= 0 && ev.Col >= 0 && ev.Col < len(d.cols) && d.cols[ev.Col] != colTick {
				d.showing = true
			}
		case kit.TableMenu:
			u.openTargetMenu(ev.Row)
		case kit.TableSorted:
			d.sortBy, d.sortEnd = d.cols[d.table.Sort.Col], d.table.Sort.Desc
		case kit.TableKey:
			switch ev.Name {
			case key.NameDeleteForward:
				u.askDelete()
			case key.NameReturn, key.NameEnter:
				d.showing = true
			}
		}
	}
	if c := d.table.Cursor(); c >= 0 && c < len(d.rows) && d.rows[c].Address != d.seen {
		d.seen = d.rows[c].Address
		u.openTarget(d.seen)
	}
	// The one left ticked is the one the panel is about.
	if list := d.chosen(); len(list) == 1 {
		u.openTarget(list[0].Address)
	}
}

// openTarget shows a target in the panel, once what was being typed of the one
// before is kept.
func (u *ui) openTarget(address string) {
	d := &u.targets
	if d.at == address {
		return
	}
	u.keepTarget()
	d.at, d.overridesFor, d.one.picking = address, "", false
}

// followTarget makes sure that a target is open when there is one, and that the
// table shows which.
func (u *ui) followTarget() {
	d := &u.targets
	if _, ok := d.find(d.at); !ok {
		d.at = ""
		if view := d.table.Rows(); len(view) > 0 && view[0] < len(d.rows) {
			d.at = d.rows[view[0]].Address
		} else if len(d.rows) > 0 {
			d.at = d.rows[0].Address
		}
	}
	if d.at != "" && d.table.Ticks() == 0 && !d.table.Selected(d.at) {
		d.table.Select(d.at)
		d.seen = d.at
	}
	d.one.load(d.book, d.at)
}

// askDelete asks before deleting what the panel is about.
func (u *ui) askDelete() {
	d := &u.targets
	if !u.may(accounts.Admin) {
		return
	}
	if list := d.chosen(); len(list) > 0 {
		d.question = &targetQuestion{doomed: targetAddresses(list)}
	} else if _, ok := d.find(d.at); ok {
		d.question = &targetQuestion{doomed: []string{d.at}}
	}
}

// updateQuestion reads the answer to the question asked before deleting.
func (u *ui) updateQuestion(gtx C) {
	d := &u.targets
	if d.questionDlg.Dismissed(gtx) || d.no.Clicked(gtx) {
		u.questionAnswered(false)
	} else if d.yes.Clicked(gtx) {
		u.questionAnswered(true)
	}
}

// questionAnswered deletes what was asked about when the answer is yes.
func (u *ui) questionAnswered(yes bool) {
	d := &u.targets
	q := d.question
	d.question = nil
	switch {
	case !yes || q == nil:
	case q.group != "":
		_ = u.changeTargets(func(b *app.TargetBook) error { b.RemoveGroup(q.group); return nil })
	default:
		u.removeTargets(q.doomed...)
	}
}

// submitted reads fields, and says whether Enter was pressed in one of them
// since the last frame.
func submitted(gtx C, eds ...*widget.Editor) bool {
	done := false
	for _, ed := range eds {
		for {
			e, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := e.(widget.SubmitEvent); ok {
				done = true
			}
		}
	}
	return done
}
