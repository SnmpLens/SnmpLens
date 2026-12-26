package native

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/snmp"
)

// networkPageView is DiscoveryPanel.svelte: its sub-tabs, and the one chosen.
func (u *ui) networkPageView(gtx C, f frame) D {
	u.network.defaults = f.head.version
	u.networkUpdate(gtx)
	p := &u.network
	row := make([]kit.Tab, len(netViews))
	for i, key := range netViews {
		row[i] = kit.Tab{Label: u.tr.T(key)}
	}
	d := layout.Inset{Top: 8, Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.th.Tabs(&p.view, row).Layout),
			layout.Rigid(layout.Spacer{Height: 14}.Layout),
			layout.Flexed(1, func(gtx C) D {
				switch p.view.Selected {
				case netIPScan:
					return u.ipScanView(gtx)
				case netPorts:
					return u.portsView(gtx)
				case netTraffic:
					return u.trafficView(gtx)
				case netRoutes:
					return u.routesView(gtx)
				case netVPN:
					return u.vpnView(gtx)
				case netTopology:
					if u.aside.open {
						return u.awayView(gtx)
					}
					return u.topoView(gtx)
				case netPing:
					return u.pingView(gtx)
				case netTraceroute:
					return u.traceView(gtx)
				case netTools:
					return u.toolsView(gtx)
				}
				return u.discoveryView(gtx)
			}),
		)
	})
	if u.watchHere() {
		u.watchView(gtx)
	}
	return d
}

// discoveryView is the discovery's .panel: the form, the progress, and what
// answered or the empty state.
func (u *ui) discoveryView(gtx C) D {
	p := &u.network
	th, tr := u.th, u.tr
	c := th.C
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	parts := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		return th.Card(gtx, 14, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return u.inline(gtx, tr.T("discovery.cidrLabel"), th.Field(&p.cidr, tr.T("discovery.cidrPlaceholder")).Code().Layout)
				}),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(func(gtx C) D { return u.inline(gtx, tr.T("native.discovery.identifiers"), u.discoveryIdentifiers) }),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(u.discoveryControls),
			)
		})
	})}
	if pr := u.m.netProgressNow().disc; p.scanning && pr.Total > 0 {
		parts = append(parts, gap, layout.Rigid(func(gtx C) D {
			return u.progressBar(gtx, float32(pr.Current)/float32(pr.Total), strconv.Itoa(pr.Current)+"/"+strconv.Itoa(pr.Total)+" — "+u.anon.shownAddr(pr.IP))
		}))
	}
	switch {
	case len(p.results) > 0:
		parts = append(parts, gap, layout.Rigid(u.discoveryHeader), layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, u.discoveryTable))
	case !p.scanning:
		parts = append(parts, gap, layout.Rigid(func(gtx C) D {
			return th.Card(gtx, 28, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(14, c.TextLight, tr.T("discovery.empty")).Layout),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("discovery.emptyHint")).Wrapped(3).Layout),
				)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// discoveryIdentifiers are the identifiers a scan may try, each ticked or not:
// the person's own and nothing else, no list of usual communities.
func (u *ui) discoveryIdentifiers(gtx C) D {
	p := &u.network
	checks := []func(C) D{u.th.Checkbox(p.asks[""], u.tr.T("profiles.useDefault")+" · "+p.defaults).Layout}
	for _, pr := range p.profiles {
		checks = append(checks, u.th.Checkbox(p.asks[pr.ID], pr.Name+" · "+pr.Version).Layout)
	}
	return kit.Flow(gtx, 14, checks...)
}

// discoveryControls is .form-row: the timeout and Scan.
func (u *ui) discoveryControls(gtx C) D {
	p := &u.network
	th, tr := u.th, u.tr
	timeouts := make([]string, len(scanTimeouts))
	for i, s := range scanTimeouts {
		timeouts[i] = strconv.Itoa(s) + "s"
	}
	scan := tr.T("discovery.scan")
	if p.scanning {
		scan = tr.T("discovery.scanning")
	}
	ids, communities := p.scanProfiles()
	return u.rows(gtx, 8,
		func(gtx C) D {
			return kit.Flow(gtx, 12,
				u.toolSelect(tr.T("discovery.timeoutLabel"), &p.timeout, 80, timeouts...),
				u.forRole(&p.scan, accounts.Admin, th.Button(&p.scan, kit.Primary, scan).WithIcon("search").Off(p.scanning || len(ids) == 0)),
			)
		},
		func(gtx C) D {
			if u.may(accounts.Admin) {
				return D{}
			}
			return th.Label(12, th.C.Muted, tr.T("native.discovery.theirs")).Wrapped(3).Layout(gtx)
		},
		func(gtx C) D {
			if communities < 2 {
				return D{}
			}
			return th.Label(12, th.C.Warn, tr.T("native.discovery.inClear", "count", communities)).Wrapped(3).Layout(gtx)
		},
	)
}

