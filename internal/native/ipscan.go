package native

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ipscan"
)

// The IP scanner finds what is on a network whether or not it speaks SNMP,
// as an IP scanner does: an echo and a TCP connection to each port asked, a
// host there when any is answered (pkg/ipscan). It is this window's alone —
// the webview is removed before anything is added to it — beside the
// discovery, which finds what answers SNMP.

// ipScanTimeouts are how long a probe waits, 1 s first chosen.
var ipScanTimeouts = []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second}

// defaultScanPorts are the ports first asked: the remote shells, the web,
// file and desktop sharing — what an administrator's network answers on.
const defaultScanPorts = "22,23,80,443,445,3389,8080"

// fallbackRange is offered when this machine has no network of its own.
const fallbackRange = "192.168.1.0/24"

// ipScanPage is the scanner's form, what it found and how far it has got.
type ipScanPage struct {
	init             bool
	addresses, ports widget.Editor
	// offered is the range the program wrote in the form: another takes its place
	// while nobody has typed one.
	offered                 string
	timeout                 kit.Select
	names                   widget.Bool
	scan, stop, addAll, csv widget.Clickable
	add, wake               map[string]*widget.Clickable
	wakeTips                map[string]*kit.Tip
	// gen numbers the scans, so that nothing of one is taken for another's.
	gen      int
	scanning bool
	cancel   context.CancelFunc
	// from is the computer they answered to.
	from int
	// hosts are those that answered, in address order, as they answer and
	// then as the report gives them, with their MACs.
	hosts []ipscan.Host
	// report is the last scan's, once it has ended.
	report      *ipscan.Report
	done, total int
	table       kit.Table
	version     int
}

func (u *ui) ipScanEnsure() {
	p := &u.network.ips
	if p.init {
		return
	}
	p.init = true
	p.addresses.SingleLine, p.addresses.Submit = true, true
	p.ports.SingleLine, p.ports.Submit = true, true
	p.ports.SetText(defaultScanPorts)
	p.timeout.Selected = 2
	p.names.Value = true
	p.add, p.wake, p.wakeTips = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[string]*kit.Tip{}
}

// offerRange writes in the form the network of the computer the scan would leave from.
func (u *ui) offerRange() {
	p := &u.network.ips
	if p.addresses.Text() != p.offered {
		return
	}
	if from, known := u.toolsComputer(); known {
		if r := cmp.Or(from.Network, fallbackRange); r != p.offered {
			p.offered = r
			p.addresses.SetText(r)
		}
	}
}

func (u *ui) ipScanUpdate(gtx C) {
	p := &u.network.ips
	u.ipScanEnsure()
	if !p.scanning {
		u.offerRange()
	}
	if (submitted(gtx, &p.addresses, &p.ports) || p.scan.Clicked(gtx)) && !p.scanning {
		u.startIPScan()
	}
	if p.stop.Clicked(gtx) && p.cancel != nil {
		p.cancel()
	}
	if p.addAll.Clicked(gtx) {
		u.addScanned()
	}
	if p.csv.Clicked(gtx) {
		u.saveIPScan()
	}
	for _, h := range p.hosts {
		if b := p.add[h.IP]; b != nil && b.Clicked(gtx) {
			u.addFound(h.IP, "")
		}
		// Kept while it is awake and its MAC is known: asleep, it answers no
		// scan (nettools.go).
		if b := p.wake[h.IP]; b != nil && b.Clicked(gtx) {
			u.keepMachine(wakeMachine{Name: cmp.Or(h.Name, h.IP), MAC: h.MAC})
		}
	}
}

