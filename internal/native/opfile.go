package native

import (
	"strings"
	"time"

	"gioui.org/layout"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// A walk opened from a file and one saved to a file: this window's own
// (design/network-tools.md, step 2). A file has no device behind it, so what
// is offered on a walk that would send something to its target — a row
// created or destroyed, a refresh — is not offered on it.

// The files a walk is opened from and saved to.
var (
	walkFilter     = app.FileFilter{DisplayName: "SNMP walk", Pattern: "*.snmprec;*.walk;*.snmpwalk;*.txt;*.log"}
	anyFilter      = app.FileFilter{DisplayName: "*", Pattern: "*"}
	snmprecFilter  = app.FileFilter{DisplayName: "snmprec", Pattern: "*.snmprec"}
	fileNameUnsafe = strings.NewReplacer("/", "-", "\\", "-", ":", "-", "[", "", "]", "", "%", "-", "*", "-", "?", "-", "\"", "", "<", "", ">", "", "|", "-", " ", "-")
)

// openWalk asks for a walk's file and shows it as a walk's results.
func (u *ui) openWalk() {
	o := &u.ops
	dialogs := u.files
	if dialogs == nil {
		u.m.tell(message{text: errNoDialogs.Error()}, kit.StateBad)
		return
	}
	if o.busy {
		return
	}
	src, tr, node, loads := u.app, u.tr, o.node, u.mib.loads
	go func() {
		path, err := dialogs.OpenFile(app.FileDialog{Title: tr.T("native.operations.openWalk"), Filters: []app.FileFilter{walkFilter, anyFilter}})
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		if path == "" {
			return
		}
		w, err := src.OpenWalk(path)
		if err != nil {
			u.m.tell(message{key: "native.operations.walkNotOpened", args: []any{"error", err.Error()}}, kit.StateBad)
			return
		}
		shown := resultCards(opWalk, w.Results, src.ResolveOids(oidsOf(w.Results)), nil, tr.Locale())
		shown.file = w.Targets[0]
		shown.readTable(src, node)
		if w.Skipped > 0 {
			u.m.tell(message{key: "native.operations.walkSkipped", args: []any{"count", w.Skipped, "first", w.First}}, kit.StateWarn)
		} else {
			u.m.tell(message{key: "native.operations.walkOpened", args: []any{"file", shown.file, "count", w.Total}}, kit.StateGood)
		}
		u.m.post(func() {
			if o.busy {
				return
			}
			o.shown, o.tab.Selected = shown, opWalk
			shown.loads = loads
			shown.tableView = shown.table != nil && !o.raw
		})
		u.loadRecent()
	}()
}

// readTable gives a file's walk the table n is of, or the one its first
// varbind is in; none when the file holds nothing of it.
func (s *opShown) readTable(src windowSource, n *mib.Node) {
	for _, n := range []*mib.Node{n, nil} {
		s.table = conceptTable(src, n, "", s)
		if s.table != nil && len(s.cards[0].rows) > 0 {
			break
		}
		s.table = nil
	}
}

// tableOfFile shows the table chosen in the tree as the file opened holds it,
// if it does: a file of a whole device holds many, and nothing can be asked
// for one of them.
func (u *ui) tableOfFile(n *mib.Node) {
	o := &u.ops
	s := o.shown
	if s == nil || s.file == "" || (n.MibType != "Table" && n.MibType != "Row") {
		return
	}
	src := u.app
	c := s.cards[0]
	// A copy: the rows are made off the frame.
	of := &opShown{kind: opWalk, cards: []*resultCard{{res: c.res, walk: true, walked: c.walked}}}
	go func() {
		t := conceptTable(src, n, "", of)
		if t == nil || len(of.cards[0].rows) == 0 {
			u.m.tell(message{key: "native.operations.notInFile", args: []any{"name", n.Name, "file", s.file}}, kit.StateWarn)
			return
		}
		u.m.post(func() {
			if o.shown != s {
				return
			}
			s.table, s.tableView = t, true
			c.rows = of.cards[0].rows
			c.ctable = kit.Table{}
			c.version++
		})
	}()
}

// savable says the card's answer can be written as a walk: read from a
// device, since the history keeps what was shown of a string and not its
// octets.
func (c *resultCard) savable() bool {
	return c.walk && !c.plain && len(c.walked) > 0 && c.res.Result.Type != "GetResponse"
}

// saveWalk writes a target's walk as a .snmprec.
func (u *ui) saveWalk(c *resultCard) {
	vbs, _ := varbindsOf(c.res.Result)
	name := cmpOr(c.label, c.res.Target)
	if u.anon.on {
		name = "walk"
	}
	if c.res.Partial != "" {
		name += "-incomplete"
	}
	name = fileNameUnsafe.Replace(name) + "-" + fileStamp(time.Now()) + ".snmprec"
	go func() {
		data, left := app.WalkFile(vbs)
		e := export{name: name, filter: snmprecFilter, data: data}
		if left > 0 {
			e.saved = message{key: "native.operations.walkSavedPart", args: []any{"count", left}}
		}
		u.saveExport(e)
	}()
}

// fileLine says, over a file's walk, that it is one and how to read a table
// out of it.
func (u *ui) fileLine(gtx C) D {
	th, tr := u.th, u.tr
	s := u.ops.shown
	text := tr.T("native.operations.fileHint")
	if s.table != nil {
		text = s.table.info.Name + ". " + text
	}
	return layout.Flex{}.Layout(gtx, layout.Flexed(1, th.Label(12, th.C.Muted, text).Wrapped(3).Layout))
}

// severalIn says the results are lists: a walk's, a GETBULK's, or those of a
// GET of several OIDs.
func severalIn(k int, results []*snmp.BulkResult) bool {
	if multi(k) {
		return true
	}
	for _, r := range results {
		if r == nil {
			continue
		}
		if _, ok := varbindsOf(r.Result); ok {
			return true
		}
	}
	return false
}
