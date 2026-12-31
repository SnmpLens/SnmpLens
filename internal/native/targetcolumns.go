package native

import (
	"encoding/json"
	"image"
	"image/color"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/storage"
)

// The columns of the table of targets, which of them are shown, and what the devices last
// said of themselves, which half of them are.

// The columns, by what they are, in the order they are shown. The first two and the
// address are always there.
const (
	colTick = iota
	colState
	colName
	colAddress
	colKind
	colVendor
	colModel
	colPlace
	colAsset
	colGroup
	colAccess
	colAlerts
	colWatched
	colTook
	colUp
	colSeen
	colFrom
	colAdded
	colChanged
	columnsThere
)

// targetColumns is each column's width in dp.
var targetColumns = [columnsThere]int{colTick: 40, colState: 96, colName: 130, colAddress: 136, colKind: 112, colVendor: 120, colModel: 130,
	colPlace: 150, colAsset: 112, colGroup: 112, colAccess: 128, colAlerts: 80, colWatched: 100, colTook: 132, colUp: 112, colSeen: 128,
	colFrom: 112, colAdded: 100, colChanged: 100}

// targetColumnIDs is what a column's width, and whether it is shown, are kept under.
var targetColumnIDs = [columnsThere]string{colTick: "tick", colState: "state", colName: "name", colAddress: "address", colKind: "kind",
	colVendor: "vendor", colModel: "model", colPlace: "place", colAsset: "asset", colGroup: "group", colAccess: "access", colAlerts: "alerts",
	colWatched: "watched", colTook: "took", colUp: "up", colSeen: "seen", colFrom: "from", colAdded: "added", colChanged: "changed"}

// columnParts are those that may be shown or not, as the panel gathers them.
var columnParts = [][]int{
	{colState, colKind, colVendor, colModel, colAccess, colFrom},
	{colPlace, colAsset, colGroup},
	{colAlerts, colWatched, colTook, colUp, colSeen},
	{colAdded, colChanged},
}

// columnTitle is what a column is called.
func (u *ui) columnTitle(c int) string {
	tr := u.tr
	switch c {
	case colState:
		return tr.T("native.targets.state")
	case colName:
		return tr.T("common.name")
	case colAddress:
		return tr.T("native.targets.address")
	case colKind:
		return tr.T("common.type")
	case colVendor:
		return tr.T("native.sheet.vendor")
	case colModel:
		return tr.T("native.sheet.model")
	case colPlace:
		return tr.T("native.targets.place")
	case colAsset:
		return tr.T("native.targets.asset")
	case colGroup:
		return tr.T("native.targets.group")
	case colAccess:
		return tr.T("profiles.identifiers")
	case colAlerts:
		return tr.T("native.targets.col.alerts")
	case colWatched:
		return tr.T("native.targets.col.watched")
	case colTook:
		return tr.T("native.targets.col.took")
	case colUp:
		return tr.T("native.targets.col.up")
	case colSeen:
		return tr.T("native.targets.col.seen")
	case colFrom:
		return tr.T("native.targets.col.from")
	case colAdded:
		return tr.T("native.targets.col.added")
	case colChanged:
		return tr.T("native.targets.col.changed")
	}
	return ""
}

// columnPick is the panel that says which columns are shown.
type columnPick struct {
	open widget.Clickable
	tip  kit.Tip
	pop  kit.Popover
	// chosen says that the person chose: before that, those there is something to say in
	// and room for are shown.
	chosen bool
	on     [columnsThere]widget.Bool
	usual  widget.Clickable
}

// kept is the choice as the document keeps it, nil for none.
func (p *columnPick) kept() []string {
	if !p.chosen {
		return nil
	}
	out := []string{targetColumnIDs[colAddress]} // a choice of nothing more is one
	for c := range p.on {
		if c != colAddress && p.on[c].Value {
			out = append(out, targetColumnIDs[c])
		}
	}
	return out
}

func (p *columnPick) adopt(kept []string) {
	p.chosen = len(kept) > 0
	for c := range p.on {
		p.on[c].Value = slices.Contains(kept, targetColumnIDs[c])
	}
}

