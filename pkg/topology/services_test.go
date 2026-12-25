package topology

import (
	"net/netip"
	"testing"

	"SnmpLens/pkg/layers"
)

// What the devices ask and what a server says of who is connected to it are one
// list; a server that is no device of the map is drawn when those are.
func TestWhoAsksWhat(t *testing.T) {
	at := netip.MustParseAddr
	made := func() (*Graph, map[string]*layers.Services, map[string][]string) {
		return &Graph{Nodes: []Node{{ID: "sw", Kind: "switch"}, {ID: "rtr", Kind: "router"}, {ID: "srv", Kind: "host"}, {ID: "pc"}, {ID: "sim", Address: "127.20.1.1:1161"}}},
			map[string]*layers.Services{
				"sw": {Asks: []layers.Ask{{Kind: layers.Time, Server: at("10.0.0.5"), Port: 123, Is: layers.AnswerYes}, {Kind: layers.Time, Server: at("192.0.2.1"), Name: "ntp.example.com", Port: 123, Is: layers.AnswerNo},
					{Kind: layers.Logs, Server: at("10.0.0.5"), Port: 514}, {Kind: layers.Traps, Server: at("127.0.0.1"), Port: 162}, {Kind: layers.Names, Server: at("10.0.0.1"), Port: 53}}},
				"rtr": {Asks: []layers.Ask{{Kind: layers.Traps, Server: at("10.0.0.99"), Port: 162}, {Kind: layers.Traps, Server: at("10.0.0.5"), Port: 162}, {Kind: layers.Time, Server: at("10.0.0.254"), Port: 123}},
					Gives: []layers.Give{{Kind: layers.Traps, Port: 162}, {Kind: layers.Names, Port: 53}}},
				"srv": {UDP: []int{123, 162}, Gives: []layers.Give{{Kind: layers.Directory, Port: 389, Clients: []netip.Addr{at("10.0.0.20"), at("10.0.0.21"), at("10.0.0.22")}, Count: 3}, {Kind: layers.Zabbix, Port: 10051}}},
				"sim": {Asks: []layers.Ask{{Kind: layers.Traps, Server: at("127.0.0.1"), Port: 1162}}},
			}, map[string][]string{"sw": {"10.0.0.2"}, "rtr": {"10.0.0.1", "10.0.0.254"}, "srv": {"10.0.0.5", "10.1.0.5"}, "pc": {"10.0.0.20"}}
	}
	g, said, addresses := made()
	got := AddServices(g, said, addresses, []netip.Addr{at("10.0.0.99")}, true)
	find := func(list []Service, kind, node string) *Service {
		for i := range list {
			if list[i].Kind == kind && list[i].Node == node {
				return &list[i]
			}
		}
		t.Fatalf("no %s of %s in %+v", kind, node, list)
		return nil
	}
	if len(g.Nodes) != 7 || g.Nodes[5].Kind != KindServer || g.Nodes[5].Name != "ntp.example.com" || g.Nodes[6].Kind != KindSelf {
		t.Fatalf("drawn: %+v", g.Nodes[5:])
	}
	if v := find(got, layers.Time, "srv"); len(v.Clients) != 1 || v.Wrong() != 0 {
		t.Errorf("the time: %+v", v)
	}
	if v := find(got, layers.Time, g.Nodes[5].ID); v.Wrong() != 1 {
		t.Errorf("one that does not answer: %+v", v)
	}
	if v := find(got, layers.Logs, "srv"); !v.Clients[0].Deaf || v.Wrong() != 1 {
		t.Errorf("one that nobody listens to: %+v", v)
	}
	if v := find(got, layers.Traps, "srv"); v.Clients[0].Deaf {
		t.Errorf("one that is listened to: %+v", v)
	}
	if v := find(got, layers.Traps, g.Nodes[6].ID); len(v.Clients) != 2 {
		t.Errorf("this computer: %+v", v)
	}
	if v := find(got, layers.Directory, "srv"); len(v.Clients) != 1 || v.Clients[0].Node != "pc" || !v.Clients[0].Seen || v.Others != 2 || !v.Listens {
		t.Errorf("seen by its connections: %+v", v)
	}
	if v := find(got, layers.Names, "rtr"); len(v.Clients) != 1 || !v.Listens {
		t.Errorf("a router that is asked: %+v", v)
	}
	if v := find(got, layers.Zabbix, "srv"); len(v.Clients) != 0 {
		t.Errorf("one nobody was seen to ask: %+v", v)
	}
	// A router that listens for the traps and is sent none gives nothing.
	if len(got) != 8 {
		t.Errorf("%d services: %+v", len(got), got)
	}

	g, said, addresses = made()
	got = AddServices(g, said, addresses, nil, false)
	if v := find(got, layers.Traps, ""); len(g.Nodes) != 5 || v.Address == "" {
		t.Errorf("without those heard of: %+v", v)
	}
}
