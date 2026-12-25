package vpn

import (
	"encoding/json"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/netaddr"
)

// inBrief reads what the map asks of a device: fewer columns, and no table a
// Summary has no use for.
func inBrief(t *testing.T, family string, says answers) *Summary {
	t.Helper()
	i := slices.IndexFunc(Families, func(f Family) bool { return f.Name == family })
	some := answers{}
	for _, s := range Families[i].Sources {
		for _, col := range s.Brief {
			if !slices.Contains(s.Columns, col) {
				t.Errorf("%s: %s is in the short form alone", s.Name, col)
			}
			for oid, v := range says {
				if strings.HasPrefix(oid, col+".") {
					some[oid] = v
				}
			}
		}
	}
	return read(t, family, some).Summary()
}

// The short form is the same whether the tables were read whole or in brief.
func TestTheShortFormNeedsNoMore(t *testing.T) {
	router := asa()
	mask := []byte{255, 255, 255, 0}
	router.row(cipSecEndPt, "3395.1", map[int]any{3: 3, 4: octetsOf("10.0.0.0"), 5: mask, 6: 0, 7: 0, 9: 3, 10: octetsOf("172.16.10.0"), 11: mask, 13: 0})
	for family, says := range map[string]answers{"Cisco": router, "Fortinet": fortinet60F()} {
		whole, short := read(t, family, says).Summary(), inBrief(t, family, says)
		if !reflect.DeepEqual(whole, short) {
			t.Errorf("%s: %+v, and in brief %+v", family, whole, short)
		}
		raw, err := json.Marshal(short)
		var back Summary
		if err == nil {
			err = json.Unmarshal(raw, &back)
		}
		if err != nil || !reflect.DeepEqual(short, &back) {
			t.Errorf("%s: kept as %s, and read as %+v: %v", family, raw, back, err)
		}
	}
}

func TestATunnelInShort(t *testing.T) {
	s := inBrief(t, "Cisco", asa())
	if len(s.Lines) != 2 || s.Family != "Cisco" || s.More {
		t.Fatalf("%+v", s)
	}
	// Two tunnels with one other end are a line, and the second does not say what
	// it carried: nor does the line.
	l := &s.Lines[0]
	if l.Remote != ip("198.51.100.7") || l.Tunnels != 2 || l.Health() != Works || l.Active != 191521 || *l.In != 2*2243185 {
		t.Errorf("%+v", l)
	}
	if o := &s.Lines[1]; o.RemoteName != "store.example" || o.In != nil || o.Out != nil {
		t.Errorf("%+v", o)
	}

	f := inBrief(t, "Fortinet", fortinet60F())
	if len(f.Lines) != 2 || f.Lines[0].Name != "to-hq" || f.Lines[0].Health() != Works || f.Lines[1].Health() != Stopped {
		t.Fatalf("%+v", f.Lines)
	}
	if takes, named := f.Lines[0].Carries(ip("10.251.3.4")); !takes || !named {
		t.Errorf("a network of its own: %v, %v", takes, named)
	}
	if takes, named := f.Lines[1].Carries(ip("10.251.3.4")); !takes || named {
		t.Errorf("one for every address: %v, %v", takes, named)
	}
	if takes, _ := f.Lines[0].Carries(ip("10.252.0.1")); takes {
		t.Error("an address of nobody's")
	}
}

// A branch whose tunnel is for the whole company's network keeps its own part of
// it, and the head office's end sends that part there.
func TestABranchKeepsItsOwnAddresses(t *testing.T) {
	company, site := Range{ip("10.0.0.0"), ip("10.255.255.255")}, Range{ip("10.36.0.0"), ip("10.36.255.255")}
	branch := Line{Selectors: []Selector{{Local: site, Remote: company}}}
	office := Line{Selectors: []Selector{{Local: company, Remote: site}}}
	for _, c := range []struct {
		l    *Line
		to   string
		want bool
	}{
		{&branch, "10.36.10.4", false}, {&branch, "10.40.10.4", true}, {&branch, "192.0.2.1", false},
		{&office, "10.36.10.4", true}, {&office, "10.40.10.4", false},
	} {
		if takes, named := c.l.Carries(ip(c.to)); takes != c.want || named != c.want {
			t.Errorf("%+v, %s: %v, %v", c.l.Selectors, c.to, takes, named)
		}
	}
}

func TestTheHealthOfALine(t *testing.T) {
	for _, c := range []struct {
		l    Line
		want Health
	}{
		{Line{}, Untold},
		{Line{Tunnels: 2}, Untold},
		{Line{Tunnels: 2, Up: 2}, Works},
		{Line{Tunnels: 2, Up: 1}, Works},
		{Line{Tunnels: 2, Up: 1, Down: 1}, Partly},
		{Line{Tunnels: 2, Down: 2}, Stopped},
		{Line{Tunnels: 1, Dialup: true}, Works},
		{Line{Tunnels: 1, Up: 1, Gone: time.Now()}, Unlisted},
	} {
		if got := c.l.Health(); got != c.want {
			t.Errorf("%+v: %d, and not %d", c.l, got, c.want)
		}
	}
}

