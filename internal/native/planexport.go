package native

import (
	"cmp"
	"fmt"
	"html"
	"image"
	"image/color"
	"math"
	"slices"

	"strings"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// A plan on a file. Whoever is given the file has no window around it to say that it is
// not how the network is: the file says so, whatever is left out of it.

// stampRoom is what the stamp takes over what is drawn, in units.
const stampRoom = 44

func (u *ui) planStampWords() string {
	return u.tr.T("native.plan.word") + " · " + u.tr.T("native.plan.stamp")
}

// planStamp writes, on a picture, that it is of a plan.
func (u *ui) planStamp(gtx C) {
	th := u.th
	c := th.C
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 5, Bottom: 5, Left: 10, Right: 12}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "pencil", 14, c.Accent) }),
			layout.Rigid(layout.Spacer{Width: 7}.Layout),
			layout.Rigid(th.Label(13, c.Accent, u.planStampWords()).Bold().Layout))
	})
	call := m.Stop()
	defer op.Offset(image.Pt(gtx.Dp(mapInset), gtx.Dp(mapInset))).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.1), r, gtx.Dp(6))
	kit.Outline(gtx, c.Accent, r, gtx.Dp(6), max(gtx.Dp(1), 1))
	call.Add(gtx.Ops)
}

// svgStamp is planStamp in an SVG, whose units it is in.
func (u *ui) svgStamp(b *strings.Builder, c kit.Colours, y float64) {
	words := u.planStampWords()
	fmt.Fprintf(b, `<g transform="translate(12 %.0f)"><rect width="%d" height="26" rx="6" fill="%s" stroke="%s"/><text x="12" y="17.5" font-size="13" font-weight="bold" fill="%s">%s</text></g>`+"\n",
		y+10, 24+7*utf8.RuneCountInString(words), hexText(kit.Mix(c.Accent, c.Card, 0.1)), hexText(c.Accent), hexText(c.Accent), html.EscapeString(words))
}

func hexText(col color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B) }

// svgPorts writes the ports of a cable near its ends, as the sheet does.
func svgPorts(b *strings.Builder, c kit.Colours, a, z topoPoint, aPort, zPort string) {
	d := math.Hypot(z.X-a.X, z.Y-a.Y)
	if d < 90 {
		return
	}
	write := func(from, to topoPoint, port string) {
		if port == "" {
			return
		}
		away := min(44+math.Abs(to.X-from.X)/d*3*float64(utf8.RuneCountInString(port)), d*0.42)
		if to.Y > from.Y {
			away = min(away+22*(to.Y-from.Y)/d, d*0.42)
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="10" font-family="monospace" text-anchor="middle" fill="%s" stroke="%s" stroke-width="4" paint-order="stroke">%s</text>`+"\n",
			from.X+(to.X-from.X)/d*away, from.Y+(to.Y-from.Y)/d*away+3.5, hexText(c.Text), hexText(c.Bg), html.EscapeString(port))
	}
	write(a, z, aPort)
	write(z, a, zPort)
}

// svgNote writes what is said of a cable in the middle of it, when it is long enough to be
// seen under it.
func svgNote(b *strings.Builder, c kit.Colours, a, z topoPoint, said string) {
	if wide := 6.2 * float64(utf8.RuneCountInString(said)); math.Hypot(z.X-a.X, z.Y-a.Y) > 60+wide {
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="10.5" font-weight="bold" text-anchor="middle" fill="%s" stroke="%s" stroke-width="4" paint-order="stroke">%s</text>`+"\n",
			(a.X+z.X)/2, (a.Y+z.Y)/2+3.5, hexText(c.Text), hexText(c.Bg), html.EscapeString(said))
	}
}

// planStateID is the state of a device of a plan in a table, which a program reads.
func (p *topoPage) planStateID(d *planDevice) string {
	switch {
	case d.Created && p.listed(d):
		return "target-created"
	case d.Target != "" && !d.Created:
		return "existing-target"
	case d.There:
		return "in-place"
	}
	return "planned"
}

