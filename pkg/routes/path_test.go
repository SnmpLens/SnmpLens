package routes

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// net4 is a network made up: each device's addresses and its routes, "prefix",
// "prefix via hop", "prefix reject" or "prefix drop", with "metric n" after.
type net4 map[string]struct {
	addresses, routes []string
}

func (n net4) follow(from, to string) Path { return n.followBy(from, to, nil) }

func (n net4) followBy(from, to string, tunnels Tunnels) Path {
	owners := Owners{}
	tables := map[string]*Table{}
	for name, d := range n {
		t := &Table{}
		for _, a := range d.addresses {
			owners.Know(name, netip.MustParseAddr(a))
		}
		for _, s := range d.routes {
			f := strings.Fields(s)
			r := Route{Dest: netip.MustParsePrefix(f[0]), Kind: Direct, Active: true, Metric: -1}
			for i := 1; i < len(f); i++ {
				switch f[i] {
				case "via":
					r.Kind, r.NextHop = Via, netip.MustParseAddr(f[i+1])
				case "reject":
					r.Kind = Reject
				case "drop":
					r.Kind = Blackhole
				case "port":
					r.Port = f[i+1]
				case "metric":
					fmt.Sscan(f[i+1], &r.Metric)
				}
			}
			t.Routes = append(t.Routes, r)
		}
		tables[name] = t
	}
	ask := func(_ context.Context, device string, a netip.Addr) ([]Route, bool, error) {
		switch {
		case strings.HasPrefix(device, "heard"):
			return nil, false, ErrUnasked
		case strings.HasPrefix(device, "silent"):
			return nil, false, errors.New("no answer")
		}
		t := tables[device]
		var out []Route
		for _, i := range t.Lookup(a) {
			out = append(out, t.Routes[i])
		}
		return out, len(t.Routes) > 0, nil
	}
	return Follow(context.Background(), from, netip.MustParseAddr(to), ask,
		func(_ string, a netip.Addr) []string { return owners.Of(a) }, tunnels, func(Path) {})
}

// words is a path as "device: end next, …" for each device.
func (p Path) words() string {
	names := map[End]string{Goes: "goes", Arrives: "arrives", Delivered: "delivered", Leaves: "leaves", Loops: "loops",
		Refused: "refused", Dropped: "dropped", NoRoute: "no route", Untold: "untold", Unread: "unread", Unasked: "unasked", Cut: "cut"}
	var out []string
	for _, h := range p.Hops {
		var ways []string
		for _, w := range h.Ways {
			ways = append(ways, strings.TrimSpace(names[w.End]+" "+w.Next))
		}
		slices.Sort(ways)
		out = append(out, h.Device+": "+strings.Join(ways, ", "))
	}
	return strings.Join(out, "; ")
}

