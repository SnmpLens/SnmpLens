package native

import (
	"cmp"
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/oui"
)

// ipScanView is the scanner: the form, the progress, and what answered or
// the empty state.
func (u *ui) ipScanView(gtx C) D {
	p := &u.network.ips
	th, tr := u.th, u.tr
	c := th.C
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	parts := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		return th.Card(gtx, 14, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return u.inline(gtx, tr.T("ipScanner.rangeLabel"), th.Field(&p.addresses, tr.T("ipScanner.rangePlaceholder")).Code().Layout)
				}),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(u.ipScanControls),
			)
		})
	})}
	if p.scanning && p.total > 0 {
		parts = append(parts, gap, layout.Rigid(func(gtx C) D {
			return u.progressBar(gtx, float32(p.done)/float32(p.total),
				tr.T("ipScanner.progress", "done", p.done, "total", p.total, "alive", len(p.hosts)))
		}))
	}
	if r := p.report; r != nil && r.EchoError != "" {
		parts = append(parts, gap, layout.Rigid(th.Label(12, c.Warn, tr.T("ipScanner.noEcho", "error", r.EchoError)).Wrapped(3).Layout))
	}
	switch {
	case len(p.hosts) > 0 || len(p.gone) > 0:
		parts = append(parts, gap, layout.Rigid(u.ipScanHeader), layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, u.ipScanBody))
	case !p.scanning:
		title, hint := tr.T("ipScanner.empty"), tr.T("ipScanner.emptyHint")
		if p.report != nil {
			title = tr.T("ipScanner.noneAlive")
		}
		parts = append(parts, gap, layout.Rigid(func(gtx C) D {
			return th.Card(gtx, 28, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(14, c.TextLight, title).Layout),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(th.Label(12, c.Muted, hint).Wrapped(3).Layout),
				)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// ipScanControls are the ports, the timeout, the names, and Scan or Stop.
func (u *ui) ipScanControls(gtx C) D {
	p := &u.network.ips
	th, tr := u.th, u.tr
	timeouts := make([]string, len(ipScanTimeouts))
	for i, d := range ipScanTimeouts {
		if d < time.Second {
			timeouts[i] = strconv.FormatInt(d.Milliseconds(), 10) + " ms"
		} else {
			timeouts[i] = strconv.Itoa(int(d/time.Second)) + " s"
		}
	}
	action := u.toolButton(&p.scan, u.notFromServer(), th.Button(&p.scan, kit.Primary, tr.T("discovery.scan")).WithIcon("search"))
	if p.scanning {
		action = th.Button(&p.stop, kit.Secondary, tr.T("common.stop")).WithIcon("square").Layout
	}
	return kit.Flow(gtx, 12, u.withFrom(
		u.toolField(tr.T("ipScanner.portsLabel"), &p.ports, tr.T("ipScanner.portsPlaceholder")),
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, th.C.TextLight, tr.T("discovery.timeoutLabel")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Select(&p.timeout, timeouts...).Wide(90).Layout),
			)
		},
		th.Checkbox(&p.names, tr.T("ipScanner.names")).Layout,
		th.Checkbox(&p.services, tr.T("native.scan.services")).Layout,
		action,
	)...)
}

