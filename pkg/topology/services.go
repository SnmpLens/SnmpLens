package topology

import (
	"cmp"
	"net/netip"
	"slices"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/netaddr"
)

// Who asks what of whom, on a map: what each device says it asks, joined with what
// each server says of those that are connected to it. A server is often no device
// of the map: a provider's, or one that does not answer SNMP.

const (
	// KindServer is a server that is no device of the map, and KindSelf the
	// computer SnmpLens runs on, which devices send their notifications to.
	KindServer = "server"
	KindSelf   = "self"
	// selfID is its node.
	selfID = heardPrefix + "self"
)

// Service is one that a server gives.
type Service struct {
	Kind string
	// Node is the server, "" when it is not drawn; Address and Name are what it is
	// asked at, and what those that ask it call it.
	Node, Address, Name string
	// Clients are the devices that ask it, by node, and Others how many more are
	// connected to it that are not on the map.
	Clients []Client
	Others  int
	// Listens says that the server listens for it.
	Listens bool
}

// Client is a device that asks a service of a server.
type Client struct {
	Node string
	layers.Ask
	// Deaf says that the server does not list the port it is asked on among those
	// it listens on.
	Deaf bool
}

// Wrong says that it does not get it.
func (c *Client) Wrong() bool { return c.Is == layers.AnswerNo || c.Deaf }

// Wrong is how many of those that ask it do not get it.
func (s *Service) Wrong() int {
	n := 0
	for i := range s.Clients {
		if s.Clients[i].Wrong() {
			n++
		}
	}
	return n
}

// AddServices says who asks what of whom. said is what each node says, addresses
// those it answers on, and own the addresses of this computer. heard draws the
// servers that are no device of the map.
func AddServices(g *Graph, said map[string]*layers.Services, addresses map[string][]string, own []netip.Addr, heard bool) []Service {
	whose := map[netip.Addr]string{}
	near := map[string]bool{} // asked at an address of this computer alone
	kind := map[string]string{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		kind[n.ID] = n.Kind
		for _, s := range append(slices.Clone(addresses[n.ID]), n.Address) {
			if a := place(s); a.IsValid() {
				if _, taken := whose[a]; !taken {
					whose[a] = n.ID
				}
			} else if host, _ := netaddr.SplitTarget(s, 0); host != "" {
				if a, err := netip.ParseAddr(host); err == nil && a.IsLoopback() {
					near[n.ID] = true
				}
			}
		}
	}
	var out []Service
	at := map[[2]string]int{}
	service := func(kind, node, address string) *Service {
		key := [2]string{kind, cmp.Or(node, address)}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, Service{Kind: kind, Node: node, Address: address})
		}
		return &out[i]
	}
	ids := make([]string, len(g.Nodes))
	for i := range g.Nodes {
		ids[i] = g.Nodes[i].ID
	}
	draw := func(id, kind, name, address string) string {
		if !heard {
			return ""
		}
		i := slices.IndexFunc(g.Nodes, func(n Node) bool { return n.ID == id })
		if i < 0 {
			if a := place(address); kind == KindSelf && !a.IsValid() {
				address = "" // by loopback, which is on no network
			}
			g.Nodes = append(g.Nodes, Node{ID: id, Kind: kind, Name: cmp.Or(name, address), Address: address})
		} else if n := &g.Nodes[i]; n.Kind == KindServer && n.Name == n.Address && name != "" {
			n.Name = name
		}
		return id
	}
	for _, id := range ids {
		s := said[id]
		if s == nil {
			continue
		}
		for _, a := range s.Asks {
			server := a.Server.WithZone("")
			node, address := whose[server], server.String()
			switch {
			case node == id:
				continue // itself
			case node != "":
			case server.IsLoopback() && !near[id]:
				continue // a program of its own passes it on
			case server.IsLoopback() || slices.Contains(own, server):
				node = draw(selfID, KindSelf, "", address)
			default:
				node = draw(heardPrefix+address, KindServer, a.Name, address)
			}
			v := service(a.Kind, node, address)
			v.Name = cmp.Or(v.Name, a.Name)
			if j := slices.IndexFunc(v.Clients, func(c Client) bool { return c.Node == id }); j >= 0 {
				// By two addresses of the same server: the better one counts.
				if c := &v.Clients[j]; c.Is == layers.AnswerNo && a.Is != layers.AnswerNo {
					c.Ask = a
				}
				continue
			}
			c := Client{Node: id, Ask: a}
			if o := said[node]; o != nil && len(o.UDP) > 0 && !a.Seen && a.Port != 0 && byUDP(a.Kind) {
				c.Deaf = a.Is != layers.AnswerYes && !slices.Contains(o.UDP, a.Port)
			}
			v.Clients = append(v.Clients, c)
		}
	}
	for _, id := range ids {
		s := said[id]
		if s == nil {
			continue
		}
		for _, give := range s.Gives {
			// A router listens for more than it is asked.
			_, asked := at[[2]string{give.Kind, id}]
			if give.Count == 0 && !asked && (kind[id] == "router" || kind[id] == "switch" || kind[id] == "ap") {
				continue
			}
			v := service(give.Kind, id, "")
			v.Listens = give.Port != 0
			v.Others = give.Count
			for _, a := range give.Clients {
				node := whose[a.WithZone("")]
				if node == "" {
					continue
				}
				v.Others--
				if node != id && !slices.ContainsFunc(v.Clients, func(c Client) bool { return c.Node == node }) {
					v.Clients = append(v.Clients, Client{Node: node, Ask: layers.Ask{Kind: give.Kind, Port: give.Port, Seen: true}})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Service) int {
		return cmp.Or(cmp.Compare(slices.Index(layers.ServiceKinds, a.Kind), slices.Index(layers.ServiceKinds, b.Kind)),
			-cmp.Compare(len(a.Clients)+a.Others, len(b.Clients)+b.Others))
	})
	return out
}

// byUDP says that a service is asked by UDP, whose ports a device lists.
func byUDP(kind string) bool {
	switch kind {
	case layers.Time, layers.Names, layers.Radius, layers.Traps, layers.Logs:
		return true
	}
	return false
}
