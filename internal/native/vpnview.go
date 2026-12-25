package native

import (
	"image"
	"image/color"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/vpn"
)

const (
	vpnPane    unit.Dp = 380
	minVPNPane unit.Dp = 300
	maxVPNPane unit.Dp = 720
	// vpnRows is what the table keeps beside the details, which go under it in a
	// window with no room for both.
	vpnRows unit.Dp = 480
)

// vpnView is the devices to read, how far each is, and their tunnels.
func (u *ui) vpnView(gtx C) D {
	p := &u.network.vpn
	th, tr := u.th, u.tr
	if len(p.targets) == 0 {
		return th.Card(gtx, 28, func(gtx C) D {
			return layout.Center.Layout(gtx, th.Label(14, th.C.TextLight, tr.T("portmap.noTargets")).Layout)
		})
	}
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	small := layout.Rigid(layout.Spacer{Height: 8}.Layout)
	parts := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		return p.setup(gtx, u, tr.T("native.routes.devices"), tr.T("native.vpn.read"), tr.T("native.vpn.reading", "devices", p.left, "rows", p.counted()))
	})}
	if len(p.devices) == 0 {
		parts = append(parts, gap, layout.Rigid(func(gtx C) D {
			return u.nothingRead(gtx, tr.T("native.vpn.empty"), tr.T("native.vpn.emptyHint"))
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	}
	if len(p.devices) > 1 && len(p.devices) <= pickMany {
		parts = append(parts, gap, layout.Rigid(func(gtx C) D {
			return p.chipsView(gtx, u, func(t *vpn.Table) (string, bool, bool) {
				n, _ := t.Count(vpn.Tunnel)
				return tr.T("native.vpn.count", "count", n), !t.More && t.Unread == 0, len(t.Entries) > 0
			})
		}))
	}
	for _, n := range u.vpnNotes() {
		parts = append(parts, small, layout.Rigid(n))
	}
	if p.found.counts[vpnAll] > 0 {
		parts = append(parts, gap, layout.Rigid(u.vpnToolbar))
		for _, n := range u.vpnAddressNotes() {
			parts = append(parts, small, layout.Rigid(n))
		}
		parts = append(parts, small, layout.Flexed(1, u.vpnBody))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// vpnNotes say what is missing of the devices shown: a device whose tables are
// empty and one with none of those read are two things, and neither has failed.
func (u *ui) vpnNotes() []layout.Widget {
	p := &u.network.vpn
	tr := u.tr
	out := p.failures(u)
	var none, unknown []string
	upOnly := false
	for _, d := range p.shown() {
		t := d.table
		if d.reading || t == nil {
			continue
		}
		name := u.anon.shownTarget(p.labels, d.device)
		switch {
		case d.failed != "":
		case d.stopped:
			out = append(out, u.note(tr.T("native.vpn.partial", "device", name), true))
		case t.Family == "":
			unknown = append(unknown, d.device)
		case len(t.Entries) == 0 && t.Unread == 0:
			none = append(none, d.device)
		}
		if t.More {
			out = append(out, u.note(tr.T("native.vpn.more", "device", name), true))
		}
		if t.Unread > 0 {
			out = append(out, u.note(tr.T("native.routes.unread", "count", t.Unread, "device", name), true))
		}
		for _, f := range vpn.Families {
			upOnly = upOnly || f.UpOnly && f.Name == t.Family
		}
	}
	if len(none) > 0 {
		out = append(out, u.note(tr.T("native.vpn.none", "count", len(none), "devices", u.deviceNames(p.labels, none)), false))
	}
	if len(unknown) > 0 {
		out = append(out, u.note(tr.T("native.vpn.unknown", "count", len(unknown), "devices", u.deviceNames(p.labels, unknown)), false))
	}
	if upOnly {
		out = append(out, u.note(tr.T("native.vpn.upOnly"), false))
	}
	return out
}

func (u *ui) vpnToolbar(gtx C) D {
	p := &u.network.vpn
	th, tr := u.th, u.tr
	n := p.found.counts
	field := func(w unit.Dp, f kit.FieldStyle) func(C) D {
		return func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
			return f.Layout(gtx)
		}
	}
	wrong := strings.TrimSpace(p.find.Text()) != "" && !p.found.address.IsValid()
	parts := []func(C) D{
		th.Segmented(&p.kinds, tr.T("native.vpn.all", "count", n[vpnAll]), tr.T("native.vpn.ikes", "count", n[vpnIKE]), tr.T("native.vpn.tunnels", "count", n[vpnTunnels]),
			tr.T("native.vpn.sas", "count", n[vpnSAs]), tr.T("native.vpn.downs", "count", n[vpnDown])).Layout,
		field(260, th.Field(&p.find, tr.T("native.vpn.address")).WithIcon("route").Wrong(wrong)),
	}
	if p.found.address.IsValid() {
		parts = append(parts, th.Checkbox(&p.onlyHits, tr.T("native.vpn.onlyHits")).Layout)
	}
	parts = append(parts,
		field(180, th.Field(&p.table.Search, tr.T("native.sheet.filter")).WithIcon("search")),
		th.Button(&p.again, kit.Tertiary, tr.T("native.sheet.refresh")).WithIcon("refresh-cw").Smaller().Off(p.left > 0).Layout,
		th.Button(&p.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout,
	)
	return kit.Flow(gtx, 12, parts...)
}

// vpnAddressNotes say whose the address looked for is, which devices have no
// tunnel for it, and when a tunnel's networks do not say it all.
func (u *ui) vpnAddressNotes() []layout.Widget {
	p := &u.network.vpn
	f := &p.found
	if !f.address.IsValid() {
		return nil
	}
	shown := u.anon.shownAddr(f.address.String())
	var out []layout.Widget
	if len(f.owners) > 0 {
		out = append(out, u.note(u.tr.T("native.routes.owned", "address", shown, "devices", u.deviceNames(p.labels, f.owners)), false))
	}
	if len(f.without) > 0 {
		out = append(out, u.note(u.tr.T("native.vpn.noTunnel", "address", shown, "devices", u.deviceNames(p.labels, f.without)), true))
	}
	if f.routed {
		out = append(out, u.note(u.tr.T("native.vpn.routed"), false))
	}
	return out
}

// vpnBody is the table, with the details of the row pressed at its right, or
// under it where there is no room.
func (u *ui) vpnBody(gtx C) D {
	p := &u.network.vpn
	row := p.opened()
	if row == nil {
		return u.vpnTable(gtx)
	}
	size := gtx.Constraints.Max
	pane := func(gtx C) D { return u.vpnDetails(gtx, *row) }
	if size.X < gtx.Dp(vpnRows+minVPNPane) {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(0.5, u.vpnTable),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(0.5, pane))
	}
	room := size.X - gtx.Dp(vpnRows)
	p.side.update(gtx, vpnPane, minVPNPane, maxVPNPane, gtx.Metric.PxToDp(room), true)
	right := p.side.widthIn(gtx, vpnPane, room)
	gap := gtx.Dp(12)
	d := layout.Flex{}.Layout(gtx,
		layout.Flexed(1, u.vpnTable),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(right-gap, size.Y))
			return pane(gtx)
		}))
	p.side.between(gtx, u.th, size.X-right+gap/2, size.Y, right)
	return d
}

