package native

import (
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/traffic"
)

const (
	sheetIcon = "server"
	// maxBars is how many processors are drawn one by one.
	maxBars = 32
)

// sheetOverlay reads and draws the sheet, and what it asks over it.
func (u *ui) sheetOverlay(gtx C) {
	p := &u.sheet
	if !p.open {
		return
	}
	u.sheetUpdate(gtx)
	if !p.open {
		return
	}
	th := u.th
	th.Dialog(&p.dlg, u.sheetTitle()).WithIcon(sheetIcon).Wide(1120).Layout(gtx, func(gtx C) D {
		return layout.Inset{Left: 16, Right: 16, Top: 8, Bottom: 12}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(u.sheetTabs),
				layout.Rigid(layout.Spacer{Height: 12}.Layout),
				layout.Rigid(func(gtx C) D {
					var notes []layout.FlexChild
					for _, s := range sectionsOf(p.shown) {
						if why := p.failed[s]; why != "" {
							notes = append(notes, layout.Rigid(u.note(u.whyNot(why), true)), layout.Rigid(layout.Spacer{Height: 8}.Layout))
						}
						if p.sheet.More[s] {
							notes = append(notes, layout.Rigid(u.note(u.tr.T("native.sheet.more"), false)), layout.Rigid(layout.Spacer{Height: 8}.Layout))
						}
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, notes...)
				}),
				layout.Flexed(1, u.sheetPage),
			)
		})
	}, u.sheetActions)
	u.sheetWatchView(gtx)
}

// sheetTitle is what the device calls itself, and the name it goes by here.
func (u *ui) sheetTitle() string {
	p := &u.sheet
	title := u.anon.shownTarget(p.labels, p.device)
	if f := p.sheet.System; f != nil && f.Name != "" && !u.anon.on && !strings.Contains(strings.ToLower(title), strings.ToLower(f.Name)) {
		return f.Name + " — " + title
	}
	return title
}

func (u *ui) sheetTabs(gtx C) D {
	p := &u.sheet
	tr := u.tr
	row := make([]kit.Tab, len(p.pages))
	count := func(label string, section devicesheet.Section, n int) string {
		if !p.has[section] {
			return label
		}
		return label + " (" + strconv.Itoa(n) + ")"
	}
	for i, page := range p.pages {
		switch page {
		case sheetOverview:
			row[i].Label = tr.T("native.sheet.overview")
		case sheetInterfaces:
			row[i].Label = count(tr.T("native.sheet.interfaces"), devicesheet.Interfaces, len(p.rates))
		case sheetProcesses:
			row[i].Label = count(tr.T("native.sheet.processes"), devicesheet.Processes, len(p.sheet.Processes))
		case sheetSoftware:
			row[i].Label = count(tr.T("native.sheet.software"), devicesheet.Software, len(p.sheet.Software))
		}
	}
	return u.th.Tabs(&p.tabs, row).Called(u.tr.T("native.heard.views")).Layout(gtx)
}

// sheetPage is the page shown, or that it is being read.
func (u *ui) sheetPage(gtx C) D {
	p := &u.sheet
	first := sectionsOf(p.shown)[0]
	if !p.has[first] {
		if p.failed[first] != "" {
			return D{Size: gtx.Constraints.Max}
		}
		return layout.Center.Layout(gtx, u.sheetReading)
	}
	switch p.shown {
	case sheetInterfaces:
		return u.sheetPorts(gtx)
	case sheetProcesses:
		return u.sheetProcessList(gtx)
	case sheetSoftware:
		return u.sheetSoftwareList(gtx)
	}
	return u.sheetOverviewPage(gtx)
}

func (u *ui) sheetReading(gtx C) D {
	c := u.th.C
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 14, c.Muted) }),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(u.th.Label(13, c.Muted, u.tr.T("native.sheet.reading")).Layout),
	)
}

