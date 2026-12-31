package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/topology"
)

// What the person wrote of the cables, as an agent reads it on the map's links, and what one
// proposes to write.

// cableNotes are those of the document.
func (a *App) cableNotes() (CableNotes, error) {
	raw, _, err := a.documents().get(CablesKey)
	return ReadCableNotes(raw), err
}

// sayCables puts what is written of the cables on the links of the map. A cable is known by
// the port at either end, one of a device that was not granted too when the map names it.
func (m *AgentMap) sayCables(notes CableNotes) {
	m.Cables, m.labels = map[int]CableNote{}, CableNotes{}
	if len(notes) == 0 {
		return
	}
	known := map[string][]string{}
	for i := range m.Nodes {
		n := &m.Nodes[i]
		if known[n.ID] = m.Addresses[n.ID]; len(known[n.ID]) == 0 && n.Address != "" {
			known[n.ID] = []string{n.Address}
		}
	}
	for i := range m.Links {
		l := &m.Links[i]
		if !l.Wired() {
			continue
		}
		var ends []CableEnd
		for _, end := range [2][2]string{{l.A, l.APort}, {l.B, l.BPort}} {
			if end[1] == "" {
				continue
			}
			for _, address := range known[end[0]] {
				ends = append(ends, CableEnd{Address: address, Port: end[1]})
			}
		}
		if n := notes.Of(ends...); n != (CableNote{}) {
			m.Cables[i] = n
		}
	}
	for _, d := range m.Asked {
		for key, n := range notes {
			if d.Address != "" && cableOfDevice(key) == d.Address {
				m.labels[key] = n
			}
		}
	}
}

// Labelled are the links whose cable has this ID, by their place: the very one, else those
// it is a part of.
func (m *AgentMap) Labelled(id string) ([]int, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	var same, part []int
	for i := range m.Links {
		switch have := strings.ToLower(m.Cables[i].ID); {
		case have == "":
		case have == id:
			same = append(same, i)
		case strings.Contains(have, id):
			part = append(part, i)
		}
	}
	if len(same) > 0 {
		return same, nil
	}
	if len(part) > 0 {
		return part, nil
	}
	for key, n := range m.labels {
		if strings.ToLower(n.ID) == id {
			at := cableOfDevice(key)
			return nil, fmt.Errorf("the cable %q is written down on the port %s of %s, where the map has no link", n.ID, strings.TrimPrefix(key, at+"|"), at)
		}
	}
	return nil, fmt.Errorf("no cable of the map has the ID %q", id)
}

// CablePlan is what a proposal writes of the cable in a port, and what is written there now.
type CablePlan struct {
	Device  AgentDevice
	Port    string
	Is, Was CableNote
}

// planCables is what a proposal comes to. What it leaves out of a cable stays as it is.
func planCables(p agent.CablesProposal, notes CableNotes, device func(string) (AgentDevice, error)) ([]CablePlan, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	above := map[string]CableNote{}
	var out []CablePlan
	for _, c := range p.Cables {
		dev, err := device(c.Device)
		if err != nil {
			return nil, err
		}
		plan := CablePlan{Device: dev, Port: strings.TrimSpace(c.Port), Is: CableNote{Type: c.Type, ID: c.Label}.Tidy()}
		plan.Was = notes.Of(CableEnd{Address: dev.Address, Port: plan.Port})
		if plan.Is.Type == "" {
			plan.Is.Type = plan.Was.Type
		}
		if plan.Is.ID == "" {
			plan.Is.ID = plan.Was.ID
		}
		key := dev.Address + "|" + topology.PortKey(plan.Port)
		if said, twice := above[key]; twice && said != plan.Is {
			return nil, fmt.Errorf("two different things are said of the cable in the port %s of %s", plan.Port, c.Device)
		} else if twice {
			continue
		}
		above[key] = plan.Is
		out = append(out, plan)
	}
	if !slices.ContainsFunc(out, func(c CablePlan) bool { return c.Is != c.Was }) {
		return nil, errors.New("all of it is written down already")
	}
	return out, nil
}

// CheckCables is what a proposal comes to, for the agent's process.
func (r *AgentReader) CheckCables(p agent.CablesProposal) ([]CablePlan, error) {
	notes, err := r.a.cableNotes()
	if err != nil {
		return nil, err
	}
	return planCables(p, notes, r.Device)
}

// PlanCables is the same for the window, with what it shows, or nil when it has read nothing
// yet.
func (l *Lifecycle) PlanCables(p agent.CablesProposal, notes CableNotes) (_ []CablePlan, err error) {
	if notes == nil {
		if notes, err = l.a.cableNotes(); err != nil {
			return nil, err
		}
	}
	return planCables(p, notes, (&AgentReader{a: l.a}).Device)
}