// The table's columns.
const (
	vpnDevice = iota
	vpnWhat
	vpnName
	vpnPeer
	vpnNetworks
	vpnState
	vpnSince
	vpnIn
	vpnOut
)

// entryKind is what a row is.
func (u *ui) entryKind(e *vpn.Entry) string {
	switch {
	case e.Kind == vpn.IKE:
		return u.tr.T("native.vpn.ike")
	case e.Kind == vpn.SA && e.Way == vpn.Inbound:
		return u.tr.T("native.vpn.inbound")
	case e.Kind == vpn.SA:
		return u.tr.T("native.vpn.outbound")
	case e.Dialup:
		return u.tr.T("native.vpn.dialup")
	}
	return u.tr.T("native.vpn.tunnel")
}

// entryName is a row's own name: what it is configured as, an SA's SPI, or the
// number its device gives it.
func (u *ui) entryName(e *vpn.Entry) string {
	switch {
	case e.Kind == vpn.SA:
		return spi(e.SPI)
	case e.Name == "":
		return "#" + e.ID
	case e.Part == "" || e.Part == e.Name:
		return u.anon.shownHost(e.Name)
	}
	return u.anon.shownHost(e.Name) + " / " + u.anon.shownHost(e.Part)
}

// shownRange is one side of a selector as drawn. Every address there is belongs
// to nobody, and is not hidden.
func (u *ui) shownRange(r vpn.Range) string {
	p, ok := r.Prefix()
	switch {
	case !r.From.IsValid():
		return ""
	case ok && p.Bits() == 0, !u.anon.on:
		return r.String()
	case r.From == r.To:
		return u.anon.shownAddr(r.From.String())
	case ok:
		return u.anon.shownPrefix(p)
	}
	return u.anon.shownAddr(r.From.String()) + "-" + u.anon.shownAddr(r.To.String())
}

