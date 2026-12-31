package native

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"html"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/vpn"
)

// drawioOf is the map as a draw.io drawing: each device a shape that keeps its
// links when it is moved, with what is known of it as its data, and each group a
// box under them. In the light colours, since the page there is white.
//
// No text is given as HTML, which is what draw.io takes a label for when it is
// told so: what a device calls itself is anybody's.
func (u *ui) drawioOf() string {
	p, th, anon := &u.network.topo, u.th, &u.anon
	dark := th.C.Dark
	th.SetDark(false)
	defer th.SetDark(dark)
	c := th.C
	low, _ := u.mapSpan(false)
	hex := func(col color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B) }
	num := func(f float64) string { return strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64) }
	esc := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, `<mxfile host="SnmpLens"><diagram id="map" name="%s"><mxGraphModel grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="0" math="0" shadow="0"><root><mxCell id="0"/><mxCell id="1" parent="0"/>`+"\n",
		esc(u.mapName(p.shown())))
	box := func(x, y, w, h float64) string {
		return fmt.Sprintf(`<mxGeometry x="%s" y="%s" width="%s" height="%s" as="geometry"/>`, num(x-low.X), num(y-low.Y), num(w), num(h))
	}
	still := *p
	still.motion = mapMotion{pos: p.pos}
	for i, a := range still.areas(time.Time{}) {
		if a.fold != nil || len(a.corners) == 0 {
			continue
		}
		from, to := a.corners[0], a.corners[0]
		for _, q := range a.corners {
			from, to = topoPoint{min(from.X, q.X), min(from.Y, q.Y)}, topoPoint{max(to.X, q.X), max(to.Y, q.Y)}
		}
		name, own := u.groupWords(a.group.key)
		if own != "" {
			name += "  " + own
		}
		hue := p.hueOf(a.group.key, c)
		fmt.Fprintf(&b, `<mxCell id="g%d" value="%s" style="rounded=1;arcSize=6;whiteSpace=wrap;verticalAlign=top;fontStyle=1;fillColor=%s;fillOpacity=25;strokeColor=%s;fontColor=%s;" vertex="1" parent="1">%s</mxCell>`+"\n",
			i, esc(name), hex(kit.Mix(hue, c.Bg, 0.35)), hex(hue), hex(c.Text), box(from.X-a.pad, from.Y-a.pad-14, to.X-from.X+2*a.pad, to.Y-from.Y+2*a.pad+14))
	}
	ids := map[string]string{}
	for i := range p.graph.Nodes {
		n := &p.graph.Nodes[i]
		q := p.pos[n.ID]
		if q == nil {
			continue
		}
		id := "d" + strconv.Itoa(i)
		ids[n.ID] = id
		r, name, said := p.radiusOf(n.ID), "", ""
		picture := ""
		if f := p.folds[n.ID]; f != nil {
			name = u.groupTitle(f.key) + " (" + strconv.Itoa(len(f.ids)) + ")"
			hue := p.hueOf(f.key, c)
			picture = fmt.Sprintf(`<circle r="%.1f" fill="%s" stroke="%s" stroke-width="3"/><text y="%.1f" font-family="sans-serif" font-size="%.1f" font-weight="bold" text-anchor="middle" fill="%s">%d</text>`,
				r-2, hex(kit.Mix(hue, c.Card, 0.22)), hex(hue), r*0.22, r*0.62, hex(c.Text), len(f.ids))
		} else {
			name = p.nameOf(n, anon)
			ring, dash := c.Muted, ""
			d := p.shown().Plan.device(n.ID)
			switch {
			case d != nil:
				if ring, _ = ringColours(p.planState(d), c); p.planState(d) == mapPlanned {
					dash = ` stroke-dasharray="4 3"`
				}
			case p.core[n.ID]:
				ring = c.Accent
			}
			glyph, _ := icon.SVG(topoKindIcon(n.Kind))
			side := r * iconPart
			picture = fmt.Sprintf(`<%s fill="%s" stroke="%s" stroke-width="2"%s/><svg x="%.1f" y="%.1f" width="%.1f" height="%.1f" viewBox="0 0 24 24" fill="none" stroke="%s" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">%s</svg>`,
				svgShape(shapeOf(n.Kind), r-1.5), hex(c.Card), hex(ring), dash, -side/2, -side/2, side, side, hex(c.Text), glyph)
			if d != nil {
				said = u.drawioData(d)
			}
			for _, field := range [][2]string{{"address", anon.shownAddr(n.Address)}, {"kind", n.Kind}, {"vendor", anon.shownVendor(n.Vendor)},
				{"description", anon.shownDescr(n.Descr)}, {"location", anon.shownDescr(n.Location)}} {
				if field[1] != "" && d == nil {
					said += fmt.Sprintf(` %s="%s"`, field[0], esc(field[1]))
				}
			}
		}
		// A square on its corner reaches past its circle.
		reach := r * diamondReach
		picture = fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%.1f" height="%.1f" viewBox="%.1f %.1f %.1f %.1f">%s</svg>`,
			2*reach, 2*reach, -reach, -reach, 2*reach, 2*reach, picture)
		// A semicolon ends a part of a style: draw.io leaves out the ";base64" of
		// the address.
		fmt.Fprintf(&b, `<object label="%s"%s id="%s"><mxCell style="shape=image;imageAspect=0;aspect=fixed;verticalLabelPosition=bottom;verticalAlign=top;spacingTop=-2;fontColor=%s;labelBackgroundColor=%s;image=data:image/svg+xml,%s;" vertex="1" parent="1">%s</mxCell></object>`+"\n",
			esc(name), said, id, hex(c.Text), hex(c.Bg), base64.StdEncoding.EncodeToString([]byte(picture)), box(q.X-reach, q.Y-reach, 2*reach, 2*reach))
	}
	for i := range p.graph.Links {
		l := &p.graph.Links[i]
		if ids[l.A] == "" || ids[l.B] == "" {
			continue
		}
		look := p.lookOf(i, c)
		col, width, dash, said := look.col, (look.first+look.last)/2, "", ""
		switch {
		case l.Tunnel != nil:
			col, width, dash, said = c.Accent, 3, "dashed=1;dashPattern=6 3;", "VPN"
		case l.Session != nil:
			col, width, dash, said = protocolColour(l.Session.Protocol, c), 1.5, "curved=1;dashed=1;dashPattern=2 3;", strings.ToUpper(l.Session.Protocol)
		case p.planned() && look.dash > 0:
			dash = fmt.Sprintf("dashed=1;dashPattern=%g %g;", look.dash, look.gap)
		case l.Supposed || l.Lost || !l.Both:
			dash = "dashed=1;"
		}
		if l.Cable != nil && l.Cable.Mbps > 0 {
			said = speedText(l.Cable.Mbps)
		}
		said = joinWords([]string{said, u.noteWords(p.cableSaid(*l).CableNote)})
		fmt.Fprintf(&b, `<mxCell id="l%d" value="%s" style="endArrow=none;rounded=0;fontSize=9;strokeWidth=%s;strokeColor=%s;%s" edge="1" parent="1" source="%s" target="%s"><mxGeometry relative="1" as="geometry"/></mxCell>`+"\n",
			i, esc(said), num(max(width, 1)), hex(col), dash, ids[l.A], ids[l.B])
		for _, end := range []struct{ id, port, at string }{{"a", l.APort, "-0.6"}, {"b", l.BPort, "0.6"}} {
			if end.port != "" && l.Wired() {
				fmt.Fprintf(&b, `<mxCell id="l%d%s" value="%s" style="edgeLabel;align=center;verticalAlign=middle;resizable=0;points=[];fontSize=9;" vertex="1" connectable="0" parent="l%d"><mxGeometry x="%s" relative="1" as="geometry"/></mxCell>`+"\n",
					i, end.id, esc(end.port), i, end.at)
			}
		}
	}
	if p.planned() {
		fmt.Fprintf(&b, `<mxCell id="plan" value="%s" style="rounded=1;whiteSpace=nowrap;autosize=1;fontStyle=1;spacing=6;fillColor=%s;strokeColor=%s;fontColor=%s;" vertex="1" parent="1"><mxGeometry x="0" y="0" width="%d" height="28" as="geometry"/></mxCell>`+"\n",
			esc(u.planStampWords()), hex(kit.Mix(c.Accent, c.Card, 0.1)), hex(c.Accent), hex(c.Accent), 24+7*utf8.RuneCountInString(u.planStampWords()))
	}
	b.WriteString("</root></mxGraphModel></diagram></mxfile>\n")
	return b.String()
}

