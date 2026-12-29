package main

import (
	"fmt"
	"image"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// page is every component of the kit, in each of its states, on one page:
// what a component looks like is seen here before any page uses it, in both
// themes and at any width.
type page struct {
	th *kit.Theme
	tr *i18n.Catalog

	theme   kit.Choice
	version kit.Choice
	look    kit.Choice
	nav     kit.Choice
	tabs    kit.Choice
	lang    kit.Select
	level   kit.Slider
	list    widget.List
	toasts  kit.Toasts
	say     [4]widget.Clickable
	tree    kit.Tree
	open    map[int]bool
	chosen  int
	menu    kit.Menu
	table   kit.Table
	walk    []walked
	turn    widget.Clickable

	buttons [12]widget.Clickable
	toggled bool
	fields  [3]widget.Editor
	checks  [2]widget.Bool
}

func newPage(tr *i18n.Catalog) *page {
	p := &page{th: kit.NewTheme(), tr: tr, open: map[int]bool{0: true, 2: true}, chosen: 3}
	p.list.Axis = layout.Vertical
	p.version.Selected = 1
	p.fields[1].SetText("1.3.6.1.2.1.2.2.1.8")
	p.fields[2].SetText("udp:10.0.0.256")
	p.checks[0].Value = true
	return p
}

// Layout draws the page, after reading what the last frame's input changed.
func (p *page) Layout(gtx C) D {
	if p.theme.Update(gtx) {
		p.th.SetDark(p.theme.Selected == 0)
	}
	p.version.Update(gtx)
	p.look.Update(gtx)
	p.level.Update(gtx, levels, p.level.Value)
	p.nav.Update(gtx)
	p.tabs.Update(gtx)
	if p.buttons[5].Clicked(gtx) {
		p.toggled = !p.toggled
	}
	for i, state := range []kit.State{kit.StateGood, kit.StateBad, kit.StateWarn, kit.StateValue} {
		if p.say[i].Clicked(gtx) {
			p.toasts.Add([]string{"Saved", "The service did not answer", "Port 162 is taken", "SnmpLens 1.12.0 is available"}[i], state, gtx.Now)
		}
	}
	for i := range p.buttons {
		p.buttons[i].Clicked(gtx)
	}
	for _, ev := range p.table.Update(gtx) {
		if ev.Kind == kit.TableMenu || ev.Kind == kit.TableHeaderMenu {
			p.menu.Open(p.th)
		}
	}
	if p.turn.Clicked(gtx) {
		p.table.Transposed = !p.table.Transposed
	}
	for _, ev := range p.tree.Update(gtx) {
		switch ev.Kind {
		case kit.TreeClick:
			p.chosen = ev.Key.(int)
			p.open[p.chosen] = !p.open[p.chosen]
		case kit.TreeMenu:
			p.menu.Open(p.th)
		}
	}

	defer p.th.Root(gtx).Pop()
	kit.Fill(gtx, p.th.C.Bg, image.Rectangle{Max: gtx.Constraints.Max}, 0)
	sections := []layout.Widget{p.header, p.tabRow, p.buttonRow, p.choiceRow, p.fieldRow, p.formRow, p.treeRow, p.tableRow, p.toastRow, p.textRow, p.icons}
	dims := p.list.Layout(gtx, len(sections), func(gtx C, i int) D {
		return layout.Inset{Left: 20, Right: 20, Top: 10, Bottom: 10}.Layout(gtx, sections[i])
	})
	p.th.Menu(&p.menu, []kit.MenuItem{
		{Label: "Copy OID", Icon: "copy"}, {Label: "Copy Name", Icon: "tag"}, {Line: true},
		{Label: "SNMP GET", Icon: "download"}, {Label: "SNMP SET", Icon: "upload", Off: true},
	}).Layout(gtx)
	p.th.Toasts(&p.toasts).Layout(gtx)
	return dims
}

// treeRow is a tree as the MIB panel draws it: a chain folded into its
// row, a row chosen, a search's snippet. A right click opens a menu.
func (p *page) treeRow(gtx C) D {
	type node struct {
		depth      int
		branch     bool
		icon, path string
		label      string
		hint       string
		snippet    string
		parent     int
	}
	nodes := []node{
		{0, true, "folder", "org.dod.", "internet", "(6)", "", -1},
		{1, false, "folder", "", "directory", "", "", 0},
		{1, true, "folder", "mgmt.", "mib-2", "(15)", "", 0},
		{2, true, "layers", "", "system", "", "", 2},
		{3, false, "circle-dot", "", "sysDescr", "", "description: ...the hardware type and the software...", 3},
		{3, false, "circle-dot", "", "sysName", "", "", 3},
		{2, true, "table", "", "ifTable", "", "", 2},
	}
	var rows []kit.TreeRow
	for i, n := range nodes {
		if n.parent >= 0 && (!p.open[n.parent] || (nodes[n.parent].parent >= 0 && !p.open[nodes[n.parent].parent])) {
			continue
		}
		rows = append(rows, kit.TreeRow{Key: i, Depth: n.depth, Branch: n.branch, Open: p.open[i], Selected: i == p.chosen,
			Icon: n.icon, Path: n.path, Label: n.label, Hint: n.hint, Snippet: n.snippet})
	}
	return p.section(gtx, "Tree", func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(320))
		gtx.Constraints.Max.Y = gtx.Dp(190)
		return p.th.Tree(&p.tree, rows).Layout(gtx)
	})
}

