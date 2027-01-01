package native

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// The Operations tab (OperationsPanel.svelte): GET, GETNEXT, GETBULK and
// WALK to every enabled target, each with its own identifiers, the OID
// filled from the node chosen in the tree, and what came back target by
// target. SET comes with its confirmation.

// operationSource is what the Operations tab asks of the application.
type operationSource interface {
	RunOperation(app.Operation, *app.OpRun) (app.Ran, error)
	OpenWalk(path string) (app.OpenedWalk, error)
	ResolveOids([]string) map[string]mib.OidInfo
	SetAutoGet(bool) error
	SetAutoFillSet(bool) error
	SkipSetConfirm() error
	RecentHistory(n int) ([]map[string]any, error)
	MibTable(oid string) (*mib.TableInfo, error)
	TablesOf(oids []string) []mib.TableInfo
	MibDecodeIndexes(tableOid string, instances []string) []mib.DecodedIndex
	MibEncodeIndex(tableOid string, values []string) (string, error)
	WriteRow(target string, vars []snmp.SetVar) (*snmp.BulkResult, error)
	CheckRow(vars []snmp.SetVar) error
}

// The operations, in OperationTabs.svelte's order.
const (
	opGet = iota
	opSet
	opGetNext
	opGetBulk
	opWalk
)

// opKinds names them as RunOperation does.
var opKinds = [...]string{app.OpGet, app.OpSet, app.OpGetNext, app.OpGetBulk, app.OpWalk}

// The bounds of the GETBULK inputs.
var (
	maxRepLimit = app.RepetitionsLimit
	nonRepLimit = app.Limit{Min: 0, Max: 10}
)

// What they hold at first.
const usualMaxRep, usualNonRep = "10", "0"

type operations struct {
	hints oidField // what an OID's field proposes

	// renaming is the results' names being asked again after a load.
	renaming bool
	tab      kit.Choice
	oid      [5]widget.Editor
	// filled is what the tree last put in each OID field. A field holding
	// anything else was typed in, and the next node chosen leaves it alone,
	// once, as the webview's userEdited flags do.
	filled   [5]string
	instance widget.Editor
	// inst is the instance the GET field was last given from.
	inst           string
	maxRep, nonRep widget.Editor
	// toEnd sends one GETBULK after another until the subtree ends, which is a walk.
	toEnd widget.Bool
	// walkRep is how many values each request of a walk asks for, empty for what
	// the target's settings say.
	walkRep widget.Editor
	autoGet widget.Bool
	// autoFill is Auto-fill SET: a GET of a writable object fills the SET.
	autoFill widget.Bool
	instTip  kit.Tip
	run      widget.Clickable
	busy     bool
	// bar is the page's two lines and the panels they open.
	bar opBar
	// live is the operation under way, nil for none; cut what may be done of a
	// walk that did not end.
	live *liveOp
	cut  cutBar
	// open asks for a walk's file.
	open widget.Clickable
	// node is the node the fields were last filled from.
	node *mib.Node
	page widget.List
	// shown is what the last operation found, nil before one or while one
	// runs; exports are its export buttons.
	shown   *opShown
	exports opExports
	// menu is a walk row's context menu, for menuCard's row menuRow.
	menu              kit.Menu
	menuCard, menuRow int
	set               setForm
	// The table view: drawn transposed, a cell's menu and the cell it is
	// for, a row being created, one about to be destroyed.
	transposed            bool
	cellMenu              kit.Menu
	cell                  cellAsk
	newRow                *newRowForm
	destroying            *rowWrite
	destroyDlg            kit.Dialog
	destroyYes, destroyNo widget.Clickable
	queries               queryBar
	recent                recentHistory
	// across is what of several devices was last looked at, kept from one result to the
	// next.
	across opAcross
	// picked are the devices of a walk laid side by side, compared how they are, and
	// byIndex puts their rows together by their index whatever they are called.
	picked   []string
	compared devicesCompared
	byIndex  widget.Bool
	// view is how a walk of tables is shown: what was last chosen, kept from one
	// query to the next and in the layout document. zeros has an instance show what
	// is empty or zero too, same a comparison what is the same everywhere, and grouped
	// the varbinds an instance at a time.
	view resultsView
	// writing asks for the new value of one that was read.
	writing              writing
	zeros, same, grouped widget.Bool
}