// planValues are the columns of planColumns for a device, as the window shows them: those
// of its target when it refers to one.
func (u *ui) planValues(d *planDevice) []string {
	p, anon := &u.network.topo, &u.anon
	is := *d
	is.Name, is.Address = p.planName(d), cmp.Or(d.Target, d.Address)
	if d.Refers() && p.listed(d) {
		at := p.planAt(d)
		notes := is.Place.Notes
		is.Place.Site, is.Place.Building, is.Place.Floor, is.Place.Room, is.Place.Rack, is.Place.Unit = at.Site, at.Building, at.Floor, at.Room, at.Rack, at.Unit
		is.Place.Notes, is.Asset = notes, u.assetOf(p, d.ID)
	}
	is.Group = u.planGroupName(p.planGroup(d))
	out := make([]string, len(planColumns))
	for i, c := range planColumns {
		v := *c.at(&is)
		switch c.en[0] {
		case "name":
			v = anon.shownHost(v)
		case "address":
			v = anon.shownAddr(v)
		case "subnet":
			if anon.on {
				v = anon.cidr(v)
			}
		case "vendor":
			v = anon.shownVendor(v)
		case "kind", "vlan":
		default:
			v = anon.shownDescr(v)
		}
		out[i] = v
	}
	return out
}

func (u *ui) planGroupName(id string) string {
	if u.network.book == nil {
		return ""
	}
	for _, g := range u.network.book.Groups {
		if g.ID == id {
			return g.Name
		}
	}
	return ""
}

// planDeviceTable is every device of the plan, a line each: under the names a list is read
// by, so that what is written here can be begun from.
func (u *ui) planDeviceTable() [][]string {
	p := &u.network.topo
	head := make([]string, len(planColumns))
	for i, c := range planColumns {
		head[i] = c.en[0]
	}
	rows := [][]string{append(head, "state")}
	n := p.shown().Plan
	for i := range n.Devices {
		rows = append(rows, append(u.planValues(&n.Devices[i]), p.planStateID(&n.Devices[i])))
	}
	slices.SortStableFunc(rows[1:], func(a, b []string) int { return naturalCompare(a[0], b[0]) })
	return rows
}

func (u *ui) planCableTable() [][]string {
	p, anon := &u.network.topo, &u.anon
	rows := [][]string{{"from", "from_port", "to", "to_port", "medium", "state", "notes", "cable_type", "cable_id"}}
	for _, c := range p.shown().Plan.Cables {
		state := "planned"
		if c.There {
			state = "in-place"
		}
		rows = append(rows, []string{p.label(c.A, anon), c.APort, p.label(c.B, anon), c.BPort, c.Media, state, anon.shownDescr(c.Notes), c.CableType, anon.shownSecret(c.CableID)})
	}
	slices.SortStableFunc(rows[1:], func(a, b []string) int {
		return cmp.Or(naturalCompare(a[0], b[0]), naturalCompare(a[2], b[2]))
	})
	return rows
}

// drawioData is what a device of a plan is given in a draw.io drawing.
func (u *ui) drawioData(d *planDevice) string {
	var b strings.Builder
	for i, v := range u.planValues(d) {
		if name := planColumns[i].en[0]; v != "" && name != "name" {
			fmt.Fprintf(&b, ` %s="%s"`, name, html.EscapeString(v))
		}
	}
	fmt.Fprintf(&b, ` state="%s"`, u.network.topo.planStateID(d))
	return b.String()
}

// planSpan is how far what is written of a device goes: half its width and how far under
// its name, in units.
func (u *ui) planSpan(d *planDevice) (half, below float64) {
	said := u.planSays(d, u.network.topo.planState(d))
	if said == "" {
		return 0, 0
	}
	return 2.9 * float64(utf8.RuneCountInString(said)), 15
}

// planFile is the name of a file of a plan.
func planFile(name string) string {
	switch {
	case name == "":
		return "network-plan"
	case strings.Contains(strings.ToLower(name), "plan"):
		return name
	}
	return name + "-plan"
}