func TestAPathIsFollowedToItsEnd(t *testing.T) {
	n := net4{
		"pc":     {[]string{"10.1.0.9"}, []string{"10.1.0.0/24", "0.0.0.0/0 via 10.1.0.1"}},
		"core":   {[]string{"10.1.0.1", "10.0.0.1"}, []string{"10.1.0.0/24", "10.0.0.0/24", "10.2.0.0/16 via 10.0.0.2", "10.9.0.0/16 via 10.0.0.2", "10.9.9.0/24 via 10.0.0.8", "10.3.0.0/16 via 10.0.0.2 metric 5", "10.3.0.0/16 via 10.0.0.3 metric 5", "10.3.0.0/16 via 10.0.0.77 metric 9", "10.4.0.0/16 reject", "10.5.0.0/16 drop", "10.6.0.0/16 via 10.0.0.2", "10.7.0.0/16 via 10.0.0.4", "10.8.0.0/16 via 10.0.0.5", "10.10.0.0/16 via 10.0.0.6", "0.0.0.0/0 via 203.0.113.1"}},
		"r2":     {[]string{"10.0.0.2", "10.2.0.1"}, []string{"10.0.0.0/24", "10.2.0.0/24", "10.3.0.0/16 via 10.0.0.9", "10.6.0.0/16 via 10.0.0.1", "10.10.0.1/32 via 10.2.0.7"}},
		"r3":     {[]string{"10.0.0.3"}, []string{"10.0.0.0/24", "10.3.0.0/16 via 10.0.0.9"}},
		"r9":     {[]string{"10.0.0.9", "10.3.0.1"}, []string{"10.0.0.0/24", "10.3.0.0/16"}},
		"heard":  {[]string{"10.0.0.4"}, nil},
		"silent": {[]string{"10.0.0.5"}, nil},
		"untold": {[]string{"10.0.0.6"}, nil},
		"server": {[]string{"10.2.0.9"}, nil},
	}
	for _, c := range []struct{ from, to, want string }{
		{"pc", "10.2.0.9", "pc: goes core; core: goes r2; r2: arrives server"},
		{"pc", "10.2.0.50", "pc: goes core; core: goes r2; r2: delivered"},
		{"pc", "10.0.0.2", "pc: goes core; core: arrives r2"},
		{"pc", "10.1.0.9", "pc: arrives pc"},
		{"pc", "8.8.8.8", "pc: goes core; core: leaves"},
		{"pc", "10.9.0.1", "pc: goes core; core: goes r2; r2: no route"},
		{"pc", "10.9.9.1", "pc: goes core; core: leaves"},
		{"pc", "10.4.0.1", "pc: goes core; core: refused"},
		{"pc", "10.5.0.1", "pc: goes core; core: dropped"},
		{"pc", "10.6.0.1", "pc: goes core; core: goes r2; r2: loops core"},
		{"pc", "10.7.0.1", "pc: goes core; core: goes heard; heard: unasked"},
		{"pc", "10.8.0.1", "pc: goes core; core: goes silent; silent: unread"},
		{"pc", "10.10.0.1", "pc: goes core; core: goes untold; untold: untold"},
		// Two at once, which meet again: no loop.
		{"pc", "10.3.0.40", "pc: goes core; core: goes r2, goes r3; r2: goes r9; r3: goes r9; r9: delivered"},
	} {
		if got := n.follow(c.from, c.to).words(); got != c.want {
			t.Errorf("%s to %s: %s; want %s", c.from, c.to, got, c.want)
		}
	}
}

// A next hop several routers away is reached as the table says it is.
func TestANextHopIsItselfReached(t *testing.T) {
	n := net4{
		"a": {[]string{"10.0.0.1"}, []string{"10.0.0.0/24", "172.16.0.9/32 via 10.0.0.2", "10.50.0.0/16 via 172.16.0.9"}},
		"b": {[]string{"10.0.0.2", "10.0.1.2"}, []string{"10.0.0.0/24", "10.0.1.0/24", "172.16.0.9/32 via 10.0.1.9", "10.50.0.0/16 via 172.16.0.9"}},
		"c": {[]string{"10.0.1.9", "172.16.0.9", "10.50.0.1"}, []string{"10.0.1.0/24", "10.50.0.0/16"}},
	}
	p := n.follow("a", "10.50.0.7")
	if got := p.words(); got != "a: goes b; b: goes c; c: delivered" {
		t.Error(got)
	}
	if w := p.Hops[0].Ways[0]; w.Gateway.String() != "10.0.0.2" || w.Route.NextHop.String() != "172.16.0.9" {
		t.Errorf("handed to %s by %+v", w.Gateway, w.Route)
	}
	if got := n.follow("a", "172.16.0.9").words(); got != "a: goes b; b: arrives c" {
		t.Error(got)
	}
}

// A network that never ends is not followed for ever.
func TestALongPathIsCut(t *testing.T) {
	n := net4{}
	for i := range 100 {
		n[fmt.Sprintf("r%d", i)] = struct{ addresses, routes []string }{
			[]string{fmt.Sprintf("10.0.%d.1", i)}, []string{fmt.Sprintf("10.0.%d.0/24", i+1), fmt.Sprintf("0.0.0.0/0 via 10.0.%d.1", i+1)}}
	}
	p := n.follow("r0", "192.0.2.1")
	if last := p.Hops[len(p.Hops)-1]; len(p.Hops) != maxHops || last.Ways[0].End != Cut {
		t.Errorf("%d devices, ending %+v", len(p.Hops), last)
	}
	if e := p.Ends(); len(e) != 1 || e[0].Device != fmt.Sprintf("r%d", maxHops-1) {
		t.Errorf("ends at %+v", e)
	}
}