func (o *operations) init() {
	for i := range o.oid {
		o.oid[i].SingleLine, o.oid[i].Submit = true, true
	}
	for _, ed := range []*widget.Editor{&o.instance, &o.maxRep, &o.nonRep, &o.walkRep} {
		ed.SingleLine = true
	}
	o.instance.Submit = true
	o.walkRep.Filter, o.walkRep.MaxLen = "0123456789", 3
	o.instance.SetText("0")
	o.inst = "0"
	o.maxRep.SetText(usualMaxRep)
	o.nonRep.SetText(usualNonRep)
	o.set.value.SingleLine, o.set.value.Submit = true, true
	o.set.typ = "string"
	o.grouped.Value = true
}

// opShown is what an operation found, as the page shows it.
type opShown struct {
	kind  int
	cards []*resultCard
	// tables are the conceptual tables a walk came through, and table the one
	// looked at, nil for none; alone says that the values in no table are. view is
	// how they are shown.
	tables []*opTable
	table  *opTable
	alone  bool
	view   resultsView
	// cmp is the delta view of the targets that answered, mx a walk's
	// matrix across them: nil where the results allow neither.
	cmp *comparison
	mx  *matrix
	// across is what of several devices is on screen, at whose answer when it is one's,
	// and each the lines there are when it is every device's.
	across opAcross
	at     int
	each   eachView
	// picked are the devices ticked, by their address.
	picked []string
	// loads is the MIB load the names were asked after: a later one names
	// them again, as the webview's results ask ResolveOids on every load.
	loads int
	// op is what was sent, and node the node its table was found from, for
	// refresh to send it again; file is the file a walk was opened from,
	// which has no device to ask anything of.
	op   app.Operation
	node *mib.Node
	// ran is what it found, for a walk that was cut to be gone on with.
	ran     app.Ran
	refresh opRefresh
	file    string
}

// resultCard is one target's answer.
type resultCard struct {
	res *snmp.BulkResult
	// kind is the operation it answers.
	kind int
	// label is the target as the list names it.
	label string
	// A GET's: the name the MIBs give the OID, and the value as shown;
	// short says the MIBs name it short of an object, where the MIB finder
	// is offered.
	name, value string
	short       bool
	copyOID     widget.Clickable
	copyValue   widget.Clickable
	findOID     widget.Clickable
	findTip     kit.Tip
	ask         widget.Clickable
	askTip      kit.Tip
	// finds are a walk's rows' finder buttons, by OID; version changes when
	// the rows are named again, so the table sorts them again.
	finds   map[string]*widget.Clickable
	version int
	// changed are the OIDs whose value the last refresh found other than
	// the one before; missed is why it got no answer, what is shown being
	// the one before.
	changed map[string]bool
	missed  string
	save    widget.Clickable
	// Its varbinds, in a table when they are a walk's, a GETBULK's or several OIDs'.
	walked []walkRow
	walk   bool
	// longName and longOID are the longest of each, in characters.
	longName, longOID int
	table             kit.Table
	// plain says the card is drawn outside the Operations tab, as the
	// varbinds alone: the conceptual table is that tab's.
	plain bool
	// The walk as the conceptual tables it came through, by their OID, rows being
	// those of the one looked at, and alone the varbinds in none.
	pivots map[string][]conceptRow
	rows   []conceptRow
	alone  []int
	ctable kit.Table
	inst   instanceView
	raws   rawView
}

// walkRow is a varbind as the walk's table shows it.
type walkRow struct {
	oid, name, typ, value, raw string
	// sent is the octets value was read from, in hexadecimal, "" when they are
	// value itself.
	sent string
	// vendor says the name is the OID's enterprise, which no loaded MIB
	// names below enterprises; short that the MIBs name it short of an
	// object (namedShortOfAnObject).
	vendor, short bool
	// power is what its MIB counts it in, -1 for tenths.
	power int8
}

// full is the value with what the device sent after it, when it is octets that say
// nothing of themselves: a date is no more than its date in a row, and both where
// one value is looked at.
func (r walkRow) full() string {
	if r.sent == "" {
		return r.value
	}
	return r.value + " (" + r.sent + ")"
}

// withInstance is the OID a GET of n asks for: a scalar's instance .0, a
// column's first, anything else as it is.
func withInstance(n *mib.Node, inst string) string {
	switch n.MibType {
	case "Scalar":
		return n.Oid + ".0"
	case "Column":
		return n.Oid + "." + inst
	}
	return n.Oid
}

// fill puts v in field k, as what the tree put there.
func (o *operations) fill(k int, v string) {
	o.oid[k].SetText(v)
	o.filled[k] = v
}