// sheetActions is the dialog's last row: when it was read, then what can be done
// from the page shown.
func (u *ui) sheetActions(gtx C) D {
	p := &u.sheet
	th, tr := u.th, u.tr
	listed, enabled := p.isTarget()
	said := func(gtx C) D {
		if p.reading || len(p.queue) > 0 {
			return u.sheetReading(gtx)
		}
		if p.at.IsZero() {
			return D{}
		}
		return th.Label(12, th.C.Muted, tr.T("native.sheet.readAt", "time", p.at.Local().Format("15:04:05"))).Layout(gtx)
	}
	var buttons []func(C) D
	if !listed {
		buttons = append(buttons, u.forRole(&p.add, accounts.Admin, th.Button(&p.add, kit.Secondary, tr.T("discovery.addToTargets")).Smaller().Off(p.sheet.System == nil)))
	}
	if enabled {
		switch p.shown {
		case sheetOverview:
			if len(p.ticks) > 0 {
				keep := tr.T("native.traffic.watch")
				if n := len(p.ticked); n > 0 {
					keep = tr.T("native.sheet.watchCount", "count", n)
				}
				buttons = append(buttons, u.forRole(&p.keep, accounts.Operator, th.Button(&p.keep, kit.Secondary, keep).WithIcon("activity").Smaller().Off(len(p.ticked) == 0)))
			}
		case sheetInterfaces:
			buttons = append(buttons, th.Button(&p.traffic, kit.Secondary, tr.T("native.sheet.seeTraffic")).WithIcon("activity").Smaller().Layout)
			if f := p.sheet.System; f != nil && f.Bridges {
				buttons = append(buttons, th.Button(&p.ports, kit.Secondary, tr.T("native.sheet.seePorts")).WithIcon("network").Smaller().Layout)
			}
		}
	}
	buttons = append(buttons,
		th.Button(&p.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Off(!p.has[sectionsOf(p.shown)[0]]).Layout,
		th.Button(&p.refresh, kit.Tertiary, tr.T("native.sheet.refresh")).WithIcon("refresh-cw").Smaller().Off(p.reading).Layout)
	row := []layout.FlexChild{layout.Flexed(1, said)}
	for _, b := range buttons {
		row = append(row, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(b))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
}

// fact is one line of what the device says it is.
type fact struct{ name, value string }

// facts are those lines, as drawn, or in full for a file.
func (u *ui) facts(masked bool) []fact {
	f := u.sheet.sheet.System
	if f == nil {
		return nil
	}
	tr := u.tr
	mask := func(shown func(string) string, s string) string {
		if masked {
			return shown(s)
		}
		return s
	}
	secret := func(s string) string {
		if masked {
			return u.anon.shownSecret(s)
		}
		return s
	}
	up := func(d time.Duration) string { return duration(d.Seconds() * 100) }
	count := func(n *int) string {
		if n == nil {
			return ""
		}
		return strconv.Itoa(*n)
	}
	agent := ""
	if f.Up-f.Agent > time.Minute || f.Agent-f.Up > time.Minute {
		agent = up(f.Agent)
	}
	version := f.Version
	if masked && u.anon.on {
		version = "" // names the make and its system as plainly as the vendor
	}
	all := []fact{
		{tr.T("native.sheet.name"), mask(u.anon.shownHost, f.Name)},
		{tr.T("native.sheet.description"), mask(u.anon.shownDescr, f.Description)},
		{tr.T("native.sheet.location"), secret(u.placeText(u.sheet.book.Place(u.sheet.device), true))},
		{tr.T("native.targets.asset"), secret(u.sheet.book.Asset(u.sheet.device))},
		{tr.T("native.sheet.declared"), secret(f.Location)},
		{tr.T("native.sheet.contact"), secret(f.Contact)},
		{tr.T("native.sheet.uptime"), up(f.Up)},
		{tr.T("native.sheet.agentUptime"), agent},
		{tr.T("native.sheet.vendor"), mask(u.anon.shownVendor, f.Vendor)},
		{tr.T("native.sheet.model"), secret(f.Model)},
		{tr.T("native.sheet.serial"), secret(f.Serial)},
		{tr.T("native.sheet.version"), version},
	}
	for i, m := range f.Units {
		all = append(all, fact{tr.T("native.sheet.unit", "number", i+2), secret(strings.TrimSpace(m.Model + " " + m.Serial))})
	}
	all = append(all, fact{tr.T("native.sheet.users"), count(f.Users)}, fact{tr.T("native.sheet.running"), count(f.Running)})
	if !masked { // on screen, they have a card and all the room they need
		all = append(all, fact{tr.T("native.targets.notes"), u.sheet.book.Place(u.sheet.device).Notes})
	}
	out := all[:0]
	for _, line := range all {
		if line.value != "" {
			out = append(out, line)
		}
	}
	return out
}

// sheetOverviewPage is what the device is and what it runs on.
func (u *ui) sheetOverviewPage(gtx C) D {
	p := &u.sheet
	th, tr := u.th, u.tr
	c := th.C
	var cards []layout.Widget
	card := func(title string, w layout.Widget) {
		cards = append(cards, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return th.Card(gtx, 14, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(14, c.Text, title).Bold().Layout),
					layout.Rigid(layout.Spacer{Height: 10}.Layout),
					layout.Rigid(w))
			})
		})
	}
	facts := u.facts(true)
	card(tr.T("native.sheet.system"), func(gtx C) D { return u.factLines(gtx, facts) })
	if notes := strings.TrimSpace(p.book.Place(p.device).Notes); notes != "" {
		card(tr.T("native.targets.notes"), th.Label(13, c.Text, u.anon.shownSecret(notes)).Wrapped(0).Layout)
	}
	processors, memory, disks := u.resources()
	h := p.sheet.Hardware
	switch {
	case processors != nil || h != nil && h.Average != nil:
		card(tr.T("native.sheet.processors"), func(gtx C) D { return u.processorLines(gtx, processors, h) })
	case !p.has[devicesheet.Hardware] && p.failed[devicesheet.Hardware] == "":
		cards = append(cards, u.sheetReading)
	}
	if len(memory) > 0 {
		card(tr.T("native.sheet.memory"), func(gtx C) D { return u.resourceLines(gtx, memory) })
	}
	if len(disks) > 0 {
		card(tr.T("native.sheet.disks"), func(gtx C) D { return u.resourceLines(gtx, disks) })
	}
	if missing := p.missing(tr.T); len(missing) > 0 {
		cards = append(cards, th.Label(12, c.Muted, tr.T("native.sheet.missing", "list", strings.Join(missing, ", "))).Wrapped(3).Layout)
	}
	p.list.Axis = layout.Vertical
	return material.List(th.Material(), &p.list).Layout(gtx, len(cards), func(gtx C, i int) D {
		return layout.Inset{Bottom: 12}.Layout(gtx, cards[i])
	})
}