func pair(local, remote string) Selector {
	return Selector{Local: network(local), Remote: network(remote)}
}

func TestTwoEndsOfOneTunnel(t *testing.T) {
	hq := Line{Selectors: []Selector{pair("10.0.0.0/16", "172.16.10.0/24"), pair("0.0.0.0/0", "0.0.0.0/0")}}
	branch := Line{Selectors: []Selector{pair("172.16.10.0/24", "10.0.0.0/16")}}
	other := Line{Selectors: []Selector{pair("172.16.11.0/24", "10.0.0.0/16"), pair("0.0.0.0/0", "0.0.0.0/0")}}
	if !hq.Mirrors(&branch) || !branch.Mirrors(&hq) || hq.Mirrors(&other) || hq.Mirrors(&hq) {
		t.Error("the two ends of a tunnel have the same networks, each on its side")
	}
}

// A Cisco lists a tunnel while it is up: one that fell is remembered, and a
// person who left is not.
func TestATunnelThatFell(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	site := Line{Remote: ip("198.51.100.7"), Tunnels: 1, Up: 1, Selectors: []Selector{pair("10.0.0.0/16", "172.16.10.0/24")}}
	gre := Line{Remote: ip("198.51.100.8"), Tunnels: 1, Up: 1, Selectors: []Selector{pair("203.0.113.5/32", "198.51.100.8/32")}}
	person := Line{Remote: ip("198.51.100.9"), Tunnels: 1, Up: 1, Selectors: []Selector{pair("0.0.0.0/0", "10.9.0.4/32")}}
	before := &Summary{Family: "Cisco", Lines: []Line{site, gre, person}}
	after := &Summary{Family: "Cisco", Lines: []Line{gre}}
	after.Since(before, now)
	if len(after.Lines) != 2 || after.Lines[1].Remote != site.Remote || after.Lines[1].Health() != Unlisted || !after.Lines[1].Gone.Equal(now) {
		t.Fatalf("%+v", after.Lines)
	}
	later := &Summary{Family: "Cisco"}
	later.Since(after, now.Add(time.Hour))
	if len(later.Lines) != 2 || !slices.ContainsFunc(later.Lines, func(l Line) bool { return l.Gone.Equal(now) }) {
		t.Errorf("since when it fell: %+v", later.Lines)
	}
	forgotten := &Summary{Family: "Cisco"}
	forgotten.Since(after, now.Add(goneKept))
	if len(forgotten.Lines) != 1 {
		t.Errorf("a week later: %+v", forgotten.Lines)
	}
	back := &Summary{Family: "Cisco", Lines: []Line{site}}
	back.Since(after, now.Add(time.Hour))
	if n := slices.IndexFunc(back.Lines, func(l Line) bool { return l.Remote == site.Remote && !l.Gone.IsZero() }); n >= 0 {
		t.Error("it is up again")
	}
	// A FortiGate lists those that are down: one it lists no more was deleted.
	deleted := &Summary{Family: "Fortinet"}
	deleted.Since(&Summary{Family: "Fortinet", Lines: []Line{site}}, now)
	if len(deleted.Lines) != 0 {
		t.Errorf("%+v", deleted.Lines)
	}
}

func network(s string) Range {
	p := netip.MustParsePrefix(s)
	return Range{p.Addr(), netaddr.LastOf(p)}
}

func TestWhatGoesThroughALine(t *testing.T) {
	n := func(v uint64) *uint64 { return &v }
	line := func(name string, tunnels int, in, out *uint64) Line {
		return Line{Name: name, Tunnels: tunnels, In: in, Out: out}
	}
	before := &Summary{Lines: []Line{line("plain", 1, n(1000), n(500)), line("rekeyed", 1, n(9000), n(9000)), line("wider", 1, n(10), n(10)), line("mute", 1, nil, nil)}}
	now := &Summary{Lines: []Line{line("plain", 1, n(2000), n(500)), line("rekeyed", 1, n(100), n(9100)), line("wider", 2, n(20), n(20)), line("mute", 1, n(5), n(5)), line("new", 1, n(5), n(5))}}
	got := now.Rates(before, 2*time.Second)
	if len(got) != 1 || got[now.Lines[0].Key()] != (Rate{In: 4000}) {
		t.Errorf("%+v", got)
	}
	if now.Rates(nil, time.Second) != nil || now.Rates(before, 0) != nil {
		t.Error("a rate needs two readings")
	}
}
