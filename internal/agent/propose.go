package agent

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"SnmpLens/pkg/preset"
)

// What the Assistant proposes and the person applies (design/mcp.md). The
// agent's process checks a proposal and changes nothing; the window, which
// sees the call go by, shows it and applies it when the person says so. Both
// read the same words, so they are here.

// The tools that propose, offered to the Assistant alone: an agent connected
// from outside has no window to show a proposal in.
const (
	ToolProposeMib    = "mib_propose"
	ToolProposePreset = "preset_propose"
	ToolProposeSet    = "snmp_set_propose"
	ToolProposeView   = "map_view_propose"
)

// AssistantFlag is the option of `SnmpLens mcp` that offers them.
const AssistantFlag = "assistant"

// MibEdit replaces one passage of a file.
type MibEdit struct {
	Old string `json:"old" jsonschema:"the exact text to replace, long enough to be found once in the file"`
	New string `json:"new" jsonschema:"what takes its place; empty to take the passage out"`
}

// MibProposal is a file corrected, by its edits, or written, by its text.
type MibProposal struct {
	File    string    `json:"file" jsonschema:"the MIB's file name, as the person's question or mib_find_module gives it; for a new module, the module's name"`
	Edits   []MibEdit `json:"edits,omitempty" jsonschema:"the corrections of a file that exists, applied in this order"`
	Text    string    `json:"text,omitempty" jsonschema:"the whole text of a new module, instead of edits"`
	Summary string    `json:"summary,omitempty" jsonschema:"what this changes and why, in a line, in the person's language"`
}

// PresetProposal is a dashboard preset.
type PresetProposal struct {
	Preset  preset.Preset `json:"preset" jsonschema:"the preset, as preset_format describes it"`
	Summary string        `json:"summary,omitempty" jsonschema:"what it shows, in a line, in the person's language"`
}

// SetChange is one object to write.
type SetChange struct {
	Object string `json:"object" jsonschema:"the object with its instance, by name or numeric OID: ifAdminStatus.3, sysContact.0"`
	Value  string `json:"value" jsonschema:"the value: an enumeration's by its name or number, a number, a text"`
}

// SetProposal is values to write to one device.
type SetProposal struct {
	Target  string      `json:"target" jsonschema:"the device, by its address or label as the targets tool lists it"`
	Changes []SetChange `json:"changes" jsonschema:"what to write, in one request the device takes whole or refuses whole"`
	Summary string      `json:"summary,omitempty" jsonschema:"what this does and why, in a line, in the person's language"`
}

// MapViewProposal is a way to look at the network map: a view that comes with
// SnmpLens, or how the map is drawn, and a device to go to.
type MapViewProposal struct {
	View    string   `json:"view,omitempty" jsonschema:"a view that comes with SnmpLens, instead of the settings below: whole, infra (switches and routers alone), load (how full the links are), sites, racks, vlans, spare (second ways the spanning tree holds closed), routing, services, plugged (what is on each switch's ports)"`
	Group   string   `json:"group,omitempty" jsonschema:"what the devices are gathered by: network, site, floor, room, rack, vlan, switch, role, targets (the person's own groups) or nothing"`
	Shape   string   `json:"shape,omitempty" jsonschema:"organic, star, tree or ring"`
	Layers  []string `json:"layers,omitempty" jsonschema:"what is drawn over the map: networks (their outlines, when the devices are gathered by something else), links (speed, medium, faults), vlans, stp, routing, vpn, services, plugged, traffic"`
	Core    bool     `json:"infrastructure,omitempty" jsonschema:"draw the switches and the routers alone, each with how many devices it holds"`
	Joined  bool     `json:"joined,omitempty" jsonschema:"draw the links between two groups as one line"`
	Device  string   `json:"device,omitempty" jsonschema:"the device to bring to the middle and describe, by its address, label or name"`
	Summary string   `json:"summary,omitempty" jsonschema:"what this shows, in a line, in the person's language"`
}

// What a view may name. The window's own lists are held to these by a test.
var (
	MapViews  = []string{"whole", "infra", "load", "sites", "racks", "vlans", "spare", "routing", "services", "plugged"}
	MapGroups = []string{"network", "site", "floor", "room", "rack", "vlan", "switch", "role", "targets", "nothing"}
	MapShapes = []string{"organic", "star", "tree", "ring"}
	MapLayers = []string{"networks", "links", "vlans", "stp", "routing", "vpn", "services", "plugged", MapTraffic}
)

// MapTraffic is asked for as a layer is, and is how full the links are.
const MapTraffic = "traffic"

// Check says what of a proposal there is not.
func (v MapViewProposal) Check() error {
	for _, f := range []struct {
		what, said string
		of         []string
	}{{"view", v.View, MapViews}, {"group", v.Group, MapGroups}, {"shape", v.Shape, MapShapes}} {
		if f.said != "" && !slices.Contains(f.of, f.said) {
			return fmt.Errorf("there is no %s %q: %s", f.what, f.said, strings.Join(f.of, ", "))
		}
	}
	for _, id := range v.Layers {
		if !slices.Contains(MapLayers, id) {
			return fmt.Errorf("there is no layer %q: %s", id, strings.Join(MapLayers, ", "))
		}
	}
	set := v.Group != "" || v.Shape != "" || len(v.Layers) > 0 || v.Core || v.Joined
	switch {
	case v.View != "" && set:
		return errors.New("give a view or its settings, not both")
	case v.View == "" && !set && v.Device == "":
		return errors.New("there is nothing to show: give a view, settings or a device")
	}
	return nil
}

// ApplyEdits is text once each edit is made. One whose passage is not there,
// or is there twice, is refused with everything: half a correction is a file
// nobody meant.
func ApplyEdits(text string, edits []MibEdit) (string, error) {
	for i, e := range edits {
		if e.Old == "" {
			return "", fmt.Errorf("edit %d has no text to replace", i+1)
		}
		switch n := strings.Count(text, e.Old); n {
		case 1:
			text = strings.Replace(text, e.Old, e.New, 1)
		case 0:
			return "", fmt.Errorf("edit %d: its old text is not in the file as it is now; read the file again and copy the passage exactly", i+1)
		default:
			return "", fmt.Errorf("edit %d: its old text is in the file %d times; give more of the lines around it", i+1, n)
		}
	}
	return text, nil
}