// chooseColumns is the columns shown, in width dp: those chosen, the table scrolling
// across when they are wider than it, or the usual ones, those there is something to say
// in and room for. The least needed go first then: the panel says it all.
func (d *targetsDialog) chooseColumns(width int) {
	d.fitted = d.table.Widths()
	if d.columns.chosen {
		cols := []int{colTick}
		for c := colState; c < columnsThere; c++ {
			if c == colName || c == colAddress || d.columns.on[c].Value {
				cols = append(cols, c)
			}
		}
		d.showColumns(width, cols)
		return
	}
	cols := []int{colTick, colState, colName, colAddress}
	for _, c := range []struct {
		col   int
		there bool
	}{
		{colKind, d.told.kinds}, {colPlace, d.tally.placed(len(d.book.List))}, {colAsset, d.book.Assets()},
		{colGroup, len(d.book.Groups) > 1}, {colAccess, true}, {colAdded, d.told.dates},
	} {
		if c.there {
			cols = append(cols, c.col)
		}
	}
	// One made narrower leaves room for the others; one made wider takes none
	// of theirs, the table scrolling across then.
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
	for _, c := range []int{colAccess, colGroup, colAsset, colKind, colAdded, colPlace} {
		if i := slices.Index(cols, c); width > 0 && total > width && i >= 0 {
			cols, total = slices.Delete(cols, i, i+1), total-takes(c)
		}
	}
	d.showColumns(width, cols)
}

// showColumns shows some columns, the table sorted as it was.
func (d *targetsDialog) showColumns(width int, cols []int) {
	d.room, d.cols = width, cols
	by := slices.Index(cols, d.sortBy)
	d.table.Sort = kit.TableSort{On: true, Col: by, Desc: d.sortEnd}
	if by < 0 {
		d.table.Sort = kit.TableSort{On: true, Col: slices.Index(cols, colAddress)}
	}
}

// updateColumns reads the panel.
func (u *ui) updateColumns(gtx C) {
	d := &u.targets
	p := &d.columns
	if p.pop.IsOpen() {
		p.pop.Update(gtx)
	}
	if p.open.Clicked(gtx) {
		if p.pop.IsOpen() {
			p.pop.Close()
		} else {
			p.pop.Open()
		}
	}
	if !p.pop.IsOpen() {
		return
	}
	if !p.chosen { // what is ticked is what is there
		for c := range p.on {
			if p.on[c].Update(gtx) {
				for i := range p.on {
					p.on[i].Value = i != c && slices.Contains(d.cols, i) || i == c && !slices.Contains(d.cols, i)
				}
				p.chosen, d.stale = true, true
				return
			}
			p.on[c].Value = slices.Contains(d.cols, c)
		}
	}
	for c := range p.on {
		if p.on[c].Update(gtx) {
			d.stale = true
		}
	}
	if p.usual.Clicked(gtx) {
		p.chosen, d.stale = false, true
		d.table.SetWidths(nil)
	}
}

