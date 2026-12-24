package native

import (
	"image/color"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/portmap"
)

// portsPage is PortMapper.svelte: the switch, the ARP caches read beside
// it, and its ports with what is plugged into each.
type portsPage struct {
	targets      []string
	labels       map[string]string
	sw           kit.Select
	resolveNames widget.Bool
	gateways     targetPick
	scan, cancel widget.Clickable
	// want is a switch to map, asked for by its sheet, and sheets the buttons
	// that open a neighbour's, by its address.
	want     string
	sheets   map[string]*widget.Clickable
	scanning bool
	result   *portmap.Map
	mapped   string
	query    widget.Editor
	usedOnly widget.Bool
	csv      widget.Clickable
	table    kit.Table
	version  int
	// shown is the query and the switch the rows were last found for.
	shownFor string
	rows     []portRow
}

// portRow is one line of the table: a station, or a port with none; first
// marks a port's first line, where its own cells are drawn.
type portRow struct {
	port    *portmap.Port
	station *portmap.Station
	first   bool
}

// macDigits is a MAC address as its hex digits, whatever it was written
// with.
func macDigits(s string) string {
	return strings.Map(func(r rune) rune {
		r = unicode.ToLower(r)
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') {
			return r
		}
		return -1
	}, s)
}

// portMatches is portMap.js's matches: the query in anything the row shows,
// or a MAC however it is written.
func portMatches(p *portmap.Port, st *portmap.Station, q, digits string) bool {
	var hay []string
	add := func(s ...string) {
		for _, x := range s {
			if x != "" {
				hay = append(hay, x)
			}
		}
	}
	add(p.Name, p.Descr, p.Alias)
	if n := p.Neighbour; n != nil {
		add(n.Name, n.Port)
	}
	if st != nil {
		add(st.MAC)
		add(st.IPs...)
		add(st.Names...)
		if st.VLAN != 0 {
			add("vlan " + strconv.Itoa(st.VLAN))
		}
	}
	if strings.Contains(strings.ToLower(strings.Join(hay, " ")), q) {
		return true
	}
	return len(digits) >= 4 && st != nil && strings.Contains(macDigits(st.MAC), digits)
}

// portRows is portMap.js's portRows: a line per station and one for a port
// with none; the lines the query matches; with usedOnly, the ports that have
// a station or a neighbour.
func portRows(m *portmap.Map, query string, usedOnly bool) []portRow {
	q := strings.ToLower(strings.TrimSpace(query))
	digits := macDigits(q)
	var rows []portRow
	if m == nil {
		return rows
	}
	for i := range m.Ports {
		p := &m.Ports[i]
		if usedOnly && len(p.Stations) == 0 && p.Neighbour == nil {
			continue
		}
		stations := []*portmap.Station{nil}
		if len(p.Stations) > 0 {
			stations = stations[:0]
			for j := range p.Stations {
				stations = append(stations, &p.Stations[j])
			}
		}
		first := true
		for _, st := range stations {
			if q != "" && !portMatches(p, st, q, digits) {
				continue
			}
			rows = append(rows, portRow{port: p, station: st, first: first})
			first = false
		}
	}
	return rows
}

// portCSV is portMap.js's csvRows: a header, then a line per station with
// every port listed.
func portCSV(m *portmap.Map) [][]string {
	rows := [][]string{{"port", "ifIndex", "alias", "status", "vlan", "neighbour", "uplink", "mac", "station vlan", "ip", "name"}}
	orEmpty := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	for _, p := range m.Ports {
		status, neighbour, uplink := "down", "", ""
		if p.Up {
			status = "up"
		}
		if n := p.Neighbour; n != nil {
			neighbour = strings.TrimSpace(n.Name + " " + n.Port)
		}
		if p.Uplink {
			uplink = "yes"
		}
		base := []string{p.Name, strconv.Itoa(p.IfIndex), p.Alias, status, orEmpty(p.VLAN), neighbour, uplink}
		if len(p.Stations) == 0 {
			rows = append(rows, append(base, "", "", "", ""))
		}
		for _, s := range p.Stations {
			rows = append(rows, append(append([]string(nil), base...), s.MAC, orEmpty(s.VLAN), strings.Join(s.IPs, " "), strings.Join(s.Names, " ")))
		}
	}
	return rows
}

