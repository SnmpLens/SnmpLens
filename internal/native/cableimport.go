package native

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// The IDs and the types of the cables are taken from the list whoever laid them has: three
// hundred of them are not typed one by one. What becomes of each line is shown before
// anything is written, and what the map's links are exported as is such a list (linkTable).

type cableImport struct {
	open widget.Clickable // the button that opens it

	shown   bool
	dlg     kit.Dialog
	text    widget.Editor
	file    widget.Clickable
	opening bool
	ok, no  widget.Clickable
	page    widget.List
	table   kit.Table

	// was is what the lines were read from, and of which drawing of the map.
	was      string
	drawings int
	lines    []cableLine
	leftOver int
	unread   []string
	version  int
}

func (i *cableImport) escape() { i.shown = false }

// modal says that a dialog of the maps is open over them, and escape closes it.
func (p *topoPage) modal() bool { return p.plan.modal() || p.cables.bringing.shown }

func (p *topoPage) escape() {
	p.plan.escape()
	p.cables.bringing.escape()
}

// cableFate is what becomes of a line of the list.
type cableFate int

const (
	cableUnknown cableFate = iota // no device of this name
	cableSeveral                  // more than one
	cableTwice                    // a line above says something else of the same cable
	cableReplaces
	cableLater // the port of a target, on which no link is known yet
	cableNew
	cableSame
)

// cableLine is a line of the list: a port, and what is said of the cable in it.
type cableLine struct {
	device, port string
	say          app.CableNote
	fate         cableFate
	ends         []app.CableEnd
	was          app.CableNote
	link         *topology.Link
}

// kept says that the line is written.
func (l *cableLine) kept() bool { return l.fate >= cableReplaces && l.fate != cableSame }

// cableColumns are the columns of a list of cables, in the order they are in when nothing
// names them, by the names people give them beside the window's own. The first of each is
// the one of an export; the last two are of the other end, which is looked for when the
// first is not known.
var cableColumns = []struct {
	word  message
	names []string
}{
	{message{key: "native.incidents.col.device"}, []string{"from", "device", "name", "hostname", "switch", "address", "ip"}},
	{message{key: "native.plan.col.port"}, []string{"from_port", "port", "interface"}},
	{message{key: "native.cable.id"}, []string{"cable_id", "cable id", "id", "label", "cable", "identifiant", "étiquette", "repère", "câble", "kennung", "kabel", "etiqueta"}},
	{message{key: "native.cable.type"}, []string{"cable_type", "cable type", "type", "category"}},
	{message{}, []string{"to"}},
	{message{}, []string{"to_port"}},
}