// Every prefix an address is in is asked about, the longest first, and what is
// asked comes just before the rows it finds.
func TestTheQuestionsAboutAnAddress(t *testing.T) {
	for _, c := range []struct {
		source      int
		to          string
		n           int
		first, last Question
	}{
		{0, "10.0.0.5", 33, Question{inetCidrRouteEntry + "7.1.4.10.0.0.5.32", "1.4.10.0.0.5.32", "1.4.10.0.0.5.32"}, Question{inetCidrRouteEntry + "7.1.4.0.0.0.0.0", "1.4.0.0.0.0.0", "1.4.0.0.0.0.0"}},
		{0, "::1", 129, Question{inetCidrRouteEntry + "7.2.16.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.1.128", "2.16.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.1.128", "2.16.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.1.128"}, Question{inetCidrRouteEntry + "7.2.16.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0", "2.16.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0", "2.16.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0"}},
		{1, "10.0.0.5", 33, Question{ipCidrRouteEntry + "5.10.0.0.5.255.255.255.255", "10.0.0.5.255.255.255.255", "10.0.0.5.255.255.255.255"}, Question{ipCidrRouteEntry + "5.0.0.0.0.0.0.0.0", "0.0.0.0.0.0.0.0", "0.0.0.0.0.0.0.0"}},
		{1, "::1", 0, Question{}, Question{}},
		{2, "10.0.0.5", 5, Question{ipRouteEntry + "2.10.0.0.4", "10.0.0.4", "10.0.0.5"}, Question{ipRouteEntry + "2.0.0.0", "0.0.0", "0.0.0.0"}},
	} {
		got := Sources[c.source].Questions(netip.MustParseAddr(c.to))
		if len(got) != c.n || c.n > 0 && (got[0] != c.first || got[c.n-1] != c.last) {
			t.Errorf("%s about %s: %d questions, %+v", Sources[c.source].Name, c.to, len(got), got)
		}
	}
	q := Sources[1].Questions(netip.MustParseAddr("10.0.0.5"))[8]
	if !q.Holds("10.0.0.0.255.255.255.0.0.10.0.0.1") || q.Holds("10.0.0.0.255.255.255.00") {
		t.Errorf("%+v", q)
	}
}

// Two sites that nothing joins but their tunnels: one of a make whose tunnels
// take networks whatever the route is, the other of one whose tunnel is an
// interface.
func TestAPathThroughATunnel(t *testing.T) {
	n := net4{
		"paris":  {[]string{"198.51.100.1", "10.0.0.1"}, []string{"10.0.0.0/24", "192.168.0.0/16 via 10.0.0.7", "0.0.0.0/0 via 198.51.100.254"}},
		"inside": {[]string{"10.0.0.7"}, []string{"10.0.0.0/24", "192.168.0.0/16"}},
		"lyon":   {[]string{"203.0.113.1", "10.1.0.1"}, []string{"10.1.0.0/24", "10.0.0.0/24 port to-paris", "0.0.0.0/0 via 203.0.113.254"}},
		"nas":    {[]string{"10.1.0.9"}, nil},
	}
	tunnels := func(device, port string, to netip.Addr) (string, string) {
		in := func(s string) bool { return netip.MustParsePrefix(s).Contains(to) }
		switch {
		case device == "paris" && port == "" && (in("10.1.0.0/24") || in("192.168.0.0/16")):
			return "lyon", "map-10"
		case device == "paris" && port == "" && in("172.16.0.0/16"):
			return "heard", "partner"
		case device == "lyon" && port == "to-paris":
			return "paris", "to-paris"
		}
		return "", ""
	}
	for _, c := range []struct{ from, to, want, tunnel string }{
		{"paris", "10.1.0.9", "paris: goes lyon; lyon: arrives nas", "map-10"},
		{"paris", "10.1.0.1", "paris: arrives lyon", "map-10"},
		{"paris", "10.1.0.50", "paris: goes lyon; lyon: delivered", "map-10"},
		{"lyon", "10.0.0.7", "lyon: goes paris; paris: arrives inside", "to-paris"},
		// Only what a tunnel takes on its way out: this has a route inside.
		{"paris", "192.168.4.4", "paris: goes inside; inside: delivered", ""},
		{"paris", "172.16.0.1", "paris: goes heard; heard: unasked", "partner"},
		{"paris", "192.0.2.1", "paris: leaves", ""},
	} {
		p := n.followBy(c.from, c.to, tunnels)
		if got := p.words(); got != c.want || p.Hops[0].Ways[0].Tunnel != c.tunnel {
			t.Errorf("%s to %s: %q by %q, not %q by %q", c.from, c.to, got, p.Hops[0].Ways[0].Tunnel, c.want, c.tunnel)
		}
	}
}