// follow fills the fields from the node chosen in the tree, as the
// webview's selectedNode block does: GET and GETNEXT with its instance, the
// walks with the node itself, a table's or a row's choice the walk; a field
// typed in since the last node is left alone, once. With Auto GET, a scalar
// or a column is read at once.
func (u *ui) follow(n *mib.Node) {
	o := &u.ops
	if n == nil || n == o.node || n.MibType == moduleKind {
		return
	}
	back := u.mib.wentBack(n) // nobody chose it: nothing is sent for it
	u.mib.back = nil
	o.node = n
	if n.MibType == "Column" {
		o.instance.SetText("0")
		o.inst = "0"
	}
	if n.MibType == "Table" || n.MibType == "Row" {
		o.tab.Selected = opWalk
		u.tableOfFile(n)
	}
	with := withInstance(n, o.inst)
	for k, v := range [5]string{with, with, with, n.Oid, n.Oid} {
		if k == opGet && o.several() {
			// Put together by hand: a click in the tree does not undo it.
			continue
		}
		if o.oid[k].Text() == o.filled[k] {
			o.fill(k, v)
		} else {
			o.filled[k] = o.oid[k].Text()
		}
	}
	// The SET goes as the MIB's syntax, and starts on the enumeration's
	// first value, as the webview's selection block sets them.
	o.set.typ, o.set.of = cmpOr(n.Syntax, "string"), n
	if len(n.EnumValues) > 0 {
		if object, err := u.app.DescribeObject(n.Oid); err == nil && object.Writing.Bits {
			bare := *n
			bare.EnumValues = nil
			o.set.of = &bare
		}
	}
	o.set.to(o.set.of, firstEnumValue(o.set.of))
	if o.autoGet.Value && !back && !o.busy && !o.several() && (n.MibType == "Scalar" || n.MibType == "Column") {
		u.runOperation(opGet, "")
	}
}

// operate is a node's menu asking for operation k on it: the node chosen,
// the Operations tab open on k with the node's OID.
func (u *ui) operate(n *mib.Node, k int) {
	// The node the tree chooses is the one followed, or the next frame would
	// find another and fill the fields again.
	n = u.mib.inView(n)
	u.mib.choose(n, false)
	u.tab.Selected = indexOf(tabOperations)
	u.follow(n)
	o := &u.ops
	o.tab.Selected = k
	if k == opGet || k == opSet || k == opGetNext {
		o.fill(k, withInstance(n, o.inst))
	} else {
		o.fill(k, n.Oid)
	}
}

// several says the GET asks for more than one OID.
func (o *operations) several() bool { return len(app.SplitOIDs(o.oid[opGet].Text())) > 1 }

// addToGet adds an OID to the GET's, which reads them all in one request.
func (u *ui) addToGet(oid, name string) {
	o := &u.ops
	oids := app.SplitOIDs(o.oid[opGet].Text() + " " + strings.TrimPrefix(oid, "."))
	o.fill(opGet, strings.Join(oids, ", "))
	u.tab.Selected, o.tab.Selected = indexOf(tabOperations), opGet
	u.m.tell(message{key: "native.operations.added", args: []any{"name", name, "count", len(oids)}}, kit.StateValue)
}

// useOID loads a walk's OID into GET, as a click on its row does in the
// webview: the instance taken from it when it is the chosen column's.
func (u *ui) useOID(oid string) {
	o := &u.ops
	// Into GET and SET both; typed in, as far as the next node is
	// concerned: they are kept once.
	for _, k := range []int{opGet, opSet} {
		o.oid[k].SetText(oid)
		o.filled[k] = ""
	}
	if n := o.node; n != nil && n.MibType == "Column" {
		if inst, ok := strings.CutPrefix(strings.TrimPrefix(oid, "."), n.Oid+"."); ok {
			o.instance.SetText(inst)
			o.inst = inst
		}
	}
	o.tab.Selected = opGet
	u.m.tell(message{key: "operations.oidLoaded", args: []any{"oid", oid}}, kit.StateValue)
}

// instanceChanged gives the GET field the column's instance as it is typed.
func (u *ui) instanceChanged() {
	o := &u.ops
	inst := o.instance.Text()
	if inst == o.inst {
		return
	}
	o.inst = inst
	if n := o.node; n != nil && n.MibType == "Column" {
		if !o.several() {
			o.fill(opGet, n.Oid+"."+inst)
		}
		o.fill(opSet, n.Oid+"."+inst)
	}
}