// enabledTargets are the targets getTargetsAsArray gives, with their labels.
func enabledTargets(book *app.TargetBook) ([]string, map[string]string) {
	var list []string
	labels := map[string]string{}
	for _, t := range book.List {
		if t.Enabled {
			list = append(list, t.Address)
			if t.Label != "" {
				labels[t.Address] = t.Label
			}
		}
	}
	return list, labels
}

// targetPick is TargetChips.svelte: a chip per target, ticked when chosen,
// and one button for all or none. Until it is touched every target is
// chosen or none is (every); after, the targets chosen are a list, which a
// target added later is not on.
type targetPick struct {
	every    bool
	explicit bool
	on       map[string]bool
	chips    map[string]*widget.Clickable
	all      widget.Clickable
}

func (p *targetPick) chosen(t string) bool {
	if !p.explicit {
		return p.every
	}
	return p.on[t]
}

// list is the targets chosen, in the order given.
func (p *targetPick) list(targets []string) []string {
	var out []string
	for _, t := range targets {
		if p.chosen(t) {
			out = append(out, t)
		}
	}
	return out
}

func (p *targetPick) pin(targets []string) {
	if p.explicit {
		return
	}
	p.on = map[string]bool{}
	for _, t := range targets {
		p.on[t] = p.every
	}
	p.explicit = true
}

func (p *targetPick) update(gtx C, targets []string, disabled bool) {
	if p.chips == nil {
		p.chips = map[string]*widget.Clickable{}
	}
	for _, t := range targets {
		c := p.chips[t]
		if c == nil {
			c = new(widget.Clickable)
			p.chips[t] = c
		}
		if c.Clicked(gtx) && !disabled {
			p.pin(targets)
			p.on[t] = !p.on[t]
		}
	}
	if p.all.Clicked(gtx) && !disabled {
		every := len(p.list(targets)) < len(targets)
		p.pin(targets)
		for _, t := range targets {
			p.on[t] = every
		}
	}
}

func (u *ui) targetPickView(gtx C, p *targetPick, targets []string, labels map[string]string) D {
	th, tr := u.th, u.tr
	var chips []func(C) D
	for _, t := range targets {
		on, click := p.chosen(t), p.chips[t]
		if click == nil {
			continue
		}
		var check func(C) D
		if on {
			check = func(gtx C) D { return icon.Layout(gtx, "check", 12, th.C.Accent) }
		}
		label := u.anon.shownTarget(labels, t)
		chips = append(chips, func(gtx C) D { return u.chip(gtx, click, label, on, th.C.Accent, false, check) })
	}
	all := tr.T("monitor.targetsNone")
	if len(p.list(targets)) < len(targets) {
		all = tr.T("monitor.targetsAll")
	}
	chips = append(chips, th.Button(&p.all, kit.Ghost, all).Smaller().Layout)
	return kit.Flow(gtx, 6, chips...)
}

// notFileChars is what a file name made from a target does not keep.
var notFileChars = regexp.MustCompile(`[^\w.-]+`)

// portSpeed is speed(): in Gb/s from a thousand Mb/s.
func portSpeed(mbps uint64) string {
	switch {
	case mbps == 0:
		return ""
	case mbps >= 1000:
		return strconv.FormatFloat(float64(mbps)/1000, 'f', -1, 64) + " Gb/s"
	}
	return strconv.FormatUint(mbps, 10) + " Mb/s"
}