// factLines are the facts in two columns, or in one when they are narrow.
func (u *ui) factLines(gtx C, facts []fact) D {
	th := u.th
	line := func(f fact) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						w := gtx.Dp(155)
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
						return layout.Inset{Right: 8}.Layout(gtx, th.Label(13, th.C.Muted, f.name).Wrapped(3).Layout)
					}),
					layout.Flexed(1, th.Label(13, th.C.Text, f.value).Wrapped(4).Layout),
				)
			})
		})
	}
	column := func(of []fact) layout.Widget {
		lines := make([]layout.FlexChild, len(of))
		for i, f := range of {
			lines[i] = line(f)
		}
		return func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...) }
	}
	if gtx.Constraints.Max.X < gtx.Dp(700) {
		return column(facts)(gtx)
	}
	half := (len(facts) + 1) / 2
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(1, column(facts[:half])),
		layout.Rigid(layout.Spacer{Width: 24}.Layout),
		layout.Flexed(1, column(facts[half:])))
}

// followTick is the box that has a resource followed, and the room of one where
// it cannot be.
func (u *ui) followTick(gtx C, formula, name string) D {
	p := &u.sheet
	if _, enabled := p.isTarget(); !enabled {
		return D{}
	}
	return layout.Inset{Right: 10}.Layout(gtx, func(gtx C) D {
		if formula == "" {
			return D{Size: image.Pt(gtx.Dp(18), gtx.Dp(18))}
		}
		return u.checkBox(gtx, clickOf(p.ticks, formula), p.ticked[formula], name)
	})
}