// runOperation sends operation k to its targets. version is the
// one the header shows, for the GETBULK the form refuses in v1 before Go
// does.
func (u *ui) runOperation(k int, version string) {
	o := &u.ops
	if o.busy || !u.inFigures(k) {
		return
	}
	if k == opGetBulk && o.toEnd.Value {
		k = opWalk
		u.send(k, app.Operation{Kind: opKinds[k], Targets: u.isolated.list, OID: strings.TrimSpace(o.oid[opGetBulk].Text()), MaxRepetitions: valueOf(&o.maxRep)})
		return
	}
	u.send(k, u.operation(k))
}

// operation is what the form of operation k asks for.
func (u *ui) operation(k int) app.Operation {
	o := &u.ops
	op := app.Operation{Kind: opKinds[k], Targets: u.isolated.list, OID: strings.TrimSpace(o.oid[k].Text())}
	switch k {
	case opGetBulk:
		op.MaxRepetitions, _ = number(&o.maxRep, maxRepLimit)
		op.NonRepeaters, _ = number(&o.nonRep, nonRepLimit)
	case opWalk:
		op.MaxRepetitions = valueOf(&o.walkRep)
	case opSet:
		v := u.written()
		op.Value, op.ValueType, op.Reading, op.Octets = v.text, o.set.typ, v.reading, v.octets
	}
	return op
}

// send runs op, says how it went and shows what it found. A GET of a
// writable object fills the SET form with what it read, with Auto-fill SET.
func (u *ui) send(k int, op app.Operation) {
	o := &u.ops
	was := o.shown
	if was != nil && was.refresh.run != nil {
		// Read again for whoever looks at it, who has asked for something else.
		was.refresh.run.Stop("")
	}
	o.busy, o.shown = true, nil
	o.bar.pop.Close()
	o.set.value.help.close()
	o.hints.shut()
	live := &liveOp{run: app.NewOpRun(), kind: k, oid: op.OID, resumes: op.Resume != nil, stops: map[string]*liveStop{}}
	o.live = live
	done := make(chan struct{})
	go u.watch(live, done)
	src, locale := u.app, u.tr.Locale()
	node := o.node
	loads := u.mib.loads
	fill := k == opGet && o.autoFill.Value && canWrite(node)
	go func() {
		defer close(done)
		ran, err := src.RunOperation(op, live.run)
		var shown *opShown
		if live.resumes {
			shown = was
		}
		if err == nil {
			shown = shownOf(src, k, op, node, ran, locale)
		}
		msg, state := u.opMessage(k, ran, err)
		gone := len(op.Targets) > 0 && errors.Is(err, app.ErrNoTargets)
		value, filled := "", false
		var octets []byte
		if fill && err == nil {
			var said string
			if value, said, octets, filled = autoFilled(node, ran.Results, src.ResolveOid, locale); filled {
				if object, err := src.DescribeObject(op.OID); err == nil && octets == nil && said == value {
					said = strings.TrimSpace(rawShown(object, value, locale) + " " + object.Writing.Measure().Unit)
				}
				msg = message{key: "operations.getAutoFilled", args: []any{"value", said}}
			}
		}
		if !gone {
			u.m.tell(msg, state)
		}
		u.m.post(func() {
			o.busy, o.live, o.shown = false, nil, shown
			if gone {
				u.isolationGone(u.isolatedNames())
			}
			if shown != nil && err == nil {
				shown.loads = loads
				shown.view = o.view
				shown.at = shown.firstThatAnswered()
				shown.picked = o.picked
				shown.lookAcross(o.across)
				shown.lookAs(was)
				u.th.Tell(u.resultTold(shown))
			}
			if filled && o.node == node {
				o.set.to(o.set.of, value)
				u.fill(&o.set.value, u.setObject(), op.OID, value, octets)
			}
		})
		go func() { // the history is written meanwhile, and what was found is there already
			if live.run.Lost() {
				u.m.post(func() {
					if shown != nil {
						shown.ran.Entry = ""
					}
				})
			}
			u.loadRecent()
		}()
	}()
}