func (u *ui) portsUpdate(gtx C, book *app.TargetBook) {
	p := &u.network.ports
	p.targets, p.labels = enabledTargets(book)
	if p.sw.Selected >= len(p.targets) {
		p.sw.Selected = 0
	}
	if i := slices.Index(p.targets, p.want); i >= 0 && !p.scanning {
		p.sw.Selected = i
	}
	p.want = ""
	for address, click := range p.sheets {
		if click.Clicked(gtx) {
			u.openSheet(address, "")
		}
	}
	p.gateways.update(gtx, p.others(), p.scanning)
	if p.scan.Clicked(gtx) && !p.scanning && len(p.targets) > 0 {
		u.mapPorts()
	}
	if p.cancel.Clicked(gtx) && p.scanning {
		go u.app.PortMapCancel()
	}
	if p.usedOnly.Update(gtx) {
		p.shownFor = "\x00"
	}
	for {
		if _, ok := p.query.Update(gtx); !ok {
			break
		}
	}
	if p.csv.Clicked(gtx) && p.result != nil {
		var lines []string
		for _, r := range portCSV(p.result) {
			lines = append(lines, csvRow(r...))
		}
		u.saveExport(export{name: "ports-" + notFileChars.ReplaceAllString(p.mapped, "_") + ".csv", filter: csvFilter,
			data: []byte(strings.Join(lines, "\n"))})
	}
	if key := p.query.Text() + "\x00" + strconv.Itoa(p.version) + "\x00" + strconv.FormatBool(p.usedOnly.Value); key != p.shownFor {
		p.shownFor, p.rows = key, portRows(p.result, p.query.Text(), p.usedOnly.Value)
	}
}

// switchChosen is the target the switch select names.
func (p *portsPage) switchChosen() string {
	if p.sw.Selected < len(p.targets) {
		return p.targets[p.sw.Selected]
	}
	return ""
}

// others are the targets whose ARP caches may be read beside the switch's.
func (p *portsPage) others() []string {
	sw := p.switchChosen()
	var out []string
	for _, t := range p.targets {
		if t != sw {
			out = append(out, t)
		}
	}
	return out
}

func (p *portsPage) chosenGateways() []string { return p.gateways.list(p.others()) }

// mapPorts is scan(): the switch, the gateways chosen, the names looked up
// when asked.
func (u *ui) mapPorts() {
	p := &u.network.ports
	sw, gateways, names := p.switchChosen(), p.chosenGateways(), p.resolveNames.Value
	p.scanning = true
	u.m.clearNetProgress(func(n *netProgress) { n.ports = nil })
	go func() {
		m, err := u.app.MapPorts(sw, gateways, names)
		u.m.post(func() {
			p.scanning = false
			if err == nil {
				p.result, p.mapped = &m, sw
				p.version++
			}
		})
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		}
	}()
}

// portStage is stageText: what the scan is reading.
func (u *ui) portStage(pr *app.PortMapProgress) string {
	if pr == nil {
		return u.tr.T("portmap.progress.switch")
	}
	done := pr.Done + 1
	if pr.Stage == "names" {
		done = pr.Done
	}
	switch pr.Stage {
	case "vlans":
		return u.tr.T("portmap.progress.vlans", "done", done, "total", pr.Total)
	case "gateways":
		return u.tr.T("portmap.progress.gateways", "done", done, "total", pr.Total)
	case "names":
		return u.tr.T("portmap.progress.names", "done", done, "total", pr.Total)
	}
	return u.tr.T("portmap.progress.switch")
}