// ipScanHeader says how many answered out of how many asked and what changed since an
// earlier scan, and offers the actions on them.
func (u *ui) ipScanHeader(gtx C) D {
	p := &u.network.ips
	th, tr := u.th, u.tr
	total := p.total
	if p.report != nil {
		total = p.report.Scanned
	}
	items := []func(C) D{th.Label(13, th.C.Text, tr.T("ipScanner.aliveCount", "alive", len(p.hosts), "total", total)).Layout}
	if len(p.earlier) > 0 {
		times := make([]string, len(p.earlier))
		for i, k := range p.earlier {
			times[i] = localDate(tr.Locale(), k.At.Local()) + " " + k.At.Local().Format("15:04")
		}
		n := p.counts
		if len(p.changes) > 0 {
			items = append(items, th.Segmented(&p.kinds, tr.T("native.vpn.all", "count", n[scanAll]), tr.T("native.scan.came", "count", n[scanCame]),
				tr.T("native.scan.changed", "count", n[scanChanged]), tr.T("native.scan.gone", "count", n[scanGone])).Layout)
		} else {
			items = append(items, th.Label(13, th.C.Good, tr.T("native.scan.nothingChanged", "time", times[min(p.against.Selected, len(times)-1)])).Layout)
		}
		items = append(items, u.toolSelect(tr.T("native.scan.against"), &p.against, 190, times...))
	}
	items = append(items,
		u.forRole(&p.addAll, accounts.Admin, th.Button(&p.addAll, kit.Tertiary, tr.T("ipScanner.addAll")).WithIcon("plus").Smaller().Off(p.scanning)),
		th.Button(&p.csv, kit.Tertiary, tr.T("results.csv")).WithIcon("download").Smaller().Off(p.scanning).Layout)
	return kit.Flow(gtx, 14, u.saysFrom(p.from, items...)...)
}

// ipScanBody is the table, with the details of the host pressed at its right, or under
// it where there is no room.
func (u *ui) ipScanBody(gtx C) D {
	p := &u.network.ips
	h := p.opened()
	if h == nil {
		return u.ipScanTable(gtx)
	}
	return u.withPane(gtx, &p.side, u.ipScanTable, func(gtx C) D { return u.ipScanDetails(gtx, h) })
}

// The table's columns.
const (
	scanIP = iota
	scanName
	scanChange
	scanMAC
	scanMaker
	scanPing
	scanPorts
	scanIs
	scanActs
)

// ipScanTable is a host per row: beside its details, what these do not leave out alone.
func (u *ui) ipScanTable(gtx C) D {
	p := &u.network.ips
	th, tr := u.th, u.tr
	c := th.C
	rows := p.rows
	labels := map[string]string{}
	if book := u.network.book; book != nil {
		for _, t := range book.List {
			if t.Label != "" {
				labels[t.Address] = t.Label
			}
		}
	}
	for _, h := range rows {
		if p.add[h.IP] == nil {
			p.add[h.IP], p.wake[h.IP], p.wakeTips[h.IP] = new(widget.Clickable), new(widget.Clickable), new(kit.Tip)
		}
	}
	all := [...]kit.TableColumn{
		scanIP:     {ID: "ip", Title: tr.T("discovery.tableIp"), Width: 130, Mono: true},
		scanName:   {ID: "name", Title: tr.T("ipScanner.colName"), Width: 150, Grow: 2},
		scanChange: {ID: "change", Title: tr.T("native.scan.colChange"), Width: 170},
		scanMAC:    {ID: "mac", Title: tr.T("ipScanner.colMac"), Width: 150, Mono: true},
		scanMaker:  {ID: "maker", Title: tr.T("native.scan.colMaker"), Width: 130, Grow: 1},
		scanPing:   {ID: "ping", Title: tr.T("ipScanner.colPing"), Width: 70, End: true},
		scanPorts:  {ID: "ports", Title: tr.T("ipScanner.colPorts"), Width: 130, Grow: 1, Mono: true},
		scanIs:     {ID: "is", Title: tr.T("native.scan.colIs"), Width: 170, Grow: 2},
		scanActs:   {ID: "acts", Width: 160, NoSort: true},
	}
	var cols []int
	for i := range all {
		switch {
		case i == scanChange && len(p.changes) == 0, i == scanIs && !p.asked.Services:
		case (i == scanMAC || i == scanMaker || i == scanActs) && p.opened() != nil:
		default:
			cols = append(cols, i)
		}
	}
	columns := make([]kit.TableColumn, len(cols))
	for i, col := range cols {
		columns[i] = all[col]
	}
	text := func(h ipscan.Host, col int) string {
		switch col {
		case scanIP:
			return u.anon.shownTarget(labels, h.IP)
		case scanName:
			return dashed(u.anon.shownHost(h.Name))
		case scanChange:
			return u.changeText(h.IP)
		case scanMAC:
			return dashed(u.anon.shownMac(h.MAC))
		case scanMaker:
			return dashed(u.cardMaker(h.MAC))
		case scanPing:
			return pingText(h)
		case scanPorts:
			return dashed(portList(h.Ports, ", "))
		case scanIs:
			return dashed(u.anon.shownSaid(whatItIs(h)))
		}
		return ""
	}
	m := kit.TableModel{
		Columns: columns,
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return rows[i].IP },
		Text:    func(i, col int) string { return text(rows[i], cols[col]) },
		Also: func(i int) []string {
			also := []string{rows[i].IP, rows[i].Name, rows[i].MAC, rows[i].Group}
			for _, s := range rows[i].Services {
				also = append(also, append(s.Names, s.Title, s.Says, s.Kind)...)
			}
			return also
		},
		SortKey: func(i, col int) string {
			h := rows[i]
			switch cols[col] {
			case scanIP:
				return fmt.Sprintf("%x", h.Addr.As16())
			case scanPing:
				if !h.Echoed {
					return "~"
				}
				return fmt.Sprintf("%015d", h.RTT.Microseconds())
			case scanPorts:
				if len(h.Ports) == 0 {
					return "~"
				}
				return fmt.Sprintf("%05d", h.Ports[0])
			}
			return text(h, cols[col])
		},
		Cell: func(gtx C, i, col int) D {
			h, col := rows[i], cols[col]
			said := text(h, col)
			change, changed := p.changes[h.IP]
			fg := c.Text
			switch {
			case said == "-", changed && change.Gone && col != scanIP:
				fg = c.Muted
			case col == scanChange && change.MAC != "":
				fg = c.Bad
			case col == scanChange && change.Came:
				fg = c.Accent
			case col == scanChange:
				fg = c.Warn
			}
			switch col {
			case scanActs:
				if changed && change.Gone {
					return D{}
				}
				return u.scannedActs(gtx, h)
			case scanIP:
				return th.Code(13, c.OID, said).Bold().Layout(gtx)
			case scanMAC, scanPorts:
				return th.Code(13, fg, said).Layout(gtx)
			}
			return th.Label(13, fg, said).Layout(gtx)
		},
	}
	return th.Table(&p.table, m).Layout(gtx)
}