// readCableList reads a list of cables, one a line, whose first line may name its columns.
// left is how many lines say nothing that can be used, and unread the columns whose name
// says nothing here, when the ID or the type is in none of the others.
func (u *ui) readCableList(text string) (lines []cableLine, left int, unread []string) {
	rows, left := readSheet(text)
	columns := []int{0, 1, 2, 3}
	if len(rows) > 0 {
		if named, ok := u.cableHeader(rows[0]); ok {
			if !slices.Contains(named, 2) || !slices.Contains(named, 3) {
				for i, cell := range rows[0] {
					if cell = strings.TrimSpace(cell); named[i] < 0 && cell != "" {
						unread = append(unread, cell)
					}
				}
			}
			columns, rows = named, rows[1:]
		}
	}
	find := u.cableFinder()
	for _, row := range rows {
		cell := func(column int) string {
			if i := slices.Index(columns, column); i >= 0 && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		l := cableLine{device: cell(0), port: cell(1), say: app.CableNote{ID: cell(2), Type: cell(3)}.Tidy()}
		if l.device == "" || l.port == "" || l.say == (app.CableNote{}) || len(lines) == app.MaxCables {
			left++
			continue
		}
		if find(&l); l.fate == cableUnknown && cell(4) != "" && cell(5) != "" {
			o := l
			o.device, o.port = cell(4), cell(5)
			if find(&o); o.fate != cableUnknown {
				l = o
			}
		}
		lines = append(lines, l)
	}
	u.settleCables(lines)
	return lines, left, unread
}

// cableHeader is the columns a line names, when it is one that does: a device and a port
// are among them.
func (u *ui) cableHeader(row []string) (columns []int, ok bool) {
	columns = make([]int, len(row))
	for i := range columns {
		columns[i] = -1
	}
	// The surest names first: an export has a "type" beside its "cable_type".
	for c, column := range cableColumns {
		names := column.names
		if column.word.key != "" {
			names = append(slices.Clone(names), strings.ToLower(u.say(column.word)))
		}
	names:
		for _, name := range names {
			for i, cell := range row {
				if columns[i] < 0 && strings.ToLower(strings.TrimSpace(cell)) == name {
					columns[i] = c
					break names
				}
			}
		}
	}
	return columns, slices.Contains(columns, 0) && slices.Contains(columns, 1)
}

// cableFinder finds the cable of a line: its device by the name the map or the list of
// targets gives it, or by an address, then the link on its port.
func (u *ui) cableFinder() func(*cableLine) {
	p := &u.network.topo
	whole := p.entire                // a map may be a part of another
	devices := map[string][]string{} // the targets of a name, by their addresses
	nodes := map[string][]string{}   // the devices of the map
	add := func(to map[string][]string, name, what string) {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" && !slices.Contains(to[name], what) {
			to[name] = append(to[name], what)
		}
	}
	if book := u.network.book; book != nil {
		for _, t := range book.List {
			add(devices, t.Address, t.Address)
			add(devices, t.Label, t.Address)
		}
	}
	for i := range whole.Nodes {
		n := &whole.Nodes[i]
		add(nodes, n.Name, n.ID)
		add(nodes, p.nameOf(n, &realNames), n.ID)
		add(nodes, n.Address, n.ID)
		for _, a := range append(slices.Clone(p.asked[n.ID]), p.addresses[n.ID]...) {
			add(nodes, a, n.ID)
		}
	}
	type port struct{ node, port string }
	links := map[port]*topology.Link{}
	for i := range whole.Links {
		if l := &whole.Links[i]; p.noted(*l) {
			for _, end := range []port{{l.A, l.APort}, {l.B, l.BPort}} {
				if at := (port{end.node, topology.PortKey(end.port)}); end.port != "" && links[at] == nil {
					links[at] = l
				}
			}
		}
	}
	return func(l *cableLine) {
		name := strings.ToLower(l.device)
		at, of := nodes[name], devices[name]
		switch {
		case len(at)+len(of) == 0:
			l.fate = cableUnknown
			return
		case len(at) > 1 || len(at) == 0 && len(of) > 1:
			l.fate = cableSeveral
			return
		}
		if len(at) == 1 {
			if l.link = links[port{at[0], topology.PortKey(l.port)}]; l.link != nil {
				l.ends = p.cableEnds(*l.link)
			} else if asked := p.asked[at[0]]; len(asked) > 0 {
				of = asked[:1]
			}
		}
		if l.link == nil {
			if len(of) != 1 {
				l.fate = cableUnknown // a neighbour nobody asks, and no link on this port
				return
			}
			l.ends = []app.CableEnd{{Address: of[0], Port: l.port}}
		}
		l.fate = cableNew
	}
}

// settleCables says what becomes of the lines whose cable was found, one after the other. A
// list that does not give one of the two takes nothing away.
func (u *ui) settleCables(lines []cableLine) {
	notes := u.network.topo.doc.Cables
	above := map[app.CableEnd]app.CableNote{}
	for i := range lines {
		l := &lines[i]
		if l.fate != cableNew {
			continue
		}
		l.was = notes.Of(l.ends...)
		l.say.ID, l.say.Type = cmp.Or(l.say.ID, l.was.ID), cmp.Or(l.say.Type, l.was.Type)
		at := app.CableEnd{Address: l.ends[0].Address, Port: topology.PortKey(l.ends[0].Port)}
		said, twice := above[at]
		switch {
		case twice && said != l.say:
			l.fate = cableTwice
		case twice || l.say == l.was:
			l.fate = cableSame
		case l.was != (app.CableNote{}):
			l.fate = cableReplaces
		case l.link == nil:
			l.fate = cableLater
		}
		if !twice {
			above[at] = l.say
		}
	}
	slices.SortStableFunc(lines, func(a, b cableLine) int { return int(a.fate - b.fate) })
}

func (u *ui) openCableImport() {
	i := &u.network.topo.cables.bringing
	*i = cableImport{shown: true}
	i.page.Axis = layout.Vertical
}

func (u *ui) cableImportUpdate(gtx C) {
	p := &u.network.topo
	if p.cables.bringing.open.Clicked(gtx) && u.mayCables() && !p.planned() {
		u.openCableImport()
	}
}