// walked is a row of a walk, as the Operations page shows one.
type walked struct{ oid, name, value, kind string }

func walkRows() []walked {
	var out []walked
	types := []string{"ethernetCsmacd(6)", "softwareLoopback(24)", "ieee8023adLag(161)"}
	for i := 1; i <= 40; i++ {
		out = append(out,
			walked{fmt.Sprintf("1.3.6.1.2.1.2.2.1.2.%d", i), fmt.Sprintf("ifDescr.%d", i), fmt.Sprintf("GigabitEthernet1/0/%d", i), "OctetString"},
			walked{fmt.Sprintf("1.3.6.1.2.1.2.2.1.3.%d", i), fmt.Sprintf("ifType.%d", i), types[i%3], "Integer"},
			walked{fmt.Sprintf("1.3.6.1.2.1.2.2.1.10.%d", i), fmt.Sprintf("ifInOctets.%d", i), fmt.Sprint(i * 7919 * 104729), "Counter32"},
		)
	}
	return out
}

// tableRow is a walk's results: 120 rows of which only those on screen are
// drawn, searched, sorted by a header, their columns dragged into another
// order, turned round, selected with the mouse and the keys.
func (p *page) tableRow(gtx C) D {
	if p.walk == nil {
		p.walk = walkRows()
		p.table.Select(p.walk[4].oid)
	}
	th := p.th
	size := unit.Sp(th.TextSize - 1)
	m := kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: "OID", Width: 200, Mono: true},
			{Title: "Name", Width: 130, Mono: true},
			{Title: "Value", Width: 180, Grow: 1, Mono: true},
			{Title: "Type", Width: 100},
		},
		Rows: len(p.walk),
		Key:  func(i int) any { return p.walk[i].oid },
		Text: func(i, c int) string {
			w := p.walk[i]
			return [4]string{w.oid, w.name, w.value, w.kind}[c]
		},
		Cell: func(gtx C, row, col int) D {
			w := p.walk[row]
			switch col {
			case 0:
				return th.Code(size, th.C.Muted, w.oid).Layout(gtx)
			case 1:
				return th.Code(size, th.C.Accent, w.name).Layout(gtx)
			case 2:
				return th.Code(size, th.C.Text, w.value).Layout(gtx)
			}
			return th.Label(size, th.C.Muted, w.kind).Layout(gtx)
		},
	}
	table := th.Table(&p.table, m)
	return p.section(gtx, "Table", func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { return table.SearchField(gtx, "Filter the results") }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Button(&p.turn, kit.Secondary, "Transpose").On(p.table.Transposed).Layout),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.Y = gtx.Dp(220)
				return table.Layout(gtx)
			}),
		)
	})
}

// levels are what the slider goes between.
var levels = kit.Range{Max: 100, Step: 1}

// formRow is a settings page's parts: the sections down the side, a
// fieldset, a segmented choice with icons and a list to pick from.
func (p *page) formRow(gtx C) D {
	th := p.th
	return p.section(gtx, "Settings", func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.X = gtx.Dp(190)
				return th.Nav(&p.nav, []kit.NavItem{
					{Label: "General", Icon: "sliders-horizontal"}, {Label: "MIBs", Icon: "book-marked"}, {Label: "SNMP", Icon: "globe"},
				}).Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 16}.Layout),
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(520))
				return th.Section(gtx, "Theme", "palette", func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(th.Segmented(&p.look, "System", "Dark", "Light").WithIcons("monitor", "moon", "sun").Stretched().Layout),
						layout.Rigid(layout.Spacer{Height: 12}.Layout),
						layout.Rigid(th.Select(&p.lang, "English", "Français", "Deutsch", "Español", "中文").Wide(260).Layout),
						layout.Rigid(layout.Spacer{Height: 12}.Layout),
						layout.Rigid(th.Slider(&p.level, levels).Marked(70).Layout),
					)
				})
			}),
		)
	})
}

// toastRow says something in each colour a toast takes.
func (p *page) toastRow(gtx C) D {
	th := p.th
	return p.section(gtx, "Toasts", func(gtx C) D {
		return wrap(gtx, 10,
			th.Button(&p.say[0], kit.Secondary, "Success").Smaller().Layout,
			th.Button(&p.say[1], kit.Secondary, "Error").Smaller().Layout,
			th.Button(&p.say[2], kit.Secondary, "Warning").Smaller().Layout,
			th.Button(&p.say[3], kit.Secondary, "Information").Smaller().Layout,
		)
	})
}

func (p *page) header(gtx C) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(p.th.Label(20, p.th.C.Text, "SnmpLens kit").Bold().Layout),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(p.th.Label(13, p.th.C.Muted, p.tr.Locale()).Layout),
		layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
		layout.Rigid(p.th.Segmented(&p.theme, "Dark", "Light").Layout),
	)
}

