package native

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// What the assistant is told of a plan: that it is one before anything, or a switch nobody
// has bought would be looked for on the network.

const planHead = "a PLAN the person drew in SnmpLens, of a network that is not all there: nothing in it was read from the network, " +
	"no tool can ask its planned devices anything, and the topology tool does not know of it"

var planStates = map[string]string{"planned": "planned, not there yet", "existing-target": "an existing target",
	"target-created": "its target was created from the plan", "in-place": "in place already, and not a target"}

// planAsked is the plan, or what was chosen of it.
func (u *ui) planAsked(about chosen, most int) []string {
	p := &u.network.topo
	n := p.shown().Plan
	lines := []string{planHead, "the plan: " + u.mapName(p.shown()), fmt.Sprintf("%d devices, %d cables", len(n.Devices), len(n.Cables))}
	if p.beside() != nil {
		lines = append(lines, "it is shown beside the network, for what is in place and what is not as it was drawn: the plans tool says that, asked to compare")
	}
	devices := func(ids map[string]bool) {
		said := 0
		for i := range n.Devices {
			d := &n.Devices[i]
			if ids != nil && !ids[d.ID] {
				continue
			}
			if said++; said > most {
				lines = append(lines, "  and others")
				break
			}
			lines = append(lines, "  "+u.planDeviceSaid(d))
		}
	}
	cables := func(of func(c *planCable) bool) {
		said := 0
		for i := range n.Cables {
			if c := &n.Cables[i]; of(c) {
				if said++; said > most {
					lines = append(lines, "  and others")
					break
				}
				lines = append(lines, "  "+u.planCableSaid(c))
			}
		}
	}
	cable := n.cable(p.cableOf(about.link))
	switch {
	case n.device(about.node) != nil:
		lines = append(lines, "chosen on it, a device:")
		devices(map[string]bool{about.node: true})
		lines = append(lines, "its cables:")
		cables(func(c *planCable) bool { return c.A == about.node || c.B == about.node })
	case cable != nil:
		lines = append(lines, "chosen on it, a cable:")
		cables(func(c *planCable) bool { return c.ID == cable.ID })
	case about.net != "" && p.groupAt[about.net] != nil:
		in := map[string]bool{}
		for _, id := range p.nodesOf(about.net) {
			in[id] = true
		}
		lines = append(lines, "chosen on it, a group: "+p.groupReal(about.net), "its devices:")
		devices(in)
		lines = append(lines, "its cables to the others:")
		cables(func(c *planCable) bool { return in[c.A] != in[c.B] })
	default:
		lines = append(lines, "its devices:")
		devices(nil)
		lines = append(lines, "its cables:")
		cables(func(*planCable) bool { return true })
	}
	return lines
}

func (u *ui) planDeviceSaid(d *planDevice) string {
	p := &u.network.topo
	at := p.planAt(d)
	place := strings.Join(slices.DeleteFunc([]string{at.Site, at.Building, at.Floor, at.Room, at.Rack, at.Unit}, func(s string) bool { return s == "" }), " / ")
	out := []string{cmp.Or(p.planName(d), "a device with no name") + ": " + planStates[p.planStateID(d)]}
	for _, f := range [][2]string{{"", cmp.Or(d.Kind, "other")}, {"", strings.TrimSpace(d.Vendor + " " + d.Model)}, {"address ", cmp.Or(d.Target, d.Address)},
		{"subnet ", d.Subnet}, {"VLAN ", d.VLAN}, {"at ", place}} {
		if f[1] != "" {
			out = append(out, f[0]+f[1])
		}
	}
	return strings.Join(out, ", ")
}

func (u *ui) planCableSaid(c *planCable) string {
	p := &u.network.topo
	n := p.shown().Plan
	end := func(id, port string) string {
		name := p.planName(n.device(id))
		if port != "" {
			name += " port " + port
		}
		return name
	}
	out := end(c.A, c.APort) + " <-> " + end(c.B, c.BPort)
	if c.Media != "" {
		out += ", " + c.Media
	}
	if c.CableType != "" {
		out += ", " + c.CableType
	}
	if c.CableID != "" {
		out += ", cable ID " + c.CableID
	}
	if c.There {
		return out + ", in place"
	}
	return out + ", planned"
}