// columnsButton is at the end of the table's headers, and the panel under it.
func (u *ui) columnsButton(gtx C, full image.Point) {
	p := &u.targets.columns
	th, tr := u.th, u.tr
	high, wide := gtx.Dp(columnsCorner), gtx.Dp(columnsCorner)
	at := image.Pt(full.X-wide, 0)
	func() {
		defer op.Offset(at).Push(gtx.Ops).Pop()
		paint.FillShape(gtx.Ops, th.C.Cell, clip.Rect{Max: image.Pt(wide, high)}.Op())
		g := gtx
		g.Constraints = layout.Exact(image.Pt(wide, high))
		layout.Center.Layout(g, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return th.Tip(&p.tip, tr.T("native.targets.columns")).Layout(gtx, th.IconButton(&p.open, "columns-3").Smaller().On(p.pop.IsOpen()).Layout)
		})
	}()
	if !p.pop.IsOpen() {
		return
	}
	rows := []layout.Widget{}
	for i, part := range columnParts {
		if i > 0 {
			rows = append(rows, th.PanelRule)
		}
		rows = append(rows, th.PanelTitle([]string{tr.T("native.targets.identity"), tr.T("native.targets.kept"), tr.T("native.targets.followed"), tr.T("native.targets.dates")}[i]))
		for j := 0; j < len(part); j += 2 {
			cells := []layout.Widget{th.Checkbox(&p.on[part[j]], u.columnTitle(part[j])).Layout, layout.Spacer{}.Layout}
			if j+1 < len(part) {
				cells[1] = th.Checkbox(&p.on[part[j+1]], u.columnTitle(part[j+1])).Layout
			}
			rows = append(rows, kit.PanelPart(func(gtx C) D {
				return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, abreast(10, cells...))
			}))
		}
	}
	if p.chosen {
		rows = append(rows, th.PanelRule, th.Entry(&p.usual, "undo-2", tr.T("native.targets.usualColumns")).Layout)
	}
	under := high + gtx.Dp(2)
	gtx.Constraints = layout.Constraints{Max: full}
	th.Popover(&p.pop, 360).Under(image.Rectangle{Min: at, Max: image.Pt(full.X, high)}).High(max(full.Y-under, gtx.Dp(200))).Layout(gtx, image.Pt(full.X, under), rows...)
}

// columnsCorner is the side of the button at the end of the headers, which the last
// column leaves it.
const columnsCorner = unit.Dp(30)

// targetFacts are what is known of the targets that nobody wrote.
type targetFacts struct {
	said map[string]app.TargetSaid
	// read says that the document was: nothing is written before.
	read, dirty, writing bool
	// simulated are the addresses of this computer's own simulated devices.
	simulated map[string]bool

	// alerts are what the journal says nobody acknowledged, by target; stale asks again.
	alerts        map[string]storage.SourceAlerts
	stale, asking bool
	next          time.Time
	watched       int // the book's version when the table was arranged
}

// targetTold is what the table has something to say of.
type targetTold struct{ kinds, dates bool }

func (u *ui) adoptTargetsSaid(raw string) {
	said := app.ReadTargetsSaid(raw)
	u.m.post(func() {
		maps.Copy(said, u.told.said) // what was asked meanwhile is newer
		u.told.said, u.told.read = said, true
		u.targets.stale = true
		u.keepSaid()
	})
}

// keepAnswer keeps what a target answered.
func (u *ui) keepAnswer(address string, got app.TargetCheck) {
	if got.Error != "" || got.At.IsZero() {
		return
	}
	s := app.TargetSaid{At: got.At.UTC().Truncate(time.Second), Took: max(1, got.Took.Milliseconds()), Kind: got.Kind, Vendor: got.Vendor, Model: got.Model}
	if got.Up > 0 {
		s.Up = got.At.Add(-got.Up).UTC().Truncate(time.Second)
	}
	if u.told.said == nil {
		u.told.said = map[string]app.TargetSaid{}
	}
	u.told.said[address], u.told.dirty = s, true
	u.targets.stale = true
}

// forgetSaid lets go of what other devices said, those that had these addresses.
func (u *ui) forgetSaid(addresses ...string) {
	for _, a := range addresses {
		if _, ok := u.told.said[a]; ok {
			delete(u.told.said, a)
			u.told.dirty = true
		}
	}
	u.keepSaid()
}

// keepSaid writes what the targets said, one write after the other.
func (u *ui) keepSaid() {
	f := &u.told
	if !f.read || !f.dirty || f.writing {
		return
	}
	f.dirty, f.writing = false, true
	src, said := u.app, maps.Clone(f.said)
	go func() {
		there := map[string]bool{}
		for _, t := range src.Targets().List {
			there[t.Address] = true
		}
		maps.DeleteFunc(said, func(a string, _ app.TargetSaid) bool { return !there[a] })
		raw, err := json.Marshal(said)
		if err == nil {
			err = src.StateSave(app.TargetsSaidKey, string(raw))
		}
		if err != nil {
			u.failed(err)
		}
		u.m.post(func() {
			f.writing = false
			u.keepSaid()
		})
	}()
}