// section is a titled card.
func (p *page) section(gtx C, title string, w layout.Widget) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, p.th.Label(12, p.th.C.Muted, title).Medium().Layout)
		}),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return p.th.Card(gtx, 14, w)
		}),
	)
}

// wrap lays children out left to right, onto as many rows as they need.
func wrap(gtx C, gap unit.Dp, children ...layout.Widget) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(func(gtx C) D {
		ws := make([]func(C) D, len(children))
		for i, w := range children {
			ws[i] = w
		}
		return kit.Flow(gtx, gap, ws...)
	}))
}

func (p *page) tabRow(gtx C) D {
	// Every key whole, never put together: keys_test.go reads them.
	tr := p.tr
	tabs := []kit.Tab{
		{Label: tr.T("app.tabs.operations"), Hint: "1"},
		{Label: tr.T("app.tabs.traps"), Badge: "3", Live: true, Hint: "2"},
		{Label: tr.T("app.tabs.history"), Hint: "3"},
		{Label: tr.T("app.tabs.monitor"), Hint: "4"},
		{Label: tr.T("app.tabs.dashboard"), Hint: "8"},
		{Label: tr.T("app.tabs.network"), Hint: "5"},
		{Label: tr.T("app.tabs.events"), Badge: "12", BadgeState: kit.StateBad, Hint: "6"},
		{Label: tr.T("app.tabs.mib"), Icon: "book-marked", Hint: "7"},
	}
	return p.section(gtx, "Tabs", p.th.Tabs(&p.tabs, tabs).Layout)
}

func (p *page) buttonRow(gtx C) D {
	th, b := p.th, &p.buttons
	return p.section(gtx, "Buttons", func(gtx C) D {
		return wrap(gtx, 8,
			th.Button(&b[0], kit.Primary, "Walk").WithIcon("play").Layout,
			th.Button(&b[1], kit.Secondary, "Cancel").Layout,
			th.Button(&b[2], kit.Tertiary, "Export").WithIcon("download").Layout,
			th.Button(&b[3], kit.Danger, "Delete row").WithIcon("trash-2").Layout,
			th.Button(&b[4], kit.Ghost, "Clear").Layout,
			th.Button(&b[5], kit.Tertiary, "Live").WithIcon("activity").On(p.toggled).Layout,
			th.Button(&b[6], kit.Primary, "Small").Smaller().Layout,
			th.Button(&b[7], kit.Secondary, "Small").WithIcon("copy").Smaller().Layout,
			th.Button(&b[8], kit.Primary, "Disabled").Off(true).Layout,
			th.IconButton(&b[9], "settings").Layout,
			th.IconButton(&b[10], "refresh-cw").Layout,
			th.IconButton(&b[11], "x").Layout,
		)
	})
}

func (p *page) choiceRow(gtx C) D {
	return p.section(gtx, "Segmented", func(gtx C) D {
		return wrap(gtx, 16,
			p.th.Segmented(&p.version, "v1", "v2c", "v3").Layout,
		)
	})
}

func (p *page) fieldRow(gtx C) D {
	th := p.th
	return p.section(gtx, "Fields", func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(th.Field(&p.fields[0], p.tr.T("common.search")).WithIcon("search").Wide(320).Layout),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(th.Field(&p.fields[1], "OID").Code().Wide(320).Layout),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(th.Field(&p.fields[2], "Target").Code().Wrong(true).Wide(320).Layout),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(th.Checkbox(&p.checks[0], "Accept traps from this user").Layout),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(th.Checkbox(&p.checks[1], "Start with SnmpLens").Layout),
		)
	})
}

func (p *page) textRow(gtx C) D {
	th := p.th
	return p.section(gtx, "Text and states", func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(th.Body("Body text, in Inter: the interface's face.").Layout),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(th.Code(13, th.C.OID, "1.3.6.1.2.1.2.2.1.8.10101").Layout),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(th.Code(13, th.C.Name, "IF-MIB::ifOperStatus").Layout),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(func(gtx C) D {
				return wrap(gtx, 14,
					func(gtx C) D { return th.Stated(gtx, kit.StateGood, "up(1)", 12) },
					func(gtx C) D { return th.Stated(gtx, kit.StateWarn, "testing(3)", 12) },
					func(gtx C) D { return th.Stated(gtx, kit.StateBad, "down(2)", 12) },
					func(gtx C) D { return th.Stated(gtx, kit.StateUnknown, "—", 12) },
					th.Badge("3").Layout,
					th.Badge("128").Layout,
					th.Badge("12").WithState(kit.StateBad).Layout,
				)
			}),
		)
	})
}

func (p *page) icons(gtx C) D {
	th := p.th
	return p.section(gtx, "Icons", func(gtx C) D {
		var cells []layout.Widget
		for _, name := range icon.Names() {
			cells = append(cells, func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(118), gtx.Dp(118)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, name, 18, th.C.Text) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, th.Label(11, th.C.Muted, name).Layout),
				)
			})
		}
		return wrap(gtx, 10, cells...)
	})
}