// startIPScan scans what the form says. The hosts are shown as they answer,
// the progress at most ten times a second, and the report replaces both at
// the end: it carries the MACs, which the system's table gives once every
// probe has been sent.
func (u *ui) startIPScan() {
	p := &u.network.ips
	req := app.IPScanRequest{
		Addresses: strings.TrimSpace(p.addresses.Text()),
		Ports:     p.ports.Text(),
		Timeout:   ipScanTimeouts[p.timeout.Selected],
		Names:     p.names.Value,
	}
	if req.Addresses == "" {
		u.m.tell(message{key: "ipScanner.rangeMissing"}, kit.StateBad)
		return
	}
	if why := u.notFromServer(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.gen++
	gen := p.gen
	p.scanning, p.cancel, p.from, p.hosts, p.report, p.done, p.total = true, cancel, u.leaves(), nil, nil, 0, 0
	p.version++
	tools := u.netTools()
	var last atomic.Int64
	go func() {
		defer cancel()
		rep, err := tools.ScanIPs(ctx, req, func(h ipscan.Host) {
			u.m.post(func() {
				if p.gen == gen && p.scanning {
					i, _ := slices.BinarySearchFunc(p.hosts, h, func(a, b ipscan.Host) int { return a.Addr.Compare(b.Addr) })
					p.hosts = slices.Insert(p.hosts, i, h)
					p.version++
				}
			})
		}, func(done, total int) {
			now := time.Now().UnixMilli()
			if done < total && now-last.Load() < 100 {
				return
			}
			last.Store(now)
			u.m.post(func() {
				if p.gen == gen {
					p.done, p.total = max(p.done, done), total
				}
			})
		})
		switch {
		case err != nil:
			u.m.tell(message{key: "ipScanner.failed", args: []any{"error", u.reason(err)}}, kit.StateBad)
		case rep.Stopped:
			u.m.tell(message{key: "ipScanner.stopped", args: []any{"alive", len(rep.Hosts), "scanned", rep.Scanned}}, kit.StateValue)
		default:
			u.m.tell(message{key: "ipScanner.done", args: []any{"alive", len(rep.Hosts), "total", rep.Total}}, kit.StateGood)
		}
		if err == nil && rep.EchoError != "" {
			u.m.tell(message{key: "ipScanner.noEcho", args: []any{"error", rep.EchoError}}, kit.StateWarn)
		}
		u.m.post(func() {
			if p.gen != gen {
				return
			}
			p.scanning, p.cancel = false, nil
			if err == nil {
				p.report, p.hosts, p.done, p.total = &rep, rep.Hosts, rep.Scanned, rep.Total
			}
			p.version++
		})
	}()
}

// addScanned is the discovery's Add all: every host found the list does not
// hold, in one change, with the default identifiers.
func (u *ui) addScanned() {
	p := &u.network.ips
	added := 0
	err := u.app.ChangeTargets(func(b *app.TargetBook) error {
		for _, h := range p.hosts {
			switch err := b.Add(h.IP, "", "", ""); {
			case err == nil:
				added++
			case !errors.Is(err, app.ErrDuplicateTarget):
				return err
			}
		}
		return nil
	})
	u.network.bookAt = time.Time{}
	switch {
	case err != nil:
		u.failed(err)
	case added == 0:
		u.m.tell(message{key: "ipScanner.allAlreadyInTargets"}, kit.StateValue)
	default:
		u.m.tell(message{key: "discovery.addedMultiple", args: []any{"count", added}}, kit.StateGood)
	}
}

// saveIPScan writes the hosts found as CSV, each cell through csvCell.
func (u *ui) saveIPScan() {
	lines := []string{"IP,Hostname,MAC,Ping(ms),TTL,OpenPorts"}
	for _, h := range u.network.ips.hosts {
		ping, ttl := "", ""
		if h.Echoed {
			ping = strconv.FormatFloat(float64(h.RTT.Microseconds())/1000, 'f', 2, 64)
			ttl = strconv.Itoa(h.TTL)
		}
		lines = append(lines, csvRow(h.IP, h.Name, h.MAC, ping, ttl, portList(h.Ports, " ")))
	}
	u.saveExport(export{name: "ip-scan-" + fileStamp(time.Now()) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}

func portList(ports []int, sep string) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, sep)
}

// pingText is an echo's round trip as the table shows it.
func pingText(h ipscan.Host) string {
	switch {
	case !h.Echoed:
		return "-"
	case h.RTT < time.Millisecond:
		return "<1 ms"
	}
	return strconv.FormatInt(int64(h.RTT.Round(time.Millisecond)/time.Millisecond), 10) + " ms"
}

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
	case len(p.hosts) > 0:
		parts = append(parts, gap, layout.Rigid(u.ipScanHeader), layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, u.ipScanTable))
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
		action,
	)...)
}