// renameResults asks the names of the results' OIDs again once the MIBs
// were loaded since they were last asked.
func (u *ui) renameResults() {
	o := &u.ops
	shown := o.shown
	if shown == nil || o.renaming || shown.loads == u.mib.loads || u.mib.loading {
		return
	}
	o.renaming = true
	loads, src, locale := u.mib.loads, u.app, u.tr.Locale()
	results := make([]*snmp.BulkResult, 0, len(shown.cards))
	for _, c := range shown.cards {
		results = append(results, c.res)
	}
	go func() {
		info := src.ResolveOids(oidsOf(results))
		u.m.post(func() {
			o.renaming = false
			if o.shown != shown {
				return
			}
			shown.rename(info, locale)
			shown.loads = loads
		})
	}()
}

// opMessage is what the webview says once an operation is done.
func (u *ui) opMessage(k int, ran app.Ran, err error) (message, kit.State) {
	switch {
	case errors.Is(err, app.ErrNoTargets):
		return message{key: "operations.enterTarget"}, kit.StateBad
	case errors.Is(err, app.ErrBulkInV1):
		return message{key: "operations.getBulkV1Warning"}, kit.StateBad
	case err != nil:
		args := []any{"error", u.reason(err)}
		switch k {
		case opSet:
			return message{key: "operations.setFailed", args: args}, kit.StateBad
		case opGetNext:
			return message{key: "operations.getNextFailed", args: args}, kit.StateBad
		case opGetBulk:
			return message{key: "operations.getBulkFailed", args: args}, kit.StateBad
		case opWalk:
			return message{key: "operations.walkFailed", args: args}, kit.StateBad
		}
		return message{key: "operations.getFailed", args: args}, kit.StateBad
	}
	count := []any{"count", len(ran.Targets)}
	stopped := func(r *snmp.BulkResult) bool { return r != nil && r.Error == snmp.Stopped }
	switch {
	case ran.Cut():
		return message{key: "native.operations.walkCut", args: []any{"count", ran.Total}}, kit.StateWarn
	case len(ran.Results) > 0 && !slices.ContainsFunc(ran.Results, func(r *snmp.BulkResult) bool { return !stopped(r) }):
		if k == opSet {
			return message{key: "native.operations.setStopped"}, kit.StateWarn
		}
		return message{key: "native.operations.stopped"}, kit.StateWarn
	}
	switch k {
	case opSet:
		// Said whatever each target answered, as the webview says it: a
		// refusal is on the target's card.
		return message{key: "operations.setCompleted", args: count}, kit.StateGood
	case opGetNext:
		return message{key: "operations.getNextCompleted", args: count}, kit.StateGood
	case opGetBulk:
		return message{key: "operations.getBulkCompleted", args: []any{"count", ran.Total}}, kit.StateGood
	case opWalk:
		return message{key: "operations.walkCompleted", args: append(count, "total", ran.Total)}, kit.StateGood
	}
	return message{key: "operations.getCompleted", args: count}, kit.StateGood
}

// varbindsOf is a walk's or a GETBULK's varbinds, nil for anything else.
func varbindsOf(r *snmp.Result) ([]*snmp.Result, bool) {
	if r == nil {
		return nil, false
	}
	vbs, ok := r.Value.([]*snmp.Result)
	return vbs, ok
}

// oidsOf is every OID the results name, to be named once.
func oidsOf(results []*snmp.BulkResult) []string {
	seen := map[string]bool{}
	var out []string
	add := func(oid string) {
		if oid != "" && !seen[oid] {
			seen[oid] = true
			out = append(out, oid)
		}
	}
	for _, r := range results {
		if r == nil || r.Result == nil {
			continue
		}
		if vbs, ok := varbindsOf(r.Result); ok {
			for _, vb := range vbs {
				add(vb.Oid)
			}
			continue
		}
		add(r.Result.Oid)
	}
	return out
}

// targetLabels is each target's label, as displayTarget names a target.
func targetLabels(b *app.TargetBook) map[string]string {
	out := map[string]string{}
	if b == nil {
		return out
	}
	for _, t := range b.List {
		if t.Label != "" {
			out[t.Address] = t.Label
		}
	}
	return out
}

// nameOf is what the results call an OID: the vendor its enterprise number
// was assigned to when no loaded MIB names it, else the MIB's name.
func nameOf(info mib.OidInfo) (string, bool) {
	if info.Vendor != "" {
		return info.Vendor, true
	}
	return info.Name, false
}