// resourceLine is a share: its box, its name, its bar, its figure, and what it
// is of.
func (u *ui) resourceLine(gtx C, r resource) D {
	th := u.th
	c := th.C
	bytes := inUnit("B")
	of := ""
	if r.size != nil {
		of = u.tr.T("native.sheet.usedOf", "used", bytes(*r.used), "size", bytes(*r.size))
		if r.cache > 0 {
			of += " · " + u.tr.T("native.sheet.cache", "size", bytes(r.cache))
		}
	}
	return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.followTick(gtx, r.formula, r.name) }),
			layout.Rigid(func(gtx C) D {
				w := min(gtx.Dp(230), gtx.Constraints.Max.X/3)
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				return th.Label(13, c.Text, r.name).Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(func(gtx C) D {
				if r.use == nil {
					return th.Label(13, c.Muted, "—").Layout(gtx)
				}
				col, marked := u.useColour(*r.use)
				figure := th.Label(13, c.Text, percent(*r.use))
				if marked {
					figure = th.Label(13, col, percent(*r.use)).Bold()
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return u.useBar(gtx, image.Pt(gtx.Dp(200), gtx.Dp(7)), *r.use, col) }),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Dp(60)
						return figure.Layout(gtx)
					}))
			}),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, th.Label(12, c.Muted, of).Layout),
		)
	})
}

func (u *ui) resourceLines(gtx C, rs []resource) D {
	lines := make([]layout.FlexChild, len(rs))
	for i, r := range rs {
		lines[i] = layout.Rigid(func(gtx C) D { return u.resourceLine(gtx, r) })
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
}

// processorLines are the processors together, then each of them, and the load
// average of a Unix.
func (u *ui) processorLines(gtx C, mean *resource, h *devicesheet.Resources) D {
	th, tr := u.th, u.tr
	c := th.C
	var lines []layout.FlexChild
	if mean != nil {
		all := *mean
		if all.name = tr.T("native.sheet.mean", "count", len(h.Processors)); len(h.Processors) == 1 {
			all.name = cmpOr(h.Processors[0].Name, tr.T("native.sheet.processor"))
			if u.anon.on {
				all.name = tr.T("native.sheet.processor")
			}
		}
		lines = append(lines, layout.Rigid(func(gtx C) D { return u.resourceLine(gtx, all) }))
	}
	if n := len(h.Processors); n > 1 {
		if name := h.Processors[0].Name; name != "" && !u.anon.on {
			lines = append(lines, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 2, Bottom: 8}.Layout(gtx, th.Label(12, c.Muted, name).Layout)
			}))
		}
		cells := make([]func(C) D, 0, min(n, maxBars)+1)
		for i, p := range h.Processors[:min(n, maxBars)] {
			cells = append(cells, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Dp(22)
						return th.Label(12, c.Muted, strconv.Itoa(i+1)).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Dp(130)
						return u.useCell(gtx, &p.Load, c.Text)
					}))
			})
		}
		if n > maxBars {
			cells = append(cells, th.Label(12, c.Muted, tr.T("native.sheet.others", "count", n-maxBars)).Layout)
		}
		lines = append(lines, layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 10, cells...) }))
	}
	if a := h.Average; a != nil {
		said := tr.T("native.sheet.average", "one", fmt.Sprintf("%.2f", a[0]), "five", fmt.Sprintf("%.2f", a[1]), "fifteen", fmt.Sprintf("%.2f", a[2]))
		lines = append(lines, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 8}.Layout(gtx, th.Label(12, c.TextLight, said).Layout)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
}

// searched is a table under the field that narrows it.
func (u *ui) searched(gtx C, t *kit.Table, m kit.TableModel) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			w := min(gtx.Dp(280), gtx.Constraints.Max.X)
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
			return u.th.Field(&t.Search, u.tr.T("native.sheet.filter")).WithIcon("search").Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Flexed(1, u.th.Table(t, m).Layout),
	)
}

// The interfaces' columns.
const (
	ifaceName = iota
	ifaceAlias
	ifaceState
	ifaceSpeed
	ifaceIn
	ifaceOut
	ifaceUse
	ifaceAddresses
	ifaceMAC
)