// ipScanHeader says how many answered out of how many asked, and offers the
// actions on them.
func (u *ui) ipScanHeader(gtx C) D {
	p := &u.network.ips
	th, tr := u.th, u.tr
	total := p.total
	if p.report != nil {
		total = p.report.Scanned
	}
	return kit.Flow(gtx, 14, u.saysFrom(p.from,
		th.Label(13, th.C.Text, tr.T("ipScanner.aliveCount", "alive", len(p.hosts), "total", total)).Layout,
		u.forRole(&p.addAll, accounts.Admin, th.Button(&p.addAll, kit.Tertiary, tr.T("ipScanner.addAll")).WithIcon("plus").Smaller().Off(p.scanning)),
		th.Button(&p.csv, kit.Tertiary, tr.T("results.csv")).WithIcon("download").Smaller().Off(p.scanning).Layout,
	)...)
}

// ipScanTable is a host per row: its address, its name, its MAC, the echo's
// round trip and TTL, and the ports that accepted a connection.
func (u *ui) ipScanTable(gtx C) D {
	p := &u.network.ips
	th, tr := u.th, u.tr
	c := th.C
	rows := p.hosts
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
	text := func(h ipscan.Host, col int) string {
		switch col {
		case 0:
			return u.anon.shownTarget(labels, h.IP)
		case 1:
			return dashed(u.anon.shownHost(h.Name))
		case 2:
			return dashed(u.anon.shownMac(h.MAC))
		case 3:
			return pingText(h)
		case 4:
			if !h.Echoed || h.TTL == 0 {
				return "-"
			}
			return strconv.Itoa(h.TTL)
		case 5:
			return dashed(portList(h.Ports, ", "))
		}
		return ""
	}
	m := kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("discovery.tableIp"), Width: 130, Mono: true},
			{Title: tr.T("ipScanner.colName"), Width: 150, Grow: 2},
			{Title: tr.T("ipScanner.colMac"), Width: 160, Mono: true},
			{Title: tr.T("ipScanner.colPing"), Width: 70, End: true},
			{Title: tr.T("ipScanner.colTtl"), Width: 50, End: true},
			{Title: tr.T("ipScanner.colPorts"), Width: 140, Grow: 1, Mono: true},
			{Title: "", Width: 150, NoSort: true},
		},
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return rows[i].IP },
		Text:    func(i, col int) string { return text(rows[i], col) },
		Also:    func(i int) []string { return []string{rows[i].IP, rows[i].Name, rows[i].MAC} },
		SortKey: func(i, col int) string {
			h := rows[i]
			switch col {
			case 0:
				return fmt.Sprintf("%x", h.Addr.As16())
			case 3:
				if !h.Echoed {
					return "~"
				}
				return fmt.Sprintf("%015d", h.RTT.Microseconds())
			case 4:
				return fmt.Sprintf("%05d", h.TTL)
			case 5:
				if len(h.Ports) == 0 {
					return "~"
				}
				return fmt.Sprintf("%05d", h.Ports[0])
			}
			return text(h, col)
		},
		Cell: func(gtx C, i, col int) D {
			h := rows[i]
			if col == 6 {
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
			if col == 0 {
				return th.Code(13, c.OID, text(h, col)).Bold().Layout(gtx)
			}
			fg := c.Text
			if text(h, col) == "-" {
				fg = c.Muted
			}
			if col == 2 || col == 5 {
				return th.Code(13, fg, text(h, col)).Layout(gtx)
			}
			return th.Label(13, fg, text(h, col)).Layout(gtx)
		},
		Tint: func(i int) (color.NRGBA, bool) { return color.NRGBA{}, false },
	}
	return th.Table(&p.table, m).Layout(gtx)
}