// deviceTable is every device of the map, those a group or a switch stands for
// included: a line each, under a line of titles.
func (u *ui) deviceTable() [][]string {
	p, anon := &u.network.topo, &u.anon
	if p.planned() {
		return u.planDeviceTable()
	}
	was := p.book
	if u.network.book != nil {
		p.book = bookOf(u.network.book)
	}
	found, _, places := p.placesOf(p.all, topology.ByRack)
	p.book = was
	sites := map[string]string{} // that of what it is plugged into for a device that says none
	for _, o := range found {
		for _, id := range o.Nodes {
			sites[id] = o.Name
		}
	}
	nets := map[string][]string{}
	for i := range p.nets {
		for _, id := range slices.Concat(p.nets[i].Nodes, p.nets[i].Routers) {
			prefix := p.nets[i].Prefix
			if anon.on {
				prefix = anon.cidr(prefix)
			}
			if !slices.Contains(nets[id], prefix) {
				nets[id] = append(nets[id], prefix)
			}
		}
	}
	rows := [][]string{{"name", "address", "kind", "state", "alerts", "vendor", "description", "networks", "location", "site", "building", "floor", "room", "rack", "unit", "asset"}}
	for i := range p.all.Nodes {
		n := &p.all.Nodes[i]
		at := places[n.ID]
		row := []string{p.nameOf(n, anon), anon.shownAddr(n.Address), n.Kind, stateID(p.stateOf(n)), "", anon.shownVendor(n.Vendor), anon.shownDescr(n.Descr),
			strings.Join(nets[n.ID], " "), anon.shownDescr(n.Location)}
		if total := p.alerts[n.ID].Total; total > 0 {
			row[4] = strconv.Itoa(total)
		}
		for _, part := range []string{cmp.Or(at.Site, sites[n.ID]), at.Building, at.Floor, at.Room, at.Rack, at.Unit} {
			row = append(row, anon.shownDescr(part))
		}
		rows = append(rows, append(row, anon.shownDescr(u.assetOf(p, n.ID))))
	}
	slices.SortStableFunc(rows[1:], func(a, b []string) int { return naturalCompare(a[0], b[0]) })
	return rows
}