func (u *ui) sheetPorts(gtx C) D {
	p := &u.sheet
	th, tr := u.th, u.tr
	c := th.C
	rows, also := p.rates, p.sheet.Interfaces.Also
	states := []string{tr.T("native.traffic.up"), tr.T("native.traffic.down"), tr.T("native.traffic.off")}
	bits := inUnit("bit/s")
	number := func(r traffic.Rate, col int) *float64 {
		switch col {
		case ifaceSpeed:
			if r.Speed > 0 {
				return &r.Speed
			}
		case ifaceIn:
			return r.In.Bits
		case ifaceOut:
			return r.Out.Bits
		case ifaceUse: // the busier way
			if r.In.Use == nil || r.Out.Use != nil && *r.Out.Use > *r.In.Use {
				return r.Out.Use
			}
			return r.In.Use
		}
		return nil
	}
	text := func(r traffic.Rate, col int) string {
		switch col {
		case ifaceName:
			return r.Name
		case ifaceAlias:
			return u.anon.shownText(r.Alias)
		case ifaceState:
			return states[stateOfPort(r.Port)]
		case ifaceAddresses:
			var out []string
			for _, a := range also[r.Index].Addresses {
				if u.anon.on {
					a = u.anon.cidr(a)
				}
				out = append(out, a)
			}
			return strings.Join(out, ", ")
		case ifaceMAC:
			return u.anon.shownMac(also[r.Index].MAC)
		}
		v := number(r, col)
		switch {
		case v == nil:
			return "—"
		case col == ifaceUse:
			return percent(*v)
		}
		return bits(*v)
	}
	return u.searched(gtx, &p.portTable, kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("native.traffic.port"), Width: 110, Grow: 1},
			{Title: tr.T("native.traffic.alias"), Width: 100, Grow: 2},
			{Title: tr.T("native.traffic.state"), Width: 85},
			{Title: tr.T("native.traffic.speed"), Width: 90, End: true},
			{Title: tr.T("native.traffic.in"), Width: 95, End: true},
			{Title: tr.T("native.traffic.out"), Width: 95, End: true},
			{Title: tr.T("native.sheet.use"), Width: 130},
			{Title: tr.T("native.sheet.addresses"), Width: 140, Grow: 2, Mono: true},
			{Title: tr.T("native.sheet.mac"), Width: 150, Mono: true},
		},
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return portKey(rows[i].Port) },
		Text:    func(i, col int) string { return text(rows[i], col) },
		SortKey: func(i, col int) string {
			switch col {
			case ifaceName:
				return fmt.Sprintf("%010d", rows[i].Index)
			case ifaceSpeed, ifaceIn, ifaceOut, ifaceUse:
				if v := number(rows[i], col); v != nil {
					return fmt.Sprintf("%030.6f", *v)
				}
				return ""
			}
			return text(rows[i], col)
		},
		Cell: func(gtx C, i, col int) D {
			r := rows[i]
			fg := c.Text
			if !r.Up {
				fg = c.Muted
			}
			switch col {
			case ifaceName:
				return th.Label(13, fg, r.Name).Bold().Layout(gtx)
			case ifaceState:
				state := kit.StateUnknown
				if r.Up {
					state = kit.StateGood
				}
				return th.Stated(gtx, state, text(r, col), 13)
			case ifaceUse:
				return u.useCell(gtx, number(r, col), fg)
			case ifaceAddresses, ifaceMAC:
				return th.Code(12, fg, text(r, col)).Layout(gtx)
			}
			return th.Label(13, fg, text(r, col)).Layout(gtx)
		},
	})
}

// The processes' columns.
const (
	processPID = iota
	processName
	processCommand
	processState
	processCPU
	processMemory
)