// scannedActs are what is done with a host that answers: keep it among the targets, or
// among the machines to wake.
func (u *ui) scannedActs(gtx C, h ipscan.Host) D {
	p := &u.network.ips
	th, tr := u.th, u.tr
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		only(u.may(accounts.Admin), layout.Rigid(th.Button(p.add[h.IP], kit.Ghost, tr.T("discovery.addToTargets")).Smaller().Layout)),
		layout.Rigid(func(gtx C) D {
			if h.MAC == "" {
				return D{}
			}
			return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D {
				return th.Tip(p.wakeTips[h.IP], tr.T("netTools.wakeKeepTip")).Layout(gtx, th.IconButton(p.wake[h.IP], "zap").Smaller().Layout)
			})
		}),
	)
}

// cardMaker is who made a card, by its address, or that nobody did.
func (u *ui) cardMaker(mac string) string {
	if oui.Made(mac) {
		return u.tr.T("native.map.machineMade")
	}
	return u.anon.shownVendor(oui.Maker(mac))
}

// whatItIs is a host by what its ports say that tells the most: the title of its page, or
// else the first that says anything.
func whatItIs(h ipscan.Host) string {
	var says string
	for _, s := range h.Services {
		if s.Title != "" {
			return s.Title
		}
		says = cmp.Or(says, s.Is())
	}
	return says
}

