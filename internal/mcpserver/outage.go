package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/maintenance"
)

// What stops with some devices (design/outage.md), which the map answers, and what is proposed
// of a maintenance.

const cutOffShown = 100 // devices, before the others are counted

type stops struct {
	Stopped []string `json:"stopped"`
	Count   int      `json:"count" jsonschema:"how many other devices nothing reaches any longer, seen from where SnmpLens asks"`
	Cut     []cutOff `json:"cutOff,omitempty"`
	More    int      `json:"moreCutOff,omitempty" jsonschema:"how many more there are, or that were not granted"`
	Singly  *int     `json:"cutOffOneByOne,omitempty" jsonschema:"how many would be if they were stopped one after the other, when that is fewer"`
	Ports   []string `json:"portsDown,omitempty" jsonschema:"the ports that go down on the devices that stay, by ifIndex"`
	Certain bool     `json:"certain" jsonschema:"whether all that hangs from them is known: if not, notKnown says what is not, and nothing cut off is not an answer"`
	Unknown []string `json:"notKnown,omitempty"`
	Read    string   `json:"read,omitempty" jsonschema:"when what is known of them was read"`
}

type cutOff struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Kind    string `json:"kind,omitempty"`
	In      bool   `json:"inMaintenance,omitempty" jsonschema:"the maintenance asked about, or proposed, has it already"`
}

// stopsOf says an outage. in are the devices of the maintenance it is about.
func stopsOf(o app.Outage, in map[string]bool) *stops {
	out := &stops{Stopped: []string{}, Count: len(o.Cut) + o.Others, Certain: o.Sure(), Read: stamp(o.At)}
	var alone []string
	for _, d := range o.Stopped {
		name := cut(d.Name, nameLength)
		if out.Stopped = append(out.Stopped, name); d.Alone {
			alone = append(alone, name)
		}
	}
	singly := 0
	for i, d := range o.Cut {
		if d.Singly {
			singly++
		}
		if i < cutOffShown {
			line := cutOff{Name: cut(d.Name, nameLength), Kind: d.Kind}
			if len(d.Addresses) > 0 {
				line.Address, line.In = d.Addresses[0], in[d.Addresses[0]]
			}
			out.Cut = append(out.Cut, line)
		}
	}
	out.More = len(o.Cut) - len(out.Cut) + o.Others
	if singly < len(o.Cut) && o.Others == 0 {
		out.Singly = &singly
	}
	stays := slices.DeleteFunc(slices.Clone(o.Near), func(n maintenance.Near) bool {
		return slices.ContainsFunc(o.Cut, func(d app.OutageDevice) bool { return slices.Contains(d.Addresses, n.Address) })
	})
	for i, n := range stays {
		if i == cutOffShown {
			out.Ports = append(out.Ports, fmt.Sprintf("and those of %d more devices", len(stays)-i))
			break
		}
		ports := make([]string, len(n.Ports))
		for k, p := range n.Ports {
			ports[k] = strconv.Itoa(p)
		}
		name := n.Name
		if name == "" {
			name = n.Address
		}
		out.Ports = append(out.Ports, cut(name, nameLength)+": "+cut(strings.Join(ports, ", "), nameLength))
	}
	if !o.Mapped {
		out.Unknown = append(out.Unknown, "the network was never read: the person's map reads it, in SnmpLens, Network > Topology")
		return out
	}
	some := func(list []string) string { return cut(strings.Join(list, ", "), readingLength) }
	if len(o.Unknown) > 0 {
		out.Unknown = append(out.Unknown, "these were never read, and what hangs from them is not known: "+some(o.Unknown))
	}
	if len(alone) > 0 {
		out.Unknown = append(out.Unknown, "no link of these is known: "+some(alone))
	}
	if o.Apart > 0 {
		out.Unknown = append(out.Unknown, fmt.Sprintf("no known link joins %d other devices to them: whether those depend on them is not known", o.Apart))
	}
	return out
}

// ifStopped answers for the map what is cut off while some devices are stopped, or those of a
// maintenance.
func (t tools) ifStopped(ctx context.Context, in topologyIn) (*stops, error) {
	if len(in.Stopped) > 0 && in.Maintenance != 0 {
		return nil, errors.New("give ifStopped or ifMaintenance, not both")
	}
	if in.Maintenance != 0 {
		o, has, others, err := t.r.MaintenanceOutage(ctx, in.Maintenance)
		if err != nil {
			return nil, err
		}
		out := stopsOf(o, has)
		if others > 0 {
			out.Certain = false
			out.Unknown = append(out.Unknown, fmt.Sprintf("not granted, and in this maintenance too: %d. What they cut off is not said", others))
		}
		return out, nil
	}
	if len(in.Stopped) > maintenance.MostDevices {
		return nil, fmt.Errorf("at most %d devices at once", maintenance.MostDevices)
	}
	o, err := t.r.Outage(ctx, in.Stopped)
	if err != nil {
		return nil, err
	}
	return stopsOf(o, nil), nil
}

// untilOf says of a device until when it is in one, and why.
func untilOf(r app.InMaintenance) string {
	said := "until " + stamp(r.End) + ": " + cut(r.Reason, nameLength)
	if r.Cut {
		return "cut off by it, " + said
	}
	return said
}

// maintainedOf gives the devices of a maintenance that are worked on, those that are only cut off, and
// how many more there are.
func maintainedOf(devices []maintenance.Device, others int) (worked, cutOff []string, more int) {
	worked, more = []string{}, others
	for _, d := range slices.SortedStableFunc(slices.Values(devices), func(a, b maintenance.Device) int { return strings.Compare(a.Why, b.Why) }) {
		switch {
		case len(worked)+len(cutOff) == maintainedShown:
			more++
		case d.Why == maintenance.Cut:
			cutOff = append(cutOff, d.Address)
		default:
			worked = append(worked, d.Address)
		}
	}
	return worked, cutOff, more
}

// outageAt is when an answer without a map is of.
func outageAt(s *stops) string {
	if s.Read != "" {
		return s.Read
	}
	return stamp(time.Now().Truncate(time.Second))
}