// progressBar is .progress-section: a bar filled to done, and what it says
// under it.
func (u *ui) progressBar(gtx C, done float32, text string) D {
	c := u.th.C
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			w, h := gtx.Constraints.Max.X, gtx.Dp(6)
			r := image.Rectangle{Max: image.Pt(w, h)}
			kit.Fill(gtx, c.Cell, r, h/2)
			kit.Fill(gtx, c.Accent, image.Rectangle{Max: image.Pt(int(float32(w)*min(max(done, 0), 1)), h)}, h/2)
			return D{Size: r.Max}
		}),
		layout.Rigid(layout.Spacer{Height: 5}.Layout),
		layout.Rigid(u.th.Label(12, c.Muted, text).Layout),
	)
}

// discoveryHeader is .results-header: how many answered, the switch, and
// the actions.
func (u *ui) discoveryHeader(gtx C) D {
	p := &u.network
	th, tr := u.th, u.tr
	reachable, refused := 0, 0
	for _, r := range p.results {
		if r.Reachable {
			reachable++
		}
		if r.AnswersV3 {
			refused++
		}
	}
	return kit.Flow(gtx, 14,
		th.Label(13, th.C.Text, tr.T("discovery.reachableCount", "reachable", reachable, "total", len(p.results))).Layout,
		func(gtx C) D {
			if refused == 0 {
				return D{}
			}
			return th.Label(13, th.C.Warn, tr.T("native.discovery.refusedCount", "count", refused)).Layout(gtx)
		},
		th.Checkbox(&p.reachableOnly, tr.T("discovery.showReachableOnly")).Layout,
		u.forRole(&p.addAll, accounts.Admin, th.Button(&p.addAll, kit.Tertiary, tr.T("discovery.addAllReachable")).WithIcon("plus").Smaller()),
		th.Button(&p.csv, kit.Tertiary, tr.T("results.csv")).WithIcon("download").Smaller().Layout,
	)
}

// discoveryTable is .discovery-table: an address per row, a reachable one
// washed in green and the others faded, each reachable one with its button.
func (u *ui) discoveryTable(gtx C) D {
	p := &u.network
	th, tr := u.th, u.tr
	c := th.C
	rows := p.shownResults()
	labels := map[string]string{}
	for _, t := range p.book.List {
		if t.Label != "" {
			labels[t.Address] = t.Label
		}
	}
	for _, r := range rows {
		if p.add[r.IP] == nil {
			p.add[r.IP] = new(widget.Clickable)
		}
	}
	text := func(r snmp.DiscoveryResult, col int) string {
		switch col {
		case 0:
			return u.anon.shownTarget(labels, r.IP)
		case 1:
			return dashed(u.anon.shownHost(r.SysName))
		case 2:
			return dashed(u.anon.shownVendor(r.Vendor))
		case 3:
			if r.AnswersV3 {
				return tr.T("native.discovery.refused")
			}
			if r.SysDescr == "" && r.Error != "" {
				return r.Error
			}
			return dashed(u.anon.shownDescr(r.SysDescr))
		case 4:
			return dashed(r.SysUpTime)
		case 5:
			return strconv.FormatInt(r.ResponseTime, 10) + "ms"
		case 6:
			if r.Reachable {
				return u.identifiersName(r.Credential)
			}
			return "-"
		}
		return ""
	}
	m := kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("discovery.tableIp"), Width: 120, Mono: true},
			{Title: tr.T("discovery.tableSysName"), Width: 100, Grow: 1},
			{Title: tr.T("discovery.tableVendor"), Width: 90, Grow: 1},
			{Title: tr.T("discovery.tableSysDescr"), Width: 130, Grow: 4},
			{Title: tr.T("discovery.tableSysUpTime"), Width: 110},
			{Title: tr.T("discovery.tableTime"), Width: 65, End: true},
			{Title: tr.T("profiles.identifiers"), Width: 105, Grow: 1},
			{Title: "", Width: 125, NoSort: true},
		},
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return rows[i].IP },
		Text:    func(i, col int) string { return text(rows[i], col) },
		Also:    func(i int) []string { return []string{rows[i].IP, rows[i].SysObjectID, rows[i].Error} },
		SortKey: func(i, col int) string {
			if col == 5 {
				return strconv.FormatInt(1e12+rows[i].ResponseTime, 10)
			}
			return text(rows[i], col)
		},
		Cell: func(gtx C, i, col int) D {
			r := rows[i]
			if col == 7 {
				if !r.Reachable {
					return D{}
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return u.smallIcon(gtx, clickOf(p.sheets, r.IP), sheetIcon, c.TextLight) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					only(u.may(accounts.Admin), layout.Rigid(th.Button(p.add[r.IP], kit.Ghost, tr.T("discovery.addToTargets")).Smaller().Layout)),
				)
			}
			col2 := c.Text
			switch {
			case r.AnswersV3 && (col == 0 || col == 3):
				col2 = c.Warn
			case !r.Reachable:
				col2 = kit.Mix(c.Text, c.Bg, 0.5)
			case col == 0:
				col2 = c.OID
			}
			l := th.Label(13, col2, text(r, col))
			if col == 0 {
				l = th.Code(13, col2, text(r, col)).Bold()
			}
			return l.Layout(gtx)
		},
		Tint: func(i int) (color.NRGBA, bool) {
			if rows[i].Reachable {
				return kit.Mix(c.Good, c.Bg, 0.1), true
			}
			return color.NRGBA{}, false
		},
	}
	return th.Table(&p.table, m).Layout(gtx)
}

