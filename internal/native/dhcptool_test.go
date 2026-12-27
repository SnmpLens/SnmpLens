package native

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/dhcp"
	"SnmpLens/pkg/finding"
)

func dhcpReport() dhcp.Report {
	a, p := netip.MustParseAddr, netip.MustParsePrefix
	return dhcp.Report{At: time.Now(), Took: 6 * time.Second,
		Cards: []dhcp.Card{{Name: "eth0", MAC: "00:01:02:03:04:05", Address: p("10.0.0.7/24"), Networks: []netip.Prefix{p("10.0.0.0/24")}, Asked: 6},
			{Name: "wlan0", MAC: "00:01:02:03:04:06", Address: p("192.168.1.80/24"), Networks: []netip.Prefix{p("192.168.1.0/24")}, Asked: 6}},
		Given: []dhcp.Given{{Card: "eth0", Address: p("10.0.0.7/24"), Server: a("10.0.0.1"), Until: time.Now().Add(8 * time.Hour)}},
		Offers: []dhcp.Offer{
			{Card: "eth0", Server: a("10.0.0.1"), From: a("10.0.0.254"), Relay: a("10.0.0.254"), MAC: "00:1b:21:aa:bb:cc", After: 3400 * time.Microsecond, Address: a("10.0.0.7"), Bits: 24,
				Routers: []netip.Addr{a("10.0.0.254")}, DNS: []netip.Addr{a("10.0.0.2"), a("10.0.0.3")}, Domain: "corp.example", Lease: 24 * time.Hour, BootServer: "10.0.0.9", BootFile: "boot.efi"},
			{Card: "eth0", Server: a("192.168.0.1"), From: a("192.168.0.1"), MAC: "50:c7:bf:11:22:33", After: 900 * time.Microsecond, Address: a("192.168.0.101"), Bits: 24,
				Routers: []netip.Addr{a("192.168.0.1")}, DNS: []netip.Addr{a("192.168.0.1")}, Lease: 2 * time.Hour},
		}}
}

func (f fakeTools) FindDHCP(_ context.Context, q dhcp.Find, said func(dhcp.Report)) (dhcp.Report, error) {
	f.note(fmt.Sprintf("dhcp %v new=%v %s", q.Known, q.Newcomer, q.For))
	said(dhcp.Report{Cards: dhcpReport().Cards})
	r := dhcpReport()
	r.Judge(q.Known)
	return r, nil
}

func TestTheServersThatGiveAddressesAreFound(t *testing.T) {
	s := openNetwork(t, netDHCP)
	p := &s.u.network.pages.dhcp
	p.as.Selected = 1
	p.wait.SetText("90")
	s.push(&p.run.run)
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("a minute and a half: %v", got)
	}
	p.wait.SetText("4")
	s.push(&p.run.run)
	s.settle("the servers", func() bool { return p.run.report != nil && p.run.cancel == nil })
	s.frame()
	if got := s.app.netCalls(); len(got) != 1 || got[0] != "dhcp [] new=true 4s" {
		t.Errorf("%q", got)
	}
	s.wants("2 servers answer: 10.0.0.1, 192.168.0.1", "192.168.0.0/24, while this computer is in 10.0.0.0/24", "corp.example", "boot.efi", "1d", "10.0.0.1 is one of ours")
	// Below what the window has room for.
	if text := sectionsText(p.sections(s.u)); !strings.Contains(text, "wlan0\t192.168.1.80/24\t-\t-\tnobody answered") {
		t.Error(text)
	}

	// Once one of them is said to be ours, the other is a stranger, and nothing is asked again.
	s.u.m.head.refs = app.References{DHCP: "10.0.0.1"}
	s.frame()
	s.frame()
	s.wants("192.168.0.1 gives addresses and is not one of yours", "192.168.0.1 is one of ours")
	if d := s.drawn(); strings.Contains(d, "10.0.0.1 is one of ours") || len(s.app.netCalls()) != 1 {
		t.Errorf("%v\n%s", s.app.netCalls(), d)
	}

	s.u.anon.on = true
	s.frame()
	s.frame()
	if d := s.drawn(); strings.Contains(d, "10.0.0.") || strings.Contains(d, "192.168.") || strings.Contains(d, "11:22:33") {
		t.Errorf("Anonymous Mode shows:\n%s", d)
	}
}

func TestAServerIsSaidToBeOurs(t *testing.T) {
	s := openNetwork(t, netDHCP)
	p := &s.u.network.pages.dhcp
	s.push(&p.run.run)
	s.settle("the servers", func() bool { return p.run.report != nil && p.run.cancel == nil })
	s.frame()
	s.push(p.ours[netip.MustParseAddr("10.0.0.1")])
	s.settle("the settings", func() bool { return s.app.GeneralSettings().References.DHCP == "10.0.0.1" })
}

// Every code the package has is said in words.
func TestEveryDHCPFindingIsSaid(t *testing.T) {
	src, err := os.ReadFile("../../pkg/dhcp/judge.go")
	if err != nil {
		t.Fatal(err)
	}
	s := openNetwork(t, netDHCP)
	n := 0
	for _, m := range regexp.MustCompile(`add\(finding\.\w+, "(\w+)"|\{"(\w+Differ)"`).FindAllStringSubmatch(string(src), -1) {
		code := m[1] + m[2]
		n++
		if got := s.u.dhcpText(finding.Finding{Code: code, Args: []any{"n", 1}}); got == code || got == "" || strings.HasPrefix(got, "native.") {
			t.Errorf("%s is not said: %q", code, got)
		}
	}
	if n < 24 {
		t.Errorf("only %d codes were read", n)
	}
}
