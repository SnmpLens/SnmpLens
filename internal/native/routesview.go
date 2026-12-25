package native

import (
	"image/color"
	"net/netip"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/routes"
)

// routesView is the devices to read, how far each is, and their routes.
func (u *ui) routesView(gtx C) D {
	p := &u.network.routes
	th, tr := u.th, u.tr
	c := th.C
	if len(p.targets) == 0 {
		return th.Card(gtx, 28, func(gtx C) D {
			return layout.Center.Layout(gtx, th.Label(14, c.TextLight, tr.T("portmap.noTargets")).Layout)
		})
	}
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	small := layout.Rigid(layout.Spacer{Height: 8}.Layout)
	parts := []layout.FlexChild{layout.Rigid(u.routesSetup)}
	if len(p.devices) == 0 {
		parts = append(parts, gap, layout.Rigid(func(gtx C) D {
			return th.Card(gtx, 28, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(14, c.TextLight, tr.T("native.routes.empty")).Wrapped(2).Layout),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("native.routes.emptyHint")).Wrapped(3).Layout),
				)
			})
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	}
	if len(p.devices) > 1 && len(p.devices) <= pickMany {
		parts = append(parts, gap, layout.Rigid(u.routesDevices))
	}
	for _, n := range u.routesNotes() {
		parts = append(parts, small, layout.Rigid(n))
	}
	if p.found.total > 0 {
		parts = append(parts, gap, layout.Rigid(u.routesToolbar))
		for _, n := range u.addressNotes() {
			parts = append(parts, small, layout.Rigid(n))
		}
		parts = append(parts, small, layout.Flexed(1, u.routesTable))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

func (u *ui) routesSetup(gtx C) D {
	p := &u.network.routes
	th, tr := u.th, u.tr
	run := th.Button(&p.run, kit.Primary, tr.T("native.routes.read")).WithIcon("play").Off(len(p.pick.list(p.targets)) == 0)
	if p.left > 0 {
		run = th.Button(&p.run, kit.Secondary, tr.T("common.stop")).WithIcon("square")
	}
	return th.Card(gtx, 14, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return u.inlineTop(gtx, tr.T("native.routes.devices"), 4, func(gtx C) D {
					return u.targetPickView(gtx, &p.pick, p.book, p.targets, p.labels)
				})
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(func(gtx C) D {
				return kit.Flow(gtx, 12, run.Layout, func(gtx C) D {
					if p.left == 0 {
						return D{}
					}
					read := 0
					for _, d := range p.devices {
						if d.reading {
							read += d.count
						}
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 14, th.C.Muted) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Label(13, th.C.Muted, tr.T("native.routes.reading", "devices", p.left, "routes", read)).Layout),
					)
				})
			}),
		)
	})
}

// routesDevices is a chip a device read: how many routes it has, or that it gave
// none, and only its own when it is pressed.
func (u *ui) routesDevices(gtx C) D {
	p := &u.network.routes
	th, tr := u.th, u.tr
	c := th.C
	chips := make([]func(C) D, len(p.devices))
	for i, d := range p.devices {
		chips[i] = func(gtx C) D {
			name, col := "circle-check", c.Good
			label := u.anon.shownTarget(p.labels, d.device)
			switch {
			case d.reading:
				name, col = "loader-circle", c.Muted
			case d.failed != "" && d.table == nil:
				name, col = "circle-x", c.Bad
			case d.failed != "" || d.stopped || d.table.More || d.table.Unread > 0:
				name, col = "triangle-alert", c.Warn
			case len(d.table.Routes) == 0:
				name, col = "circle-dot", c.Muted
			}
			if d.table != nil {
				label += " · " + tr.T("native.routes.count", "count", len(d.table.Routes))
			}
			return u.chip(gtx, clickOf(p.chips, d.device), label, p.only == d.device, c.Accent, false, func(gtx C) D {
				return icon.Layout(gtx, name, 12, col)
			})
		}
	}
	return kit.Flow(gtx, 6, chips...)
}

// maxNamed is how many devices a note names, and how many of those that failed
// say why.
const maxNamed = 5

// deviceNames are devices as a note lists them.
func (u *ui) deviceNames(devices []string) string {
	p := &u.network.routes
	names := make([]string, 0, maxNamed+1)
	for i, d := range devices {
		if i == maxNamed {
			names = append(names, u.tr.T("native.sheet.others", "count", len(devices)-maxNamed))
			break
		}
		names = append(names, u.anon.shownTarget(p.labels, d))
	}
	return strings.Join(names, ", ")
}