func (u *ui) sheetProcessList(gtx C) D {
	p := &u.sheet
	tr := u.tr
	rows := p.sheet.Processes
	bytes := inUnit("B")
	states := map[bool]string{true: tr.T("native.sheet.stateRunning"), false: tr.T("native.sheet.stateWaiting")}
	return u.searched(gtx, &p.processTable, kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: "PID", Width: 70, End: true},
			{Title: tr.T("native.sheet.name"), Width: 160, Grow: 1},
			{Title: tr.T("native.sheet.command"), Width: 220, Grow: 3, Mono: true},
			{Title: tr.T("native.traffic.state"), Width: 90},
			{Title: tr.T("native.sheet.cpuTime"), Width: 120, End: true},
			{Title: tr.T("native.sheet.memory"), Width: 100, End: true},
		},
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return rows[i].PID },
		Text: func(i, col int) string {
			r := rows[i]
			switch col {
			case processPID:
				return strconv.Itoa(r.PID)
			case processName:
				return r.Name
			case processCommand:
				return u.anon.shownText(strings.TrimSpace(r.Path + " " + r.Args))
			case processState:
				return states[r.Running]
			case processCPU:
				if r.CPU != nil {
					return duration(r.CPU.Seconds() * 100)
				}
			case processMemory:
				if r.Memory != nil {
					return bytes(*r.Memory)
				}
			}
			return "—"
		},
		SortKey: func(i, col int) string {
			r := rows[i]
			switch {
			case col == processPID:
				return fmt.Sprintf("%012d", r.PID)
			case col == processName:
				return strings.ToLower(r.Name)
			case col == processCommand:
				return strings.ToLower(r.Path)
			case col == processState:
				return states[r.Running]
			case col == processCPU && r.CPU != nil:
				return fmt.Sprintf("%030d", *r.CPU)
			case col == processMemory && r.Memory != nil:
				return fmt.Sprintf("%030.0f", *r.Memory)
			}
			return ""
		},
	})
}

// The software's columns.
const (
	softwareName = iota
	softwareDate
)

func (u *ui) sheetSoftwareList(gtx C) D {
	p := &u.sheet
	rows := p.sheet.Software
	on := func(i int, format string) string {
		if rows[i].Installed.IsZero() {
			return "—"
		}
		return rows[i].Installed.Local().Format(format)
	}
	return u.searched(gtx, &p.softwareTable, kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: u.tr.T("native.sheet.name"), Width: 300, Grow: 1},
			{Title: u.tr.T("native.sheet.installed"), Width: 170},
		},
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return strconv.Itoa(i) + rows[i].Name },
		Text: func(i, col int) string {
			if col == softwareDate {
				return on(i, "2006-01-02 15:04")
			}
			return rows[i].Name
		},
		SortKey: func(i, col int) string {
			if col == softwareDate {
				return on(i, "20060102150405")
			}
			return strings.ToLower(rows[i].Name)
		},
	})
}

// sheetWatchView draws the dialog that makes a session of what was ticked.
func (u *ui) sheetWatchView(gtx C) {
	d := u.sheet.watch
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	c := th.C
	field := func(ed *widget.Editor, w unit.Dp) layout.Widget {
		return func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
			return th.Field(ed, "").Layout(gtx)
		}
	}
	said := func(s string) layout.Widget { return th.Label(13, c.TextLight, s).Layout }
	names := make([]string, len(d.values))
	for i, v := range d.values {
		names[i] = v.Name
	}
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	th.Dialog(&d.dlg, tr.T("native.sheet.watchCount", "count", len(d.values))).WithIcon("activity").Wide(560).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, c.Text, strings.Join(names, ", ")).Bold().Wrapped(4).Layout), gap,
					layout.Rigid(th.Label(13, c.TextLight, tr.T("native.sheet.watchHint")).Wrapped(3).Layout), gap,
					layout.Rigid(func(gtx C) D {
						return kit.Flow(gtx, 8, said(tr.T("native.sheet.limit")), field(&d.limit, 64), said("%"),
							said(tr.T("native.traffic.for")), field(&d.forSeconds, 64), said("s"))
					}), gap,
					layout.Rigid(u.toolSelect(tr.T("native.traffic.every"), &d.every, 100, durations(sheetPeriods)...)),
				)
			})
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&d.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&d.save, kit.Primary, tr.T("common.start")).WithIcon("play").Layout),
			)
		})
}