// portsView is PortMapper.svelte's .tool-section.
func (u *ui) portsView(gtx C) D {
	p := &u.network.ports
	th, tr := u.th, u.tr
	c := th.C
	if len(p.targets) == 0 {
		return th.Card(gtx, 28, func(gtx C) D {
			return layout.Center.Layout(gtx, th.Label(14, c.TextLight, tr.T("portmap.noTargets")).Layout)
		})
	}
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	parts := []layout.FlexChild{layout.Rigid(u.portsSetup)}
	if m := p.result; m != nil {
		parts = append(parts, gap, layout.Rigid(u.portsToolbar))
		var notes []layout.Widget
		if m.Source == "" {
			notes = append(notes, u.note(tr.T("portmap.noStations"), false))
		}
		for _, w := range m.Warnings {
			notes = append(notes, u.note(w, true))
		}
		if len(m.Unplaced) > 0 {
			notes = append(notes, u.note(tr.T("portmap.unplaced", "count", len(m.Unplaced)), false))
		}
		for _, n := range notes {
			parts = append(parts, layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Rigid(n))
		}
		parts = append(parts, gap, layout.Flexed(1, u.portsTable))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// portsSetup is .setup: the switch, the names, Map or Stop, and the ARP
// caches to read.
func (u *ui) portsSetup(gtx C) D {
	p := &u.network.ports
	th, tr := u.th, u.tr
	c := th.C
	names := make([]string, len(p.targets))
	for i, t := range p.targets {
		names[i] = u.anon.shownTarget(p.labels, t)
	}
	action := func(gtx C) D {
		if !p.scanning {
			return th.Button(&p.scan, kit.Primary, tr.T("portmap.scan")).WithIcon("network").Layout(gtx)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 14, c.Muted) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Label(13, c.Muted, u.portStage(u.m.netProgressNow().ports)).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Button(&p.cancel, kit.Secondary, tr.T("portmap.cancel")).WithIcon("square").Layout),
		)
	}
	rows := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		return u.inline(gtx, tr.T("portmap.switch"), func(gtx C) D {
			return kit.Flow(gtx, 14,
				th.Select(&p.sw, names...).Wide(220).Layout,
				th.Checkbox(&p.resolveNames, tr.T("portmap.resolveNames")).Layout,
				action,
			)
		})
	})}
	if others := p.others(); len(others) > 0 {
		rows = append(rows, layout.Rigid(layout.Spacer{Height: 12}.Layout), layout.Rigid(func(gtx C) D {
			return u.inlineTop(gtx, tr.T("portmap.arp"), 3, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return u.targetPickView(gtx, &p.gateways, others, p.labels) }),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("portmap.gatewaysHint")).Wrapped(4).Layout),
				)
			})
		}))
	}
	return th.Card(gtx, 14, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...) })
}

// portsToolbar is .toolbar: what was found and where from, the filter, the
// ports in use, the CSV.
func (u *ui) portsToolbar(gtx C) D {
	p := &u.network.ports
	th, tr := u.th, u.tr
	c := th.C
	m := p.result
	source := ""
	switch m.Source {
	case "q-bridge":
		source = tr.T("portmap.source.q-bridge")
	case "bridge":
		source = tr.T("portmap.source.bridge")
	case "bridge-per-vlan":
		source = tr.T("portmap.source.bridge-per-vlan")
	}
	return kit.Flow(gtx, 14,
		th.Label(13, c.Text, tr.T("portmap.summary", "ports", len(m.Ports), "stations", m.Stations)).Bold().Layout,
		th.Label(12, c.Muted, source).Layout,
		func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(260), gtx.Dp(260)
			return th.Field(&p.query, tr.T("portmap.filter")).WithIcon("search").Layout(gtx)
		},
		th.Checkbox(&p.usedOnly, tr.T("portmap.usedOnly")).Layout,
		th.Button(&p.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout,
	)
}