// resultCards is what the page draws of the results: the values formatted
// once, as the window's language writes them.
func resultCards(k int, results []*snmp.BulkResult, info map[string]mib.OidInfo, labels map[string]string, locale string) *opShown {
	shown := &opShown{kind: k}
	for _, r := range results {
		if r == nil {
			continue
		}
		c := &resultCard{res: r, kind: k, label: r.Target}
		if l := labels[r.Target]; l != "" {
			c.label = l
		}
		c.walk = c.named(info, locale)
		shown.cards = append(shown.cards, c)
	}
	if !multi(k) { // the devices of a walk are ticked, and compared as they are looked at
		shown.cmp = buildComparison(results, info, labels, locale)
		shown.mx = buildMatrix(k, results, info, labels, locale)
	}
	return shown
}

// named fills what the card shows of its answer from the names the MIBs
// give its OIDs, and says whether it is a walk's.
func (c *resultCard) named(info map[string]mib.OidInfo, locale string) bool {
	r := c.res
	switch vbs, ok := varbindsOf(r.Result); {
	case r.Error != "" || r.Result == nil:
	case ok:
		// Made anew: a goroutine may be reading the ones there were.
		c.walked, c.longName, c.longOID = make([]walkRow, 0, len(vbs)), 0, 0
		for _, vb := range vbs {
			w := walkRowOf(vb, info, locale)
			c.walked = append(c.walked, w)
			c.longName = max(c.longName, utf8.RuneCountInString(w.name))
			c.longOID = max(c.longOID, utf8.RuneCountInString(w.oid))
		}
		return true
	default:
		w := walkRowOf(r.Result, info, locale)
		c.name, c.short, c.value = w.name, w.short, w.full()
		c.walked = []walkRow{w}
	}
	return false
}

// octetsAt are those of the value at that OID, nil when it is none or they are not known.
func (c *resultCard) octetsAt(oid string) []byte {
	vbs, several := varbindsOf(c.res.Result)
	if !several {
		vbs = []*snmp.Result{c.res.Result}
	}
	for _, vb := range vbs {
		if vb != nil && strings.TrimPrefix(vb.Oid, ".") == oid {
			b, _ := vb.Octets()
			return b
		}
	}
	return nil
}

// walkRowOf is a varbind as the results write it.
func walkRowOf(vb *snmp.Result, info map[string]mib.OidInfo, locale string) walkRow {
	i, known := info[vb.Oid]
	name, vendor := nameOf(i)
	value, sent := readText(vb, i, locale)
	return walkRow{oid: vb.Oid, name: name, vendor: vendor, short: namedShortOfAnObject(i, known),
		typ: vb.Type, value: value, raw: rawText(vb.Value), sent: sent, power: int8(i.Writing.Measure().Power)}
}

// rename names the cards' OIDs again after a load: what the finder fetched
// names a row it could not name before, and the button goes with it.
func (s *opShown) rename(info map[string]mib.OidInfo, locale string) {
	for _, c := range s.cards {
		c.named(info, locale)
		c.version++
	}
}

// rawText is a value as String(value) writes it: what a copy takes.
func rawText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return "null"
	}
	return fmt.Sprint(v)
}

// model is a walk's table: the name the MIBs give each OID, the OID, its
// type and its value, searched, sorted and copied as shown.
func (c *resultCard) model(u *ui) kit.TableModel {
	tr := u.tr
	return kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("common.name"), Width: max(170, fitted(u.th, "", c.longName)), Mono: true},
			{Title: tr.T("common.oid"), Width: fitted(u.th, tr.T("common.oid"), c.longOID), Mono: true},
			{Title: tr.T("common.type"), Width: 110},
			{Title: tr.T("common.value"), Width: 220, Grow: 1, Mono: true},
		},
		Rows:    len(c.walked),
		Version: c.version,
		Key:     func(i int) any { return i },
		Text: func(i, col int) string {
			r := c.walked[i]
			return [4]string{r.name, r.oid, r.typ, r.full()}[col]
		},
		SortKey: func(i, col int) string {
			if col == 3 {
				return c.walked[i].raw
			}
			r := c.walked[i]
			return [4]string{r.name, r.oid, r.typ, r.full()}[col]
		},
	}
}

// bulkFields reads the GETBULK inputs: whether both are within bounds.
func (o *operations) bulkFields() bool {
	_, a := number(&o.maxRep, maxRepLimit)
	_, b := number(&o.nonRep, nonRepLimit)
	return a && (b || o.toEnd.Value)
}

// valueOf is the repetitions a field asks for, 0 for one left empty.
func valueOf(ed *widget.Editor) int {
	n, _ := optional(ed, maxRepLimit)
	return n
}

// count is n as the results count it.
func count(n int) string { return strconv.Itoa(n) }