// stateID is a device's state in a table, which a program reads.
func stateID(s mapState) string {
	switch s {
	case mapAnswers:
		return "answers"
	case mapAlerted:
		return "alerts"
	case mapSilent:
		return "silent"
	case mapUnasked:
		return "not-asked"
	case mapPlanned, mapExisting, mapCreated:
		return "plan"
	}
	return "heard"
}

// linkTable is every link of the map, the tunnels and the sessions its layers
// have found included.
func (u *ui) linkTable() [][]string {
	p, anon := &u.network.topo, &u.anon
	if p.planned() {
		return u.planCableTable()
	}
	rows := [][]string{{"from", "from_port", "to", "to_port", "type", "protocol", "state", "mbps", "medium", "aggregate", "vlans", "native_vlan", "stp", "cable_type", "cable_id"}}
	for i := range p.all.Links {
		l := &p.all.Links[i]
		row := make([]string, len(rows[0]))
		row[0], row[1], row[2], row[3], row[5] = p.label(l.A, anon), l.APort, p.label(l.B, anon), l.BPort, l.Protocol
		switch {
		case l.Tunnel != nil:
			row[4], row[5] = "tunnel", ""
			row[6] = map[vpn.Health]string{vpn.Untold: "unknown", vpn.Works: "up", vpn.Partly: "partly", vpn.Stopped: "down", vpn.Unlisted: "gone"}[l.Tunnel.Health]
		case l.Session != nil:
			row[4], row[5] = "session", l.Session.Protocol
			row[6] = map[layers.Standing]string{layers.SessionUp: "up", layers.SessionAside: "up", layers.SessionForming: "forming",
				layers.SessionDown: "down", layers.SessionOff: "off"}[l.Session.Is]
		default:
			row[4], row[6] = "link", "both-ends"
			switch {
			case l.Lost:
				row[6] = "lost"
			case l.Supposed:
				row[6] = "supposed"
			case !l.Both:
				row[6] = "one-end"
			}
		}
		if k := l.Cable; k != nil {
			if k.Mbps > 0 {
				row[7] = strconv.Itoa(k.Mbps)
			}
			row[8] = string(k.Medium)
			if k.Bundle != nil {
				row[9] = strings.Trim(k.Bundle.AtA+" / "+k.Bundle.AtB, " /")
			}
		}
		if v := l.VLANs; v != nil {
			row[10] = layers.IDSet(slices.Sorted(slices.Values(v.IDs))).String()
			if v.Trunk && v.AtA != nil && v.AtA.Untagged > 0 {
				row[11] = strconv.Itoa(v.AtA.Untagged)
			}
		}
		if l.Branch != nil {
			row[12] = "forwarding"
			if l.Branch.Closed() {
				row[12] = "blocked"
			}
		}
		s := p.cableSaid(*l)
		row[13], row[14] = s.Type, anon.shownSecret(s.ID)
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows[1:], func(a, b []string) int {
		if by := naturalCompare(a[0], b[0]); by != 0 {
			return by
		}
		return naturalCompare(a[2], b[2])
	})
	return rows
}
