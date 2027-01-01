package mcpserver

import (
	"cmp"
	"context"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/topology"
)

// A plan beside the network, for an agent: what the window's page says of it
// (topology.Compare), from the granted devices alone. Only what differs is listed.

// built is the whole of it, in numbers.
type built struct {
	Read       string       `json:"read" jsonschema:"when the devices were read"`
	There      int          `json:"devicesInPlace"`
	Heard      int          `json:"devicesOnlyNamed,omitempty" jsonschema:"of those in place, the ones a neighbour names and that are no granted device"`
	Missing    int          `json:"devicesNotFound,omitempty"`
	Untold     int          `json:"devicesNobodyCanTellOf,omitempty" jsonschema:"they have neither an address nor a name to be found by, or are not granted"`
	AsDrawn    int          `json:"cablesAsDrawn"`
	Otherwise  int          `json:"cablesNotAsDrawn,omitempty"`
	Unknown    int          `json:"cablesNobodyCanTellOf,omitempty" jsonschema:"a device at their end was not found, or does not name its neighbours"`
	Undrawn    []builtExtra `json:"cablesNotOnThePlan,omitempty" jsonschema:"on the first page: between two devices of the plan, by their ids"`
	UndrawnAll int          `json:"cablesNotOnThePlanInAll,omitempty" jsonschema:"when there are more than are listed"`
}

type builtExtra struct {
	A     string `json:"a"`
	APort string `json:"aPort,omitempty"`
	B     string `json:"b"`
	BPort string `json:"bPort,omitempty"`
}

// extraShown is how many of the cables nobody drew are listed.
const extraShown = 50

type foundDevice struct {
	Found     string `json:"found,omitempty" jsonschema:"with compare, nothing for one that is in place as it was drawn; else inPlace, onlyNamed (by a neighbour), notFound, nothingToFindItBy (neither address nor name) or notGranted"`
	AnswersAt string `json:"answersAt,omitempty" jsonschema:"it was found by its name, at this address and not the one of the plan"`
	Calls     string `json:"callsItself,omitempty"`
	Says      string `json:"saysItIs,omitempty" jsonschema:"the kind it says it is, when it is not the one that was drawn"`
}

type foundCable struct {
	State      string   `json:"cable,omitempty" jsonschema:"asDrawn, otherPorts, elsewhere (a port leads to another device), through (a device that is not on the plan), missing (neither device names the other) or unknown"`
	FoundAPort string   `json:"foundAPort,omitempty"`
	FoundBPort string   `json:"foundBPort,omitempty"`
	At         string   `json:"at,omitempty" jsonschema:"the id of the device whose port leads elsewhere"`
	Port       string   `json:"port,omitempty"`
	Leads      string   `json:"leadsTo,omitempty"`
	Mute       []string `json:"forWantOf,omitempty" jsonschema:"the ids of the devices that were not found or do not name their neighbours"`
}

type besidePlan struct {
	topology.Built
	p     app.AgentPlan
	net   *topology.Remembered
	names map[string]string
	read  string
}

func (t tools) besideOf(ctx context.Context, p app.AgentPlan, fresh bool) (*besidePlan, error) {
	is, net, at, err := t.r.Beside(ctx, p, fresh)
	if err != nil {
		return nil, err
	}
	b := &besidePlan{Built: is, p: p, net: net, names: map[string]string{}, read: stamp(at)}
	for i := range net.Graph.Nodes {
		n := &net.Graph.Nodes[i]
		b.names[n.ID] = cut(cmp.Or(n.Name, n.Address, n.ID), nameLength)
	}
	return b, nil
}

// device is how one was found, and nothing when it is in place as it was drawn.
func (b *besidePlan) device(i int) foundDevice {
	is := &b.Devices[i]
	f := foundDevice{AnswersAt: is.Elsewhere, Calls: cut(is.Name, nameLength), Says: is.Kind}
	switch {
	case is.State == topology.BuiltThere && is.Elsewhere+is.Name+is.Kind == "":
	case is.State == topology.BuiltThere:
		f.Found = "inPlace"
	case is.State == topology.BuiltHeard:
		f.Found = "onlyNamed"
	case b.p.Ungranted[b.p.Devices[i].ID]:
		f.Found = "notGranted"
	case is.State == topology.BuiltUnnamed:
		f.Found = "nothingToFindItBy"
	default:
		f.Found = "notFound"
	}
	return f
}

// cable is how one was found, and nothing when it is as it was drawn.
func (b *besidePlan) cable(i int) foundCable {
	is := &b.Cables[i]
	if is.State == topology.CableAsDrawn {
		return foundCable{}
	}
	return foundCable{State: is.State, FoundAPort: is.APort, FoundBPort: is.BPort, At: is.At, Port: is.Port, Leads: b.names[is.Leads], Mute: is.Mute}
}

func (b *besidePlan) count(first bool) *built {
	n := &built{Read: b.read}
	for i := range b.Devices {
		switch b.device(i).Found {
		case "", "inPlace":
			n.There++
		case "onlyNamed":
			n.There, n.Heard = n.There+1, n.Heard+1
		case "notFound":
			n.Missing++
		default:
			n.Untold++
		}
	}
	for i := range b.Cables {
		switch b.Cables[i].State {
		case topology.CableAsDrawn:
			n.AsDrawn++
		case topology.CableUnknown:
			n.Unknown++
		default:
			n.Otherwise++
		}
	}
	if !first {
		return n
	}
	of := map[string]string{} // the device of the plan that a node is
	for i := range b.Devices {
		of[b.Devices[i].Node] = b.p.Devices[i].ID
	}
	for _, i := range b.Extra {
		if len(n.Undrawn) == extraShown {
			n.UndrawnAll = len(b.Extra)
			break
		}
		l := &b.net.Graph.Links[i]
		n.Undrawn = append(n.Undrawn, builtExtra{A: of[l.A], APort: l.APort, B: of[l.B], BPort: l.BPort})
	}
	return n
}
