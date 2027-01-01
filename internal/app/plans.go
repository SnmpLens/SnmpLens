package app

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// What a plan is made of (design/planned-map.md): a map a person draws of a network that
// is not there yet. The window that draws them keeps the rest of it, where each device is
// on it among others.

// PlansKey is the document of the plans, a field each. They are not in the maps' own,
// which a version from before them writes again without what it does not know.
const PlansKey = plansKey

const (
	MaxPlans       = 64
	MaxPlanDevices = 500
	MaxPlanCables  = 1500
	// MaxPlanID bounds the IDs, which others may have written.
	MaxPlanID = 40
)

// PlanFirewall is a kind no device says it is, and PlanRadio what a link without a cable
// is made of.
const (
	PlanFirewall = "firewall"
	PlanRadio    = "wireless"
)

// PlanKinds are the kinds a device can be drawn as: those of the maps, and one no device
// says it is. PlanMedia is what a cable is made of, "" for one nobody said.
var (
	PlanKinds = []string{"switch", "router", PlanFirewall, "ap", "host", "phone", "printer", "ups", ""}
	PlanMedia = []string{"", string(layers.Copper), string(layers.Fibre), PlanRadio}
)

// PlanDevice is a device of a plan. Nothing of how it is asked is in it.
type PlanDevice struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Kind string `json:"kind,omitempty"`
	// Target is the address of the target it is, one that was there or, when it was
	// Created, one that was made from the plan.
	Target  string `json:"target,omitempty"`
	Created bool   `json:"created,omitempty"`
	// There is a device that is in place already and that nothing asks.
	There bool `json:"there,omitempty"`

	Place TargetPlace `json:"place,omitzero"`
	// Group is the ID of the group its target is to be in.
	Group   string `json:"group,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Model   string `json:"model,omitempty"`
	Asset   string `json:"asset,omitempty"`
	Address string `json:"address,omitempty"`
	Subnet  string `json:"subnet,omitempty"`
	VLAN    string `json:"vlan,omitempty"`
}

// Refers says that it is a target that was there before the plan: what it is called and
// where it is are the target's.
func (d *PlanDevice) Refers() bool { return d.Target != "" && !d.Created }

// PlanCable joins two of them, by their IDs.
type PlanCable struct {
	ID    string `json:"id"`
	A     string `json:"a"`
	B     string `json:"b"`
	APort string `json:"aPort,omitempty"`
	BPort string `json:"bPort,omitempty"`
	Media string `json:"media,omitempty"`
	// CableType and CableID are said by hand (CableNote). They are written when they are
	// empty as well: taken away, they were by a window that does not know them (forgets).
	CableType string `json:"cableType"`
	CableID   string `json:"cableId"`
	// There is one that is in place already.
	There bool   `json:"there,omitempty"`
	Notes string `json:"notes,omitempty"`
}

// PlanText is a field of a plan as it is kept: on one line, and no longer than a field
// of a target's place.
func PlanText(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	return cutRunes(s, MaxPlaceField)
}

func planNotes(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	return cutRunes(s, MaxPlaceNotes)
}

// Tidy is a device as it is kept.
func (d PlanDevice) Tidy() PlanDevice {
	at := &d.Place
	for _, f := range []*string{&d.Name, &d.Target, &d.Group, &d.Vendor, &d.Model, &d.Asset, &d.Address, &d.Subnet, &d.VLAN,
		&at.Site, &at.Building, &at.Floor, &at.Room, &at.Rack, &at.Unit} {
		*f = PlanText(*f)
	}
	at.Notes = planNotes(at.Notes)
	if !slices.Contains(PlanKinds, d.Kind) {
		d.Kind = ""
	}
	if d.Target == "" {
		d.Created = false
	}
	return d
}

// Said is what is said of a cable by hand, and SayOf says it.
func (c *PlanCable) Said() CableNote { return CableNote{Type: c.CableType, ID: c.CableID} }

func (c *PlanCable) SayOf(n CableNote) {
	n = n.Tidy()
	c.CableType, c.CableID = n.Type, n.ID
}

// Tidy is a cable as it is kept.
func (c PlanCable) Tidy() PlanCable {
	c.APort, c.BPort, c.Notes = PlanText(c.APort), PlanText(c.BPort), planNotes(c.Notes)
	c.SayOf(c.Said())
	if !slices.Contains(PlanMedia, c.Media) {
		c.Media = ""
	}
	return c
}

// TidyPlan is what a plan holds as it was written, less what cannot be of it.
func TidyPlan(devices []PlanDevice, cables []PlanCable) (ds []PlanDevice, cs []PlanCable) {
	is := map[string]bool{}
	for _, d := range devices {
		if d.ID == "" || len(d.ID) > MaxPlanID || is[d.ID] || len(ds) == MaxPlanDevices {
			continue
		}
		is[d.ID] = true
		ds = append(ds, d.Tidy())
	}
	drawn := map[string]bool{}
	for _, c := range cables {
		// One whose device somebody else has just taken away goes with it.
		if c.ID == "" || len(c.ID) > MaxPlanID || drawn[c.ID] || !is[c.A] || !is[c.B] || c.A == c.B || len(cs) == MaxPlanCables {
			continue
		}
		drawn[c.ID] = true
		cs = append(cs, c.Tidy())
	}
	return ds, cs
}

// Plan is one of them, without how it is drawn.
type Plan struct {
	ID, Name string
	Made     int64
	Devices  []PlanDevice
	Cables   []PlanCable
}

// Wanted is a plan as it is put beside the network. A device is looked for where its target is
// asked, or at the address that was written.
func (p *Plan) Wanted() topology.Wanted {
	w := topology.Wanted{Devices: make([]topology.WantedDevice, len(p.Devices)), Cables: make([]topology.WantedCable, len(p.Cables))}
	for i, d := range p.Devices {
		w.Devices[i] = topology.WantedDevice{ID: d.ID, Address: cmp.Or(d.Target, d.Address), Name: d.Name, Kind: d.Kind}
	}
	for i, c := range p.Cables {
		w.Cables[i] = topology.WantedCable{ID: c.ID, A: c.A, B: c.B, APort: c.APort, BPort: c.BPort, Radio: c.Media == PlanRadio}
	}
	return w
}

// readPlans reads the document, in the order they were begun.
func readPlans(raw string) []Plan {
	var fields map[string]json.RawMessage
	if raw == "" || json.Unmarshal([]byte(raw), &fields) != nil {
		return nil
	}
	var out []Plan
	for id, raw := range fields {
		var was struct {
			Name string `json:"name"`
			Plan *struct {
				Made    int64        `json:"made"`
				Devices []PlanDevice `json:"devices"`
				Cables  []PlanCable  `json:"cables"`
			} `json:"plan"`
		}
		if len(id) > MaxPlanID || !strings.HasPrefix(id, "p") || json.Unmarshal(raw, &was) != nil || was.Plan == nil {
			continue
		}
		p := Plan{ID: id, Name: PlanText(was.Name), Made: max(was.Plan.Made, 0)}
		p.Devices, p.Cables = TidyPlan(was.Plan.Devices, was.Plan.Cables)
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Plan) int { return cmp.Or(cmp.Compare(a.Made, b.Made), cmp.Compare(a.ID, b.ID)) })
	return out[:min(len(out), MaxPlans)]
}