// ipScanDetails is all that is known of a host, and what each of its ports says.
func (u *ui) ipScanDetails(gtx C, h *ipscan.Host) D {
	p := &u.network.ips
	th, tr := u.th, u.tr
	c := th.C
	var lines []fact
	add := func(name, value string) {
		if value != "" {
			lines = append(lines, fact{name, value})
		}
	}
	if name := u.anon.shownHost(h.Name); h.NamedBy != "" {
		add(tr.T("native.scan.name"), tr.T("native.scan.nameBy", "name", name, "how", h.NamedBy))
	} else {
		add(tr.T("native.scan.name"), name)
	}
	add(tr.T("native.scan.group"), u.anon.shownHost(h.Group))
	add(tr.T("ipScanner.colMac"), u.anon.shownMac(h.MAC))
	add(tr.T("native.scan.colMaker"), u.cardMaker(h.MAC))
	if h.Echoed {
		add(tr.T("ipScanner.colPing"), pingText(*h))
		add(tr.T("ipScanner.colTtl"), strconv.Itoa(h.TTL))
	}
	change := p.changes[h.IP]
	if change.Came || change.Gone || change.From != "" {
		add(tr.T("native.scan.colChange"), u.changeText(h.IP))
	}
	add(tr.T("native.scan.opened"), portList(change.Opened, ", "))
	add(tr.T("native.scan.closed"), portList(change.Closed, ", "))
	parts := []layout.Widget{func(gtx C) D { return u.factLines(gtx, lines) }}
	if !change.Gone {
		parts = append(parts, func(gtx C) D {
			return kit.Flow(gtx, 6, th.Button(&p.all, kit.Secondary, tr.T("native.all.run")).WithIcon("circle-check").Smaller().Layout,
				func(gtx C) D { return u.scannedActs(gtx, *h) })
		})
	}
	if change.MAC != "" {
		parts = append(parts, u.note(tr.T("native.scan.anotherWhy", "mac", u.anon.shownMac(change.MAC)), true))
	}
	if len(h.Services) > 0 {
		parts = append(parts, th.Label(13, c.Text, tr.T("native.scan.ports")).Bold().Layout)
		for i := range h.Services {
			s := &h.Services[i]
			if p.looks[s.Port] == nil {
				p.looks[s.Port] = new(widget.Clickable)
			}
			parts = append(parts, func(gtx C) D { return u.serviceLines(gtx, s, p.looks[s.Port]) })
		}
	}
	return u.paneCard(gtx, u.anon.shownAddr(h.IP), &p.close, &p.pane, parts)
}

// serviceLines is what a port says: what it is, then its certificate.
func (u *ui) serviceLines(gtx C, s *ipscan.Service, look *widget.Clickable) D {
	th, tr := u.th, u.tr
	c := th.C
	kind := s.Kind
	if s.TLS {
		kind = strings.TrimSpace(kind + " TLS")
	}
	head := []layout.FlexChild{layout.Rigid(th.Code(13, c.Text, strconv.Itoa(s.Port)).Bold().Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(th.Label(12, c.Muted, strings.ToUpper(kind)).Layout)}
	if s.TLS && u.notFromServer() == "" {
		head = append(head, layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
			layout.Rigid(th.Button(look, kit.Ghost, tr.T("native.scan.look")).WithIcon("search").Smaller().Layout))
	}
	lines := []layout.FlexChild{layout.Rigid(func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, head...) })}
	line := func(size unit.Sp, col color.NRGBA, text string) {
		lines = append(lines, layout.Rigid(th.Label(size, col, u.anon.shownSaid(text)).Wrapped(4).Layout))
	}
	if s.Title != "" {
		line(13, c.Text, s.Title)
	}
	if s.Says != "" {
		line(13, c.TextLight, s.Says)
	}
	if s.To != "" {
		line(12, c.TextLight, tr.T("native.scan.sends", "to", s.To))
	}
	if s.Is() == "" && !s.TLS {
		line(12, c.Muted, tr.T("native.scan.saysNothing"))
	}
	if len(s.Names) > 0 {
		names := make([]string, len(s.Names))
		for i, n := range s.Names {
			names[i] = u.dnsText(n)
		}
		said := []any{"names", strings.Join(names, ", "), "until", s.Until.Local().Format("2006-01-02")}
		text, col := tr.T("native.scan.certificate", said...), c.TextLight
		if s.Until.Before(time.Now()) {
			text, col = tr.T("native.scan.certificateOver", said...), c.Bad
		}
		by := tr.T("native.scan.itself")
		if s.Issuer != "" {
			by = tr.T("native.scan.issuer", "issuer", u.dnsText(s.Issuer))
		}
		line(12, col, text+", "+by)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
}