// routesNotes say what is missing of the devices shown.
func (u *ui) routesNotes() []layout.Widget {
	p := &u.network.routes
	tr := u.tr
	var out []layout.Widget
	var none, failed []string
	for _, d := range p.shown() {
		if d.reading {
			continue
		}
		if d.failed != "" {
			if failed = append(failed, d.device); len(failed) <= maxNamed {
				out = append(out, u.note(u.anon.shownTarget(p.labels, d.device)+": "+u.anon.shownText(d.failed), true))
			}
		}
		switch t := d.table; {
		case t == nil:
		case len(t.Routes) == 0 && t.Unread == 0:
			none = append(none, d.device)
		case t.More:
			out = append(out, u.note(tr.T("native.routes.more", "device", u.anon.shownTarget(p.labels, d.device), "max", len(t.Routes)), true))
		case d.stopped:
			out = append(out, u.note(tr.T("native.routes.partial", "device", u.anon.shownTarget(p.labels, d.device)), true))
		}
		if d.table != nil && d.table.Unread > 0 {
			out = append(out, u.note(tr.T("native.routes.unread", "count", d.table.Unread, "device", u.anon.shownTarget(p.labels, d.device)), true))
		}
	}
	if more := len(failed) - maxNamed; more > 0 {
		out = append(out, u.note(tr.T("native.routes.failed", "count", more), true))
	}
	if len(none) > 0 {
		out = append(out, u.note(tr.T("native.routes.none", "count", len(none), "devices", u.deviceNames(none)), false))
	}
	return out
}

func (u *ui) routesToolbar(gtx C) D {
	p := &u.network.routes
	th, tr := u.th, u.tr
	c := th.C
	origins := []string{tr.T("native.routes.anyOrigin")}
	for _, o := range p.origins {
		origins = append(origins, u.originName(o))
	}
	count := tr.T("native.routes.count", "count", p.found.total)
	if n := p.table.Shown(); n != p.found.total {
		count = tr.T("native.routes.shown", "count", n, "total", p.found.total)
	}
	field := func(w unit.Dp, f kit.FieldStyle) func(C) D {
		return func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
			return f.Layout(gtx)
		}
	}
	wrong := strings.TrimSpace(p.find.Text()) != "" && !p.found.address.IsValid()
	parts := []func(C) D{
		th.Label(13, c.Text, count).Bold().Layout,
		field(250, th.Field(&p.find, tr.T("native.routes.address")).WithIcon("route").Wrong(wrong)),
	}
	if p.found.address.IsValid() {
		parts = append(parts, th.Checkbox(&p.onlyHits, tr.T("native.routes.onlyHits")).Layout)
	}
	parts = append(parts,
		field(200, th.Field(&p.table.Search, tr.T("native.sheet.filter")).WithIcon("search")),
		th.Select(&p.origin, origins...).Wide(150).Layout,
		th.Button(&p.again, kit.Tertiary, tr.T("native.sheet.refresh")).WithIcon("refresh-cw").Smaller().Off(p.left > 0).Layout,
		th.Button(&p.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout,
	)
	return kit.Flow(gtx, 12, parts...)
}

// addressNotes say whose the address looked for is, and which devices have no
// route to it.
func (u *ui) addressNotes() []layout.Widget {
	f := &u.network.routes.found
	if !f.address.IsValid() {
		return nil
	}
	shown := u.anon.shownAddr(f.address.String())
	var out []layout.Widget
	if len(f.owners) > 0 {
		out = append(out, u.note(u.tr.T("native.routes.owned", "address", shown, "devices", u.deviceNames(f.owners)), false))
	}
	if len(f.without) > 0 {
		out = append(out, u.note(u.tr.T("native.routes.noRoute", "address", shown, "devices", u.deviceNames(f.without)), true))
	}
	return out
}

// The table's columns. The last two are there when they have something to say.
const (
	routeDevice = iota
	routeDest
	routeHop
	routePort
	routeOrigin
	routeMetric
	routeAge
	routeAS
	routeStatus
)

// shownPrefix is a destination as drawn. The default route is every network, and
// so nobody's to hide.
func (a *anonymizer) shownPrefix(p netip.Prefix) string {
	if p.Bits() == 0 {
		return p.String()
	}
	return a.shownNetwork(p.String())
}

// addressKey orders addresses as numbers, the IPv4 ones first.
func addressKey(a netip.Addr) string {
	switch {
	case !a.IsValid():
		return ""
	case a.Is4():
		return "4 " + a.String()
	}
	return "6 " + a.StringExpanded()
}