// portsTable is the table: a port's own cells on its first line, a line per
// station, a port that is down in the muted colour.
func (u *ui) portsTable(gtx C) D {
	p := &u.network.ports
	th, tr := u.th, u.tr
	c := th.C
	rows := p.rows
	if len(rows) == 0 {
		return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
			return layout.Center.Layout(gtx, th.Label(13, c.Muted, tr.T("portmap.nothing")).Layout)
		})
	}
	text := func(r portRow, col int) string {
		switch col {
		case 0:
			if r.first {
				return r.port.Name
			}
		case 1:
			if r.station != nil && r.station.VLAN != 0 {
				return strconv.Itoa(r.station.VLAN)
			}
			if r.first && r.port.VLAN != 0 {
				return strconv.Itoa(r.port.VLAN)
			}
		case 2:
			if n := r.port.Neighbour; r.first && n != nil {
				return strings.TrimSpace(u.anon.shownHost(n.Name) + " " + n.Port)
			}
		case 3:
			if r.station != nil {
				return u.anon.shownMac(r.station.MAC)
			}
		case 4:
			if r.station != nil {
				return strings.Join(mapStrings(r.station.IPs, u.anon.shownAddr), ", ")
			}
		case 5:
			if r.station != nil {
				return strings.Join(mapStrings(r.station.Names, u.anon.shownHost), ", ")
			}
		}
		return ""
	}
	m := kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("portmap.col.port"), Width: 240, Grow: 1, NoSort: true},
			{Title: tr.T("portmap.col.vlan"), Width: 60, End: true, NoSort: true},
			{Title: tr.T("portmap.col.neighbour"), Width: 180, Grow: 1, NoSort: true},
			{Title: tr.T("portmap.col.mac"), Width: 150, Mono: true, NoSort: true},
			{Title: tr.T("portmap.col.ip"), Width: 150, Mono: true, NoSort: true},
			{Title: tr.T("portmap.col.name"), Width: 160, Grow: 2, NoSort: true},
		},
		Rows:    len(rows),
		Version: p.version<<20 ^ len(rows) ^ len(p.query.Text())<<10,
		Key: func(i int) any {
			r := rows[i]
			if r.station == nil {
				return strconv.Itoa(r.port.IfIndex) + "/-"
			}
			return strconv.Itoa(r.port.IfIndex) + "/" + strconv.Itoa(r.station.VLAN) + "/" + r.station.MAC
		},
		Text: func(i, col int) string { return text(rows[i], col) },
		Cell: func(gtx C, i, col int) D {
			r := rows[i]
			fg := c.Text
			if !r.port.Up {
				fg = c.Muted
			}
			switch {
			case col == 0 && r.first:
				return u.portCell(gtx, r.port, fg)
			case col == 2 && r.first && r.port.Neighbour != nil:
				n := r.port.Neighbour
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(13, fg, u.anon.shownHost(n.Name)).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Code(12, c.Muted, n.Port).Layout),
					layout.Rigid(func(gtx C) D {
						if n.Address == "" {
							return D{}
						}
						if p.sheets == nil {
							p.sheets = map[string]*widget.Clickable{}
						}
						return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
							return u.smallIcon(gtx, clickOf(p.sheets, n.Address), sheetIcon, c.Accent)
						})
					}),
				)
			case col == 3 || col == 4:
				return th.Code(13, fg, text(r, col)).Layout(gtx)
			}
			return th.Label(13, fg, text(r, col)).Layout(gtx)
		},
	}
	return th.Table(&p.table, m).Layout(gtx)
}

// portCell is .port: its state's dot, its name, uplink, its alias and its
// speed.
func (u *ui) portCell(gtx C, port *portmap.Port, fg color.NRGBA) D {
	th, tr := u.th, u.tr
	c := th.C
	dot := c.Muted
	if port.Up {
		dot = c.Good
	}
	parts := []layout.FlexChild{
		layout.Rigid(func(gtx C) D { return th.Mark(gtx, dot, 8) }),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Label(13, fg, port.Name).Bold().Layout),
	}
	if port.Uplink {
		parts = append(parts, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(th.Badge(tr.T("portmap.uplink")).Layout))
	}
	for _, s := range []string{port.Alias, portSpeed(port.SpeedMbps)} {
		if s != "" {
			parts = append(parts, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(th.Label(12, c.Muted, s).Layout))
		}
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
}