// learnTargets asks targets that were just added what they are, without a word: a
// discovery reads their system and no more.
func (u *ui) learnTargets(addresses ...string) {
	if len(addresses) == 0 {
		return
	}
	src, addresses := u.app, slices.Clone(addresses)
	go func() {
		u.askTargets(src, addresses, func(address string, got app.TargetCheck) { u.keepAnswer(address, got) })
		u.m.post(u.keepSaid)
	}()
}

// saidOf is what is known of a target: what it was told by a test, a round of the map or a
// reading of the supervision, whichever is the newest.
func (u *ui) saidOf(address string) app.TargetSaid {
	s := u.told.said[address]
	if m := u.network.topo.seen[address]; m != nil {
		if m.At.After(s.At) {
			s.At = m.At
		}
		// The map reads what LLDP says it is.
		s.Kind = cmpOr(m.Kind, s.Kind)
		s.Vendor = cmpOr(s.Vendor, enterprise.Vendor(m.ObjectID))
	}
	if w := u.watching.book.of[address]; w != nil && w.at.After(s.At) {
		s.At, s.Took = w.at, max(1, w.took.Milliseconds())
	}
	return s
}

// fromText is how a target came.
func (u *ui) fromText(address string) string {
	if u.told.simulated[address] {
		return u.tr.T("native.targets.from.simulator")
	}
	switch u.targets.book.Since(address).From {
	case app.FromHand:
		return u.tr.T("native.targets.from.hand")
	case app.FromDiscovery:
		return u.tr.T("native.targets.from.discovery")
	case app.FromScan:
		return u.tr.T("native.targets.from.scan")
	case app.FromMap:
		return u.tr.T("native.targets.from.map")
	case app.FromPlan:
		return u.tr.T("native.targets.from.plan")
	case app.FromSimulator:
		return u.tr.T("native.targets.from.simulator")
	}
	return ""
}

// whenText is a time in a cell: the hour today, else the day.
func whenText(t, now time.Time) string {
	switch t, now = t.Local(), now.Local(); {
	case t.IsZero():
		return ""
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return t.Format("15:04")
	}
	return dayText(t)
}

// upText is how long a target has been up, to the hour.
func (u *ui) upText(since time.Time) string {
	if since.IsZero() {
		return ""
	}
	d := time.Since(since)
	switch {
	case d >= 48*time.Hour:
		return u.periodText(d.Truncate(24 * time.Hour))
	case d >= time.Hour:
		return u.periodText(d.Truncate(time.Hour))
	}
	return u.periodText(max(d, time.Minute))
}

// factText is the text of the columns nobody writes.
func (u *ui) factText(t app.Target, c int) string {
	s := u.saidOf(t.Address)
	switch c {
	case colKind:
		if s.Kind != "" {
			return u.tr.T(topoKindKey(s.Kind))
		}
	case colVendor:
		return u.anon.shownVendor(s.Vendor)
	case colModel:
		return u.anon.shownSecret(s.Model)
	case colTook:
		if s.Took > 0 {
			return tookText(time.Duration(s.Took) * time.Millisecond)
		}
	case colUp:
		return u.upText(s.Up)
	case colSeen:
		return whenText(s.At, time.Now())
	case colFrom:
		return u.fromText(t.Address)
	case colAdded:
		return whenText(u.targets.book.Since(t.Address).Added, time.Now())
	case colChanged:
		return whenText(u.targets.book.Since(t.Address).Changed, time.Now())
	case colAlerts:
		if n := u.told.alerts[t.Address].Total; n > 0 {
			return strconv.Itoa(n)
		}
	case colWatched:
		if w := u.watching.book.of[t.Address]; w != nil {
			if !w.running {
				return u.tr.T("native.targets.paused")
			}
			return u.tr.T("native.targets.values", "count", w.count)
		}
	}
	return ""
}