// dashed is a cell the webview writes as "-" when there is nothing in it.
func dashed(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// pingStats is .ping-stats: what was sent and received, the loss in red
// when there was any, and the round trips.
func (u *ui) pingStats(gtx C, r network.PingResult) D {
	th, tr := u.th, u.tr
	c := th.C
	// A loss to a tenth: 33.3%, 50%, 0%.
	num := func(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) }
	stat := func(label, value string, bad bool) func(C) D {
		col := c.Text
		if bad {
			col = c.Bad
		}
		return func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Label(11, c.Muted, label).Layout),
				layout.Rigid(layout.Spacer{Height: 2}.Layout),
				layout.Rigid(th.Code(16, col, value).Bold().Layout),
			)
		}
	}
	return kit.Flow(gtx, 20,
		stat(tr.T("network.pingSent"), strconv.Itoa(r.Sent), false),
		stat(tr.T("network.pingReceived"), strconv.Itoa(r.Received), false),
		stat(tr.T("network.pingLoss"), num(r.LossPercent)+"%", r.LossPercent > 0),
		stat(tr.T("network.pingMin"), msText(r.MinMs)+" ms", false),
		stat(tr.T("network.pingAvg"), msText(r.AvgMs)+" ms", false),
		stat(tr.T("network.pingMax"), msText(r.MaxMs)+" ms", false),
	)
}

// toolField is a .form-group of the tools: its label beside its field.
func (u *ui) toolField(label string, ed *widget.Editor, placeholder string) func(C) D {
	return u.toolFieldWide(label, ed, placeholder, 220)
}

// toolFieldWide is a toolField of another width: a port, a size.
func (u *ui) toolFieldWide(label string, ed *widget.Editor, placeholder string, width unit.Dp) func(C) D {
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(u.th.Label(13, u.th.C.TextLight, label).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(width)
				gtx.Constraints.Max.X = gtx.Constraints.Min.X
				return u.th.Field(ed, placeholder).Code().Layout(gtx)
			}),
		)
	}
}

// traceView is the traceroute's .tool-section: the target, the run, and the
// hops as they come.
func (u *ui) traceView(gtx C) D {
	p := &u.network
	th, tr := u.th, u.tr
	c := th.C
	run := tr.T("network.tracerouteRun")
	if p.tracing {
		run = tr.T("network.tracerouteRunning")
	}
	parts := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		return kit.Flow(gtx, 12,
			u.toolField(tr.T("network.tracerouteTarget"), &p.traceTarget, "8.8.8.8"),
			th.Button(&p.trace, kit.Secondary, run).Off(p.tracing || strings.TrimSpace(p.traceTarget.Text()) == "").Layout,
		)
	})}
	if len(p.hops) > 0 {
		hops := p.hops
		text := func(h network.TracerouteHop, col int) string {
			switch col {
			case 0:
				return strconv.Itoa(h.Hop)
			case 1:
				return h.RTT1
			case 2:
				return h.RTT2
			case 3:
				return h.RTT3
			}
			if h.IP == "" {
				return "*"
			}
			return u.anon.shownAddr(h.IP)
		}
		m := kit.TableModel{
			Columns: []kit.TableColumn{
				{Title: tr.T("network.hopNumber"), Width: 50, Mono: true, NoSort: true},
				{Title: tr.T("network.hopRtt1"), Width: 90, Mono: true, NoSort: true},
				{Title: tr.T("network.hopRtt2"), Width: 90, Mono: true, NoSort: true},
				{Title: tr.T("network.hopRtt3"), Width: 90, Mono: true, NoSort: true},
				{Title: tr.T("network.hopIp"), Width: 160, Grow: 1, Mono: true, NoSort: true},
			},
			Rows:    len(hops),
			Version: p.hopVersion,
			Key:     func(i int) any { return i },
			Text:    func(i, col int) string { return text(hops[i], col) },
			Cell: func(gtx C, i, col int) D {
				col2 := c.Text
				if hops[i].Timeout {
					col2 = c.Muted
				}
				return th.Code(13, col2, text(hops[i], col)).Layout(gtx)
			},
		}
		parts = append(parts, layout.Rigid(layout.Spacer{Height: 15}.Layout),
			layout.Flexed(1, th.Table(&p.hopTable, m).Layout))
		if p.tracing {
			parts = append(parts, layout.Rigid(func(gtx C) D {
				return layout.UniformInset(unit.Dp(10)).Layout(gtx, th.Label(13, c.Muted, tr.T("network.tracerouteRunning")+"...").Layout)
			}))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}