// stateWord is a row's state and its colour. A dial-up tunnel is listed while it
// is connected, and its table says no more.
func (u *ui) stateWord(e *vpn.Entry) (string, color.NRGBA) {
	c := u.th.C
	switch e.State {
	case vpn.Up:
		return u.tr.T("native.vpn.up"), c.Good
	case vpn.Down:
		return u.tr.T("native.vpn.down"), c.Bad
	case vpn.Expiring:
		return u.tr.T("native.vpn.expiring"), c.Warn
	}
	if e.Dialup {
		return u.tr.T("native.vpn.connected"), c.TextLight
	}
	return cmpOr(e.Status.String(), "—"), c.Muted
}

// carried is a count of octets as drawn.
func carried(n *uint64) string {
	if n == nil {
		return "—"
	}
	return octetsText(*n)
}

func octetsText(n uint64) string {
	return scaleTo(float64(n), 1024, []string{"B", "KiB", "MiB", "GiB", "TiB"}, "", 1, nil)
}

func (u *ui) vpnTable(gtx C) D {
	p := &u.network.vpn
	th, tr := u.th, u.tr
	c := th.C
	rows := p.found.rows
	// Sorted, a row is no longer under the one it belongs to.
	nested := !p.table.Sort.On
	name := tr.T("native.vpn.number")
	if p.found.named {
		name = tr.T("native.vpn.name")
	}
	columns := []kit.TableColumn{
		vpnDevice:   {ID: "device", Title: tr.T("native.routes.device"), Width: 100, Grow: 1},
		vpnWhat:     {ID: "what", Title: tr.T("native.vpn.type"), Width: 155},
		vpnName:     {ID: "name", Title: name, Width: 140, Grow: 2},
		vpnPeer:     {ID: "peer", Title: tr.T("native.vpn.peer"), Width: 150, Grow: 1},
		vpnNetworks: {ID: "networks", Title: tr.T("native.vpn.networks"), Width: 210, Grow: 2},
		vpnState:    {ID: "state", Title: tr.T("native.vpn.state"), Width: 108},
		vpnSince:    {ID: "since", Title: tr.T("native.vpn.since"), Width: 90, End: true},
		vpnIn:       {ID: "in", Title: tr.T("native.vpn.in"), Width: 78, End: true},
		vpnOut:      {ID: "out", Title: tr.T("native.vpn.out"), Width: 78, End: true},
	}
	// aside is what is said beside the other end's address: the target it is, or
	// the name it gave.
	aside := func(r vpnRow) string {
		if len(r.peers) > 0 {
			if name := u.deviceNames(p.labels, r.peers); name != u.anon.shownAddr(r.Remote.String()) {
				return name
			}
			return ""
		}
		return u.anon.shownHost(r.RemoteName)
	}
	text := func(r vpnRow, col int) string {
		switch col {
		case vpnDevice:
			return u.anon.shownTarget(p.labels, r.device)
		case vpnWhat:
			return u.entryKind(r.Entry)
		case vpnName:
			return u.entryName(r.Entry)
		case vpnPeer:
			if r.Remote.IsValid() {
				return strings.TrimSpace(u.anon.shownAddr(r.Remote.String()) + " " + aside(r))
			}
			return aside(r)
		case vpnNetworks:
			all := make([]string, len(r.Selectors))
			for i, s := range r.Selectors {
				all[i] = selectorText(s, u.shownRange)
			}
			return strings.Join(all, ", ")
		case vpnState:
			word, _ := u.stateWord(r.Entry)
			return word
		case vpnSince:
			if r.Active >= 0 {
				return duration(float64(r.Active) * 100)
			}
			return ""
		case vpnIn, vpnOut:
			n := r.In
			if col == vpnOut {
				n = r.Out
			}
			if n == nil && r.Kind == vpn.SA {
				return ""
			}
			return carried(n)
		}
		return ""
	}
	m := kit.TableModel{
		Columns: columns,
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return rows[i].key() },
		Text:    func(i, col int) string { return text(rows[i], col) },
		SortKey: func(i, col int) string {
			r := rows[i]
			switch col {
			case vpnPeer:
				return addressKey(r.Remote)
			case vpnNetworks:
				if len(r.Selectors) > 0 {
					return addressKey(r.Selectors[0].Remote.From)
				}
				return ""
			case vpnSince:
				return strconv.FormatInt(r.Active, 10)
			case vpnIn, vpnOut:
				n := r.In
				if col == vpnOut {
					n = r.Out
				}
				if n == nil {
					return "-1"
				}
				return strconv.FormatUint(*n, 10)
			}
			return text(r, col)
		},
		Cell: func(gtx C, i, col int) D {
			r := rows[i]
			shown := text(r, col)
			beside := func(first kit.LabelStyle, second string) D {
				if second == "" {
					return first.Layout(gtx)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(first.Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx C) D {
						gtx.Constraints.Min.X = 0
						return th.Label(12, c.TextLight, second).Layout(gtx)
					}))
			}
			switch col {
			case vpnWhat:
				in := unit.Dp(0)
				if nested {
					in = unit.Dp(16 * r.level)
				}
				return layout.Inset{Left: in}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, vpnIcon(r.Entry), 14, c.Muted) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, th.Label(13, c.Text, shown).Layout))
				})
			case vpnName:
				if r.Name == "" {
					return th.Code(13, c.Text, shown).Layout(gtx)
				}
				label := th.Label(13, c.Text, shown)
				if r.hit {
					label = label.Bold()
				}
				return label.Layout(gtx)
			case vpnPeer:
				if r.Remote.IsValid() {
					return beside(th.Code(13, c.Text, u.anon.shownAddr(r.Remote.String())), aside(r))
				}
				return th.Label(13, c.TextLight, shown).Layout(gtx)
			case vpnNetworks:
				if len(r.Selectors) == 0 {
					return D{}
				}
				more := ""
				if n := len(r.Selectors) - 1; n > 0 {
					more = "+" + strconv.Itoa(n)
				}
				return beside(th.Code(12, c.Text, selectorText(r.Selectors[0], u.shownRange)), more)
			case vpnState:
				_, col := u.stateWord(r.Entry)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(8)
						paint.FillShape(gtx.Ops, col, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Flexed(1, th.Label(13, c.Text, shown).Layout))
			case vpnIn, vpnOut:
				fg := c.Text
				if s := silence(r.Entry); s == nothingAtAll || col == vpnIn && s == nothingIn || col == vpnOut && s == nothingOut {
					fg = c.Warn
				}
				return th.Label(13, fg, shown).Layout(gtx)
			}
			return th.Label(13, c.Text, shown).Layout(gtx)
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

// vpnIcon is what a row is, drawn.
func vpnIcon(e *vpn.Entry) string {
	switch {
	case e.Kind == vpn.IKE:
		return "key-round"
	case e.Kind == vpn.SA && e.Way == vpn.Inbound:
		return "download"
	case e.Kind == vpn.SA:
		return "upload"
	}
	return "shield"
}