// factKey is what those columns are sorted by, where it is not their text.
func (u *ui) factKey(t app.Target, c int) string {
	at := func(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }
	s, since := u.saidOf(t.Address), u.targets.book.Since(t.Address)
	switch c {
	case colTook:
		return strconv.FormatInt(s.Took, 10)
	case colUp:
		return strconv.FormatInt(int64(time.Since(s.Up).Seconds()), 10)
	case colSeen:
		return at(s.At)
	case colAdded:
		return at(since.Added)
	case colChanged:
		return at(since.Changed)
	case colWatched:
		if w := u.watching.book.of[t.Address]; w != nil && w.running {
			return strconv.Itoa(w.count)
		}
		return "0"
	}
	return strings.ToLower(u.factText(t, c))
}

// factCell draws those that are more than a text.
func (u *ui) factCell(gtx C, address string, col int, ink color.NRGBA, text string) D {
	th := u.th
	if col == colKind {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if text == "" {
					return D{}
				}
				return icon.Layout(gtx, topoKindIcon(u.saidOf(address).Kind), 14, th.C.Muted)
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, th.Label(13, ink, text).Layout))
	}
	return th.Label(13, th.C.Warn, text).Bold().Layout(gtx)
}

// readTargetFacts keeps the columns that follow the supervision up to date, while the
// window is open: the alerts are asked of the journal, no more often than the map does.
func (u *ui) readTargetFacts(gtx C) {
	d, f := &u.targets, &u.told
	u.followWatched()
	if v := u.watching.book.version; v != f.watched {
		f.watched, d.stale = v, true
	}
	if !slices.Contains(d.cols, colAlerts) || !f.stale || f.asking || u.away() {
		return
	}
	if gtx.Now.Before(f.next) {
		gtx.Execute(op.InvalidateCmd{At: f.next})
		return
	}
	devices := map[string][]string{}
	for _, t := range d.book.List {
		host, _ := netaddr.SplitTarget(t.Address, 0)
		devices[t.Address] = []string{t.Address, host}
		if m := u.network.topo.seen[t.Address]; m != nil {
			devices[t.Address] = append(devices[t.Address], m.Addresses...)
		}
	}
	f.stale, f.asking = false, true
	src, start := u.app, time.Now()
	go func() {
		got, err := src.DeviceAlerts(devices)
		took := time.Since(start)
		u.m.post(func() {
			f.asking, f.next = false, time.Now().Add(max(alertsPause, 10*took))
			if err == nil {
				f.alerts, d.stale = got, true
			}
		})
	}()
}

// readSimulated looks for the targets that are this computer's simulated devices, those
// added before it was written down included.
func (u *ui) readSimulated() {
	if u.team.now.Joined {
		u.told.simulated = nil
		return
	}
	src := u.app
	go func() {
		got := map[string]bool{}
		for _, d := range src.ListSimulatedDevices() {
			got[app.SimulatedTargetOf(d)] = true
		}
		u.m.post(func() { u.told.simulated, u.targets.stale = got, true })
	}()
}

// toldLines are what the panel says of the target that is open, under the test's line.
func (u *ui) toldLines(address string) []string {
	s, since, tr := u.saidOf(address), u.targets.book.Since(address), u.tr
	what := []string{}
	if s.Kind != "" {
		what = append(what, tr.T(topoKindKey(s.Kind)))
	}
	for _, w := range []string{u.anon.shownVendor(s.Vendor), u.anon.shownSecret(s.Model)} {
		if w != "" {
			what = append(what, w)
		}
	}
	if up := u.upText(s.Up); up != "" {
		what = append(what, tr.T("native.targets.upFor", "time", up))
	}
	var came []string
	from := u.fromText(address)
	switch day := dayText(since.Added); {
	case !since.Added.IsZero() && from != "":
		came = append(came, tr.T("native.targets.addedFrom", "day", day, "from", from))
	case !since.Added.IsZero():
		came = append(came, tr.T("native.targets.addedOn", "day", day))
	case from != "":
		came = append(came, from)
	}
	if !since.Changed.IsZero() {
		came = append(came, tr.T("native.targets.changedOn", "day", dayText(since.Changed)))
	}
	var out []string
	for _, line := range [][]string{what, came} {
		if len(line) > 0 {
			out = append(out, strings.Join(line, " · "))
		}
	}
	return out
}