// cableImportDialog is the list to be read, what becomes of each of its lines, and what
// writes them.
func (u *ui) cableImportDialog(gtx C) {
	p := &u.network.topo
	i := &p.cables.bringing
	th, tr := u.th, u.tr
	c := th.C
	if i.no.Clicked(gtx) || i.dlg.Dismissed(gtx) || p.planned() || !u.mayCables() {
		i.shown = false
		return
	}
	if i.file.Clicked(gtx) && u.files != nil && !i.opening {
		u.openTable(&i.opening, &i.text)
	}
	if text := i.text.Text(); text != i.was || p.drawings != i.drawings {
		i.was, i.drawings = text, p.drawings
		i.lines, i.leftOver, i.unread = u.readCableList(text)
		i.version++
	}
	count := 0
	for k := range i.lines {
		if i.lines[k].kept() {
			count++
		}
	}
	if i.ok.Clicked(gtx) && count > 0 {
		i.shown = false
		u.m.tell(message{key: "native.cable.brought", args: []any{"count", u.bringCables(i.lines)}}, kit.StateGood)
		return
	}
	u.anon.anonMask(&i.text)
	parts := []layout.Widget{
		th.Label(13, c.Muted, tr.T("native.cable.listHint")).Wrapped(6).Layout,
		func(gtx C) D {
			gtx.Constraints.Max.Y = gtx.Dp(140)
			return th.Field(&i.text, "sw-lyon-01; Gi1/0/24; LY-F-0024; OM4").Code().Rows(5).Layout(gtx)
		},
		func(gtx C) D {
			said := ""
			if i.was != "" {
				said = tr.T("native.cable.read", "count", len(i.lines))
				if i.leftOver > 0 {
					said += " · " + tr.T("native.plan.new.left", "count", i.leftOver)
				}
			}
			parts := []func(C) D{th.Button(&i.file, kit.Secondary, tr.T("native.targets.openFile")).WithIcon("folder-open").Smaller().Off(i.opening).Layout,
				th.Label(13, c.TextLight, said).Layout}
			if len(i.unread) > 0 {
				parts = append(parts, th.Label(13, c.Warn, tr.T("native.cable.unread", "names", strings.Join(i.unread, ", "))).Wrapped(2).Layout)
			}
			return kit.Flow(gtx, 12, parts...)
		},
	}
	if len(i.lines) > 0 {
		parts = append(parts, func(gtx C) D {
			return boundedTable(gtx, th.Table(&i.table, u.cableLinesModel(i)), len(i.lines), 300)
		})
	}
	th.Dialog(&i.dlg, tr.T("native.cable.importTitle")).WithIcon("cable").Wide(860).Fitted().Layout(gtx,
		func(gtx C) D { return trialColumn(gtx, th, &i.page, parts) },
		u.dialogEnd(tr.T("native.cable.importNote"), &i.no, th.Button(&i.ok, kit.Primary, tr.T("native.cable.bring", "count", count)).WithIcon("check").Off(count == 0)))
}

func (u *ui) cableLinesModel(i *cableImport) kit.TableModel {
	th, tr := u.th, u.tr
	words := map[cableFate]string{cableUnknown: tr.T("native.cable.fate.unknown"), cableSeveral: tr.T("native.cable.fate.several"),
		cableTwice: tr.T("native.cable.fate.twice"), cableReplaces: tr.T("native.cable.fate.replaces"), cableLater: tr.T("native.cable.fate.later"),
		cableNew: tr.T("native.cable.fate.new"), cableSame: tr.T("native.cable.fate.same")}
	states := map[cableFate]kit.State{cableReplaces: kit.StateWarn, cableLater: kit.StateUnknown, cableNew: kit.StateGood, cableSame: kit.StateUnknown}
	fate := func(l *cableLine) string {
		if l.fate == cableReplaces {
			return words[l.fate] + " " + u.noteWords(l.was)
		}
		return words[l.fate]
	}
	text := func(row, col int) string {
		l := &i.lines[row]
		switch col {
		case 0:
			return u.anon.shownHost(l.device)
		case 1:
			return l.port
		case 2:
			return u.anon.shownSecret(l.say.ID)
		case 3:
			return l.say.Type
		}
		return fate(l)
	}
	return kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("native.incidents.col.device"), Width: 130, Grow: 1.2},
			{Title: tr.T("native.plan.col.port"), Width: 90, Grow: 0.7, Mono: true},
			{Title: tr.T("native.cable.id"), Width: 120, Grow: 1, Mono: true},
			{Title: tr.T("native.cable.type"), Width: 80, Grow: 0.6},
			{Title: tr.T("native.cable.fate.title"), Width: 200, Grow: 1.8},
		},
		Rows: len(i.lines), Version: i.version,
		Key:  func(row int) any { return row },
		Text: text,
		SortKey: func(row, col int) string {
			if l := &i.lines[row]; col == 4 {
				return fmt.Sprint(int(l.fate))
			}
			return ""
		},
		Cell: func(gtx C, row, col int) D {
			l := &i.lines[row]
			if col == 4 {
				state, ok := states[l.fate]
				if !ok {
					state = kit.StateBad
				}
				return th.Stated(gtx, state, fate(l), 12)
			}
			if col == 1 || col == 2 {
				return th.Code(12, th.C.Text, text(row, col)).Layout(gtx)
			}
			return th.Label(13, th.C.Text, text(row, col)).Layout(gtx)
		},
	}
}

// bringCables writes the lines that say something of a cable, and says how many they were.
func (u *ui) bringCables(lines []cableLine) (n int) {
	for i := range lines {
		if l := &lines[i]; l.kept() {
			if !u.sayCable(l.say, l.ends...) {
				break
			}
			n++
		}
	}
	return n
}