func (u *ui) routesTable(gtx C) D {
	p := &u.network.routes
	th, tr := u.th, u.tr
	c := th.C
	rows := p.found.rows
	cols := []int{routeDevice, routeDest, routeHop, routePort, routeOrigin, routeMetric, routeAge}
	if p.found.systems {
		cols = append(cols, routeAS)
	}
	if p.found.unused {
		cols = append(cols, routeStatus)
	}
	all := []kit.TableColumn{
		routeDevice: {Title: tr.T("native.routes.device"), Width: 120, Grow: 1},
		routeDest:   {Title: tr.T("native.routes.destination"), Width: 170, Grow: 1},
		routeHop:    {Title: tr.T("native.routes.nextHop"), Width: 190, Grow: 2},
		routePort:   {Title: tr.T("native.routes.interface"), Width: 110, Grow: 1},
		routeOrigin: {Title: tr.T("native.routes.origin"), Width: 90},
		routeMetric: {Title: tr.T("native.routes.metric"), Width: 70, End: true},
		routeAge:    {Title: tr.T("native.routes.age"), Width: 100, End: true},
		routeAS:     {Title: "AS", Width: 70, End: true},
		routeStatus: {Title: tr.T("native.routes.status"), Width: 105},
	}
	columns := make([]kit.TableColumn, len(cols))
	for i, col := range cols {
		columns[i] = all[col]
	}
	// where is what a route does with a packet when it sends it to no next hop.
	where := func(r routeRow) string {
		switch r.Kind {
		case routes.Direct:
			return tr.T("native.routes.direct")
		case routes.Reject:
			return tr.T("native.routes.reject")
		case routes.Blackhole:
			return tr.T("native.routes.blackhole")
		}
		return u.anon.shownAddr(r.NextHop.String())
	}
	// names are the devices the next hop is an address of, unless that is all
	// that is known of them.
	names := func(r routeRow) string {
		if r.Kind != routes.Via || len(r.via) == 0 {
			return ""
		}
		if name := u.deviceNames(r.via); name != where(r) {
			return name
		}
		return ""
	}
	text := func(r routeRow, col int) string {
		switch col {
		case routeDevice:
			return u.anon.shownTarget(p.labels, r.device)
		case routeDest:
			return u.anon.shownPrefix(r.Dest)
		case routeHop:
			return strings.TrimSpace(where(r) + " " + names(r))
		case routePort:
			return cmpOr(r.Port, strconv.Itoa(r.IfIndex))
		case routeOrigin:
			return u.originName(r.Proto)
		case routeMetric:
			if r.Metric >= 0 {
				return strconv.Itoa(r.Metric)
			}
		case routeAge:
			if r.Age >= 0 {
				return duration(float64(r.Age) * 100)
			}
		case routeAS:
			if r.AS != 0 {
				return strconv.FormatUint(uint64(r.AS), 10)
			}
		case routeStatus:
			if r.Active {
				return tr.T("native.routes.inUse")
			}
			return tr.T("native.routes.notInUse")
		}
		return "—"
	}
	m := kit.TableModel{
		Columns: columns,
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return rows[i].Route },
		Text:    func(i, col int) string { return text(rows[i], cols[col]) },
		SortKey: func(i, col int) string {
			r := rows[i]
			switch cols[col] {
			case routeDest:
				return addressKey(r.Dest.Addr()) + "/" + strconv.Itoa(r.Dest.Bits())
			case routeHop:
				return addressKey(r.NextHop)
			case routeAge:
				return strconv.FormatInt(r.Age, 10)
			case routeMetric:
				return strconv.Itoa(r.Metric)
			}
			return text(r, cols[col])
		},
		Cell: func(gtx C, i, col int) D {
			r := rows[i]
			fg, muted := c.Text, c.TextLight
			if !r.Active {
				fg, muted = c.Muted, c.Muted
			}
			aside := func(first kit.LabelStyle, second string) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(first.Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx C) D {
						gtx.Constraints.Min.X = 0
						return th.Label(12, muted, second).Layout(gtx)
					}))
			}
			switch cols[col] {
			case routeDest:
				label := th.Code(13, fg, text(r, routeDest))
				if r.hit {
					label = label.Bold()
				}
				if r.Dest.Bits() == 0 {
					return aside(label, tr.T("native.routes.default"))
				}
				return label.Layout(gtx)
			case routeHop:
				switch r.Kind {
				case routes.Via:
					if name := names(r); name != "" {
						return aside(th.Code(13, fg, where(r)), name)
					}
					return th.Code(13, fg, where(r)).Layout(gtx)
				case routes.Reject, routes.Blackhole:
					return th.Label(13, c.Warn, where(r)).Layout(gtx)
				}
				return th.Label(13, muted, where(r)).Layout(gtx)
			}
			return th.Label(13, fg, text(r, cols[col])).Layout(gtx)
		},
		Tint: func(i int) (color.NRGBA, bool) {
			if rows[i].hit && !p.onlyHits.Value {
				return kit.Mix(c.Accent, c.Bg, 0.12), true
			}
			return color.NRGBA{}, false
		},
	}
	return th.Table(&p.table, m).Layout(gtx)
}
